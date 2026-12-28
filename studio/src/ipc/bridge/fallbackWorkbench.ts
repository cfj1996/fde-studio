/**
 * In-memory fallback for IDE workbench IPC commands:
 * mapListProblems, mapBatchMarkReviewed, mapListChildren, openInEditor.
 */

import type {
  LightState,
  MapListProblemsInput,
  MapNodeView,
  OpenInEditorInput,
  OpenInEditorResult,
  OutlineChildItem,
  ProblemNodeItem,
  ProblemsPageResult,
} from '../../types/workbench';
import { recomputeStats, type InMemoryStoreContext } from './fallbackState';

function isUnreviewedOnly(node: MapNodeView): boolean {
  const failing = node.missing.filter((m) => !m.passed);
  return failing.length === 1 && failing[0].code === 'UNREVIEWED_CHANGES';
}

function problemIssuesOf(node: MapNodeView) {
  return node.missing
    .filter((m) => !m.passed)
    .map((m) => ({ code: m.code, message: m.detail || m.label }));
}

export function createWorkbenchFallback(ctx: InMemoryStoreContext) {
  return {
    async mapListProblems(input: MapListProblemsInput): Promise<ProblemsPageResult> {
      const ws = ctx.requireWorkspace(input.packDir);
      const allNodes = Array.from(ws.nodes.values());
      const l2ProblemNodes = allNodes
        .filter((n) => n.level === 2 && !n.excluded && n.missing.some((m) => !m.passed))
        .sort((a, b) => a.domainId.localeCompare(b.domainId) || a.nodeId.localeCompare(b.nodeId));

      let configMissingNodes = 0;
      let unreviewedOnlyNodes = 0;
      const byCode: Record<string, number> = {};
      for (const n of l2ProblemNodes) {
        if (isUnreviewedOnly(n)) unreviewedOnlyNodes += 1;
        else configMissingNodes += 1;
        for (const m of n.missing) {
          if (!m.passed) byCode[m.code] = (byCode[m.code] ?? 0) + 1;
        }
      }

      const filtered = l2ProblemNodes.filter((n) => {
        if (input.tab === 'unreviewed_only' && !isUnreviewedOnly(n)) return false;
        if (input.tab === 'config_missing' && isUnreviewedOnly(n)) return false;
        if (input.domainId && n.domainId !== input.domainId) return false;
        if (input.code && !n.missing.some((m) => !m.passed && m.code === input.code)) return false;
        if (input.cursor) {
          const [cd, cn] = input.cursor.split('\0');
          if (n.domainId < cd || (n.domainId === cd && n.nodeId <= cn)) return false;
        }
        return true;
      });

      const limit = Math.max(1, Math.min(500, input.limit ?? 200));
      const hasMore = filtered.length > limit;
      const slice = filtered.slice(0, limit);

      const items: ProblemNodeItem[] = slice.map((n) => {
        const domTitle = ws.nodes.get(n.domainId)?.title ?? n.domainId;
        const breadcrumb = [domTitle];
        if (n.parentId && n.parentId !== n.domainId) {
          breadcrumb.push(ws.nodes.get(n.parentId)?.title ?? n.parentId);
        }
        return {
          nodeId: n.nodeId,
          nodeTitle: n.title,
          domainId: n.domainId,
          breadcrumb,
          issues: problemIssuesOf(n),
        };
      });

      const nextCursor =
        hasMore && items.length > 0
          ? `${items[items.length - 1].domainId}\0${items[items.length - 1].nodeId}`
          : undefined;

      const pendingProposals = Array.from(ws.proposals.values()).filter(
        (p) => p.status === 'pending',
      ).length;
      const unmappedFacts = Array.from(ws.facts.values()).filter(
        (f) => f.mappedCount === 0 && !f.ignored,
      ).length;
      const unreleasedLitCount = allNodes.filter(
        (n) => n.level === 2 && !n.excluded && n.lightState === 'lit' && !n.lastReleasedVersion,
      ).length;

      return {
        items,
        nextCursor,
        totals: {
          configMissingNodes,
          unreviewedOnlyNodes,
          pendingProposals,
          unmappedFacts,
          unreleasedLitCount,
          byCode,
        },
      };
    },

    async mapGetNode(packDir: string, nodeId: string): Promise<MapNodeView | null> {
      const ws = ctx.requireWorkspace(packDir);
      return ws.nodes.get(nodeId) ?? null;
    },

    async mapBatchMarkReviewed(input: {
      packDir: string;
      nodeIds: string[];
    }): Promise<{ updatedCount: number }> {
      const ws = ctx.requireWorkspace(input.packDir);
      let updatedCount = 0;
      for (const nid of input.nodeIds) {
        const node = ws.nodes.get(nid);
        if (!node || node.level !== 2 || node.excluded) continue;
        const remaining = node.missing.filter((m) => m.code !== 'UNREVIEWED_CHANGES');
        const nextMissingCount = remaining.filter((m) => !m.passed).length;
        ws.nodes.set(nid, {
          ...node,
          reviewStatus: 'reviewed',
          missing: remaining,
          missingCount: nextMissingCount,
          lightState:
            nextMissingCount === 0
              ? node.lightState === 'released'
                ? 'released'
                : 'lit'
              : 'warm',
        });
        updatedCount += 1;
      }
      recomputeStats(ws);
      return { updatedCount };
    },

    async mapListChildren(input: {
      packDir: string;
      parentId: string | null;
      stateFilter?: LightState[];
    }): Promise<{ items: OutlineChildItem[] }> {
      const ws = ctx.requireWorkspace(input.packDir);
      const allNodes = Array.from(ws.nodes.values());
      const allowed = input.stateFilter?.length ? new Set(input.stateFilter) : null;

      const children = allNodes
        .filter((n) => {
          if (input.parentId === null) return n.level === 0;
          return n.parentId === input.parentId;
        })
        .filter((n) => !allowed || n.level < 2 || allowed.has(n.lightState))
        .sort((a, b) => a.title.localeCompare(b.title));

      const items: OutlineChildItem[] = children.map((node) => {
        let problemCount = 0;
        let childCount = 0;
        if (node.level === 0) {
          problemCount = allNodes.filter(
            (x) => x.level === 2 && !x.excluded && x.domainId === node.domainId && x.missingCount > 0,
          ).length;
          childCount = allNodes.filter((x) => x.parentId === node.nodeId).length;
        } else if (node.level === 1) {
          problemCount = allNodes.filter(
            (x) => x.level === 2 && !x.excluded && x.parentId === node.nodeId && x.missingCount > 0,
          ).length;
          childCount = allNodes.filter((x) => x.parentId === node.nodeId).length;
        } else {
          problemCount = node.missingCount;
          childCount = 0;
        }
        return {
          nodeId: node.nodeId,
          level: node.level,
          title: node.title,
          lightState: node.lightState,
          problemCount,
          childCount,
        };
      });

      return { items };
    },

    async openInEditor(input: OpenInEditorInput): Promise<OpenInEditorResult> {
      const normalized = input.filePath.replace(/\\/g, '/').trim();
      if (!normalized || normalized.includes('..') || normalized.startsWith('/')) {
        throw new Error(`Invalid or unsafe file path: ${input.filePath}`);
      }
      const resolvedPath = input.line ? `${normalized}:${input.line}` : normalized;
      return {
        opened: false,
        resolvedPath,
        fallback: 'copied_to_clipboard',
      };
    },
  };
}
