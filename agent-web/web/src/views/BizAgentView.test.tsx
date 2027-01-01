import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  createApprovalClient,
  createTimelineClient,
  type ApprovalPlanView,
  type TimelineMessage,
} from '@fde/a2ui-kit';
import { BizAgentView } from './BizAgentView';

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

const samplePendingApproval: ApprovalPlanView = {
  approval_id: 'ap_101',
  pack_id: 'kp-mall',
  pack_title: '商城运营助手',
  operation_id: 'product.price.update',
  operation_title: '批量调整会员价',
  summary_title: '春季外套黑卡调价',
  initiator_user_id: 'emp_a',
  initiator_name: '林青',
  status: 'pending_approval',
  plan_digest: 'sha256:abc',
  has_high_risk: true,
  diff: [
    {
      field: 'black_card_price',
      label: '黑卡价',
      before: '199',
      after: '139',
      high_risk: true,
      risk_reason: '降幅超过 30%',
    },
  ],
  created_at: '2027-01-01T08:00:00Z',
};

describe('BizAgentView — Persistent Single Timeline, SSE Streaming, New Topic & Inbox Drawer', () => {
  beforeEach(() => {
    window.sessionStorage.clear();
    window.localStorage.clear();
    window.history.replaceState({}, '', '/agent/');
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('loads persistent timeline with keyset pagination, preserves unsent draft across remount, and inserts topic divider with active-draft prompt', async () => {
    const user = userEvent.setup();
    let topicResetCalls = 0;
    const recentMsgs: TimelineMessage[] = [
      {
        msg_id: 'm_50',
        seq: 50,
        role: 'assistant',
        kind: 'text',
        content: '**最近一条历史消息**，请核对 `SKU-1001`',
        pack_id: 'kp-mall',
        created_at: '2027-01-01T09:10:00Z',
      },
    ];
    const olderMsgs: TimelineMessage[] = [
      {
        msg_id: 'm_49',
        seq: 49,
        role: 'user',
        kind: 'text',
        content: '更早的历史订单查询',
        created_at: '2027-01-01T08:50:00Z',
      },
    ];

    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      if (url.includes('/timeline/topic-reset')) {
        topicResetCalls += 1;
        const body = JSON.parse(String(init?.body ?? '{}')) as { park_draft?: boolean };
        if (!body.park_draft) {
          return jsonRes(
            { error: { code: 'active_draft_exists', message: 'active draft exists' } },
            409,
          );
        }
        return jsonRes({
          timeline: { timeline_id: 'tl_u1', last_topic_seq: 51, version: 2, active_draft_ref: null },
          boundary_message: {
            msg_id: 'm_51',
            seq: 51,
            role: 'system',
            kind: 'topic_boundary',
            content: '开始新话题',
            created_at: '2027-01-01T09:15:00Z',
          },
        });
      }
      if (url.includes('/timeline?before_seq=50')) {
        return jsonRes({
          timeline: { timeline_id: 'tl_u1', last_topic_seq: 0, version: 1 },
          messages: olderMsgs,
          has_more: false,
          latest_seq: 50,
        });
      }
      if (url.includes('/timeline')) {
        return jsonRes({
          timeline: {
            timeline_id: 'tl_u1',
            last_topic_seq: 0,
            version: 1,
            active_draft_ref: { draft_id: 'dr_1', pack_id: 'kp-mall', revision: 1 },
          },
          messages: recentMsgs,
          has_more: true,
          next_before_seq: 50,
          latest_seq: 50,
        });
      }
      if (url.includes('/approvals')) {
        return jsonRes({ approvals: [samplePendingApproval], counts: { pending_approval: 1 } });
      }
      if (url.includes('/packs')) {
        return jsonRes({
          packs: [
            {
              pack_id: 'kp-mall',
              title: '商城运营助手',
              version: '1.0.0',
              oauth_connected: true,
              top_ops: [{ op_id: 'product.list', title: '查询在售商品' }],
            },
          ],
        });
      }
      return jsonRes({});
    });

    const tlClient = createTimelineClient({ fetchImpl: fetchMock });
    const apClient = createApprovalClient({ fetchImpl: fetchMock });
    const { unmount } = render(
      <BizAgentView timelineClient={tlClient} approvalClient={apClient} mobileMode={false} />,
    );

    expect(await screen.findByText('最近一条历史消息')).toBeInTheDocument();
    // No mandatory pack selector or live/demo badge
    expect(screen.queryByTestId('pack-switcher')).not.toBeInTheDocument();
    expect(screen.queryByTestId('pack-slot-badge')).not.toBeInTheDocument();
    expect(screen.queryByTestId('backend-mode-badge')).not.toBeInTheDocument();

    // Keyset pagination loads older messages
    await user.click(screen.getByTestId('load-older-btn'));
    expect(await screen.findByText('更早的历史订单查询')).toBeInTheDocument();

    // Type unsent draft -> unmount -> remount restores draft text cleanly
    const input = screen.getByTestId('timeline-composer-input');
    await user.type(input, '未发送的调价说明');
    unmount();

    render(<BizAgentView timelineClient={tlClient} approvalClient={apClient} mobileMode={false} />);
    expect(await screen.findByDisplayValue('未发送的调价说明')).toBeInTheDocument();

    // Start new topic when active draft exists -> prompts -> park draft -> inserts divider
    await user.click(screen.getByTestId('new-topic-btn'));
    expect(await screen.findByTestId('topic-reset-draft-prompt')).toBeInTheDocument();
    await user.click(screen.getByTestId('topic-reset-park-btn'));

    expect(await screen.findByTestId('topic-boundary-divider')).toHaveTextContent(
      '── 以上为历史，开始新话题 ──',
    );
    expect(topicResetCalls).toBe(2);
  });

  it('streams SSE thinking/tool_progress/final, supports slash palette, voice prefill confirmation, and Inbox drawer approve', async () => {
    const user = userEvent.setup();
    let approved = false;

    const fetchMock: typeof fetch = vi.fn(async (input, init) => {
      const url = String(input);
      const method = (init?.method ?? 'GET').toUpperCase();

      if (method === 'GET' && url.includes('/timeline/runs/run_sse_1/stream')) {
        return sseRes([
          'id: 1\nevent: thinking\ndata: {"delta":"正在匹配订单能力包"}\n\n',
          'id: 2\nevent: tool_progress\ndata: {"step":"s1","label":"查询订单接口","status":"done"}\n\n',
          'id: 3\nevent: final\ndata: {"message":{"msg_id":"m_final","seq":2,"role":"assistant","kind":"text","content":"共找到 **3** 笔异常订单。","created_at":"2027-01-01T09:20:00Z"},"timeline":{"timeline_id":"tl_u1","last_topic_seq":0,"version":2}}\n\n',
        ]);
      }
      if (method === 'GET' && url.includes('/timeline')) {
        return jsonRes({
          timeline: { timeline_id: 'tl_u1', last_topic_seq: 0, version: 1 },
          messages: [],
          has_more: false,
          latest_seq: 0,
        });
      }
      if (method === 'GET' && url.includes('/packs')) {
        return jsonRes({
          packs: [
            {
              pack_id: 'kp-mall',
              title: '商城运营助手',
              version: '1.0.0',
              oauth_connected: true,
              top_ops: [{ op_id: 'order.query', title: '查询异常订单' }],
            },
          ],
        });
      }
      if (method === 'GET' && url.includes('/approvals?role=approver')) {
        return jsonRes({
          approvals: [approved ? { ...samplePendingApproval, status: 'executed', audit_id: 'aud_99' } : samplePendingApproval],
          counts: { pending_approval: approved ? 0 : 1 },
        });
      }
      if (method === 'GET' && url.includes('/approvals?role=initiator')) {
        return jsonRes({ approvals: [], counts: { pending_approval: 0 } });
      }
      if (method === 'POST' && url.includes('/approvals/ap_101/approve')) {
        approved = true;
        return jsonRes({
          approval: { ...samplePendingApproval, status: 'executed', audit_id: 'aud_99' },
        });
      }
      if (method === 'POST' && url.endsWith('/timeline/runs')) {
        expect(init?.headers).toBeDefined();
        return jsonRes({ run_id: 'run_sse_1', user_msg_seq: 1, status: 'running' }, 202);
      }
      if (method === 'GET' && url.includes('/timeline/runs/run_sse_1/stream')) {
        return sseRes([
          'id: 1\nevent: thinking\ndata: {"delta":"正在匹配订单能力包"}\n\n',
          'id: 2\nevent: tool_progress\ndata: {"step":"s1","label":"查询订单接口","status":"done"}\n\n',
          'id: 3\nevent: final\ndata: {"message":{"msg_id":"m_final","seq":2,"role":"assistant","kind":"text","content":"共找到 **3** 笔异常订单。","created_at":"2027-01-01T09:20:00Z"},"timeline":{"timeline_id":"tl_u1","last_topic_seq":0,"version":2}}\n\n',
        ]);
      }
      return jsonRes({});
    });

    const tlClient = createTimelineClient({ fetchImpl: fetchMock });
    const apClient = createApprovalClient({ fetchImpl: fetchMock });
    render(
      <BizAgentView
        timelineClient={tlClient}
        approvalClient={apClient}
        mobileMode={false}
        onVoiceTranscribe={async () => '查一下今日异常订单'}
      />,
    );

    // Sticky Inbox capsule shows pending approval -> open drawer -> approve
    const capsule = await screen.findByTestId('inbox-capsule-btn');
    await waitFor(() => expect(capsule).toHaveTextContent('📌 1 待审批'));
    await user.click(capsule);
    expect(await screen.findByTestId('inbox-drawer')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /批准/ }));
    await waitFor(() => expect(approved).toBe(true));
    await user.click(screen.getByTestId('inbox-drawer-close'));

    // Voice ASR prefills into composer for confirmation (does NOT auto-send!)
    await user.click(screen.getByTestId('composer-voice-btn'));
    expect(await screen.findByDisplayValue('查一下今日异常订单')).toBeInTheDocument();
    expect(screen.getByTestId('voice-prefill-notice')).toBeInTheDocument();

    // Enter sends and streams SSE final message
    const textarea = screen.getByTestId('timeline-composer-input');
    fireEvent.keyDown(textarea, { key: 'Enter', shiftKey: false });
    expect(await screen.findByText(/笔异常订单/)).toBeInTheDocument();

    // Typing "/" opens quick skill palette
    await user.type(textarea, '/');
    expect(await screen.findByTestId('slash-skill-palette')).toHaveTextContent('查询异常订单');
  });
});
