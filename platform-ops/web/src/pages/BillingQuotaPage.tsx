import { useState } from 'react';
import { AlertOctagon, Check, Edit3, ShieldCheck, X } from 'lucide-react';
import type { PlatformApiClient } from '../api/platformClient';
import type {
  CircuitBreakerStatus,
  TenantUsageSummary,
  UsageSummaryResponse,
  VendorRole,
} from '../types/platform';
import { getRolePermissions } from '../utils/rbac';

interface BillingQuotaPageProps {
  client: PlatformApiClient;
  role: VendorRole;
  usage: UsageSummaryResponse | null;
  onRefresh: () => Promise<void>;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

interface ThresholdDraft {
  daily_budget_usd: number;
  monthly_budget_usd: number;
  daily_token_limit: number;
}

function ratioPercent(current: number, cap: number): number {
  if (cap <= 0) return 0;
  return Math.min(100, Math.round((current / cap) * 100));
}

function barTone(current: number, cap: number): 'ok' | 'near' | 'tripped' {
  if (cap <= 0) return 'ok';
  const r = current / cap;
  if (r >= 1) return 'tripped';
  if (r >= 0.8) return 'near';
  return 'ok';
}

function breakerBadgeClass(status: CircuitBreakerStatus): string {
  switch (status) {
    case 'TRIPPED_HARD_CUTOFF':
      return 'badge-red';
    case 'NEAR_LIMIT':
      return 'badge-amber';
    default:
      return 'badge-green';
  }
}

export function BillingQuotaPage({
  client,
  role,
  usage,
  onRefresh,
  onNotify,
}: BillingQuotaPageProps) {
  const perms = getRolePermissions(role);

  const [editingTenantId, setEditingTenantId] = useState<string | null>(null);
  const [draft, setDraft] = useState<ThresholdDraft>({
    daily_budget_usd: 100,
    monthly_budget_usd: 2500,
    daily_token_limit: 2_000_000,
  });
  const [savingId, setSavingId] = useState<string | null>(null);

  function startEdit(row: TenantUsageSummary) {
    setEditingTenantId(row.tenant_id);
    setDraft({
      daily_budget_usd: row.daily_budget_usd,
      monthly_budget_usd: row.monthly_budget_usd,
      daily_token_limit: row.daily_token_limit,
    });
  }

  async function saveThreshold(tenantId: string, tenantName: string) {
    if (!perms.canEditBudgets) {
      onNotify('error', `当前角色 (${role}) 无权编辑预算熔断阈值`);
      return;
    }
    setSavingId(tenantId);
    try {
      await client.updateTenant(tenantId, {
        daily_budget_usd: Number(draft.daily_budget_usd),
        monthly_budget_usd: Number(draft.monthly_budget_usd),
        daily_token_limit: Number(draft.daily_token_limit),
      });
      setEditingTenantId(null);
      await onRefresh();
      onNotify(
        'info',
        `已更新租户「${tenantName}」预算熔断阈值（日上限 $${draft.daily_budget_usd} / 月上限 $${draft.monthly_budget_usd}）`,
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '保存预算阈值失败');
    } finally {
      setSavingId(null);
    }
  }

  const rows = usage?.tenants ?? [];

  return (
    <section aria-label="Token 计量与预算熔断">
      <div className="page-header">
        <div>
          <h2 className="page-title">Token 计量与预算硬熔断 (Billing &amp; Circuit-Breaker)</h2>
          <p className="page-desc">
            按租户实时统计日/月 Token 消耗与美元成本，超额自动触发硬熔断拦截（HTTP 402/429 BUDGET_EXCEEDED），防止异常刷量爆账单。
          </p>
        </div>
        <span className="badge badge-green">
          <ShieldCheck size={13} />
          <span>零客户原始对话内容 · 仅汇总计量账本</span>
        </span>
      </div>

      <div className="kpi-grid">
        <div className="kpi-card">
          <div className="kpi-label">全平台今日累计 Tokens</div>
          <div className="kpi-value" data-testid="total-daily-tokens">
            {(usage?.total_daily_tokens ?? 0).toLocaleString()}
          </div>
          <div className="kpi-sub">仅汇总 Prompt + Completion 计数</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">全平台今日消耗 (USD)</div>
          <div className="kpi-value" data-testid="total-daily-usd">
            ${(usage?.total_daily_spend_usd ?? 0).toFixed(2)}
          </div>
          <div className="kpi-sub">按各上游模型 1K Token 单价实时核算</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">全平台本月消耗 (USD)</div>
          <div className="kpi-value" data-testid="total-monthly-usd">
            ${(usage?.total_monthly_spend_usd ?? 0).toFixed(2)}
          </div>
          <div className="kpi-sub">自然月度汇总成本</div>
        </div>
        <div className={`kpi-card ${(usage?.tripped_tenants ?? 0) > 0 ? 'danger' : ''}`}>
          <div className="kpi-label">已触发硬熔断租户</div>
          <div
            className="kpi-value"
            style={{ color: (usage?.tripped_tenants ?? 0) > 0 ? '#dc2626' : '#059669' }}
            data-testid="tripped-tenants-count"
          >
            {usage?.tripped_tenants ?? 0}
          </div>
          <div className="kpi-sub">
            预警租户 (NEAR_LIMIT): {usage?.near_limit_tenants ?? 0}
          </div>
        </div>
      </div>

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <AlertOctagon size={16} color="#dc2626" />
            <span>租户级消耗进度条与硬熔断阈值控制</span>
          </h3>
          <span className="badge badge-slate">
            {perms.canEditBudgets
              ? `当前角色 (${role}) 允许在线调整预算阈值`
              : '只读模式'}
          </span>
        </div>

        <div className="table-wrap">
          <table data-testid="billing-quota-table">
            <thead>
              <tr>
                <th>企业租户</th>
                <th>日 USD 消耗 / 预算上限</th>
                <th>月 USD 消耗 / 预算上限</th>
                <th>日 Token 用量 / 硬上限</th>
                <th>熔断状态 (Circuit-Breaker)</th>
                <th>阈值编辑</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => {
                const isEditing = editingTenantId === row.tenant_id;
                const dailyPct = ratioPercent(row.daily_spend_usd, row.daily_budget_usd);
                const monthlyPct = ratioPercent(row.monthly_spend_usd, row.monthly_budget_usd);
                const tokenPct = ratioPercent(row.daily_tokens, row.daily_token_limit);

                return (
                  <tr key={row.tenant_id} data-testid={`usage-row-${row.tenant_id}`}>
                    <td>
                      <div style={{ fontWeight: 600 }}>{row.tenant_name}</div>
                      <div className="mono" style={{ color: '#64748b', fontSize: 11 }}>
                        {row.tenant_id} · {row.request_count_24h.toLocaleString()} reqs/24h
                      </div>
                    </td>

                    <td style={{ minWidth: 190 }}>
                      <div className="mono">
                        ${row.daily_spend_usd.toFixed(2)} /{' '}
                        {isEditing ? (
                          <input
                            aria-label={`${row.tenant_id} 日预算上限 USD`}
                            type="number"
                            min={1}
                            step="1"
                            style={{ width: 78, padding: '2px 6px' }}
                            value={draft.daily_budget_usd}
                            onChange={(e) =>
                              setDraft((d) => ({
                                ...d,
                                daily_budget_usd: Number(e.target.value),
                              }))
                            }
                          />
                        ) : (
                          <strong>${row.daily_budget_usd.toFixed(2)}</strong>
                        )}
                      </div>
                      <div
                        className="progress-track"
                        role="progressbar"
                        aria-label={`${row.tenant_name} 日预算使用率`}
                        aria-valuenow={dailyPct}
                        aria-valuemin={0}
                        aria-valuemax={100}
                      >
                        <div
                          className={`progress-fill ${barTone(
                            row.daily_spend_usd,
                            row.daily_budget_usd,
                          )}`}
                          style={{ width: `${dailyPct}%` }}
                        />
                      </div>
                    </td>

                    <td style={{ minWidth: 190 }}>
                      <div className="mono">
                        ${row.monthly_spend_usd.toFixed(2)} /{' '}
                        {isEditing ? (
                          <input
                            aria-label={`${row.tenant_id} 月预算上限 USD`}
                            type="number"
                            min={1}
                            step="10"
                            style={{ width: 84, padding: '2px 6px' }}
                            value={draft.monthly_budget_usd}
                            onChange={(e) =>
                              setDraft((d) => ({
                                ...d,
                                monthly_budget_usd: Number(e.target.value),
                              }))
                            }
                          />
                        ) : (
                          <strong>${row.monthly_budget_usd.toFixed(2)}</strong>
                        )}
                      </div>
                      <div
                        className="progress-track"
                        role="progressbar"
                        aria-label={`${row.tenant_name} 月预算使用率`}
                        aria-valuenow={monthlyPct}
                        aria-valuemin={0}
                        aria-valuemax={100}
                      >
                        <div
                          className={`progress-fill ${barTone(
                            row.monthly_spend_usd,
                            row.monthly_budget_usd,
                          )}`}
                          style={{ width: `${monthlyPct}%` }}
                        />
                      </div>
                    </td>

                    <td style={{ minWidth: 195 }}>
                      <div className="mono">
                        {row.daily_tokens.toLocaleString()} /{' '}
                        {isEditing ? (
                          <input
                            aria-label={`${row.tenant_id} 日 Token 硬上限`}
                            type="number"
                            min={10000}
                            step="100000"
                            style={{ width: 100, padding: '2px 6px' }}
                            value={draft.daily_token_limit}
                            onChange={(e) =>
                              setDraft((d) => ({
                                ...d,
                                daily_token_limit: Number(e.target.value),
                              }))
                            }
                          />
                        ) : (
                          <strong>{row.daily_token_limit.toLocaleString()}</strong>
                        )}
                      </div>
                      <div
                        className="progress-track"
                        role="progressbar"
                        aria-label={`${row.tenant_name} 日 Token 使用率`}
                        aria-valuenow={tokenPct}
                        aria-valuemin={0}
                        aria-valuemax={100}
                      >
                        <div
                          className={`progress-fill ${barTone(
                            row.daily_tokens,
                            row.daily_token_limit,
                          )}`}
                          style={{ width: `${tokenPct}%` }}
                        />
                      </div>
                    </td>

                    <td>
                      <span
                        className={`badge ${breakerBadgeClass(row.circuit_breaker)}`}
                        data-testid={`breaker-status-${row.tenant_id}`}
                      >
                        {row.circuit_breaker}
                      </span>
                    </td>

                    <td>
                      {isEditing ? (
                        <div className="inline-actions">
                          <button
                            type="button"
                            className="btn btn-primary btn-sm"
                            disabled={savingId === row.tenant_id}
                            onClick={() => saveThreshold(row.tenant_id, row.tenant_name)}
                            data-testid={`save-budget-${row.tenant_id}`}
                          >
                            <Check size={13} />
                            <span>保存</span>
                          </button>
                          <button
                            type="button"
                            className="btn btn-secondary btn-sm"
                            onClick={() => setEditingTenantId(null)}
                          >
                            <X size={13} />
                            <span>取消</span>
                          </button>
                        </div>
                      ) : (
                        <button
                          type="button"
                          className="btn btn-secondary btn-sm"
                          disabled={!perms.canEditBudgets}
                          onClick={() => startEdit(row)}
                          data-testid={`edit-budget-${row.tenant_id}`}
                        >
                          <Edit3 size={13} />
                          <span>调整阈值</span>
                        </button>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </div>
    </section>
  );
}
