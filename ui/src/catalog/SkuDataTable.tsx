import type { SkuRow } from '../types/a2ui';
import { useI18n } from '../i18n';
import { Badge } from './Badge';
import { EmptyState } from './EmptyState';

export interface SkuColumnDef {
  key: string;
  label: string;
  editable?: boolean;
  inputType?: 'text' | 'number';
  align?: 'left' | 'right';
}

export interface SkuDataTableProps {
  title?: string;
  rows: SkuRow[];
  columns?: SkuColumnDef[];
  /** Stable semantic SKU IDs (never raw array indices). */
  selectedIds?: string[];
  readOnly?: boolean;
  onSelectionChange?: (selectedSkuIds: string[]) => void;
  onRowEdit?: (skuId: string, field: string, value: string | number) => void;
}

export function SkuDataTable({
  title,
  rows,
  columns,
  selectedIds = [],
  readOnly = false,
  onSelectionChange,
  onRowEdit,
}: SkuDataTableProps) {
  const { t } = useI18n();
  const resolvedColumns: SkuColumnDef[] = columns ?? [
    { key: 'skuId', label: t('skuTable.col.skuId') },
    { key: 'name', label: t('skuTable.col.name') },
    { key: 'currentStock', label: t('skuTable.col.currentStock'), align: 'right' },
    { key: 'costPrice', label: t('skuTable.col.costPrice'), align: 'right' },
    { key: 'salePrice', label: t('skuTable.col.salePrice'), editable: true, inputType: 'number', align: 'right' },
    { key: 'suggestedQty', label: t('skuTable.col.suggestedQty'), editable: true, inputType: 'number', align: 'right' },
  ];

  if (rows.length === 0) {
    return (
      <EmptyState
        title={t('skuTable.emptyTitle')}
        description={t('skuTable.emptyDesc')}
      />
    );
  }

  const selectedSet = new Set(selectedIds);
  const allSelected = rows.length > 0 && rows.every((r) => selectedSet.has(r.skuId));

  const toggleRow = (skuId: string) => {
    if (!onSelectionChange) return;
    const next = new Set(selectedSet);
    if (next.has(skuId)) {
      next.delete(skuId);
    } else {
      next.add(skuId);
    }
    onSelectionChange(Array.from(next));
  };

  const toggleAll = () => {
    if (!onSelectionChange) return;
    if (allSelected) {
      onSelectionChange([]);
    } else {
      onSelectionChange(rows.map((r) => r.skuId));
    }
  };

  return (
    <div className="fde-card" data-testid="sku-data-table">
      <div className="fde-card-header">
        <div className="fde-row">
          <h4 className="fde-card-title">{title ?? t('skuTable.defaultTitle')}</h4>
          <Badge tone="neutral">{t('skuTable.skuCount', { count: rows.length })}</Badge>
          {selectedIds.length > 0 && <Badge tone="info">{t('skuTable.selectedCount', { count: selectedIds.length })}</Badge>}
        </div>
        {readOnly && <Badge tone="purple">{t('common.frozenReadOnly')}</Badge>}
      </div>

      <div className="fde-table-wrap">
        <table className="fde-table">
          <thead>
            <tr>
              {onSelectionChange && (
                <th style={{ width: 38 }}>
                  <input
                    type="checkbox"
                    aria-label={t('skuTable.selectAllAria')}
                    checked={allSelected}
                    disabled={readOnly}
                    onChange={toggleAll}
                  />
                </th>
              )}
              {resolvedColumns.map((col) => (
                <th key={col.key} style={{ textAlign: col.align ?? 'left' }}>
                  {col.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => {
              const isSelected = selectedSet.has(row.skuId);
              return (
                <tr key={row.skuId} data-sku-id={row.skuId} data-selected={isSelected}>
                  {onSelectionChange && (
                    <td>
                      <input
                        type="checkbox"
                        aria-label={t('skuTable.selectSkuAria', { skuId: row.skuId })}
                        checked={isSelected}
                        disabled={readOnly}
                        onChange={() => toggleRow(row.skuId)}
                      />
                    </td>
                  )}
                  {resolvedColumns.map((col) => {
                    const cellVal = row[col.key];
                    const canEdit = Boolean(col.editable && !readOnly && onRowEdit);
                    return (
                      <td
                        key={`${row.skuId}-${col.key}`}
                        className={col.key === 'skuId' ? 'fde-mono' : undefined}
                        style={{ textAlign: col.align ?? 'left' }}
                      >
                        {canEdit ? (
                          <input
                            type={col.inputType ?? 'text'}
                            aria-label={t('skuTable.cellInputAria', { label: col.label, skuId: row.skuId })}
                            className="fde-input"
                            style={{ width: 96, textAlign: col.align ?? 'left', padding: '4px 7px' }}
                            value={cellVal === undefined || cellVal === null ? '' : String(cellVal)}
                            onChange={(e) => {
                              const nextVal =
                                col.inputType === 'number'
                                  ? e.target.value === ''
                                    ? 0
                                    : Number(e.target.value)
                                  : e.target.value;
                              onRowEdit?.(row.skuId, col.key, nextVal);
                            }}
                          />
                        ) : (
                          <span>{cellVal === undefined || cellVal === null ? '—' : String(cellVal)}</span>
                        )}
                      </td>
                    );
                  })}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}
