import React from 'react';
import type { A2UIViewBlock } from '../types';

export interface StatusTimelineBlockProps {
  block: A2UIViewBlock;
}

export const StatusTimelineBlock: React.FC<StatusTimelineBlockProps> = ({ block }) => {
  if (block.type === 'alert_banner') {
    const tone = block.tone ?? 'info';
    return (
      <div className={`a2ui-banner a2ui-banner-${tone}`} data-block-type="alert_banner" role="status">
        {block.title && <strong>{block.title}：</strong>}
        <span>{block.content ?? ''}</span>
      </div>
    );
  }

  const items = block.items ?? block.rows ?? [];
  return (
    <div className="a2ui-view-block" data-block-type="status_timeline">
      {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
      <ol className="a2ui-timeline">
        {items.map((item, idx) => {
          const title = String(item.title ?? item.step ?? item.label ?? `步骤 ${idx + 1}`);
          const status = String(item.status ?? '');
          const time = String(item.time ?? item.at ?? '');
          const desc = String(item.description ?? item.detail ?? '');
          return (
            <li key={String(item.id ?? idx)} className={`a2ui-timeline-item${status ? ` is-${status}` : ''}`}>
              <div className="a2ui-timeline-dot" />
              <div className="a2ui-timeline-content">
                <div className="a2ui-timeline-head">
                  <strong>{title}</strong>
                  {status && <span className="a2ui-badge">{status}</span>}
                  {time && <span className="a2ui-timeline-time">{time}</span>}
                </div>
                {desc && <div className="a2ui-timeline-desc">{desc}</div>}
              </div>
            </li>
          );
        })}
      </ol>
    </div>
  );
};
