import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  StudioAuthClient,
  createMemoryCredentialStore,
  normalizeHubUrl,
} from '../auth/studioAuth';
import {
  StudioAuthModal,
  resolveDefaultDevCredentials,
} from '../components/shell/StudioAuthModal';

describe('StudioAuthClient', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('logs in with email+password using desktop header, stores RT in CredentialStore (not localStorage), and refreshes on 401', async () => {
    const store = createMemoryCredentialStore();
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            access_token: 'at_1',
            refresh_token: 'rt_1',
            session_id: 'sid_1',
            expires_at: '2026-12-28T15:00:00Z',
            user: {
              user_id: 'usr_dev',
              tenant_id: 'ten_acme',
              email: 'dev@acme.com',
              display_name: '林研发',
              role: 'fde_developer',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(new Response('expired', { status: 401 }))
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            access_token: 'at_2',
            refresh_token: 'rt_2',
            session_id: 'sid_2',
            expires_at: '2026-12-28T15:15:00Z',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(new Response(JSON.stringify({ ok: true }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ status: 'logged_out' }), { status: 200 }));

    const client = new StudioAuthClient(store);
    const session = await client.loginWithPassword({
      hubUrl: 'https://hub.example.com',
      email: 'dev@acme.com',
      password: 'Password123!',
    });

    expect(session.mode).toBe('password');
    expect(session.user?.role).toBe('fde_developer');
    expect(session.tenantId).toBe('ten_acme');
    expect(await store.getRefreshToken('https://hub.example.com', 'ten_acme')).toBe('rt_1');
    expect(await store.getRefreshToken('https://hub.example.com', 'ten_other')).toBeNull();
    expect(localStorage.getItem('rt_1')).toBeNull();

    // authFetch auto-refreshes once on 401 using tenant-isolated RT
    const res = await client.authFetch('/control/v1/catalog');
    expect(res.status).toBe(200);
    expect(await store.getRefreshToken('https://hub.example.com', 'ten_acme')).toBe('rt_2');
    expect(fetchMock).toHaveBeenCalledTimes(4);

    // logout clears credentials only for the active tenant
    await store.setRefreshToken('https://hub.example.com', 'rt_beta', 'ten_beta');
    await client.logout();
    expect(client.getSession()).toBeNull();
    expect(await store.getRefreshToken('https://hub.example.com', 'ten_acme')).toBeNull();
    expect(await store.getRefreshToken('https://hub.example.com', 'ten_beta')).toBe('rt_beta');
  });

  it('isolates Refresh Tokens by (hubUrl, tenantId) when switching tenants on the same Hub', async () => {
    const store = createMemoryCredentialStore();
    await store.setRefreshToken('https://hub.example.com/', 'rt_tenant_a', 'tenant_a');
    await store.setRefreshToken('https://hub.example.com', 'rt_tenant_b', 'tenant_b');

    expect(await store.getRefreshToken('https://hub.example.com', 'tenant_a')).toBe('rt_tenant_a');
    expect(await store.getRefreshToken('https://hub.example.com', 'tenant_b')).toBe('rt_tenant_b');

    await store.clearRefreshToken('https://hub.example.com', 'tenant_a');
    expect(await store.getRefreshToken('https://hub.example.com', 'tenant_a')).toBeNull();
    expect(await store.getRefreshToken('https://hub.example.com', 'tenant_b')).toBe('rt_tenant_b');
  });

  it('rejects non-developer roles (e.g. member) and calls logout immediately', async () => {
    const store = createMemoryCredentialStore();
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            access_token: 'at_mem',
            refresh_token: 'rt_mem',
            session_id: 'sid_mem',
            user: {
              user_id: 'usr_mem',
              tenant_id: 'ten_acme',
              email: 'sales@acme.com',
              display_name: '周业务',
              role: 'member',
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(new Response(JSON.stringify({ status: 'logged_out' }), { status: 200 }));

    const client = new StudioAuthClient(store);
    await expect(
      client.loginWithPassword({
        hubUrl: 'https://hub.example.com',
        email: 'sales@acme.com',
        password: 'Password123!',
      }),
    ).rejects.toThrow(/仅限 FDE 开发者或企业主管理员/);

    expect(client.getSession()).toBeNull();
    expect(await store.getRefreshToken('https://hub.example.com')).toBeNull();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('supports developer token direct connect mode', () => {
    const client = new StudioAuthClient(createMemoryCredentialStore());
    const session = client.connectWithToken('https://hub.example.com', 'fdetok_abc123');
    expect(session.mode).toBe('token');
    expect(session.accessToken).toBe('fdetok_abc123');
    expect(session.hubUrl).toBe('https://hub.example.com');
  });

  it('routes bare local loopback URLs to unified Nginx /hub/api while keeping custom ports and remote URLs intact', () => {
    expect(normalizeHubUrl('http://127.0.0.1')).toBe('http://127.0.0.1/hub/api');
    expect(normalizeHubUrl('http://127.0.0.1/')).toBe('http://127.0.0.1/hub/api');
    expect(normalizeHubUrl('http://localhost')).toBe('http://localhost/hub/api');
    expect(normalizeHubUrl('http://127.0.0.1/hub/api')).toBe('http://127.0.0.1/hub/api');
    expect(normalizeHubUrl('http://127.0.0.1:8090')).toBe('http://127.0.0.1:8090');
    expect(normalizeHubUrl('https://hub.example.com')).toBe('https://hub.example.com');
  });
});

describe('StudioAuthModal', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders dual-mode login and handles tenant_required 409 error cleanly', async () => {
    const user = userEvent.setup();
    const client = new StudioAuthClient(createMemoryCredentialStore());
    const onSuccess = vi.fn();

    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          error: { code: 'tenant_required', message: '该邮箱归属多个企业租户，请输入企业租户 ID' },
        }),
        { status: 409, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    render(
      <StudioAuthModal
        open
        initialHubUrl="https://hub.example.com"
        client={client}
        onClose={vi.fn()}
        onAuthenticated={onSuccess}
      />,
    );

    await user.type(screen.getByTestId('studio-auth-email'), 'shared@acme.com');
    await user.type(screen.getByTestId('studio-auth-password'), 'Password123!');
    await user.click(screen.getByTestId('studio-auth-submit-btn'));

    await waitFor(() => {
      expect(screen.getByText(/多个企业租户/)).toBeInTheDocument();
    });
    expect(onSuccess).not.toHaveBeenCalled();

    // Switch to token mode
    await user.click(screen.getByTestId('studio-auth-tab-token'));
    await user.type(screen.getByTestId('studio-auth-token'), 'fdetok_ci_token');
    await user.click(screen.getByTestId('studio-auth-token-connect-btn'));

    expect(onSuccess).toHaveBeenCalledTimes(1);
    expect(onSuccess.mock.calls[0][0].mode).toBe('token');
  });

  it('prefills dev credentials only in development mode and stays empty in production/test', () => {
    expect(resolveDefaultDevCredentials(true, 'development')).toEqual({
      email: 'fed-test1@qq.com',
      password: 'FdeDev123456!',
    });
    expect(resolveDefaultDevCredentials(false, 'production')).toEqual({
      email: '',
      password: '',
    });
    expect(resolveDefaultDevCredentials(true, 'test')).toEqual({
      email: '',
      password: '',
    });
  });
});
