import React, { useEffect, useState } from 'react';
import type {
  ActionKind,
  LiveVerifyCapabilityRequest,
  LiveVerifyCapabilityResponse,
  VerifyEnv,
} from '../../types/workbench/ir';
import type { SideEffectClass, StagingAuthProfile } from '../../types/workbench/enrollment';

export interface LiveVerifyRunnerProps {
  packDir: string;
  capabilityId: string;
  actionKind: ActionKind;
  sideEffectClass?: SideEffectClass;
  postReadOnlyConfirmed?: boolean;
  stagingProfile?: StagingAuthProfile | null;
  defaultAllowedHosts?: string[];
  onChangePostReadOnlyConfirmed?: (confirmed: boolean) => void;
  onRunLiveVerify: (req: LiveVerifyCapabilityRequest) => Promise<LiveVerifyCapabilityResponse>;
  onReceiptPromoted?: (res: LiveVerifyCapabilityResponse) => void;
}

function formatMappedCellValue(value: unknown): string {
  if (value === undefined) return '—';
  if (value === null) return 'null';
  if (typeof value === 'string' || typeof value === 'boolean' || typeof value === 'number') {
    return String(value);
  }
  try { return JSON.stringify(value); } catch { return String(value); }
}

/**
 * Whitelisted staging/dev Live Verification Runner (Spec Kit 006/008):
 * Injects local staging auth profile, enforces 3-state POST read-only human confirmation,
 * and renders Raw -> Mapped reconciliation rows + scope-bound receipt metadata.
 */
export const LiveVerifyRunner: React.FC<LiveVerifyRunnerProps> = ({
  packDir,
  capabilityId,
  actionKind,
  sideEffectClass,
  postReadOnlyConfirmed = false,
  stagingProfile = null,
  defaultAllowedHosts = ['test.internal'],
  onChangePostReadOnlyConfirmed,
  onRunLiveVerify,
  onReceiptPromoted,
}) => {
  const [env, setEnv] = useState<VerifyEnv>(stagingProfile?.env ?? 'staging');
  const [hostsText, setHostsText] = useState(() =>
    (stagingProfile?.allowedTestHosts?.length
      ? stagingProfile.allowedTestHosts
      : defaultAllowedHosts
    ).join(', '),
  );
  const [inputJson, setInputJson] = useState('{}');
  const [confirmWrite, setConfirmWrite] = useState(false);
  const [localPostConfirm, setLocalPostConfirm] = useState(postReadOnlyConfirmed);
  const [busy, setBusy] = useState(false);
  const [lastResult, setLastResult] = useState<LiveVerifyCapabilityResponse | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setLocalPostConfirm(postReadOnlyConfirmed);
  }, [postReadOnlyConfirmed]);

  useEffect(() => {
    if (stagingProfile?.env) setEnv(stagingProfile.env);
    if (stagingProfile?.allowedTestHosts?.length) {
      setHostsText(stagingProfile.allowedTestHosts.join(', '));
    }
  }, [stagingProfile]);

  const needsPostConfirm =
    actionKind === 'query' && sideEffectClass === 'unknown_needs_review';
  const effectivePostConfirmed = onChangePostReadOnlyConfirmed
    ? postReadOnlyConfirmed
    : localPostConfirm;

  const run = async () => {
    setBusy(true);
    setError(null);
    try {
      const allowedTestHosts = hostsText
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await onRunLiveVerify({
        packDir,
        capabilityId,
        env,
        allowedTestHosts,
        inputJson,
        confirmWrite: actionKind === 'mutation' ? confirmWrite : false,
        postReadOnlyConfirmed: needsPostConfirm ? effectivePostConfirmed : undefined,
        useStagingProfile: Boolean(stagingProfile),
      });
      setLastResult(res);
      if (res.promoted) {
        onReceiptPromoted?.(res);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const disabled =
    busy ||
    (actionKind === 'mutation' && !confirmWrite) ||
    (needsPostConfirm && !effectivePostConfirmed);

  return (
    <section
      aria-label="白名单真机验真运行器"
      data-testid="live-verify-runner"
      style={{
        border: '1px solid #cbd5e1',
        background: '#ffffff',
        color: '#0f172a',
        borderRadius: 10,
        padding: 12,
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 6 }}>
        <strong style={{ fontSize: 13, color: '#0f172a' }}>真机实跑验真 · {capabilityId}</strong>
        <span className="small" style={{ color: '#475569' }}>
          {stagingProfile
            ? `已自动挂载本机 ${stagingProfile.env} 鉴权档案（不入 Git）`
            : '仅限 dev / staging 白名单测站（严禁 prod）'}
        </span>
      </div>

      <div style={{ display: 'flex', gap: 10, flexWrap: 'wrap', alignItems: 'center' }}>
        <label className="small" style={{ color: '#0f172a' }}>
          测试环境：
          <select
            data-testid="live-verify-env"
            value={env}
            onChange={(e) => setEnv(e.target.value as VerifyEnv)}
            style={{ background: '#ffffff', color: '#0f172a', border: '1px solid #cbd5e1', borderRadius: 6, padding: '4px 6px' }}
          >
            <option value="dev">dev</option>
            <option value="staging">staging</option>
          </select>
        </label>
        <label className="small" style={{ flex: 1, color: '#0f172a' }}>
          允许主机白名单：
          <input
            data-testid="live-verify-hosts"
            value={hostsText}
            onChange={(e) => setHostsText(e.target.value)}
            style={{ width: '100%', padding: '4px 6px', background: '#ffffff', color: '#0f172a', border: '1px solid #cbd5e1', borderRadius: 6 }}
          />
        </label>
      </div>

      <label className="small" style={{ display: 'flex', flexDirection: 'column', gap: 4, color: '#0f172a' }}>
        <span>试跑入参 JSON（写操作可附带 expected 回读预期字段）</span>
        <textarea
          data-testid="live-verify-input"
          rows={3}
          value={inputJson}
          onChange={(e) => setInputJson(e.target.value)}
          style={{ fontFamily: 'monospace', fontSize: 12, padding: 8, background: '#f8fafc', color: '#0f172a', border: '1px solid #cbd5e1', borderRadius: 6 }}
        />
      </label>

      {needsPostConfirm && (
        <label
          data-testid="live-verify-post-readonly-guard"
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 6,
            fontSize: 12,
            background: '#fffbeb',
            border: '1px solid #f59e0b',
            borderRadius: 6,
            padding: '6px 8px',
          }}
        >
          <input
            type="checkbox"
            data-testid="live-verify-post-readonly-checkbox"
            checked={effectivePostConfirmed}
            onChange={(e) => {
              const checked = e.target.checked;
              setLocalPostConfirm(checked);
              onChangePostReadOnlyConfirmed?.(checked);
            }}
          />
          我已人工核实该 POST 接口仅用于只读查询，允许向白名单测试站发起只读探针
        </label>
      )}

      {actionKind === 'mutation' && (
        <label style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 12 }}>
          <input
            type="checkbox"
            data-testid="live-verify-confirm-write"
            checked={confirmWrite}
            onChange={(e) => setConfirmWrite(e.target.checked)}
          />
          确认向白名单测试环境执行真实写入并触发独立权威回读全键核验
        </label>
      )}

      <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
        <button
          type="button"
          className="btn-sm"
          data-testid="live-verify-run-btn"
          disabled={disabled}
          onClick={run}
        >
          {busy ? '真机验真中...' : '运行白名单真机验真'}
        </button>
      </div>

      {error && (
        <div role="alert" data-testid="live-verify-error" style={{ color: '#dc2626', fontSize: 12 }}>
          {error}
        </div>
      )}

      {lastResult && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <div
            data-testid="live-verify-result"
            style={{
              fontSize: 12,
              padding: 8,
              borderRadius: 6,
              background: lastResult.promoted ? 'rgba(22,163,74,0.08)' : 'rgba(220,38,38,0.08)',
              color: lastResult.promoted ? '#15803d' : '#b91c1c',
            }}
          >
            {lastResult.promoted
              ? `已晋升 runtime_validated（回执 ${lastResult.receipt?.receiptId ?? ''}）`
              : `未晋升（${lastResult.blockingReason ?? '验真未通过'}）`}
            {lastResult.receiptScope && (
              <div data-testid="live-verify-receipt-scope" className="mono" style={{ fontSize: 11, marginTop: 4 }}>
                scope: actor={lastResult.receiptScope.actor} · role={lastResult.receiptScope.role} · tenant=
                {lastResult.receiptScope.tenantId} · env={lastResult.receiptScope.env} · origin=
                {lastResult.receiptScope.attestationOrigin}
              </div>
            )}
          </div>

          {lastResult.mappedRows && lastResult.mappedRows.length > 0 && (
            <div data-testid="live-verify-raw-mapped-table">
              <div style={{ fontSize: 12, fontWeight: 600, marginBottom: 4 }}>
                Raw → Mapped 实跑对账表 ({lastResult.mappedRows.length} 字段)
              </div>
              <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: 11.5 }}>
                <thead>
                  <tr style={{ borderBottom: '1px solid #e2e8f0', textAlign: 'left', color: '#64748b' }}>
                    <th style={{ padding: '4px 6px' }}>业务字段</th>
                    <th style={{ padding: '4px 6px' }}>原始返回值 (Raw)</th>
                    <th style={{ padding: '4px 6px' }}>映射转换后 (Mapped)</th>
                    <th style={{ padding: '4px 6px' }}>可见性 / 规则</th>
                  </tr>
                </thead>
                <tbody>
                  {lastResult.mappedRows.map((r) => (
                    <tr
                      key={r.field}
                      data-testid={`raw-mapped-row-${r.field}`}
                      style={{ borderBottom: '1px solid #f1f5f9' }}
                    >
                      <td style={{ padding: '4px 6px' }}>
                        <strong>{r.label}</strong>{' '}
                        <span className="mono muted">({r.field})</span>
                      </td>
                      <td style={{ padding: '4px 6px' }} className="mono">
                        {formatMappedCellValue(r.rawValue)}
                      </td>
                      <td style={{ padding: '4px 6px', fontWeight: 600 }} className="mono">
                        {formatMappedCellValue(r.mappedValue)}
                      </td>
                      <td style={{ padding: '4px 6px' }}>
                        {r.visibility}
                        {r.transformApplied ? ` · ${r.transformApplied}` : ''}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </section>
  );
};
