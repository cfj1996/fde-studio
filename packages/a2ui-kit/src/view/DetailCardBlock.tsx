import React from 'react';
import { sanitizeMediaUrl } from '../security/safeUrl';
import type { A2UIViewBlock } from '../types';

export interface DetailCardBlockProps {
  block: A2UIViewBlock;
}

export const DetailCardBlock: React.FC<DetailCardBlockProps> = ({ block }) => {
  if (block.type === 'media_preview') {
    const items = block.items ?? block.rows ?? [];
    return (
      <div className="a2ui-view-block" data-block-type="media_preview">
        {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
        <div className="a2ui-media-grid">
          {items.map((item, idx) => {
            const safeUrl = sanitizeMediaUrl(String(item.url ?? item.src ?? ''));
            if (!safeUrl) return null;
            const caption = String(item.title ?? item.label ?? `附件 ${idx + 1}`);
            return (
              <a
                key={`${safeUrl}-${idx}`}
                href={safeUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="a2ui-media-preview-card"
              >
                <img src={safeUrl} alt={caption} className="a2ui-media-thumb" />
                <span className="a2ui-media-caption">{caption}</span>
              </a>
            );
          })}
        </div>
      </div>
    );
  }

  if (block.type === 'markdown_block') {
    // Render strictly as sanitized plain paragraphs / bullet lines (zero dangerouslySetInnerHTML).
    const lines = (block.content ?? '').split('\n');
    return (
      <div className="a2ui-view-block a2ui-markdown-block" data-block-type="markdown_block">
        {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
        <div className="a2ui-markdown-body">
          {lines.map((line, idx) => {
            const trimmed = line.trim();
            if (!trimmed) return <div key={idx} className="a2ui-md-spacer" />;
            if (trimmed.startsWith('### ')) {
              return <h6 key={idx}>{trimmed.slice(4)}</h6>;
            }
            if (trimmed.startsWith('## ')) {
              return <h5 key={idx}>{trimmed.slice(3)}</h5>;
            }
            if (trimmed.startsWith('- ') || trimmed.startsWith('* ')) {
              return (
                <div key={idx} className="a2ui-md-bullet">
                  • {trimmed.slice(2)}
                </div>
              );
            }
            return <p key={idx}>{trimmed}</p>;
          })}
        </div>
      </div>
    );
  }

  // Default: detail_card key-value summary
  const items = block.items ?? block.rows ?? [];
  const pairs: Array<{ label: string; value: string }> = [];
  if (items.length === 1 && !('label' in items[0] && 'value' in items[0])) {
    for (const [k, v] of Object.entries(items[0])) {
      pairs.push({ label: k, value: typeof v === 'object' ? JSON.stringify(v) : String(v ?? '—') });
    }
  } else {
    for (const it of items) {
      pairs.push({
        label: String(it.label ?? it.key ?? ''),
        value: String(it.value ?? '—'),
      });
    }
  }

  return (
    <div className="a2ui-view-block" data-block-type="detail_card">
      {block.title && <h5 className="a2ui-view-block-title">{block.title}</h5>}
      <dl className="a2ui-detail-grid">
        {pairs.map((p, idx) => (
          <div key={`${p.label}-${idx}`} className="a2ui-detail-pair">
            <dt>{p.label}</dt>
            <dd>{p.value}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
};
