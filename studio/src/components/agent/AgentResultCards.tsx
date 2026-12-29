import React from 'react';
import type {
  AgentActionCard,
  AgentLiveVerifyCardData,
  AgentPolicyDiffCardData,
  AgentReleaseReadinessData,
} from '../../types/workbench/agentChat';
import type { IncrementalInvalidationResponse } from '../../types/workbench/ir';

export interface AgentResultCardsProps {
  card: AgentActionCard;
  onTriggerRelease?: () => void;
}

function formatCellValue(value: unknown): string {
  if (value === undefined) return '—';
  if (value === null) return 'null';
  if (typeof value === 'string') return value;
  if (typeof value === 'boolean' || typeof value === 'number') return String(value);
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

const PolicyDiffCard: React.FC<{ data: AgentPolicyDiffCardData }> = ({ data }) => (
  <section
    data-testid="agent-policy-diff-card"
    style={{
      background: '#ffffff',
      color: '#0f172a',
      border: '1px solid #cbd5e1',
      borderRadius: 12,
      padding: 14,
      display: 'flex',
      flexDirection: 'column',
      gap: 8,
    }}
  >
    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
      <strong style={{ fontSize: 13.5 }}>🛡️ 策略已更新 · {data.capabilityId}</strong>
      <span className="mono small" style={{ color: '#475569' }}>{data.yamlPath}</span>
    </div>
    <div className="small" style={{ color: '#334155' }}>{data.summary}</div>
    {data.changes.length > 0 && (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
        {data.changes.map((c, i) => (
          <div
            key={`${c.field}-${i}`}
            className="mono"
            style={{ background: '#f8fafc', padding: '4px 8px', borderRadius: 6, border: '1px solid #e2e8f0' }}
          >
            <strong>{c.field}</strong>: {c.before ?? '—'} → <span style={{ color: '#15803d' }}>{c.after}</span>
          </div>
        ))}
      </div>
    )}
  </section>
);

const LiveVerifyCard: React.FC<{ data: AgentLiveVerifyCardData }> = ({ data }) => {
  const res = data.response;
  return (
    <section
      data-testid="agent-live-verify-card"
      style={{
        background: '#ffffff',
        color: '#0f172a',
        border: `1px solid ${res.promoted ? '#86efac' : '#fca5a5'}`,
        borderRadius: 12,
        padding: 14,
        display: 'flex',
        flexDirection: 'column',
        gap: 8,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <strong style={{ fontSize: 13.5 }}>
          {res.promoted ? '✅ 真机验真通过' : '⚠ 真机验真未通过'} · {data.capabilityName}
        </strong>
        <span className="mono small" style={{ color: res.promoted ? '#15803d' : '#b91c1c' }}>
          {res.evidenceTier}
        </span>
      </div>
      {res.blockingReason && (
        <div className="small" style={{ color: '#b91c1c' }}>{res.blockingReason}</div>
      )}
      {res.mappedRows && res.mappedRows.length > 0 && (
        <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: 12 }}>
          <thead>
            <tr style={{ borderBottom: '1px solid #e2e8f0', textAlign: 'left', color: '#475569' }}>
              <th style={{ padding: '4px 6px' }}>字段</th>
              <th style={{ padding: '4px 6px' }}>Raw</th>
              <th style={{ padding: '4px 6px' }}>Mapped</th>
            </tr>
          </thead>
          <tbody>
            {res.mappedRows.map((row) => (
              <tr key={row.field} style={{ borderBottom: '1px solid #f1f5f9' }}>
                <td style={{ padding: '4px 6px' }}>{row.label}</td>
                <td style={{ padding: '4px 6px' }} className="mono">{formatCellValue(row.rawValue)}</td>
                <td style={{ padding: '4px 6px', fontWeight: 600 }} className="mono">
                  {formatCellValue(row.mappedValue)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  );
};

const DriftSummaryCard: React.FC<{ data: IncrementalInvalidationResponse }> = ({ data }) => (
  <section
    data-testid="agent-drift-summary-card"
    style={{
      background: '#ffffff',
      color: '#0f172a',
      border: '1px solid #cbd5e1',
      borderRadius: 12,
      padding: 14,
      display: 'flex',
      flexDirection: 'column',
      gap: 8,
    }}
  >
    <strong style={{ fontSize: 13.5 }}>🔍 上游源码漂移检测结果</strong>
    <div className="small" style={{ color: '#334155' }}>
      变更文件 {data.changedFiles?.length ?? 0} · 受影响接口 {data.invalidatedOps.length} · 漂移能力{' '}
      {data.staleCapabilities.length} · Early Cutoff {data.earlyCutoffFiles}
    </div>
    {(data.driftItems ?? []).map((d, idx) => (
      <div
        key={`${d.driftKind}-${idx}`}
        style={{
          background: '#fffbeb',
          border: '1px solid #fde68a',
          borderRadius: 6,
          padding: '6px 8px',
          fontSize: 12,
          color: '#78350f',
        }}
      >
        <strong>[{d.driftKind}]</strong> {d.summary}
      </div>
    ))}
  </section>
);

const ReleaseReadinessCard: React.FC<{
  data: AgentReleaseReadinessData;
  onTriggerRelease?: () => void;
}> = ({ data, onTriggerRelease }) => (
  <section
    data-testid="agent-release-readiness-card"
    style={{
      background: '#ffffff',
      color: '#0f172a',
      border: `1px solid ${data.preflight.ok ? '#86efac' : '#f59e0b'}`,
      borderRadius: 12,
      padding: 14,
      display: 'flex',
      flexDirection: 'column',
      gap: 8,
    }}
  >
    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
      <strong style={{ fontSize: 13.5 }}>
        🚀 发布 7 道门禁预检 ({data.version}) · {data.preflight.ok ? '全部通过' : '存在阻塞项'}
      </strong>
      {onTriggerRelease && (
        <button
          type="button"
          className="btn-sm"
          data-testid="agent-release-cta-btn"
          disabled={!data.preflight.ok}
          onClick={onTriggerRelease}
        >
          🚀 确认发布
        </button>
      )}
    </div>
    <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
      {data.preflight.checks.map((chk) => (
        <span
          key={chk.id}
          style={{
            fontSize: 11,
            padding: '2px 8px',
            borderRadius: 999,
            background: chk.passed ? '#f0fdf4' : '#fef2f2',
            color: chk.passed ? '#15803d' : '#b91c1c',
            border: `1px solid ${chk.passed ? '#bbf7d0' : '#fecaca'}`,
          }}
        >
          {chk.passed ? '✓' : '✕'} {chk.id}
        </span>
      ))}
    </div>
  </section>
);

/**
 * Renders non-enrollment inline Action Cards inside Agent Chat (`policy_diff`, `live_verify_result`,
 * `drift_summary`, `release_readiness`).
 */
export const AgentResultCards: React.FC<AgentResultCardsProps> = ({
  card,
  onTriggerRelease,
}) => {
  if (card.kind === 'policy_diff' && card.policyDiff) {
    return <PolicyDiffCard data={card.policyDiff} />;
  }
  if (card.kind === 'live_verify_result' && card.liveVerify) {
    return <LiveVerifyCard data={card.liveVerify} />;
  }
  if (card.kind === 'drift_summary' && card.drift) {
    return <DriftSummaryCard data={card.drift} />;
  }
  if (card.kind === 'release_readiness' && card.release) {
    return <ReleaseReadinessCard data={card.release} onTriggerRelease={onTriggerRelease} />;
  }
  return null;
};
