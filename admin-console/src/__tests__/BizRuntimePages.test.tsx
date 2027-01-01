import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { describe, expect, it, vi } from 'vitest';
import {
  BizRuntimeApiError,
  createBizRuntimeClient,
} from '../api/bizRuntimeClient';
import { createControlClient } from '../api/controlClient';
import { App } from '../App';
import { BizAuditPage } from '../pages/biz/BizAuditPage';
import { BizEnvOAuthPage } from '../pages/biz/BizEnvOAuthPage';
import { BizKillSwitchPage } from '../pages/biz/BizKillSwitchPage';
import { BizPacksPage } from '../pages/biz/BizPacksPage';
import { validatePackFile } from '../pages/biz/UploadPackModal';

function renderWithAntd(ui: React.ReactElement) {
  return render(
    <ConfigProvider locale={zhCN} button={{ autoInsertSpace: false }}>
      {ui}
    </ConfigProvider>,
  );
}

function clickButtonByText(text: string | RegExp, root: HTMLElement = document.body) {
  const label = within(root).getByText(text);
  const btn = label.closest('button') ?? label;
  fireEvent.click(btn);
}

async function clickAsyncButtonByText(text: string | RegExp, root: HTMLElement = document.body) {
  const label = await within(root).findByText(text);
  const btn = label.closest('button') ?? label;
  fireEvent.click(btn);
}

describe('BizRuntimeClient — frozen /control/v2/bizruntime/* live contract', () => {
  it('issues exact REST routes with Bearer token and parses error envelopes', async () => {
    const calls: Array<{ url: string; method: string; auth?: string; body?: string }> = [];
    const fetchImpl = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const headers = (init?.headers ?? {}) as Record<string, string>;
      calls.push({
        url,
        method: init?.method ?? 'GET',
        auth: headers.Authorization,
        body: typeof init?.body === 'string' ? init.body : undefined,
      });

      if (url.endsWith('/packs')) return new Response(JSON.stringify({ items: [] }), { status: 200 });
      if (url.includes('/diff?')) {
        return new Response(
          JSON.stringify({
            pack_id: 'kp-mall', from_version: '0.1.0', to_version: '0.2.0',
            changes: [], highest_risk: 'low', high_risk_count: 0, breaking_count: 0,
          }),
          { status: 200 },
        );
      }
      if (url.endsWith('/env') && init?.method === 'PUT') {
        return new Response(
          JSON.stringify({ error: { code: 'manual_token_forbidden', message: '生产环境禁止手填 token' } }),
          { status: 400 },
        );
      }
      if (url.includes('/release-requests') && init?.method === 'GET') {
        return new Response(JSON.stringify({ items: [] }), { status: 200 });
      }
      if (url.endsWith('/release-requests') && init?.method === 'POST') {
        return new Response(JSON.stringify({ release_request: { id: 'rel_1', status: 'pending_review' } }), { status: 201 });
      }
      if (url.endsWith('/approve')) {
        return new Response(JSON.stringify({ release_request: { id: 'rel_1', status: 'active' }, release: { active_version: '0.2.0' } }), { status: 200 });
      }
      if (url.endsWith('/reject')) {
        return new Response(JSON.stringify({ release_request: { id: 'rel_1', status: 'rejected' } }), { status: 200 });
      }
      if (url.endsWith('/revoke')) {
        return new Response(JSON.stringify({ version: { pack_id: 'kp-mall', version: '0.2.0', status: 'revoked' } }), { status: 200 });
      }
      if (url.includes('/release-audit')) {
        return new Response(JSON.stringify({ items: [] }), { status: 200 });
      }
      if (url.endsWith('/envs/prod/rollback')) {
        return new Response(JSON.stringify({ release: { env_id: 'prod', active_version: '0.0.9' } }), { status: 200 });
      }
      if (url.includes('/audit')) {
        return new Response(JSON.stringify({ items: [], total: 0 }), { status: 200 });
      }
      return new Response(JSON.stringify({ deleted: true }), { status: 200 });
    });

    const client = createBizRuntimeClient({
      baseUrl: '/hub/api',
      accessToken: 'jwt-admin-123',
      mode: 'live',
      fetchImpl: fetchImpl as unknown as typeof fetch,
    });

    expect(await client.listPacks()).toEqual([]);
    await client.diffVersions('kp-mall', '0.1.0', '0.2.0');
    await client.deleteKillSwitch('kp-mall', 'op_write');
    await client.queryAudit({ pack_id: 'kp-mall', fde_user_id: 'fde_alice', kind: 'WRITE_INTENT' });
    await client.listReleaseRequests({ status: 'pending_review' });
    await client.createReleaseRequest({ pack_id: 'kp-mall', version: '0.2.0', env_id: 'prod', release_notes: 'ready' });
    await client.approveReleaseRequest('rel_1', { decision_note: 'ok', confirm_high_risk: true });
    await client.rejectReleaseRequest('rel_1', { decision_note: 'needs fix' });
    await client.revokePackVersion('kp-mall', '0.2.0', 'security flaw');
    await client.listReleaseAudit('kp-mall');
    await client.rollbackPackEnv('kp-mall', 'prod', '0.0.9');

    const rejected = client.saveProdEnv('kp-mall', {
      base_url: 'https://mall.example.com',
      allowed_hosts: ['mall.example.com'],
      oauth_discovery_url: 'https://auth.example.com/.well-known/oauth-authorization-server',
      oauth_client_id: 'cid',
      permission_keys_path: '/api/permission-keys',
    });
    await expect(rejected).rejects.toBeInstanceOf(BizRuntimeApiError);
    await expect(rejected).rejects.toMatchObject({ code: 'manual_token_forbidden', status: 400 });

    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      'GET /hub/api/control/v2/bizruntime/packs',
      'GET /hub/api/control/v2/bizruntime/packs/kp-mall/diff?from=0.1.0&to=0.2.0',
      'DELETE /hub/api/control/v2/bizruntime/kill-switches?pack_id=kp-mall&op_id=op_write',
      'GET /hub/api/control/v2/bizruntime/audit?pack_id=kp-mall&fde_user_id=fde_alice&kind=WRITE_INTENT',
      'GET /hub/api/control/v2/bizruntime/release-requests?status=pending_review',
      'POST /hub/api/control/v2/bizruntime/release-requests',
      'POST /hub/api/control/v2/bizruntime/release-requests/rel_1/approve',
      'POST /hub/api/control/v2/bizruntime/release-requests/rel_1/reject',
      'POST /hub/api/control/v2/bizruntime/packs/kp-mall/versions/0.2.0/revoke',
      'GET /hub/api/control/v2/bizruntime/release-audit?pack_id=kp-mall',
      'POST /hub/api/control/v2/bizruntime/packs/kp-mall/envs/prod/rollback',
      'PUT /hub/api/control/v2/bizruntime/packs/kp-mall/env',
    ]);
    const rollbackCall = calls.find((c) => c.url.endsWith('/envs/prod/rollback'));
    expect(JSON.parse(rollbackCall?.body ?? '{}')).toEqual({ target_version: '0.0.9' });
    expect(calls.every((c) => c.auth === 'Bearer jwt-admin-123')).toBe(true);
  });
});

describe('BizPacksPage — upload, candidate modal, diff drawer, promote & rollback', () => {
  it('validates .fdepack extension, uploads signed bundle, and opens Diff drawer', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });

    expect(validatePackFile(new File(['bad'], 'evil.zip'))).toContain('.fdepack');
    expect(validatePackFile(new File(['ok'], 'kp-mall-v0.3.0.fdepack'))).toBeNull();

    renderWithAntd(<BizPacksPage client={client} />);
    expect(await screen.findByText('kp-mall')).toBeInTheDocument();
    expect(screen.getByText('0.1.0')).toBeInTheDocument();
    expect(screen.getByText('0.2.0')).toBeInTheDocument();
    expect(screen.getByText('fde_alice')).toBeInTheDocument();

    clickButtonByText('上传 .fdepack 包');
    const modal = (await screen.findByText('上传签名业务包（.fdepack）')).closest('.ant-modal') as HTMLElement;
    const firstInput = modal.querySelector('input[type="file"]') as HTMLInputElement;
    fireEvent.change(firstInput, { target: { files: [new File(['bad'], 'notes.txt')] } });
    expect(await within(modal).findByText(/仅支持上传 \.fdepack 签名业务包文件/)).toBeInTheDocument();

    const freshInput = modal.querySelector('input[type="file"]') as HTMLInputElement;
    fireEvent.change(freshInput, { target: { files: [new File(['signed'], 'kp-mall-v0.3.0.fdepack')] } });
    expect(await within(modal).findByText('已选文件')).toBeInTheDocument();
    clickButtonByText('上传并验签入库', modal);
    expect(await screen.findByText(/kp-mall@0\.3\.0 验签入库成功/)).toBeInTheDocument();

    clickButtonByText('查看 Diff');
    expect(await screen.findByText(/版本变更对比（Diff）：kp-mall/)).toBeInTheDocument();
    expect(await screen.findByText('破坏性变更')).toBeInTheDocument();
    expect(screen.getByText('set_member_tier_prices')).toBeInTheDocument();
  }, 15000);

  // Security upgrade: insecure "一键转正" direct-promote bypass removed; candidate promotion now
  // routes through governed Release Approval (pending_review + SoD + Pre-Flight High-Risk Diff).
  it('assigns candidate testers, submits governed prod review (no一键转正 bypass), and rolls back via Popconfirm', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const assignSpy = vi.spyOn(client, 'assignCandidate');
    const submitReviewSpy = vi.spyOn(client, 'createReleaseRequest');
    const rollbackSpy = vi.spyOn(client, 'rollbackProd');

    renderWithAntd(<BizPacksPage client={client} />);
    expect(await screen.findByText('kp-mall')).toBeInTheDocument();
    expect(screen.queryByText('一键转正')).toBeNull();

    clickButtonByText('指定灰度');
    const candModal = (await screen.findByText(/指定候选版本与验收账号：kp-mall/)).closest('.ant-modal') as HTMLElement;
    clickButtonByText('保存灰度路由', candModal);
    await waitFor(() =>
      expect(assignSpy).toHaveBeenCalledWith('kp-mall', expect.objectContaining({ version: '0.2.0' })),
    );

    clickButtonByText('提交生产审核');
    await clickAsyncButtonByText('确认提审');
    await waitFor(() =>
      expect(submitReviewSpy).toHaveBeenCalledWith(
        expect.objectContaining({ pack_id: 'kp-mall', version: '0.2.0', env_id: 'prod' }),
      ),
    );
    expect(await screen.findByText(/已为 kp-mall@0\.2\.0 创建生产发布审核单/)).toBeInTheDocument();

    clickButtonByText('版本回滚');
    await clickAsyncButtonByText('确认回滚');
    await waitFor(() => expect(rollbackSpy).toHaveBeenCalledWith('kp-mall'));
    expect(await screen.findByText(/kp-mall 已回滚至正式版本 0\.0\.9/)).toBeInTheDocument();
  }, 15000);
});

describe('BizEnvOAuthPage — production OAuth config & 6-check conformance report', () => {
  it('shows no-manual-token alert, saves OAuth config, and renders conformance report', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const saveSpy = vi.spyOn(client, 'saveProdEnv');
    const confSpy = vi.spyOn(client, 'runConformance');

    renderWithAntd(<BizEnvOAuthPage client={client} />);

    expect(await screen.findByText('生产环境严禁手填员工 Token')).toBeInTheDocument();
    expect(await screen.findByText('已配置密文（不回传明文）')).toBeInTheDocument();

    const baseUrlInput = await screen.findByDisplayValue('https://mall.example.com');
    fireEvent.change(baseUrlInput, { target: { value: 'https://prod-mall.example.com' } });
    clickButtonByText('保存生产环境配置');

    await waitFor(() =>
      expect(saveSpy).toHaveBeenCalledWith(
        'kp-mall',
        expect.objectContaining({ base_url: 'https://prod-mall.example.com' }),
      ),
    );
    expect(await screen.findByText(/已保存 kp-mall 生产环境与 OAuth 2\.1 配置/)).toBeInTheDocument();

    clickButtonByText('运行 6 项协议自检');
    await waitFor(() => expect(confSpy).toHaveBeenCalled());
    expect(await screen.findByText('6 项协议自检全部通过')).toBeInTheDocument();
    expect(screen.getByText('discovery_rfc8414')).toBeInTheDocument();
    expect(screen.getByText('permission_keys_contract')).toBeInTheDocument();
  }, 15000);
});

describe('BizKillSwitchPage — manual vs drift_auto rules & create/remove', () => {
  it('renders manual and drift_auto tags, creates a rule, and removes via Popconfirm', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const upsertSpy = vi.spyOn(client, 'upsertKillSwitch');
    const deleteSpy = vi.spyOn(client, 'deleteKillSwitch');

    renderWithAntd(<BizKillSwitchPage client={client} />);

    expect(await screen.findByText('set_member_tier_prices')).toBeInTheDocument();
    expect(screen.getByText('sync_flash_coupon')).toBeInTheDocument();
    expect(screen.getByText('人工熔断（manual）')).toBeInTheDocument();
    expect(screen.getByText('漂移自动熔断（drift_auto）')).toBeInTheDocument();

    clickButtonByText('新增熔断规则');
    const modal = (await screen.findByPlaceholderText(/说明本次人工熔断或降级原因/)).closest('.ant-modal') as HTMLElement;
    fireEvent.change(within(modal).getByPlaceholderText(/说明本次人工熔断或降级原因/), {
      target: { value: '灰度演练全包只读' },
    });
    clickButtonByText('立即生效', modal);

    await waitFor(() =>
      expect(upsertSpy).toHaveBeenCalledWith(
        expect.objectContaining({ pack_id: 'kp-mall', mode: 'readonly', reason: '灰度演练全包只读' }),
      ),
    );
    expect(await screen.findByText('全包级别')).toBeInTheDocument();

    const firstDeleteBtn = screen.getAllByText('解除熔断')[0].closest('button')!;
    fireEvent.click(firstDeleteBtn);
    await clickAsyncButtonByText('确认解除');
    await waitFor(() => expect(deleteSpy).toHaveBeenCalled());
  }, 15000);
});

describe('BizAuditPage — dual identity, readback status, filtering & detail drawer', () => {
  it('renders dual identity records, filters by user/kind, and inspects sanitized_input', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const querySpy = vi.spyOn(client, 'queryAudit');

    renderWithAntd(<BizAuditPage client={client} />);

    expect(await screen.findByText(/两阶段不可变审计日志（共 3 条）/)).toBeInTheDocument();
    expect(screen.getAllByText('FDE: fde_alice').length).toBeGreaterThan(0);
    expect(screen.getAllByText('上游: op_alice').length).toBeGreaterThan(0);
    expect(screen.getAllByText('cfm_9a8b7c6d').length).toBeGreaterThan(0);
    expect(screen.getByText('已核实')).toBeInTheDocument();

    fireEvent.change(screen.getByPlaceholderText(/FDE 账号/), { target: { value: 'fde_alice' } });
    clickButtonByText('查询审计');
    await waitFor(() =>
      expect(querySpy).toHaveBeenCalledWith(expect.objectContaining({ fde_user_id: 'fde_alice' })),
    );

    const firstDetailBtn = screen.getAllByText('查看明细')[0].closest('button')!;
    fireEvent.click(firstDetailBtn);
    expect(await screen.findByText('不可变审计事件明细')).toBeInTheDocument();
    expect(screen.getByText(/KP-2026-01/)).toBeInTheDocument();
  }, 15000);
});

describe('App HubTabRouter — navigates unified FDE Hub workspaces', () => {
  it('switches across BizPack runtime tabs cleanly', async () => {
    const controlClient = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });
    const bizClient = createBizRuntimeClient({ mode: 'demo' });

    const { container } = renderWithAntd(
      <App client={controlClient} bizClient={bizClient} initialTab="biz-packs" />,
    );
    const nav = container.querySelector('.sidebar-nav') as HTMLElement;
    expect(nav).not.toBeNull();

    expect(await screen.findByText('业务包与灰度发布')).toBeInTheDocument();

    // 环境与认证已收归进「业务包详情」抽屉（跟着包走）
    fireEvent.click(await screen.findByTestId('pack-detail-kp-mall'));
    expect(await screen.findByText(/一包一平台 · 环境与认证跟着业务包走/)).toBeInTheDocument();
    const saveEnvBtn = await screen.findByTestId('save-pack-env-btn');
    fireEvent.click(saveEnvBtn);
    expect(await screen.findByText(/已保存 kp-mall \[test\] 环境与认证配置/)).toBeInTheDocument();

    // 发布审核导航及实时待审核徽标
    expect(await screen.findByTestId('nav-pending-releases-badge')).toHaveTextContent('1');
    fireEvent.click(within(nav).getByText('发布审核'));
    expect(await screen.findByText('发布审核与治理')).toBeInTheDocument();

    fireEvent.click(within(nav).getByText('熔断与漂移'));
    expect(await screen.findByText('熔断与漂移自动停用（Kill-Switch）')).toBeInTheDocument();

    fireEvent.click(within(nav).getByText('两阶段审计'));
    expect(await screen.findByText(/两阶段不可变审计日志/)).toBeInTheDocument();
  }, 15000);

  it('preserves topbar badges and shared Knowledge/Identity tabs', async () => {
    const { setActiveLocale } = await import('../i18n');
    setActiveLocale('en-US');
    try {
      const controlClient = createControlClient({ mode: 'demo', initialHubEnv: 'prod' });
      const { container } = render(<App client={controlClient} />);
      const nav = container.querySelector('.sidebar-nav') as HTMLElement;

      expect(await screen.findByTestId('topbar-perm-health')).toHaveTextContent(
        'Fail-Closed Perms: 3/4 Healthy',
      );
      expect(screen.getByTestId('topbar-cb-health')).toHaveTextContent('Circuit Breakers: 1 OPEN');
      expect(screen.getByTestId('topbar-connection-mode')).toHaveTextContent('Demo Fallback');

      fireEvent.click(within(nav).getByText('Rule Knowledge Base'));
      expect(await screen.findByText(/Governed Rule Knowledge Base/i)).toBeInTheDocument();

      fireEvent.click(within(nav).getByText('Identity & Platform Ops'));
      expect(await screen.findByText(/Identity Mapping & Platform Ops/i)).toBeInTheDocument();
    } finally {
      setActiveLocale('zh-CN');
    }
  }, 15000);
});
