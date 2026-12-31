import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { HostedA2UIPage } from './HostedA2UIPage';
import { HostedApiError, HostedSessionApi } from './hostedSessionApi';
import type { HostedSessionState } from './hostedSessionApi';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function makeRecordListSession(): HostedSessionState {
  return {
    session_id: 's1',
    pack_id: 'kp-mall',
    pack_version: '0.2.1',
    slot: 'prod',
    degraded: false,
    oauth_required: false,
    active_draft_id: 'draft-1',
    active_draft_revision: 1,
    a2ui_form: {
      draft_id: 'draft-1',
      revision: 1,
      preferred_surface: 'hosted_view',
      submit_action: '完成填写',
      sections: [
        {
          op_id: 'product.price.batch',
          aspect: 'pricing',
          title: '会员等级价格明细',
          preferred_surface: 'hosted_view',
          fields: [
            {
              name: 'tiers',
              label: '价格档位',
              type: 'array',
              widget: 'record_list',
              required: true,
              value: [{ _row_id: 'r1', tier: '黑卡', price: '168' }],
              record_columns: [
                { name: 'tier', label: '会员等级', type: 'string', widget: 'text_input', required: true },
                { name: 'price', label: '售价', type: 'string', widget: 'text_input', required: true },
              ],
            },
          ],
          missing: [],
          rule_errors: [],
        },
      ],
    },
    messages: [],
  };
}

describe('HostedA2UIPage & HostedSessionApi', () => {
  beforeEach(() => {
    window.history.replaceState({}, '', '/h5/');
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('loads ?session_id=s1 form with record_list, adds a row, finishes to HostedConfirmCard, and confirms to readback-verified report', async () => {
    const user = userEvent.setup();
    const initialSession = makeRecordListSession();
    let currentRows: Record<string, unknown>[] = [{ _row_id: 'r1', tier: '黑卡', price: '168' }];
    const buildPatchedSession = (): HostedSessionState => ({
      ...initialSession,
      active_draft_revision: 2,
      a2ui_form: {
        ...initialSession.a2ui_form!,
        revision: 2,
        sections: [
          {
            ...initialSession.a2ui_form!.sections[0],
            fields: [
              {
                ...initialSession.a2ui_form!.sections[0].fields[0],
                value: currentRows,
              },
            ],
          },
        ],
      },
    });
    const confirmSession: HostedSessionState = {
      ...buildPatchedSession(),
      messages: [
        {
          id: 'msg-confirm-1',
          role: 'assistant',
          kind: 'confirm_diff',
          content: '请核对以下价格变更并点击确认保存',
          created_at: '2026-12-31T10:00:00Z',
          confirm: {
            draft_id: 'draft-1',
            draft_revision: 2,
            confirm_token: 'tok-once-999',
            expires_at: '2026-12-31T10:15:00Z',
            summary_title: '批量更新会员等级价格',
            has_high_risk: true,
            rows: [
              {
                section_aspect: 'pricing',
                field: 'tiers',
                label: '价格档位',
                before: '1 行',
                after: '2 行（含新增档位）',
                high_risk: true,
                risk_reason: '影响全渠道结算价格',
              },
            ],
          },
        },
      ],
    };
    const executedSession: HostedSessionState = {
      ...confirmSession,
      a2ui_form: null,
      messages: [
        { ...confirmSession.messages[0], confirm_executed: true },
        {
          id: 'msg-report-1',
          role: 'assistant',
          kind: 'execution_report',
          content: '写入完成并通过上游回读校验',
          created_at: '2026-12-31T10:01:00Z',
          execution_report: {
            draft_id: 'draft-1',
            status: 'succeeded',
            readback_verified: true,
            steps: [
              {
                aspect: 'pricing',
                op_id: 'product.price.batch',
                status: 'succeeded',
                readback_verified: true,
              },
            ],
            recommendations: [
              { id: 'rec-1', op_id: 'product.audit.view', priority: 1, reason: '查看价格生效记录', title: '查看生效记录' },
            ],
          },
        },
      ],
    };

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      expect(init?.credentials).toBe('include');

      if (method === 'GET' && url === '/api/v2/agent/sessions/s1') {
        return jsonResponse(initialSession);
      }
      if (method === 'PATCH' && url === '/api/v2/agent/sessions/s1/draft') {
        const body = JSON.parse(String(init?.body ?? '{}'));
        if (Array.isArray(body.patches)) {
          for (const p of body.patches) {
            if (p.row_op === 'insert' && p.value) {
              const rowVal = p.value as Record<string, unknown>;
              const rowId = String(rowVal._row_id ?? p.row_id ?? '');
              if (!currentRows.some((r) => String(r._row_id) === rowId)) {
                currentRows = [...currentRows, rowVal];
              }
            }
          }
        } else if (Array.isArray(body.values?.tiers)) {
          currentRows = body.values.tiers as Record<string, unknown>[];
        }
        return jsonResponse(buildPatchedSession());
      }
      if (method === 'POST' && url === '/api/v2/agent/sessions/s1/draft/finish') {
        return jsonResponse(confirmSession);
      }
      if (method === 'POST' && url === '/api/v2/agent/sessions/s1/confirm') {
        const payload = JSON.parse(String(init?.body ?? '{}'));
        expect(payload).toEqual({ confirm_token: 'tok-once-999' });
        return jsonResponse(executedSession);
      }
      throw new Error(`Unexpected fetch: ${method} ${url}`);
    });

    window.history.replaceState({}, '', '/h5/?session_id=s1');
    const api = new HostedSessionApi({ fetchImpl: fetchMock as unknown as typeof fetch });

    render(<HostedA2UIPage api={api} debounceMs={10} />);

    // 1. Form and record_list load
    expect(await screen.findByTestId('a2ui-form-panel')).toBeInTheDocument();
    expect(screen.getByTestId('a2ui-record-list-tiers')).toBeInTheDocument();

    // 2. Add a row in record_list
    await user.click(screen.getByRole('button', { name: '+ 添加一行' }));
    await waitFor(() => {
      expect(screen.getByText(/共 2 行/)).toBeInTheDocument();
    });

    // 3. Click 完成填写 -> renders HostedConfirmCard, does NOT call /confirm yet
    await user.click(screen.getByRole('button', { name: '完成填写' }));
    expect(await screen.findByTestId('hosted-confirm-card')).toBeInTheDocument();
    expect(screen.getByText('含高风险变更')).toBeInTheDocument();
    expect(
      fetchMock.mock.calls.some(([u]) => String(u).endsWith('/confirm')),
    ).toBe(false);

    // 4. Click 确认保存 -> executes with single-use confirm_token -> shows 回读已核实
    await user.click(screen.getByRole('button', { name: '确认保存' }));
    expect(await screen.findByTestId('hosted-execution-report')).toBeInTheDocument();
    expect(screen.getByText('回读已核实')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '查看生效记录' })).toBeInTheDocument();
  });

  it('renders a2ui_view block via A2UIViewRenderer and dispatches row action with prefill', async () => {
    const user = userEvent.setup();
    const viewSession: HostedSessionState = {
      session_id: 's2',
      pack_id: 'kp-mall',
      pack_version: '0.2.1',
      slot: 'prod',
      degraded: false,
      oauth_required: false,
      messages: [
        {
          id: 'msg-view-1',
          role: 'assistant',
          kind: 'a2ui_view',
          content: '为您找到 1 个商品',
          created_at: '2026-12-31T10:00:00Z',
          a2ui_view: {
            view_id: 'view-products',
            title: '在售商品列表',
            preferred_surface: 'hosted_view',
            blocks: [
              {
                id: 'tbl-1',
                type: 'data_table',
                title: '商品明细',
                row_key: 'id',
                columns: [
                  { field: 'id', label: '商品ID' },
                  { field: 'name', label: '名称' },
                ],
                rows: [{ id: 'P-1001', name: '春季针织外套' }],
                row_actions: [
                  {
                    id: 'act-edit-price',
                    label: '调整价格',
                    op: 'product.price.update',
                    prefill: { product_id: 'row.id', product_name: 'row.name' },
                  },
                ],
              },
            ],
          },
        },
      ],
    };

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (method === 'GET' && url === '/api/v2/agent/sessions/s2') {
        return jsonResponse(viewSession);
      }
      if (method === 'POST' && url === '/api/v2/agent/sessions/s2/messages') {
        const body = JSON.parse(String(init?.body ?? '{}'));
        expect(body).toEqual({
          content: '调整价格',
          trigger_op_id: 'product.price.update',
          prefill: { product_id: 'P-1001', product_name: '春季针织外套' },
        });
        return jsonResponse(viewSession);
      }
      throw new Error(`Unexpected fetch: ${method} ${url}`);
    });

    window.history.replaceState({}, '', '/h5/?session_id=s2');
    const api = new HostedSessionApi({ fetchImpl: fetchMock as unknown as typeof fetch });

    render(<HostedA2UIPage api={api} />);

    expect(await screen.findByTestId('a2ui-view-renderer')).toBeInTheDocument();
    expect(screen.getByText('春季针织外套')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '调整价格' }));

    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some(
          ([u, init]) =>
            String(u) === '/api/v2/agent/sessions/s2/messages' &&
            (init?.method ?? 'GET').toUpperCase() === 'POST',
        ),
      ).toBe(true);
    });
  });

  it('displays inline login card on 401, authenticates via HttpOnly cookie login, and never touches localStorage', async () => {
    const user = userEvent.setup();
    const getItemSpy = vi.spyOn(Storage.prototype, 'getItem');
    const setItemSpy = vi.spyOn(Storage.prototype, 'setItem');
    const removeItemSpy = vi.spyOn(Storage.prototype, 'removeItem');

    let authed = false;
    const loadedSession: HostedSessionState = {
      session_id: 's3',
      pack_id: 'kp-mall',
      pack_version: '0.2.1',
      slot: 'prod',
      degraded: false,
      oauth_required: false,
      messages: [],
    };

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      expect(init?.credentials).toBe('include');

      if (method === 'GET' && url === '/api/v2/agent/sessions/s3') {
        if (!authed) {
          return jsonResponse({ error: { code: 'unauthorized', message: 'authentication required' } }, 401);
        }
        return jsonResponse(loadedSession);
      }
      if (method === 'POST' && url === '/api/v1/auth/login') {
        const body = JSON.parse(String(init?.body ?? '{}'));
        expect(body.username).toBe('alice');
        expect(body.password).toBe('secret-pass');
        authed = true;
        return jsonResponse({ user: { user_id: 'alice', display_name: 'Alice', authenticated: true } }, 200);
      }
      throw new Error(`Unexpected fetch: ${method} ${url}`);
    });

    window.history.replaceState({}, '', '/h5/?session_id=s3');
    const api = new HostedSessionApi({ fetchImpl: fetchMock as unknown as typeof fetch });

    render(<HostedA2UIPage api={api} />);

    expect(await screen.findByTestId('hosted-login-card')).toBeInTheDocument();
    await user.type(screen.getByLabelText('员工账号'), 'alice');
    await user.type(screen.getByLabelText('密码'), 'secret-pass');
    await user.click(screen.getByRole('button', { name: '登录并继续' }));

    await waitFor(() => {
      expect(screen.queryByTestId('hosted-login-card')).not.toBeInTheDocument();
      expect(screen.getByText('kp-mall')).toBeInTheDocument();
    });

    expect(getItemSpy).not.toHaveBeenCalled();
    expect(setItemSpy).not.toHaveBeenCalled();
    expect(removeItemSpy).not.toHaveBeenCalled();
  });

  it('rejects raw data: base64 media payloads before network calls in HostedSessionApi', async () => {
    const fetchMock = vi.fn();
    const api = new HostedSessionApi({ fetchImpl: fetchMock as unknown as typeof fetch });

    await expect(
      api.patchDraft('s1', {
        expected_revision: 1,
        section_aspect: 'media',
        values: { cover: 'data:image/png;base64,iVBORw0KGgo=' },
      }),
    ).rejects.toThrow();

    await expect(
      api.sendMessage('s1', {
        content: '上传图片 data:image/jpeg;base64,/9j/4AAQSkZJRg==',
      }),
    ).rejects.toThrow();

    expect(fetchMock).not.toHaveBeenCalled();
    expect(new HostedApiError(401, 'unauthorized', 'denied').status).toBe(401);
  });

  it('exchanges OAuth callback params, strips code/state/iss from URL, and renders OAuth prompt when required', async () => {
    const oauthSession: HostedSessionState = {
      session_id: 's-oauth',
      pack_id: 'kp-mall',
      pack_version: '0.2.1',
      slot: 'prod',
      degraded: false,
      oauth_required: true,
      messages: [],
    };
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (method === 'POST' && url === '/api/v2/agent/oauth/kp-mall/exchange') {
        expect(JSON.parse(String(init?.body ?? '{}'))).toEqual({
          code: 'code-123',
          state: 'state-456',
          iss: 'https://idp.example',
        });
        return jsonResponse({ pack_id: 'kp-mall', connected: true, status: 'active' });
      }
      if (method === 'POST' && url === '/api/v2/agent/sessions') {
        return jsonResponse(oauthSession, 201);
      }
      throw new Error(`Unexpected fetch: ${method} ${url}`);
    });

    window.history.replaceState(
      {},
      '',
      '/h5/?pack_id=kp-mall&code=code-123&state=state-456&iss=https%3A%2F%2Fidp.example',
    );
    const api = new HostedSessionApi({ fetchImpl: fetchMock as unknown as typeof fetch });

    render(<HostedA2UIPage api={api} />);

    expect(await screen.findByTestId('hosted-oauth-card')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '去授权' })).toBeInTheDocument();
    expect(window.location.search).toBe('?pack_id=kp-mall');
  });

  it('collapses earlier session execution records by default and expands them in reverse chronological order on tap', async () => {
    const user = userEvent.setup();
    const historySession: HostedSessionState = {
      session_id: 's-hist',
      pack_id: 'kp-mall',
      pack_version: '0.2.1',
      slot: 'prod',
      degraded: false,
      oauth_required: false,
      messages: [
        {
          id: 'msg-c1',
          role: 'assistant',
          kind: 'confirm_diff',
          content: '确认首次创建草稿',
          created_at: '2026-12-31T09:10:00Z',
          confirm_executed: true,
          confirm: {
            draft_id: 'draft-0',
            draft_revision: 1,
            confirm_token: 'tok-old-1',
            expires_at: '2026-12-31T09:20:00Z',
            summary_title: '首次创建商品草稿',
            has_high_risk: false,
            rows: [],
          },
        },
        {
          id: 'msg-r1',
          role: 'assistant',
          kind: 'execution_report',
          content: '首次创建商品已入库',
          created_at: '2026-12-31T09:12:00Z',
          execution_report: {
            draft_id: 'draft-0',
            status: 'succeeded',
            readback_verified: true,
            steps: [{ aspect: 'base', op_id: 'product.create', status: 'succeeded', readback_verified: true }],
          },
        },
        {
          id: 'msg-r2',
          role: 'assistant',
          kind: 'execution_report',
          content: '二次会员价调整完成',
          created_at: '2026-12-31T10:05:00Z',
          execution_report: {
            draft_id: 'draft-1',
            status: 'succeeded',
            readback_verified: true,
            steps: [{ aspect: 'pricing', op_id: 'product.price.batch', status: 'succeeded', readback_verified: true }],
          },
        },
      ],
    };

    const fetchMock = vi.fn(async () => jsonResponse(historySession));
    window.history.replaceState({}, '', '/h5/?session_id=s-hist');
    const api = new HostedSessionApi({ fetchImpl: fetchMock as unknown as typeof fetch });

    render(<HostedA2UIPage api={api} />);

    // Latest execution report is displayed prominently
    expect(await screen.findByTestId('hosted-execution-report')).toBeInTheDocument();
    expect(screen.getByText('product.price.batch')).toBeInTheDocument();

    // Earlier history is collapsed by default without cluttering the viewport
    const toggle = screen.getByTestId('hosted-history-toggle');
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('hosted-history-list')).not.toBeInTheDocument();
    expect(screen.queryByText('首次创建商品已入库')).not.toBeInTheDocument();

    // Expanding shows earlier records in reverse chronological order
    await user.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    const list = screen.getByTestId('hosted-history-list');
    const items = list.querySelectorAll('li');
    expect(items).toHaveLength(2);
    expect(items[0].textContent).toContain('首次创建商品已入库');
    expect(items[1].textContent).toContain('首次创建商品草稿');

    // Tapping again collapses cleanly
    await user.click(toggle);
    expect(screen.queryByTestId('hosted-history-list')).not.toBeInTheDocument();
  });
});
