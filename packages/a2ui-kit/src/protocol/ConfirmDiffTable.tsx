import React from 'react';
import { UNKNOWN_VALUE_LABEL, type ProtocolDiffRow } from '../types/protocol';

export interface ConfirmDiffTableProps {
  rows: ProtocolDiffRow[];
  revising: boolean;
  editableSet: Set<string>;
  draftFields: Record<string, string>;
  onFieldChange: (field: string, val: string) => void;
}

function formatCell(val: string | undefined): { text: string; unknown: boolean } {
  const s = val ?? '';
  const unknown = s === UNKNOWN_VALUE_LABEL || !s.trim();
  return { text: unknown ? UNKNOWN_VALUE_LABEL : s, unknown };
}

export const ConfirmDiffTable: React.FC<ConfirmDiffTableProps> = ({
  rows,
  revising,
  editableSet,
  draftFields,
  onFieldChange,
}) => {
  const hasDelta = rows.some((r) => Boolean(r.delta));
  return (
    <div className="a2ui-table-scroll">
      <table className="a2ui-table a2ui-diff-table">
        <thead>
          <tr>
            <th>字段</th>
            <th>改前</th>
            <th>改后</th>
            {hasDelta && <th>变化</th>}
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 ? (
            <tr>
              <td colSpan={hasDelta ? 4 : 3} className="a2ui-empty-hint">
                无字段变更项
              </td>
            </tr>
          ) : (
            rows.map((row) => {
              const before = formatCell(row.before);
              const after = formatCell(row.after);
              const canEdit = revising && editableSet.has(row.field);
              return (
                <tr
                  key={`${row.section_aspect ?? 'root'}.${row.field}`}
                  className={row.high_risk ? 'a2ui-diff-row-risk' : undefined}
                >
                  <td>
                    <div className="a2ui-diff-label">{row.label}</div>
                    {row.section_aspect && (
                      <div className="a2ui-diff-sub">
                        {row.section_aspect}.{row.field}
                      </div>
                    )}
                  </td>
                  <td>
                    <span className={before.unknown ? 'a2ui-val-unknown' : undefined}>
                      {before.text}
                    </span>
                  </td>
                  <td>
                    {canEdit ? (
                      <input
                        type="text"
                        className="a2ui-input a2ui-input-compact"
                        aria-label={`修订 ${row.label}`}
                        value={draftFields[row.field] ?? row.after}
                        onChange={(e) => onFieldChange(row.field, e.target.value)}
                      />
                    ) : (
                      <span className={after.unknown ? 'a2ui-val-unknown' : 'a2ui-val-after'}>
                        {after.text}
                      </span>
                    )}
                    {row.high_risk && (
                      <div className="a2ui-risk-note">⚠ {row.risk_reason || '高风险变更'}</div>
                    )}
                  </td>
                  {hasDelta && (
                    <td>
                      {row.delta ? <span className="a2ui-delta-chip">{row.delta}</span> : '—'}
                    </td>
                  )}
                </tr>
              );
            })
          )}
        </tbody>
      </table>
    </div>
  );
};
