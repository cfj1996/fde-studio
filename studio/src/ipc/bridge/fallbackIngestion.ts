/**
 * In-memory multimodal source ingestion, MCP probe, and unmapped facts fallback
 * (contracts/tauri-ipc.md §3).
 */

import type {
  IngestionProgressEvent,
  LocalPathInspection,
  McpProbeInput,
  McpProbeResult,
  SourceFactView,
  SourceKind,
  SourceRecord,
  UnmappedFactsPage,
} from '../../types/workbench';
import { recomputeStats, type InMemoryStoreContext } from './fallbackState';

const FACT_TYPE_BY_SOURCE_KIND: Record<SourceKind, SourceFactView['factType']> = {
  openapi: 'endpoint',
  mcp_dev: 'mcp_tool',
  code_repo: 'rpc_method',
  doc_file: 'rule_chunk',
  image: 'visual_flow',
  pack_kb: 'rule_chunk',
  global_kb_ref: 'rule_chunk',
};

export function createIngestionFallback(ctx: InMemoryStoreContext) {
  return {
    async sourceAddAndIndex(input: {
      packDir: string;
      kind: SourceKind;
      name: string;
      locator: string;
      options?: Record<string, unknown>;
    }): Promise<{ source: SourceRecord; jobId: string }> {
      const ws = ctx.requireWorkspace(input.packDir);
      const now = new Date().toISOString();
      const sourceId = `src_${Date.now()}_${ws.sources.size + 1}`;
      const jobId = `job_${sourceId}`;
      const sanitizedLocator = input.locator.replace(/^https?:\/\/[^/]+/, '');

      const fact1: SourceFactView = {
        factId: `${input.kind}:${sourceId}:1`,
        sourceId,
        factType: FACT_TYPE_BY_SOURCE_KIND[input.kind],
        title: `${input.name} · 核心事实 #1`,
        anchor: sanitizedLocator || input.locator,
        digest: `sha256:${sourceId}:1`,
        payload: { path: sanitizedLocator || '/api/v1/resource', sourceKind: input.kind },
        mappedCount: 0,
        ignored: false,
      };
      const fact2: SourceFactView = {
        factId: `${input.kind}:${sourceId}:2`,
        sourceId,
        factType: FACT_TYPE_BY_SOURCE_KIND[input.kind],
        title: `${input.name} · 补充事实 #2`,
        anchor: `${sanitizedLocator || input.locator}#L42`,
        digest: `sha256:${sourceId}:2`,
        payload: { path: `${sanitizedLocator || '/api/v1/resource'}/detail`, sourceKind: input.kind },
        mappedCount: 0,
        ignored: false,
      };
      ws.facts.set(fact1.factId, fact1);
      ws.facts.set(fact2.factId, fact2);

      const source: SourceRecord = {
        sourceId,
        kind: input.kind,
        name: input.name,
        locator: input.locator,
        digest: `sha256:${sourceId}`,
        status: 'ready',
        factCount: 2,
        lastSyncedAt: now,
        activeJobId: jobId,
      };
      ws.sources.set(sourceId, source);

      const jobEvt: IngestionProgressEvent = {
        jobId,
        sourceId,
        status: 'completed',
        processed: 2,
        total: 2,
        currentItem: fact2.title,
      };
      ws.jobs.set(jobId, jobEvt);
      ctx.emitProgress(jobEvt);
      recomputeStats(ws);
      return { source: { ...source }, jobId };
    },

    async sourcePickLocalPaths(mode: 'folder' | 'files'): Promise<{ paths: string[] }> {
      return {
        paths: mode === 'folder' ? ['./sample-order-service'] : ['./specs/order-openapi.yaml'],
      };
    },

    async sourceInspectLocalPaths(paths: string[]): Promise<{ items: LocalPathInspection[] }> {
      const items: LocalPathInspection[] = paths
        .map((raw) => raw.trim())
        .filter(Boolean)
        .map((p) => {
          const clean = p.replace(/\/+$/, '');
          const name = clean.split(/[\\/]/).filter(Boolean).pop() || clean;
          const lower = name.toLowerCase();
          const hasExt = /\.[a-z0-9]+$/i.test(name);
          if (!hasExt || p.endsWith('/') || p.endsWith('\\')) {
            return {
              path: p,
              name,
              isDir: true,
              detectedKind: 'code_repo' as SourceKind,
              summary: '本地文件夹（自动扫描代码、接口与文档）',
            };
          }
          if (
            (lower.endsWith('.yaml') || lower.endsWith('.yml') || lower.endsWith('.json')) &&
            (lower.includes('openapi') || lower.includes('swagger') || lower.includes('api'))
          ) {
            return {
              path: p,
              name,
              isDir: false,
              detectedKind: 'openapi' as SourceKind,
              summary: 'OpenAPI / Swagger 接口契约',
            };
          }
          if (/\.(png|jpe?g|webp|svg)$/i.test(lower)) {
            return {
              path: p,
              name,
              isDir: false,
              detectedKind: 'image' as SourceKind,
              summary: '原型 / 架构图片资源',
            };
          }
          return {
            path: p,
            name,
            isDir: false,
            detectedKind: 'doc_file' as SourceKind,
            summary: '业务文档资源',
          };
        });
      return { items };
    },

    async sourceProbeMcp(input: McpProbeInput): Promise<McpProbeResult> {
      if (input.transport === 'http' && !input.endpoint?.trim()) {
        return { ok: false, toolsCount: 0, resourcesCount: 0, tools: [], error: '请填写 MCP HTTP Endpoint URL' };
      }
      if (input.transport === 'stdio' && !input.command?.trim()) {
        return { ok: false, toolsCount: 0, resourcesCount: 0, tools: [], error: '请填写 MCP Stdio 启动命令' };
      }
      return {
        ok: true,
        serverName:
          input.transport === 'http'
            ? input.endpoint?.replace(/^https?:\/\//, '').split('/')[0] || 'mcp-http-server'
            : `${input.command} ${(input.args ?? []).join(' ')}`.trim(),
        toolsCount: 2,
        resourcesCount: 1,
        tools: [
          { name: 'query_order_status', description: '查询订单状态与履约信息' },
          { name: 'list_refund_rules', description: '读取售后退款规则资源' },
        ],
      };
    },

    async sourceRemove(packDir: string, sourceId: string): Promise<{ removed: boolean }> {
      const ws = ctx.requireWorkspace(packDir);
      const existed = ws.sources.delete(sourceId);
      if (existed) {
        for (const [factId, fact] of ws.facts.entries()) {
          if (fact.sourceId === sourceId) ws.facts.delete(factId);
        }
        recomputeStats(ws);
      }
      return { removed: existed };
    },

    async sourceControlJob(input: {
      packDir: string;
      jobId: string;
      action: 'pause' | 'resume' | 'cancel';
    }): Promise<{ jobId: string; status: string }> {
      const ws = ctx.requireWorkspace(input.packDir);
      const job = ws.jobs.get(input.jobId);
      const statusMap = { pause: 'paused', resume: 'running', cancel: 'cancelled' } as const;
      const nextStatus = statusMap[input.action];
      if (job) {
        job.status = nextStatus;
        ctx.emitProgress({ ...job });
        const src = ws.sources.get(job.sourceId);
        if (src) {
          src.status = nextStatus === 'paused' ? 'paused' : nextStatus === 'running' ? 'indexing' : 'ready';
        }
      }
      return { jobId: input.jobId, status: nextStatus };
    },

    async sourceListUnmappedFacts(input: {
      packDir: string;
      sourceId?: string;
      query?: string;
      page: number;
      pageSize: number;
    }): Promise<UnmappedFactsPage> {
      const ws = ctx.requireWorkspace(input.packDir);
      const q = (input.query ?? '').trim().toLowerCase();
      const filtered = Array.from(ws.facts.values()).filter((f) => {
        if (f.mappedCount > 0 || f.ignored) return false;
        if (input.sourceId && f.sourceId !== input.sourceId) return false;
        if (q && !f.title.toLowerCase().includes(q) && !f.factId.toLowerCase().includes(q)) return false;
        return true;
      });
      const start = Math.max(0, (input.page - 1) * input.pageSize);
      return { items: filtered.slice(start, start + input.pageSize), total: filtered.length };
    },

    async listSources(packDir: string): Promise<SourceRecord[]> {
      const ws = ctx.requireWorkspace(packDir);
      return Array.from(ws.sources.values());
    },

    subscribeIngestionProgress(handler: (evt: IngestionProgressEvent) => void): () => void {
      ctx.listeners.add(handler);
      return () => {
        ctx.listeners.delete(handler);
      };
    },
  };
}
