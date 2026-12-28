/**
 * Viewport-only high-DPI Chinese text texture cache wrapper (< 15MB VRAM budget)
 * for PixiMapCanvas.
 */

import {
  ChineseTextTextureCache,
  MAX_CHINESE_TEXTURE_CACHE_BYTES,
} from '../../../state/mapViewportEngine';
import type { LodLevel, MapNodeView } from '../../../types/workbench';

export function createViewportTextCache(): ChineseTextTextureCache<unknown> {
  return new ChineseTextTextureCache({
    maxBytes: MAX_CHINESE_TEXTURE_CACHE_BYTES,
    maxEntries: 600,
  });
}

export function touchVisibleNodeLabels(
  cache: ChineseTextTextureCache<unknown>,
  nodes: readonly MapNodeView[],
  lodLevel: LodLevel,
): void {
  for (let i = 0; i < nodes.length; i += 1) {
    const node = nodes[i];
    cache.getOrCreate(`${node.nodeId}:${lodLevel}`, node.title, node.w, 28, 2);
  }
}
