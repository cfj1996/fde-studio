/**
 * Pure object lineage & runtime-validated domain heatmap projection for PixiMapCanvas (T050 · US5).
 * Extracted from PixiMapCanvas.tsx to strictly preserve the <= 400 line modularity limit.
 *
 * Architectural invariant: ONLY registered `BusinessObjectSummary` entities and their cross-system
 * links enter the spatial canvas — unlinked raw `OperationIR` entries are strictly excluded.
 */
import type { BusinessObjectSummary } from '../../../types/workbench/ir';

export interface LineageCanvasNode {
  id: string;
  label: string;
  systemId: string;
  capabilityCount: number;
  validatedRatio: number;
  staleCount: number;
  heatColor: string;
  x: number;
  y: number;
}

export interface LineageCanvasEdge {
  from: string;
  to: string;
  label: string;
  cardinality: string;
}

export interface ObjectLineageProjection {
  nodes: LineageCanvasNode[];
  edges: LineageCanvasEdge[];
}

export function computeHeatmapColor(validatedRatio: number, staleCount: number): string {
  if (staleCount > 0) return '#d97706';
  if (validatedRatio >= 1) return '#16a34a';
  if (validatedRatio > 0) return '#2563eb';
  return '#64748b';
}

export function buildObjectLineageProjection(
  objects: BusinessObjectSummary[],
): ObjectLineageProjection {
  const registeredIds = new Set(objects.map((o) => o.objectId));
  const nodes: LineageCanvasNode[] = objects.map((obj, idx) => {
    const ratio = obj.capabilityCount > 0 ? obj.validatedCount / obj.capabilityCount : 0;
    const col = idx % 4;
    const row = Math.floor(idx / 4);
    return {
      id: obj.objectId,
      label: obj.title,
      systemId: obj.systemId,
      capabilityCount: obj.capabilityCount,
      validatedRatio: ratio,
      staleCount: obj.staleCount,
      heatColor: computeHeatmapColor(ratio, obj.staleCount),
      x: 80 + col * 260,
      y: 80 + row * 160,
    };
  });

  const edges: LineageCanvasEdge[] = [];
  for (const obj of objects) {
    for (const link of obj.links) {
      if (registeredIds.has(link.targetObject)) {
        edges.push({
          from: obj.objectId,
          to: link.targetObject,
          label: `${link.name} (${link.joinKey})`,
          cardinality: link.cardinality,
        });
      }
    }
  }
  return { nodes, edges };
}
