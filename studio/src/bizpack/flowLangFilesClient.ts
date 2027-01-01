import { KP_MALL_PACK_DIR } from './bizPackStudioDemo';
import { resolveStudioServerUrl, resolveTauriInvoke, type BizPackTauriInvoke } from './client/studioTransport';
import { listDemoFlowLangFiles, saveDemoFlowLangFile } from './flowLangOffline';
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

export async function listFlowLangFiles(
  packDir: string,
  opts?: FlowLangFilesClientOptions,
): Promise<FlowLangFilesSnapshot> {
  const dir = packDir.trim();
  const inv = await resolveTauriInvoke(opts?.tauriInvoke);
  if (inv && dir) {
    try {
      const snap = await inv<FlowLangFilesSnapshot>('bizpack_list_flowlang_files', { packDir: dir });
      return { pack_dir: snap.pack_dir || dir, apis: snap.apis ?? [], flows: snap.flows ?? [], source: 'tauri' };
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
      const data = (await resp.json()) as FlowLangFilesSnapshot;
      return { pack_dir: data.pack_dir || dir, apis: data.apis ?? [], flows: data.flows ?? [], source: 'http' };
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
  const dir = packDir.trim();
  const inv = await resolveTauriInvoke(opts?.tauriInvoke);
  if (inv && dir) {
    try {
      const saved = await inv<FlowLangFileEntry>('bizpack_save_flowlang_file', { packDir: dir, relPath, content });
      return { ok: true, pack_dir: dir, path: saved.path || relPath, bytes: content.length };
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
        body: JSON.stringify({ pack_dir: dir, path: relPath, content }),
      });
    } catch (err) {
      if (err instanceof TypeError) {
        const demo = saveDemoFlowLangFile(dir, relPath, content);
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
  const demo = saveDemoFlowLangFile(dir || 'demo', relPath, content);
  return { ok: true, pack_dir: dir || 'demo', path: demo.path, bytes: demo.content.length };
}
