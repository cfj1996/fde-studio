import React from 'react';
import type { MapNodeView, ViewportState } from '../../types/workbench';
import { worldToScreen } from '../../state/mapViewportEngine';

export interface MapNodeMicroOverlayProps {
  /** Selected node only — NEVER mounts on hover (Spec §5.6). */
  nodes: MapNodeView[];
  viewport: ViewportState;
  onInspect: (node: MapNodeView) => void;
  onEnterL3: (node: MapNodeView) => void;
  onQuickSimulate: (node: MapNodeView) => void;
  onOpenInIde?: (node: MapNodeView) => void;
}

const LIGHT_LABELS: Record<MapNodeView['lightState'], string> = {
  dark: '已忽略',
  warm: '待处理',
  lit: '已确认',
  released: '已发布',
};

export const MapNodeMicroOverlay: React.FC<MapNodeMicroOverlayProps> = ({
  nodes,
  viewport,
  onInspect,
  onEnterL3,
  onQuickSimulate,
  onOpenInIde,
}) => {
  const activeNodes = nodes.slice(0, 1);
  if (activeNodes.length === 0) return null;

  return (
    <div
      data-testid="map-node-micro-overlay"
      style={{
        position: 'absolute',
        inset: 0,
        pointerEvents: 'none',
        zIndex: 12,
      }}
    >
      {activeNodes.map((node) => {
        const pos = worldToScreen({ x: node.x, y: node.y }, viewport);
        const top = Math.max(56, pos.y + node.h * viewport.zoom + 8);
        return (
          <div
            key={node.nodeId}
            data-testid={`micro-overlay-${node.nodeId}`}
            style={{
              position: 'absolute',
              left: Math.max(12, pos.x),
              top,
              background: 'rgba(255, 255, 255, 0.96)',
              color: '#0f172a',
              border: '1px solid #cbd5e1',
              borderRadius: 999,
              padding: '4px 10px',
              display: 'inline-flex',
              alignItems: 'center',
              gap: 6,
              pointerEvents: 'auto',
              boxShadow: '0 8px 24px rgba(15, 23, 42, 0.12)',
            }}
          >
            <span className="small" style={{ fontWeight: 600, color: '#334155' }}>
              {LIGHT_LABELS[node.lightState]}
            </span>
            {node.lockedFields.length > 0 && (
              <span className="small" title={`人工锁定字段：${node.lockedFields.join(', ')}`}>
                🔒{node.lockedFields.length}
              </span>
            )}
            <button
              type="button"
              className="btn-secondary btn-sm"
              style={{ padding: '2px 8px', fontSize: 11 }}
              onClick={() => onInspect(node)}
            >
              属性
            </button>
            {node.level === 2 && (
              <>
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  style={{ padding: '2px 8px', fontSize: 11 }}
                  onClick={() => onQuickSimulate(node)}
                >
                  ▶ 试跑
                </button>
                <button
                  type="button"
                  className="btn-sm"
                  style={{ padding: '2px 8px', fontSize: 11 }}
                  onClick={() => onEnterL3(node)}
                >
                  详细配置
                </button>
                {onOpenInIde && (
                  <button
                    type="button"
                    className="btn-secondary btn-sm"
                    data-testid={`micro-open-ide-${node.nodeId}`}
                    style={{ padding: '2px 8px', fontSize: 11 }}
                    onClick={() => onOpenInIde(node)}
                  >
                    ↗ IDE
                  </button>
                )}
              </>
            )}
          </div>
        );
      })}
    </div>
  );
};
