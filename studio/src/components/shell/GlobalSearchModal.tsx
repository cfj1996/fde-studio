import React, { useEffect, useMemo, useState } from 'react';
import type { MapSearchHit, MapSearchResult } from '../../types/workbench';

export interface CommandPaletteAction {
  id: string;
  label: string;
  keywords?: string;
  shortcut?: string;
  run: () => void;
}

export interface GlobalSearchModalProps {
  open: boolean;
  commands?: CommandPaletteAction[];
  onClose: () => void;
  onSearch: (query: string) => Promise<MapSearchResult>;
  onSelectHit: (hit: MapSearchHit) => void;
}

export const GlobalSearchModal: React.FC<GlobalSearchModalProps> = ({
  open,
  commands = [],
  onClose,
  onSearch,
  onSelectHit,
}) => {
  const [query, setQuery] = useState('');
  const [result, setResult] = useState<MapSearchResult | null>(null);
  const [searching, setSearching] = useState(false);
  const [activeIdx, setActiveIdx] = useState(0);

  useEffect(() => {
    if (!open) {
      setQuery('');
      setActiveIdx(0);
      return;
    }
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

  const matchedCommands = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return commands;
    return commands.filter(
      (c) =>
        c.label.toLowerCase().includes(q) ||
        (c.keywords ?? '').toLowerCase().includes(q) ||
        c.id.toLowerCase().includes(q),
    );
  }, [commands, query]);

  const hits = result?.hits ?? [];
  const totalRows = matchedCommands.length + hits.length;

  useEffect(() => {
    setActiveIdx(0);
  }, [query, matchedCommands.length, hits.length]);

  if (!open) return null;

  const executeRow = (idx: number) => {
    if (idx < matchedCommands.length) {
      const cmd = matchedCommands[idx];
      if (cmd) {
        onClose();
        cmd.run();
      }
      return;
    }
    const hit = hits[idx - matchedCommands.length];
    if (hit) {
      onSelectHit(hit);
      onClose();
    }
  };

  const handleInputKeyDown: React.KeyboardEventHandler<HTMLInputElement> = (e) => {
    if (e.nativeEvent.isComposing) return;
    if (e.key === 'ArrowDown' && totalRows > 0) {
      e.preventDefault();
      setActiveIdx((i) => (i + 1) % totalRows);
    } else if (e.key === 'ArrowUp' && totalRows > 0) {
      e.preventDefault();
      setActiveIdx((i) => (i - 1 + totalRows) % totalRows);
    } else if (e.key === 'Enter' && totalRows > 0) {
      e.preventDefault();
      executeRow(activeIdx);
    }
  };

  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="命令面板与全局搜索"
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
            aria-label="搜索节点、接口或执行命令"
            data-testid="global-search-input"
            placeholder="⌘K 搜索功能节点、接口路径或输入命令（如 资料源 / 版本 / 发布）..."
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={handleInputKeyDown}
          />
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            ESC
          </button>
        </div>

        <div className="small muted" style={{ display: 'flex', justifyContent: 'space-between' }}>
          <span>↑↓ 选择 · ⏎ 执行 · 兼支持 SQLite FTS5 全文检索</span>
          {result && (
            <span className="mono" data-testid="global-search-elapsed">
              命中 {hits.length} 条 · {result.elapsedMs}ms
            </span>
          )}
        </div>

        <div
          data-testid="global-search-results"
          style={{ maxHeight: 380, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 5 }}
        >
          {matchedCommands.length > 0 && (
            <>
              <div className="small muted" style={{ fontWeight: 600, paddingTop: 2 }}>
                命令 ({matchedCommands.length})
              </div>
              {matchedCommands.map((cmd, idx) => (
                <button
                  key={cmd.id}
                  type="button"
                  className={idx === activeIdx ? 'btn-sm' : 'btn-secondary'}
                  data-testid={`palette-cmd-${cmd.id}`}
                  onClick={() => executeRow(idx)}
                  style={{
                    textAlign: 'left',
                    display: 'flex',
                    justifyContent: 'space-between',
                    alignItems: 'center',
                    padding: '6px 10px',
                  }}
                >
                  <span>⌘ {cmd.label}</span>
                  {cmd.shortcut && <span className="small mono muted">{cmd.shortcut}</span>}
                </button>
              ))}
            </>
          )}

          {searching && <div className="small muted">检索中...</div>}
          {!searching && query.trim() && hits.length === 0 && matchedCommands.length === 0 && (
            <div className="small muted">未找到匹配的命令、节点或接口。</div>
          )}

          {hits.length > 0 && (
            <>
              <div className="small muted" style={{ fontWeight: 600, paddingTop: 4 }}>
                地图节点与接口 ({hits.length})
              </div>
              {hits.map((hit, i) => {
                const rowIdx = matchedCommands.length + i;
                return (
                  <button
                    key={`${hit.entityType}:${hit.entityId}`}
                    type="button"
                    className={rowIdx === activeIdx ? 'btn-sm' : 'btn-secondary'}
                    data-testid={`search-hit-${hit.entityId}`}
                    onClick={() => executeRow(rowIdx)}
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
                );
              })}
            </>
          )}
        </div>
      </div>
    </div>
  );
};
