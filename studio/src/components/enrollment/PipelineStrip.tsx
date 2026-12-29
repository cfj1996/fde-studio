import React from 'react';
import type {
  PermissionUnionView,
  ProposalPipelineStep,
} from '../../types/workbench/enrollment';

export interface PipelineStripProps {
  steps: ProposalPipelineStep[];
  permissionUnion?: PermissionUnionView | null;
  compact?: boolean;
}

const METHOD_COLOR: Record<string, string> = {
  GET: '#0284c7',
  POST: '#d97706',
  PUT: '#7c3aed',
  PATCH: '#7c3aed',
  DELETE: '#dc2626',
  UNKNOWN: '#64748b',
};

/**
 * Linear multi-API merge strip (Spec 008):
 * Displays parallel/serial steps, parameter wiring (`goodsId <- Step1.numIid`),
 * required vs fallback badges, and auto-computed cross-connector Permission Union.
 */
export const PipelineStrip: React.FC<PipelineStripProps> = ({
  steps,
  permissionUnion,
  compact = false,
}) => {
  if (steps.length === 0) {
    return (
      <div data-testid="pipeline-strip-empty" className="small muted">
        暂无多接口编排步骤。
      </div>
    );
  }

  return (
    <section
      aria-label="接口编排流水线"
      data-testid="pipeline-strip"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 8,
        padding: compact ? 8 : 10,
        border: '1px solid #e2e8f0',
        borderRadius: 8,
        background: '#f8fafc',
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 6 }}>
        <strong style={{ fontSize: 12.5, color: '#0f172a' }}>
          ① 多接口编排链路 ({steps.length} 步)
        </strong>
        {permissionUnion && (
          <div
            data-testid="pipeline-permission-union"
            style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap', fontSize: 11 }}
          >
            <span
              style={{
                background: '#eff6ff',
                color: '#1d4ed8',
                border: '1px solid #bfdbfe',
                borderRadius: 999,
                padding: '2px 8px',
                fontWeight: 600,
              }}
            >
              权限并集 ({permissionUnion.match || 'ALL'}):{' '}
              {permissionUnion.keys.length > 0 ? permissionUnion.keys.join(' + ') : '无显式权限码'}
            </span>
            {permissionUnion.connectors.length > 1 && (
              <span style={{ color: '#475569' }}>
                跨连接器: {permissionUnion.connectors.join(', ')}
              </span>
            )}
          </div>
        )}
      </div>

      <div
        style={{
          display: 'flex',
          alignItems: 'stretch',
          gap: 8,
          overflowX: 'auto',
          paddingBottom: 4,
        }}
      >
        {steps.map((step, idx) => {
          const methodColor = METHOD_COLOR[step.method.toUpperCase()] ?? '#334155';
          const isParallel = Boolean(step.parallelGroup);
          return (
            <React.Fragment key={step.stepId}>
              <div
                data-testid={`pipeline-step-${step.stepId}`}
                style={{
                  minWidth: compact ? 180 : 210,
                  maxWidth: 260,
                  background: '#ffffff',
                  border: step.required ? '1px solid #cbd5e1' : '1px dashed #94a3b8',
                  borderRadius: 8,
                  padding: 8,
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 4,
                  fontSize: 11.5,
                  color: '#0f172a',
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 4 }}>
                  <span style={{ fontWeight: 700, color: methodColor }}>{step.method}</span>
                  <span
                    style={{
                      fontSize: 10.5,
                      padding: '1px 6px',
                      borderRadius: 999,
                      background: isParallel ? '#ecfeff' : '#f1f5f9',
                      color: isParallel ? '#0e7490' : '#475569',
                    }}
                  >
                    {isParallel ? `⚡ 并行:${step.parallelGroup}` : `→ 串行 · ${step.role}`}
                  </span>
                </div>

                <div
                  className="mono"
                  title={step.normPath}
                  style={{
                    fontSize: 11,
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                  }}
                >
                  {step.normPath}
                </div>

                <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', fontSize: 10.5 }}>
                  <span style={{ color: '#64748b' }}>{step.connectorId}</span>
                  <span
                    data-testid={`pipeline-step-required-${step.stepId}`}
                    style={{
                      color: step.required ? '#15803d' : '#b45309',
                      fontWeight: 600,
                    }}
                  >
                    {step.required ? '必需' : '可降级 (fallback)'}
                  </span>
                  {step.forEachField && (
                    <span style={{ color: '#6d28d9' }}>
                      for_each:{step.forEachField} (≤{step.maxBatchSize ?? 50})
                    </span>
                  )}
                </div>

                {step.paramWiring.length > 0 && (
                  <div
                    data-testid={`pipeline-step-wiring-${step.stepId}`}
                    style={{ display: 'flex', flexDirection: 'column', gap: 2, marginTop: 2 }}
                  >
                    {step.paramWiring.map((w) => (
                      <span
                        key={`${w.targetParam}-${w.sourceExpr}`}
                        className="mono"
                        style={{
                          fontSize: 10.5,
                          background: '#f8fafc',
                          border: '1px solid #e2e8f0',
                          borderRadius: 4,
                          padding: '1px 5px',
                          color: '#334155',
                        }}
                      >
                        {w.targetParam} ← {w.sourceExpr}
                      </span>
                    ))}
                  </div>
                )}
              </div>

              {idx < steps.length - 1 && (
                <div
                  aria-hidden="true"
                  style={{ display: 'flex', alignItems: 'center', color: '#94a3b8', fontWeight: 700 }}
                >
                  {steps[idx + 1].parallelGroup &&
                  steps[idx + 1].parallelGroup === step.parallelGroup
                    ? '∥'
                    : '→'}
                </div>
              )}
            </React.Fragment>
          );
        })}
      </div>
    </section>
  );
};
