import { useState } from 'react';
import { ChevronDown, ChevronRight, Sparkles } from 'lucide-react';
import type { A2UIField, A2UIOption } from '../../../api/bizSessionTypes';

export interface TableEditorWidgetProps {
  field: A2UIField;
  value: unknown;
  onChange: (nextValue: Record<string, Record<string, string>>) => void;
  disabled?: boolean;
  mobileMode?: boolean;
}

interface NormalizedRow {
  key: string;
  label: string;
  disabled: boolean;
  disabledReason?: string;
}

function normalizeRows(field: A2UIField): NormalizedRow[] {
  const rk = field.row_key || 'id';
  const rl = field.row_label || 'name';
  const raw = Array.isArray(field.rows) && field.rows.length > 0 ? field.rows : [{ id: 'default', name: '默认规格', status: 'on_sale' }];
  return raw.map((item, idx) => {
    const rec = (item && typeof item === 'object' ? item : {}) as Record<string, unknown>;
    const key = String(rec[rk] ?? `row_${idx}`);
    const label = String(rec[rl] ?? key);
    const statusBlocked = Boolean(field.cell?.disabled_when?.includes("status != 'on_sale'")) && rec.status !== undefined && rec.status !== 'on_sale';
    const rowDisabled = Boolean(rec.disabled) || statusBlocked;
    const reason = (rec.disabled_reason as string | undefined) || (statusBlocked ? field.cell?.disabled_reason : undefined);
    return { key, label, disabled: rowDisabled, disabledReason: reason };
  });
}

function normalizeGrid(value: unknown): Record<string, Record<string, string>> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  const out: Record<string, Record<string, string>> = {};
  for (const [rk, rv] of Object.entries(value as Record<string, unknown>)) {
    if (!rv || typeof rv !== 'object') continue;
    out[rk] = {};
    for (const [ck, cv] of Object.entries(rv as Record<string, unknown>)) {
      if (cv !== undefined && cv !== null) out[rk][ck] = String(cv);
    }
  }
  return out;
}

interface BatchFillBarProps {
  columns: A2UIOption[];
  disabled?: boolean;
  onApply: (colKey: string, val: string) => void;
}

function BatchFillBar({ columns, disabled, onApply }: BatchFillBarProps) {
  const [targetCol, setTargetCol] = useState(columns[0]?.value ?? '');
  const [fillVal, setFillVal] = useState('');
  const activeCol = targetCol || columns[0]?.value || '';

  return (
    <div className="a2ui-batch-bar">
      <Sparkles size={14} aria-hidden="true" />
      <select aria-label="批量填充列" value={activeCol} disabled={disabled} onChange={(e) => setTargetCol(e.target.value)}>
        {columns.map((c) => (
          <option key={c.value} value={c.value}>{c.label}</option>
        ))}
      </select>
      <input
        aria-label="批量填充值"
        type="number"
        step="0.01"
        placeholder="输入批量值"
        value={fillVal}
        disabled={disabled}
        onChange={(e) => setFillVal(e.target.value)}
      />
      <button type="button" disabled={disabled || !activeCol || !fillVal.trim()} onClick={() => onApply(activeCol, fillVal.trim())}>
        一键填充
      </button>
    </div>
  );
}

interface AccordionCardsProps {
  rows: NormalizedRow[];
  columns: A2UIOption[];
  grid: Record<string, Record<string, string>>;
  disabled?: boolean;
  onCellChange: (rowKey: string, colKey: string, val: string) => void;
}

function AccordionCards({ rows, columns, grid, disabled, onCellChange }: AccordionCardsProps) {
  const firstOpen = rows.find((r) => !r.disabled)?.key ?? rows[0]?.key;
  const [openMap, setOpenMap] = useState<Record<string, boolean>>(() => (firstOpen ? { [firstOpen]: true } : {}));
  const toggle = (key: string) => setOpenMap((prev) => ({ ...prev, [key]: !prev[key] }));

  return (
    <div className="a2ui-accordion-list" data-testid="table-editor-accordion">
      {rows.map((row) => {
        const expanded = Boolean(openMap[row.key]);
        const rowData = grid[row.key] ?? {};
        const filled = columns.filter((c) => rowData[c.value]).map((c) => `${c.label}:${rowData[c.value]}`).join(' / ');
        return (
          <div key={row.key} className={`a2ui-accordion-card${row.disabled ? ' is-disabled' : ''}`}>
            <button type="button" className="a2ui-accordion-header" aria-expanded={expanded} onClick={() => toggle(row.key)}>
              {expanded ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
              <span className="a2ui-accordion-title">{row.label}</span>
              <span className="a2ui-accordion-summary">{row.disabledReason || filled || '点击展开填写'}</span>
            </button>
            {expanded && (
              <div className="a2ui-accordion-body">
                {columns.map((col) => (
                  <label key={col.value} className="a2ui-accordion-row">
                    <span>{col.label}</span>
                    <input
                      aria-label={`${row.label}-${col.label}`}
                      type="number"
                      step="0.01"
                      disabled={disabled || row.disabled}
                      value={rowData[col.value] ?? ''}
                      onChange={(e) => onCellChange(row.key, col.value, e.target.value)}
                    />
                  </label>
                ))}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

export function TableEditorWidget({ field, value, onChange, disabled, mobileMode }: TableEditorWidgetProps) {
  const rows = normalizeRows(field);
  const columns: A2UIOption[] = field.columns && field.columns.length > 0 ? field.columns : [{ value: 'price', label: '价格' }];
  const grid = normalizeGrid(value);
  const isAccordionCompact = field.mobile_compact === 'accordion_card' || field.mobile_compact === 'accordion_cards';
  const useAccordion =
    mobileMode === true ||
    (mobileMode !== false && ((typeof window !== 'undefined' && window.innerWidth <= 768) || isAccordionCompact));

  const handleCellChange = (rowKey: string, colKey: string, nextVal: string) => {
    const nextGrid: Record<string, Record<string, string>> = {
      ...grid,
      [rowKey]: { ...(grid[rowKey] ?? {}), [colKey]: nextVal },
    };
    onChange(nextGrid);
  };

  const handleBatchApply = (colKey: string, val: string) => {
    const nextGrid: Record<string, Record<string, string>> = { ...grid };
    for (const row of rows) {
      if (row.disabled) continue;
      nextGrid[row.key] = { ...(nextGrid[row.key] ?? {}), [colKey]: val };
    }
    onChange(nextGrid);
  };

  return (
    <div className="a2ui-table-editor">
      {columns.length > 0 && <BatchFillBar columns={columns} disabled={disabled} onApply={handleBatchApply} />}
      {useAccordion ? (
        <AccordionCards rows={rows} columns={columns} grid={grid} disabled={disabled} onCellChange={handleCellChange} />
      ) : (
        <div className="a2ui-table-wrap" data-testid="table-editor-table">
          <table className="a2ui-table">
            <thead>
              <tr>
                <th>规格</th>
                {columns.map((c) => <th key={c.value}>{c.label}</th>)}
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.key} className={row.disabled ? 'is-disabled' : ''}>
                  <td>
                    <div>{row.label}</div>
                    {row.disabledReason && <small className="a2ui-disabled-reason">{row.disabledReason}</small>}
                  </td>
                  {columns.map((col) => (
                    <td key={col.value}>
                      <input
                        aria-label={`${row.label}-${col.label}`}
                        type="number"
                        step="0.01"
                        disabled={disabled || row.disabled}
                        value={grid[row.key]?.[col.value] ?? ''}
                        onChange={(e) => handleCellChange(row.key, col.value, e.target.value)}
                      />
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
