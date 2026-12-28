import React from 'react';
import type { MapNodeView, ViewportState } from '../../types/workbench';
import { worldToScreen } from '../../state/mapViewportEngine';

export interface MapNodeMicroOverlayProps {
  /** Strictly capped to the 1-3 selected or hovered nodes; NEVER mounts full-map React trees. */
  nodes: MapNodeView[];
  viewport: ViewportState;
  onInspect: (node: MapNodeView) => void;
  onEnterL3: (node: MapNodeView) => void;
  onQuickSimulate: (node: MapNodeView) => void;
}

const LIGHT_LABELS: Record<MapNodeView['lightState'], string> = {
  dark: '未纳入',
  warm: '待完善',
  lit: '已点亮',
  released: '已发布',
};

export const MapNodeMicroOverlay: React.FC<MapNodeMicroOverlayProps> = ({
  nodes,
  viewport,
  onInspect,
  onEnterL3,
  onQuickSimulate,
}) => {
  const activeNodes = nodes.slice(0, 3);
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
        return (
          <div
            key={node.nodeId}
            data-testid={`micro-overlay-${node.nodeId}`}
            style={{
              position: 'absolute',
              left: Math.max(12, pos.x),
              top: Math.max(56, pos.y - 38),
              background: 'rgba(15, 23, 42, 0.94)',
              border: '1px solid #3b82f6',
              borderRadius: 999,
              padding: '3px 8px',
              display: 'inline-flex',
              alignItems: 'center',
              gap: 6,
              pointerEvents: 'auto',
              boxShadow: '0 6px 20px rgba(0,0,0,0.45)',
            }}
          >
            <span className="small" style={{ fontWeight: 600 }}>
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
              style={{ padding: '2px 7px', fontSize: 11 }}
              onClick={() => onInspect(node)}
            >
              检查
            </button>
            {node.level === 2 && (
              <>
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  style={{ padding: '2px 7px', fontSize: 11 }}
                  onClick={() => onQuickSimulate(node)}
                >
                  ▶ 试跑
                </button>
                <button
                  type="button"
                  className="btn-sm"
                  style={{ padding: '2px 7px', fontSize: 11 }}
                  onClick={() => onEnterL3(node)}
                >
                  精编
                </button>
              </>
            )}
          </div>
        );
      })}
    </div>
  );
};
