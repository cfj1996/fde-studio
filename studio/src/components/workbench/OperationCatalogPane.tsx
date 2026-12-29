import React, { useMemo, useState } from 'react';
import type { EvidenceTier, OperationIRView } from '../../types/workbench/ir';

export interface OperationCatalogPaneProps {
  operations: OperationIRView[];
  selectedOpIds?: string[];
  onToggleSelectOp?: (opId: string) => void;
  viewportHeight?: number;
}

const ROW_HEIGHT = 44;
const OVERSCAN = 6;

const TIER_LABEL: Record<EvidenceTier, string> = {
  source_confirmed: '源码/流量确认',
  runtime_validated: '真机已验真',
  stale: '上游漂移',
  blocked: '已阻断',
};

/**
 * Virtualized 10,000+ OperationIR catalog pane (Spec Kit 006 · T046 · SC-006).
 * Keeps raw discovered interfaces isolated from the spatial canvas and filters in < 50ms.
 */
export const OperationCatalogPane: React.FC<OperationCatalogPaneProps> = ({
  operations,
  selectedOpIds = [],
  onToggleSelectOp,
  viewportHeight = 360,
}) => {
  const [query, setQuery] = useState('');
  const [tierFilter, setTierFilter] = useState<string>('all');
  const [scrollTop, setScrollTop] = useState(0);

  const selectedSet = useMemo(() => new Set(selectedOpIds), [selectedOpIds]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const out: OperationIRView[] = [];
    for (let i = 0; i < operations.length; i++) {
      const op = operations[i];
      if (tierFilter !== 'all' && op.evidenceTier !== tierFilter) continue;
      if (q) {
        const hit =
          op.normPath.toLowerCase().includes(q) ||
          op.opId.toLowerCase().includes(q) ||
          op.method.toLowerCase().includes(q) ||
          op.connectorId.toLowerCase().includes(q);
        if (!hit) continue;
      }
      out.push(op);
    }
    return out;
  }, [operations, query, tierFilter]);

  const totalHeight = filtered.length * ROW_HEIGHT;
  const visibleCount = Math.ceil(viewportHeight / ROW_HEIGHT);
  const startIndex = Math.max(0, Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN);
  const endIndex = Math.min(filtered.length, startIndex + visibleCount + OVERSCAN * 2);
  const windowItems = filtered.slice(startIndex, endIndex);

  return (
    <section
      aria-label="底层接口底账"
      data-testid="operation-catalog-pane"
      style={{ display: 'flex', flexDirection: 'column', gap: 8, padding: 10 }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
        <strong style={{ fontSize: 13 }}>
          底层接口底账 ({filtered.length} / {operations.length})
        </strong>
        <select
          aria-label="证据等级筛选"
          data-testid="catalog-tier-filter"
          value={tierFilter}
          onChange={(e) => setTierFilter(e.target.value)}
          style={{ fontSize: 12, padding: '2px 6px' }}
        >
          <option value="all">全部等级</option>
          <option value="source_confirmed">源码/流量确认</option>
          <option value="runtime_validated">真机已验真</option>
          <option value="stale">上游漂移</option>
          <option value="blocked">已阻断</option>
        </select>
      </div>

      <input
        type="search"
        aria-label="检索底层接口"
        data-testid="catalog-search-input"
        placeholder="按路径、Method 或连接器检索（支持万级底账）..."
        value={query}
        onChange={(e) => {
          setQuery(e.target.value);
          setScrollTop(0);
        }}
        style={{ width: '100%', padding: '6px 8px', fontSize: 12 }}
      />

      <div
        data-testid="catalog-virtual-viewport"
        onScroll={(e) => setScrollTop(e.currentTarget.scrollTop)}
        style={{
          height: viewportHeight,
          overflowY: 'auto',
          position: 'relative',
          border: '1px solid var(--border, #e5e7eb)',
          borderRadius: 8,
        }}
      >
        <div style={{ height: totalHeight, position: 'relative' }}>
          {windowItems.map((op, idx) => {
            const absIdx = startIndex + idx;
            const checked = selectedSet.has(op.opId);
            return (
              <div
                key={op.opId}
                data-testid={`catalog-row-${op.opId}`}
                onClick={() => onToggleSelectOp?.(op.opId)}
                style={{
                  position: 'absolute',
                  top: absIdx * ROW_HEIGHT,
                  left: 0,
                  right: 0,
                  height: ROW_HEIGHT,
                  display: 'flex',
                  alignItems: 'center',
                  gap: 8,
                  padding: '0 10px',
                  borderBottom: '1px solid var(--border, #f3f4f6)',
                  cursor: onToggleSelectOp ? 'pointer' : 'default',
                  background: checked ? 'rgba(37, 99, 235, 0.08)' : 'transparent',
                  fontSize: 12,
                }}
              >
                <span
                  style={{
                    fontWeight: 700,
                    minWidth: 46,
                    color: op.mutation ? '#dc2626' : '#0284c7',
                  }}
                >
                  {op.method}
                </span>
                <span
                  style={{
                    fontFamily: 'monospace',
                    flex: 1,
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                  }}
                  title={op.normPath}
                >
                  {op.normPath}
                </span>
                <span className="small muted">{TIER_LABEL[op.evidenceTier]}</span>
              </div>
            );
          })}
        </div>
      </div>
    </section>
  );
};
