import React from 'react';
import type { FeatureOperationView, OperationLightResult } from '../../../types/workbench';

export interface FeatureOperationsSectionProps {
  operations: FeatureOperationView[];
  readOnly?: boolean;
  // Retained as optional deprecated prop; manual-click lighting without runtime receipts is removed (FR-006 / T049).
  onSetOperationLight?: (opKey: string, lit: boolean) => Promise<OperationLightResult>;
}

const METHOD_COLOR: Record<string, string> = {
  GET: '#0284c7',
  POST: '#d97706',
  PUT: '#7c3aed',
  PATCH: '#7c3aed',
  DELETE: '#dc2626',
};

/**
 * Read-only Operation evidence list (Spec Kit 006 · T049 · FR-006).
 * Manual click-to-light toggles have been removed — promotion requires a live-verify RuntimeEvidence receipt.
 */
export const FeatureOperationsSection: React.FC<FeatureOperationsSectionProps> = ({
  operations,
}) => {
  if (operations.length === 0) {
    return (
      <section className="sub-card" data-testid="feature-operations-section">
        <strong>关联接口（0）</strong>
        <div className="small muted" style={{ marginTop: 4 }}>
          当前能力暂未绑定底层操作
        </div>
      </section>
    );
  }

  const owned = operations.filter((o) => o.relation === 'owned');
  const refs = operations.filter((o) => o.relation === 'ref');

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
        const validated = op.lightState === 'lit' || op.lightState === 'released';
        return (
          <div
            key={op.opKey}
            data-testid={`feature-op-row-${op.opKey}`}
            style={{
              padding: 6,
              borderRadius: 6,
              border: '1px solid var(--border)',
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              gap: 6,
            }}
          >
            <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
              <span
                className="mono"
                style={{ fontSize: 10, fontWeight: 700, color: METHOD_COLOR[op.method] ?? '#64748b' }}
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
              <span className={`pill ${validated ? 'pill-ok' : 'pill-warn'}`}>
                {validated ? '真机已验真' : '待真机验真'}
              </span>
            </div>
          </div>
        );
      })}

      {refs.length > 0 && (
        <div style={{ marginTop: 4 }}>
          <div className="small muted" style={{ marginBottom: 4 }}>
            跨对象引用接口：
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
              <span>主归属：{op.ownerFeatureTitle ?? '其他对象'}</span>
            </div>
          ))}
        </div>
      )}
    </section>
  );
};
