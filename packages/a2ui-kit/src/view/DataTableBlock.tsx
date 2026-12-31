import React, { useMemo, useState } from 'react';
import type { A2UIViewActionPayload, A2UIViewBlock, UIDataTableColumn, UIRowAction } from '../types';

export interface DataTableBlockProps {
  block: A2UIViewBlock;
  onAction?: (payload: A2UIViewActionPayload) => void;
}

const PAGE_SIZE = 50;

function resolvePrefill(
  action: UIRowAction,
  row: Record<string, unknown>,
): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, expr] of Object.entries(action.prefill ?? {})) {
    const fieldName = expr.replace(/^row\./, '');
    out[k] = fieldName in row ? row[fieldName] : expr;
  }
  return out;
}

export const DataTableBlock: React.FC<DataTableBlockProps> = ({ block, onAction }) => {
  const rawRows = block.rows ?? block.items ?? [];
  const rowKeyField = block.row_key ?? 'id';
  const columns: UIDataTableColumn[] = useMemo(() => {
    if (block.columns && block.columns.length > 0) return block.columns;
    const first = rawRows[0];
    if (!first) return [];
    return Object.keys(first).map((k) => ({ field: k, label: k, sortable: true }));
  }, [block.columns, rawRows]);

  const [filter, setFilter] = useState('');
  const [sortCol, setSortCol] = useState<string | null>(null);
  const [sortAsc, setSortAsc] = useState(true);
  const [page, setPage] = useState(0);
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);

  const rowActions = (block.row_actions ?? []).filter((a) => !a.batch);
  const batchActions = (block.row_actions ?? []).filter((a) => a.batch);

  const processedRows = useMemo(() => {
    const q = filter.trim().toLowerCase();
    let list = q
      ? rawRows.filter((row) =>
          columns.some((c) => String(row[c.field] ?? '').toLowerCase().includes(q)),
        )
      : [...rawRows];
    if (sortCol) {
      list.sort((a, b) => {
        const av = String(a[sortCol] ?? '');
        const bv = String(b[sortCol] ?? '');
        const cmp = av.localeCompare(bv, undefined, { numeric: true });
        return sortAsc ? cmp : -cmp;
      });
    }
    return list;
  }, [rawRows, columns, filter, sortCol, sortAsc]);

  const totalPages = Math.max(1, Math.ceil(processedRows.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages - 1);
  const pageRows = processedRows.slice(safePage * PAGE_SIZE, (safePage + 1) * PAGE_SIZE);

  const toggleSort = (field: string) => {
    if (sortCol === field) {
      setSortAsc((v) => !v);
    } else {
      setSortCol(field);
      setSortAsc(true);
    }
  };

  const toggleRowSelect = (rk: string) => {
    setSelectedKeys((prev) =>
      prev.includes(rk) ? prev.filter((x) => x !== rk) : [...prev, rk],
    );
  };

  const selectedRows = rawRows.filter((r, idx) =>
    selectedKeys.includes(String(r[rowKeyField] ?? idx)),
  );

  return (
    <div className="a2ui-view-block" data-block-type="data_table">
      <div className="a2ui-view-block-head">
        {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
        <input
          type="text"
          className="a2ui-input a2ui-input-compact"
          aria-label="筛选表格行"
          placeholder="筛选关键字…"
          value={filter}
          onChange={(e) => {
            setFilter(e.target.value);
            setPage(0);
          }}
        />
      </div>

      {block.truncated && (
        <div className="a2ui-banner a2ui-banner-warning">
          当前仅展示前 {rawRows.length} 行（共 {block.total_rows ?? rawRows.length} 行）。
        </div>
      )}

      {batchActions.length > 0 && selectedRows.length > 0 && onAction && (
        <div className="a2ui-batch-action-bar">
          <span>已选择 {selectedRows.length} 条记录</span>
          {batchActions.map((act) => (
            <button
              key={act.id}
              type="button"
              className="a2ui-btn-primary"
              onClick={() =>
                onAction({
                  actionId: act.id,
                  label: act.label,
                  opId: act.op,
                  prefill: {
                    selected_ids: selectedRows.map((r, i) => String(r[rowKeyField] ?? i)),
                  },
                  selectedRows,
                })
              }
            >
              {act.label}
            </button>
          ))}
        </div>
      )}

      <div className="a2ui-table-scroll">
        <table className="a2ui-table">
          <thead>
            <tr>
              {batchActions.length > 0 && <th style={{ width: 32 }} />}
              {columns.map((col) => (
                <th key={col.field}>
                  {col.sortable ? (
                    <button
                      type="button"
                      className="a2ui-sort-btn"
                      onClick={() => toggleSort(col.field)}
                    >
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
          </thead>
          <tbody>
            {pageRows.map((row, idx) => {
              const rk = String(row[rowKeyField] ?? safePage * PAGE_SIZE + idx);
              return (
                <tr key={rk}>
                  {batchActions.length > 0 && (
                    <td>
                      <input
                        type="checkbox"
                        aria-label={`选择行 ${rk}`}
                        checked={selectedKeys.includes(rk)}
                        onChange={() => toggleRowSelect(rk)}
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
            第 {safePage + 1} / {totalPages} 页（共 {processedRows.length} 行）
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
