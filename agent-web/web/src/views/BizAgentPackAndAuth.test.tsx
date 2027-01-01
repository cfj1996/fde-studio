import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createApprovalClient, createTimelineClient } from '@fde/a2ui-kit';
import { App } from '../App';
import { createAgentClient } from '../api/agentClient';
import { AgentLoginPanel } from '../components/auth/AgentLoginPanel';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function makeTimelineFetch(): typeof fetch {
  return vi.fn(async (input) => {
    const url = String(input);
    if (url.includes('/timeline')) {
      return jsonResponse({
        timeline: { timeline_id: 'tl_main', last_topic_seq: 0, version: 1 },
        messages: [
          {
            msg_id: 'm1',
            seq: 1,
            role: 'assistant',
            kind: 'text',
            content: '欢迎回到您的唯一单会话助理',
            created_at: '2027-01-01T09:00:00Z',
          },
        ],
        has_more: false,
        latest_seq: 1,
      });
    }
    if (url.includes('/approvals')) {
      return jsonResponse({ approvals: [], counts: { pending_approval: 0 } });
    }
    if (url.includes('/packs')) {
      return jsonResponse({
        packs: [{ pack_id: 'kp-mall', title: '商城助手', version: '1.0', oauth_connected: true }],
      });
    }
    return jsonResponse({});
  });
}

describe('Agent Web Converged Employee Nav, Persistent Timeline Mount & HttpOnly Auth Gate', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
    window.history.replaceState({}, '', '/agent/');
  });

  afterEach(() => {
    window.history.replaceState({}, '', '/agent/');
    vi.restoreAllMocks();
  });

  it('converges employee sidebar to 对话 / 待办审批 / 我的提醒 with ZERO IMChannelsView or live/demo badge and preserves timeline across nav switch', async () => {
    const user = userEvent.setup();
    const tlFetch = makeTimelineFetch();
    const workbenchClient = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });

    render(
      <App
        client={workbenchClient}
        timelineClient={createTimelineClient({ fetchImpl: tlFetch })}
        approvalClient={createApprovalClient({ fetchImpl: tlFetch })}
        initialView="biz-agent"
        authMode="demo"
      />,
    );

    expect(await screen.findByTestId('biz-agent-view')).toBeInTheDocument();
    expect(screen.getByTestId('nav-biz-agent')).toHaveTextContent('对话');
    expect(screen.getByTestId('nav-approvals')).toHaveTextContent('待办审批');
    expect(screen.getByTestId('nav-reminders')).toHaveTextContent('我的提醒');
    await waitFor(() => {
      expect(screen.getByTestId('nav-oauth-status')).toHaveTextContent('已授权 1 个业务系统');
    });

    // Zero enterprise IM channels nav, zero live/demo badge, zero pack selector
    expect(screen.queryByTestId('nav-im-channels')).not.toBeInTheDocument();
    expect(screen.queryByTestId('backend-mode-badge')).not.toBeInTheDocument();
    expect(screen.queryByTestId('pack-switcher')).not.toBeInTheDocument();

    // Type unsent text -> switch to 待办审批 -> switch to 我的提醒 -> switch back to 对话 -> draft preserved & timeline NOT re-created
    const input = screen.getByTestId('timeline-composer-input');
    await user.type(input, '切页不丢草稿');
    const timelineCallsBefore = (tlFetch as ReturnType<typeof vi.fn>).mock.calls.filter(([u]) =>
      String(u).includes('/timeline'),
    ).length;

    await user.click(screen.getByTestId('nav-approvals'));
    expect(await screen.findByTestId('approvals-page-view')).toBeInTheDocument();

    await user.click(screen.getByTestId('nav-reminders'));
    expect(await screen.findByTestId('automations-view')).toBeInTheDocument();

    await user.click(screen.getByTestId('nav-biz-agent'));
    expect(screen.getByTestId('timeline-composer-input')).toHaveValue('切页不丢草稿');

    const timelineCallsAfter = (tlFetch as ReturnType<typeof vi.fn>).mock.calls.filter(([u]) =>
      String(u).includes('/timeline'),
    ).length;
    expect(timelineCallsAfter).toBe(timelineCallsBefore);

    // Language switch updates nav copy via i18n
    await user.click(screen.getByTestId('lang-en-US'));
    expect(screen.getByTestId('nav-biz-agent')).toHaveTextContent('Chat');
  });

  it('AgentLoginPanel authenticates via POST /api/v1/auth/login with credentials include and writes ZERO items to localStorage/sessionStorage', async () => {
    const user = userEvent.setup();
    const onSuccess = vi.fn();
    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      expect(String(input)).toBe('/api/v1/auth/login');
      expect(init?.method).toBe('POST');
      expect(init?.credentials).toBe('include');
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
      expect(onSuccess).toHaveBeenCalledWith(
        expect.objectContaining({ user_id: 'emp_009', display_name: '林青' }),
      );
    });
    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);
  });

  it('renders AgentLoginPanel on 401 in live auth gate, recovers workspace after login, and supports logout', async () => {
    const user = userEvent.setup();
    let authed = false;

    const authFetchMock: typeof fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/me')) {
        if (!authed) {
          return jsonResponse({ error: { code: 'ERR_UNAUTHORIZED', message: 'auth required' } }, 401);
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
          user: { user_id: 'emp_100', display_name: '陈晓宇', role: 'store_manager', authenticated: true },
        });
      }
      if (url.endsWith('/auth/logout')) {
        authed = false;
        return jsonResponse({ ok: true });
      }
      return jsonResponse({}, 404);
    });

    const tlFetch = makeTimelineFetch();
    render(
      <App
        client={createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 })}
        timelineClient={createTimelineClient({ fetchImpl: tlFetch })}
        approvalClient={createApprovalClient({ fetchImpl: tlFetch })}
        initialView="biz-agent"
        authMode="live"
        authFetchImpl={authFetchMock}
      />,
    );

    expect(await screen.findByTestId('agent-login-panel')).toBeInTheDocument();
    await user.type(screen.getByLabelText('企业邮箱 / 员工账号'), 'chen.xy@corp.example');
    await user.type(screen.getByLabelText('登录密码'), 'pass1234');
    await user.click(screen.getByTestId('agent-login-submit'));

    expect(await screen.findByTestId('biz-agent-view')).toBeInTheDocument();
    expect(screen.getByTestId('auth-user-badge')).toHaveTextContent('陈晓宇');
    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);

    await user.click(screen.getByTestId('auth-logout-btn'));
    expect(await screen.findByTestId('agent-login-panel')).toBeInTheDocument();
  });
});
