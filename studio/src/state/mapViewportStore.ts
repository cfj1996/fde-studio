/**
 * Viewport state, LRU tile cache, Chinese text texture LRU cache, selection,
 * filter, and simulation path highlighting store for FullscreenMapStage.
 */

import type {
  LightState,
  MapEdgeView,
  MapNodeView,
  ViewportQueryResult,
  ViewportState,
} from '../types/workbench';
import {
  ChineseTextTextureCache,
  LruCache,
  MAX_CHINESE_TEXTURE_CACHE_BYTES,
  clampZoom,
} from './mapViewportEngine';

export interface MapViewportStoreState {
  viewport: ViewportState;
  selectedNodeIds: string[];
  hoveredNodeId: string | null;
  stateFilter: LightState[];
  highlightedNodeIds: string[];
  highlightedEdgeIds: string[];
}

export const ALL_LIGHT_STATES: LightState[] = ['dark', 'warm', 'lit', 'released'];

export class MapViewportStore {
  private state: MapViewportStoreState;
  private readonly listeners = new Set<() => void>();
  readonly tileCache: LruCache<ViewportQueryResult>;
  readonly textTextureCache: ChineseTextTextureCache<unknown>;

  constructor(initialViewport: ViewportState = { x: 40, y: 40, zoom: 0.85 }) {
    this.state = {
      viewport: { ...initialViewport },
      selectedNodeIds: [],
      hoveredNodeId: null,
      stateFilter: [...ALL_LIGHT_STATES],
      highlightedNodeIds: [],
      highlightedEdgeIds: [],
    };
    this.tileCache = new LruCache<ViewportQueryResult>({
      maxEntries: 64,
    });
    this.textTextureCache = new ChineseTextTextureCache({
      maxBytes: MAX_CHINESE_TEXTURE_CACHE_BYTES,
      maxEntries: 600,
    });
  }

  getState(): MapViewportStoreState {
    return this.state;
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  private emit(): void {
    for (const fn of this.listeners) fn();
  }

  setViewport(next: ViewportState): void {
    this.state = {
      ...this.state,
      viewport: {
        x: next.x,
        y: next.y,
        zoom: clampZoom(next.zoom),
      },
    };
    this.emit();
  }

  selectNodes(nodeIds: string[]): void {
    this.state = { ...this.state, selectedNodeIds: [...nodeIds] };
    this.emit();
  }

  setHoveredNode(nodeId: string | null): void {
    if (this.state.hoveredNodeId === nodeId) return;
    this.state = { ...this.state, hoveredNodeId: nodeId };
    this.emit();
  }

  toggleStateFilter(lightState: LightState): void {
    const has = this.state.stateFilter.includes(lightState);
    const next = has
      ? this.state.stateFilter.filter((s) => s !== lightState)
      : [...this.state.stateFilter, lightState];
    this.state = {
      ...this.state,
      stateFilter: next.length > 0 ? next : [...ALL_LIGHT_STATES],
    };
    this.tileCache.clear();
    this.emit();
  }

  setSimulationHighlight(nodeIds: string[], edgeIds: string[]): void {
    this.state = {
      ...this.state,
      highlightedNodeIds: [...nodeIds],
      highlightedEdgeIds: [...edgeIds],
    };
    this.emit();
  }

  clearSimulationHighlight(): void {
    this.state = {
      ...this.state,
      highlightedNodeIds: [],
      highlightedEdgeIds: [],
    };
    this.emit();
  }

  invalidateTiles(): void {
    this.tileCache.clear();
  }

  reset(nextViewport: ViewportState = { x: 40, y: 40, zoom: 0.85 }): void {
    this.tileCache.clear();
    this.textTextureCache.clear();
    this.state = {
      viewport: { ...nextViewport },
      selectedNodeIds: [],
      hoveredNodeId: null,
      stateFilter: [...ALL_LIGHT_STATES],
      highlightedNodeIds: [],
      highlightedEdgeIds: [],
    };
    this.emit();
  }

  getHighlightedNodesAndEdges(
    nodes: readonly MapNodeView[],
    edges: readonly MapEdgeView[],
  ): { nodeSet: Set<string>; edgeSet: Set<string> } {
    const nodeSet = new Set(this.state.highlightedNodeIds);
    const edgeSet = new Set(this.state.highlightedEdgeIds);
    if (nodeSet.size > 0 && edgeSet.size === 0) {
      for (const e of edges) {
        if (nodeSet.has(e.sourceNodeId) || nodeSet.has(e.targetNodeId)) {
          edgeSet.add(e.edgeId);
        }
      }
    }
    // Keep parameter used for clarity
    void nodes;
    return { nodeSet, edgeSet };
  }
}
