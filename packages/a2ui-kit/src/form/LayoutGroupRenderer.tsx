import React, { useState } from 'react';
import type { A2UIField, UILayoutGroup } from '../types';

export interface LayoutGroupRendererProps {
  layout?: UILayoutGroup[];
  fields: A2UIField[];
  renderField: (field: A2UIField) => React.ReactNode;
}

const CollapsibleBlock: React.FC<{
  group: UILayoutGroup;
  fields: A2UIField[];
  renderField: (field: A2UIField) => React.ReactNode;
}> = ({ group, fields, renderField }) => {
  const [open, setOpen] = useState(!group.default_collapsed);
  return (
    <div className="a2ui-layout-collapsible" data-layout-id={group.id}>
      <button
        type="button"
        className="a2ui-collapsible-toggle"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        <span>{group.title ?? '高级设置'}</span>
        <span>{open ? '收起' : '展开'}</span>
      </button>
      {open && <div className="a2ui-layout-stack">{fields.map(renderField)}</div>}
    </div>
  );
};

export const LayoutGroupRenderer: React.FC<LayoutGroupRendererProps> = ({
  layout,
  fields,
  renderField,
}) => {
  const visibleFields = fields.filter((f) => !f.hidden);
  const [activeTabIdx, setActiveTabIdx] = useState(0);

  if (!layout || layout.length === 0) {
    return <div className="a2ui-layout-stack">{visibleFields.map(renderField)}</div>;
  }

  const byName = new Map(visibleFields.map((f) => [f.name, f]));
  const placed = new Set<string>();
  const resolveFields = (names?: string[]) => {
    const out: A2UIField[] = [];
    for (const n of names ?? []) {
      const f = byName.get(n);
      if (f && !placed.has(n)) {
        placed.add(n);
        out.push(f);
      }
    }
    return out;
  };

  const tabGroups = layout.filter((g) => g.type === 'tabs');
  const otherGroups = layout.filter((g) => g.type !== 'tabs');

  const tabResolved = tabGroups.map((g) => ({ group: g, items: resolveFields(g.fields) }));
  const otherResolved = otherGroups.map((g) => ({ group: g, items: resolveFields(g.fields) }));
  const leftovers = visibleFields.filter((f) => !placed.has(f.name));

  return (
    <div className="a2ui-layout-root">
      {tabResolved.length > 0 && (
        <div className="a2ui-layout-tabs">
          <div className="a2ui-tabs-bar" role="tablist">
            {tabResolved.map((entry, idx) => (
              <button
                key={entry.group.id}
                type="button"
                role="tab"
                aria-selected={idx === activeTabIdx}
                className={`a2ui-tab-btn${idx === activeTabIdx ? ' is-active' : ''}`}
                onClick={() => setActiveTabIdx(idx)}
              >
                {entry.group.title ?? entry.group.id}
              </button>
            ))}
          </div>
          <div className="a2ui-layout-stack">
            {(tabResolved[activeTabIdx]?.items ?? []).map(renderField)}
          </div>
        </div>
      )}

      {otherResolved.map(({ group, items }) => {
        if (items.length === 0) return null;
        if (group.type === 'collapsible') {
          return (
            <CollapsibleBlock
              key={group.id}
              group={group}
              fields={items}
              renderField={renderField}
            />
          );
        }
        if (group.type === 'columns') {
          return (
            <div key={group.id} className="a2ui-layout-group" data-layout-id={group.id}>
              {group.title && <div className="a2ui-layout-title">{group.title}</div>}
              <div className="a2ui-layout-columns">{items.map(renderField)}</div>
            </div>
          );
        }
        return (
          <div key={group.id} className="a2ui-layout-group" data-layout-id={group.id}>
            {group.title && <div className="a2ui-layout-title">{group.title}</div>}
            <div className="a2ui-layout-stack">{items.map(renderField)}</div>
          </div>
        );
      })}

      {leftovers.length > 0 && <div className="a2ui-layout-stack">{leftovers.map(renderField)}</div>}
    </div>
  );
};
