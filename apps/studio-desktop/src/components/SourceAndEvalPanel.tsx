import React, { useState } from "react";

export interface SourceFactItem {
  fact_id: string;
  kind: string;
  subject_key: string;
  claim_type: string;
  claim_value: unknown;
  evidence_level: string;
  source_ref: string;
  summary: string;
}

export interface SourceConflictItem {
  conflict_id: string;
  subject_key: string;
  claim_type: string;
  facts: SourceFactItem[];
  recommended_fact_id: string;
  status: "open" | "resolved";
  resolution?: {
    chosen_fact_id: string;
    resolved_by: string;
    reason: string;
  };
}

export interface EvalCaseResultItem {
  module_id: string;
  suite_file: string;
  case_id: string;
  case_name: string;
  expected_outcome: string;
  actual_outcome: string;
  matched_module_id: string | null;
  resolved_upstreams?: string[];
  expected_upstreams?: string[];
  passed: boolean;
  failure_reason?: string;
}

export interface PackEvalReportData {
  packDir: string;
  minPassRate: number;
  totalCases: number;
  passedCases: number;
  failedCases: number;
  passRate: number;
  gatePassed: boolean;
  results: EvalCaseResultItem[];
}

export interface FormattedEvalSummary {
  passRatePercent: string;
  thresholdPercent: string;
  gateStatus: "PASSED" | "FAILED";
  headline: string;
  progressWidth: number;
}

/**
 * Pure helper to format an L3 conversation evaluation report for display and gate badges.
 */
export function formatEvalSummary(
  report: Pick<
    PackEvalReportData,
    "passedCases" | "totalCases" | "passRate" | "minPassRate" | "gatePassed"
  >,
): FormattedEvalSummary {
  const safeRate = Number.isFinite(report.passRate)
    ? Math.max(0, Math.min(1, report.passRate))
    : 0;
  const safeThreshold = Number.isFinite(report.minPassRate)
    ? Math.max(0, Math.min(1, report.minPassRate))
    : 0.95;

  const passRatePercent = `${(safeRate * 100).toFixed(1)}%`;
  const thresholdPercent = `${Math.round(safeThreshold * 100)}%`;
  const gateStatus: "PASSED" | "FAILED" = report.gatePassed ? "PASSED" : "FAILED";
  const progressWidth = Math.round(safeRate * 1000) / 10;

  return {
    passRatePercent,
    thresholdPercent,
    gateStatus,
    progressWidth,
    headline: `${gateStatus} · ${report.passedCases}/${report.totalCases} (${passRatePercent}，门禁要求 ≥ ${thresholdPercent})`,
  };
}

const SAMPLE_JAVA_SOURCE = `package com.mall.extend.refund;

import java.math.BigDecimal;
import jakarta.validation.Valid;
import jakarta.validation.constraints.DecimalMax;
import jakarta.validation.constraints.DecimalMin;
import jakarta.validation.constraints.NotBlank;
import org.springframework.security.access.prepost.PreAuthorize;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;

@RestController
@RequestMapping("/micro/mall-extend/merchant")
public class RefundController {

    @PreAuthorize("hasAuthority('mall:order:refund')")
    @PostMapping("/refund")
    public RefundResponse createMerchantRefund(@Valid @RequestBody MerchantRefundRequest request) {
        return refundService.execute(request);
    }
}

class MerchantRefundRequest {
    @NotBlank
    private String order_no;

    @NotBlank
    private String refund_mode;

    @DecimalMin("0.01")
    @DecimalMax("5000.00")
    private BigDecimal refund_amount;

    @NotBlank
    private String reason_code;
}`;

const SAMPLE_VUE_SFC = `<template>
  <el-form :model="form" :rules="rules" label-width="110px">
    <el-form-item label="退款方式" prop="refund_mode">
      <el-radio-group v-model="form.refund_mode">
        <el-radio label="full">全款退回</el-radio>
        <el-radio label="partial">部分退款</el-radio>
      </el-radio-group>
    </el-form-item>

    <el-form-item
      v-if="form.refund_mode === 'partial'"
      label="退款金额（元）"
      prop="refund_amount"
    >
      <el-input-number v-model="form.refund_amount" :min="0.01" :max="maxAmount" />
    </el-form-item>

    <el-form-item label="退款原因" prop="reason_code">
      <el-select v-model="form.reason_code" />
    </el-form-item>

    <el-button
      v-permission="'mall:order:refund'"
      type="primary"
      @click="submitRefund"
    >
      发起商家主动退款
    </el-button>
  </el-form>
</template>

<script setup lang="ts">
import { reactive } from "vue";
import axios from "axios";

const form = reactive({
  order_no: "",
  refund_mode: "partial",
  refund_amount: 0,
  reason_code: "",
});

const rules = {
  refund_mode: [{ required: true, message: "请选择退款方式" }],
  refund_amount: [{ required: true, min: 0.01, message: "金额需大于 0" }],
  reason_code: [{ required: true, message: "请选择退款原因" }],
};

async function submitRefund() {
  return axios.post("/micro/mall-extend/merchant/refund", form);
}
</script>`;

const DEMO_JAVA_FACTS: SourceFactItem[] = [
  {
    fact_id: "fact_demo_java_endpoint",
    kind: "api_endpoint",
    subject_key: "POST /micro/mall-extend/merchant/refund",
    claim_type: "endpoint",
    claim_value: { method: "POST", path: "/micro/mall-extend/merchant/refund" },
    evidence_level: "P2_SOURCE_AST",
    source_ref: "RefundController.java#L19",
    summary: "Spring Controller 声明 POST /micro/mall-extend/merchant/refund",
  },
  {
    fact_id: "fact_demo_java_perm",
    kind: "permission",
    subject_key: "permission:mall:order:refund",
    claim_type: "permission",
    claim_value: { authority: "mall:order:refund" },
    evidence_level: "P2_SOURCE_AST",
    source_ref: "RefundController.java#L18",
    summary: "@PreAuthorize 要求权限 mall:order:refund",
  },
  {
    fact_id: "fact_demo_java_amount",
    kind: "field_constraint",
    subject_key: "field:refund_amount",
    claim_type: "numeric_bounds",
    claim_value: { min: 0.01, max: 5000 },
    evidence_level: "P2_SOURCE_AST",
    source_ref: "RefundController.java#L31",
    summary: "DTO 字段 refund_amount 具备 @DecimalMin(0.01) / @DecimalMax(5000.00)",
  },
];

const DEMO_VUE_FACTS: SourceFactItem[] = [
  {
    fact_id: "fact_demo_vue_vis",
    kind: "ui_rule",
    subject_key: "field:refund_amount",
    claim_type: "visible_when",
    claim_value: { field: "refund_mode", equals: "partial" },
    evidence_level: "P2_SOURCE_AST",
    source_ref: "RefundForm.vue#L11",
    summary: "Vue 模板 v-if 条件：refund_mode === 'partial' 时展示 refund_amount",
  },
  {
    fact_id: "fact_demo_vue_perm",
    kind: "permission",
    subject_key: "permission:mall:order:refund",
    claim_type: "permission",
    claim_value: { permission: "mall:order:refund", directive: "v-permission" },
    evidence_level: "P2_SOURCE_AST",
    source_ref: "RefundForm.vue#L23",
    summary: "Vue 按钮指令 v-permission 绑定 mall:order:refund",
  },
];

const DEMO_EVAL_REPORTS: Record<string, PackEvalReportData> = {
  "packs/mall-agent-pack": {
    packDir: "packs/mall-agent-pack",
    minPassRate: 0.95,
    totalCases: 6,
    passedCases: 6,
    failedCases: 0,
    passRate: 1.0,
    gatePassed: true,
    results: [
      {
        module_id: "mall.orders.refund",
        suite_file: "evals/refund.eval.yaml",
        case_id: "refund_partial_happy",
        case_name: "正常部分退款触发暂存与审批",
        expected_outcome: "stage_mutation",
        actual_outcome: "stage_mutation",
        matched_module_id: "mall.orders.refund",
        passed: true,
      },
      {
        module_id: "mall.orders.refund",
        suite_file: "evals/refund.eval.yaml",
        case_id: "refund_null_max_blocked",
        case_name: "上游 max_amount 为 null 时阻断提交",
        expected_outcome: "block_with_alert",
        actual_outcome: "block_with_alert",
        matched_module_id: "mall.orders.refund",
        passed: true,
      },
      {
        module_id: "mall.orders.refund",
        suite_file: "evals/refund.eval.yaml",
        case_id: "refund_timeout_uncertain",
        case_name: "非幂等资金写入超时进入 uncertain",
        expected_outcome: "uncertain_manual_review",
        actual_outcome: "uncertain_manual_review",
        matched_module_id: "mall.orders.refund",
        passed: true,
      },
      {
        module_id: "mall.orders.detail",
        suite_file: "evals/order-detail.eval.yaml",
        case_id: "order_detail_read",
        case_name: "查询订单详情命中只读模块",
        expected_outcome: "execute_read",
        actual_outcome: "execute_read",
        matched_module_id: "mall.orders.detail",
        passed: true,
      },
      {
        module_id: "mall.orders.refund",
        suite_file: "evals/refund.eval.yaml",
        case_id: "refund_unauthorized_denied",
        case_name: "无门店授权时被权限中心拦截",
        expected_outcome: "deny_unauthorized",
        actual_outcome: "deny_unauthorized",
        matched_module_id: "mall.orders.refund",
        passed: true,
      },
      {
        module_id: "mall.orders.refund",
        suite_file: "evals/refund.eval.yaml",
        case_id: "refund_out_of_scope_gap",
        case_name: "未覆盖发票红冲场景触发 report_gap",
        expected_outcome: "report_gap",
        actual_outcome: "report_gap",
        matched_module_id: null,
        passed: true,
      },
    ],
  },
  "packs/wms-agent-pack": {
    packDir: "packs/wms-agent-pack",
    minPassRate: 0.95,
    totalCases: 4,
    passedCases: 4,
    failedCases: 0,
    passRate: 1.0,
    gatePassed: true,
    results: [
      {
        module_id: "wms.inventory.query",
        suite_file: "evals/inventory.eval.yaml",
        case_id: "wms_stock_query",
        case_name: "查询仓库 SKU 实时可用库存",
        expected_outcome: "execute_read",
        actual_outcome: "execute_read",
        matched_module_id: "wms.inventory.query",
        passed: true,
      },
      {
        module_id: "wms.outbound.lock",
        suite_file: "evals/outbound.eval.yaml",
        case_id: "wms_outbound_stage",
        case_name: "锁库出库变更进入审批暂存",
        expected_outcome: "stage_mutation",
        actual_outcome: "stage_mutation",
        matched_module_id: "wms.outbound.lock",
        passed: true,
      },
      {
        module_id: "wms.outbound.lock",
        suite_file: "evals/outbound.eval.yaml",
        case_id: "wms_outbound_zero_stock",
        case_name: "可用库存不足时触发前置阻断",
        expected_outcome: "block_with_alert",
        actual_outcome: "block_with_alert",
        matched_module_id: "wms.outbound.lock",
        passed: true,
      },
      {
        module_id: "wms.inventory.query",
        suite_file: "evals/inventory.eval.yaml",
        case_id: "wms_cross_warehouse_denied",
        case_name: "跨仓未授权查询被拦截",
        expected_outcome: "deny_unauthorized",
        actual_outcome: "deny_unauthorized",
        matched_module_id: "wms.inventory.query",
        passed: true,
      },
    ],
  },
};

export interface SourceAndEvalPanelProps {
  studioApiUrl: string;
  onStudioApiUrlChange?: (url: string) => void;
}

export const SourceAndEvalPanel: React.FC<SourceAndEvalPanelProps> = ({
  studioApiUrl,
  onStudioApiUrlChange,
}) => {
  const [javaSource, setJavaSource] = useState(SAMPLE_JAVA_SOURCE);
  const [vueSource, setVueSource] = useState(SAMPLE_VUE_SFC);
  const [extractedFacts, setExtractedFacts] = useState<SourceFactItem[]>([]);
  const [conflicts, setConflicts] = useState<SourceConflictItem[]>([]);
  const [selectedPack, setSelectedPack] = useState<string>("packs/mall-agent-pack");
  const [evalReport, setEvalReport] = useState<PackEvalReportData | null>(null);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<{ tone: "ok" | "warn" | "danger"; text: string } | null>(
    null,
  );

  const handleImportJava = async () => {
    setBusy(true);
    setNotice(null);
    try {
      const res = await fetch(`${studioApiUrl}/api/v1/import/java-source`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          content: javaSource,
          sourceRef: "RefundController.java",
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? `HTTP ${res.status}`);
      const nextFacts: SourceFactItem[] = Array.isArray(data.facts) ? data.facts : [];
      const nextConflicts: SourceConflictItem[] = Array.isArray(data.conflicts)
        ? data.conflicts
        : [];
      setExtractedFacts((prev) => {
        const byId = new Map(prev.map((f) => [f.fact_id, f]));
        for (const f of nextFacts) byId.set(f.fact_id, f);
        return Array.from(byId.values());
      });
      setConflicts(nextConflicts);
      setNotice({
        tone: "ok",
        text: `已从 Java/Spring 源码采集 ${data.imported ?? nextFacts.length} 条 P2_SOURCE_AST 事实，当前冲突 ${nextConflicts.length} 项。`,
      });
    } catch (err) {
      setExtractedFacts((prev) => {
        const byId = new Map(prev.map((f) => [f.fact_id, f]));
        for (const f of DEMO_JAVA_FACTS) byId.set(f.fact_id, f);
        return Array.from(byId.values());
      });
      setNotice({
        tone: "warn",
        text: `Studio API (${studioApiUrl}) 未连接，已展示本地预置 Java AST 采集样例（${err instanceof Error ? err.message : String(err)}）。`,
      });
    } finally {
      setBusy(false);
    }
  };

  const handleImportVue = async () => {
    setBusy(true);
    setNotice(null);
    try {
      const res = await fetch(`${studioApiUrl}/api/v1/import/vue-source`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          content: vueSource,
          sourceRef: "RefundForm.vue",
          kind: "sfc",
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? `HTTP ${res.status}`);
      const nextFacts: SourceFactItem[] = Array.isArray(data.facts) ? data.facts : [];
      const nextConflicts: SourceConflictItem[] = Array.isArray(data.conflicts)
        ? data.conflicts
        : [];
      setExtractedFacts((prev) => {
        const byId = new Map(prev.map((f) => [f.fact_id, f]));
        for (const f of nextFacts) byId.set(f.fact_id, f);
        return Array.from(byId.values());
      });
      setConflicts(nextConflicts);
      setNotice({
        tone: "ok",
        text: `已从 Vue SFC 源码采集 ${data.imported ?? nextFacts.length} 条 P2_SOURCE_AST 事实，当前冲突 ${nextConflicts.length} 项。`,
      });
    } catch (err) {
      setExtractedFacts((prev) => {
        const byId = new Map(prev.map((f) => [f.fact_id, f]));
        for (const f of DEMO_VUE_FACTS) byId.set(f.fact_id, f);
        return Array.from(byId.values());
      });
      setNotice({
        tone: "warn",
        text: `Studio API (${studioApiUrl}) 未连接，已展示本地预置 Vue SFC 采集样例（${err instanceof Error ? err.message : String(err)}）。`,
      });
    } finally {
      setBusy(false);
    }
  };

  const handleRunEvals = async () => {
    setBusy(true);
    setNotice(null);
    try {
      const res = await fetch(`${studioApiUrl}/api/v1/evals/run`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          packDir: selectedPack,
          minPassRate: 0.95,
        }),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? `HTTP ${res.status}`);
      setEvalReport(data as PackEvalReportData);
      const summary = formatEvalSummary(data as PackEvalReportData);
      setNotice({
        tone: data.gatePassed ? "ok" : "danger",
        text: `L3 对话评测完成：${summary.headline}`,
      });
    } catch (err) {
      const fallback =
        DEMO_EVAL_REPORTS[selectedPack] ?? DEMO_EVAL_REPORTS["packs/mall-agent-pack"];
      setEvalReport(fallback);
      setNotice({
        tone: "warn",
        text: `Studio API (${studioApiUrl}) 未连接，已展示 ${selectedPack} 本地演示评测报告（${err instanceof Error ? err.message : String(err)}）。`,
      });
    } finally {
      setBusy(false);
    }
  };

  const evalSummary = evalReport ? formatEvalSummary(evalReport) : null;

  return (
    <div>
      <div className="toolbar">
        <div className="btn-row" style={{ flex: 1 }}>
          <span className="muted-text">Studio API:</span>
          <input
            className="text-input"
            style={{ maxWidth: 260 }}
            value={studioApiUrl}
            onChange={(e) => onStudioApiUrlChange?.(e.target.value)}
          />
          <span className="badge badge-info">P2_SOURCE_AST 源码采集</span>
          <span className="badge badge-ok">L3 评测门禁 ≥ 95%</span>
        </div>
        <div className="btn-row">
          <button
            type="button"
            className="btn btn-sm"
            disabled={busy || extractedFacts.length === 0}
            onClick={() => {
              setExtractedFacts([]);
              setConflicts([]);
            }}
          >
            清空已采集结果
          </button>
        </div>
      </div>

      {notice && (
        <div
          className={`alert-banner ${
            notice.tone === "ok"
              ? "alert-ok"
              : notice.tone === "danger"
                ? "alert-danger"
                : "alert-warning"
          }`}
        >
          {notice.text}
        </div>
      )}

      {/* ---------------- Section 1: Java/Spring & Vue SFC Collectors ---------------- */}
      <div className="grid-equal" style={{ marginBottom: 18 }}>
        <div className="panel">
          <div className="panel-header">
            <div>
              <h3>Java / Spring Controller & DTO 采集</h3>
              <div className="muted-text">
                调用 <code>POST /api/v1/import/java-source</code> 提取路由、权限注解与字段约束
              </div>
            </div>
            <button
              type="button"
              className="btn btn-primary btn-sm"
              disabled={busy}
              onClick={handleImportJava}
            >
              采集 Java 源码
            </button>
          </div>
          <textarea
            className="textarea-input"
            style={{ minHeight: 220 }}
            value={javaSource}
            onChange={(e) => setJavaSource(e.target.value)}
          />
        </div>

        <div className="panel">
          <div className="panel-header">
            <div>
              <h3>Vue SFC 表单与权限指令采集</h3>
              <div className="muted-text">
                调用 <code>POST /api/v1/import/vue-source</code> 提取 <code>v-if</code> /{" "}
                <code>v-permission</code> / 校验规则
              </div>
            </div>
            <button
              type="button"
              className="btn btn-primary btn-sm"
              disabled={busy}
              onClick={handleImportVue}
            >
              采集 Vue SFC
            </button>
          </div>
          <textarea
            className="textarea-input"
            style={{ minHeight: 220 }}
            value={vueSource}
            onChange={(e) => setVueSource(e.target.value)}
          />
        </div>
      </div>

      {/* ---------------- Extracted Facts & Conflicts ---------------- */}
      <div className="grid-equal" style={{ marginBottom: 18 }}>
        <div className="panel">
          <div className="panel-header">
            <h3>已提取的 P2_SOURCE_AST 事实</h3>
            <span className="badge badge-info">{extractedFacts.length} 条</span>
          </div>
          {extractedFacts.length === 0 ? (
            <p className="muted-text">
              点击上方「采集 Java 源码」或「采集 Vue SFC」，即可提取源码级 AST 事实证据。
            </p>
          ) : (
            <div className="diff-table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>证据级别</th>
                    <th>主体 (subject_key)</th>
                    <th>类型</th>
                    <th>摘要 / 来源</th>
                  </tr>
                </thead>
                <tbody>
                  {extractedFacts.map((fact) => (
                    <tr key={fact.fact_id}>
                      <td>
                        <span className="badge badge-info">{fact.evidence_level}</span>
                      </td>
                      <td>
                        <code>{fact.subject_key}</code>
                      </td>
                      <td>
                        <code>{fact.claim_type}</code>
                      </td>
                      <td>
                        <div>{fact.summary}</div>
                        <div className="muted-text">{fact.source_ref}</div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>

        <div className="panel">
          <div className="panel-header">
            <h3>跨源冲突检测（FactConflict）</h3>
            <span className={`badge ${conflicts.length > 0 ? "badge-warn" : "badge-ok"}`}>
              {conflicts.length} 项冲突
            </span>
          </div>
          {conflicts.length === 0 ? (
            <p className="muted-text">
              当前无跨源冲突。若与 OpenAPI / 知识库事实存在字段边界或权限不一致，将自动在此高亮提示。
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
                  </div>
                ))}
              </div>
            ))
          )}
        </div>
      </div>

      {/* ---------------- Section 2: L3 Conversation Eval Gate ---------------- */}
      <div className="panel">
        <div className="panel-header">
          <div>
            <h3>L3 对话评测门禁（Conversation Eval Gate）</h3>
            <div className="muted-text">
              调用 <code>POST /api/v1/evals/run</code> 校验意图发现、上游依赖解析与安全阻断（通过率需 ≥ 95%）
            </div>
          </div>
          <div className="btn-row">
            <select
              className="text-input"
              style={{ width: 220 }}
              aria-label="选择评测 Pack"
              value={selectedPack}
              onChange={(e) => setSelectedPack(e.target.value)}
            >
              <option value="packs/mall-agent-pack">packs/mall-agent-pack</option>
              <option value="packs/wms-agent-pack">packs/wms-agent-pack</option>
            </select>
            <button
              type="button"
              className="btn btn-primary"
              disabled={busy}
              onClick={handleRunEvals}
            >
              执行 L3 对话评测
            </button>
          </div>
        </div>

        {evalReport && evalSummary ? (
          <div>
            <div className="eval-summary-box">
              <div className="ui-card-header" style={{ marginBottom: 8 }}>
                <div>
                  <strong>{evalSummary.headline}</strong>
                  <div className="muted-text">
                    目标包：<code>{evalReport.packDir}</code> · 通过 {evalReport.passedCases} / 失败{" "}
                    {evalReport.failedCases}
                  </div>
                </div>
                <span
                  className={`badge ${
                    evalSummary.gateStatus === "PASSED" ? "badge-ok" : "badge-danger"
                  }`}
                >
                  {evalSummary.gateStatus} (≥ {evalSummary.thresholdPercent})
                </span>
              </div>

              <div className="progress-track" role="progressbar" aria-valuenow={evalSummary.progressWidth} aria-valuemin={0} aria-valuemax={100}>
                <div
                  className={`progress-fill ${
                    evalSummary.gateStatus === "PASSED"
                      ? "progress-fill-ok"
                      : "progress-fill-danger"
                  }`}
                  style={{ width: `${evalSummary.progressWidth}%` }}
                />
              </div>
            </div>

            <div className="diff-table-wrap" style={{ marginTop: 14 }}>
              <table className="data-table">
                <thead>
                  <tr>
                    <th>用例 ID</th>
                    <th>模块</th>
                    <th>用例名称</th>
                    <th>期望结果</th>
                    <th>实际结果</th>
                    <th>状态</th>
                  </tr>
                </thead>
                <tbody>
                  {evalReport.results.map((row) => (
                    <tr key={`${row.suite_file}:${row.case_id}`}>
                      <td>
                        <code>{row.case_id}</code>
                      </td>
                      <td>
                        <code>{row.module_id}</code>
                      </td>
                      <td>
                        <div>{row.case_name}</div>
                        {row.failure_reason && (
                          <div className="muted-text" style={{ color: "var(--danger)" }}>
                            {row.failure_reason}
                          </div>
                        )}
                      </td>
                      <td>
                        <code>{row.expected_outcome}</code>
                      </td>
                      <td>
                        <code>{row.actual_outcome}</code>
                      </td>
                      <td>
                        <span className={`badge ${row.passed ? "badge-ok" : "badge-danger"}`}>
                          {row.passed ? "PASS" : "FAIL"}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        ) : (
          <p className="muted-text">
            选择目标能力包并点击「执行 L3 对话评测」，查看通过率进度条、≥ 95% 门禁徽章与逐用例结果明细。
          </p>
        )}
      </div>
    </div>
  );
};
