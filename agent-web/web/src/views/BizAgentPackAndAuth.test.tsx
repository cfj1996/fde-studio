import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { App } from '../App';
import { createAgentClient } from '../api/agentClient';
import { createBizSessionClient } from '../api/bizSessionClient';
import { AgentLoginPanel } from '../components/auth/AgentLoginPanel';
import { BizAgentView } from './BizAgentView';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('BizAgentView dynamic pack list & Agent Web HttpOnly cookie employee auth', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
    window.history.replaceState({}, '', '/agent/');
  });

  afterEach(() => {
    window.history.replaceState({}, '', '/agent/');
    vi.restoreAllMocks();
  });

  it('loads packs from listPacks(), supports ?pack= URL param, and creates a fresh session on pack switch', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    const listPacksSpy = vi.spyOn(client, 'listPacks');
    const createSessionSpy = vi.spyOn(client, 'createSession');

    render(<BizAgentView client={client} mobileMode={false} />);

    const switcher = (await screen.findByLabelText('切换业务能力包')) as HTMLSelectElement;
    expect(listPacksSpy).toHaveBeenCalledTimes(1);

    await waitFor(() => {
      expect(switcher.value).toBe('kp-mall');
      expect(createSessionSpy).toHaveBeenCalledWith({ pack_id: 'kp-mall' });
    });

    const optionValues = Array.from(switcher.options).map((o) => o.value);
    expect(optionValues).toEqual(['kp-mall', 'erp-po']);
    expect(screen.getByTestId('pack-slot-badge')).toHaveTextContent('候选验收版');

    // Switch pack dynamically -> starts a fresh session for erp-po
    fireEvent.change(switcher, { target: { value: 'erp-po' } });

    await waitFor(() => {
      expect(createSessionSpy).toHaveBeenCalledWith({ pack_id: 'erp-po' });
      expect(screen.getByTestId('pack-slot-badge')).toHaveTextContent('正式版');
      expect(screen.getByText(/采购订单助手/)).toBeInTheDocument();
    });
  });

  it('reads initial pack from ?pack= query string and calls GET /api/v2/agent/packs with credentials include in live mode', async () => {
    window.history.replaceState({}, '', '/agent/?pack=erp-po');
    const calls: Array<{ url: string; init?: RequestInit }> = [];
    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      calls.push({ url, init });
      if (url.endsWith('/packs')) {
        return jsonResponse({
          packs: [
            { pack_id: 'kp-mall', title: '商城运营助手', version: '0.2.1', slot: 'candidate' },
            { pack_id: 'erp-po', title: '采购订单助手', version: '0.3.0', slot: 'prod' },
          ],
        });
      }
      if (url.includes('/oauth/erp-po/status')) {
        return jsonResponse({ pack_id: 'erp-po', connected: true, status: 'active' });
      }
      if (url.endsWith('/sessions')) {
        return jsonResponse({
          session_id: 'sess_live_po_1',
          pack_id: 'erp-po',
          pack_version: '0.3.0',
          slot: 'prod',
          degraded: false,
          oauth_required: false,
          messages: [{ id: 'm1', role: 'assistant', kind: 'text', content: '已进入采购订单助手实时会话', created_at: '2026-12-31T00:00:00Z' }],
        });
      }
      return jsonResponse({}, 404);
    });

    const client = createBizSessionClient({ mode: 'live', fetchImpl: fetchMock });
    render(<BizAgentView client={client} mobileMode={false} />);

    expect(await screen.findByText('已进入采购订单助手实时会话')).toBeInTheDocument();
    const switcher = screen.getByLabelText('切换业务能力包') as HTMLSelectElement;
    expect(switcher.value).toBe('erp-po');

    const packsCall = calls.find((c) => c.url.endsWith('/api/v2/agent/packs'));
    expect(packsCall).toBeDefined();
    expect(packsCall?.init?.credentials).toBe('include');
  });

  it('AgentLoginPanel authenticates via POST /api/v1/auth/login with credentials include and writes ZERO items to localStorage/sessionStorage', async () => {
    const user = userEvent.setup();
    const onSuccess = vi.fn();
    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      expect(url).toBe('/api/v1/auth/login');
      expect(init?.method).toBe('POST');
      expect(init?.credentials).toBe('include');
      const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, string>;
      expect(body).toEqual({ email: 'lin.qing@corp.example', password: 'secret-password' });
      return jsonResponse({
        user: {
          user_id: 'emp_009',
          display_name: '林青',
          role: 'operator',
          tenant_id: 't_east',
          authenticated: true,
        },
      });
    });

    render(
      <AgentLoginPanel
        onSuccess={onSuccess}
        authOptions={{ fetchImpl: fetchMock }}
        allowDevQuickLogin={false}
      />,
    );

    await user.type(screen.getByLabelText('企业邮箱 / 员工账号'), 'lin.qing@corp.example');
    await user.type(screen.getByLabelText('登录密码'), 'secret-password');
    await user.click(screen.getByTestId('agent-login-submit'));

    await waitFor(() => {
      expect(onSuccess).toHaveBeenCalledWith({
        user_id: 'emp_009',
        display_name: '林青',
        role: 'operator',
        tenant_id: 't_east',
        authenticated: true,
      });
    });

    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);
  });

  it('renders AgentLoginPanel on 401 in live auth gate, recovers workspace after login, and supports logout', async () => {
    const user = userEvent.setup();
    let authed = false;
    const authFetchCalls: Array<{ url: string; method?: string; credentials?: RequestCredentials }> = [];

    const authFetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      authFetchCalls.push({ url, method: init?.method, credentials: init?.credentials });
      if (url.endsWith('/me')) {
        if (!authed) {
          return jsonResponse({ error: { code: 'ERR_UNAUTHORIZED', message: 'authentication required' } }, 401);
        }
        return jsonResponse({
          user_id: 'emp_100',
          display_name: '陈晓宇',
          role: 'store_manager',
          tenant_id: 't_east',
          authenticated: true,
        });
      }
      if (url.endsWith('/auth/login')) {
        authed = true;
        return jsonResponse({
          user: {
            user_id: 'emp_100',
            display_name: '陈晓宇',
            role: 'store_manager',
            tenant_id: 't_east',
            authenticated: true,
          },
        });
      }
      if (url.endsWith('/auth/logout')) {
        authed = false;
        return jsonResponse({ ok: true });
      }
      return jsonResponse({}, 404);
    });

    const demoWorkbenchClient = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    const demoBizClient = createBizSessionClient({ mode: 'demo' });

    render(
      <App
        client={demoWorkbenchClient}
        bizClient={demoBizClient}
        initialView="biz-agent"
        authMode="live"
        authFetchImpl={authFetchMock}
      />,
    );

    // 401 from /api/v1/me gates the app with AgentLoginPanel
    expect(await screen.findByTestId('agent-login-panel')).toBeInTheDocument();
    expect(screen.queryByTestId('biz-agent-view')).not.toBeInTheDocument();
    expect(authFetchCalls[0]).toEqual({ url: '/api/v1/me', method: 'GET', credentials: 'include' });

    // Submit employee credentials -> recovers to workbench & BizAgentView
    await user.type(screen.getByLabelText('企业邮箱 / 员工账号'), 'chen.xy@corp.example');
    await user.type(screen.getByLabelText('登录密码'), 'pass1234');
    await user.click(screen.getByTestId('agent-login-submit'));

    expect(await screen.findByTestId('biz-agent-view')).toBeInTheDocument();
    expect(screen.getByTestId('auth-user-badge')).toHaveTextContent('陈晓宇');
    expect(screen.getByTestId('auth-logout-btn')).toHaveTextContent('退出登录');
    expect(window.localStorage.length).toBe(0);

    // Logout calls /api/v1/auth/logout with credentials include and returns to login panel
    await user.click(screen.getByTestId('auth-logout-btn'));
    expect(await screen.findByTestId('agent-login-panel')).toBeInTheDocument();
    const logoutCall = authFetchCalls.find((c) => c.url.endsWith('/auth/logout'));
    expect(logoutCall).toEqual({ url: '/api/v1/auth/logout', method: 'POST', credentials: 'include' });
  });

  it('renders a single unified topbar on biz-agent view with zero PWA badge and i18n nav copy', async () => {
    const user = userEvent.setup();
    const workbenchClient = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    const bizClient = createBizSessionClient({ mode: 'demo' });

    render(<App client={workbenchClient} bizClient={bizClient} initialView="biz-agent" authMode="demo" />);

    expect(await screen.findByTestId('biz-agent-topbar')).toBeInTheDocument();
    expect(screen.queryByTestId('agent-topbar')).not.toBeInTheDocument();
    expect(screen.getByTestId('backend-mode-badge')).toBeInTheDocument();
    expect(screen.queryByText(/PWA/)).not.toBeInTheDocument();

    // Switching language updates nav label via i18n (no hardcoded Chinese-only copy)
    expect(screen.getByTestId('nav-biz-agent')).toHaveTextContent('业务对话');
    await user.click(screen.getByTestId('lang-en-US'));
    expect(screen.getByTestId('nav-biz-agent')).toHaveTextContent('Business Chat');
  });

  it('derives quick prompts dynamically from pack capabilities and falls back to neutral generic prompts when unavailable', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    render(<BizAgentView client={client} mobileMode={false} />);

    // kp-mall capabilities -> dynamic prompts (no hardcoded demo phrase)
    const promptBar = await screen.findByTestId('biz-quick-prompts');
    await waitFor(() => {
      expect(promptBar).toHaveTextContent('创建商品');
      expect(promptBar).toHaveTextContent('配置等级价格');
    });
    expect(promptBar).not.toHaveTextContent('春季外套同名消歧');

    // Switch to erp-po -> quick prompts update to erp-po capabilities
    const switcher = screen.getByLabelText('切换业务能力包') as HTMLSelectElement;
    fireEvent.change(switcher, { target: { value: 'erp-po' } });
    await waitFor(() => {
      expect(promptBar).toHaveTextContent('查询采购单');
      expect(promptBar).toHaveTextContent('起草采购补货单');
    });

    // When capabilities are unavailable (e.g., OAuth disconnected), fallback to neutral generic prompts
    const client2 = createBizSessionClient({ mode: 'demo' });
    client2.getDemoEngine().simulateOAuth401(true);
    const { container } = render(<BizAgentView client={client2} packId="kp-mall" mobileMode={false} />);
    await waitFor(() => {
      expect(container.textContent).toContain('查询数据');
      expect(container.textContent).toContain('发起业务操作');
      expect(container.textContent).toContain('查看待审批任务');
    });
  });
});
