import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { describe, expect, it, vi } from 'vitest';
import { createBizRuntimeClient } from '../api/bizRuntimeClient';
import { BizPacksPage } from '../pages/biz/BizPacksPage';
import { PackCapabilityGrantsTab } from '../pages/biz/PackCapabilityGrantsTab';

function renderWithAntd(ui: React.ReactElement) {
  return render(
    <ConfigProvider locale={zhCN} button={{ autoInsertSpace: false }}>
      {ui}
    </ConfigProvider>,
  );
}

function addSelectTag(selectTestId: string, value: string) {
  const selectRoot = screen.getByTestId(selectTestId);
  const input = selectRoot.querySelector('input') as HTMLInputElement;
  fireEvent.focus(input);
  fireEvent.change(input, { target: { value: `${value},` } });
}

describe('PackCapabilityGrantsTab — Zero-Source Contract Stub & Cross-Pack Grants', () => {
  it('loads and displays zero-source PackContractStub with @pii/@confidential taint tags and worst-case read budget via PackDetailDrawer tab', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const stubSpy = vi.spyOn(client, 'getPackContractStub');

    renderWithAntd(<BizPacksPage client={client} />);
    fireEvent.click(await screen.findByTestId('pack-detail-kp-mall'));

    // Switch to 3rd tab: 跨包能力授权
    fireEvent.click(await screen.findByText('跨包能力授权'));
    expect(await screen.findByText(/仅含类型签名，不含任何源码与密钥/)).toBeInTheDocument();

    // Load contract stub for default non-revoked version (0.2.0)
    fireEvent.click(screen.getByTestId('load-contract-stub-btn'));

    await waitFor(() => expect(stubSpy).toHaveBeenCalledWith('kp-mall', '0.2.0'));
    expect(await screen.findByTestId('contract-stub-table')).toBeInTheDocument();
    expect(screen.getByTestId('stub-contract-sha256')).toHaveTextContent(
      'sha256:6c4d2e8f1a9b3c5d7e0f2a4b6c8d0e1f3a5b7c9d1e3f5a7b9c1d3e5f7a9b0c2d',
    );

    const stubTable = screen.getByTestId('contract-stub-table');
    expect(within(stubTable).getByText('get_member_profile')).toBeInTheDocument();
    expect(within(stubTable).getByText('list_sku_inventory')).toBeInTheDocument();
    expect(within(stubTable).getByText('@pii')).toBeInTheDocument();
    expect(within(stubTable).getByText('@confidential')).toBeInTheDocument();
    expect(within(stubTable).getByTestId('stub-read-budget-get_member_profile')).toHaveTextContent(
      '最多 2 次读调用',
    );
    expect(within(stubTable).getByTestId('stub-read-budget-list_sku_inventory')).toHaveTextContent(
      '最多 1 次读调用',
    );
  }, 15000);

  it('rejects "*" wildcard grant and creates granular cross-pack grant for explicit allowed_exports', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const createSpy = vi.spyOn(client, 'createCapabilityGrant');
    const packs = await client.listPacks();

    renderWithAntd(<PackCapabilityGrantsTab pack={packs[0]} client={client} />);
    expect(await screen.findByTestId('capability-grants-table')).toBeInTheDocument();

    // Enter consumer_pack_id and wildcard "*"
    fireEvent.change(screen.getByTestId('grant-consumer-pack-input'), {
      target: { value: 'kp-analytics' },
    });
    addSelectTag('grant-exports-select', '*');
    fireEvent.click(screen.getByTestId('create-grant-btn'));

    expect(await screen.findByTestId('grant-error-alert')).toHaveTextContent('禁止使用通配符 "*" 授权');
    expect(createSpy).not.toHaveBeenCalled();

    // Remove "*" tag via remove icon and verify it disappears, then add explicit allowed_exports
    const selectRoot = screen.getByTestId('grant-exports-select');
    const removeIcon = selectRoot.querySelector('.ant-select-selection-item-remove') as HTMLElement;
    expect(removeIcon).not.toBeNull();
    fireEvent.mouseDown(removeIcon);
    fireEvent.click(removeIcon);
    await waitFor(() =>
      expect(selectRoot.querySelector('.ant-select-selection-item')).toBeNull(),
    );

    addSelectTag('grant-exports-select', 'get_member_profile');
    addSelectTag('grant-exports-select', 'list_sku_inventory');
    await waitFor(() =>
      expect(selectRoot.querySelectorAll('.ant-select-selection-item')).toHaveLength(2),
    );
    fireEvent.click(screen.getByTestId('create-grant-btn'));

    await waitFor(() =>
      expect(createSpy).toHaveBeenCalledWith({
        consumer_pack_id: 'kp-analytics',
        provider_pack_id: 'kp-mall',
        provider_version: undefined,
        allowed_exports: ['get_member_profile', 'list_sku_inventory'],
      }),
    );

    expect(await screen.findByTestId('grant-success-alert')).toHaveTextContent('kp-analytics');
    const grantsTable = screen.getByTestId('capability-grants-table');
    expect(within(grantsTable).getByText('kp-analytics')).toBeInTheDocument();
    expect(within(grantsTable).getByText('list_sku_inventory')).toBeInTheDocument();
  }, 15000);

  it('revokes an existing grant with reason and updates its status tag to 已吊销', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const revokeSpy = vi.spyOn(client, 'revokeCapabilityGrant');
    const packs = await client.listPacks();

    renderWithAntd(<PackCapabilityGrantsTab pack={packs[0]} client={client} />);
    expect(await screen.findByTestId('grant-status-cgrant_demo_001')).toHaveTextContent('生效中');

    fireEvent.click(screen.getByTestId('revoke-grant-btn-cgrant_demo_001'));
    const reasonInput = await screen.findByTestId('revoke-grant-reason-cgrant_demo_001');
    fireEvent.change(reasonInput, { target: { value: '下线 CRM 跨包会员查询' } });

    const confirmBtn = await screen.findByText('确认吊销');
    fireEvent.click(confirmBtn.closest('button') ?? confirmBtn);

    await waitFor(() =>
      expect(revokeSpy).toHaveBeenCalledWith('cgrant_demo_001', '下线 CRM 跨包会员查询'),
    );
    expect(await screen.findByTestId('grant-status-cgrant_demo_001')).toHaveTextContent('已吊销');
  }, 15000);

  it('sends exact REST endpoints, query params, and payloads in live mode', async () => {
    const calls: Array<{ url: string; method?: string; body?: string }> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      calls.push({ url, method: init?.method, body: init?.body ? String(init.body) : undefined });
      if (url.includes('/contract-stub')) {
        return new Response(
          JSON.stringify({
            pack_id: 'kp-mall',
            version: '0.2.0',
            exported_contract_sha256: 'sha256:abc',
            exports: {},
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (init?.method === 'GET') {
        return new Response(JSON.stringify({ items: [] }), { status: 200 });
      }
      return new Response(
        JSON.stringify({
          id: 'g_1',
          tenant_id: 't1',
          consumer_pack_id: 'kp-crm',
          provider_pack_id: 'kp-mall',
          allowed_exports: ['get_member_profile'],
          granted_by: 'admin',
          granted_at: '2026-12-30T10:00:00Z',
        }),
        { status: 200 },
      );
    });

    const client = createBizRuntimeClient({ mode: 'live', baseUrl: '/hub/api', fetchImpl: fetchMock as typeof fetch });
    await client.getPackContractStub('kp-mall', '0.2.0');
    await client.listCapabilityGrants({ provider_pack_id: 'kp-mall', consumer_pack_id: 'kp-crm', include_revoked: true });
    await client.createCapabilityGrant({
      consumer_pack_id: 'kp-crm',
      provider_pack_id: 'kp-mall',
      provider_version: '0.2.0',
      allowed_exports: ['get_member_profile'],
    });
    await client.revokeCapabilityGrant('g_1', 'expired');

    expect(calls[0]).toEqual({
      url: '/hub/api/control/v2/bizruntime/packs/kp-mall/versions/0.2.0/contract-stub',
      method: 'GET',
      body: undefined,
    });
    expect(calls[1].url).toBe(
      '/hub/api/control/v2/bizruntime/capability-grants?consumer_pack_id=kp-crm&provider_pack_id=kp-mall&include_revoked=true',
    );
    expect(calls[2]).toEqual({
      url: '/hub/api/control/v2/bizruntime/capability-grants',
      method: 'POST',
      body: JSON.stringify({
        consumer_pack_id: 'kp-crm',
        provider_pack_id: 'kp-mall',
        provider_version: '0.2.0',
        allowed_exports: ['get_member_profile'],
      }),
    });
    expect(calls[3]).toEqual({
      url: '/hub/api/control/v2/bizruntime/capability-grants/g_1',
      method: 'DELETE',
      body: JSON.stringify({ reason: 'expired' }),
    });
  });
});
