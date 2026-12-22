import React, { useCallback, useEffect, useMemo, useState } from "react";
import type { ChangePlanStatus, UiSpec } from "@fde/protocol";
import { UiSpecRenderer, type ApprovalCardMeta } from "./components/UiSpecRenderer";
import { SourceAndEvalPanel } from "./components/SourceAndEvalPanel";
import { RadarAndMetricsPanel } from "./components/RadarAndMetricsPanel";
import { DEFAULT_RUNTIME_CONFIG, getRuntimeConfig } from "./tauri-bridge";

type TabId = "approval" | "drafting" | "governance" | "source_eval" | "radar_metrics";
type DemoScenarioId = "normal" | "null_blocked" | "timeout_uncertain";

const REFUND_UI_SPEC: UiSpec = {
  spec_version: "1.0.0",
  module_id: "mall.orders.refund",
  targets: {
    native_react: true,
    hosted_web: true,
    text_fallback: true,
  },
  views: {
    input_form: {
      component: "SeseForm",
      title: "发起商家主动退款",
      fields: [
        {
          id: "refund_mode",
          label: "退款方式",
          type: "radio",
          required: true,
          options: [
            { label: "全款退回", value: "full" },
            { label: "部分退款", value: "partial" },
          ],
        },
        {
          id: "refund_amount",
          label: "退款金额（元）",
          type: "number",
          required: true,
          min: 0.01,
          max_from: "upstream.refund_options.max_amount",
          null_policy: "block_with_alert",
          visible_when: {
            field: "refund_mode",
            equals: "partial",
          },
        },
        {
          id: "reason_code",
          label: "退款原因",
          type: "select",
          required: true,
          options_from: "upstream.refund_options.reasons",
        },
        {
          id: "include_freight",
          label: "是否退还运费",
          type: "checkbox",
          required: false,
        },
      ],
    },
    approval_card: {
      component: "ApprovalCard",
      title: "请确认主动退款变更",
      diff_fields: ["order_no", "suborder_id", "refund_mode", "refund_amount", "reason_code"],
      risk_notice: "资金将原路退回买家账户，确认后不可撤回。",
    },
    result_card: {
      component: "InfoCard",
      title: "主动退款处理结果",
      truth_bindings: ["readback.refund_id", "readback.refund_status", "readback.refunded_amount"],
    },
    text_fallback: {
      prompt_template: "请打开固定退款表单与审批页完成操作：{{approval_url}}",
      approval_link_template: "请核对退款信息后点击确认链接（10分钟内有效）：{{approval_url}}",
    },
  },
};

interface DemoScenario {
  id: DemoScenarioId;
  label: string;
  description: string;
  orderNo: string;
  suborderId: string;
  paidAmount: number;
  upstreamContext: Record<string, unknown>;
  initialArgs: Record<string, unknown>;
  meta: ApprovalCardMeta;
  simulateTimeout?: boolean;
}

const DEMO_SCENARIOS: Record<DemoScenarioId, DemoScenario> = {
  normal: {
    id: "normal",
    label: "正常订单（部分/全额退款）",
    description: "上游权威返回 max_amount=128.50，完整演示 表单 → 确认卡 → 回读结果卡。",
    orderNo: "ORD-20261222-001",
    suborderId: "SUB-001",
    paidAmount: 128.5,
    upstreamContext: {
      upstream: {
        refund_options: {
          max_amount: 128.5,
          reasons: [
            { label: "买家协商退差价", value: "PRICE_DIFF" },
            { label: "商品缺货", value: "OUT_OF_STOCK" },
            { label: "发货延迟补偿", value: "SHIPPING_DELAY" },
          ],
        },
      },
    },
    initialArgs: {
      order_no: "ORD-20261222-001",
      suborder_id: "SUB-001",
      refund_mode: "partial",
      refund_amount: 50,
      reason_code: "PRICE_DIFF",
      include_freight: false,
    },
    meta: {
      change_id: "chg_demo_normal_01",
      module_id: "mall.orders.refund",
      module_version: "1.0.0",
      contract_digest: "sha256:9a4f1b2c8d3e7f01",
      snapshot_hash: "snap_ord_20261222_001",
      site_id: "site_001",
      actor_id: "u_manager_01",
      idempotent: false,
    },
  },
  null_blocked: {
    id: "null_blocked",
    label: "未核实订单（max_amount: null）",
    description: "上游 max_amount 为 null，选择部分退款时触发红框阻断并禁用提交。",
    orderNo: "ORD-NULL-002",
    suborderId: "SUB-002",
    paidAmount: 299.0,
    upstreamContext: {
      upstream: {
        refund_options: {
          max_amount: null,
          reasons: [
            { label: "商品破损", value: "DAMAGED" },
            { label: "买家协商退差价", value: "PRICE_DIFF" },
          ],
        },
      },
    },
    initialArgs: {
      order_no: "ORD-NULL-002",
      suborder_id: "SUB-002",
      refund_mode: "partial",
      reason_code: "DAMAGED",
      include_freight: false,
    },
    meta: {
      change_id: "chg_demo_null_02",
      module_id: "mall.orders.refund",
      module_version: "1.0.0",
      contract_digest: "sha256:9a4f1b2c8d3e7f01",
      snapshot_hash: "snap_ord_null_002",
      site_id: "site_001",
      actor_id: "u_manager_01",
      idempotent: false,
    },
  },
  timeout_uncertain: {
    id: "timeout_uncertain",
    label: "写入超时订单（uncertain / 人工处置）",
    description: "非幂等资金写入超时进入 uncertain，结果卡提示禁止重试并锁定业务对象。",
    orderNo: "ORD-TIMEOUT-001",
    suborderId: "SUB-T01",
    paidAmount: 88.0,
    upstreamContext: {
      upstream: {
        refund_options: {
          max_amount: 88.0,
          reasons: [
            { label: "发货延迟补偿", value: "SHIPPING_DELAY" },
            { label: "商品缺货", value: "OUT_OF_STOCK" },
          ],
        },
      },
    },
    initialArgs: {
      order_no: "ORD-TIMEOUT-001",
      suborder_id: "SUB-T01",
      refund_mode: "partial",
      refund_amount: 30,
      reason_code: "SHIPPING_DELAY",
      include_freight: false,
    },
    meta: {
      change_id: "chg_demo_timeout_03",
      module_id: "mall.orders.refund",
      module_version: "1.0.0",
      contract_digest: "sha256:9a4f1b2c8d3e7f01",
      snapshot_hash: "snap_ord_timeout_001",
      site_id: "site_001",
      actor_id: "u_manager_01",
      idempotent: false,
    },
    simulateTimeout: true,
  },
};

const SAMPLE_OPENAPI = `openapi: "3.1.0"
info:
  title: Merchant Active Refund
  version: "1.0.0"
paths:
  /micro/mall-extend/merchant/refund:
    post:
      operationId: createMerchantRefund
      summary: 发起商家主动退款
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required:
                - order_no
                - refund_mode
                - reason_code
              properties:
                order_no:
                  type: string
                  description: 订单号
                refund_mode:
                  type: string
                  enum: ["full", "partial"]
                  description: 退款方式
                refund_amount:
                  type: number
                  exclusiveMinimum: 0
                  maximum: 5000
                  description: 退款金额（元）
                reason_code:
                  type: string
                  description: 退款原因
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema:
                type: object
                properties:
                  refund_id:
                    type: string
                  refund_status:
                    type: string
                  refunded_amount:
                    type: number`;

const SAMPLE_KB = `# 商家主动退款业务知识库
关键词：退款、部分退款、全额退款

- 当 \`refund_mode\` 为 \`partial\` 时显示 \`refund_amount\`
- \`refund_amount\` 必填，上限为 \`upstream.refund_options.max_amount\`
- 如果 \`refund_amount\` 上游可退上限返回 null，表示未核实，不能当成 0，必须 block_with_alert 阻断提交
- 非幂等资金写操作，超时后必须进入 uncertain / manual_review 人工对账`;

interface StudioFact {
  fact_id: string;
  kind: string;
  subject_key: string;
  claim_type: string;
  claim_value: unknown;
  evidence_level: string;
  source_ref: string;
  summary: string;
}

interface StudioConflict {
  conflict_id: string;
  subject_key: string;
  claim_type: string;
  facts: StudioFact[];
  recommended_fact_id: string;
  status: "open" | "resolved";
  resolution?: {
    chosen_fact_id: string;
    resolved_by: string;
    reason: string;
  };
}

interface DraftResult {
  module_id: string;
  evidence_refs: string[];
  files: Record<string, string>;
}

interface LintResult {
  packDir: string;
  passed: boolean;
  errors: Array<{ code: string; moduleId?: string; message: string }>;
  warnings: Array<{ code: string; moduleId?: string; message: string }>;
}

interface GrantRecord {
  grant_id: string;
  org_node_id: string;
  module_id: string;
  actions: string[];
  site_ids: string[];
  granted_by?: string;
}

interface KillSwitchRecord {
  rule_id: string;
  scope_type: "system" | "module" | "site";
  target_id: string;
  mode: "readonly" | "disabled";
  reason: string;
}

const DEFAULT_LOCAL_GRANTS: GrantRecord[] = [
  {
    grant_id: "gr_001",
    org_node_id: "team_store_001_managers",
    module_id: "mall.orders.refund",
    actions: ["stage"],
    site_ids: ["site_001"],
    granted_by: "admin_ops",
  },
  {
    grant_id: "gr_002",
    org_node_id: "team_store_001_all",
    module_id: "mall.orders.detail",
    actions: ["read"],
    site_ids: ["site_001", "site_002"],
    granted_by: "admin_ops",
  },
];

export const App: React.FC = () => {
  const [theme, setTheme] = useState<"dark" | "light">("dark");
  const [activeTab, setActiveTab] = useState<TabId>("approval");

  useEffect(() => {
    document.documentElement.setAttribute("data-theme", theme);
  }, [theme]);

  /* ---------------- Tab 1: Approval Workbench ---------------- */
  const [approvalMode, setApprovalMode] = useState<"demo" | "live">("demo");
  const [scenarioId, setScenarioId] = useState<DemoScenarioId>("normal");
  const scenario = DEMO_SCENARIOS[scenarioId];

  const [demoStatus, setDemoStatus] = useState<ChangePlanStatus>("awaiting_input");
  const [demoArgs, setDemoArgs] = useState<Record<string, unknown>>(scenario.initialArgs);
  const [demoReadback, setDemoReadback] = useState<Record<string, unknown> | null>(null);
  const [demoRejectionReason, setDemoRejectionReason] = useState<string | undefined>(undefined);
  const [demoBusy, setDemoBusy] = useState(false);

  const resetDemo = useCallback((nextId: DemoScenarioId) => {
    const target = DEMO_SCENARIOS[nextId];
    setScenarioId(nextId);
    setDemoStatus("awaiting_input");
    setDemoArgs({ ...target.initialArgs });
    setDemoReadback(null);
    setDemoRejectionReason(undefined);
    setDemoBusy(false);
  }, []);

  const handleDemoSubmitInput = async (values: Record<string, unknown>) => {
    setDemoBusy(true);
    await new Promise((r) => setTimeout(r, 180));
    const merged: Record<string, unknown> = {
      order_no: scenario.orderNo,
      suborder_id: scenario.suborderId,
      ...values,
    };
    if (merged.refund_mode === "full") {
      merged.refund_amount = scenario.paidAmount;
    }
    setDemoArgs(merged);
    setDemoStatus("awaiting_approval");
    setDemoBusy(false);
  };

  const handleDemoConfirm = async () => {
    setDemoBusy(true);
    await new Promise((r) => setTimeout(r, 320));
    if (scenario.simulateTimeout) {
      setDemoStatus("uncertain");
      setDemoReadback({
        refund_id: null,
        refund_status: "UNCERTAIN_TIMEOUT",
        refunded_amount: null,
      });
    } else {
      setDemoStatus("applied");
      setDemoReadback({
        refund_id: `RF-${Date.now().toString().slice(-6)}`,
        refund_status: "REFUND_SUCCESS",
        refunded_amount: demoArgs.refund_amount ?? scenario.paidAmount,
      });
    }
    setDemoBusy(false);
  };

  const handleDemoReject = async (reason: string) => {
    setDemoBusy(true);
    await new Promise((r) => setTimeout(r, 150));
    setDemoStatus("rejected");
    setDemoRejectionReason(reason);
    setDemoReadback(null);
    setDemoBusy(false);
  };

  // Live Approval Center state
  const [approvalApiUrl, setApprovalApiUrl] = useState("http://localhost:4003");
  const [liveChangeId, setLiveChangeId] = useState("");
  const [livePlan, setLivePlan] = useState<Record<string, unknown> | null>(null);
  const [liveNotice, setLiveNotice] = useState<string | null>(null);
  const [liveBusy, setLiveBusy] = useState(false);

  const loadLiveChange = async () => {
    if (!liveChangeId.trim()) return;
    setLiveBusy(true);
    setLiveNotice(null);
    try {
      const res = await fetch(`${approvalApiUrl}/api/v1/changes/${encodeURIComponent(liveChangeId.trim())}`);
      const data = await res.json();
      if (!res.ok) {
        setLiveNotice(`加载失败 (${res.status}): ${data.message ?? data.error ?? "unknown"}`);
      } else {
        setLivePlan(data.change_plan ?? data);
      }
    } catch (err) {
      setLiveNotice(`无法连接审批中心 (${approvalApiUrl}): ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setLiveBusy(false);
    }
  };

  const callLiveApprovalAction = async (
    endpoint: "input" | "confirm" | "reject",
    body: Record<string, unknown>,
  ) => {
    const cid = String(livePlan?.change_id ?? liveChangeId);
    if (!cid) return;
    setLiveBusy(true);
    setLiveNotice(null);
    try {
      const res = await fetch(`${approvalApiUrl}/api/v1/changes/${encodeURIComponent(cid)}/${endpoint}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      const data = await res.json();
      if (!res.ok) {
        setLiveNotice(`操作失败 (${res.status}): ${data.message ?? data.error ?? "unknown"}`);
      } else {
        setLivePlan(data.change_plan ?? data);
        setLiveNotice(`已成功调用 /${endpoint}`);
      }
    } catch (err) {
      setLiveNotice(`请求异常: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setLiveBusy(false);
    }
  };

  /* ---------------- Tab 2: Module Drafting & L1 Lint ---------------- */
  const [studioApiUrl, setStudioApiUrl] = useState("http://localhost:4004");
  const [openapiText, setOpenapiText] = useState(SAMPLE_OPENAPI);
  const [kbText, setKbText] = useState(SAMPLE_KB);
  const [facts, setFacts] = useState<StudioFact[]>([]);
  const [conflicts, setConflicts] = useState<StudioConflict[]>([]);
  const [draftResult, setDraftResult] = useState<DraftResult | null>(null);
  const [activeDraftFile, setActiveDraftFile] = useState<string>("module.json");
  const [lintResult, setLintResult] = useState<LintResult | null>(null);
  const [studioMsg, setStudioMsg] = useState<string | null>(null);
  const [studioBusy, setStudioBusy] = useState(false);

  const refreshFactsAndConflicts = async () => {
    const [fRes, cRes] = await Promise.all([
      fetch(`${studioApiUrl}/api/v1/facts`),
      fetch(`${studioApiUrl}/api/v1/conflicts`),
    ]);
    if (fRes.ok) {
      const fData = await fRes.json();
      setFacts(fData.facts ?? []);
    }
    if (cRes.ok) {
      const cData = await cRes.json();
      setConflicts(cData.conflicts ?? []);
    }
  };

  const handleImportOpenApi = async () => {
    setStudioBusy(true);
    setStudioMsg(null);
    try {
      const res = await fetch(`${studioApiUrl}/api/v1/import/openapi`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ content: openapiText, source_ref: "desktop-openapi.yaml" }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? "导入失败");
      setStudioMsg(`已导入 OpenAPI 事实 ${data.imported} 条（P3_API_SPEC）`);
      await refreshFactsAndConflicts();
    } catch (err) {
      setStudioMsg(`OpenAPI 导入失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setStudioBusy(false);
    }
  };

  const handleImportKb = async () => {
    setStudioBusy(true);
    setStudioMsg(null);
    try {
      const res = await fetch(`${studioApiUrl}/api/v1/import/kb`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ markdown: kbText, source_ref: "desktop-kb.md" }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? "导入失败");
      setStudioMsg(`已导入知识库事实 ${data.imported} 条（P4_KB）`);
      await refreshFactsAndConflicts();
    } catch (err) {
      setStudioMsg(`知识库导入失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setStudioBusy(false);
    }
  };

  const handleResolveConflict = async (conflictId: string, chosenFactId: string) => {
    setStudioBusy(true);
    try {
      const res = await fetch(
        `${studioApiUrl}/api/v1/conflicts/${encodeURIComponent(conflictId)}/resolve`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            chosen_fact_id: chosenFactId,
            resolved_by: "fde_desktop_user",
            reason: "FDE 在桌面工作台人工裁决确认",
          }),
        },
      );
      if (!res.ok) {
        const data = await res.json();
        throw new Error(data.message ?? data.error ?? "裁决失败");
      }
      setStudioMsg(`已裁决冲突 ${conflictId}`);
      await refreshFactsAndConflicts();
    } catch (err) {
      setStudioMsg(`冲突裁决失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setStudioBusy(false);
    }
  };

  const handleGenerateDraft = async () => {
    setStudioBusy(true);
    setStudioMsg(null);
    try {
      const res = await fetch(`${studioApiUrl}/api/v1/drafts/generate`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          systemId: "mall",
          domain: "orders",
          action: "refund-draft",
          title: "商家主动退款",
          kind: "mutation",
          owner: { fde: "fde_zhang", business: "mall_li" },
          risk_level: "funds",
          idempotent: false,
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? "生成草稿失败");
      setDraftResult(data);
      setActiveDraftFile("module.json");
      setStudioMsg(`已生成模块草稿 ${data.module_id}（关联 ${data.evidence_refs.length} 条证据）`);
    } catch (err) {
      setStudioMsg(`生成草稿失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setStudioBusy(false);
    }
  };

  const handleRunLint = async () => {
    setStudioBusy(true);
    setStudioMsg(null);
    try {
      const res = await fetch(`${studioApiUrl}/api/v1/packs/lint`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ packDir: "packs/mall-agent-pack" }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? "L1 门禁执行失败");
      setLintResult(data);
      setStudioMsg(
        data.passed
          ? `L1 门禁通过（0 错误，${data.warnings.length} 警告）`
          : `L1 门禁未通过（${data.errors.length} 错误）`,
      );
    } catch (err) {
      setStudioMsg(`L1 门禁调用失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setStudioBusy(false);
    }
  };

  /* ---------------- Tab 3: Auth & Kill-Switch Console ---------------- */
  const [authApiUrl, setAuthApiUrl] = useState(DEFAULT_RUNTIME_CONFIG.auth_center_url);

  useEffect(() => {
    let cancelled = false;
    void getRuntimeConfig().then((cfg) => {
      if (cancelled) return;
      setAuthApiUrl(cfg.auth_center_url);
      setApprovalApiUrl(cfg.approval_center_url);
      setStudioApiUrl(cfg.studio_api_url);
    });
    return () => {
      cancelled = true;
    };
  }, []);
  const [grants, setGrants] = useState<GrantRecord[]>(DEFAULT_LOCAL_GRANTS);
  const [killSwitches, setKillSwitches] = useState<KillSwitchRecord[]>([]);
  const [revokeUserId, setRevokeUserId] = useState("u_manager_01");
  const [policyEpoch, setPolicyEpoch] = useState<number | null>(null);
  const [ksScopeType, setKsScopeType] = useState<"system" | "module" | "site">("module");
  const [ksTargetId, setKsTargetId] = useState("mall.orders.refund");
  const [ksMode, setKsMode] = useState<"readonly" | "disabled">("readonly");
  const [ksReason, setKsReason] = useState("应急演练：暂停资金退款写入");
  const [authMsg, setAuthMsg] = useState<string | null>(null);
  const [authBusy, setAuthBusy] = useState(false);

  const loadAuthState = async () => {
    setAuthBusy(true);
    setAuthMsg(null);
    try {
      const [gRes, kRes] = await Promise.all([
        fetch(`${authApiUrl}/api/v1/grants`),
        fetch(`${authApiUrl}/api/v1/kill-switches`),
      ]);
      if (gRes.ok) {
        const gData = await gRes.json();
        setGrants(Array.isArray(gData) ? gData : (gData.grants ?? []));
      }
      if (kRes.ok) {
        const kData = await kRes.json();
        setKillSwitches(Array.isArray(kData) ? kData : (kData.rules ?? kData.kill_switches ?? []));
      }
      setAuthMsg(`已同步授权中心状态 (${authApiUrl})`);
    } catch (err) {
      setAuthMsg(
        `无法连接授权中心 (${authApiUrl})，当前展示本地预置样例：${err instanceof Error ? err.message : String(err)}`,
      );
    } finally {
      setAuthBusy(false);
    }
  };

  const handleRevokeUser = async () => {
    if (!revokeUserId.trim()) return;
    setAuthBusy(true);
    setAuthMsg(null);
    try {
      const res = await fetch(`${authApiUrl}/api/v1/revocations`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          user_id: revokeUserId.trim(),
          actor_id: "fde_admin",
          reason: "桌面控制台一键撤权",
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? `HTTP ${res.status}`);
      const nextPe = data.pe ?? data.policy_epoch ?? (policyEpoch ?? 0) + 1;
      setPolicyEpoch(nextPe);
      setAuthMsg(`已撤销用户 ${revokeUserId} 的既有凭证，最新策略版本号 pe = ${nextPe}`);
    } catch (err) {
      setAuthMsg(`撤权请求失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setAuthBusy(false);
    }
  };

  const handleTriggerKillSwitch = async () => {
    setAuthBusy(true);
    setAuthMsg(null);
    try {
      const res = await fetch(`${authApiUrl}/api/v1/kill-switches`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          scope_type: ksScopeType,
          target_id: ksTargetId.trim(),
          mode: ksMode,
          reason: ksReason.trim() || "手动触发熔断",
          created_by: "fde_admin",
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? `HTTP ${res.status}`);
      const created: KillSwitchRecord = data.rule ?? data;
      setKillSwitches((prev) => [created, ...prev.filter((r) => r.rule_id !== created.rule_id)]);
      setAuthMsg(`熔断已生效：${ksScopeType}:${ksTargetId} → ${ksMode}`);
    } catch (err) {
      setAuthMsg(`熔断触发失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setAuthBusy(false);
    }
  };

  const demoBeforeValues = useMemo(
    () => ({
      order_no: scenario.orderNo,
      suborder_id: scenario.suborderId,
      refund_mode: "未发起",
      refund_amount: 0,
      reason_code: "—",
    }),
    [scenario],
  );

  return (
    <div className="app-shell">
      <header className="topbar">
        <div className="brand">
          <div className="brand-logo">FDE</div>
          <div>
            <h1 className="brand-title">FDE Studio</h1>
            <div className="brand-sub">Agent 业务能力研发与两阶段治理工作台 · Tauri + React</div>
          </div>
        </div>

        <nav className="tab-nav" aria-label="主功能导航">
          <button
            type="button"
            className={`tab-btn ${activeTab === "approval" ? "tab-btn-active" : ""}`}
            onClick={() => setActiveTab("approval")}
          >
            1. 审批工作台
          </button>
          <button
            type="button"
            className={`tab-btn ${activeTab === "drafting" ? "tab-btn-active" : ""}`}
            onClick={() => setActiveTab("drafting")}
          >
            2. 模块起草与门禁台
          </button>
          <button
            type="button"
            className={`tab-btn ${activeTab === "governance" ? "tab-btn-active" : ""}`}
            onClick={() => setActiveTab("governance")}
          >
            3. 授权与熔断控制台
          </button>
          <button
            type="button"
            className={`tab-btn ${activeTab === "source_eval" ? "tab-btn-active" : ""}`}
            onClick={() => setActiveTab("source_eval")}
          >
            4. 源码与 L3 评测
          </button>
          <button
            type="button"
            className={`tab-btn ${activeTab === "radar_metrics" ? "tab-btn-active" : ""}`}
            onClick={() => setActiveTab("radar_metrics")}
          >
            5. 变更雷达与观测
          </button>
        </nav>

        <div className="topbar-right">
          <button
            type="button"
            className="btn btn-sm"
            onClick={() => setTheme((t) => (t === "dark" ? "light" : "dark"))}
          >
            {theme === "dark" ? "浅色模式" : "深色模式"}
          </button>
        </div>
      </header>

      <main className="main-content">
        {/* ======================== TAB 1: APPROVAL WORKBENCH ======================== */}
        {activeTab === "approval" && (
          <div>
            <div className="toolbar">
              <div className="btn-row">
                <button
                  type="button"
                  className={`btn ${approvalMode === "demo" ? "btn-primary" : ""}`}
                  onClick={() => setApprovalMode("demo")}
                >
                  本地内置退款演示
                </button>
                <button
                  type="button"
                  className={`btn ${approvalMode === "live" ? "btn-primary" : ""}`}
                  onClick={() => setApprovalMode("live")}
                >
                  实时 Approval Center (4003)
                </button>
              </div>

              {approvalMode === "demo" && (
                <div className="btn-row">
                  {(Object.keys(DEMO_SCENARIOS) as DemoScenarioId[]).map((id) => (
                    <button
                      key={id}
                      type="button"
                      className={`btn btn-sm ${scenarioId === id ? "btn-primary" : ""}`}
                      onClick={() => resetDemo(id)}
                    >
                      {DEMO_SCENARIOS[id].label}
                    </button>
                  ))}
                  <button
                    type="button"
                    className="btn btn-sm btn-secondary"
                    onClick={() => resetDemo(scenarioId)}
                  >
                    重置流程
                  </button>
                </div>
              )}
            </div>

            {approvalMode === "demo" ? (
              <div className="grid-2">
                <div>
                  <div className="step-bar">
                    <span className={`step-pill ${demoStatus === "awaiting_input" ? "step-pill-active" : ""}`}>
                      1. 暂存表单 (SeseForm)
                    </span>
                    <span className={`step-pill ${demoStatus === "awaiting_approval" ? "step-pill-active" : ""}`}>
                      2. 人工确认卡 (ApprovalCard)
                    </span>
                    <span
                      className={`step-pill ${
                        demoStatus === "applied" ||
                        demoStatus === "rejected" ||
                        demoStatus === "uncertain" ||
                        demoStatus === "manual_review"
                          ? "step-pill-active"
                          : ""
                      }`}
                    >
                      3. 回读结果卡 (InfoCard)
                    </span>
                  </div>

                  <UiSpecRenderer
                    spec={REFUND_UI_SPEC}
                    status={demoStatus}
                    upstreamContext={scenario.upstreamContext}
                    argumentsData={demoArgs}
                    beforeValues={demoBeforeValues}
                    readback={demoReadback}
                    rejectionReason={demoRejectionReason}
                    meta={scenario.meta}
                    isSubmitting={demoBusy}
                    onSubmitInput={handleDemoSubmitInput}
                    onConfirm={handleDemoConfirm}
                    onReject={handleDemoReject}
                  />
                </div>

                <div>
                  <div className="panel">
                    <div className="panel-header">
                      <h3>场景说明</h3>
                      <span className="badge badge-info">{scenario.orderNo}</span>
                    </div>
                    <p className="muted-text" style={{ marginTop: 0 }}>
                      {scenario.description}
                    </p>
                    <p className="muted-text" style={{ marginBottom: 8 }}>
                      上游权威上下文（<code>upstreamContext</code>）：
                    </p>
                    <pre className="code-block">
                      {JSON.stringify(scenario.upstreamContext, null, 2)}
                    </pre>
                  </div>

                  <div className="panel">
                    <div className="panel-header">
                      <h3>当前审批单状态</h3>
                      <span className="badge badge-warn">{demoStatus}</span>
                    </div>
                    <pre className="code-block">
                      {JSON.stringify(
                        {
                          meta: scenario.meta,
                          status: demoStatus,
                          arguments: demoArgs,
                          readback: demoReadback,
                        },
                        null,
                        2,
                      )}
                    </pre>
                  </div>
                </div>
              </div>
            ) : (
              <div className="panel">
                <div className="panel-header">
                  <h3>连接实时审批中心</h3>
                  <span className="muted-text">所有表单提交与确认均只发往审批中心</span>
                </div>

                <div className="grid-equal" style={{ marginBottom: 14 }}>
                  <div className="form-field">
                    <label className="field-label">Approval Center URL</label>
                    <input
                      className="text-input"
                      value={approvalApiUrl}
                      onChange={(e) => setApprovalApiUrl(e.target.value)}
                    />
                  </div>
                  <div className="form-field">
                    <label className="field-label">审批单号 (change_id)</label>
                    <div className="btn-row">
                      <input
                        className="text-input"
                        style={{ flex: 1 }}
                        placeholder="输入 change_id，如 chg_xxx"
                        value={liveChangeId}
                        onChange={(e) => setLiveChangeId(e.target.value)}
                      />
                      <button
                        type="button"
                        className="btn btn-primary"
                        disabled={liveBusy}
                        onClick={loadLiveChange}
                      >
                        加载审批单
                      </button>
                    </div>
                  </div>
                </div>

                {liveNotice && <div className="alert-banner alert-warning">{liveNotice}</div>}

                {livePlan ? (
                  <UiSpecRenderer
                    spec={REFUND_UI_SPEC}
                    status={(livePlan.status as ChangePlanStatus) ?? "awaiting_input"}
                    upstreamContext={(livePlan.upstream_context as Record<string, unknown>) ?? {}}
                    argumentsData={(livePlan.arguments as Record<string, unknown>) ?? {}}
                    readback={(livePlan.readback as Record<string, unknown> | null) ?? null}
                    rejectionReason={livePlan.rejection_reason as string | undefined}
                    meta={{
                      change_id: String(livePlan.change_id ?? liveChangeId),
                      module_id: String(livePlan.module_id ?? "mall.orders.refund"),
                      module_version: String(livePlan.module_version ?? "1.0.0"),
                      contract_digest: String(livePlan.contract_digest ?? "sha256:0000000000000000"),
                      snapshot_hash: String(livePlan.snapshot_hash ?? "unknown"),
                      site_id: String(livePlan.site_id ?? "site_001"),
                      actor_id: String(livePlan.actor_id ?? "unknown"),
                      idempotent: Boolean(livePlan.idempotent),
                    }}
                    isSubmitting={liveBusy}
                    onSubmitInput={(vals) => callLiveApprovalAction("input", { arguments: vals })}
                    onConfirm={() => callLiveApprovalAction("confirm", { approver_id: "u_manager_01" })}
                    onReject={(reason) =>
                      callLiveApprovalAction("reject", { approver_id: "u_manager_01", reason })
                    }
                  />
                ) : (
                  <p className="muted-text">输入已暂存的 change_id 加载真实审批单。</p>
                )}
              </div>
            )}
          </div>
        )}

        {/* ======================== TAB 2: DRAFTING & L1 LINT ======================== */}
        {activeTab === "drafting" && (
          <div>
            <div className="toolbar">
              <div className="btn-row" style={{ flex: 1 }}>
                <span className="muted-text">Studio API:</span>
                <input
                  className="text-input"
                  style={{ maxWidth: 260 }}
                  value={studioApiUrl}
                  onChange={(e) => setStudioApiUrl(e.target.value)}
                />
                <button
                  type="button"
                  className="btn btn-sm"
                  disabled={studioBusy}
                  onClick={() => refreshFactsAndConflicts().catch(() => undefined)}
                >
                  刷新事实与冲突
                </button>
              </div>
              <div className="btn-row">
                <button
                  type="button"
                  className="btn btn-primary"
                  disabled={studioBusy}
                  onClick={handleGenerateDraft}
                >
                  一键生成模块草稿
                </button>
                <button
                  type="button"
                  className="btn"
                  disabled={studioBusy}
                  onClick={handleRunLint}
                >
                  一键跑 mall-agent-pack L1 门禁
                </button>
              </div>
            </div>

            {studioMsg && <div className="alert-banner alert-ok">{studioMsg}</div>}

            <div className="grid-equal" style={{ marginBottom: 18 }}>
              <div className="panel">
                <div className="panel-header">
                  <h3>OpenAPI / YApi 导入（P3_API_SPEC）</h3>
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    disabled={studioBusy}
                    onClick={handleImportOpenApi}
                  >
                    导入 OpenAPI
                  </button>
                </div>
                <textarea
                  className="textarea-input"
                  value={openapiText}
                  onChange={(e) => setOpenapiText(e.target.value)}
                />
              </div>

              <div className="panel">
                <div className="panel-header">
                  <h3>业务知识库 Markdown 导入（P4_KB）</h3>
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    disabled={studioBusy}
                    onClick={handleImportKb}
                  >
                    导入知识库
                  </button>
                </div>
                <textarea
                  className="textarea-input"
                  value={kbText}
                  onChange={(e) => setKbText(e.target.value)}
                />
              </div>
            </div>

            <div className="grid-equal" style={{ marginBottom: 18 }}>
              <div className="panel">
                <div className="panel-header">
                  <h3>多源冲突裁决（FactConflict）</h3>
                  <span className="badge badge-warn">{conflicts.length} 项冲突</span>
                </div>
                {conflicts.length === 0 ? (
                  <p className="muted-text">
                    暂无冲突。依次点击「导入 OpenAPI」和「导入知识库」即可触发 <code>refund_amount</code> 冲突检测。
                  </p>
                ) : (
                  conflicts.map((c) => (
                    <div className="conflict-card" key={c.conflict_id}>
                      <div className="ui-card-header" style={{ marginBottom: 6 }}>
                        <strong>
                          <code>{c.subject_key}</code> · {c.claim_type}
                        </strong>
                        <span className={`badge ${c.status === "resolved" ? "badge-ok" : "badge-warn"}`}>
                          {c.status}
                        </span>
                      </div>
                      {c.facts.map((f) => (
                        <div className="conflict-fact-row" key={f.fact_id}>
                          <div>
                            <span className="badge badge-info">{f.evidence_level}</span>{" "}
                            <code>{JSON.stringify(f.claim_value)}</code>
                            <div className="muted-text">{f.summary}</div>
                          </div>
                          <button
                            type="button"
                            className="btn btn-sm"
                            disabled={studioBusy || c.resolution?.chosen_fact_id === f.fact_id}
                            onClick={() => handleResolveConflict(c.conflict_id, f.fact_id)}
                          >
                            {c.resolution?.chosen_fact_id === f.fact_id ? "已采纳" : "采纳此事实"}
                          </button>
                        </div>
                      ))}
                    </div>
                  ))
                )}
              </div>

              <div className="panel">
                <div className="panel-header">
                  <h3>L1 静态门禁报告 & 已采集事实</h3>
                  <span className="badge badge-info">{facts.length} 条事实</span>
                </div>

                {lintResult && (
                  <div
                    className={`alert-banner ${lintResult.passed ? "alert-ok" : "alert-danger"}`}
                  >
                    <strong>
                      {lintResult.passed ? "PASS — L1 门禁通过" : "FAIL — L1 门禁阻断"}
                    </strong>
                    <p>
                      目标包：<code>{lintResult.packDir}</code> · 错误：{lintResult.errors.length} ·
                      警告：{lintResult.warnings.length}
                    </p>
                    {lintResult.errors.map((e, idx) => (
                      <div key={idx}>
                        [{e.code}] {e.moduleId ? `${e.moduleId}: ` : ""}
                        {e.message}
                      </div>
                    ))}
                    {lintResult.warnings.map((w, idx) => (
                      <div key={idx} className="muted-text">
                        [WARN/{w.code}] {w.moduleId ? `${w.moduleId}: ` : ""}
                        {w.message}
                      </div>
                    ))}
                  </div>
                )}

                {facts.length > 0 ? (
                  <pre className="code-block">{JSON.stringify(facts.slice(0, 12), null, 2)}</pre>
                ) : (
                  <p className="muted-text">尚未导入事实，请先导入 OpenAPI 或知识库文档。</p>
                )}
              </div>
            </div>

            {draftResult && (
              <div className="panel">
                <div className="panel-header">
                  <h3>生成的模块草稿：{draftResult.module_id}</h3>
                  <span className="badge badge-ok">
                    evidence_refs: {draftResult.evidence_refs.length}
                  </span>
                </div>
                <div className="btn-row" style={{ marginBottom: 12 }}>
                  {Object.keys(draftResult.files).map((fname) => (
                    <button
                      key={fname}
                      type="button"
                      className={`btn btn-sm ${activeDraftFile === fname ? "btn-primary" : ""}`}
                      onClick={() => setActiveDraftFile(fname)}
                    >
                      {fname}
                    </button>
                  ))}
                </div>
                <pre className="code-block">{draftResult.files[activeDraftFile]}</pre>
              </div>
            )}
          </div>
        )}

        {/* ======================== TAB 3: AUTH & KILL-SWITCH ======================== */}
        {activeTab === "governance" && (
          <div>
            <div className="toolbar">
              <div className="btn-row">
                <span className="muted-text">Auth Center URL:</span>
                <input
                  className="text-input"
                  style={{ width: 260 }}
                  value={authApiUrl}
                  onChange={(e) => setAuthApiUrl(e.target.value)}
                />
                <button
                  type="button"
                  className="btn btn-primary btn-sm"
                  disabled={authBusy}
                  onClick={loadAuthState}
                >
                  同步授权与熔断状态
                </button>
              </div>
              {policyEpoch !== null && (
                <span className="badge badge-warn">当前用户最新策略版本 pe = {policyEpoch}</span>
              )}
            </div>

            {authMsg && <div className="alert-banner alert-warning">{authMsg}</div>}

            <div className="grid-equal">
              <div className="panel">
                <div className="panel-header">
                  <h3>授权清单（Grants）</h3>
                  <span className="badge badge-info">{grants.length} 条</span>
                </div>
                <table className="data-table">
                  <thead>
                    <tr>
                      <th>组织节点</th>
                      <th>模块</th>
                      <th>动作</th>
                      <th>门店范围</th>
                    </tr>
                  </thead>
                  <tbody>
                    {grants.map((g) => (
                      <tr key={g.grant_id}>
                        <td>
                          <code>{g.org_node_id}</code>
                        </td>
                        <td>
                          <code>{g.module_id}</code>
                        </td>
                        <td>{g.actions.join(", ")}</td>
                        <td>{g.site_ids.join(", ")}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>

                <div style={{ marginTop: 18, paddingTop: 14, borderTop: "1px solid var(--border)" }}>
                  <h4 style={{ margin: "0 0 10px" }}>一键撤权（递增策略版本号 pe）</h4>
                  <div className="btn-row">
                    <input
                      className="text-input"
                      style={{ flex: 1 }}
                      placeholder="输入 user_id（如 u_manager_01）"
                      value={revokeUserId}
                      onChange={(e) => setRevokeUserId(e.target.value)}
                    />
                    <button
                      type="button"
                      className="btn btn-danger"
                      disabled={authBusy}
                      onClick={handleRevokeUser}
                    >
                      立即撤权 (pe + 1)
                    </button>
                  </div>
                </div>
              </div>

              <div className="panel">
                <div className="panel-header">
                  <h3>应急熔断控制台（Kill-Switch）</h3>
                  <span className="badge badge-danger">{killSwitches.length} 条生效中</span>
                </div>

                <div className="form-fields">
                  <div className="grid-equal">
                    <div className="form-field">
                      <label className="field-label">熔断粒度</label>
                      <select
                        className="text-input"
                        value={ksScopeType}
                        onChange={(e) =>
                          setKsScopeType(e.target.value as "system" | "module" | "site")
                        }
                      >
                        <option value="module">模块 (module)</option>
                        <option value="system">系统 (system)</option>
                        <option value="site">门店 (site)</option>
                      </select>
                    </div>
                    <div className="form-field">
                      <label className="field-label">熔断模式</label>
                      <select
                        className="text-input"
                        value={ksMode}
                        onChange={(e) => setKsMode(e.target.value as "readonly" | "disabled")}
                      >
                        <option value="readonly">只读（读放行、写暂停）</option>
                        <option value="disabled">停用（全部拒绝）</option>
                      </select>
                    </div>
                  </div>

                  <div className="form-field">
                    <label className="field-label">目标 ID（如 mall.orders.refund / mall / site_003）</label>
                    <input
                      className="text-input"
                      value={ksTargetId}
                      onChange={(e) => setKsTargetId(e.target.value)}
                    />
                  </div>

                  <div className="form-field">
                    <label className="field-label">熔断原因</label>
                    <input
                      className="text-input"
                      value={ksReason}
                      onChange={(e) => setKsReason(e.target.value)}
                    />
                  </div>

                  <div className="card-actions" style={{ marginTop: 4 }}>
                    <button
                      type="button"
                      className="btn btn-danger"
                      disabled={authBusy}
                      onClick={handleTriggerKillSwitch}
                    >
                      一键触发熔断
                    </button>
                  </div>
                </div>

                {killSwitches.length > 0 && (
                  <div style={{ marginTop: 16 }}>
                    <table className="data-table">
                      <thead>
                        <tr>
                          <th>粒度</th>
                          <th>目标</th>
                          <th>模式</th>
                          <th>原因</th>
                        </tr>
                      </thead>
                      <tbody>
                        {killSwitches.map((ks) => (
                          <tr key={ks.rule_id}>
                            <td>{ks.scope_type}</td>
                            <td>
                              <code>{ks.target_id}</code>
                            </td>
                            <td>
                              <span className="badge badge-danger">{ks.mode}</span>
                            </td>
                            <td>{ks.reason}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>
            </div>
          </div>
        )}

        {/* ======================== TAB 4: SOURCE COLLECTORS & L3 EVALS ======================== */}
        {activeTab === "source_eval" && (
          <SourceAndEvalPanel
            studioApiUrl={studioApiUrl}
            onStudioApiUrlChange={setStudioApiUrl}
          />
        )}

        {/* ======================== TAB 5: CHANGE RADAR & OBSERVABILITY ======================== */}
        {activeTab === "radar_metrics" && (
          <RadarAndMetricsPanel
            studioApiUrl={studioApiUrl}
            onStudioApiUrlChange={setStudioApiUrl}
          />
        )}
      </main>
    </div>
  );
};
