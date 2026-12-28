/**
 * In-memory fallback for intent-driven AI map planning, preview apply,
 * 3-hop code call chain inspection, and direct manual node creation.
 */

import type {
  ApplyPlanResult,
  MapNodeView,
  MapPlanPreview,
  MapPlanRequest,
  NodeCallChainResponse,
  PlannedCapabilityDraft,
  PlannedDomainSummary,
  PlannedEdgeDraft,
} from '../../types/workbench';
import { recomputeStats, type InMemoryStoreContext } from './fallbackState';

function slugify(raw: string): string {
  const cleaned = raw
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '');
  return cleaned || 'item';
}

export function createAiPlanFallback(ctx: InMemoryStoreContext) {
  return {
    async mapPlanWithAi(request: MapPlanRequest): Promise<MapPlanPreview> {
      const ws = ctx.requireWorkspace(request.packDir);
      const sourceFilter = request.sourceIds?.length ? new Set(request.sourceIds) : null;
      const facts = Array.from(ws.facts.values()).filter(
        (f) => !f.ignored && (!sourceFilter || sourceFilter.has(f.sourceId)),
      );
      const ns = ws.summary.namespace || 'pack';
      const existingL2 = Array.from(ws.nodes.values()).filter((n) => n.level === 2).length;
      const warnings: string[] = [];

      if (facts.length === 0) {
        warnings.push('当前项目尚未抽取到任何资料事实，请先导入代码、API 文档或 MCP。');
      }

      const capabilities: PlannedCapabilityDraft[] = [];
      const domainCounts = new Map<string, number>();
      const queryByDom = new Map<string, string>();
      const saveNodes: Array<{ dom: string; id: string }> = [];

      facts.forEach((f, idx) => {
        const pathVal = typeof f.payload?.path === 'string' ? f.payload.path : '';
        const seg = pathVal
          .split('/')
          .find((s) => s && !s.startsWith('{') && !['api', 'v1', 'v2'].includes(s.toLowerCase()));
        const domSlug = seg ? slugify(seg) : f.factType === 'rule_chunk' ? 'rules' : ns;
        const domainId = `dom.${domSlug}`;
        const method = typeof f.payload?.method === 'string' ? f.payload.method.toUpperCase() : '';
        const role =
          f.factType === 'rule_chunk'
            ? 'rule'
            : ['POST', 'PUT', 'PATCH', 'DELETE'].includes(method) || f.payload?.kind === 'mutation'
              ? 'save'
              : 'query';
        const nodeId = `${ns}.${domSlug}.${slugify(f.title)}_${idx + 1}`;
        domainCounts.set(domainId, (domainCounts.get(domainId) ?? 0) + 1);
        if (role === 'query' && !queryByDom.has(domainId)) queryByDom.set(domainId, nodeId);
        if (role === 'save') saveNodes.push({ dom: domainId, id: nodeId });
        capabilities.push({
          nodeId,
          domainId,
          moduleId: `mod.${domSlug}.core`,
          title: f.title,
          subtitle: request.userIntent ? `意图匹配 · ${f.anchor ?? f.factId}` : f.anchor ?? null,
          factIds: [f.factId],
          role,
          readbackFactId: null,
          guardrailHints: [],
        });
      });

      const edges: PlannedEdgeDraft[] = [];
      for (const s of saveNodes) {
        const q = queryByDom.get(s.dom);
        if (q && q !== s.id) {
          edges.push({
            fromNodeId: q,
            toNodeId: s.id,
            title: '前置查询 → 业务变更',
            reason: '同业务域读写能力自动关联',
          });
        }
      }

      const domains: PlannedDomainSummary[] = Array.from(domainCounts.entries()).map(
        ([domainId, capabilityCount]) => ({
          domainId,
          title: domainId.replace(/^dom\./, ''),
          capabilityCount,
        }),
      );

      return {
        modeUsed: request.llm.mode,
        thinkingLevel: request.llm.thinkingLevel || 'medium',
        userIntent: request.userIntent,
        matchedFactsCount: facts.length,
        graphSymbolsCount: facts.length * 3,
        alignedRoutesCount: facts.filter((f) => f.factType === 'endpoint').length,
        verifiedEdgesCount: 0,
        rejectedEdgesCount: 0,
        isExistingMap: existingL2 > 0,
        domains,
        capabilities,
        edges,
        warnings,
      };
    },

    async mapApplyPlanPreview(
      packDir: string,
      preview: MapPlanPreview,
    ): Promise<ApplyPlanResult> {
      const ws = ctx.requireWorkspace(packDir);
      const now = new Date().toISOString();
      let createdNodes = 0;
      let proposalsCreated = 0;

      preview.capabilities.forEach((cap, idx) => {
        const existing = ws.nodes.get(cap.nodeId);
        if (existing && existing.lockedFields.length > 0) {
          proposalsCreated += 1;
          return;
        }
        if (!ws.nodes.has(cap.domainId)) {
          ws.nodes.set(cap.domainId, {
            nodeId: cap.domainId,
            parentId: null,
            level: 0,
            domainId: cap.domainId,
            title: cap.domainId.replace(/^dom\./, ''),
            subtitle: '业务能力域',
            lightState: 'warm',
            excluded: false,
            origin: 'ai_draft',
            reviewStatus: 'unreviewed',
            lockedFields: [],
            missing: [],
            missingCount: 0,
            factCount: cap.factIds.length,
            litChildCount: 0,
            totalChildCount: 1,
            x: 40,
            y: 40,
            w: 1100,
            h: 640,
            updatedAt: now,
          });
        }
        ws.nodes.set(cap.nodeId, {
          nodeId: cap.nodeId,
          parentId: cap.moduleId,
          level: 2,
          domainId: cap.domainId,
          title: cap.title,
          subtitle: cap.subtitle ?? undefined,
          lightState: 'warm',
          excluded: false,
          origin: preview.modeUsed === 'deterministic_only' ? 'extracted' : 'ai_draft',
          reviewStatus: 'unreviewed',
          lockedFields: [],
          missing: [
            {
              code: 'UNREVIEWED_CHANGES',
              passed: false,
              label: '人工复核签字确认',
              detail: 'AI 规划节点尚未完成人工复核',
              jumpSection: 'review',
            },
          ],
          missingCount: 1,
          factCount: cap.factIds.length,
          litChildCount: 0,
          totalChildCount: 0,
          x: 120 + (idx % 4) * 300,
          y: 120 + Math.floor(idx / 4) * 168,
          w: 240,
          h: 104,
          updatedAt: now,
        });
        createdNodes += 1;
      });

      let createdEdges = 0;
      preview.edges.forEach((e, idx) => {
        if (ws.nodes.has(e.fromNodeId) && ws.nodes.has(e.toNodeId)) {
          ws.edges.push({
            edgeId: `edge_plan_${idx + 1}`,
            sourceNodeId: e.fromNodeId,
            targetNodeId: e.toNodeId,
            edgeKind: 'handoff',
            level: 2,
            weight: 1,
            label: e.title,
          });
          createdEdges += 1;
        }
      });

      recomputeStats(ws);
      return {
        createdNodes,
        createdEdges,
        proposalsCreated,
        appliedMode: preview.isExistingMap ? 'merge_with_lock_protection' : 'initialize',
      };
    },

    async codeGraphGetCallChain(
      packDir: string,
      nodeId: string,
    ): Promise<NodeCallChainResponse> {
      ctx.requireWorkspace(packDir);
      return {
        nodeId,
        entrySymbols: [],
        chain: [],
        totalSymbolsInGraph: 0,
        lowConfidenceCount: 0,
      };
    },

    async mapCreateManualNode(
      packDir: string,
      title: string,
      domainSlug?: string,
    ): Promise<MapNodeView> {
      const ws = ctx.requireWorkspace(packDir);
      const ns = ws.summary.namespace || 'pack';
      const dslug = slugify(domainSlug || ns);
      const domainId = `dom.${dslug}`;
      const modId = `mod.${dslug}.core`;
      const baseId = `${ns}.${dslug}.${slugify(title)}`;
      const nodeId = ws.nodes.has(baseId) ? `${baseId}_${Date.now().toString(36)}` : baseId;
      const now = new Date().toISOString();

      if (!ws.nodes.has(domainId)) {
        ws.nodes.set(domainId, {
          nodeId: domainId,
          parentId: null,
          level: 0,
          domainId,
          title: dslug,
          subtitle: '业务能力域',
          lightState: 'warm',
          excluded: false,
          origin: 'manual',
          reviewStatus: 'unreviewed',
          lockedFields: [],
          missing: [],
          missingCount: 0,
          factCount: 0,
          litChildCount: 0,
          totalChildCount: 1,
          x: 20,
          y: 20,
          w: 960,
          h: 560,
          updatedAt: now,
        });
      }

      const node: MapNodeView = {
        nodeId,
        parentId: modId,
        level: 2,
        domainId,
        title: title.trim() || '首个业务能力',
        subtitle: '手动创建的能力节点',
        lightState: 'warm',
        excluded: false,
        origin: 'manual',
        reviewStatus: 'unreviewed',
        lockedFields: ['title'],
        missing: [
          {
            code: 'UNREVIEWED_CHANGES',
            passed: false,
            label: '人工复核签字确认',
            detail: '手动创建节点尚未复核',
            jumpSection: 'review',
          },
        ],
        missingCount: 1,
        factCount: 0,
        litChildCount: 0,
        totalChildCount: 0,
        x: 80,
        y: 120,
        w: 240,
        h: 104,
        updatedAt: now,
      };
      ws.nodes.set(nodeId, node);
      recomputeStats(ws);
      return { ...node };
    },
  };
}
