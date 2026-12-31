import { afterEach, describe, expect, it, vi } from 'vitest';
import { createBizPackStudioClient } from '../bizpack/bizPackStudioClient';
import { DEFAULT_LOCAL_STUDIO_SERVER_URL, resolveStudioServerUrl } from '../bizpack/client/studioTransport';

const TAURI_KEY = '__TAURI_INTERNALS__';

function setTauriRuntime(enabled: boolean) {
  const win = window as unknown as Record<string, unknown>;
  if (enabled) {
    win[TAURI_KEY] = {};
  } else {
    delete win[TAURI_KEY];
  }
}

describe('Studio Go Engine default transport & fallback wiring', () => {
  afterEach(() => {
    setTauriRuntime(false);
    vi.unstubAllEnvs();
    vi.restoreAllMocks();
  });

  it('resolves studioServerUrl from explicit option, VITE_STUDIO_SERVER_URL, or Tauri loopback default', () => {
    expect(resolveStudioServerUrl()).toBe('');

    setTauriRuntime(true);
    expect(resolveStudioServerUrl()).toBe(DEFAULT_LOCAL_STUDIO_SERVER_URL);

    vi.stubEnv('VITE_STUDIO_SERVER_URL', 'http://127.0.0.1:9093/');
    expect(resolveStudioServerUrl()).toBe('http://127.0.0.1:9093');

    expect(resolveStudioServerUrl('http://127.0.0.1:9999/')).toBe('http://127.0.0.1:9999');
    expect(resolveStudioServerUrl('')).toBe('');
  });

  it('defaults to local Go studioserver in Tauri runtime and sends real HTTP requests', async () => {
    setTauriRuntime(true);
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        valid: true,
        publishable: true,
        pack_id: 'kp-mall',
        version: '1.0.0',
        issues: [],
        unresolved_conflicts: 0,
      }),
    });

    const client = createBizPackStudioClient({
      seedDemo: true,
      persistProjects: false,
      fetchImpl: fetchMock as unknown as typeof fetch,
    });

    const res = await client.validatePack('/workspace/packs/kp-mall');
    expect(fetchMock).toHaveBeenCalledWith(
      'http://127.0.0.1:8093/studio/v2/validate',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ 'Content-Type': 'application/json' }),
      }),
    );
    expect(res.valid).toBe(true);
    expect(res.pack_id).toBe('kp-mall');
  });

  it('falls back gracefully on network TypeError when studioServerUrl was not explicitly forced', async () => {
    setTauriRuntime(true);
    const fetchMock = vi.fn().mockRejectedValue(new TypeError('Failed to fetch'));

    const client = createBizPackStudioClient({
      seedDemo: true,
      persistProjects: false,
      fetchImpl: fetchMock as unknown as typeof fetch,
    });

    const res = await client.validatePack('/workspace/packs/kp-mall');
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(res.pack_id).toBe('kp-mall');
  });

  it('still throws real HTTP 4xx/5xx responses from a live studioserver', async () => {
    setTauriRuntime(true);
    const fetchMock = vi.fn().mockResolvedValue({
      ok: false,
      status: 400,
      json: async () => ({ error: { code: 'invalid_pack_dir', message: 'pack_dir is outside allowed_root' } }),
    });

    const client = createBizPackStudioClient({
      seedDemo: true,
      persistProjects: false,
      fetchImpl: fetchMock as unknown as typeof fetch,
    });

    await expect(client.validatePack('/etc/passwd')).rejects.toThrow('pack_dir is outside allowed_root');
  });

  it('throws network TypeError when studioServerUrl was explicitly forced', async () => {
    const fetchMock = vi.fn().mockRejectedValue(new TypeError('Failed to fetch'));

    const client = createBizPackStudioClient({
      studioServerUrl: 'http://127.0.0.1:8099',
      seedDemo: true,
      persistProjects: false,
      fetchImpl: fetchMock as unknown as typeof fetch,
    });

    await expect(client.validatePack('/workspace/packs/kp-mall')).rejects.toThrow('Failed to fetch');
  });
});
