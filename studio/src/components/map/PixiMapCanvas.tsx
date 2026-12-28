import React, { useEffect, useMemo, useRef, useState } from 'react';
import type {
  LodLevel,
  MapEdgeView,
  MapNodeView,
  ViewportState,
} from '../../types/workbench';
import {
  hitTestNode,
  resolveLodLevel,
  screenToWorld,
  zoomAtScreenPoint,
} from '../../state/mapViewportEngine';
import { createViewportTextCache } from './pixi/chineseTextCache';
import { canUseWebGL, renderPixiScene } from './pixi/pixiDrawHelpers';
import { computeBezierEdgeGeometry } from './pixi/bezierEdgeHelpers';
import { MapNodeCard } from './pixi/MapNodeCard';

export interface PixiMapCanvasProps {
  nodes: MapNodeView[];
  edges: MapEdgeView[];
  viewport: ViewportState;
  selectedNodeIds: string[];
  hoveredNodeId: string | null;
  highlightedNodeIds?: string[];
  highlightedEdgeIds?: string[];
  onViewportChange: (next: ViewportState) => void;
  onSelectNode: (node: MapNodeView | null) => void;
  onDoubleClickNode: (node: MapNodeView) => void;
  onHoverNode: (node: MapNodeView | null) => void;
  onBackgroundClick?: () => void;
  onDropFact?: (factId: string, worldPos: { x: number; y: number }) => void;
}

export const PixiMapCanvas: React.FC<PixiMapCanvasProps> = ({
  nodes,
  edges,
  viewport,
  selectedNodeIds,
  hoveredNodeId,
  highlightedNodeIds = [],
  highlightedEdgeIds = [],
  onViewportChange,
  onSelectNode,
  onDoubleClickNode,
  onHoverNode,
  onBackgroundClick,
  onDropFact,
}) => {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const pixiAppRef = useRef<{ destroy: () => void; stage: unknown } | null>(null);
  const textCacheRef = useRef(createViewportTextCache());
  const [rendererMode, setRendererMode] = useState<'pixi_webgl2' | 'headless_svg'>('headless_svg');
  const dragRef = useRef({ dragging: false, startX: 0, startY: 0, origX: 0, origY: 0 });
  const lodLevel: LodLevel = resolveLodLevel(viewport.zoom);
  const useDomCards = nodes.length <= 320;

  useEffect(() => {
    if (!canUseWebGL() || !hostRef.current) {
      setRendererMode('headless_svg');
      return;
    }
    let disposed = false;
    let localApp: { destroy: () => void; stage: unknown; canvas?: HTMLCanvasElement } | null = null;

    (async () => {
      try {
        const PIXI = await import('pixi.js');
        if (disposed || !hostRef.current) return;
        const app = new PIXI.Application();
        await app.init({
          resizeTo: hostRef.current,
          backgroundColor: 0xf8fafc,
          backgroundAlpha: 0,
          antialias: true,
          preference: 'webgl',
        });
        if (disposed || !hostRef.current) {
          app.destroy();
          return;
        }
        hostRef.current.appendChild(app.canvas);
        app.canvas.style.position = 'absolute';
        app.canvas.style.inset = '0';
        app.canvas.style.width = '100%';
        app.canvas.style.height = '100%';
        app.canvas.style.pointerEvents = 'none';
        localApp = app as unknown as { destroy: () => void; stage: unknown; canvas?: HTMLCanvasElement };
        pixiAppRef.current = localApp;
        setRendererMode('pixi_webgl2');
      } catch {
        setRendererMode('headless_svg');
      }
    })();

    return () => {
      disposed = true;
      textCacheRef.current.clear();
      if (localApp) {
        try {
          localApp.canvas?.remove();
          localApp.destroy();
        } catch {
          // ignore cleanup
        }
      }
      pixiAppRef.current = null;
    };
  }, []);

  useEffect(() => {
    if (rendererMode !== 'pixi_webgl2' || !pixiAppRef.current) return;
    let cancelled = false;
    void renderPixiScene({
      stage: pixiAppRef.current.stage,
      nodes,
      edges,
      viewport,
      selectedNodeIds,
      highlightedNodeIds,
      highlightedEdgeIds,
      lodLevel,
      textCache: textCacheRef.current,
      useDomCards,
    }).catch(() => {
      if (!cancelled) setRendererMode('headless_svg');
    });
    return () => {
      cancelled = true;
    };
  }, [
    rendererMode,
    nodes,
    edges,
    viewport,
    selectedNodeIds,
    highlightedNodeIds,
    highlightedEdgeIds,
    lodLevel,
    useDomCards,
  ]);

  const sortedNodes = useMemo(
    () => [...nodes].sort((a, b) => a.level - b.level || a.nodeId.localeCompare(b.nodeId)),
    [nodes],
  );

  const handleWheel: React.WheelEventHandler<HTMLDivElement> = (e) => {
    e.preventDefault();
    const rect = hostRef.current?.getBoundingClientRect();
    const screenPt = { x: e.clientX - (rect?.left ?? 0), y: e.clientY - (rect?.top ?? 0) };
    const factor = e.deltaY < 0 ? 1.12 : 0.89;
    onViewportChange(zoomAtScreenPoint(viewport, screenPt, viewport.zoom * factor));
  };

  const handlePointerDown: React.PointerEventHandler<HTMLDivElement> = (e) => {
    if ((e.target as HTMLElement).closest('[data-map-node-id]')) return;
    dragRef.current = {
      dragging: true,
      startX: e.clientX,
      startY: e.clientY,
      origX: viewport.x,
      origY: viewport.y,
    };
  };

  const handlePointerMove: React.PointerEventHandler<HTMLDivElement> = (e) => {
    if (dragRef.current.dragging) {
      onViewportChange({
        ...viewport,
        x: dragRef.current.origX + (e.clientX - dragRef.current.startX),
        y: dragRef.current.origY + (e.clientY - dragRef.current.startY),
      });
      return;
    }
    if (!useDomCards && hostRef.current) {
      const rect = hostRef.current.getBoundingClientRect();
      const worldPt = screenToWorld({ x: e.clientX - rect.left, y: e.clientY - rect.top }, viewport);
      onHoverNode(hitTestNode(worldPt, nodes));
    }
  };

  const handleDrop: React.DragEventHandler<HTMLDivElement> = (e) => {
    e.preventDefault();
    const factId = e.dataTransfer?.getData('text/fde-fact-id');
    if (!factId || !onDropFact) return;
    const rect = hostRef.current?.getBoundingClientRect();
    onDropFact(
      factId,
      screenToWorld({ x: e.clientX - (rect?.left ?? 0), y: e.clientY - (rect?.top ?? 0) }, viewport),
    );
  };

  const nodeById = new Map(nodes.map((n) => [n.nodeId, n]));
  const selectedSet = new Set(selectedNodeIds);
  const hlNodeSet = new Set(highlightedNodeIds);
  const hlEdgeSet = new Set(highlightedEdgeIds);

  return (
    <div
      ref={hostRef}
      data-testid="pixi-map-canvas"
      data-renderer-mode={rendererMode}
      data-lod-level={String(lodLevel)}
      onWheel={handleWheel}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={() => {
        dragRef.current.dragging = false;
      }}
      onClick={(e) => {
        if ((e.target as HTMLElement).closest('[data-map-node-id]')) return;
        onSelectNode(null);
        onBackgroundClick?.();
      }}
      onDragOver={(e) => e.preventDefault()}
      onDrop={handleDrop}
      style={{
        position: 'absolute',
        inset: 0,
        width: '100%',
        height: '100%',
        backgroundColor: '#f8fafc',
        backgroundImage: 'radial-gradient(circle, #cbd5e1 1.15px, transparent 1.15px)',
        backgroundSize: '24px 24px',
        overflow: 'hidden',
        userSelect: 'none',
        cursor: dragRef.current.dragging ? 'grabbing' : 'grab',
      }}
    >
      {sortedNodes.map((node) => (
        <MapNodeCard
          key={node.nodeId}
          node={node}
          viewport={viewport}
          lodLevel={lodLevel}
          isSelected={selectedSet.has(node.nodeId)}
          isHovered={hoveredNodeId === node.nodeId}
          isHighlighted={hlNodeSet.has(node.nodeId)}
          onSelect={onSelectNode}
          onDoubleClick={onDoubleClickNode}
          onHover={onHoverNode}
        />
      ))}

      <svg
        width="100%"
        height="100%"
        style={{ position: 'absolute', inset: 0, pointerEvents: 'none', zIndex: 6 }}
        data-testid="map-edges-layer"
      >
        <defs>
          <marker id="fde-arrow-default" markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto">
            <path d="M 0 1 L 7 4 L 0 7 z" fill="#64748b" />
          </marker>
          <marker id="fde-arrow-hl" markerWidth="9" markerHeight="9" refX="8" refY="4.5" orient="auto">
            <path d="M 0 1 L 8 4.5 L 0 8 z" fill="#2563eb" />
          </marker>
        </defs>
        {edges.map((edge) => {
          const src = nodeById.get(edge.sourceNodeId);
          const dst = nodeById.get(edge.targetNodeId);
          if (!src || !dst) return null;
          const geom = computeBezierEdgeGeometry(src, dst, viewport);
          const isHl =
            hlEdgeSet.has(edge.edgeId) || (hlNodeSet.has(src.nodeId) && hlNodeSet.has(dst.nodeId));
          const edgeTitle = edge.label || (typeof edge.meta?.title === 'string' ? edge.meta.title : '');
          return (
            <g key={edge.edgeId}>
              <path
                data-testid={`map-edge-${edge.edgeId}`}
                data-highlighted={isHl ? 'true' : 'false'}
                d={geom.pathD}
                fill="none"
                stroke={isHl ? '#2563eb' : '#64748b'}
                strokeWidth={isHl ? 2.6 : 1.6}
                strokeDasharray={edge.edgeKind === 'dependency' ? '6 4' : undefined}
                markerEnd={isHl ? 'url(#fde-arrow-hl)' : 'url(#fde-arrow-default)'}
              />
              {edgeTitle && viewport.zoom >= 0.5 && (
                <g transform={`translate(${geom.midX.toFixed(1)}, ${geom.midY.toFixed(1)})`}>
                  <rect
                    x={-Math.min(72, edgeTitle.length * 6 + 10)}
                    y={-10}
                    width={Math.min(144, edgeTitle.length * 12 + 20)}
                    height={20}
                    rx={10}
                    fill="#ffffff"
                    stroke={isHl ? '#93c5fd' : '#cbd5e1'}
                    strokeWidth={1}
                  />
                  <text
                    textAnchor="middle"
                    dominantBaseline="central"
                    fontSize={10.5}
                    fontWeight={600}
                    fill={isHl ? '#1d4ed8' : '#334155'}
                  >
                    {edgeTitle.slice(0, 12)}
                  </text>
                </g>
              )}
            </g>
          );
        })}
      </svg>
    </div>
  );
};
