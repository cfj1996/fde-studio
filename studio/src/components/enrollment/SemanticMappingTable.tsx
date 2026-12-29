import React from 'react';
import type {
  FieldVisibility,
  InputMappingRow,
  OutputMappingRow,
} from '../../types/workbench/enrollment';
import type { ActionKind } from '../../types/workbench/ir';
import { OutputMappingSection } from './OutputMappingSection';

export interface SemanticMappingTableProps {
  capabilityId: string;
  actionKind: ActionKind;
  inputMappings: InputMappingRow[];
  outputMappings: OutputMappingRow[];
  prunedFieldCount: number;
  writeBlockers?: string[];
  disabled?: boolean;
  onToggleLock?: (fieldPath: string, nextLocked: boolean) => void;
  onChangeVisibility?: (field: string, visibility: FieldVisibility) => void;
}

const TARGET_BADGE: Record<string, { label: string; bg: string; fg: string }> = {
  path: { label: 'Path', bg: '#fef3c7', fg: '#92400e' },
  query: { label: 'Query', bg: '#e0f2fe', fg: '#075985' },
  body: { label: 'Body', bg: '#ede9fe', fg: '#5b21b6' },
  header: { label: 'Header', bg: '#f1f5f9', fg: '#334155' },
};

/**
 * Zero-JSONPath Semantic Mapping Table (Spec 008):
 * Input routing badges (`Path / Query / Body`), output pruning summary,
 * write-safety red blockers, and delegated OutputMappingSection.
 */
export const SemanticMappingTable: React.FC<SemanticMappingTableProps> = ({
  capabilityId,
  actionKind,
  inputMappings,
  outputMappings,
  prunedFieldCount,
  writeBlockers = [],
  disabled = false,
  onToggleLock,
  onChangeVisibility,
}) => {
  const irreversibleOutputRows =
    actionKind === 'mutation' ? outputMappings.filter((r) => !r.reversible) : [];
  const allBlockers = [
    ...writeBlockers,
    ...irreversibleOutputRows.map(
      (r) => `写映射字段 "${r.targetField}" 的转换不可逆（${r.transformLabel ?? r.transformKind ?? '自定义'}），请人工核对`,
    ),
  ];

  return (
    <section
      aria-label="零 JSONPath 语义映射表"
      data-testid="semantic-mapping-table"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
        padding: 10,
        border: '1px solid #e2e8f0',
        borderRadius: 8,
        background: '#ffffff',
        color: '#0f172a',
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 6 }}>
        <strong style={{ fontSize: 12.5 }}>② 零 JSONPath 语义映射表</strong>
        <span
          data-testid="output-pruned-summary"
          style={{
            fontSize: 11,
            background: '#f0fdf4',
            color: '#15803d',
            border: '1px solid #bbf7d0',
            borderRadius: 999,
            padding: '2px 8px',
          }}
        >
          已裁剪 {prunedFieldCount} 个冗余字段
        </span>
      </div>

      {allBlockers.length > 0 && (
        <div
          role="alert"
          data-testid="mapping-write-blocker"
          style={{
            background: '#fef2f2',
            border: '1px solid #fca5a5',
            color: '#b91c1c',
            borderRadius: 6,
            padding: '8px 10px',
            fontSize: 12,
          }}
        >
          <strong>⛔ 写映射安全阻断（需修复后方可收录）：</strong>
          <ul style={{ margin: '4px 0 0 16px', padding: 0 }}>
            {allBlockers.map((msg, i) => (
              <li key={i}>{msg}</li>
            ))}
          </ul>
        </div>
      )}

      <div>
        <div style={{ fontSize: 11.5, fontWeight: 600, color: '#475569', marginBottom: 4 }}>
          入参路由与编码 ({inputMappings.length})
        </div>
        {inputMappings.length === 0 ? (
          <div className="small muted">无显式入参映射。</div>
        ) : (
          <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: 11.5 }}>
            <thead>
              <tr style={{ borderBottom: '1px solid #e2e8f0', textAlign: 'left', color: '#64748b' }}>
                <th style={{ padding: '4px 6px' }}>参数名</th>
                <th style={{ padding: '4px 6px' }}>路由位置</th>
                <th style={{ padding: '4px 6px' }}>编码</th>
                <th style={{ padding: '4px 6px' }}>源码证据</th>
                <th style={{ padding: '4px 6px', width: 56 }}>锁定</th>
              </tr>
            </thead>
            <tbody>
              {inputMappings.map((row) => {
                const badge = TARGET_BADGE[row.target.toLowerCase()] ?? {
                  label: row.target,
                  bg: '#f1f5f9',
                  fg: '#334155',
                };
                const lockPath = `inputMappings.${row.field}`;
                return (
                  <tr
                    key={row.field}
                    data-testid={`input-mapping-row-${row.field}`}
                    style={{ borderBottom: '1px solid #f1f5f9' }}
                  >
                    <td style={{ padding: '5px 6px' }} className="mono">
                      {row.field}
                      {row.required && <span style={{ color: '#dc2626', marginLeft: 4 }}>*</span>}
                    </td>
                    <td style={{ padding: '5px 6px' }}>
                      <span
                        style={{
                          background: badge.bg,
                          color: badge.fg,
                          padding: '1px 6px',
                          borderRadius: 4,
                          fontWeight: 600,
                          fontSize: 10.5,
                        }}
                      >
                        {badge.label}
                      </span>
                    </td>
                    <td style={{ padding: '5px 6px' }} className="mono">
                      {row.encoding}
                    </td>
                    <td style={{ padding: '5px 6px', color: '#64748b' }} className="mono">
                      {row.evidenceAnchor ?? '—'}
                    </td>
                    <td style={{ padding: '5px 6px' }}>
                      <button
                        type="button"
                        disabled={disabled || !onToggleLock}
                        aria-label={`锁定入参 ${row.field}`}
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

      <OutputMappingSection
        capabilityId={capabilityId}
        outputMappings={outputMappings}
        disabled={disabled}
        onToggleLock={onToggleLock}
        onChangeVisibility={onChangeVisibility}
      />
    </section>
  );
};
