import React from 'react';
import type { A2UIViewBlock } from '../types';

export interface KpiGridBlockProps {
  block: A2UIViewBlock;
}

export const KpiGridBlock: React.FC<KpiGridBlockProps> = ({ block }) => {
  const items = block.items ?? block.rows ?? [];
  return (
    <div className="a2ui-view-block" data-block-type="kpi_grid">
      {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
      <div className="a2ui-kpi-grid">
        {items.map((item, idx) => {
          const label = String(item.label ?? item.title ?? `指标 ${idx + 1}`);
          const value = String(item.value ?? '—');
          const delta = item.delta !== undefined ? String(item.delta) : '';
          const tone = String(item.tone ?? '');
          return (
            <div key={String(item.id ?? idx)} className={`a2ui-kpi-card${tone ? ` is-${tone}` : ''}`}>
              <div className="a2ui-kpi-label">{label}</div>
              <div className="a2ui-kpi-value">{value}</div>
              {delta && <div className="a2ui-kpi-delta">{delta}</div>}
            </div>
          );
        })}
      </div>
    </div>
  );
};
