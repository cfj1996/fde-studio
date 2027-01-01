import { Fragment, type ReactNode } from 'react';
import { isSafeLegacyPageUrl } from '@fde/a2ui-kit';

export function formatMessageTime(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  return `${hh}:${mm}`;
}

function renderInline(text: string): ReactNode[] {
  const nodes: ReactNode[] = [];
  const pattern = /(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)]+\))/g;
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  let idx = 0;

  while ((match = pattern.exec(text)) !== null) {
    if (match.index > lastIndex) {
      nodes.push(text.slice(lastIndex, match.index));
    }
    const token = match[0];
    if (token.startsWith('**') && token.endsWith('**')) {
      nodes.push(<strong key={idx++}>{token.slice(2, -2)}</strong>);
    } else if (token.startsWith('`') && token.endsWith('`')) {
      nodes.push(<code key={idx++} className="biz-md-code">{token.slice(1, -1)}</code>);
    } else if (token.startsWith('[')) {
      const m = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(token);
      if (m && isSafeLegacyPageUrl(m[2])) {
        nodes.push(
          <a key={idx++} href={m[2]} target="_blank" rel="noopener noreferrer" className="biz-md-link">
            {m[1]}
          </a>,
        );
      } else {
        nodes.push(token);
      }
    }
    lastIndex = pattern.lastIndex;
  }
  if (lastIndex < text.length) {
    nodes.push(text.slice(lastIndex));
  }
  return nodes;
}

function renderPlainBlock(block: string, blockIdx: number): ReactNode {
  const lines = block.split('\n');
  const listItems = lines.every((l) => /^\s*[-*•]\s+/.test(l));
  if (listItems) {
    return (
      <ul key={blockIdx} className="biz-md-list">
        {lines.map((line, i) => (
          <li key={i}>{renderInline(line.replace(/^\s*[-*•]\s+/, ''))}</li>
        ))}
      </ul>
    );
  }
  return (
    <div key={blockIdx} className="biz-md-block">
      {lines.map((line, i) => {
        const heading = /^(#{1,3})\s+(.*)$/.exec(line);
        if (heading) {
          return <div key={i} className="biz-md-heading">{renderInline(heading[2])}</div>;
        }
        return (
          <Fragment key={i}>
            {i > 0 && <br />}
            {renderInline(line)}
          </Fragment>
        );
      })}
    </div>
  );
}

export function MarkdownText({ content }: { content: string }) {
  if (!content) return null;
  const segments = content.split(/```([\s\S]*?)```/g);
  return (
    <div className="biz-md-root">
      {segments.map((seg, idx) => {
        if (idx % 2 === 1) {
          const code = seg.replace(/^[a-zA-Z0-9_-]*\n/, '');
          return (
            <pre key={idx} className="biz-md-pre">
              <code>{code}</code>
            </pre>
          );
        }
        const blocks = seg
          .split(/\n{2,}/)
          .map((b) => b.trim())
          .filter(Boolean);
        return blocks.map((b, bIdx) => renderPlainBlock(b, idx * 100 + bIdx));
      })}
    </div>
  );
}
