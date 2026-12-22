import React, { useCallback, useEffect, useMemo, useState } from "react";

export type RadarSeverity = "BREAKING" | "ADVISORY" | "INFO";
export type RadarAlertStatus = "open" | "acknowledged" | "resolved";

export interface RadarAlertItem {
  alert_id: string;
  repo: string;
  commit_sha: string;
  commit_message?: string;
  severity: RadarSeverity;
  status: RadarAlertStatus;
  summary: string;
  affected_modules: string[];
  notified_owners: string[];
  created_at: string;
}

export interface RadarAlertSummary {
  total: number;
  breakingOpen: number;
  advisoryOpen: number;
  resolvedCount: number;
  needsReviewModules: string[];
}

export interface ObservabilitySummary {
  discovery_hit_count: number;
  discovery_hit_rate: number;
  unauthorized_blocked_count: number;
  approval_pass_rate: number;
  approval_total: number;
  uncertain_alert_count: number;
}

export interface GapTicketItem {
  gap_id: string;
  system_id: string;
  utterance: string;
  expected_capability: string;
  reporter_id: string;
  status: "open" | "triaged" | "resolved";
  created_at: string;
}

/**
 * Pure helper to aggregate Change Radar alerts into open breaking/advisory counts
 * and deduplicated modules requiring review.
 */
export function summarizeRadarAlerts(alerts: RadarAlertItem[]): RadarAlertSummary {
  let breakingOpen = 0;
  let advisoryOpen = 0;
  let resolvedCount = 0;
  const reviewModulesSet = new Set<string>();

  for (const alert of alerts) {
    if (alert.status === "resolved") {
      resolvedCount += 1;
      continue;
    }

    const sev = String(alert.severity).toUpperCase();
    if (sev === "BREAKING") {
      breakingOpen += 1;
    } else if (sev === "ADVISORY") {
      advisoryOpen += 1;
    }

    for (const mod of alert.affected_modules ?? []) {
      const trimmed = mod.trim();
      if (trimmed) reviewModulesSet.add(trimmed);
    }
  }

  return {
    total: alerts.length,
    breakingOpen,
    advisoryOpen,
    resolvedCount,
    needsReviewModules: Array.from(reviewModulesSet),
  };
}

const DEMO_RADAR_ALERTS: RadarAlertItem[] = [
  {
    alert_id: "radar_demo_001",
    repo: "company/mall-backend",
    commit_sha: "a91c4e2",
    commit_message: "feat(refund)!: tighten max_amount check and require reason_code enum v2",
    severity: "BREAKING",
    status: "open",
    summary:
      "RefundController 请求体中 reason_code 枚举值调整且移除旧字段 legacy_reason，影响 mall.orders.refund 契约。",
    affected_modules: ["mall.orders.refund"],
    notified_owners: ["@fde_zhang", "@mall_li"],
    created_at: "2026-12-22T14:20:00Z",
  },
  {
    alert_id: "radar_demo_002",
    repo: "company/mall-frontend",
    commit_sha: "7d3b10f",
    commit_message: "chore(order-detail): add optional logistics_channel display badge",
    severity: "ADVISORY",
    status: "acknowledged",
    summary: "OrderDetail.vue 新增可选展示字段 logistics_channel，无破坏性字段删改。",
    affected_modules: ["mall.orders.detail"],
    notified_owners: ["@fde_zhang"],
    created_at: "2026-12-22T11:05:00Z",
  },
];

const DEMO_OBSERVABILITY_SUMMARY: ObservabilitySummary = {
  discovery_hit_count: 142,
  discovery_hit_rate: 0.964,
  unauthorized_blocked_count: 9,
  approval_pass_rate: 0.912,
  approval_total: 34,
  uncertain_alert_count: 1,
};

const DEMO_GAP_TICKETS: GapTicketItem[] = [
  {
    gap_id: "gap_demo_001",
    system_id: "mall",
    utterance: "帮我把订单 ORD-20261222-009 的电子发票做红冲重开",
    expected_capability: "商家电子发票红冲与重开能力（需审批）",
    reporter_id: "u_manager_01",
    status: "open",
    created_at: "2026-12-22T13:40:00Z",
  },
  {
    gap_id: "gap_demo_002",
    system_id: "wms",
    utterance: "查询华东仓近 7 天效期预警 SKU 清单",
    expected_capability: "WMS 效期临期库存只读查询",
    reporter_id: "u_wms_ops_02",
    status: "triaged",
    created_at: "2026-12-22T10:15:00Z",
  },
];

function normalizeAlert(raw: Record<string, unknown>): RadarAlertItem {
  const sevRaw = String(raw.severity ?? "ADVISORY").toUpperCase();
  const severity: RadarSeverity =
    sevRaw === "BREAKING" ? "BREAKING" : sevRaw === "INFO" ? "INFO" : "ADVISORY";
  const statusRaw = String(raw.status ?? "open").toLowerCase();
  const status: RadarAlertStatus =
    statusRaw === "resolved"
      ? "resolved"
      : statusRaw === "acknowledged" || statusRaw === "acked"
        ? "acknowledged"
        : "open";

  const affectedRaw = raw.affected_modules ?? raw.affectedModules ?? raw.modules;
  const affected_modules = Array.isArray(affectedRaw)
    ? affectedRaw.map((m) => String(m))
    : typeof raw.module_id === "string"
      ? [raw.module_id]
      : [];

  const ownersRaw = raw.notified_owners ?? raw.notifiedOwners ?? raw.owners;
  const notified_owners = Array.isArray(ownersRaw) ? ownersRaw.map((o) => String(o)) : [];

  return {
    alert_id: String(raw.alert_id ?? raw.id ?? `radar_${Date.now()}`),
    repo: String(raw.repo ?? raw.repository ?? "company/mall-backend"),
    commit_sha: String(raw.commit_sha ?? raw.commitSha ?? raw.commit ?? "unknown"),
    commit_message: raw.commit_message ? String(raw.commit_message) : undefined,
    severity,
    status,
    summary: String(raw.summary ?? raw.description ?? raw.message ?? "检测到上游接口或字段变更"),
    affected_modules,
    notified_owners,
    created_at: String(raw.created_at ?? raw.createdAt ?? new Date().toISOString()),
  };
}

function normalizeSummary(raw: Record<string, unknown>): ObservabilitySummary {
  return {
    discovery_hit_count: Number(
      raw.discovery_hit_count ?? raw.discoveryHits ?? raw.discovery_hits ?? 0,
    ),
    discovery_hit_rate: Number(
      raw.discovery_hit_rate ?? raw.discoveryHitRate ?? 0,
    ),
    unauthorized_blocked_count: Number(
      raw.unauthorized_blocked_count ??
        raw.unauthorizedBlocked ??
        raw.auth_denied_count ??
        0,
    ),
    approval_pass_rate: Number(
      raw.approval_pass_rate ?? raw.approvalPassRate ?? 0,
    ),
    approval_total: Number(raw.approval_total ?? raw.approvalTotal ?? 0),
    uncertain_alert_count: Number(
      raw.uncertain_alert_count ?? raw.uncertainAlerts ?? raw.uncertain_count ?? 0,
    ),
  };
}

function normalizeGap(raw: Record<string, unknown>): GapTicketItem {
  const statusRaw = String(raw.status ?? "open").toLowerCase();
  const status: "open" | "triaged" | "resolved" =
    statusRaw === "resolved" ? "resolved" : statusRaw === "triaged" ? "triaged" : "open";
  return {
    gap_id: String(raw.gap_id ?? raw.id ?? `gap_${Date.now()}`),
    system_id: String(raw.system_id ?? raw.systemId ?? "mall"),
    utterance: String(raw.utterance ?? raw.query ?? raw.user_request ?? ""),
    expected_capability: String(
      raw.expected_capability ?? raw.expectedCapability ?? raw.description ?? "",
    ),
    reporter_id: String(raw.reporter_id ?? raw.reporterId ?? "fde_desktop_user"),
    status,
    created_at: String(raw.created_at ?? raw.createdAt ?? new Date().toISOString()),
  };
}

export interface RadarAndMetricsPanelProps {
  studioApiUrl: string;
  onStudioApiUrlChange?: (url: string) => void;
}

export const RadarAndMetricsPanel: React.FC<RadarAndMetricsPanelProps> = ({
  studioApiUrl,
  onStudioApiUrlChange,
}) => {
  const [alerts, setAlerts] = useState<RadarAlertItem[]>(DEMO_RADAR_ALERTS);
  const [summary, setSummary] = useState<ObservabilitySummary>(DEMO_OBSERVABILITY_SUMMARY);
  const [gaps, setGaps] = useState<GapTicketItem[]>(DEMO_GAP_TICKETS);
  const [demoMode, setDemoMode] = useState<boolean>(false);
  const [busy, setBusy] = useState<boolean>(false);
  const [notice, setNotice] = useState<{ tone: "ok" | "warn" | "danger"; text: string } | null>(
    null,
  );

  // Gap submission form state
  const [gapSystemId, setGapSystemId] = useState("mall");
  const [gapUtterance, setGapUtterance] = useState("");
  const [gapExpected, setGapExpected] = useState("");
  const [gapReporter, setGapReporter] = useState("u_manager_01");

  const radarSummary = useMemo(() => summarizeRadarAlerts(alerts), [alerts]);

  const syncFromStudioApi = useCallback(
    async (silent = false) => {
      setBusy(true);
      if (!silent) setNotice(null);
      try {
        const [alertsRes, summaryRes, gapsRes] = await Promise.all([
          fetch(`${studioApiUrl}/api/v1/radar/alerts`),
          fetch(`${studioApiUrl}/api/v1/observability/summary`),
          fetch(`${studioApiUrl}/api/v1/observability/gaps`),
        ]);

        if (!alertsRes.ok && !summaryRes.ok && !gapsRes.ok) {
          throw new Error(`HTTP ${alertsRes.status} / ${summaryRes.status}`);
        }

        if (alertsRes.ok) {
          const data = await alertsRes.json();
          const list = Array.isArray(data) ? data : (data.alerts ?? []);
          setAlerts(list.map((item: Record<string, unknown>) => normalizeAlert(item)));
        }

        if (summaryRes.ok) {
          const data = await summaryRes.json();
          setSummary(normalizeSummary((data.summary ?? data) as Record<string, unknown>));
        }

        if (gapsRes.ok) {
          const data = await gapsRes.json();
          const list = Array.isArray(data) ? data : (data.gaps ?? data.tickets ?? []);
          setGaps(list.map((item: Record<string, unknown>) => normalizeGap(item)));
        }

        setDemoMode(false);
        if (!silent) {
          setNotice({ tone: "ok", text: `已同步变更雷达与运行观测数据 (${studioApiUrl})` });
        }
      } catch (err) {
        setDemoMode(true);
        if (!silent) {
          setNotice({
            tone: "warn",
            text: `无法连接 Studio API (${studioApiUrl})，已切换至本地演示回退数据（${err instanceof Error ? err.message : String(err)}）。`,
          });
        }
      } finally {
        setBusy(false);
      }
    },
    [studioApiUrl],
  );

  useEffect(() => {
    void syncFromStudioApi(true);
  }, [syncFromStudioApi]);

  const handleSimulateBreakingCommit = async () => {
    setBusy(true);
    setNotice(null);
    const sha = Math.random().toString(16).slice(2, 9);
    const payload = {
      repo: "company/mall-backend",
      commit_sha: sha,
      commit_message:
        "feat(refund)!: rename refund_amount to refund_amount_cents and drop legacy partial flag",
      changed_files: [
        "src/main/java/com/mall/extend/refund/RefundController.java",
        "src/main/java/com/mall/extend/refund/MerchantRefundRequest.java",
      ],
      diff: "- private BigDecimal refund_amount;\n+ private Long refund_amount_cents;",
    };

    try {
      const res = await fetch(`${studioApiUrl}/api/v1/radar/analyze`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? `HTTP ${res.status}`);

      const createdList = Array.isArray(data.alerts)
        ? data.alerts
        : data.alert
          ? [data.alert]
          : [data];
      const normalized = createdList.map((a: Record<string, unknown>) => normalizeAlert(a));
      setAlerts((prev) => {
        const existingIds = new Set(normalized.map((n: RadarAlertItem) => n.alert_id));
        return [...normalized, ...prev.filter((p) => !existingIds.has(p.alert_id))];
      });
      setDemoMode(false);
      setNotice({
        tone: "danger",
        text: `已检测到 company/mall-backend 破坏性提交 (${sha})，已通知模块负责人并标记待复核。`,
      });
    } catch {
      const simulated: RadarAlertItem = {
        alert_id: `radar_sim_${sha}`,
        repo: payload.repo,
        commit_sha: sha,
        commit_message: payload.commit_message,
        severity: "BREAKING",
        status: "open",
        summary:
          "检测到字段 refund_amount 被重命名为 refund_amount_cents（单位变更），已标记 mall.orders.refund 为 needs_review。",
        affected_modules: ["mall.orders.refund"],
        notified_owners: ["@fde_zhang", "@mall_li"],
        created_at: new Date().toISOString(),
      };
      setAlerts((prev) => [simulated, ...prev]);
      setDemoMode(true);
      setNotice({
        tone: "warn",
        text: `演示模式：已模拟 company/mall-backend 破坏性变更告警 (${sha})。`,
      });
    } finally {
      setBusy(false);
    }
  };

  const handleAlertTransition = async (alertId: string, action: "ack" | "resolve") => {
    setBusy(true);
    setNotice(null);
    const nextStatus: RadarAlertStatus = action === "ack" ? "acknowledged" : "resolved";
    try {
      const res = await fetch(
        `${studioApiUrl}/api/v1/radar/alerts/${encodeURIComponent(alertId)}/${action}`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            actor_id: "fde_desktop_user",
            note: action === "ack" ? "已在桌面端确认变更影响" : "已同步更新模块契约并关闭告警",
          }),
        },
      );
      if (!res.ok) {
        const data = await res.json().catch(() => ({}));
        throw new Error(data.message ?? data.error ?? `HTTP ${res.status}`);
      }
      setAlerts((prev) =>
        prev.map((a) => (a.alert_id === alertId ? { ...a, status: nextStatus } : a)),
      );
      setNotice({
        tone: "ok",
        text: `告警 ${alertId} 已${action === "ack" ? "确认" : "解决"}。`,
      });
    } catch {
      setAlerts((prev) =>
        prev.map((a) => (a.alert_id === alertId ? { ...a, status: nextStatus } : a)),
      );
      setDemoMode(true);
      setNotice({
        tone: "warn",
        text: `演示模式：已在本地将告警 ${alertId} 更新为 ${nextStatus}。`,
      });
    } finally {
      setBusy(false);
    }
  };

  const handleSubmitGap = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!gapUtterance.trim()) return;
    setBusy(true);
    setNotice(null);
    const payload = {
      system_id: gapSystemId,
      utterance: gapUtterance.trim(),
      expected_capability: gapExpected.trim() || "待 FDE 评估补充能力模块",
      reporter_id: gapReporter.trim() || "fde_desktop_user",
    };

    try {
      const res = await fetch(`${studioApiUrl}/api/v1/observability/gaps`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message ?? data.error ?? `HTTP ${res.status}`);
      const created = normalizeGap((data.gap ?? data.ticket ?? data) as Record<string, unknown>);
      setGaps((prev) => [created, ...prev]);
      setGapUtterance("");
      setGapExpected("");
      setDemoMode(false);
      setNotice({ tone: "ok", text: `已提交缺口工单 ${created.gap_id}` });
    } catch {
      const localGap: GapTicketItem = {
        gap_id: `gap_local_${Date.now().toString().slice(-5)}`,
        ...payload,
        status: "open",
        created_at: new Date().toISOString(),
      };
      setGaps((prev) => [localGap, ...prev]);
      setGapUtterance("");
      setGapExpected("");
      setDemoMode(true);
      setNotice({
        tone: "warn",
        text: `演示模式：已在本地记录缺口工单 ${localGap.gap_id}。`,
      });
    } finally {
      setBusy(false);
    }
  };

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
          <button
            type="button"
            className="btn btn-sm"
            disabled={busy}
            onClick={() => void syncFromStudioApi(false)}
          >
            刷新雷达与观测数据
          </button>
          {demoMode && <span className="badge badge-warn">本地演示回退模式</span>}
        </div>
        <div className="btn-row">
          <button
            type="button"
            className="btn btn-danger"
            disabled={busy}
            onClick={handleSimulateBreakingCommit}
          >
            模拟 company/mall-backend 破坏性提交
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

      {/* ---------------- Section 1: Observability KPI Summary Cards ---------------- */}
      <div className="kpi-grid" style={{ marginBottom: 18 }}>
        <div className="kpi-card">
          <div className="kpi-label">发现命中（Discovery Hit）</div>
          <div className="kpi-value">{summary.discovery_hit_count}</div>
          <div className="kpi-sub">
            命中率 <strong>{(summary.discovery_hit_rate * 100).toFixed(1)}%</strong>
          </div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">无权拦截（Auth Denied）</div>
          <div className="kpi-value">{summary.unauthorized_blocked_count}</div>
          <div className="kpi-sub">由授权中心 + 网关双层拦截</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">审批通过率（Approval Pass）</div>
          <div className="kpi-value">{(summary.approval_pass_rate * 100).toFixed(1)}%</div>
          <div className="kpi-sub">累计审批单 {summary.approval_total} 笔</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">
            <code>uncertain</code> 告警
          </div>
          <div
            className="kpi-value"
            style={{
              color: summary.uncertain_alert_count > 0 ? "var(--danger)" : "var(--ok)",
            }}
          >
            {summary.uncertain_alert_count}
          </div>
          <div className="kpi-sub">非幂等写超时人工对账队列</div>
        </div>
      </div>

      {/* ---------------- Section 2: Upstream Change Radar ---------------- */}
      <div className="panel" style={{ marginBottom: 18 }}>
        <div className="panel-header">
          <div>
            <h3>上游变更雷达（Change Radar）</h3>
            <div className="muted-text">
              监控上游业务仓库提交，自动分级 <code>BREAKING</code> / <code>ADVISORY</code> 并通知负责人
            </div>
          </div>
          <div className="btn-row">
            <span className="badge badge-danger">BREAKING 待处理: {radarSummary.breakingOpen}</span>
            <span className="badge badge-warn">ADVISORY 待处理: {radarSummary.advisoryOpen}</span>
            <span className="badge badge-info">
              待复核模块: {radarSummary.needsReviewModules.length}
            </span>
          </div>
        </div>

        {radarSummary.needsReviewModules.length > 0 && (
          <div className="alert-banner alert-warning" style={{ marginBottom: 12 }}>
            <strong>待复核模块（needs_review）：</strong>
            <p>{radarSummary.needsReviewModules.join("、")}</p>
          </div>
        )}

        {alerts.length === 0 ? (
          <p className="muted-text">暂无上游变更告警。</p>
        ) : (
          <div className="form-fields">
            {alerts.map((alert) => {
              const isBreaking = alert.severity === "BREAKING";
              const isResolved = alert.status === "resolved";
              return (
                <div
                  key={alert.alert_id}
                  className={`radar-card ${
                    isResolved
                      ? ""
                      : isBreaking
                        ? "radar-card-breaking"
                        : "radar-card-advisory"
                  }`}
                >
                  <div className="ui-card-header" style={{ marginBottom: 8 }}>
                    <div className="btn-row">
                      <span
                        className={`badge ${
                          isBreaking
                            ? "badge-danger"
                            : alert.severity === "ADVISORY"
                              ? "badge-warn"
                              : "badge-info"
                        }`}
                      >
                        {alert.severity}
                      </span>
                      <span
                        className={`badge ${
                          alert.status === "resolved"
                            ? "badge-ok"
                            : alert.status === "acknowledged"
                              ? "badge-info"
                              : "badge-warn"
                        }`}
                      >
                        {alert.status}
                      </span>
                      <strong>
                        <code>{alert.repo}</code> @ <code>{alert.commit_sha}</code>
                      </strong>
                    </div>

                    <div className="btn-row">
                      <button
                        type="button"
                        className="btn btn-sm"
                        disabled={busy || alert.status !== "open"}
                        onClick={() => handleAlertTransition(alert.alert_id, "ack")}
                      >
                        确认
                      </button>
                      <button
                        type="button"
                        className="btn btn-primary btn-sm"
                        disabled={busy || isResolved}
                        onClick={() => handleAlertTransition(alert.alert_id, "resolve")}
                      >
                        解决
                      </button>
                    </div>
                  </div>

                  <p style={{ margin: "0 0 8px" }}>{alert.summary}</p>

                  <div className="btn-row muted-text">
                    <span>
                      影响模块：
                      {alert.affected_modules.length > 0
                        ? alert.affected_modules.map((m) => (
                            <code key={m} style={{ marginRight: 6 }}>
                              {m}
                            </code>
                          ))
                        : "—"}
                    </span>
                    <span>
                      通知负责人：
                      {alert.notified_owners.length > 0 ? alert.notified_owners.join(", ") : "—"}
                    </span>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* ---------------- Section 3: Gap Ticket Pool (report_gap) ---------------- */}
      <div className="grid-equal">
        <div className="panel">
          <div className="panel-header">
            <h3>提交能力缺口工单（report_gap）</h3>
            <span className="badge badge-info">POST /api/v1/observability/gaps</span>
          </div>
          <form className="form-fields" onSubmit={handleSubmitGap}>
            <div className="grid-equal">
              <div className="form-field">
                <label className="field-label">所属系统</label>
                <select
                  className="text-input"
                  value={gapSystemId}
                  onChange={(e) => setGapSystemId(e.target.value)}
                >
                  <option value="mall">mall（商城系统）</option>
                  <option value="wms">wms（仓储系统）</option>
                  <option value="erp">erp（进销存）</option>
                </select>
              </div>
              <div className="form-field">
                <label className="field-label">上报人 ID</label>
                <input
                  className="text-input"
                  value={gapReporter}
                  onChange={(e) => setGapReporter(e.target.value)}
                />
              </div>
            </div>

            <div className="form-field">
              <label className="field-label">
                用户原始诉求（utterance） <span className="required-star">*</span>
              </label>
              <input
                className="text-input"
                placeholder="例：帮我批量导出本周已退款订单对账单"
                value={gapUtterance}
                onChange={(e) => setGapUtterance(e.target.value)}
                required
              />
            </div>

            <div className="form-field">
              <label className="field-label">期望补充的能力描述</label>
              <input
                className="text-input"
                placeholder="例：只读导出模块，支持按门店和时间区间筛选"
                value={gapExpected}
                onChange={(e) => setGapExpected(e.target.value)}
              />
            </div>

            <div className="card-actions" style={{ marginTop: 4 }}>
              <button
                type="submit"
                className="btn btn-primary"
                disabled={busy || !gapUtterance.trim()}
              >
                提交 report_gap 工单
              </button>
            </div>
          </form>
        </div>

        <div className="panel">
          <div className="panel-header">
            <h3>能力缺口工单池</h3>
            <span className="badge badge-info">{gaps.length} 条</span>
          </div>
          {gaps.length === 0 ? (
            <p className="muted-text">暂无缺口工单。</p>
          ) : (
            <div className="diff-table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>工单号</th>
                    <th>系统</th>
                    <th>原始诉求 / 期望能力</th>
                    <th>状态</th>
                  </tr>
                </thead>
                <tbody>
                  {gaps.map((g) => (
                    <tr key={g.gap_id}>
                      <td>
                        <code>{g.gap_id}</code>
                      </td>
                      <td>
                        <code>{g.system_id}</code>
                      </td>
                      <td>
                        <div>{g.utterance}</div>
                        <div className="muted-text">{g.expected_capability}</div>
                      </td>
                      <td>
                        <span
                          className={`badge ${
                            g.status === "resolved"
                              ? "badge-ok"
                              : g.status === "triaged"
                                ? "badge-info"
                                : "badge-warn"
                          }`}
                        >
                          {g.status}
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
