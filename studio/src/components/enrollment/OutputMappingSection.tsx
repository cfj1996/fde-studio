import React from 'react';
import type {
  FieldVisibility,
  OutputMappingRow,
} from '../../types/workbench/enrollment';

export interface OutputMappingSectionProps {
  capabilityId: string;
  outputMappings: OutputMappingRow[];
  disabled: boolean;
  onToggleLock?: (fieldPath: string, nextLocked: boolean) => void;
  onChangeVisibility?: (field: string, visibility: FieldVisibility) => void;
}

const VISIBILITY_OPTIONS: Array<{ value: FieldVisibility; label: string }> = [
  { value: 'show', label: '展示' },
  { value: 'mask', label: '脱敏' },
  { value: 'hide_from_ai', label: '对AI隐藏' },
];

/**
 * Output mapping sub-table for SemanticMappingTable (Spec 008):
 * Bidirectional enum/unit transform chips with source `evidence_anchor`,
 * per-row visibility toggles (`展示 / 脱敏 / 对AI隐藏`), and 🔒 field locks.
 */
export const OutputMappingSection: React.FC<OutputMappingSectionProps> = ({
  capabilityId,
  outputMappings,
  disabled,
  onToggleLock,
  onChangeVisibility,
}) => {
  return (
    <div>
      <div style={{ fontSize: 11.5, fontWeight: 600, color: '#475569', marginBottom: 4 }}>
        出参业务语义与隐私裁剪 ({outputMappings.length})
      </div>
      {outputMappings.length === 0 ? (
        <div className="small muted">无显式出参字段映射。</div>
      ) : (
        <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: 11.5 }}>
          <thead>
            <tr style={{ borderBottom: '1px solid #e2e8f0', textAlign: 'left', color: '#64748b' }}>
              <th style={{ padding: '4px 6px' }}>业务字段</th>
              <th style={{ padding: '4px 6px' }}>转换与源码证据</th>
              <th style={{ padding: '4px 6px' }}>可见性</th>
              <th style={{ padding: '4px 6px', width: 56 }}>锁定</th>
            </tr>
          </thead>
          <tbody>
            {outputMappings.map((row) => {
              const lockPath = `outputMappings.${row.targetField}`;
              const hasTransform = Boolean(row.transformLabel || row.transformKind);
              return (
                <tr
                  key={`${row.sourceField}-${row.targetField}`}
                  data-testid={`output-mapping-row-${row.targetField}`}
                  style={{ borderBottom: '1px solid #f1f5f9' }}
                >
                  <td style={{ padding: '5px 6px' }}>
                    <div style={{ fontWeight: 600 }}>{row.label}</div>
                    <div className="mono" style={{ fontSize: 10.5, color: '#64748b' }}>
                      {row.sourceField} → {row.targetField}
                    </div>
                  </td>
                  <td style={{ padding: '5px 6px' }}>
                    <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap', alignItems: 'center' }}>
                      {hasTransform && (
                        <span
                          data-testid={`transform-chip-${row.targetField}`}
                          style={{
                            background: row.reversible ? '#eff6ff' : '#fef2f2',
                            color: row.reversible ? '#1d4ed8' : '#b91c1c',
                            border: `1px solid ${row.reversible ? '#bfdbfe' : '#fca5a5'}`,
                            borderRadius: 4,
                            padding: '1px 6px',
                            fontSize: 10.5,
                          }}
                        >
                          {row.reversible ? '↔ ' : '⚠ '}
                          {row.transformLabel ?? row.transformKind}
                        </span>
                      )}
                      {row.evidenceAnchor && (
                        <span
                          data-testid={`evidence-anchor-${row.targetField}`}
                          className="mono"
                          style={{ fontSize: 10.5, color: '#475569' }}
                        >
                          @{row.evidenceAnchor}
                        </span>
                      )}
                    </div>
                  </td>
                  <td style={{ padding: '5px 6px' }}>
                    <div style={{ display: 'flex', gap: 3 }}>
                      {VISIBILITY_OPTIONS.map((opt) => (
                        <button
                          key={opt.value}
                          type="button"
                          disabled={disabled || !onChangeVisibility}
                          data-testid={`vis-${row.targetField}-${opt.value}`}
                          onClick={() => onChangeVisibility?.(row.targetField, opt.value)}
                          style={{
                            fontSize: 10.5,
                            padding: '2px 6px',
                            borderRadius: 4,
                            border:
                              row.visibility === opt.value
                                ? '1px solid #2563eb'
                                : '1px solid #cbd5e1',
                            background: row.visibility === opt.value ? '#eff6ff' : '#ffffff',
                            color: row.visibility === opt.value ? '#1d4ed8' : '#475569',
                            cursor: disabled ? 'not-allowed' : 'pointer',
                          }}
                        >
                          {opt.label}
                        </button>
                      ))}
                    </div>
                  </td>
                  <td style={{ padding: '5px 6px' }}>
                    <button
                      type="button"
                      disabled={disabled || !onToggleLock}
                      aria-label={`锁定出参 ${row.targetField}`}
                      data-testid={`lock-toggle-${capabilityId}-${lockPath}`}
                      onClick={() => onToggleLock?.(lockPath, !row.locked)}
                      style={{
                        border: '1px solid #cbd5e1',
                        borderRadius: 4,
                        background: row.locked ? '#fef3c7' : '#ffffff',
                        color: row.locked ? '#92400e' : '#64748b',
                        cursor: disabled ? 'not-allowed' : 'pointer',
                        padding: '1px 6px',
                        fontSize: 11,
                      }}
                    >
                      {row.locked ? '🔒' : '🔓'}
                    </button>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </div>
  );
};
