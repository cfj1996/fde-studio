import React, { useState } from 'react';
import type { SourceFactView } from '../../types/workbench';

export interface UnmappedFactsTrayProps {
  open: boolean;
  items: SourceFactView[];
  total: number;
  page: number;
  pageSize: number;
  searchQuery: string;
  onSearchChange: (q: string) => void;
  onPageChange: (nextPage: number) => void;
  onAddFactToMap: (fact: SourceFactView) => void | Promise<void>;
  onClose: () => void;
}

export const UnmappedFactsTray: React.FC<UnmappedFactsTrayProps> = ({
  open,
  items,
  total,
  page,
  pageSize,
  searchQuery,
  onSearchChange,
  onPageChange,
  onAddFactToMap,
  onClose,
}) => {
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [addingFactId, setAddingFactId] = useState<string | null>(null);
  const [addError, setAddError] = useState<string | null>(null);

  if (!open) return null;

  const handleAddClick = async (fact: SourceFactView) => {
    if (addingFactId) return;
    setAddError(null);
    setAddingFactId(fact.factId);
    try {
      await onAddFactToMap(fact);
    } catch (err) {
      setAddError(err instanceof Error ? err.message : String(err));
    } finally {
      setAddingFactId(null);
    }
  };

  const totalPages = Math.max(1, Math.ceil(total / pageSize));

  return (
    <aside
      aria-label="未归类资料池"
      data-testid="unmapped-facts-tray"
      style={{
        position: 'absolute',
        left: 14,
        bottom: 62,
        width: 380,
        maxHeight: '55vh',
        background: 'rgba(15, 23, 42, 0.96)',
        border: '1px solid var(--border)',
        borderRadius: 12,
        padding: 12,
        zIndex: 32,
        boxShadow: '0 16px 40px rgba(0, 0, 0, 0.55)',
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
      }}
    >
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <div>
          <strong style={{ fontSize: 14 }}>未归类资料池（{total}）</strong>
          <div className="small muted">拖拽到画布建节点，或点击一键添加至地图</div>
        </div>
        <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
          收起
        </button>
      </div>

      <input
        type="text"
        aria-label="搜索未归类资料事实"
        data-testid="unmapped-facts-search"
        placeholder="按标题、路径或锚点过滤..."
        value={searchQuery}
        onChange={(e) => onSearchChange(e.target.value)}
      />

      {addError && (
        <div className="notice-danger small" role="alert">
          {addError}
        </div>
      )}

      <div
        style={{
          flex: 1,
          overflowY: 'auto',
          display: 'flex',
          flexDirection: 'column',
          gap: 8,
        }}
      >
        {items.length === 0 ? (
          <div className="small muted">当前没有待归类的原始事实。</div>
        ) : (
          items.map((fact) => (
            <div
              key={fact.factId}
              draggable
              data-testid={`unmapped-fact-${fact.factId}`}
              onDragStart={(e) => {
                setDraggingId(fact.factId);
                e.dataTransfer?.setData('text/fde-fact-id', fact.factId);
              }}
              onDragEnd={() => setDraggingId(null)}
              className="sub-card"
              style={{
                padding: 8,
                borderColor: draggingId === fact.factId ? '#60a5fa' : undefined,
                cursor: 'grab',
              }}
            >
              <div className="inline-header" style={{ marginBottom: 4 }}>
                <strong className="small">{fact.title}</strong>
                <span className="pill pill-info mono" style={{ fontSize: 10 }}>
                  {fact.factType}
                </span>
              </div>
              {fact.anchor && (
                <div className="small muted mono" style={{ marginBottom: 6 }}>
                  {fact.anchor}
                </div>
              )}
              <button
                type="button"
                className="btn-sm"
                data-testid={`add-fact-to-map-${fact.factId}`}
                disabled={addingFactId !== null}
                onClick={() => void handleAddClick(fact)}
              >
                {addingFactId === fact.factId ? '添加中…' : '+ 添加到地图'}
              </button>
            </div>
          ))
        )}
      </div>

      <div className="inline-header" style={{ marginBottom: 0 }}>
        <span className="small muted">
          第 {page} / {totalPages} 页
        </span>
        <div className="button-strip">
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="unmapped-prev-page"
            disabled={page <= 1}
            onClick={() => onPageChange(page - 1)}
          >
            上一页
          </button>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="unmapped-next-page"
            disabled={page >= totalPages}
            onClick={() => onPageChange(page + 1)}
          >
            下一页
          </button>
        </div>
      </div>
    </aside>
  );
};
