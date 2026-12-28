import React, { useState } from 'react';
import type { FeatureOperationView, OperationLightResult } from '../../../types/workbench';

export interface FeatureOperationsSectionProps {
  operations: FeatureOperationView[];
  readOnly?: boolean;
  onSetOperationLight?: (opKey: string, lit: boolean) => Promise<OperationLightResult>;
}

const METHOD_COLOR: Record<string, string> = {
  GET: '#0284c7',
  POST: '#d97706',
  PUT: '#7c3aed',
  PATCH: '#7c3aed',
  DELETE: '#dc2626',
};

export const FeatureOperationsSection: React.FC<FeatureOperationsSectionProps> = ({
  operations,
  readOnly = false,
  onSetOperationLight,
}) => {
  const [busyOp, setBusyOp] = useState<string | null>(null);
  const [feedback, setFeedback] = useState<Record<string, { kind: 'warn' | 'err'; text: string }>>({});

  if (operations.length === 0) {
    return (
      <section className="sub-card" data-testid="feature-operations-section">
        <strong>关联接口（0）</strong>
        <div className="small muted" style={{ marginTop: 4 }}>
          当前功能页暂未检测到前端 HTTP 调用
        </div>
      </section>
    );
  }

  const owned = operations.filter((o) => o.relation === 'owned');
  const refs = operations.filter((o) => o.relation === 'ref');

  const handleToggle = async (op: FeatureOperationView) => {
    if (!onSetOperationLight || readOnly) return;
    const wantLit = op.lightState !== 'lit' && op.lightState !== 'released';
    setBusyOp(op.opKey);
    setFeedback((prev) => {
      const next = { ...prev };
      delete next[op.opKey];
      return next;
    });
    try {
      const res = await onSetOperationLight(op.opKey, wantLit);
      if (res.warning) {
        setFeedback((prev) => ({ ...prev, [op.opKey]: { kind: 'warn', text: res.warning! } }));
      }
    } catch (e) {
      const msg = e instanceof Error ? e.message : String(e);
      setFeedback((prev) => ({ ...prev, [op.opKey]: { kind: 'err', text: msg } }));
    } finally {
      setBusyOp(null);
    }
  };

  return (
    <section
      className="sub-card"
      data-testid="feature-operations-section"
      style={{ display: 'flex', flexDirection: 'column', gap: 6 }}
    >
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <strong>关联接口（自有 {owned.length} / 引用 {refs.length}）</strong>
      </div>

      {owned.map((op) => {
        const isLit = op.lightState === 'lit' || op.lightState === 'released';
        const fb = feedback[op.opKey];
        return (
          <div
            key={op.opKey}
            data-testid={`feature-op-row-${op.opKey}`}
            style={{
              padding: 6,
              borderRadius: 6,
              border: '1px solid var(--border)',
              display: 'flex',
              flexDirection: 'column',
              gap: 4,
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                <span
                  className="mono"
                  style={{
                    fontSize: 10,
                    fontWeight: 700,
                    color: METHOD_COLOR[op.method] ?? '#64748b',
                  }}
                >
                  {op.method}
                </span>
                <span
                  className="small mono"
                  style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                  title={op.path}
                >
                  {op.path}
                </span>
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0 }}>
                <span className={`pill ${op.contractStatus === 'confirmed' ? 'pill-ok' : 'pill-warn'}`}>
                  {op.contractStatus === 'confirmed' ? '已对齐' : '草稿'}
                </span>
                {onSetOperationLight && (
                  <button
                    type="button"
                    className={`btn-sm ${isLit ? 'btn-primary' : 'btn-secondary'}`}
                    data-testid={`op-light-toggle-${op.opKey}`}
                    disabled={readOnly || busyOp === op.opKey}
                    onClick={() => void handleToggle(op)}
                  >
                    {isLit ? '已点亮' : '点亮'}
                  </button>
                )}
              </div>
            </div>
            {fb && (
              <div
                className={fb.kind === 'err' ? 'notice-danger small' : 'notice-warn small'}
                role={fb.kind === 'err' ? 'alert' : 'status'}
              >
                {fb.text}
              </div>
            )}
          </div>
        );
      })}

      {refs.length > 0 && (
        <div style={{ marginTop: 4 }}>
          <div className="small muted" style={{ marginBottom: 4 }}>
            引用其他功能页的接口（请到主功能页点亮）：
          </div>
          {refs.slice(0, 8).map((op) => (
            <div
              key={op.opKey}
              className="small muted mono"
              style={{ display: 'flex', justifyContent: 'space-between', padding: '2px 0' }}
            >
              <span>
                {op.method} {op.path}
              </span>
              <span>主归属：{op.ownerFeatureTitle ?? '其他页面'}</span>
            </div>
          ))}
        </div>
      )}
    </section>
  );
};
