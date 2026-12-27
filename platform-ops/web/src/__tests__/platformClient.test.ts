import { describe, expect, it, vi } from 'vitest';
import {
  computeCircuitBreaker,
  createPlatformClient,
  PlatformApiError,
} from '../api/platformClient';
import { maskSecret } from '../utils/masking';

describe('maskSecret', () => {
  it('masks standard prefixed API keys without exposing middle plaintext', () => {
    const raw = 'sk-proj-ULTRASECRET9876543219a2f';
    const masked = maskSecret(raw);
    expect(masked).toBe('sk-...9a2f');
    expect(masked).not.toContain('ULTRASECRET');
  });

  it('masks short keys completely', () => {
    expect(maskSecret('short')).toBe('***');
    expect(maskSecret('')).toBe('***');
  });
});

describe('PlatformApiClient', () => {
  it('enforces Vendor RBAC in demo mode (vendor_billing blocked from key rotation & suspension, allowed budget edit)', async () => {
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_billing' });

    await expect(client.rotateKmsKey()).rejects.toThrow(PlatformApiError);
    await expect(client.suspendTenant('tenant-huadong-fin')).rejects.toThrow(
      PlatformApiError,
    );

    const updated = await client.updateTenant('tenant-acmecorp-retail', {
      daily_budget_usd: 200,
      monthly_budget_usd: 4000,
      daily_token_limit: 5_000_000,
    });
    expect(updated.daily_budget_usd).toBe(200);
  });

  it('masks provider API key immediately and increments key_version on KMS rotation', async () => {
    const client = createPlatformClient({ mode: 'demo', role: 'vendor_super_admin' });
    const rawSecret = 'sk-test-NEVERLEAKTHISKEY8f1c';

    const created = await client.createProvider({
      name: 'Test Backup Model',
      vendor: 'deepseek',
      model: 'deepseek-chat',
      base_url: 'https://api.deepseek.com/v1',
      tier: 'fast',
      priority: 3,
      api_key: rawSecret,
      input_cost_per_1k: 0.0002,
      output_cost_per_1k: 0.0008,
    });

    expect(created.masked_api_key).toBe('sk-...8f1c');
    expect(JSON.stringify(created)).not.toContain(rawSecret);

    const rotated = await client.rotateKmsKey();
    expect(rotated.current_version).toBe(rotated.previous_version + 1);
    const providers = await client.listProviders();
    expect(providers.every((p) => p.key_version === rotated.current_version)).toBe(true);
    expect(JSON.stringify(providers)).not.toContain(rawSecret);
  });

  it('computes circuit-breaker states accurately', () => {
    expect(computeCircuitBreaker(100, 1000, 10, 100, 100, 1000)).toBe('OK');
    expect(computeCircuitBreaker(850, 1000, 10, 100, 100, 1000)).toBe('NEAR_LIMIT');
    expect(computeCircuitBreaker(100, 1000, 105, 100, 100, 1000)).toBe(
      'TRIPPED_HARD_CUTOFF',
    );
  });

  it('sends X-Vendor-Role header when toggled to live mode', async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => [],
    });
    vi.stubGlobal('fetch', fetchMock);

    try {
      const client = createPlatformClient({
        mode: 'live',
        baseUrl: 'http://localhost:8090',
        role: 'vendor_ops',
        operator: 'ops@vendor.io',
      });
      await client.listTenants();

      expect(fetchMock).toHaveBeenCalledWith(
        'http://localhost:8090/platform/v1/tenants',
        expect.objectContaining({
          headers: expect.objectContaining({
            'X-Vendor-Role': 'vendor_ops',
            'X-Vendor-Operator': 'ops@vendor.io',
          }),
        }),
      );
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
