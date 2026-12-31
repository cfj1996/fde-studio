import { describe, expect, it } from 'vitest';
import { runStudioAgentTurn } from '../bizpack/client/studioAgentClient';
import type { StudioAuthClient } from '../auth/studioAuth';
import type { BizPackWorkspaceSnapshot } from '../bizpack/bizPackStudioTypes';

const MOCK_WORKSPACE = {
  packDir: '/tmp/kp-mall',
  manifest: { id: 'kp-mall', title: 'KP 商城', version: '0.2.0' },
  scopes: [],
  objects: [],
  operations: [],
  materials: [],
} as unknown as BizPackWorkspaceSnapshot;

function makeMockAuth(status: number, body: unknown, onHeaders?: (headers: Record<string, string>) => void): StudioAuthClient {
  return {
    authFetch: async (_path: string, init?: RequestInit) => {
      if (onHeaders && init?.headers) {
        onHeaders(init.headers as Record<string, string>);
      }
      return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
    },
  } as unknown as StudioAuthClient;
}

describe('studioAgentClient commercial billing 402/429 handling', () => {
  it('forwards X-Pack-ID/X-Client-App and shows Hub recharge guidance on HTTP 402', async () => {
    let seenHeaders: Record<string, string> = {};
    const res = await runStudioAgentTurn({
      prompt: '帮我梳理商品模型',
      mentions: [],
      workspace: MOCK_WORKSPACE,
      environments: [],
      mcpServers: [],
      isHubAuthenticated: true,
      authClient: makeMockAuth(402, { error: { code: 'INSUFFICIENT_BALANCE', message: '余额不足' } }, (h) => {
        seenHeaders = h;
      }),
    });
    expect(seenHeaders['X-Pack-ID']).toBe('kp-mall');
    expect(seenHeaders['X-Client-App']).toBe('studio');
    expect(res.gatewayWarning).toContain('HTTP 402');
    expect(res.gatewayWarning).toContain('账单与额度');
  });

  it('shows actor quota guidance on HTTP 429', async () => {
    const res = await runStudioAgentTurn({
      prompt: '帮我梳理商品模型',
      mentions: [],
      workspace: MOCK_WORKSPACE,
      environments: [],
      mcpServers: [],
      isHubAuthenticated: true,
      authClient: makeMockAuth(429, { error: { code: 'ACTOR_QUOTA_EXCEEDED', message: '达到日限额' } }),
    });
    expect(res.gatewayWarning).toContain('HTTP 429');
    expect(res.gatewayWarning).toContain('思考强度');
  });
});
