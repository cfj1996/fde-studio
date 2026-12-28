/**
 * In-memory map initialization & 3-Way Diff proposal resolution fallback
 * (contracts/tauri-ipc.md §3).
 */

import type {
  ChangeProposalView,
  GenerateOrDiffResult,
  MapNodeView,
  ProposalResolutionAction,
} from '../../types/workbench';
import { recomputeStats, type InMemoryStoreContext } from './fallbackState';

export function createDiffFallback(ctx: InMemoryStoreContext) {
  return {
    async mapGenerateOrDiff(input: {
      packDir: string;
      sourceIds?: string[];
      mode: 'initialize' | 'incremental_diff';
      aiMode: 'deterministic_only' | 'ai_assisted';
    }): Promise<GenerateOrDiffResult> {
      const ws = ctx.requireWorkspace(input.packDir);
      const now = new Date().toISOString();
      const domainId = `dom.${ws.summary.namespace}`;
      const moduleId = `mod.${ws.summary.namespace}.core`;

      if (input.mode === 'initialize') {
        if (!ws.nodes.has(domainId)) {
          ws.nodes.set(domainId, {
            nodeId: domainId,
            parentId: null,
            level: 0,
            domainId,
            title: `${ws.summary.name} 业务域`,
            subtitle: '资料初始化生成',
            lightState: 'warm',
            excluded: false,
            origin: input.aiMode === 'ai_assisted' ? 'ai_draft' : 'extracted',
            reviewStatus: 'unreviewed',
            lockedFields: [],
            missing: [],
            missingCount: 0,
            factCount: ws.facts.size,
            litChildCount: 0,
            totalChildCount: 0,
            x: 40,
            y: 40,
            w: 960,
            h: 480,
            updatedAt: now,
          });
        }
        if (!ws.nodes.has(moduleId)) {
          ws.nodes.set(moduleId, {
            nodeId: moduleId,
            parentId: domainId,
            level: 1,
            domainId,
            title: '自动聚类模块',
            subtitle: input.aiMode === 'deterministic_only' ? '离线确定性建图' : '智能归并草稿',
            lightState: 'warm',
            excluded: false,
            origin: input.aiMode === 'ai_assisted' ? 'ai_draft' : 'extracted',
            reviewStatus: 'unreviewed',
            lockedFields: [],
            missing: [],
            missingCount: 0,
            factCount: ws.facts.size,
            litChildCount: 0,
            totalChildCount: 0,
            x: 80,
            y: 80,
            w: 880,
            h: 380,
            updatedAt: now,
          });
        }

        let created = 0;
        const unmapped = Array.from(ws.facts.values()).filter((f) => f.mappedCount === 0 && !f.ignored);
        for (const fact of unmapped.slice(0, Math.max(1, unmapped.length - 1))) {
          const capId = `${ws.summary.namespace}.cap_${created + 1}`;
          if (ws.nodes.has(capId)) continue;
          ws.nodes.set(capId, {
            nodeId: capId,
            parentId: moduleId,
            level: 2,
            domainId,
            title: fact.title,
            subtitle: fact.anchor ?? '',
            lightState: 'warm',
            excluded: false,
            origin: input.aiMode === 'ai_assisted' ? 'ai_draft' : 'extracted',
            reviewStatus: 'unreviewed',
            lockedFields: [],
            missing: [
              {
                code: 'MISSING_PERMISSIONS',
                passed: false,
                label: '权限声明完备',
                detail: '缺少 required_permissions.keys',
                jumpSection: 'permissions',
              },
              {
                code: 'UNREVIEWED_CHANGES',
                passed: false,
                label: '人工复核签字确认',
                detail: '初始生成节点需人工复核',
                jumpSection: 'review',
              },
            ],
            missingCount: 2,
            factCount: 1,
            litChildCount: 0,
            totalChildCount: 0,
            x: 120 + (created % 3) * 300,
            y: 120 + Math.floor(created / 3) * 168,
            w: 240,
            h: 112,
            updatedAt: now,
          });
          ws.pack.capabilities[capId] = {
            id: capId,
            name: fact.title,
            domain: domainId,
            description: fact.anchor ?? '',
          };
          fact.mappedCount = 1;
          created += 1;
        }
        recomputeStats(ws);
        return {
          createdNodes: created,
          proposalSummary: { added: 0, modified: 0, removed: 0, conflict: 0 },
        };
      }

      const firstNode = Array.from(ws.nodes.values()).find((n) => n.level === 2);
      let conflict = 0;
      let added = 0;
      if (firstNode && firstNode.lockedFields.includes('title')) {
        const pid = `prop_conflict_${Date.now()}`;
        ws.proposals.set(pid, {
          proposalId: pid,
          sourceId: input.sourceIds?.[0] ?? Array.from(ws.sources.keys())[0] ?? 'src_sync',
          domainId: firstNode.domainId,
          kind: 'conflict',
          targetType: 'node',
          targetId: firstNode.nodeId,
          fieldPath: 'title',
          summary: `节点「${firstNode.title}」的已锁定标题与新资料冲突`,
          beforeValue: firstNode.title,
          proposedValue: `${firstNode.title}（新资料建议版）`,
          manualLocked: true,
          status: 'pending',
          createdAt: now,
        });
        conflict += 1;
      } else {
        const pid = `prop_add_${Date.now()}`;
        ws.proposals.set(pid, {
          proposalId: pid,
          sourceId: input.sourceIds?.[0] ?? Array.from(ws.sources.keys())[0] ?? 'src_sync',
          domainId,
          kind: 'added',
          targetType: 'node',
          targetId: `${ws.summary.namespace}.incremental_cap`,
          summary: '增量扫描发现新接口能力建议合入',
          proposedValue: { title: '增量发现新能力' },
          manualLocked: false,
          status: 'pending',
          createdAt: now,
        });
        added += 1;
      }
      recomputeStats(ws);
      return { createdNodes: 0, proposalSummary: { added, modified: 0, removed: 0, conflict } };
    },

    async proposalsList(input: {
      packDir: string;
      domainId?: string;
      kind?: string;
      status?: 'pending' | 'accepted' | 'rejected';
      page: number;
      pageSize: number;
    }): Promise<{ items: ChangeProposalView[]; total: number }> {
      const ws = ctx.requireWorkspace(input.packDir);
      const filtered = Array.from(ws.proposals.values()).filter((p) => {
        if (input.domainId && p.domainId !== input.domainId) return false;
        if (input.kind && p.kind !== input.kind) return false;
        if (input.status && p.status !== input.status) return false;
        return true;
      });
      const start = Math.max(0, (input.page - 1) * input.pageSize);
      return { items: filtered.slice(start, start + input.pageSize), total: filtered.length };
    },

    async mapAddFactToMap(packDir: string, factId: string): Promise<MapNodeView> {
      const ws = ctx.requireWorkspace(packDir);
      const fact = ws.facts.get(factId);
      if (!fact) throw new Error(`Fact '${factId}' not found in source_facts`);
      const now = new Date().toISOString();
      const domainId = `dom.${ws.summary.namespace}`;
      const moduleId = `mod.${ws.summary.namespace}.core`;
      if (!ws.nodes.has(domainId)) {
        ws.nodes.set(domainId, {
          nodeId: domainId,
          parentId: null,
          level: 0,
          domainId,
          title: `${ws.summary.name} 业务域`,
          subtitle: '业务能力域',
          lightState: 'warm',
          excluded: false,
          origin: 'extracted',
          reviewStatus: 'unreviewed',
          lockedFields: [],
          missing: [],
          missingCount: 0,
          factCount: 0,
          litChildCount: 0,
          totalChildCount: 0,
          x: 40,
          y: 40,
          w: 960,
          h: 480,
          updatedAt: now,
        });
      }
      if (!ws.nodes.has(moduleId)) {
        ws.nodes.set(moduleId, {
          nodeId: moduleId,
          parentId: domainId,
          level: 1,
          domainId,
          title: '核心模块',
          subtitle: '',
          lightState: 'warm',
          excluded: false,
          origin: 'extracted',
          reviewStatus: 'unreviewed',
          lockedFields: [],
          missing: [],
          missingCount: 0,
          factCount: 0,
          litChildCount: 0,
          totalChildCount: 0,
          x: 80,
          y: 80,
          w: 880,
          h: 380,
          updatedAt: now,
        });
      }
      const capId = `${ws.summary.namespace}.fact_${ws.nodes.size + 1}`;
      const node: MapNodeView = {
        nodeId: capId,
        parentId: moduleId,
        level: 2,
        domainId,
        title: fact.title,
        subtitle: fact.anchor ?? '',
        lightState: 'warm',
        excluded: false,
        origin: 'extracted',
        reviewStatus: 'unreviewed',
        lockedFields: [],
        missing: [
          {
            code: 'MISSING_PERMISSIONS',
            passed: false,
            label: '权限声明完备',
            detail: '缺少 required_permissions.keys',
            jumpSection: 'permissions',
          },
          {
            code: 'UNREVIEWED_CHANGES',
            passed: false,
            label: '人工复核签字确认',
            detail: '新增节点需人工复核',
            jumpSection: 'review',
          },
        ],
        missingCount: 2,
        factCount: 1,
        litChildCount: 0,
        totalChildCount: 0,
        x: 120,
        y: 120,
        w: 264,
        h: 116,
        updatedAt: now,
      };
      ws.nodes.set(capId, node);
      fact.mappedCount = Math.max(1, fact.mappedCount + 1);
      recomputeStats(ws);
      return node;
    },

    async proposalsResolve(input: {
      packDir: string;
      decisions: Array<{ proposalId: string; action: ProposalResolutionAction }>;
    }): Promise<{ resolved: number }> {
      const ws = ctx.requireWorkspace(input.packDir);
      let resolved = 0;
      for (const dec of input.decisions) {
        const prop = ws.proposals.get(dec.proposalId);
        if (!prop) continue;
        if (dec.action === 'accept') {
          prop.status = 'accepted';
          const targetNode = ws.nodes.get(prop.targetId);
          if (targetNode && prop.fieldPath === 'title' && typeof prop.proposedValue === 'string') {
            targetNode.title = prop.proposedValue;
          }
        } else if (dec.action === 'reject' || dec.action === 'keep_manual') {
          prop.status = 'rejected';
        } else if (dec.action === 'move_unmapped') {
          prop.status = 'accepted';
          const fid = `fact_from_${prop.proposalId}`;
          ws.facts.set(fid, {
            factId: fid,
            sourceId: prop.sourceId,
            factType: 'endpoint',
            title: prop.summary,
            anchor: prop.targetId,
            digest: `sha256:${fid}`,
            payload: { proposalId: prop.proposalId },
            mappedCount: 0,
            ignored: false,
          });
        }
        resolved += 1;
      }
      recomputeStats(ws);
      return { resolved };
    },
  };
}
