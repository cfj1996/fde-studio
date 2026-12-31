/**
 * Transport helpers for BizPack Studio Client:
 * - Tauri IPC resolution
 * - Default local Go `studioserver` URL resolution (`VITE_STUDIO_SERVER_URL` or Tauri loopback `:8093`)
 * - Graceful network-error fallback when `studioServerUrl` is not explicitly forced, while preserving real HTTP 4xx/5xx errors
 */

import { KP_MALL_PACK_DIR } from '../bizPackStudioDemo';

export const DEFAULT_LOCAL_STUDIO_SERVER_URL = 'http://127.0.0.1:8093';

export type BizPackTauriInvoke = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

export interface StudioTransportOptions {
  studioServerUrl?: string;
  tauriInvoke?: BizPackTauriInvoke;
  fetchImpl?: typeof fetch;
}

export function isTauriRuntime(): boolean {
  return typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window;
}

export async function resolveTauriInvoke(override?: BizPackTauriInvoke): Promise<BizPackTauriInvoke | null> {
  if (override) return override;
  if (!isTauriRuntime()) return null;
  try {
    const mod = await import('@tauri-apps/api/core');
    return mod.invoke;
  } catch {
    return null;
  }
}

export function resolveStudioServerUrl(explicitUrl?: string): string {
  const envUrl = (import.meta.env?.VITE_STUDIO_SERVER_URL as string | undefined) || '';
  const resolved = explicitUrl ?? (envUrl || (isTauriRuntime() ? DEFAULT_LOCAL_STUDIO_SERVER_URL : ''));
  return resolved.trim().replace(/\/$/, '');
}

function isNetworkFetchError(err: unknown): boolean {
  return err instanceof TypeError;
}

export function createStudioTransport(
  options: StudioTransportOptions,
  memoryTokens: Map<string, string>,
) {
  const fetchFn = options.fetchImpl ?? globalThis.fetch?.bind(globalThis);
  const explicitServerForced = options.studioServerUrl !== undefined && options.studioServerUrl.trim() !== '';
  const serverBase = resolveStudioServerUrl(options.studioServerUrl);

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

  async function callServer<T>(
    path: string,
    body: unknown,
    packDir: string,
    fallback: () => T | Promise<T>,
  ): Promise<T> {
    if (!serverBase || !fetchFn) return fallback();
    const headers: Record<string, string> = { 'Content-Type': 'application/json' };
    const token = memoryTokens.get(packDir);
    if (token) headers['X-Studio-Local-Token'] = token;

    let res: Response;
    try {
      res = await fetchFn(`${serverBase}${path}`, {
        method: 'POST',
        headers,
        body: JSON.stringify(body),
      });
    } catch (err) {
      if (!explicitServerForced && isNetworkFetchError(err)) {
        return fallback();
      }
      throw err;
    }

    if (!res.ok) {
      const errBody = await res.json().catch(() => ({ error: { message: `HTTP ${res.status}` } }));
      throw new Error(errBody?.error?.message || `Studio engine error (${res.status})`);
    }
    return (await res.json()) as T;
  }

  return { callTauri, callServer };
}
