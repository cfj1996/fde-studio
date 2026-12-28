import { describe, expect, it, vi } from 'vitest';
import type { MapNodeView } from '../types/workbench';
import {
  ChineseTextTextureCache,
  LruCache,
  MAX_CHINESE_TEXTURE_CACHE_BYTES,
  boxSelectNodes,
  computeVisibleWorldBounds,
  cullNodesToViewport,
  focusNodeInViewport,
  hitTestNode,
  resolveCardDisplayMode,
  resolveLodLevel,
  screenToWorld,
  tileKeyForViewport,
  worldToScreen,
  zoomAtScreenPoint,
} from '../state/mapViewportEngine';
import { MapViewportStore } from '../state/mapViewportStore';

function createSyntheticNodes(count: number): MapNodeView[] {
  const nodes: MapNodeView[] = new Array(count);
  const cols = 250;
  for (let i = 0; i < count; i += 1) {
    const col = i % cols;
    const row = Math.floor(i / cols);
    nodes[i] = {
      nodeId: `mall.cap_${i}`,
      parentId: `mod.mall.m_${row % 20}`,
      level: 2,
      domainId: `dom.mall_${col % 10}`,
      title: `业务能力节点 #${i}`,
      lightState: i % 4 === 0 ? 'lit' : 'warm',
      excluded: false,
      origin: 'extracted',
      reviewStatus: i % 4 === 0 ? 'reviewed' : 'unreviewed',
      lockedFields: [],
      missing: [],
      missingCount: 0,
      factCount: 2,
      litChildCount: 0,
      totalChildCount: 0,
      x: col * 280,
      y: row * 150,
      w: 220,
      h: 100,
      updatedAt: '2026-12-28T00:00:00Z',
    };
  }
  return nodes;
}

describe('mapViewportEngine (LOD, coordinate transforms, LRU caches, hit/box select, 50k slice benchmark)', () => {
  it('converts world <-> screen coordinates and preserves anchor point during zoomAtScreenPoint', () => {
    const vp = { x: 120, y: -80, zoom: 0.8 };
    const worldPt = { x: 400, y: 250 };
    const screenPt = worldToScreen(worldPt, vp);
    expect(screenPt).toEqual({ x: 440, y: 120 });

    const roundTrip = screenToWorld(screenPt, vp);
    expect(roundTrip.x).toBeCloseTo(worldPt.x, 6);
    expect(roundTrip.y).toBeCloseTo(worldPt.y, 6);

    const zoomed = zoomAtScreenPoint(vp, screenPt, 1.6);
    const anchoredAfter = screenToWorld(screenPt, zoomed);
    expect(anchoredAfter.x).toBeCloseTo(worldPt.x, 6);
    expect(anchoredAfter.y).toBeCloseTo(worldPt.y, 6);
  });

  it('routes semantic LOD thresholds accurately for L0 (<0.09), L1 (0.09..0.30), and L2 (>=0.30)', () => {
    expect(resolveLodLevel(0.08)).toBe(0);
    expect(resolveLodLevel(0.09)).toBe(1);
    expect(resolveLodLevel(0.29)).toBe(1);
    expect(resolveLodLevel(0.30)).toBe(2);
    expect(resolveLodLevel(1.2)).toBe(2);
  });

  it('resolves card display mode from screen pixel width (Spec §5.6)', () => {
    expect(resolveCardDisplayMode(0.08, 264)).toBe('hidden_in_parent');
    expect(resolveCardDisplayMode(0.20, 264)).toBe('chip');
    expect(resolveCardDisplayMode(0.40, 264)).toBe('compact');
    expect(resolveCardDisplayMode(0.85, 264)).toBe('full');
  });

  it('evicts oldest viewport tiles and enforces < 15MB VRAM ceiling on Chinese text texture LRU cache', () => {
    const evictedTiles: string[] = [];
    const tileLru = new LruCache<number>({
      maxEntries: 2,
      onEvict: (k) => evictedTiles.push(k),
    });
    tileLru.set('t1', 1);
    tileLru.set('t2', 2);
    expect(tileLru.get('t1')).toBe(1); // refresh t1
    tileLru.set('t3', 3); // evicts t2
    expect(evictedTiles).toEqual(['t2']);
    expect(tileLru.has('t1')).toBe(true);
    expect(tileLru.has('t3')).toBe(true);

    const disposedKeys: string[] = [];
    const textCache = new ChineseTextTextureCache({
      maxBytes: MAX_CHINESE_TEXTURE_CACHE_BYTES,
      maxEntries: 5000,
      onDispose: (entry) => disposedKeys.push(entry.key),
    });
    // Each 512x128 @2x RGBA texture is ~1MB -> inserting 25 must evict to stay <= 15MB
    for (let i = 0; i < 25; i += 1) {
      textCache.getOrCreate(`cn_${i}`, `退款审批能力节点_${i}`, 512, 128, 2);
    }
    expect(textCache.bytes).toBeLessThanOrEqual(MAX_CHINESE_TEXTURE_CACHE_BYTES);
    expect(disposedKeys.length).toBeGreaterThanOrEqual(10);
  });

  it('performs accurate hitTestNode, boxSelectNodes, focusNodeInViewport, and MapViewportStore reset', () => {
    const nodes = createSyntheticNodes(6);
    const hit = hitTestNode({ x: 300, y: 20 }, nodes);
    expect(hit?.nodeId).toBe('mall.cap_1');
    expect(hitTestNode({ x: -50, y: -50 }, nodes)).toBeNull();

    const selected = boxSelectNodes({ minX: 0, minY: 0, maxX: 600, maxY: 120 }, nodes);
    expect(selected).toEqual(['mall.cap_0', 'mall.cap_1', 'mall.cap_2']);

    const focused = focusNodeInViewport(nodes[2], 1280, 720, 1.0);
    const centerScreen = worldToScreen(
      { x: nodes[2].x + nodes[2].w / 2, y: nodes[2].y + nodes[2].h / 2 },
      focused,
    );
    expect(centerScreen.x).toBeCloseTo(640, 4);
    expect(centerScreen.y).toBeCloseTo(360, 4);

    const store = new MapViewportStore();
    const listener = vi.fn();
    store.subscribe(listener);
    store.selectNodes(['mall.cap_0']);
    store.setSimulationHighlight(['mall.cap_0', 'mall.cap_1'], ['e1']);
    store.reset();
    expect(store.getState().selectedNodeIds).toEqual([]);
    expect(store.getState().highlightedNodeIds).toEqual([]);
    expect(listener).toHaveBeenCalled();
  });

  it('slices 50,000 simulated nodes to visible viewport within frame budget (< 50ms)', () => {
    const nodes50k = createSyntheticNodes(50_000);
    const vp = { x: -4200, y: -1800, zoom: 0.9 };
    const bounds = computeVisibleWorldBounds(vp, 1440, 900, 100);
    const tileKey = tileKeyForViewport(bounds, resolveLodLevel(vp.zoom));
    expect(tileKey.startsWith('lod2:')).toBe(true);

    const t0 = performance.now();
    const visible = cullNodesToViewport(nodes50k, bounds, 1500);
    const elapsedMs = performance.now() - t0;

    expect(visible.length).toBeGreaterThan(10);
    expect(visible.length).toBeLessThan(200);
    expect(elapsedMs).toBeLessThan(50);
  });
});
