/**
 * PixiJS v8 WebGL2 detection, light FigJam/Dify state palette, and high-scale
 * scene-graph draw routine decoupled from React component lifecycle.
 */

import type {
  LightState,
  LodLevel,
  MapEdgeView,
  MapNodeView,
  ViewportState,
} from '../../../types/workbench';
import type { ChineseTextTextureCache } from '../../../state/mapViewportEngine';
import { touchVisibleNodeLabels } from './chineseTextCache';

export interface StateColorSpec {
  fill: number;
  stroke: number;
  cssBg: string;
  cssBorder: string;
  accent: string;
  badgeBg: string;
  badgeText: string;
  label: string;
}

export const STATE_COLORS: Record<LightState, StateColorSpec> = {
  dark: {
    fill: 0xf8fafc,
    stroke: 0xcbd5e1,
    cssBg: '#f8fafc',
    cssBorder: '#cbd5e1',
    accent: '#94a3b8',
    badgeBg: '#f1f5f9',
    badgeText: '#64748b',
    label: '已忽略',
  },
  warm: {
    fill: 0xffffff,
    stroke: 0xfde68a,
    cssBg: '#ffffff',
    cssBorder: '#e2e8f0',
    accent: '#f59e0b',
    badgeBg: '#fef3c7',
    badgeText: '#b45309',
    label: '待处理',
  },
  lit: {
    fill: 0xffffff,
    stroke: 0x6ee7b7,
    cssBg: '#ffffff',
    cssBorder: '#a7f3d0',
    accent: '#10b981',
    badgeBg: '#d1fae5',
    badgeText: '#047857',
    label: '已确认',
  },
  released: {
    fill: 0xffffff,
    stroke: 0x93c5fd,
    cssBg: '#ffffff',
    cssBorder: '#bfdbfe',
    accent: '#2563eb',
    badgeBg: '#dbeafe',
    badgeText: '#1d4ed8',
    label: '已发布',
  },
};

export function canUseWebGL(): boolean {
  if (typeof window === 'undefined' || typeof document === 'undefined') return false;
  if (typeof navigator !== 'undefined' && /jsdom/i.test(navigator.userAgent)) return false;
  try {
    const canvas = document.createElement('canvas');
    return Boolean(canvas.getContext('webgl2') || canvas.getContext('webgl'));
  } catch {
    return false;
  }
}

export interface PixiDrawSceneParams {
  stage: unknown;
  nodes: MapNodeView[];
  edges: MapEdgeView[];
  viewport: ViewportState;
  selectedNodeIds: string[];
  highlightedNodeIds: string[];
  highlightedEdgeIds: string[];
  lodLevel: LodLevel;
  textCache: ChineseTextTextureCache<unknown>;
  useDomCards: boolean;
}

export async function renderPixiScene(params: PixiDrawSceneParams): Promise<void> {
  const PIXI = await import('pixi.js');
  const stage = params.stage as InstanceType<typeof PIXI.Container>;
  for (const child of stage.removeChildren()) {
    child.destroy({ children: true });
  }

  // When DOM renders crisp FigJam/Dify cards (<= 300 visible nodes), keep WebGL stage clean
  // so there is zero double-border ghosting; switch to WebGL batching automatically at >300 nodes.
  if (params.useDomCards) {
    touchVisibleNodeLabels(params.textCache, params.nodes, params.lodLevel);
    return;
  }

  const world = new PIXI.Container();
  world.position.set(params.viewport.x, params.viewport.y);
  world.scale.set(params.viewport.zoom, params.viewport.zoom);

  const edgeGraphics = new PIXI.Graphics();
  const nodeById = new Map(params.nodes.map((n) => [n.nodeId, n]));
  const hlEdgeSet = new Set(params.highlightedEdgeIds);
  const hlNodeSet = new Set(params.highlightedNodeIds);

  for (const edge of params.edges) {
    const src = nodeById.get(edge.sourceNodeId);
    const dst = nodeById.get(edge.targetNodeId);
    if (!src || !dst) continue;
    const isHl =
      hlEdgeSet.has(edge.edgeId) || (hlNodeSet.has(src.nodeId) && hlNodeSet.has(dst.nodeId));
    edgeGraphics
      .moveTo(src.x + src.w / 2, src.y + src.h / 2)
      .lineTo(dst.x + dst.w / 2, dst.y + dst.h / 2)
      .stroke({
        width: isHl ? 2.5 : 1.5,
        color: isHl ? 0x2563eb : 0x94a3b8,
        alpha: isHl ? 0.95 : 0.7,
      });
  }
  world.addChild(edgeGraphics);

  const nodeGraphics = new PIXI.Graphics();
  const selectedSet = new Set(params.selectedNodeIds);
  for (const node of params.nodes) {
    const palette = STATE_COLORS[node.lightState] ?? STATE_COLORS.warm;
    const isSelected = selectedSet.has(node.nodeId);
    const isHl = hlNodeSet.has(node.nodeId);
    nodeGraphics
      .roundRect(node.x, node.y, node.w, node.h, node.level === 2 ? 12 : 16)
      .fill({ color: node.level === 0 ? 0xf1f5f9 : palette.fill, alpha: node.level === 0 ? 0.8 : 0.98 })
      .stroke({
        width: isSelected || isHl ? 2.5 : 1.5,
        color: isHl ? 0x2563eb : isSelected ? 0x3b82f6 : palette.stroke,
      });
  }
  touchVisibleNodeLabels(params.textCache, params.nodes, params.lodLevel);
  world.addChild(nodeGraphics);
  stage.addChild(world);
}
