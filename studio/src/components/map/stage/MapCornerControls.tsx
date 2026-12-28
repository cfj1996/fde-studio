import React, { useState } from 'react';
import type { MapNodeView, ViewportState } from '../../../types/workbench';
import { useI18n } from '../../../i18n';

export interface MapCornerControlsProps {
  viewport: ViewportState;
  nodes?: MapNodeView[];
  onZoomOut: () => void;
  onZoomIn: () => void;
  onFitViewport: () => void;
}

const CAPSULE_STYLE: React.CSSProperties = {
  background: 'rgba(255, 255, 255, 0.94)',
  border: '1px solid #cbd5e1',
  borderRadius: 999,
  color: '#0f172a',
  boxShadow: '0 6px 20px rgba(15, 23, 42, 0.08)',
  backdropFilter: 'blur(10px)',
};

export const MapCornerControls: React.FC<MapCornerControlsProps> = ({
  viewport,
  nodes = [],
  onZoomOut,
  onZoomIn,
  onFitViewport,
}) => {
  const { t } = useI18n();
  const [minimapOpen, setMinimapOpen] = useState(false);

  return (
    <div
      data-testid="map-capsule-bottom-right"
      style={{
        position: 'absolute',
        right: 14,
        bottom: 14,
        zIndex: 20,
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'flex-end',
        gap: 8,
      }}
    >
      {minimapOpen && (
        <div
          data-testid="map-minimap"
          style={{
            width: 168,
            height: 108,
            background: 'rgba(255,255,255,0.95)',
            border: '1px solid #cbd5e1',
            borderRadius: 10,
            padding: 6,
            boxShadow: '0 8px 24px rgba(15,23,42,0.1)',
          }}
        >
          <svg width="154" height="94" viewBox="-200 -200 2400 1600">
            {nodes.slice(0, 200).map((n) => (
              <rect
                key={n.nodeId}
                x={n.x}
                y={n.y}
                width={Math.max(40, n.w)}
                height={Math.max(24, n.h)}
                rx={12}
                fill={
                  n.lightState === 'released'
                    ? '#2563eb'
                    : n.lightState === 'lit'
                      ? '#10b981'
                      : n.lightState === 'warm'
                        ? '#f59e0b'
                        : '#cbd5e1'
                }
                opacity={n.level === 0 ? 0.18 : 0.85}
              />
            ))}
          </svg>
        </div>
      )}

      <div
        style={{
          ...CAPSULE_STYLE,
          display: 'flex',
          alignItems: 'center',
          gap: 6,
          padding: '4px 10px',
        }}
      >
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="map-zoom-out-btn"
          onClick={onZoomOut}
        >
          −
        </button>
        <span className="mono small" data-testid="map-zoom-pct">
          {Math.round(viewport.zoom * 100)}%
        </span>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="map-zoom-in-btn"
          onClick={onZoomIn}
        >
          ＋
        </button>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="map-fit-btn"
          onClick={onFitViewport}
        >
          {t('ide.action.fitViewport')}
        </button>
        <button
          type="button"
          className={minimapOpen ? 'btn-sm' : 'btn-secondary btn-sm'}
          data-testid="map-minimap-toggle-btn"
          onClick={() => setMinimapOpen((v) => !v)}
        >
          {t('ide.action.minimap')}
        </button>
      </div>
    </div>
  );
};
