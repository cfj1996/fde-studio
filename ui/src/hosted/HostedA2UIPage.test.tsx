import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ApprovalPlanView, EmployeeTimelineState } from '@fde/a2ui-kit';
import { HostedA2UIPage } from './HostedA2UIPage';

function jsonRes(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function sseRes(frames: string[]): Response {
  const enc = new TextEncoder();
  const stream = new ReadableStream({
    start(controller) {
      for (const f of frames) controller.enqueue(enc.encode(f));
      controller.close();
    },
  });
  return new Response(stream, {
    status: 200,
    headers: { 'Content-Type': 'text/event-stream' },
  });
}

const sampleApproval: ApprovalPlanView = {
  approval_id: 'ap_h5_1',
  pack_id: 'kp-mall',
  pack_title: '商城运营助手',
  operation_id: 'product.price.batch',
  operation_title: '批量调整会员等级价',
  summary_title: '春季外套黑卡调价审批',
  initiator_user_id: 'emp_a',
  initiator_name: '林青',
  status: 'pending_approval',
  plan_digest: 'sha256:plan1',
  has_high_risk: true,
  editable_fields: ['black_card_price'],
  diff: [
    {
      field: 'black_card_price',
      label: '黑卡价',
      before: '199',
      after: '139',
      high_risk: true,
      risk_reason: '折扣超过 30%',
      editable: true,
    },
  ],
  created_at: '2027-01-01T09:00:00Z',
};

describe('FDE View H5 — Spec 016 & 017 Landing Micro-App', () => {
  beforeEach(() => {
    window.history.replaceState({}, '', '/h5/');
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders clean mobile home (待我审批 + 我的常用快捷办理) with ZERO manual pack_id input when opened without deep-link params', async () => {
    const fetchMock: typeof fetch = vi.fn(async (input) => {
      const url = String(input);
      if (url.endsWith('/me')) return jsonRes({ user_id: 'mgr_b', display_name: '主管B', authenticated: true });
      if (url.includes('/approvals')) return jsonRes({ approvals: [sampleApproval], counts: { pending_approval: 1 } });
      if (url.includes('/packs')) {
        return jsonRes({
          packs: [
            {
              pack_id: 'kp-mall',
              title: '商城运营助手',
              version: '1.0.0',
              top_ops: [{ op_id: 'product.price.batch', title: '调整会员等级价' }],
            },
          ],
        });
      }
      return jsonRes({});
    });

    render(<HostedA2UIPage fetchImpl={fetchMock} />);

    expect(await screen.findByTestId('h5-home-view')).toBeInTheDocument();
    expect(screen.getByText('待我审批')).toBeInTheDocument();
    expect(await screen.findByText('春季外套黑卡调价审批')).toBeInTheDocument();
    expect(screen.getByText('我的常用快捷办理')).toBeInTheDocument();
    expect(await screen.findByText('调整会员等级价')).toBeInTheDocument();
    // Manual pack_id input MUST be eliminated
    expect(screen.queryByLabelText(/pack_id/i)).not.toBeInTheDocument();
    expect(screen.queryByPlaceholderText(/kp-mall/)).not.toBeInTheDocument();
  });

  it('renders /h5/approvals/:id with ConfirmDiffCard, collapsible non-disruptive read-only follow-up bar, approve -> manual_review -> reconcile receipt', async () => {
    const user = userEvent.setup();
    let currentApproval: ApprovalPlanView = { ...sampleApproval };

    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.endsWith('/me')) return jsonRes({ user_id: 'mgr_b', authenticated: true });
      if (method === 'GET' && url.endsWith('/approvals/ap_h5_1')) {
        return jsonRes({ approval: currentApproval });
      }
      if (method === 'POST' && url.endsWith('/timeline/runs')) {
        return jsonRes({ run_id: 'run_q1', user_msg_seq: 1, status: 'running' }, 202);
      }
      if (method === 'GET' && url.includes('/timeline/runs/run_q1/stream')) {
        return sseRes([
          'id: 1\nevent: final\ndata: {"message":{"msg_id":"mq1","seq":2,"role":"assistant","kind":"text","content":"该商品近 7 天销量为 320 件，毛利率 42%。","created_at":"2027-01-01T09:05:00Z"}}\n\n',
        ]);
      }
      if (method === 'POST' && url.endsWith('/approvals/ap_h5_1/approve')) {
        currentApproval = {
          ...currentApproval,
          status: 'manual_review',
          audit_id: 'aud_h5_77',
        };
        return jsonRes({ approval: currentApproval });
      }
      if (method === 'POST' && url.endsWith('/approvals/ap_h5_1/reconcile')) {
        currentApproval = {
          ...currentApproval,
          status: 'executed',
          audit_id: 'aud_h5_77',
        };
        return jsonRes({ approval: currentApproval, verified: true });
      }
      return jsonRes({});
    });

    window.history.replaceState({}, '', '/h5/approvals/ap_h5_1');
    render(<HostedA2UIPage fetchImpl={fetchMock} onVoiceTranscript={async () => '查近7天销量'} />);

    expect(await screen.findByTestId('h5-approval-view')).toBeInTheDocument();
    expect(screen.getByText('春季外套黑卡调价审批')).toBeInTheDocument();

    // Expand collapsible bottom read-only follow-up bar -> voice prefill -> ask AI without disturbing approval card
    await user.click(screen.getByTestId('h5-followup-toggle'));
    await user.click(screen.getByTestId('h5-followup-voice-btn'));
    expect(await screen.findByDisplayValue('查近7天销量')).toBeInTheDocument();
    await user.click(screen.getByTestId('h5-followup-send-btn'));

    expect(await screen.findByText(/近 7 天销量为 320 件/)).toBeInTheDocument();
    // Approval card is still intact!
    expect(screen.getByText('春季外套黑卡调价审批')).toBeInTheDocument();

    // Approve -> enters manual_review -> ExecutionReceiptCard shows audit_id & reconcile button
    await user.click(screen.getByRole('button', { name: /批准/ }));
    expect(await screen.findByText(/aud_h5_77/)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /只读对账/ }));
    expect(await screen.findByText(/已权威回读校验/)).toBeInTheDocument();
  });

  it('renders /h5/draft/:id inside MobileBottomSheet with AttachmentPrefillTrigger and sticky submit bar', async () => {
    const user = userEvent.setup();
    const draftTimeline: EmployeeTimelineState = {
      timeline_id: 'tl_h5',
      last_topic_seq: 0,
      version: 1,
      active_draft_ref: { draft_id: 'dr_h5', pack_id: 'kp-mall', revision: 1 },
      a2ui_form: {
        draft_id: 'dr_h5',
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
              { name: 'price', label: '售价', type: 'string', widget: 'text_input', required: true, value: '168' },
            ],
            missing: [],
            rule_errors: [],
          },
        ],
      },
    };
    let finished = false;

    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.endsWith('/me')) return jsonRes({ user_id: 'emp_a', authenticated: true });
      if (method === 'GET' && url.includes('/timeline')) {
        return jsonRes({
          timeline: finished ? { ...draftTimeline, a2ui_form: null } : draftTimeline,
          messages: finished
            ? [
                {
                  msg_id: 'm_c1',
                  seq: 1,
                  role: 'assistant',
                  kind: 'confirm_diff',
                  created_at: '2027-01-01T09:10:00Z',
                  payload: {
                    confirm: {
                      draft_id: 'dr_h5',
                      draft_revision: 1,
                      confirm_token: 'tok_h5',
                      summary_title: '提交价格修改',
                      has_high_risk: false,
                      rows: [{ field: 'price', label: '售价', before: '188', after: '168' }],
                    },
                  },
                },
              ]
            : [],
          has_more: false,
          latest_seq: finished ? 1 : 0,
        });
      }
      if (method === 'POST' && url.endsWith('/timeline/draft/finish')) {
        finished = true;
        return jsonRes({ ...draftTimeline, a2ui_form: null });
      }
      return jsonRes({});
    });

    window.history.replaceState({}, '', '/h5/draft/dr_h5');
    render(<HostedA2UIPage fetchImpl={fetchMock} debounceMs={10} />);

    expect(await screen.findByTestId('mobile-bottom-sheet')).toBeInTheDocument();
    expect(screen.getByTestId('a2ui-form-panel')).toBeInTheDocument();
    expect(screen.getByText('+ 拍照 / 上传单据预填')).toBeInTheDocument();

    await user.click(screen.getByTestId('sheet-submit-draft-btn'));
    expect(await screen.findByText('提交价格修改')).toBeInTheDocument();
  });

  it('handles /h5/bind?bind_code=... securely and explicitly rejects legacy ?bind_im_user= hijack links', async () => {
    const user = userEvent.setup();
    const bindCalls: string[] = [];
    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      if (url.endsWith('/me')) return jsonRes({ user_id: 'emp_a', authenticated: true });
      if (url.endsWith('/channels/bind')) {
        bindCalls.push(String(init?.body ?? ''));
        return jsonRes({ ok: true, binding: { channel: 'wecom_ws' } });
      }
      return jsonRes({});
    });

    // 1. Legacy ?bind_im_user= MUST be rejected without calling bind API
    window.history.replaceState({}, '', '/h5/bind?bind_im_user=victim_ext_1');
    const { unmount } = render(<HostedA2UIPage fetchImpl={fetchMock} />);
    expect(await screen.findByTestId('h5-bind-legacy-rejected')).toBeInTheDocument();
    expect(bindCalls).toHaveLength(0);
    unmount();

    // 2. Signed ?bind_code= calls POST /api/v1/channels/bind
    window.history.replaceState({}, '', '/h5/bind?bind_code=signed_code_5m');
    render(<HostedA2UIPage fetchImpl={fetchMock} />);
    await user.click(await screen.findByTestId('h5-bind-confirm-btn'));
    expect(await screen.findByTestId('h5-bind-success')).toBeInTheDocument();
    expect(bindCalls[0]).toContain('signed_code_5m');
  });

  it('shows HostedLoginCard without tenant_id input on 401, authenticates via HttpOnly cookie, and never touches localStorage', async () => {
    const user = userEvent.setup();
    const getItemSpy = vi.spyOn(Storage.prototype, 'getItem');
    const setItemSpy = vi.spyOn(Storage.prototype, 'setItem');
    let authed = false;

    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      expect(init?.credentials).toBe('include');
      if (url.endsWith('/me')) {
        return authed ? jsonRes({ user_id: 'alice', authenticated: true }) : jsonRes({}, 401);
      }
      if (url.endsWith('/auth/login')) {
        authed = true;
        return jsonRes({ user: { user_id: 'alice', authenticated: true } });
      }
      if (url.includes('/approvals')) return jsonRes({ approvals: [] });
      return jsonRes({ packs: [] });
    });

    render(<HostedA2UIPage fetchImpl={fetchMock} />);
    expect(await screen.findByTestId('hosted-login-card')).toBeInTheDocument();
    expect(screen.queryByLabelText(/租户/)).not.toBeInTheDocument();

    await user.type(screen.getByLabelText('员工账号'), 'alice');
    await user.type(screen.getByLabelText('密码'), 'secret-pass');
    await user.click(screen.getByRole('button', { name: '登录并继续' }));

    expect(await screen.findByTestId('h5-home-view')).toBeInTheDocument();
    expect(getItemSpy).not.toHaveBeenCalled();
    expect(setItemSpy).not.toHaveBeenCalled();
  });

  it('exchanges OAuth callback params, strips code/state/iss from URL, and calls resumeAfterOAuth when resume_approval_id is present', async () => {
    let resumedId = '';
    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();
      if (url.endsWith('/me')) return jsonRes({ user_id: 'emp_a', authenticated: true });
      if (method === 'POST' && url.endsWith('/oauth/kp-mall/exchange')) {
        return jsonRes({ pack_id: 'kp-mall', connected: true, status: 'active' });
      }
      if (method === 'POST' && url.endsWith('/approvals/ap_h5_1/resume-after-oauth')) {
        resumedId = 'ap_h5_1';
        return jsonRes({ approval: { ...sampleApproval, status: 'executed', audit_id: 'aud_resumed' } });
      }
      if (method === 'GET' && url.endsWith('/approvals/ap_h5_1')) {
        return jsonRes({ approval: { ...sampleApproval, status: 'executed', audit_id: 'aud_resumed' } });
      }
      return jsonRes({});
    });

    window.history.replaceState(
      {},
      '',
      '/h5/approvals/ap_h5_1?pack_id=kp-mall&code=c1&state=s1&iss=https%3A%2F%2Fidp.example&resume_approval_id=ap_h5_1',
    );
    render(<HostedA2UIPage fetchImpl={fetchMock} />);

    await waitFor(() => expect(resumedId).toBe('ap_h5_1'));
    expect(window.location.search).not.toContain('code=');
    expect(window.location.search).not.toContain('state=');
  });
});
