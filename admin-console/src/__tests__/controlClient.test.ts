import { describe, expect, it, vi } from 'vitest';
import {
  ControlApiError,
  createControlClient,
  evaluateEnvMatch,
} from '../api/controlClient';

describe('ControlPlaneClient & env-match helpers', () => {
  it('enforces physical connector.env == hub.env lock on pack install', async () => {
    const client = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });
    const gov = await client.getPackGovernance();

    const mismatched = gov.pendingReleases.find((r) => r.releaseId === 'rel-20261227-02')!;
    const check = evaluateEnvMatch(mismatched, 'prod');
    expect(check.matched).toBe(false);
    expect(check.errorCode).toBe('ErrEnvMismatch');
    expect(check.mismatches).toEqual([
      { connectorId: 'mall-api', connectorEnv: 'dev', hubEnv: 'prod' },
    ]);

    await expect(client.installPack(mismatched.releaseId)).rejects.toMatchObject({
      status: 400,
      code: 'ErrEnvMismatch',
    });

    const matched = gov.pendingReleases.find((r) => r.releaseId === 'rel-20261227-01')!;
    const installed = await client.installPack(matched.releaseId);
    expect(installed.packId).toBe('store-replenish');
    expect(installed.activeVersion).toBe('2.2.0');
    expect(installed.previousVersion).toBe('2.1.0');
  });

  it('rotates KMS envelope key_version and records an audit entry', async () => {
    const client = createControlClient({ mode: 'demo' });
    const rotation = await client.rotateConnectorKey('mall-api');
    expect(rotation.previousKeyVersion).toBe(4);
    expect(rotation.newKeyVersion).toBe(5);
    expect(rotation.cipher).toBe('AES-256-GCM');

    const connectors = await client.listConnectors();
    const mall = connectors.find((c) => c.id === 'mall-api')!;
    expect(mall.secretEnvelope.keyVersion).toBe(5);
    expect(mall.secretEnvelope.plaintextStored).toBe(false);

    const audits = await client.listAuditLogs({ traceId: rotation.traceId });
    expect(audits).toHaveLength(1);
    expect(audits[0].outcome).toBe('key_rotated');
  });

  it('probes getUserPermissions with namespace isolation and Fail-Closed behavior', async () => {
    const client = createControlClient({ mode: 'demo' });

    const okProbe = await client.probeUserPermissions('mall-api', 'u-store-mgr-08');
    expect(okProbe.status).toBe('ok');
    expect(okProbe.namespacedPermissions).toContain('mall-api::mall:sku:publish');
    expect(okProbe.dataScopes.store_ids).toContain('STORE-SH-001');

    const degradedProbe = await client.probeUserPermissions('pos-legacy-api', 'u-store-mgr-08');
    expect(degradedProbe.status).toBe('denied_fail_closed');
    expect(degradedProbe.namespacedPermissions).toEqual([]);
    expect(degradedProbe.errorCode).toBe('UPSTREAM_DOWN');
  });

  it('supports 3-second pe revocation, 3-level kill-switches, and manual_review unlock', async () => {
    const client = createControlClient({ mode: 'demo' });

    const rev = await client.revokeUserEpoch('u-store-mgr-08', 'Lost device');
    expect(rev.previousPe).toBe(3);
    expect(rev.newPe).toBe(4);
    expect(rev.effectiveWithinSeconds).toBe(3);

    const ks = await client.activateKillSwitch({
      id: 'ks-pack-store-replenish',
      scope: 'pack',
      targetId: 'store-replenish',
      targetLabel: 'Pack: store-replenish',
      mode: 'readonly',
      reason: 'WMS latency spike',
    });
    expect(ks.active).toBe(true);
    expect(ks.mode).toBe('readonly');

    const cleared = await client.deactivateKillSwitch('ks-pack-store-replenish');
    expect(cleared.active).toBe(false);

    const resolved = await client.resolveManualReview(
      'chg-77210',
      'abort_and_unlock',
      'INC-8820 verified rolled back',
    );
    expect(resolved.status).toBe('resolved_aborted');
  });

  it('calls exact /control/v1/* routes in live mode and falls back on network errors', async () => {
    const fetchMock = vi.fn<typeof fetch>();
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          id: 'ks-pack-1',
          scope: 'pack',
          targetId: 'store-replenish',
          targetLabel: 'Pack: store-replenish',
          mode: 'readonly',
          active: true,
          reason: 'Incident',
          activatedBy: 'admin',
          activatedAt: '2026-12-27T02:50:00Z',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const liveClient = createControlClient({
      baseUrl: 'https://hub.internal',
      adminToken: 'admin-jwt-token',
      mode: 'live',
      fallbackToDemoOnNetworkError: false,
      fetchImpl: fetchMock,
    });

    await liveClient.activateKillSwitch({
      scope: 'pack',
      targetId: 'store-replenish',
      targetLabel: 'Pack: store-replenish',
      mode: 'readonly',
      reason: 'Incident',
    });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('https://hub.internal/control/v1/kill-switches');
    expect(init?.method).toBe('POST');
    expect((init?.headers as Record<string, string>).Authorization).toBe(
      'Bearer admin-jwt-token',
    );
    expect((init?.headers as Record<string, string>)['X-Hub-Trace-Id']).toMatch(/^admin-ui-/);

    // Structured API error (e.g., 400 ErrEnvMismatch) is propagated without silent fallback
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ code: 'ErrEnvMismatch', message: 'dev != prod' }), {
        status: 400,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    await expect(liveClient.installPack('rel-bad')).rejects.toBeInstanceOf(ControlApiError);

    // Network failure with fallback enabled switches cleanly to demo mode
    const fallbackFetch = vi.fn<typeof fetch>().mockRejectedValueOnce(new TypeError('Failed to fetch'));
    const resilientClient = createControlClient({
      baseUrl: 'https://unreachable.local',
      mode: 'live',
      fallbackToDemoOnNetworkError: true,
      fetchImpl: fallbackFetch,
    });
    const connectors = await resilientClient.listConnectors();
    expect(connectors.length).toBeGreaterThanOrEqual(4);
    expect(resilientClient.getMode()).toBe('demo');
  });
});
