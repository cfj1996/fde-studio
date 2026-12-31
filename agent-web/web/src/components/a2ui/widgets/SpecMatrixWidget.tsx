import { useState } from 'react';
import { ChevronDown, ChevronRight, Plus } from 'lucide-react';
import type { A2UIField, SpecAxis, SpecSkuRow } from '../../../api/bizSessionTypes';

export interface SpecMatrixValue {
  axes: SpecAxis[];
  skus: SpecSkuRow[];
}

export interface SpecMatrixWidgetProps {
  field: A2UIField;
  value: unknown;
  onChange: (nextValue: SpecMatrixValue) => void;
  disabled?: boolean;
  mobileMode?: boolean;
}

const DEFAULT_AXES: SpecAxis[] = [
  { name: '颜色', values: ['默认'] },
  { name: '尺码', values: ['均码'] },
];

export function buildCartesianSkus(axes: SpecAxis[], existing: SpecSkuRow[]): SpecSkuRow[] {
  const active = axes.filter((a) => a.values.length > 0);
  if (active.length === 0) return [];
  const prevByKey = new Map(existing.map((s) => [s.key, s]));
  let combos: Array<Record<string, string>> = [{}];
  for (const axis of active) {
    combos = combos.flatMap((c) => axis.values.map((v) => ({ ...c, [axis.name]: v })));
  }
  return combos.map((specs) => {
    const key = active.map((a) => `${a.name}:${specs[a.name]}`).join('|');
    const prev = prevByKey.get(key);
    return {
      sku_id: prev?.sku_id,
      key,
      specs,
      label: active.map((a) => specs[a.name]).join(' / '),
      price: prev?.price ?? '',
      stock: prev?.stock ?? '',
      status: prev?.status ?? 'on_sale',
    };
  });
}

function normalizeSpecValue(value: unknown): SpecMatrixValue {
  if (value && typeof value === 'object' && !Array.isArray(value)) {
    const rec = value as Partial<SpecMatrixValue>;
    const axes = Array.isArray(rec.axes) && rec.axes.length > 0 ? rec.axes : DEFAULT_AXES;
    const skus = Array.isArray(rec.skus) && rec.skus.length > 0 ? rec.skus : buildCartesianSkus(axes, []);
    return { axes, skus };
  }
  return { axes: DEFAULT_AXES, skus: buildCartesianSkus(DEFAULT_AXES, []) };
}

interface AxisEditorProps {
  axes: SpecAxis[];
  disabled?: boolean;
  onAddAxisValue: (axisName: string, val: string) => void;
}

function AxisEditor({ axes, disabled, onAddAxisValue }: AxisEditorProps) {
  const [draftVals, setDraftVals] = useState<Record<string, string>>({});
  const handleAdd = (axisName: string) => {
    const next = (draftVals[axisName] ?? '').trim();
    if (!next) return;
    onAddAxisValue(axisName, next);
    setDraftVals((prev) => ({ ...prev, [axisName]: '' }));
  };

  return (
    <div className="a2ui-spec-axes">
      {axes.map((axis) => (
        <div key={axis.name} className="a2ui-spec-axis-row">
          <strong>{axis.name}</strong>
          <div className="a2ui-chip-row">
            {axis.values.map((v) => <span key={v} className="a2ui-chip">{v}</span>)}
          </div>
          <div className="a2ui-spec-axis-add">
            <input
              aria-label={`新增${axis.name}选项`}
              type="text"
              placeholder={`添加${axis.name}`}
              disabled={disabled}
              value={draftVals[axis.name] ?? ''}
              onChange={(e) => setDraftVals((prev) => ({ ...prev, [axis.name]: e.target.value }))}
            />
            <button type="button" disabled={disabled} onClick={() => handleAdd(axis.name)}>
              <Plus size={13} />
              {`添加${axis.name}`}
            </button>
          </div>
        </div>
      ))}
    </div>
  );
}

interface SpecAccordionProps {
  skus: SpecSkuRow[];
  disabled?: boolean;
  onSkuPatch: (key: string, patch: Partial<SpecSkuRow>) => void;
}

function SpecAccordionList({ skus, disabled, onSkuPatch }: SpecAccordionProps) {
  const [openMap, setOpenMap] = useState<Record<string, boolean>>(() => (skus[0] ? { [skus[0].key]: true } : {}));
  const toggle = (key: string) => setOpenMap((prev) => ({ ...prev, [key]: !prev[key] }));

  return (
    <div className="a2ui-accordion-list" data-testid="spec-matrix-accordion">
      {skus.map((sku) => {
        const expanded = Boolean(openMap[sku.key]);
        return (
          <div key={sku.key} className="a2ui-accordion-card">
            <button type="button" className="a2ui-accordion-header" aria-expanded={expanded} onClick={() => toggle(sku.key)}>
              {expanded ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
              <span className="a2ui-accordion-title">{sku.label}</span>
              <span className="a2ui-accordion-summary">售价:{sku.price || '-'} / 库存:{sku.stock || '-'}</span>
            </button>
            {expanded && (
              <div className="a2ui-accordion-body">
                <label className="a2ui-accordion-row">
                  <span>售价</span>
                  <input aria-label={`${sku.label}-售价`} type="number" step="0.01" disabled={disabled} value={sku.price ?? ''} onChange={(e) => onSkuPatch(sku.key, { price: e.target.value })} />
                </label>
                <label className="a2ui-accordion-row">
                  <span>库存</span>
                  <input aria-label={`${sku.label}-库存`} type="number" step="1" disabled={disabled} value={sku.stock ?? ''} onChange={(e) => onSkuPatch(sku.key, { stock: e.target.value })} />
                </label>
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

export function SpecMatrixWidget({ field, value, onChange, disabled, mobileMode }: SpecMatrixWidgetProps) {
  const model = normalizeSpecValue(value);
  const [batchPrice, setBatchPrice] = useState('');
  const [batchStock, setBatchStock] = useState('');
  const isAccordionCompact = field.mobile_compact === 'accordion_card' || field.mobile_compact === 'accordion_cards';
  const useAccordion =
    mobileMode === true ||
    (mobileMode !== false && ((typeof window !== 'undefined' && window.innerWidth <= 768) || isAccordionCompact));

  const handleAddAxisValue = (axisName: string, val: string) => {
    const nextAxes = model.axes.map((a) =>
      a.name === axisName && !a.values.includes(val) ? { ...a, values: [...a.values, val] } : a,
    );
    onChange({ axes: nextAxes, skus: buildCartesianSkus(nextAxes, model.skus) });
  };

  const handleSkuPatch = (key: string, patch: Partial<SpecSkuRow>) => {
    onChange({ axes: model.axes, skus: model.skus.map((s) => (s.key === key ? { ...s, ...patch } : s)) });
  };

  const handleBatchFill = () => {
    const nextSkus = model.skus.map((s) => ({
      ...s,
      price: batchPrice.trim() ? batchPrice.trim() : s.price,
      stock: batchStock.trim() ? batchStock.trim() : s.stock,
    }));
    onChange({ axes: model.axes, skus: nextSkus });
  };

  return (
    <div className="a2ui-spec-matrix">
      <AxisEditor axes={model.axes} disabled={disabled} onAddAxisValue={handleAddAxisValue} />
      <div className="a2ui-batch-bar">
        <input aria-label="批量售价" type="number" step="0.01" placeholder="批量售价" disabled={disabled} value={batchPrice} onChange={(e) => setBatchPrice(e.target.value)} />
        <input aria-label="批量库存" type="number" step="1" placeholder="批量库存" disabled={disabled} value={batchStock} onChange={(e) => setBatchStock(e.target.value)} />
        <button type="button" disabled={disabled || (!batchPrice.trim() && !batchStock.trim())} onClick={handleBatchFill}>批量填充</button>
      </div>
      {useAccordion ? (
        <SpecAccordionList skus={model.skus} disabled={disabled} onSkuPatch={handleSkuPatch} />
      ) : (
        <div className="a2ui-table-wrap" data-testid="spec-matrix-table">
          <table className="a2ui-table">
            <thead>
              <tr><th>规格组合</th><th>售价</th><th>库存</th></tr>
            </thead>
            <tbody>
              {model.skus.map((sku) => (
                <tr key={sku.key}>
                  <td>{sku.label}</td>
                  <td><input aria-label={`${sku.label}-售价`} type="number" step="0.01" disabled={disabled} value={sku.price ?? ''} onChange={(e) => handleSkuPatch(sku.key, { price: e.target.value })} /></td>
                  <td><input aria-label={`${sku.label}-库存`} type="number" step="1" disabled={disabled} value={sku.stock ?? ''} onChange={(e) => handleSkuPatch(sku.key, { stock: e.target.value })} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
