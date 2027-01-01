import React from 'react';
import { normalizeWidgetId } from '../../catalog';
import type { A2UIField, UIRecordColumn, ValueSetQueryParams, ValueSetQueryResult } from '../../types';
import { AtomicInputs } from '../AtomicInputs';
import { RemoteSelectWidget } from './RemoteSelectWidget';

export interface RecordSubDrawerProps {
  open: boolean;
  title: string;
  columns: UIRecordColumn[];
  rows: Record<string, unknown>[];
  disabled?: boolean;
  mobileBottomSheet?: boolean;
  onChange: (nextRows: Record<string, unknown>[]) => void;
  onClose: () => void;
  onQueryValueSet?: (params: ValueSetQueryParams) => Promise<ValueSetQueryResult>;
}

function makeSubRowId(): string {
  return `sub_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
}

export function renderRecordCellControl(
  col: UIRecordColumn,
  val: unknown,
  rowValues: Record<string, unknown>,
  disabled: boolean,
  onChange: (nextVal: unknown) => void,
  onQueryValueSet?: (params: ValueSetQueryParams) => Promise<ValueSetQueryResult>,
): React.ReactNode {
  const widget = normalizeWidgetId(col.widget ?? (col.type === 'number' || col.type === 'integer' ? 'number_input' : col.type === 'boolean' ? 'switch' : 'text_input'));
  const syntheticField: A2UIField = {
    name: col.name,
    label: col.label ?? col.name,
    type: col.type ?? 'string',
    widget,
    required: Boolean(col.required),
    placeholder: col.placeholder,
    value_set: col.value_set,
    depends_on: col.depends_on,
    value: val,
  };
  if (widget === 'remote_select') {
    return (
      <RemoteSelectWidget
        field={syntheticField}
        value={val}
        sectionValues={rowValues}
        disabled={disabled}
        onChange={(v) => onChange(v)}
        onQueryValueSet={onQueryValueSet}
      />
    );
  }
  return (
    <AtomicInputs
      field={syntheticField}
      widget={widget}
      value={val}
      disabled={disabled}
      onChange={(v) => onChange(v)}
    />
  );
}

export const RecordSubDrawer: React.FC<RecordSubDrawerProps> = ({
  open,
  title,
  columns,
  rows,
  disabled = false,
  mobileBottomSheet = false,
  onChange,
  onClose,
  onQueryValueSet,
}) => {
  if (!open) return null;

  const addSubRow = () => {
    const empty: Record<string, unknown> = { _row_id: makeSubRowId() };
    for (const c of columns) {
      empty[c.name] = c.type === 'boolean' ? false : '';
    }
    onChange([...rows, empty]);
  };

  const updateSubCell = (idx: number, colName: string, nextVal: unknown) => {
    const next = rows.map((r, i) => (i === idx ? { ...r, [colName]: nextVal } : r));
    onChange(next);
  };

  const removeSubRow = (idx: number) => {
    onChange(rows.filter((_, i) => i !== idx));
  };

  return (
    <div
      className={`a2ui-subdrawer-backdrop${mobileBottomSheet ? ' is-mobile-sheet' : ''}`}
      role="dialog"
      aria-modal="true"
      aria-label={title}
    >
      <div className="a2ui-subdrawer-panel">
        <div className="a2ui-sheet-handle-bar a2ui-subdrawer-handle" aria-hidden="true">
          <span className="a2ui-sheet-handle" />
        </div>
        <div className="a2ui-subdrawer-header">
          <h4>{title}</h4>
          <button type="button" className="a2ui-btn-secondary" onClick={onClose}>
            完成返回
          </button>
        </div>

        <div className="a2ui-subdrawer-body">
          {rows.length === 0 ? (
            <div className="a2ui-empty-hint">暂无明细行，点击下方按钮添加。</div>
          ) : (
            <div className="a2ui-table-scroll">
              <table className="a2ui-table">
                <thead>
                  <tr>
                    {columns.map((col) => (
                      <th key={col.name}>{col.label ?? col.name}</th>
                    ))}
                    {!disabled && <th>操作</th>}
                  </tr>
                </thead>
                <tbody>
                  {rows.map((row, idx) => (
                    <tr key={String(row._row_id ?? idx)}>
                      {columns.map((col) => (
                        <td key={col.name}>
                          {renderRecordCellControl(
                            col,
                            row[col.name],
                            row,
                            disabled,
                            (v) => updateSubCell(idx, col.name, v),
                            onQueryValueSet,
                          )}
                        </td>
                      ))}
                      {!disabled && (
                        <td>
                          <button
                            type="button"
                            className="a2ui-btn-mini a2ui-btn-danger"
                            aria-label={`删除子行 ${idx + 1}`}
                            onClick={() => removeSubRow(idx)}
                          >
                            删除
                          </button>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>

        {!disabled && (
          <div className="a2ui-subdrawer-footer">
            <button type="button" className="a2ui-btn-primary" onClick={addSubRow}>
              + 添加子行
            </button>
          </div>
        )}
      </div>
    </div>
  );
};
