import React, { useMemo, useRef, useState } from 'react';
import type {
  A2UIField,
  DraftRowPatch,
  UIRecordColumn,
  ValueSetQueryParams,
  ValueSetQueryResult,
} from '../../types';
import { RecordSubDrawer, renderRecordCellControl } from './RecordSubDrawer';

export interface RecordListWidgetProps {
  field: A2UIField;
  sectionAspect?: string;
  value: unknown;
  disabled?: boolean;
  onChange: (value: Record<string, unknown>[], immediate?: boolean) => void;
  onPatchRow?: (patch: DraftRowPatch) => void;
  onQueryValueSet?: (params: ValueSetQueryParams) => Promise<ValueSetQueryResult>;
}

const PAGE_SIZE = 50;

function normalizeRows(value: unknown): Record<string, unknown>[] {
  if (!Array.isArray(value)) return [];
  return value.map((item, idx) => {
    const obj: Record<string, unknown> =
      item && typeof item === 'object' && !Array.isArray(item)
        ? { ...(item as Record<string, unknown>) }
        : { value: item };
    if (!obj._row_id) {
      obj._row_id = `row_${idx + 1}`;
    }
    return obj;
  });
}

function inferColumns(field: A2UIField, rows: Record<string, unknown>[]): UIRecordColumn[] {
  if (field.record_columns && field.record_columns.length > 0) {
    return field.record_columns;
  }
  const keys = new Set<string>();
  for (const r of rows) {
    for (const k of Object.keys(r)) {
      if (k !== '_row_id') keys.add(k);
    }
  }
  if (keys.size === 0) {
    return [{ name: 'value', label: '内容', type: 'string', widget: 'text_input' }];
  }
  return Array.from(keys).map((k) => ({ name: k, label: k, type: 'string', widget: 'text_input' }));
}

export const RecordListWidget: React.FC<RecordListWidgetProps> = ({
  field,
  sectionAspect = 'default',
  value,
  disabled = false,
  onChange,
  onPatchRow,
  onQueryValueSet,
}) => {
  const isDisabled = Boolean(disabled || field.disabled || field.read_only);
  const rows = useMemo(() => normalizeRows(value), [value]);
  const columns = useMemo(() => inferColumns(field, rows), [field, rows]);

  const [page, setPage] = useState(0);
  const [expandedRowId, setExpandedRowId] = useState<string | null>(null);
  const [drawerState, setDrawerState] = useState<{
    rowId: string;
    col: UIRecordColumn;
  } | null>(null);
  const seqRef = useRef(rows.length + 1);

  const minRows = field.min_rows ?? 0;
  const maxRows = field.max_rows ?? 500;
  const totalPages = Math.max(1, Math.ceil(rows.length / PAGE_SIZE));
  const safePage = Math.min(page, totalPages - 1);
  const pageRows = rows.slice(safePage * PAGE_SIZE, (safePage + 1) * PAGE_SIZE);

  const handleAddRow = () => {
    if (rows.length >= maxRows) return;
    const rowId = `row_${Date.now().toString(36)}_${seqRef.current++}`;
    const newRow: Record<string, unknown> = { _row_id: rowId };
    for (const col of columns) {
      if (col.sub_columns && col.sub_columns.length > 0) {
        newRow[col.name] = [];
      } else if (col.type === 'boolean') {
        newRow[col.name] = false;
      } else {
        newRow[col.name] = '';
      }
    }
    const next = [...rows, newRow];
    onChange(next, !onPatchRow);
    onPatchRow?.({
      section_aspect: sectionAspect,
      field: field.name,
      row_op: 'insert',
      row_id: rowId,
      value: newRow,
    });
  };

  const handleDeleteRow = (rowId: string) => {
    if (rows.length <= minRows) return;
    const next = rows.filter((r) => String(r._row_id) !== rowId);
    onChange(next, !onPatchRow);
    onPatchRow?.({
      section_aspect: sectionAspect,
      field: field.name,
      row_op: 'delete',
      row_id: rowId,
    });
  };

  const handleCellChange = (rowId: string, colName: string, nextVal: unknown) => {
    let updatedRow: Record<string, unknown> | null = null;
    const next = rows.map((r) => {
      if (String(r._row_id) !== rowId) return r;
      updatedRow = { ...r, [colName]: nextVal };
      return updatedRow;
    });
    onChange(next, false);
    if (updatedRow && onPatchRow) {
      onPatchRow({
        section_aspect: sectionAspect,
        field: field.name,
        row_op: 'update',
        row_id: rowId,
        value: { [colName]: nextVal },
      });
    }
  };

  const activeDrawerRow = drawerState
    ? rows.find((r) => String(r._row_id) === drawerState.rowId)
    : null;

  return (
    <div className="a2ui-record-list" data-testid={`a2ui-record-list-${field.name}`}>
      {field.rows_truncated && (
        <div className="a2ui-banner a2ui-banner-warning">
          当前仅展示前 {rows.length} 行（共 {field.total_rows ?? rows.length} 行）。
        </div>
      )}

      <div className="a2ui-record-toolbar">
        <span className="a2ui-record-count">
          共 {rows.length} 行{field.max_rows ? ` / 上限 ${field.max_rows}` : ''}
        </span>
        {!isDisabled && (
          <button
            type="button"
            className="a2ui-btn-primary"
            disabled={rows.length >= maxRows}
            onClick={handleAddRow}
          >
            + 添加一行
          </button>
        )}
      </div>

      {rows.length === 0 ? (
        <div className="a2ui-empty-hint">暂无明细记录，点击「+ 添加一行」开始录入。</div>
      ) : (
        <div className="a2ui-table-scroll">
          <table className="a2ui-table">
            <thead>
              <tr>
                <th>#</th>
                {columns.map((col) => (
                  <th key={col.name}>
                    {col.label ?? col.name}
                    {col.required && <span className="a2ui-required">*</span>}
                  </th>
                ))}
                {!isDisabled && <th>操作</th>}
              </tr>
            </thead>
            <tbody>
              {pageRows.map((row, localIdx) => {
                const rowId = String(row._row_id);
                const globalIdx = safePage * PAGE_SIZE + localIdx;
                const expandCol = columns.find(
                  (c) =>
                    (c.sub_columns?.length ?? 0) > 0 &&
                    (c.nested_mode ?? field.nested_mode) === 'expand_row',
                );
                return (
                  <React.Fragment key={rowId}>
                    <tr data-row-id={rowId}>
                      <td>{globalIdx + 1}</td>
                      {columns.map((col) => {
                        const isNested = (col.sub_columns?.length ?? 0) > 0;
                        if (isNested) {
                          const subRows = Array.isArray(row[col.name])
                            ? (row[col.name] as Record<string, unknown>[])
                            : [];
                          const mode = col.nested_mode ?? field.nested_mode ?? 'sub_drawer';
                          return (
                            <td key={col.name}>
                              <div className="a2ui-nested-cell">
                                <span className="a2ui-badge">共 {subRows.length} 项</span>
                                <button
                                  type="button"
                                  className="a2ui-btn-link"
                                  onClick={() => {
                                    if (mode === 'expand_row') {
                                      setExpandedRowId((cur) => (cur === rowId ? null : rowId));
                                    } else {
                                      setDrawerState({ rowId, col });
                                    }
                                  }}
                                >
                                  {mode === 'expand_row'
                                    ? expandedRowId === rowId
                                      ? '收起明细'
                                      : '展开明细'
                                    : '编辑明细'}
                                </button>
                              </div>
                            </td>
                          );
                        }
                        return (
                          <td key={col.name}>
                            {renderRecordCellControl(
                              col,
                              row[col.name],
                              row,
                              isDisabled,
                              (v) => handleCellChange(rowId, col.name, v),
                              onQueryValueSet,
                            )}
                          </td>
                        );
                      })}
                      {!isDisabled && (
                        <td>
                          <button
                            type="button"
                            className="a2ui-btn-mini a2ui-btn-danger"
                            disabled={rows.length <= minRows}
                            aria-label={`删除第 ${globalIdx + 1} 行`}
                            onClick={() => handleDeleteRow(rowId)}
                          >
                            删除
                          </button>
                        </td>
                      )}
                    </tr>
                    {expandCol && expandedRowId === rowId && (
                      <tr className="a2ui-expanded-row">
                        <td colSpan={columns.length + (isDisabled ? 1 : 2)}>
                          <div className="a2ui-expanded-box">
                            <div className="a2ui-expanded-title">
                              {expandCol.label ?? expandCol.name}（行内展开）
                            </div>
                            <RecordListWidget
                              field={{
                                name: `${field.name}_${rowId}_${expandCol.name}`,
                                label: expandCol.label ?? expandCol.name,
                                type: 'array',
                                widget: 'record_list',
                                required: false,
                                record_columns: expandCol.sub_columns,
                              }}
                              value={row[expandCol.name]}
                              disabled={isDisabled}
                              onChange={(subNext) => handleCellChange(rowId, expandCol.name, subNext)}
                              onQueryValueSet={onQueryValueSet}
                            />
                          </div>
                        </td>
                      </tr>
                    )}
                  </React.Fragment>
                );
              })}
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
            第 {safePage + 1} / {totalPages} 页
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

      {drawerState && activeDrawerRow && (
        <RecordSubDrawer
          open
          title={`编辑 ${drawerState.col.label ?? drawerState.col.name}`}
          columns={drawerState.col.sub_columns ?? []}
          rows={
            Array.isArray(activeDrawerRow[drawerState.col.name])
              ? (activeDrawerRow[drawerState.col.name] as Record<string, unknown>[])
              : []
          }
          disabled={isDisabled}
          onChange={(nextSub) =>
            handleCellChange(drawerState.rowId, drawerState.col.name, nextSub)
          }
          onClose={() => setDrawerState(null)}
          onQueryValueSet={onQueryValueSet}
        />
      )}
    </div>
  );
};
