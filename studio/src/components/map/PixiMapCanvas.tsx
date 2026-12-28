import React, { useEffect, useMemo, useRef, useState } from 'react';
import type {
  LodLevel,
  MapEdgeView,
  MapNodeView,
  ViewportState,
} from '../../types/workbench';
import {
  hitTestNode,
  resolveCardDisplayMode,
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
  const pixiAppRef = useRef<{ destroy: () => void; stage: unknown; canvas?: HTMLCanvasElement } | null>(null);
  const textCacheRef = useRef(createViewportTextCache());
  const [rendererMode, setRendererMode] = useState<'pixi_webgl2' | 'headless_svg'>('headless_svg');
  const dragRef = useRef({ dragging: false, moved: false, pointerId: -1, startX: 0, startY: 0, origX: 0, origY: 0 });
  const suppressNextClickRef = useRef(false);
  const spacePanRef = useRef(false);
  const [draggingUi, setDraggingUi] = useState(false);
  const lodLevel: LodLevel = resolveLodLevel(viewport.zoom);
  const useDomCards = nodes.length <= 320;

  useEffect(() => {
    const isEditable = (el: EventTarget | null) =>
      el instanceof HTMLElement &&
      (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT' || el.isContentEditable);
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.code === 'Space' && !e.isComposing && !isEditable(e.target)) {
        spacePanRef.current = true;
      }
    };
    const onKeyUp = (e: KeyboardEvent) => {
      if (e.code === 'Space') spacePanRef.current = false;
    };
    const onBlur = () => {
      spacePanRef.current = false;
    };
    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('keyup', onKeyUp);
    window.addEventListener('blur', onBlur);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('keyup', onKeyUp);
      window.removeEventListener('blur', onBlur);
    };
  }, []);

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
        hostRef.current.prepend(app.canvas);
        app.canvas.style.position = 'absolute';
        app.canvas.style.inset = '0';
        app.canvas.style.width = '100%';
        app.canvas.style.height = '100%';
        app.canvas.style.zIndex = '0';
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
    if (pixiAppRef.current.canvas) {
      pixiAppRef.current.canvas.style.display = useDomCards ? 'none' : 'block';
    }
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
    if (!e.ctrlKey && !e.metaKey && Math.abs(e.deltaX) > 0) {
      onViewportChange({
        ...viewport,
        x: viewport.x - e.deltaX,
        y: viewport.y - e.deltaY,
      });
      return;
    }
    const rect = hostRef.current?.getBoundingClientRect();
    const screenPt = { x: e.clientX - (rect?.left ?? 0), y: e.clientY - (rect?.top ?? 0) };
    const factor = e.deltaY < 0 ? 1.12 : 0.89;
    onViewportChange(zoomAtScreenPoint(viewport, screenPt, viewport.zoom * factor));
  };

  const handlePointerDown: React.PointerEventHandler<HTMLDivElement> = (e) => {
    if (!spacePanRef.current && (e.target as HTMLElement).closest('[data-map-node-id]')) return;
    dragRef.current = {
      dragging: true,
      moved: false,
      pointerId: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      origX: viewport.x,
      origY: viewport.y,
    };
    setDraggingUi(true);
    e.currentTarget.setPointerCapture?.(e.pointerId);
  };

  const stopDragging = (el: HTMLDivElement) => {
    if (!dragRef.current.dragging) return;
    const pid = dragRef.current.pointerId;
    if (dragRef.current.moved) {
      suppressNextClickRef.current = true;
    }
    dragRef.current.dragging = false;
    dragRef.current.moved = false;
    dragRef.current.pointerId = -1;
    setDraggingUi(false);
    if (pid >= 0) {
      try {
        el.releasePointerCapture?.(pid);
      } catch {
        // ignore if already released
      }
    }
  };

  const handlePointerMove: React.PointerEventHandler<HTMLDivElement> = (e) => {
    if (dragRef.current.dragging) {
      const dx = e.clientX - dragRef.current.startX;
      const dy = e.clientY - dragRef.current.startY;
      if (Math.abs(dx) > 4 || Math.abs(dy) > 4) dragRef.current.moved = true;
      onViewportChange({
        ...viewport,
        x: dragRef.current.origX + dx,
        y: dragRef.current.origY + dy,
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
      onPointerUp={(e) => stopDragging(e.currentTarget)}
      onPointerCancel={(e) => stopDragging(e.currentTarget)}
      onClickCapture={(e) => {
        if (suppressNextClickRef.current) {
          suppressNextClickRef.current = false;
          e.stopPropagation();
        }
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
        cursor: draggingUi ? 'grabbing' : 'grab',
      }}
    >
      <div
        data-testid="map-world-layer"
        style={{
          position: 'absolute',
          left: 0,
          top: 0,
          zIndex: 2,
          transformOrigin: '0 0',
          transform: `translate3d(${viewport.x}px, ${viewport.y}px, 0) scale(${viewport.zoom})`,
          willChange: 'transform',
        }}
      >
        {useDomCards &&
          sortedNodes.map((node) => (
            <MapNodeCard
              key={node.nodeId}
              node={node}
              displayMode={resolveCardDisplayMode(viewport.zoom, node.w)}
              isSelected={selectedSet.has(node.nodeId)}
              isHovered={hoveredNodeId === node.nodeId}
              isHighlighted={hlNodeSet.has(node.nodeId)}
              onSelect={onSelectNode}
              onDoubleClick={onDoubleClickNode}
              onHover={onHoverNode}
            />
          ))}
      </div>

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
            hlEdgeSet.has(edge.edgeId) ||
            (hlNodeSet.has(src.nodeId) && hlNodeSet.has(dst.nodeId)) ||
            (hoveredNodeId !== null && (src.nodeId === hoveredNodeId || dst.nodeId === hoveredNodeId));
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
