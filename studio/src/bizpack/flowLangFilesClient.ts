import { KP_MALL_PACK_DIR } from './bizPackStudioDemo';
import { resolveStudioServerUrl, resolveTauriInvoke, type BizPackTauriInvoke } from './client/studioTransport';
import { listDemoFlowLangFiles, saveDemoFlowLangFile, validateFlowLangPath } from './flowLangOffline';
import type { FlowLangFileEntry, FlowLangFilesSnapshot, FlowLangSaveResponse } from './flowLangTypes';

export interface FlowLangFilesClientOptions {
  baseUrl?: string;
  fetchImpl?: typeof fetch;
  tauriInvoke?: BizPackTauriInvoke;
}

export function detectFlowLangBaseUrl(explicit?: string): string {
  if (explicit !== undefined) return explicit.trim().replace(/\/$/, '');
  const env = (import.meta as unknown as { env?: Record<string, string | undefined> }).env;
  const legacyUrl = (env?.VITE_STUDIO_ENGINE_URL || '').trim().replace(/\/$/, '');
  return resolveStudioServerUrl() || legacyUrl;
}

export function resolveFlowLangFetch(opts?: FlowLangFilesClientOptions): typeof fetch | undefined {
  return opts?.fetchImpl ?? (typeof fetch === 'function' ? fetch : undefined);
}

function normalizeSnapshot(
  raw: Partial<FlowLangFilesSnapshot>,
  fallbackDir: string,
  source: 'tauri' | 'http',
): FlowLangFilesSnapshot {
  return {
    pack_dir: raw.pack_dir || fallbackDir,
    apis: raw.apis ?? [],
    fns: raw.fns ?? [],
    flows: raw.flows ?? [],
    ...(raw.module_config ? { module_config: raw.module_config } : {}),
    source,
  };
}

export async function listFlowLangFiles(
  packDir: string,
  opts?: FlowLangFilesClientOptions,
): Promise<FlowLangFilesSnapshot> {
  const dir = packDir.trim();
  const inv = await resolveTauriInvoke(opts?.tauriInvoke);
  if (inv && dir) {
    try {
      const snap = await inv<Partial<FlowLangFilesSnapshot>>('bizpack_list_flowlang_files', { packDir: dir });
      return normalizeSnapshot(snap, dir, 'tauri');
    } catch (err) {
      if (dir !== KP_MALL_PACK_DIR) throw err;
    }
  }
  const baseUrl = detectFlowLangBaseUrl(opts?.baseUrl);
  const fetchFn = resolveFlowLangFetch(opts);
  if (baseUrl && fetchFn && dir) {
    try {
      const resp = await fetchFn(`${baseUrl}/studio/v2/flowlang/files?pack_dir=${encodeURIComponent(dir)}`);
      if (!resp.ok) {
        const body = (await resp.json().catch(() => null)) as { error?: { message?: string } } | null;
        throw new Error(body?.error?.message || `读取 FlowLang 文件失败 (HTTP ${resp.status})`);
      }
      const data = (await resp.json()) as Partial<FlowLangFilesSnapshot>;
      return normalizeSnapshot(data, dir, 'http');
    } catch (err) {
      if (!(err instanceof TypeError)) throw err;
    }
  }
  return listDemoFlowLangFiles(dir || 'demo');
}

export async function saveFlowLangFile(
  packDir: string,
  relPath: string,
  content: string,
  opts?: FlowLangFilesClientOptions,
): Promise<FlowLangSaveResponse> {
  const cleanRel = validateFlowLangPath(relPath);
  const dir = packDir.trim();
  const inv = await resolveTauriInvoke(opts?.tauriInvoke);
  if (inv && dir) {
    try {
      const saved = await inv<FlowLangFileEntry>('bizpack_save_flowlang_file', {
        packDir: dir,
        relPath: cleanRel,
        content,
      });
      return { ok: true, pack_dir: dir, path: saved.path || cleanRel, bytes: content.length };
    } catch (err) {
      if (dir !== KP_MALL_PACK_DIR) throw err;
    }
  }
  const baseUrl = detectFlowLangBaseUrl(opts?.baseUrl);
  const fetchFn = resolveFlowLangFetch(opts);
  if (baseUrl && fetchFn && dir) {
    let resp: Response;
    try {
      resp = await fetchFn(`${baseUrl}/studio/v2/flowlang/files/save`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ pack_dir: dir, path: cleanRel, content }),
      });
    } catch (err) {
      if (err instanceof TypeError) {
        const demo = saveDemoFlowLangFile(dir, cleanRel, content);
        return { ok: true, pack_dir: dir, path: demo.path, bytes: demo.content.length };
      }
      throw err;
    }
    if (!resp.ok) {
      const body = (await resp.json().catch(() => null)) as { error?: { message?: string } } | null;
      throw new Error(body?.error?.message || `保存 FlowLang 文件失败 (HTTP ${resp.status})`);
    }
    return (await resp.json()) as FlowLangSaveResponse;
  }
  const demo = saveDemoFlowLangFile(dir || 'demo', cleanRel, content);
  return { ok: true, pack_dir: dir || 'demo', path: demo.path, bytes: demo.content.length };
}
