import React from 'react';
import type { A2UIViewActionPayload, UIDataTableColumn, UIRowAction } from '../types';

function resolvePrefill(action: UIRowAction, row: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, expr] of Object.entries(action.prefill ?? {})) {
    const fieldName = expr.replace(/^row\./, '');
    out[k] = fieldName in row ? row[fieldName] : expr;
  }
  return out;
}

export interface DataTableGridProps {
  columns: UIDataTableColumn[];
  rows: Record<string, unknown>[];
  rowKeyField: string;
  pageOffset: number;
  sortCol: string | null;
  sortAsc: boolean;
  enableColumnFilters: boolean;
  columnFilters: Record<string, string>;
  rowActions: UIRowAction[];
  hasBatchActions: boolean;
  selectedKeys: string[];
  onToggleSort: (field: string) => void;
  onColumnFilterChange: (field: string, value: string) => void;
  onToggleRowSelect: (rowKey: string) => void;
  onAction?: (payload: A2UIViewActionPayload) => void;
}

export const DataTableGrid: React.FC<DataTableGridProps> = ({
  columns,
  rows,
  rowKeyField,
  pageOffset,
  sortCol,
  sortAsc,
  enableColumnFilters,
  columnFilters,
  rowActions,
  hasBatchActions,
  selectedKeys,
  onToggleSort,
  onColumnFilterChange,
  onToggleRowSelect,
  onAction,
}) => (
  <div className="a2ui-table-scroll">
    <table className="a2ui-table">
      <thead>
        <tr>
          {hasBatchActions && <th style={{ width: 32 }} />}
          {columns.map((col) => (
            <th key={col.field}>
              {col.sortable ? (
                <button type="button" className="a2ui-sort-btn" onClick={() => onToggleSort(col.field)}>
                  {col.label ?? col.field}
                  {sortCol === col.field ? (sortAsc ? ' ▲' : ' ▼') : ''}
                </button>
              ) : (
                col.label ?? col.field
              )}
            </th>
          ))}
          {rowActions.length > 0 && <th>操作</th>}
        </tr>
        {enableColumnFilters && (
          <tr className="a2ui-col-filter-row">
            {hasBatchActions && <th />}
            {columns.map((col) => (
              <th key={`f-${col.field}`}>
                <input
                  type="text"
                  className="a2ui-input a2ui-input-xs"
                  aria-label={`筛选 ${col.label ?? col.field}`}
                  placeholder="筛选…"
                  value={columnFilters[col.field] ?? ''}
                  onChange={(e) => onColumnFilterChange(col.field, e.target.value)}
                />
              </th>
            ))}
            {rowActions.length > 0 && <th />}
          </tr>
        )}
      </thead>
      <tbody>
        {rows.map((row, idx) => {
          const rk = String(row[rowKeyField] ?? pageOffset + idx);
          return (
            <tr key={rk}>
              {hasBatchActions && (
                <td>
                  <input
                    type="checkbox"
                    aria-label={`选择行 ${rk}`}
                    checked={selectedKeys.includes(rk)}
                    onChange={() => onToggleRowSelect(rk)}
                  />
                </td>
              )}
              {columns.map((col) => (
                <td key={col.field}>{String(row[col.field] ?? '—')}</td>
              ))}
              {rowActions.length > 0 && (
                <td>
                  <div className="a2ui-row-actions">
                    {rowActions.map((act) => (
                      <button
                        key={act.id}
                        type="button"
                        className="a2ui-btn-link"
                        onClick={() =>
                          onAction?.({
                            actionId: act.id,
                            label: act.label,
                            opId: act.op,
                            prefill: resolvePrefill(act, row),
                            selectedRows: [row],
                          })
                        }
                      >
                        {act.label}
                      </button>
                    ))}
                  </div>
                </td>
              )}
            </tr>
          );
        })}
      </tbody>
    </table>
  </div>
);
