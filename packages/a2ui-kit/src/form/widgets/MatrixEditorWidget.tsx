import React, { useMemo, useState } from 'react';
import type { A2UIField } from '../../types';

export interface MatrixEditorWidgetProps {
  field: A2UIField;
  value: unknown;
  disabled?: boolean;
  onChange: (value: Record<string, string>, immediate?: boolean) => void;
}

const PAGE_SIZE = 50;

interface MatrixRowItem {
  key: string;
  label: string;
  disabled: boolean;
  disabledReason?: string;
}

function extractMatrixRows(field: A2UIField): MatrixRowItem[] {
  const rowKey = field.row_key ?? 'id';
  const rowLabel = field.row_label ?? 'name';
  return (field.rows ?? []).map((raw, idx) => {
    const rec = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {};
    const key = String(rec[rowKey] ?? rec.id ?? idx);
    const label = String(rec[rowLabel] ?? rec.label ?? rec.name ?? key);
    const disabled = Boolean(rec._row_disabled);
    const disabledReason =
      typeof rec._row_disabled_reason === 'string' && rec._row_disabled_reason
        ? rec._row_disabled_reason
        : field.cell?.disabled_reason;
    return { key, label, disabled, disabledReason };
  });
}

export const MatrixEditorWidget: React.FC<MatrixEditorWidgetProps> = ({
  field,
  value,
  disabled = false,
  onChange,
}) => {
  const isDisabled = disabled || field.disabled || field.read_only;
  const rows = useMemo(() => extractMatrixRows(field), [field]);
  const cols = field.columns ?? [];
  const cellMap: Record<string, string> =
    value && typeof value === 'object' && !Array.isArray(value)
      ? Object.fromEntries(
          Object.entries(value as Record<string, unknown>).map(([k, v]) => [k, String(v ?? '')]),
        )
      : {};

  const [page, setPage] = useState(0);
  const [batchCol, setBatchCol] = useState(cols[0]?.value ?? '');
  const [batchVal, setBatchVal] = useState('');
  const [mobileView, setMobileView] = useState(false);

  const totalPages = Math.max(1, Math.ceil(rows.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages - 1);
  const pageRows = rows.slice(safePage * PAGE_SIZE, (safePage + 1) * PAGE_SIZE);

  const updateCell = (rowKey: string, colKey: string, nextVal: string) => {
    onChange({ ...cellMap, [`${rowKey}:${colKey}`]: nextVal });
  };

  const applyBatchFill = () => {
    if (!batchCol || batchVal.trim() === '') return;
    const next = { ...cellMap };
    for (const row of rows) {
      if (row.disabled) continue;
      next[`${row.key}:${batchCol}`] = batchVal.trim();
    }
    onChange(next, true);
  };

  return (
    <div className="a2ui-matrix-editor" data-testid={`a2ui-matrix-editor-${field.name}`}>
      {field.rows_truncated && (
        <div className="a2ui-banner a2ui-banner-warning">
          仅展示前 {rows.length} 行（共 {field.total_rows ?? rows.length} 行），请按条件筛选后编辑。
        </div>
      )}

      <div className="a2ui-matrix-toolbar">
        {cols.length > 0 && !isDisabled && (
          <div className="a2ui-batch-fill-bar">
            <select
              className="a2ui-select a2ui-select-compact"
              aria-label="批量填充列"
              value={batchCol}
              onChange={(e) => setBatchCol(e.target.value)}
            >
              {cols.map((c) => (
                <option key={c.value} value={c.value}>
                  {c.label}
                </option>
              ))}
            </select>
            <input
              type="text"
              className="a2ui-input a2ui-input-compact"
              aria-label="批量填充值"
              placeholder="批量填充值"
              value={batchVal}
              onChange={(e) => setBatchVal(e.target.value)}
            />
            <button type="button" className="a2ui-btn-secondary" onClick={applyBatchFill}>
              整列填充
            </button>
          </div>
        )}
        <button
          type="button"
          className="a2ui-btn-link"
          onClick={() => setMobileView((v) => !v)}
        >
          {mobileView ? '切换表格视图' : '切换卡片视图'}
        </button>
      </div>

      {mobileView ? (
        <div className="a2ui-matrix-cards">
          {pageRows.map((row) => (
            <details key={row.key} className="a2ui-matrix-card" open>
              <summary>
                <span>{row.label}</span>
                {row.disabled && <span className="a2ui-disabled-tag">{row.disabledReason ?? '只读'}</span>}
              </summary>
              <div className="a2ui-matrix-card-body">
                {cols.map((col) => {
                  const cellKey = `${row.key}:${col.value}`;
                  return (
                    <label key={col.value} className="a2ui-matrix-card-row">
                      <span>{col.label}</span>
                      <input
                        type="text"
                        className="a2ui-input"
                        aria-label={`${row.label}-${col.label}`}
                        value={cellMap[cellKey] ?? ''}
                        disabled={isDisabled || row.disabled}
                        title={row.disabled ? row.disabledReason : undefined}
                        onChange={(e) => updateCell(row.key, col.value, e.target.value)}
                      />
                    </label>
                  );
                })}
              </div>
            </details>
          ))}
        </div>
      ) : (
        <div className="a2ui-table-scroll">
          <table className="a2ui-table">
            <thead>
              <tr>
                <th>行项目</th>
                {cols.map((c) => (
                  <th key={c.value}>{c.label}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {pageRows.map((row) => (
                <tr key={row.key} className={row.disabled ? 'is-disabled-row' : undefined}>
                  <td>
                    <div>{row.label}</div>
                    {row.disabled && row.disabledReason && (
                      <div className="a2ui-row-hint">{row.disabledReason}</div>
                    )}
                  </td>
                  {cols.map((col) => {
                    const cellKey = `${row.key}:${col.value}`;
                    return (
                      <td key={col.value}>
                        <input
                          type="text"
                          className="a2ui-input a2ui-cell-input"
                          aria-label={`${row.label}-${col.label}`}
                          value={cellMap[cellKey] ?? ''}
                          disabled={isDisabled || row.disabled}
                          title={row.disabled ? row.disabledReason : undefined}
                          onChange={(e) => updateCell(row.key, col.value, e.target.value)}
                        />
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {totalPages > 1 && (
        <div className="a2ui-pagination">
          <button
            type="button"
            className="a2ui-btn-secondary"
            disabled={safePage === 0}
            onClick={() => setPage((p) => Math.max(0, p - 1))}
          >
            上一页
          </button>
          <span>
            第 {safePage + 1} / {totalPages} 页（共 {rows.length} 行）
          </span>
          <button
            type="button"
            className="a2ui-btn-secondary"
            disabled={safePage >= totalPages - 1}
            onClick={() => setPage((p) => Math.min(totalPages - 1, p + 1))}
          >
            下一页
          </button>
        </div>
      )}
    </div>
  );
};
