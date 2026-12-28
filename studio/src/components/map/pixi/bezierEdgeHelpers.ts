import type { MapNodeView, ViewportState } from '../../../types/workbench';
import { clampZoom, worldToScreen } from '../../../state/mapViewportEngine';

export interface CurvedEdgeGeometry {
  pathD: string;
  midX: number;
  midY: number;
}

/**
 * Computes a smooth cubic Bezier curve between two nodes using right->left or bottom->top
 * edge anchors (never ugly center-to-center straight lines) plus midpoint for label pills.
 */
export function computeBezierEdgeGeometry(
  src: Pick<MapNodeView, 'x' | 'y' | 'w' | 'h'>,
  dst: Pick<MapNodeView, 'x' | 'y' | 'w' | 'h'>,
  viewport: ViewportState,
): CurvedEdgeGeometry {
  const sCenterX = src.x + src.w / 2;
  const sCenterY = src.y + src.h / 2;
  const dCenterX = dst.x + dst.w / 2;
  const dCenterY = dst.y + dst.h / 2;
  const dx = dCenterX - sCenterX;
  const dy = dCenterY - sCenterY;

  let p1World: { x: number; y: number };
  let p2World: { x: number; y: number };
  let horizontal = Math.abs(dx) >= Math.abs(dy);

  if (horizontal) {
    if (dx >= 0) {
      p1World = { x: src.x + src.w, y: sCenterY };
      p2World = { x: dst.x, y: dCenterY };
    } else {
      p1World = { x: src.x, y: sCenterY };
      p2World = { x: dst.x + dst.w, y: dCenterY };
    }
  } else if (dy >= 0) {
    p1World = { x: sCenterX, y: src.y + src.h };
    p2World = { x: dCenterX, y: dst.y };
  } else {
    p1World = { x: sCenterX, y: src.y };
    p2World = { x: dCenterX, y: dst.y + dst.h };
  }

  const p1 = worldToScreen(p1World, viewport);
  const p2 = worldToScreen(p2World, viewport);

  let c1x: number;
  let c1y: number;
  let c2x: number;
  let c2y: number;
  if (horizontal) {
    const offset = Math.max(42, Math.abs(p2.x - p1.x) * 0.45);
    const dir = p2.x >= p1.x ? 1 : -1;
    c1x = p1.x + offset * dir;
    c1y = p1.y;
    c2x = p2.x - offset * dir;
    c2y = p2.y;
  } else {
    const offset = Math.max(36, Math.abs(p2.y - p1.y) * 0.45);
    const dir = p2.y >= p1.y ? 1 : -1;
    c1x = p1.x;
    c1y = p1.y + offset * dir;
    c2x = p2.x;
    c2y = p2.y - offset * dir;
  }

  // Cubic Bezier midpoint at t = 0.5
  const midX = 0.125 * p1.x + 0.375 * c1x + 0.375 * c2x + 0.125 * p2.x;
  const midY = 0.125 * p1.y + 0.375 * c1y + 0.375 * c2y + 0.125 * p2.y;

  return {
    pathD: `M ${p1.x.toFixed(1)} ${p1.y.toFixed(1)} C ${c1x.toFixed(1)} ${c1y.toFixed(1)}, ${c2x.toFixed(1)} ${c2y.toFixed(1)}, ${p2.x.toFixed(1)} ${p2.y.toFixed(1)}`,
    midX,
    midY,
  };
}

/**
 * Fits the entire set of visible nodes cleanly inside the viewport with comfortable HUD margins.
 */
export function computeFitViewportForNodes(
  nodes: readonly Pick<MapNodeView, 'x' | 'y' | 'w' | 'h'>[],
  screenW: number,
  screenH: number,
): ViewportState {
  if (nodes.length === 0) {
    return { x: 40, y: 80, zoom: 0.9 };
  }
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const n of nodes) {
    if (n.x < minX) minX = n.x;
    if (n.y < minY) minY = n.y;
    if (n.x + n.w > maxX) maxX = n.x + n.w;
    if (n.y + n.h > maxY) maxY = n.y + n.h;
  }
  const worldW = Math.max(300, maxX - minX);
  const worldH = Math.max(200, maxY - minY);
  const padX = 96;
  const padTop = 96;
  const padBottom = 88;
  const availW = Math.max(320, screenW - padX * 2);
  const availH = Math.max(240, screenH - padTop - padBottom);
  const zoom = clampZoom(Math.min(1.0, Math.max(0.6, Math.min(availW / worldW, availH / worldH))));
  const cx = (minX + maxX) / 2;
  const cy = (minY + maxY) / 2;
  return {
    x: screenW / 2 - cx * zoom,
    y: padTop + availH / 2 - cy * zoom,
    zoom,
  };
}
