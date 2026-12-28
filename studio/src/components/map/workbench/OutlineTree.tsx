import React, { useCallback, useEffect, useRef, useState } from 'react';
import type { LightState, OutlineChildItem } from '../../../types/workbench';
import { useI18n } from '../../../i18n';

export interface OutlineTreeProps {
  open: boolean;
  width: number;
  loadChildren: (parentId: string | null) => Promise<OutlineChildItem[]>;
  selectedNodeId: string | null;
  selectedAncestors: string[];
  refreshToken: number;
  onSelectNode: (nodeId: string) => void;
  onOpenDetail: (nodeId: string) => void;
  onClose: () => void;
}

const DOT_COLOR: Record<LightState, string> = {
  dark: '#94a3b8',
  warm: '#f59e0b',
  lit: '#10b981',
  released: '#2563eb',
};

export const OutlineTree: React.FC<OutlineTreeProps> = ({
  open,
  width,
  loadChildren,
  selectedNodeId,
  selectedAncestors,
  refreshToken,
  onSelectNode,
  onOpenDetail,
  onClose,
}) => {
  const { t } = useI18n();
  const [roots, setRoots] = useState<OutlineChildItem[]>([]);
  const [childrenMap, setChildrenMap] = useState<Record<string, OutlineChildItem[]>>({});
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [followSelection, setFollowSelection] = useState(true);
  const [typeahead, setTypeahead] = useState('');
  const typeaheadTimerRef = useRef<number | null>(null);
  const listRef = useRef<HTMLDivElement | null>(null);

  const ensureLoaded = useCallback(
    async (parentId: string) => {
      const items = await loadChildren(parentId);
      setChildrenMap((prev) => ({ ...prev, [parentId]: items }));
    },
    [loadChildren],
  );

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    void loadChildren(null).then((items) => {
      if (!cancelled) setRoots(items);
    });
    return () => {
      cancelled = true;
    };
  }, [open, loadChildren, refreshToken]);

  useEffect(() => {
    if (!open || !followSelection || selectedAncestors.length === 0) return;
    let cancelled = false;
    void (async () => {
      for (const anc of selectedAncestors) {
        if (cancelled) return;
        setExpanded((prev) => (prev[anc] ? prev : { ...prev, [anc]: true }));
        const items = await loadChildren(anc);
        if (!cancelled) {
          setChildrenMap((prev) => ({ ...prev, [anc]: items }));
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [open, followSelection, selectedAncestors, loadChildren]);

  useEffect(() => {
    if (!open || !selectedNodeId || !listRef.current) return;
    const el = listRef.current.querySelector<HTMLElement>(
      `[data-testid="outline-node-${CSS.escape ? CSS.escape(selectedNodeId) : selectedNodeId}"]`,
    );
    el?.scrollIntoView?.({ block: 'nearest' });
  }, [open, selectedNodeId, childrenMap]);

  if (!open) return null;

  const toggleExpand = (item: OutlineChildItem) => {
    if (item.level === 2) return;
    const nextOpen = !expanded[item.nodeId];
    setExpanded((prev) => ({ ...prev, [item.nodeId]: nextOpen }));
    if (nextOpen && !childrenMap[item.nodeId]) {
      void ensureLoaded(item.nodeId);
    }
  };

  const handleTreeKeyDown: React.KeyboardEventHandler<HTMLDivElement> = (e) => {
    if (e.nativeEvent.isComposing || e.metaKey || e.ctrlKey || e.altKey) return;
    if (e.key === 'ArrowRight' && selectedNodeId) {
      e.preventDefault();
      setExpanded((prev) => ({ ...prev, [selectedNodeId]: true }));
      if (!childrenMap[selectedNodeId]) void ensureLoaded(selectedNodeId);
      return;
    }
    if (e.key === 'ArrowLeft' && selectedNodeId) {
      e.preventDefault();
      setExpanded((prev) => ({ ...prev, [selectedNodeId]: false }));
      return;
    }
    if (e.key.length === 1 && /\S/.test(e.key)) {
      const next = (typeahead + e.key).toLowerCase();
      setTypeahead(next);
      if (typeaheadTimerRef.current) window.clearTimeout(typeaheadTimerRef.current);
      typeaheadTimerRef.current = window.setTimeout(() => setTypeahead(''), 800);
      const allLoaded = [...roots, ...Object.values(childrenMap).flat()];
      const match = allLoaded.find((n) => n.title.toLowerCase().includes(next));
      if (match) onSelectNode(match.nodeId);
    }
  };

  const renderNode = (item: OutlineChildItem, depth: number): React.ReactNode => {
    const isExp = Boolean(expanded[item.nodeId]);
    const isSelected = selectedNodeId === item.nodeId;
    const kids = childrenMap[item.nodeId] ?? [];
    return (
      <div key={item.nodeId}>
        <div
          role="treeitem"
          aria-selected={isSelected}
          aria-expanded={item.level < 2 ? isExp : undefined}
          data-testid={`outline-node-${item.nodeId}`}
          data-selected={isSelected ? 'true' : 'false'}
          onClick={() => {
            onSelectNode(item.nodeId);
            if (item.level < 2 && !isExp) toggleExpand(item);
          }}
          onDoubleClick={() => {
            if (item.level === 2) onOpenDetail(item.nodeId);
            else toggleExpand(item);
          }}
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 6,
            padding: `5px 10px 5px ${10 + depth * 14}px`,
            fontSize: 12.5,
            cursor: 'pointer',
            background: isSelected ? '#eff6ff' : 'transparent',
            color: isSelected ? '#1d4ed8' : '#0f172a',
            borderRadius: 6,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
            {item.level < 2 ? (
              <button
                type="button"
                aria-label={isExp ? '折叠' : '展开'}
                data-testid={`outline-toggle-${item.nodeId}`}
                onClick={(e) => {
                  e.stopPropagation();
                  toggleExpand(item);
                }}
                style={{
                  border: 'none',
                  background: 'transparent',
                  padding: 0,
                  width: 14,
                  cursor: 'pointer',
                  color: '#64748b',
                }}
              >
                {isExp ? '▾' : '▸'}
              </button>
            ) : (
              <span style={{ width: 14, display: 'inline-block' }} />
            )}
            <span
              style={{
                width: 7,
                height: 7,
                borderRadius: 999,
                background: DOT_COLOR[item.lightState] ?? '#94a3b8',
                flexShrink: 0,
              }}
            />
            <span
              style={{
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
                fontWeight: item.level === 0 ? 600 : 400,
              }}
            >
              {item.title}
            </span>
          </div>
          {item.problemCount > 0 && (
            <span
              className="pill pill-warn"
              style={{ fontSize: 10, padding: '1px 6px', flexShrink: 0 }}
            >
              ⚠{item.problemCount}
            </span>
          )}
        </div>
        {item.level < 2 && isExp && kids.map((child) => renderNode(child, depth + 1))}
      </div>
    );
  };

  return (
    <aside
      data-testid="outline-tree-panel"
      aria-label={t('ide.outline.title')}
      tabIndex={0}
      onKeyDown={handleTreeKeyDown}
      style={{
        width,
        height: '100%',
        background: '#ffffff',
        color: '#0f172a',
        borderRight: '1px solid #cbd5e1',
        display: 'flex',
        flexDirection: 'column',
        flexShrink: 0,
        outline: 'none',
      }}
    >
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          padding: '8px 10px',
          borderBottom: '1px solid #e2e8f0',
          background: '#f8fafc',
        }}
      >
        <strong style={{ fontSize: 12.5 }}>{t('ide.outline.title')}</strong>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <label style={{ display: 'inline-flex', alignItems: 'center', gap: 4, fontSize: 11, color: '#475569' }}>
            <input
              type="checkbox"
              checked={followSelection}
              onChange={(e) => setFollowSelection(e.target.checked)}
            />
            {t('ide.outline.followSelection')}
          </label>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            ×
          </button>
        </div>
      </div>

      <div ref={listRef} role="tree" style={{ flex: 1, overflowY: 'auto', padding: 6 }}>
        {roots.length === 0 ? (
          <div className="small muted" style={{ padding: 10 }}>
            {t('ide.outline.empty')}
          </div>
        ) : (
          roots.map((r) => renderNode(r, 0))
        )}
      </div>
    </aside>
  );
};
