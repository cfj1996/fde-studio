import React from 'react';
import type { A2UIViewActionPayload, A2UIViewBlock, UIRowAction } from '../types';

export interface ChoiceCardsBlockProps {
  block: A2UIViewBlock;
  onAction?: (payload: A2UIViewActionPayload) => void;
}

function resolvePrefill(
  action: UIRowAction,
  item: Record<string, unknown>,
): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, expr] of Object.entries(action.prefill ?? {})) {
    const clean = expr.replace(/^row\./, '');
    out[k] = clean in item ? item[clean] : expr;
  }
  return out;
}

export const ChoiceCardsBlock: React.FC<ChoiceCardsBlockProps> = ({ block, onAction }) => {
  const items = block.items ?? block.rows ?? [];
  const actions = block.row_actions ?? [];

  return (
    <div className="a2ui-view-block" data-block-type="choice_cards">
      {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
      <div className="a2ui-choice-grid">
        {items.map((item, idx) => {
          const title = String(item.title ?? item.label ?? item.name ?? `方案 ${idx + 1}`);
          const subtitle = item.subtitle ? String(item.subtitle) : '';
          const badge = item.badge ? String(item.badge) : '';
          const description = item.description ? String(item.description) : '';
          return (
            <div key={String(item.id ?? idx)} className="a2ui-choice-card">
              <div className="a2ui-choice-head">
                <strong>{title}</strong>
                {badge && <span className="a2ui-badge">{badge}</span>}
              </div>
              {subtitle && <div className="a2ui-choice-sub">{subtitle}</div>}
              {description && <p className="a2ui-choice-desc">{description}</p>}
              {actions.length > 0 && onAction && (
                <div className="a2ui-choice-actions">
                  {actions.map((act) => (
                    <button
                      key={act.id}
                      type="button"
                      className="a2ui-btn-primary"
                      onClick={() =>
                        onAction({
                          actionId: act.id,
                          label: act.label,
                          opId: act.op,
                          prefill: resolvePrefill(act, item),
                          selectedRows: [item],
                        })
                      }
                    >
                      {act.label}
                    </button>
                  ))}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
};
