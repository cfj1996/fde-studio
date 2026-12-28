/**
 * Pure TypeScript viewport math, semantic LOD routing, hit testing, box selection,
 * LRU tile cache, and high-DPI Chinese text texture LRU cache (< 15MB budget).
 * Zero DOM/WebGL requirement — 100% unit-testable in headless Vitest.
 */

import type {
  CardDisplayMode,
  LodLevel,
  MapNodeView,
  ViewportBounds,
  ViewportState,
} from '../types/workbench';

export const LOD_L0_MAX_ZOOM = 0.09;
export const LOD_L1_MAX_ZOOM = 0.30;
export const MIN_ZOOM = 0.08;
export const MAX_ZOOM = 2.5;
export const MAX_CHINESE_TEXTURE_CACHE_BYTES = 15 * 1024 * 1024; // 15 MB hard ceiling

export interface Point2D {
  x: number;
  y: number;
}

export function clampZoom(zoom: number): number {
  if (!Number.isFinite(zoom)) return 1;
  return Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, zoom));
}

export function resolveLodLevel(zoom: number): LodLevel {
  if (zoom < LOD_L0_MAX_ZOOM) return 0;
  if (zoom < LOD_L1_MAX_ZOOM) return 1;
  return 2;
}

export function resolveCardDisplayMode(zoom: number, baseWidth = 264): CardDisplayMode {
  const screenWidth = baseWidth * clampZoom(zoom);
  if (screenWidth < 24) return 'hidden_in_parent';
  if (screenWidth < 80) return 'chip';
  if (screenWidth < 160) return 'compact';
  return 'full';
}

export function worldToScreen(point: Point2D, viewport: ViewportState): Point2D {
  return {
    x: point.x * viewport.zoom + viewport.x,
    y: point.y * viewport.zoom + viewport.y,
  };
}

export function screenToWorld(point: Point2D, viewport: ViewportState): Point2D {
  const z = viewport.zoom || 1;
  return {
    x: (point.x - viewport.x) / z,
    y: (point.y - viewport.y) / z,
  };
}

export function computeVisibleWorldBounds(
  viewport: ViewportState,
  screenWidth: number,
  screenHeight: number,
  worldPadding = 120,
): ViewportBounds {
  const topLeft = screenToWorld({ x: 0, y: 0 }, viewport);
  const bottomRight = screenToWorld({ x: screenWidth, y: screenHeight }, viewport);
  return {
    minX: topLeft.x - worldPadding,
    minY: topLeft.y - worldPadding,
    maxX: bottomRight.x + worldPadding,
    maxY: bottomRight.y + worldPadding,
  };
}

export function zoomAtScreenPoint(
  viewport: ViewportState,
  screenPoint: Point2D,
  nextZoomRaw: number,
): ViewportState {
  const nextZoom = clampZoom(nextZoomRaw);
  const worldAnchor = screenToWorld(screenPoint, viewport);
  return {
    x: screenPoint.x - worldAnchor.x * nextZoom,
    y: screenPoint.y - worldAnchor.y * nextZoom,
    zoom: nextZoom,
  };
}

export function focusNodeInViewport(
  node: Pick<MapNodeView, 'x' | 'y' | 'w' | 'h'>,
  screenWidth: number,
  screenHeight: number,
  targetZoom = 1.0,
): ViewportState {
  const zoom = clampZoom(targetZoom);
  const centerX = node.x + node.w / 2;
  const centerY = node.y + node.h / 2;
  return {
    x: screenWidth / 2 - centerX * zoom,
    y: screenHeight / 2 - centerY * zoom,
    zoom,
  };
}

export function rectsIntersect(a: ViewportBounds, b: ViewportBounds): boolean {
  return a.minX <= b.maxX && a.maxX >= b.minX && a.minY <= b.maxY && a.maxY >= b.minY;
}

export function cullNodesToViewport(
  nodes: readonly MapNodeView[],
  bounds: ViewportBounds,
  maxNodes = 1500,
): MapNodeView[] {
  const result: MapNodeView[] = [];
  for (let i = 0; i < nodes.length; i += 1) {
    const n = nodes[i];
    if (
      n.x + n.w >= bounds.minX &&
      n.x <= bounds.maxX &&
      n.y + n.h >= bounds.minY &&
      n.y <= bounds.maxY
    ) {
      result.push(n);
      if (result.length >= maxNodes) break;
    }
  }
  return result;
}

export function hitTestNode(
  worldPoint: Point2D,
  nodes: readonly MapNodeView[],
): MapNodeView | null {
  // Prefer higher-level (more specific) nodes first, then reverse paint order
  let hit: MapNodeView | null = null;
  for (let i = nodes.length - 1; i >= 0; i -= 1) {
    const n = nodes[i];
    if (
      worldPoint.x >= n.x &&
      worldPoint.x <= n.x + n.w &&
      worldPoint.y >= n.y &&
      worldPoint.y <= n.y + n.h
    ) {
      if (!hit || n.level > hit.level) {
        hit = n;
      }
    }
  }
  return hit;
}

export function boxSelectNodes(
  worldRect: ViewportBounds,
  nodes: readonly MapNodeView[],
): string[] {
  const norm: ViewportBounds = {
    minX: Math.min(worldRect.minX, worldRect.maxX),
    maxX: Math.max(worldRect.minX, worldRect.maxX),
    minY: Math.min(worldRect.minY, worldRect.maxY),
    maxY: Math.max(worldRect.minY, worldRect.maxY),
  };
  const selected: string[] = [];
  for (let i = 0; i < nodes.length; i += 1) {
    const n = nodes[i];
    const nodeBounds: ViewportBounds = {
      minX: n.x,
      minY: n.y,
      maxX: n.x + n.w,
      maxY: n.y + n.h,
    };
    if (rectsIntersect(norm, nodeBounds)) {
      selected.push(n.nodeId);
    }
  }
  return selected;
}

export interface LruCacheOptions<V> {
  maxEntries: number;
  maxBytes?: number;
  sizeOf?: (val: V) => number;
  onEvict?: (key: string, val: V) => void;
}

interface LruEntry<V> {
  value: V;
  bytes: number;
}

export class LruCache<V> {
  private readonly map = new Map<string, LruEntry<V>>();
  private totalBytes = 0;
  private readonly maxEntries: number;
  private readonly maxBytes: number;
  private readonly sizeOf: (val: V) => number;
  private readonly onEvict?: (key: string, val: V) => void;

  constructor(options: LruCacheOptions<V>) {
    this.maxEntries = Math.max(1, options.maxEntries);
    this.maxBytes = options.maxBytes ?? Number.POSITIVE_INFINITY;
    this.sizeOf = options.sizeOf ?? (() => 1);
    this.onEvict = options.onEvict;
  }

  get size(): number {
    return this.map.size;
  }

  get bytes(): number {
    return this.totalBytes;
  }

  get(key: string): V | undefined {
    const entry = this.map.get(key);
    if (!entry) return undefined;
    // Refresh recency
    this.map.delete(key);
    this.map.set(key, entry);
    return entry.value;
  }

  has(key: string): boolean {
    return this.map.has(key);
  }

  set(key: string, value: V): void {
    const existing = this.map.get(key);
    if (existing) {
      this.totalBytes -= existing.bytes;
      this.map.delete(key);
      this.onEvict?.(key, existing.value);
    }
    const bytes = Math.max(0, this.sizeOf(value));
    this.map.set(key, { value, bytes });
    this.totalBytes += bytes;
    this.evictIfNeeded();
  }

  clear(): void {
    if (this.onEvict) {
      for (const [k, entry] of this.map.entries()) {
        this.onEvict(k, entry.value);
      }
    }
    this.map.clear();
    this.totalBytes = 0;
  }

  private evictIfNeeded(): void {
    while (
      this.map.size > this.maxEntries ||
      (this.totalBytes > this.maxBytes && this.map.size > 1)
    ) {
      const oldestKey = this.map.keys().next().value as string | undefined;
      if (oldestKey === undefined) break;
      const oldest = this.map.get(oldestKey)!;
      this.map.delete(oldestKey);
      this.totalBytes -= oldest.bytes;
      this.onEvict?.(oldestKey, oldest.value);
    }
  }
}

export interface TextTextureEntry<T = unknown> {
  key: string;
  text: string;
  width: number;
  height: number;
  dpr: number;
  byteSize: number;
  resource?: T;
}

export function estimateTextTextureBytes(width: number, height: number, dpr = 2): number {
  const safeW = Math.max(1, Math.ceil(width * dpr));
  const safeH = Math.max(1, Math.ceil(height * dpr));
  return safeW * safeH * 4;
}

/**
 * Viewport-only high-DPI Chinese text texture LRU cache capped strictly under 15MB VRAM.
 */
export class ChineseTextTextureCache<T = unknown> {
  private readonly lru: LruCache<TextTextureEntry<T>>;

  constructor(options?: {
    maxBytes?: number;
    maxEntries?: number;
    onDispose?: (entry: TextTextureEntry<T>) => void;
  }) {
    this.lru = new LruCache<TextTextureEntry<T>>({
      maxEntries: options?.maxEntries ?? 600,
      maxBytes: Math.min(options?.maxBytes ?? MAX_CHINESE_TEXTURE_CACHE_BYTES, MAX_CHINESE_TEXTURE_CACHE_BYTES),
      sizeOf: (entry) => entry.byteSize,
      onEvict: (_k, entry) => options?.onDispose?.(entry),
    });
  }

  get size(): number {
    return this.lru.size;
  }

  get bytes(): number {
    return this.lru.bytes;
  }

  getOrCreate(
    key: string,
    text: string,
    width: number,
    height: number,
    dpr = 2,
    factory?: () => T,
  ): TextTextureEntry<T> {
    const cached = this.lru.get(key);
    if (cached) return cached;
    const entry: TextTextureEntry<T> = {
      key,
      text,
      width,
      height,
      dpr,
      byteSize: estimateTextTextureBytes(width, height, dpr),
      resource: factory?.(),
    };
    this.lru.set(key, entry);
    return entry;
  }

  clear(): void {
    this.lru.clear();
  }
}

export function tileKeyForViewport(
  bounds: ViewportBounds,
  lodLevel: LodLevel,
  tileSize = 1024,
): string {
  const gx0 = Math.floor(bounds.minX / tileSize);
  const gy0 = Math.floor(bounds.minY / tileSize);
  const gx1 = Math.floor(bounds.maxX / tileSize);
  const gy1 = Math.floor(bounds.maxY / tileSize);
  return `lod${lodLevel}:${gx0},${gy0}:${gx1},${gy1}`;
}
