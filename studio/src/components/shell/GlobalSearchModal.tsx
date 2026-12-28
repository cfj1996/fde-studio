import React, { useEffect, useState } from 'react';
import type { MapSearchHit, MapSearchResult } from '../../types/workbench';

export interface GlobalSearchModalProps {
  open: boolean;
  onClose: () => void;
  onSearch: (query: string) => Promise<MapSearchResult>;
  onSelectHit: (hit: MapSearchHit) => void;
}

export const GlobalSearchModal: React.FC<GlobalSearchModalProps> = ({
  open,
  onClose,
  onSearch,
  onSelectHit,
}) => {
  const [query, setQuery] = useState('');
  const [result, setResult] = useState<MapSearchResult | null>(null);
  const [searching, setSearching] = useState(false);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onClose]);

  useEffect(() => {
    if (!open) return;
    const q = query.trim();
    if (!q) {
      setResult(null);
      return;
    }
    let cancelled = false;
    setSearching(true);
    void onSearch(q)
      .then((res) => {
        if (!cancelled) setResult(res);
      })
      .finally(() => {
        if (!cancelled) setSearching(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, query, onSearch]);

  if (!open) return null;

  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="全局搜索能力地图"
      data-testid="global-search-modal"
      onClick={onClose}
    >
      <div
        className="modal-panel"
        style={{ maxWidth: 640, marginTop: 48 }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="input-row">
          <input
            type="text"
            autoFocus
            aria-label="搜索能力名称、接口路径或规则关键词"
            data-testid="global-search-input"
            placeholder="⌘K 搜索能力名称、接口路径、工具名或业务规则..."
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            ESC
          </button>
        </div>

        <div className="small muted" style={{ display: 'flex', justifyContent: 'space-between' }}>
          <span>SQLite FTS5 全文检索（支持 50,000+ 节点与 200,000+ 事实）</span>
          {result && (
            <span className="mono" data-testid="global-search-elapsed">
              命中 {result.hits.length} 条 · {result.elapsedMs}ms
            </span>
          )}
        </div>

        <div
          data-testid="global-search-results"
          style={{ maxHeight: 360, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 6 }}
        >
          {searching && <div className="small muted">检索中...</div>}
          {!searching && query.trim() && result && result.hits.length === 0 && (
            <div className="small muted">未找到匹配的节点、接口事实或规则。</div>
          )}
          {(result?.hits ?? []).map((hit) => (
            <button
              key={`${hit.entityType}:${hit.entityId}`}
              type="button"
              className="btn-secondary"
              data-testid={`search-hit-${hit.entityId}`}
              onClick={() => {
                onSelectHit(hit);
                onClose();
              }}
              style={{
                textAlign: 'left',
                display: 'flex',
                justifyContent: 'space-between',
                alignItems: 'center',
                gap: 10,
              }}
            >
              <div>
                <div style={{ fontWeight: 600 }}>{hit.title}</div>
                <div className="small muted mono">{hit.snippet}</div>
              </div>
              <span className="pill pill-info">{hit.entityType}</span>
            </button>
          ))}
        </div>
      </div>
    </div>
  );
};
