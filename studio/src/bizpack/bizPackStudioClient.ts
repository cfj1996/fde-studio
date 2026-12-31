/**
 * BizPack v0.2 Studio Client:
 * Tauri `bizpack_*` IPC + optional Go `studioserver` `/studio/v2/*` HTTP + Demo fallback.
 */

import {
  buildDemoOAuthReport, buildDemoPackBuild, buildDemoRescanReport,
  buildDemoSimulateTurn, buildDemoTestRun, buildDemoValidateResponse,
  computeObjectValidation, createEmptyWorkspaceSnapshot,
  createKpMallProjectSummary, createKpMallWorkspaceSnapshot, KP_MALL_PACK_DIR,
} from './bizPackStudioDemo';
import type {
  BizOperationDraft, BizPackProjectSummary, BizPackStudioClient,
  BizPackWorkspaceSnapshot, BizRequestDraft, ConflictDecision, ConflictRecord,
  HubUploadResult, ImportDraftBundle, LocalEnvView, OAuthConformanceReport,
  PackBuildResponse, RescanReport, ScopeItem, SimulateTurnResponse,
  TestRunResponse, ValidateResponse,
} from './bizPackStudioTypes';

export type BizPackTauriInvoke = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

export interface BizPackClientOptions {
  studioServerUrl?: string;
  tauriInvoke?: BizPackTauriInvoke;
  fetchImpl?: typeof fetch;
}

const SENSITIVE_HEADERS = new Set(['authorization', 'cookie', 'x-c3-token', 'x-api-key', 'x-auth-token']);

async function resolveTauriInvoke(override?: BizPackTauriInvoke): Promise<BizPackTauriInvoke | null> {
  if (override) return override;
  if (typeof window === 'undefined' || !('__TAURI_INTERNALS__' in window)) return null;
  try {
    const mod = await import('@tauri-apps/api/core');
    return mod.invoke;
  } catch {
    return null;
  }
}

function makeImportedPair(prefix: string, method: BizRequestDraft['method'], path: string, title: string): [BizRequestDraft, BizOperationDraft] {
  const slug = path.replace(/[^a-z0-9]+/gi, '_').replace(/^_|_$/g, '') || `${prefix}_req`;
  const isWrite = method !== 'GET';
  const reqId = `${prefix}.${slug}`;
  return [
    { id: reqId, effect: isWrite ? 'write' : 'read', method, path, contentType: isWrite ? 'json' : undefined, evidence: [] },
    { id: `op.${slug}`, object: 'mall.product', role: isWrite ? 'action' : 'query', aspect: slug, title, whenToUse: title, permissionKeys: [], confirm: isWrite ? 'required' : 'none', commitMode: 'direct', commitCall: reqId, rules: [], evidence: [] },
  ];
}

function parseRoutesFallback(content: string): ScopeItem[] {
  const trimmed = content.trim();
  if (!trimmed) return [];
  try {
    const parsed = JSON.parse(trimmed) as Array<{ id?: string; name?: string; title?: string; path?: string }>;
    if (Array.isArray(parsed)) {
      return parsed.map((r, i) => ({ id: r.id || `route_${i + 1}`, menu: r.title || r.name || r.path || `菜单 ${i + 1}`, path: r.path || `/admin/menu-${i + 1}`, status: 'in_scope', phase: 1, objectIds: [] }));
    }
  } catch { /* fallback to regex */ }
  return [...trimmed.matchAll(/path['":\s]+['"]([^'"]+)['"]/g)].map((m, i) => ({
    id: `route_${i + 1}`, menu: m[1].replace(/^\/+/, '').replace(/\//g, ' / ') || `菜单 ${i + 1}`, path: m[1], status: 'in_scope', phase: 1, objectIds: [],
  }));
}

function parseOpenApiFallback(content: string): ImportDraftBundle {
  const requests: BizRequestDraft[] = [];
  const operations: BizOperationDraft[] = [];
  const warnings: string[] = [];
  try {
    const doc = JSON.parse(content) as { paths?: Record<string, Record<string, { operationId?: string; summary?: string }>> };
    for (const [path, methods] of Object.entries(doc.paths ?? {})) {
      for (const [rawMethod, spec] of Object.entries(methods)) {
        const method = rawMethod.toUpperCase() as BizRequestDraft['method'];
        if (!['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(method)) continue;
        const [req, op] = makeImportedPair('openapi', method, path, spec.summary || `${method} ${path}`);
        if (spec.operationId) op.id = `op.${spec.operationId}`;
        requests.push(req);
        operations.push(op);
      }
    }
  } catch {
    warnings.push('未能解析为标准 JSON，请粘贴有效的 OpenAPI 3 / Swagger JSON');
  }
  return { sourceFormat: 'openapi', requests, operations, strippedHeaders: [], warnings };
}

function parseHarOrCurlFallback(content: string): ImportDraftBundle {
  const trimmed = content.trim();
  const stripped = new Set<string>();
  const requests: BizRequestDraft[] = [];
  const operations: BizOperationDraft[] = [];
  if (trimmed.startsWith('{')) {
    try {
      const har = JSON.parse(trimmed) as { log?: { entries?: Array<{ request?: { method?: string; url?: string; headers?: Array<{ name: string }> } }> } };
      for (const entry of har.log?.entries ?? []) {
        const r = entry.request;
        if (!r?.url) continue;
        for (const h of r.headers ?? []) {
          if (SENSITIVE_HEADERS.has(h.name.toLowerCase())) stripped.add(h.name);
        }
        const path = new URL(r.url, 'http://placeholder.local').pathname;
        const method = ((r.method || 'GET').toUpperCase()) as BizRequestDraft['method'];
        const [req, op] = makeImportedPair('har', method, path, `${method} ${path}`);
        requests.push(req);
        operations.push(op);
      }
      return { sourceFormat: 'har', requests, operations, strippedHeaders: [...stripped], warnings: [] };
    } catch {
      return { sourceFormat: 'har', requests: [], operations: [], strippedHeaders: [], warnings: ['HAR JSON 格式无效'] };
    }
  }
  for (const hm of trimmed.matchAll(/(?:-H|--header)\s+['"]([^:'"]+):/gi)) {
    if (SENSITIVE_HEADERS.has(hm[1].trim().toLowerCase())) stripped.add(hm[1].trim());
  }
  const methodMatch = trimmed.match(/(?:-X|--request)\s+(GET|POST|PUT|PATCH|DELETE)/i);
  const urlMatch = trimmed.match(/https?:\/\/[^\s'"]+|['"](\/[^\s'"]+)['"]/i);
  const method = ((methodMatch?.[1] || (trimmed.includes('-d ') || trimmed.includes('--data') ? 'POST' : 'GET')).toUpperCase()) as BizRequestDraft['method'];
  const rawUrl = urlMatch ? (urlMatch[1] || urlMatch[0]) : '/admin/custom/action';
  const path = rawUrl.startsWith('http') ? new URL(rawUrl).pathname : rawUrl;
  const [req, op] = makeImportedPair('curl', method, path, `${method} ${path}`);
  return { sourceFormat: 'curl', requests: [req], operations: [op], strippedHeaders: [...stripped], warnings: [] };
}

interface RawSimResponse {
  session_id: string;
  reply: string;
  a2ui_form?: {
    draft_id?: string; preferred_surface?: string; title?: string;
    sections?: Array<{ aspect: string; title: string; fields?: Array<string | { name?: string; label?: string }> }>;
  };
  confirm?: {
    confirm_token: string; title?: string; summary_title?: string;
    diffs?: Array<{ field: string; before: string; after: string }>;
    rows?: Array<{ field: string; label?: string; before?: string; after?: string }>;
  };
  execution_report?: {
    status: string; http_calls?: string[]; readback_ok?: boolean;
    steps?: Array<{ aspect: string; op_id: string; status: string; readback_verified?: boolean; error?: string }>;
  };
  trace?: SimulateTurnResponse['trace'];
}

export function normalizeSimulateTurnResponse(raw: RawSimResponse): SimulateTurnResponse {
  const a2ui_form = raw.a2ui_form ? {
    draft_id: raw.a2ui_form.draft_id,
    preferred_surface: raw.a2ui_form.preferred_surface,
    title: raw.a2ui_form.title || raw.a2ui_form.sections?.[0]?.title || '运营模拟表单',
    sections: (raw.a2ui_form.sections ?? []).map((sec) => ({
      aspect: sec.aspect,
      title: sec.title,
      fields: (sec.fields ?? []).map((f) => (typeof f === 'string' ? f : (f.label || f.name || ''))),
    })),
  } : undefined;

  const confirm = raw.confirm ? {
    confirm_token: raw.confirm.confirm_token,
    title: raw.confirm.title || raw.confirm.summary_title || '确认执行操作',
    diffs: Array.isArray(raw.confirm.diffs)
      ? raw.confirm.diffs
      : (raw.confirm.rows ?? []).map((r) => ({
        field: r.label ? `${r.label} (${r.field})` : r.field,
        before: r.before ?? '-',
        after: r.after ?? '-',
      })),
  } : undefined;

  const execution_report = raw.execution_report ? {
    status: (raw.execution_report.status === 'succeeded' || raw.execution_report.status === 'completed' ? 'succeeded' : 'failed') as 'succeeded' | 'failed',
    http_calls: Array.isArray(raw.execution_report.http_calls)
      ? raw.execution_report.http_calls
      : (raw.execution_report.steps ?? []).map((s) => `${s.op_id} [${s.aspect}] (${s.status}${s.error ? `: ${s.error}` : ''})`),
    readback_ok: typeof raw.execution_report.readback_ok === 'boolean'
      ? raw.execution_report.readback_ok
      : (raw.execution_report.steps ?? []).every((s) => s.readback_verified !== false),
  } : undefined;

  return { session_id: raw.session_id, reply: raw.reply, a2ui_form, confirm, execution_report, trace: raw.trace ?? [] };
}

interface ClientStore {
  projects: Map<string, BizPackProjectSummary>;
  workspaces: Map<string, BizPackWorkspaceSnapshot>;
  memoryTokens: Map<string, string>;
  localBaseUrls: Map<string, string>;
  getWs(packDir: string): BizPackWorkspaceSnapshot;
  syncSummary(ws: BizPackWorkspaceSnapshot): void;
  getBaseUrl(packDir: string): string | undefined;
}

function createClientStore(): ClientStore {
  const projects = new Map<string, BizPackProjectSummary>([[KP_MALL_PACK_DIR, createKpMallProjectSummary()]]);
  const workspaces = new Map<string, BizPackWorkspaceSnapshot>([[KP_MALL_PACK_DIR, createKpMallWorkspaceSnapshot()]]);
  const memoryTokens = new Map<string, string>();
  const localBaseUrls = new Map<string, string>();
  const getWs = (packDir: string): BizPackWorkspaceSnapshot => {
    const existing = workspaces.get(packDir);
    if (existing) return existing;
    const created = createEmptyWorkspaceSnapshot(packDir.split('/').pop() || 'bizpack', packDir);
    workspaces.set(packDir, created);
    return created;
  };
  const syncSummary = (ws: BizPackWorkspaceSnapshot): void => {
    const prev = projects.get(ws.packDir);
    projects.set(ws.packDir, {
      id: ws.manifest.id, name: ws.manifest.title, packDir: ws.packDir, version: ws.manifest.version,
      currentProdVersion: prev?.currentProdVersion ?? '未发布',
      inScopeCount: ws.scopes.filter((s) => s.status === 'in_scope').length,
      totalScopeCount: ws.scopes.length,
      unresolvedConflicts: ws.conflicts.filter((c) => c.status === 'open').length,
      driftedCount: ws.evidence.filter((e) => e.status === 'drifted' || e.status === 'missing').length,
      updatedAt: new Date().toISOString(),
    });
  };
  const getBaseUrl = (packDir: string): string | undefined =>
    localBaseUrls.get(packDir) || workspaces.get(packDir)?.localEnv.baseUrl || undefined;
  return { projects, workspaces, memoryTokens, localBaseUrls, getWs, syncSummary, getBaseUrl };
}

function createTransport(options: BizPackClientOptions, memoryTokens: Map<string, string>) {
  const fetchFn = options.fetchImpl ?? globalThis.fetch?.bind(globalThis);
  const serverBase = options.studioServerUrl?.replace(/\/$/, '') || '';
  async function callTauri<T>(cmd: string, args: Record<string, unknown>, fallback: () => T): Promise<T> {
    const inv = await resolveTauriInvoke(options.tauriInvoke);
    return inv ? inv<T>(cmd, args) : fallback();
  }
  async function callServer<T>(path: string, body: unknown, packDir: string, fallback: () => T | Promise<T>): Promise<T> {
    if (!serverBase || !fetchFn) return fallback();
    const headers: Record<string, string> = { 'Content-Type': 'application/json' };
    const token = memoryTokens.get(packDir);
    if (token) headers['X-Studio-Local-Token'] = token;
    const res = await fetchFn(`${serverBase}${path}`, { method: 'POST', headers, body: JSON.stringify(body) });
    if (!res.ok) {
      const errBody = await res.json().catch(() => ({ error: { message: `HTTP ${res.status}` } }));
      throw new Error(errBody?.error?.message || `Studio engine error (${res.status})`);
    }
    return (await res.json()) as T;
  }
  return { callTauri, callServer };
}

function createWorkspaceMethods(store: ClientStore, callTauri: ReturnType<typeof createTransport>['callTauri']) {
  return {
    listProjects: async () => [...store.projects.values()],
    createProject: async (name: string, packDir: string) => {
      const summary = await callTauri('bizpack_create_project', { name, packDir }, () => {
        const ws = createEmptyWorkspaceSnapshot(name, packDir);
        store.workspaces.set(packDir, ws);
        store.syncSummary(ws);
        return store.projects.get(packDir)!;
      });
      store.projects.set(summary.packDir, summary);
      return summary;
    },
    loadWorkspace: async (packDir: string) => {
      const ws = await callTauri('bizpack_load_workspace', { packDir }, () => structuredClone(store.getWs(packDir)));
      if (ws.localEnv?.baseUrl) store.localBaseUrls.set(packDir, ws.localEnv.baseUrl);
      else store.localBaseUrls.delete(packDir);
      return ws;
    },
    saveScope: (packDir: string, scopes: ScopeItem[]) => callTauri('bizpack_save_scope', { packDir, scopes }, () => {
      const ws = store.getWs(packDir);
      ws.scopes = structuredClone(scopes);
      store.syncSummary(ws);
      return ws.scopes;
    }),
    saveObject: (packDir: string, object: BizPackWorkspaceSnapshot['objects'][number]) => callTauri('bizpack_save_object', { packDir, object }, () => {
      const ws = store.getWs(packDir);
      const validated = { ...object, validation: computeObjectValidation(object, ws.operations, ws.conflicts) };
      const idx = ws.objects.findIndex((o) => o.id === object.id);
      if (idx >= 0) ws.objects[idx] = validated; else ws.objects.push(validated);
      store.syncSummary(ws);
      return structuredClone(validated);
    }),
    saveOperation: (packDir: string, operation: BizOperationDraft) => callTauri('bizpack_save_operation', { packDir, operation }, () => {
      const ws = store.getWs(packDir);
      const idx = ws.operations.findIndex((o) => o.id === operation.id);
      if (idx >= 0) ws.operations[idx] = operation; else ws.operations.push(operation);
      ws.objects = ws.objects.map((o) => ({ ...o, validation: computeObjectValidation(o, ws.operations, ws.conflicts) }));
      return structuredClone(operation);
    }),
    resolveConflict: (packDir: string, conflictId: string, decision: ConflictDecision, resolvedBy: string, note: string) =>
      callTauri('bizpack_resolve_conflict', { packDir, conflictId, decision, resolvedBy, note }, () => {
        const ws = store.getWs(packDir);
        const target = ws.conflicts.find((c) => c.id === conflictId);
        if (!target) throw new Error(`未找到冲突 ${conflictId}`);
        target.status = 'resolved';
        target.resolution = { adopted: decision, resolvedBy, resolvedAt: new Date().toISOString(), note };
        ws.objects = ws.objects.map((o) => ({ ...o, validation: computeObjectValidation(o, ws.operations, ws.conflicts) }));
        store.syncSummary(ws);
        return structuredClone(target) as ConflictRecord;
      }),
    setLocalEnv: async (packDir: string, baseUrl: string, contextDefaults: Record<string, string>, tokenOpt?: string) => {
      const res = await callTauri('bizpack_set_local_env', { packDir, baseUrl, contextDefaults, tokenOpt }, () => {
        const ws = store.getWs(packDir);
        if (tokenOpt === '') store.memoryTokens.delete(packDir);
        else if (tokenOpt?.trim()) store.memoryTokens.set(packDir, tokenOpt.trim());
        ws.localEnv = { baseUrl: baseUrl.trim(), contextDefaults: { ...contextDefaults }, hasToken: store.memoryTokens.has(packDir), updatedAt: new Date().toISOString() };
        return structuredClone(ws.localEnv) as LocalEnvView;
      });
      if (res.baseUrl?.trim()) store.localBaseUrls.set(packDir, res.baseUrl.trim());
      else store.localBaseUrls.delete(packDir);
      if (tokenOpt === '' || !res.hasToken) store.memoryTokens.delete(packDir);
      else if (tokenOpt?.trim()) store.memoryTokens.set(packDir, tokenOpt.trim());
      return res;
    },
  };
}

function createEngineMethods(
  store: ClientStore,
  callTauri: ReturnType<typeof createTransport>['callTauri'],
  callServer: ReturnType<typeof createTransport>['callServer'],
) {
  return {
    importRoutes: (content: string, format: string) => callTauri('bizpack_import_routes', { content, format }, () => parseRoutesFallback(content)),
    importOpenApi: (content: string) => callTauri('bizpack_import_openapi', { content }, () => parseOpenApiFallback(content)),
    importHarOrCurl: (content: string) => callTauri('bizpack_import_har_or_curl', { content }, () => parseHarOrCurlFallback(content)),
    validatePack: (packDir: string) => callServer<ValidateResponse>('/studio/v2/validate', { pack_dir: packDir }, packDir, () => buildDemoValidateResponse(store.getWs(packDir))),
    rescanEvidence: (packDir: string, sourceRoot?: string) => callServer<RescanReport>('/studio/v2/rescan', { pack_dir: packDir, source_roots: sourceRoot ? { default: sourceRoot } : undefined }, packDir, () =>
      callTauri('bizpack_rescan_evidence', { packDir, sourceRoot: sourceRoot ?? '' }, () => buildDemoRescanReport(store.getWs(packDir))),
    ),
    runTests: (packDir: string, runOnline = false) => callServer<TestRunResponse>('/studio/v2/test-run', { pack_dir: packDir, run_online: runOnline, base_url: store.getBaseUrl(packDir) }, packDir, buildDemoTestRun),
    runOAuthConformance: (discoveryUrl: string, baseUrl: string, clientId: string) => callServer<OAuthConformanceReport>('/studio/v2/oauth-conformance', { discovery_url: discoveryUrl, base_url: baseUrl, client_id: clientId }, '', buildDemoOAuthReport),
    buildPack: (packDir: string, previousPackDir?: string) => callServer<PackBuildResponse>('/studio/v2/pack', { pack_dir: packDir, previous_pack_dir: previousPackDir }, packDir, () => {
      const ws = store.getWs(packDir);
      const openCount = ws.conflicts.filter((c) => c.status === 'open').length;
      if (openCount > 0) throw new Error(`存在 ${openCount} 条未裁决冲突，已阻断打包发布`);
      return buildDemoPackBuild(ws);
    }),
    uploadToHub: (hubUrl: string, authToken: string, archiveBase64: string) => callTauri<HubUploadResult>('bizpack_upload_to_hub', { hubUrl, authToken, archiveBase64 }, () => ({
      uploaded: true, packId: 'kp-mall', version: '1.0.0', hubUrl, message: '已签发并上传至 Hub（演练模式）',
    })),
    simulateTurn: async (req: Parameters<BizPackStudioClient['simulateTurn']>[0]) => {
      const payload = req.base_url ? req : { ...req, base_url: store.getBaseUrl(req.pack_dir) };
      const raw = await callServer<RawSimResponse>('/studio/v2/simulate/turn', payload, req.pack_dir, () => buildDemoSimulateTurn(payload));
      return normalizeSimulateTurnResponse(raw);
    },
  };
}

export function createBizPackStudioClient(options: BizPackClientOptions = {}): BizPackStudioClient {
  const store = createClientStore();
  const { callTauri, callServer } = createTransport(options, store.memoryTokens);
  return { ...createWorkspaceMethods(store, callTauri), ...createEngineMethods(store, callTauri, callServer) };
}
