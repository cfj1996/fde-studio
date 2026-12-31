/**
 * BizPack / FDE Pack Studio Client:
 * Tauri `bizpack_*` IPC + optional Go `studioserver` `/studio/v2/*` HTTP + Demo fallback.
 */

import {
  buildDemoOAuthReport, buildDemoPackBuild, buildDemoRescanReport,
  buildDemoSimulateTurn, buildDemoTestRun, buildDemoValidateResponse,
  computeObjectValidation, createEmptyWorkspaceSnapshot,
  createKpMallProjectSummary, createKpMallWorkspaceSnapshot, KP_MALL_PACK_DIR,
} from './bizPackStudioDemo';
import {
  assertPublishableEnvironment, createDefaultLocalEnv, ensureEnvironmentsList,
  loadPersistedEnvMap, savePersistedEnvMap,
} from './client/envStore';
import {
  hydrateStudioAppState, loadAppProjects, saveAppProjects,
} from './client/appStateBridge';
import { createSimulateAssetMethods } from './client/simulateAssetsClient';
import {
  normalizeSimulateTurnResponse, parseHarOrCurlFallback, parseOpenApiFallback,
  parseRoutesFallback, type RawSimResponse,
} from './client/importFallbacks';
import type {
  BizOperationDraft, BizPackProjectSummary, BizPackStudioClient,
  BizPackWorkspaceSnapshot, ConflictDecision, ConflictRecord,
  CreateProjectLocalEnvInput, HubUploadResult, LocalEnvView,
  OAuthConformanceReport, PackBuildResponse, ProjectEnvironmentProfile,
  RescanReport, ScopeItem, TestRunResponse, ValidateResponse,
} from './bizPackStudioTypes';

export { normalizeSimulateTurnResponse };
export type BizPackTauriInvoke = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

export interface BizPackClientOptions {
  studioServerUrl?: string;
  tauriInvoke?: BizPackTauriInvoke;
  fetchImpl?: typeof fetch;
  seedDemo?: boolean;
  persistProjects?: boolean;
}

const isTauriRuntime = () => typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window;

async function resolveTauriInvoke(override?: BizPackTauriInvoke): Promise<BizPackTauriInvoke | null> {
  if (override) return override;
  if (!isTauriRuntime()) return null;
  try {
    const mod = await import('@tauri-apps/api/core');
    return mod.invoke;
  } catch {
    return null;
  }
}

interface ClientStore {
  projects: Map<string, BizPackProjectSummary>;
  workspaces: Map<string, BizPackWorkspaceSnapshot>;
  environments: Map<string, { list: ProjectEnvironmentProfile[]; activeEnvId: string }>;
  memoryTokens: Map<string, string>;
  localBaseUrls: Map<string, string>;
  getWs(packDir: string): BizPackWorkspaceSnapshot;
  getEnvs(packDir: string, localFallback?: LocalEnvView): { list: ProjectEnvironmentProfile[]; activeEnvId: string };
  setEnvs(packDir: string, list: ProjectEnvironmentProfile[], activeEnvId?: string): ProjectEnvironmentProfile[];
  syncSummary(ws: BizPackWorkspaceSnapshot): void;
  saveProjects(): void;
  getBaseUrl(packDir: string): string | undefined;
}

function createClientStore(options: BizPackClientOptions): ClientStore {
  const tauri = isTauriRuntime();
  const persist = options.persistProjects ?? tauri;
  const seedDemo = options.seedDemo ?? !tauri;
  const projects = new Map<string, BizPackProjectSummary>();
  const workspaces = new Map<string, BizPackWorkspaceSnapshot>();
  const environments = new Map<string, { list: ProjectEnvironmentProfile[]; activeEnvId: string }>();

  const applyPersistedState = (loadedProjects: BizPackProjectSummary[], loadedEnvs: ReturnType<typeof loadPersistedEnvMap>) => {
    for (const p of loadedProjects) {
      if (p?.packDir && !projects.has(p.packDir)) projects.set(p.packDir, p);
    }
    for (const [dir, entry] of Object.entries(loadedEnvs)) {
      if (!environments.has(dir)) {
        environments.set(dir, { list: ensureEnvironmentsList(entry.environments), activeEnvId: entry.activeEnvId || 'env_local' });
      }
    }
  };

  if (persist) {
    applyPersistedState(loadAppProjects(), loadPersistedEnvMap());
    void resolveTauriInvoke(options.tauriInvoke).then((inv) => {
      if (!inv) return;
      void hydrateStudioAppState(inv).then((snap) => {
        applyPersistedState(snap.projects, snap.environments);
      });
    });
  } else if (seedDemo) {
    const demoWs = createKpMallWorkspaceSnapshot();
    projects.set(KP_MALL_PACK_DIR, createKpMallProjectSummary());
    workspaces.set(KP_MALL_PACK_DIR, demoWs);
    environments.set(KP_MALL_PACK_DIR, {
      list: ensureEnvironmentsList(demoWs.environments, demoWs.localEnv),
      activeEnvId: demoWs.activeEnvId || 'env_local',
    });
  }

  const memoryTokens = new Map<string, string>();
  const localBaseUrls = new Map<string, string>();

  const saveProjects = (): void => {
    if (!persist) return;
    saveAppProjects([...projects.values()]);
  };

  const persistEnvs = (): void => {
    if (!persist) return;
    const serialized: Record<string, { environments: ProjectEnvironmentProfile[]; activeEnvId: string }> = {};
    for (const [dir, entry] of environments.entries()) {
      serialized[dir] = { environments: entry.list, activeEnvId: entry.activeEnvId };
    }
    savePersistedEnvMap(serialized);
  };

  const getEnvs = (packDir: string, localFallback?: LocalEnvView) => {
    const existing = environments.get(packDir);
    if (existing) {
      const merged = ensureEnvironmentsList(existing.list, localFallback);
      const local = merged.find((e) => e.kind === 'local');
      if (local && localFallback) {
        if (!local.baseUrl && localFallback.baseUrl) local.baseUrl = localFallback.baseUrl;
        local.hasToken = local.hasToken || localFallback.hasToken;
      }
      return { list: structuredClone(merged), activeEnvId: existing.activeEnvId || 'env_local' };
    }
    const list = ensureEnvironmentsList(undefined, localFallback);
    environments.set(packDir, { list, activeEnvId: 'env_local' });
    return { list: structuredClone(list), activeEnvId: 'env_local' };
  };

  const setEnvs = (packDir: string, list: ProjectEnvironmentProfile[], activeEnvId?: string) => {
    const normalized = ensureEnvironmentsList(list);
    const nextActive = activeEnvId && normalized.some((e) => e.id === activeEnvId) ? activeEnvId : (environments.get(packDir)?.activeEnvId ?? 'env_local');
    environments.set(packDir, { list: structuredClone(normalized), activeEnvId: nextActive });
    const local = normalized.find((e) => e.kind === 'local');
    if (local?.baseUrl) localBaseUrls.set(packDir, local.baseUrl);
    persistEnvs();
    return structuredClone(normalized);
  };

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
    saveProjects();
  };

  const getBaseUrl = (packDir: string): string | undefined =>
    localBaseUrls.get(packDir) || environments.get(packDir)?.list.find((e) => e.kind === 'local')?.baseUrl || workspaces.get(packDir)?.localEnv.baseUrl || undefined;

  return { projects, workspaces, environments, memoryTokens, localBaseUrls, getWs, getEnvs, setEnvs, syncSummary, saveProjects, getBaseUrl };
}

function createTransport(options: BizPackClientOptions, memoryTokens: Map<string, string>) {
  const fetchFn = options.fetchImpl ?? globalThis.fetch?.bind(globalThis);
  const serverBase = options.studioServerUrl?.replace(/\/$/, '') || '';
  async function callTauri<T>(cmd: string, args: Record<string, unknown>, fallback: () => T): Promise<T> {
    const inv = await resolveTauriInvoke(options.tauriInvoke);
    if (!inv) return fallback();
    try {
      return await inv<T>(cmd, args);
    } catch (err) {
      if (args.packDir === KP_MALL_PACK_DIR) return fallback();
      throw err;
    }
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
  const setLocalEnv = async (packDir: string, baseUrl: string, contextDefaults: Record<string, string>, tokenOpt?: string) => {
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
    const envState = store.getEnvs(packDir, res);
    const updatedList = envState.list.map((e) => (e.kind === 'local' ? { ...e, baseUrl: res.baseUrl, contextDefaults: { ...res.contextDefaults }, hasToken: res.hasToken, updatedAt: res.updatedAt } : e));
    store.setEnvs(packDir, updatedList, envState.activeEnvId);
    return res;
  };

  return {
    listProjects: async () => [...store.projects.values()],
    createProject: async (name: string, packDir: string, localEnv?: CreateProjectLocalEnvInput) => {
      const summary = await callTauri('bizpack_create_project', { name, packDir }, () => {
        const ws = createEmptyWorkspaceSnapshot(name, packDir);
        store.workspaces.set(packDir, ws);
        store.syncSummary(ws);
        return store.projects.get(packDir)!;
      });
      store.projects.set(summary.packDir, summary);
      store.saveProjects();
      if (localEnv?.baseUrl?.trim()) {
        const localProfile = createDefaultLocalEnv(localEnv.baseUrl, localEnv.name || '本地环境', Boolean(localEnv.token?.trim()));
        store.setEnvs(summary.packDir, [localProfile], localProfile.id);
        await setLocalEnv(summary.packDir, localEnv.baseUrl.trim(), {}, localEnv.token?.trim() || undefined);
      }
      return summary;
    },
    deleteProject: async (packDir: string) => {
      store.projects.delete(packDir);
      store.workspaces.delete(packDir);
      store.environments.delete(packDir);
      store.memoryTokens.delete(packDir);
      store.localBaseUrls.delete(packDir);
      store.saveProjects();
    },
    loadWorkspace: async (packDir: string) => {
      const ws = await callTauri('bizpack_load_workspace', { packDir }, () => structuredClone(store.getWs(packDir)));
      if (ws.localEnv?.baseUrl) store.localBaseUrls.set(packDir, ws.localEnv.baseUrl);
      else store.localBaseUrls.delete(packDir);
      const envState = store.getEnvs(packDir, ws.localEnv);
      const localProfile = envState.list.find((e) => e.kind === 'local');
      if (localProfile && !ws.localEnv?.baseUrl && localProfile.baseUrl) {
        ws.localEnv = { ...ws.localEnv, baseUrl: localProfile.baseUrl, hasToken: ws.localEnv.hasToken || localProfile.hasToken };
      }
      ws.environments = envState.list;
      ws.activeEnvId = envState.activeEnvId;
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
    saveUISection: (packDir: string, section: NonNullable<BizPackWorkspaceSnapshot['uiSections']>[number]) =>
      callTauri('bizpack_save_ui_section', { packDir, section }, () => {
        const ws = store.getWs(packDir);
        const list = ws.uiSections ?? [];
        const idx = list.findIndex((u) => u.id === section.id);
        if (idx >= 0) list[idx] = section; else list.push(section);
        ws.uiSections = list;
        return structuredClone(section);
      }),
    saveUIView: (packDir: string, view: NonNullable<BizPackWorkspaceSnapshot['uiViews']>[number]) =>
      callTauri('bizpack_save_ui_view', { packDir, view }, () => {
        const ws = store.getWs(packDir);
        const list = ws.uiViews ?? [];
        const idx = list.findIndex((v) => v.id === view.id);
        if (idx >= 0) list[idx] = view; else list.push(view);
        ws.uiViews = list;
        return structuredClone(view);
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
    setLocalEnv,
    saveEnvironments: async (packDir: string, envs: ProjectEnvironmentProfile[], activeEnvId?: string) => {
      const saved = store.setEnvs(packDir, envs, activeEnvId);
      const ws = store.workspaces.get(packDir);
      if (ws) {
        ws.environments = structuredClone(saved);
        ws.activeEnvId = activeEnvId ?? ws.activeEnvId;
      }
      return saved;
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
    uploadToHub: async (
      hubUrl: string,
      authToken: string,
      archiveBase64: string,
      targetEnv?: ProjectEnvironmentProfile,
      opts?: { autoDeploy?: boolean; releaseNotes?: string },
    ) => {
      assertPublishableEnvironment(targetEnv);
      const envKind = targetEnv?.kind;
      const autoDeploy = Boolean(opts?.autoDeploy && envKind && envKind !== 'prod');
      const releaseNotes = opts?.releaseNotes?.trim() || '';
      return callTauri<HubUploadResult>(
        'bizpack_upload_to_hub',
        { hubUrl, authToken, archiveBase64, targetEnv: envKind ?? null, autoDeploy, releaseNotes: releaseNotes || null },
        () => ({
          uploaded: true, packId: 'kp-mall', version: '1.0.0', hubUrl,
          message: targetEnv
            ? `已签发并上传至 ${targetEnv.name} Hub${autoDeploy ? '（并自动部署到测试环境）' : '（演练模式）'}`
            : '已签发并上传至 Hub（演练模式）',
        }),
      );
    },
    simulateTurn: async (req: Parameters<BizPackStudioClient['simulateTurn']>[0]) => {
      const payload = req.base_url ? req : { ...req, base_url: store.getBaseUrl(req.pack_dir) };
      const raw = await callServer<RawSimResponse>('/studio/v2/simulate/turn', payload, req.pack_dir, () => buildDemoSimulateTurn(payload));
      return normalizeSimulateTurnResponse(raw);
    },
    ...createSimulateAssetMethods(callServer, store.getBaseUrl),
  };
}

export function createBizPackStudioClient(options: BizPackClientOptions = {}): BizPackStudioClient {
  const store = createClientStore(options);
  const { callTauri, callServer } = createTransport(options, store.memoryTokens);
  return { ...createWorkspaceMethods(store, callTauri), ...createEngineMethods(store, callTauri, callServer) };
}
