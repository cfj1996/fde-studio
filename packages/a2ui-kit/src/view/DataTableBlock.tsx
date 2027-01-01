import React, { useMemo, useState } from 'react';
import type { A2UIViewActionPayload, A2UIViewBlock, UIDataTableColumn } from '../types';
import { DataTableGrid } from './DataTableGrid';
import { buildUtf8BomCsv, downloadCsvFile } from './tableCsvExport';

export interface DataTableQuery {
  page: number;
  pageSize: number;
  sortField?: string;
  sortOrder?: 'asc' | 'desc';
  filter?: string;
  columnFilters?: Record<string, string>;
}

export interface DataTableBlockProps {
  block: A2UIViewBlock;
  onAction?: (payload: A2UIViewActionPayload) => void;
  onQueryChange?: (query: DataTableQuery) => void | Promise<void>;
  onLoadMore?: () => void | Promise<void>;
  onExportCsv?: (csvContent: string, fileName: string) => void;
  page?: number;
  pageSize?: number;
  totalRows?: number;
  dataSource?: string;
  fetchedAt?: string;
  exportFileName?: string;
  enableCsvExport?: boolean;
  enableColumnFilters?: boolean;
  loading?: boolean;
}

const DEFAULT_PAGE_SIZE = 50;

export const DataTableBlock: React.FC<DataTableBlockProps> = ({
  block,
  onAction,
  onQueryChange,
  onLoadMore,
  onExportCsv,
  page: controlledPage,
  pageSize: controlledPageSize,
  totalRows: controlledTotalRows,
  dataSource,
  fetchedAt,
  exportFileName,
  enableCsvExport = true,
  enableColumnFilters = false,
  loading = false,
}) => {
  const rawRows = block.rows ?? block.items ?? [];
  const rowKeyField = block.row_key ?? 'id';
  const effectivePageSize = controlledPageSize ?? block.page_size ?? DEFAULT_PAGE_SIZE;
  const serverMode = Boolean(onQueryChange || block.server_paginated);

  const columns: UIDataTableColumn[] = useMemo(() => {
    if (block.columns && block.columns.length > 0) return block.columns;
    const first = rawRows[0];
    return first ? Object.keys(first).map((k) => ({ field: k, label: k, sortable: true })) : [];
  }, [block.columns, rawRows]);

  const [filter, setFilter] = useState('');
  const [columnFilters, setColumnFilters] = useState<Record<string, string>>({});
  const [sortCol, setSortCol] = useState<string | null>(null);
  const [sortAsc, setSortAsc] = useState(true);
  const [localPage, setLocalPage] = useState(1);
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);

  const activePage = controlledPage ?? block.page ?? localPage;
  const rowActions = (block.row_actions ?? []).filter((a) => !a.batch);
  const batchActions = (block.row_actions ?? []).filter((a) => a.batch);

  const emitQuery = (patch: Partial<DataTableQuery>) => {
    if (!onQueryChange) return;
    const nextSortField = patch.sortField !== undefined ? patch.sortField : sortCol ?? undefined;
    const nextSortOrder = patch.sortOrder ?? (nextSortField ? (sortAsc ? 'asc' : 'desc') : undefined);
    void onQueryChange({
      page: patch.page ?? activePage,
      pageSize: effectivePageSize,
      sortField: nextSortField,
      sortOrder: nextSortOrder,
      filter: patch.filter !== undefined ? patch.filter : filter || undefined,
      columnFilters: patch.columnFilters ?? columnFilters,
    });
  };

  const processedRows = useMemo(() => {
    if (serverMode) return rawRows;
    const q = filter.trim().toLowerCase();
    let list = rawRows.filter((row) => {
      if (q && !columns.some((c) => String(row[c.field] ?? '').toLowerCase().includes(q))) return false;
      for (const [colField, colQuery] of Object.entries(columnFilters)) {
        const needle = colQuery.trim().toLowerCase();
        if (needle && !String(row[colField] ?? '').toLowerCase().includes(needle)) return false;
      }
      return true;
    });
    if (sortCol) {
      list = [...list].sort((a, b) => {
        const cmp = String(a[sortCol] ?? '').localeCompare(String(b[sortCol] ?? ''), undefined, { numeric: true });
        return sortAsc ? cmp : -cmp;
      });
    }
    return list;
  }, [serverMode, rawRows, columns, filter, columnFilters, sortCol, sortAsc]);

  const totalCount = controlledTotalRows ?? block.total_rows ?? processedRows.length;
  const totalPages = Math.max(1, Math.ceil((serverMode ? totalCount : processedRows.length) / effectivePageSize));
  const safePage = Math.min(Math.max(1, activePage), totalPages);
  const pageRows = serverMode
    ? processedRows
    : processedRows.slice((safePage - 1) * effectivePageSize, safePage * effectivePageSize);

  const selectedRows = rawRows.filter((r, idx) => selectedKeys.includes(String(r[rowKeyField] ?? idx)));
  const isTruncated = Boolean(block.truncated) || totalCount > rawRows.length;
  const sourceLabel = dataSource ?? block.data_source;
  const timeLabel = fetchedAt ?? block.fetched_at;

  const handleExportCsv = () => {
    const csv = buildUtf8BomCsv(columns, processedRows);
    const name = exportFileName || `${block.title || block.id || 'data'}.csv`;
    if (onExportCsv) onExportCsv(csv, name);
    else downloadCsvFile(csv, name);
  };

  return (
    <div className="a2ui-view-block" data-block-type="data_table">
      <div className="a2ui-view-block-head">
        {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
        <div className="a2ui-table-toolbar">
          <input
            type="text"
            className="a2ui-input a2ui-input-compact"
            aria-label="筛选表格行"
            placeholder="筛选关键字…"
            value={filter}
            onChange={(e) => {
              const nextVal = e.target.value;
              setFilter(nextVal);
              setLocalPage(1);
              emitQuery({ page: 1, filter: nextVal });
            }}
          />
          {enableCsvExport && columns.length > 0 && (
            <button type="button" className="a2ui-btn-secondary" onClick={handleExportCsv}>
              导出 CSV
            </button>
          )}
        </div>
      </div>

      {isTruncated && (
        <div className="a2ui-banner a2ui-banner-warning a2ui-table-truncate-bar">
          <span>
            当前仅展示 {rawRows.length} 行（共 {totalCount} 行）。
          </span>
          {onLoadMore && (
            <button type="button" className="a2ui-btn-secondary" disabled={loading} onClick={() => void onLoadMore()}>
              {loading ? '加载中…' : '加载更多'}
            </button>
          )}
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
                  prefill: { selected_ids: selectedRows.map((r, i) => String(r[rowKeyField] ?? i)) },
                  selectedRows,
                })
              }
            >
              {act.label}
            </button>
          ))}
        </div>
      )}

      <DataTableGrid
        columns={columns}
        rows={pageRows}
        rowKeyField={rowKeyField}
        pageOffset={(safePage - 1) * effectivePageSize}
        sortCol={sortCol}
        sortAsc={sortAsc}
        enableColumnFilters={enableColumnFilters}
        columnFilters={columnFilters}
        rowActions={rowActions}
        hasBatchActions={batchActions.length > 0}
        selectedKeys={selectedKeys}
        onToggleSort={(field) => {
          const nextAsc = sortCol === field ? !sortAsc : true;
          setSortCol(field);
          setSortAsc(nextAsc);
          emitQuery({ page: 1, sortField: field, sortOrder: nextAsc ? 'asc' : 'desc' });
        }}
        onColumnFilterChange={(field, val) => {
          const next = { ...columnFilters, [field]: val };
          setColumnFilters(next);
          setLocalPage(1);
          emitQuery({ page: 1, columnFilters: next });
        }}
        onToggleRowSelect={(rk) =>
          setSelectedKeys((prev) => (prev.includes(rk) ? prev.filter((x) => x !== rk) : [...prev, rk]))
        }
        onAction={onAction}
      />

      {totalPages > 1 && (
        <div className="a2ui-pagination">
          <button
            type="button"
            className="a2ui-btn-secondary"
            disabled={loading || safePage <= 1}
            onClick={() => {
              const p = Math.max(1, safePage - 1);
              setLocalPage(p);
              emitQuery({ page: p });
            }}
          >
            上一页
          </button>
          <span>
            第 {safePage} / {totalPages} 页（共 {totalCount} 行）
          </span>
          <button
            type="button"
            className="a2ui-btn-secondary"
            disabled={loading || safePage >= totalPages}
            onClick={() => {
              const p = Math.min(totalPages, safePage + 1);
              setLocalPage(p);
              emitQuery({ page: p });
            }}
          >
            下一页
          </button>
        </div>
      )}

      {(sourceLabel || timeLabel) && (
        <footer className="a2ui-provenance-footer">
          {sourceLabel && <span className="a2ui-provenance-chip">数据来源：{sourceLabel}</span>}
          {timeLabel && <span className="a2ui-provenance-chip">查询时间：{timeLabel}</span>}
        </footer>
      )}
    </div>
  );
};
