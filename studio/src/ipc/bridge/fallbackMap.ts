/**
 * In-memory map viewport, FTS search, node mutation, and domain layout fallback
 * (contracts/tauri-ipc.md §2).
 */

import type {
  DomainProgressSummary,
  LodLevel,
  MapMutateNodeInput,
  MapMutateNodeResult,
  MapNodeView,
  MapSearchResult,
  ViewportQueryInput,
  ViewportQueryResult,
} from '../../types/workbench';
import { recomputeStats, type InMemoryStoreContext } from './fallbackState';

export function createMapFallback(ctx: InMemoryStoreContext) {
  return {
    async mapQueryViewport(input: ViewportQueryInput): Promise<ViewportQueryResult> {
      const ws = ctx.requireWorkspace(input.packDir);
      const lodLevel: LodLevel = input.zoom < 0.09 ? 0 : input.zoom < 0.30 ? 1 : 2;
      const allowedStates = input.stateFilter ? new Set(input.stateFilter) : null;
      const maxNodes = input.maxNodes ?? 1500;

      const allNodes = Array.from(ws.nodes.values());
      const nodes = allNodes
        .filter((n) => {
          if (lodLevel === 0 && n.level !== 0) return false;
          if (lodLevel === 1 && n.level > 1) return false;
          if (input.domainId && n.domainId !== input.domainId) return false;
          if (allowedStates && n.level === 2 && !allowedStates.has(n.lightState)) return false;
          if (lodLevel === 2 && n.level === 2) {
            const overlaps =
              n.x + n.w >= input.bounds.minX &&
              n.x <= input.bounds.maxX &&
              n.y + n.h >= input.bounds.minY &&
              n.y <= input.bounds.maxY;
            if (!overlaps) return false;
          }
          return true;
        })
        .slice(0, maxNodes);

      const visibleIds = new Set(nodes.map((n) => n.nodeId));
      const edges = ws.edges.filter((e) => {
        if (lodLevel === 0) return e.edgeKind === 'domain_agg';
        if (lodLevel === 1) return e.edgeKind === 'domain_agg' || e.edgeKind === 'module_agg';
        return visibleIds.has(e.sourceNodeId) || visibleIds.has(e.targetNodeId);
      });

      const l2 = allNodes.filter((n) => n.level === 2 && !n.excluded && n.lightState !== 'dark');
      const litCount = l2.filter((n) => n.lightState === 'lit' || n.lightState === 'released').length;
      const releasedCount = l2.filter((n) => n.lightState === 'released').length;
      const pendingProposals = Array.from(ws.proposals.values()).filter(
        (p) => p.status === 'pending',
      ).length;

      return {
        lodLevel,
        nodes,
        edges,
        stats: { totalCount: l2.length, litCount, releasedCount, pendingProposals },
      };
    },

    async mapSearchFts(input: {
      packDir: string;
      query: string;
      entityTypes?: string[];
      limit?: number;
    }): Promise<MapSearchResult> {
      const start = performance.now();
      const ws = ctx.requireWorkspace(input.packDir);
      const q = input.query.trim().toLowerCase();
      const limit = input.limit ?? 30;
      const hits: MapSearchResult['hits'] = [];

      if (q) {
        for (const node of ws.nodes.values()) {
          if (
            node.title.toLowerCase().includes(q) ||
            node.nodeId.toLowerCase().includes(q) ||
            (node.subtitle ?? '').toLowerCase().includes(q)
          ) {
            hits.push({
              entityType: 'node',
              entityId: node.nodeId,
              domainId: node.domainId,
              title: node.title,
              snippet: node.subtitle || node.nodeId,
              position: { x: node.x, y: node.y },
            });
          }
        }
        for (const fact of ws.facts.values()) {
          if (
            fact.title.toLowerCase().includes(q) ||
            fact.factId.toLowerCase().includes(q) ||
            (fact.anchor ?? '').toLowerCase().includes(q)
          ) {
            hits.push({
              entityType: 'fact',
              entityId: fact.factId,
              domainId: `dom.${ws.summary.namespace}`,
              title: fact.title,
              snippet: fact.anchor || fact.factId,
            });
          }
        }
      }

      return {
        hits: hits.slice(0, limit),
        elapsedMs: Math.max(0.2, Number((performance.now() - start).toFixed(2))),
      };
    },

    async mapMutateNode(input: MapMutateNodeInput): Promise<MapMutateNodeResult> {
      const ws = ctx.requireWorkspace(input.packDir);
      const existing = ws.nodes.get(input.nodeId);
      if (!existing) throw new Error(`节点 ${input.nodeId} 不存在`);

      const now = new Date().toISOString();
      const lockedSet = new Set(existing.lockedFields);
      for (const field of input.lockFields ?? []) lockedSet.add(field);

      const next: MapNodeView = {
        ...existing,
        title: input.patch.title ?? existing.title,
        subtitle: input.patch.subtitle ?? existing.subtitle,
        domainId: input.patch.domainId ?? existing.domainId,
        excluded: input.patch.excluded ?? existing.excluded,
        x: input.patch.position?.x ?? existing.x,
        y: input.patch.position?.y ?? existing.y,
        lockedFields: Array.from(lockedSet),
        updatedAt: now,
      };

      if (input.patch.missing !== undefined) {
        next.missing = input.patch.missing;
        next.missingCount = input.patch.missing.filter((m) => !m.passed).length;
      }

      if (input.patch.excluded === true) {
        next.lightState = 'dark';
      } else if (input.markReviewed) {
        next.reviewStatus = 'reviewed';
        next.missing = next.missing.filter((m) => m.code !== 'UNREVIEWED_CHANGES');
        next.missingCount = next.missing.filter((m) => !m.passed).length;
        next.lightState = next.missingCount === 0 ? 'lit' : 'warm';
      } else if (input.patch.lightState) {
        next.lightState = input.patch.lightState;
      } else if (
        (input.patch.title !== undefined || input.patch.subtitle !== undefined) &&
        (existing.lightState === 'lit' || existing.lightState === 'released')
      ) {
        next.reviewStatus = 'unreviewed';
        next.lightState = 'warm';
        if (!next.missing.some((m) => m.code === 'UNREVIEWED_CHANGES')) {
          next.missing = [
            ...next.missing,
            {
              code: 'UNREVIEWED_CHANGES',
              passed: false,
              label: '人工复核签字确认',
              detail: '节点已被修改，需重新确认复核',
              jumpSection: 'review',
            },
          ];
        }
        next.missingCount = next.missing.filter((m) => !m.passed).length;
      }

      ws.nodes.set(input.nodeId, next);
      recomputeStats(ws);

      const domainL2 = Array.from(ws.nodes.values()).filter(
        (n) => n.level === 2 && n.domainId === next.domainId && !n.excluded,
      );
      const domainStats: DomainProgressSummary = {
        domainId: next.domainId,
        litCount: domainL2.filter((n) => n.lightState === 'lit' || n.lightState === 'released')
          .length,
        totalCount: domainL2.length,
      };
      return { node: { ...next }, domainStats };
    },

    async mapRunDomainLayout(input: {
      packDir: string;
      domainId?: string;
    }): Promise<{ updated: number }> {
      const ws = ctx.requireWorkspace(input.packDir);
      let idx = 0;
      for (const node of ws.nodes.values()) {
        if (node.level !== 2) continue;
        if (input.domainId && node.domainId !== input.domainId) continue;
        node.x = 120 + (idx % 4) * 300;
        node.y = 120 + Math.floor(idx / 4) * 168;
        idx += 1;
      }
      return { updated: idx };
    },
  };
}
