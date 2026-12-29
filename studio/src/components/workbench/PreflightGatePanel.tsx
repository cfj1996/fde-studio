import React from 'react';
import type { PreflightSevenGatesResponse } from '../../types/workbench/ir';

export interface PreflightGatePanelProps {
  preflight?: PreflightSevenGatesResponse | null;
  busy?: boolean;
  onRunPreflight?: () => void;
}

/**
 * 7-Gate release preflight panel (T048 / Spec 008) with crisp light surface contrast.
 */
export const PreflightGatePanel: React.FC<PreflightGatePanelProps> = ({
  preflight,
  busy = false,
  onRunPreflight,
}) => {
  return (
    <section
      aria-label="七道发布门禁预检"
      data-testid="preflight-gate-panel"
      style={{
        border: '1px solid #cbd5e1',
        background: '#ffffff',
        color: '#0f172a',
        borderRadius: 10,
        padding: 12,
        display: 'flex',
        flexDirection: 'column',
        gap: 8,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <strong style={{ fontSize: 13, color: '#0f172a' }}>7 道发布门禁预检（含真机回执 & 纯净度）</strong>
        {onRunPreflight && (
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="run-seven-gates-btn"
            disabled={busy}
            onClick={onRunPreflight}
          >
            {busy ? '检查中...' : '运行 7 门禁预检'}
          </button>
        )}
      </div>

      {!preflight ? (
        <div className="small" style={{ color: '#475569' }}>
          点击预检核验静态契约、密钥扫描、权限合规、人工复核、组件安全、真机回执与消费者纯净度。
        </div>
      ) : (
        <ul style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: 6 }}>
          {preflight.checks.map((chk) => (
            <li
              key={chk.id}
              data-testid={`gate-check-${chk.id}`}
              style={{
                fontSize: 12,
                padding: '6px 8px',
                borderRadius: 6,
                border: chk.passed ? '1px solid #bbf7d0' : '1px solid #fecaca',
                background: chk.passed ? '#f0fdf4' : '#fef2f2',
                color: '#0f172a',
              }}
            >
              <div style={{ fontWeight: 600, color: chk.passed ? '#15803d' : '#b91c1c' }}>
                {chk.passed ? 'PASS' : 'BLOCK'} · {chk.id}
              </div>
              {chk.details.length > 0 && (
                <div className="small" style={{ marginTop: 4, color: '#334155' }}>
                  {chk.details.join(' | ')}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
};
