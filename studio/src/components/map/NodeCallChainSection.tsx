import React, { useEffect, useState } from 'react';
import type { CallChainNode, NodeCallChainResponse } from '../../types/workbench';

export interface NodeCallChainSectionProps {
  nodeId: string;
  onLoadCallChain: (nodeId: string) => Promise<NodeCallChainResponse>;
  onOpenInEditor?: (req: { sourceId?: string; filePath: string; line?: number }) => void;
}

const CONFIDENCE_LABEL: Record<string, { text: string; cls: string }> = {
  high: { text: '高信度', cls: 'pill pill-ok' },
  verified: { text: 'AI已复核', cls: 'pill pill-info' },
  low: { text: '低信度', cls: 'pill pill-warn' },
  rejected: { text: '已驳回', cls: 'pill' },
};

const renderChainItem = (
  item: CallChainNode,
  idx: number,
  onOpenInEditor?: (req: { sourceId?: string; filePath: string; line?: number }) => void,
) => {
  const conf = CONFIDENCE_LABEL[item.confidence] ?? { text: item.confidence, cls: 'pill' };
  return (
    <div
      key={`${item.symbolId}-${item.hop}-${idx}`}
      className="bound-box"
      data-testid={`call-chain-item-hop-${item.hop}`}
      style={{ padding: 8, marginLeft: Math.min(item.hop, 3) * 10 }}
    >
      <div className="inline-header" style={{ marginBottom: 2 }}>
        <span className="small" style={{ fontWeight: 600 }}>
          {item.hop === 0 ? '🚪 入口' : `↳ Hop ${item.hop}`} · {item.name}
        </span>
        <span className={conf.cls}>{conf.text}</span>
      </div>
      {item.httpMethod && item.httpPath && (
        <div className="small mono" style={{ color: '#2563eb' }}>
          {item.httpMethod} {item.httpPath}
        </div>
      )}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
        <span className="small muted mono">
          {item.filePath}:{item.startLine}
        </span>
        {onOpenInEditor && (
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid={`call-chain-open-ide-${item.symbolId}`}
            style={{ padding: '1px 6px', fontSize: 10.5 }}
            onClick={() =>
              onOpenInEditor({
                sourceId: item.sourceId,
                filePath: item.filePath,
                line: item.startLine,
              })
            }
          >
            ↗ 在 IDE 中打开
          </button>
        )}
      </div>
      {item.alignedFactTitle && (
        <div className="small" style={{ color: '#047857', marginTop: 2 }}>
          对齐文档：{item.alignedFactTitle}
        </div>
      )}
    </div>
  );
};

export const NodeCallChainSection: React.FC<NodeCallChainSectionProps> = ({
  nodeId,
  onLoadCallChain,
  onOpenInEditor,
}) => {
  const [expanded, setExpanded] = useState(false);
  const [loading, setLoading] = useState(false);
  const [data, setData] = useState<NodeCallChainResponse | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setExpanded(false);
    setData(null);
    setError(null);
  }, [nodeId]);

  const handleToggle = async () => {
    const next = !expanded;
    setExpanded(next);
    if (next && !data && !loading) {
      setLoading(true);
      setError(null);
      try {
        setData(await onLoadCallChain(nodeId));
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      } finally {
        setLoading(false);
      }
    }
  };

  return (
    <section className="sub-card" data-testid="node-call-chain-section">
      <div className="inline-header" style={{ marginBottom: expanded ? 8 : 0 }}>
        <strong>🔍 底层源码调用链（3 跳）</strong>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="toggle-call-chain-btn"
          onClick={() => void handleToggle()}
        >
          {expanded ? '收起' : '透视源码'}
        </button>
      </div>

      {expanded && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
          {loading && <div className="small muted">正在检索 Tree-sitter 代码知识图谱…</div>}
          {error && <div className="notice-danger small">{error}</div>}
          {!loading && !error && data && (
            <>
              <div className="small muted">
                图谱总符号 {data.totalSymbolsInGraph} 个 · 低信度边 {data.lowConfidenceCount} 条
              </div>
              {data.entrySymbols.length === 0 && data.chain.length === 0 ? (
                <div className="small muted">
                  当前节点尚未对齐源码路由符号。请在「资料源管理」拖入 Java / Go / TypeScript 源码仓库后重新建图。
                </div>
              ) : (
                <>
                  {data.entrySymbols.map((item, idx) => renderChainItem(item, idx, onOpenInEditor))}
                  {data.chain.map((item, idx) => renderChainItem(item, idx, onOpenInEditor))}
                </>
              )}
            </>
          )}
        </div>
      )}
    </section>
  );
};
