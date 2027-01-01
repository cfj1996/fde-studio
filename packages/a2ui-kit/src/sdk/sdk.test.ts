import { describe, expect, it, vi } from 'vitest';
import {
  ApprovalClient,
  ProtocolApiError,
  TimelineClient,
  createApprovalClient,
  createTimelineClient,
  type TimelineSseEvent,
} from './index';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function sseResponse(chunks: string[], status = 200): Response {
  const encoder = new TextEncoder();
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) {
        controller.enqueue(encoder.encode(chunk));
      }
      controller.close();
    },
  });
  return new Response(stream, {
    status,
    headers: { 'Content-Type': 'text/event-stream' },
  });
}

describe('TimelineClient SDK', () => {
  it('loads timeline with keyset cursor params and credentials include', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      jsonResponse({
        timeline: { timeline_id: 'tl_1', last_topic_seq: 10, version: 3 },
        messages: [{ msg_id: 'm1', seq: 11, role: 'user', kind: 'text', created_at: '2027-01-01T00:00:00Z' }],
        has_more: true,
        next_before_seq: 10,
        latest_seq: 11,
      }),
    );

    const client = createTimelineClient({ fetchImpl: fetchMock as unknown as typeof fetch });
    expect(client).toBeInstanceOf(TimelineClient);

    const page = await client.getTimeline({ before_seq: 50, limit: 25 });
    expect(page.timeline.timeline_id).toBe('tl_1');
    expect(page.has_more).toBe(true);
    expect(page.latest_seq).toBe(11);

    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('/api/v2/agent/timeline?before_seq=50&limit=25');
    expect(init.credentials).toBe('include');
    expect(init.method).toBe('GET');
  });

  it('handles topic reset and surfaces 409 active_draft_exists as ProtocolApiError', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        jsonResponse({ error: { code: 'active_draft_exists', message: '存在未提交草稿' } }, 409),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          timeline: { timeline_id: 'tl_1', last_topic_seq: 20, version: 4 },
          boundary_message: { msg_id: 'm20', seq: 20, role: 'system', kind: 'topic_boundary', created_at: '2027-01-01T00:00:00Z' },
        }),
      );

    const client = createTimelineClient({ fetchImpl: fetchMock as unknown as typeof fetch });

    await expect(client.resetTopic()).rejects.toMatchObject({
      name: 'ProtocolApiError',
      status: 409,
      code: 'active_draft_exists',
    });

    const reset = await client.resetTopic({ park_draft: true });
    expect(reset.boundary_message.kind).toBe('topic_boundary');
    expect(reset.timeline.last_topic_seq).toBe(20);
  });

  it('starts run with Idempotency-Key and rejects raw base64 payloads', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      jsonResponse({ run_id: 'run_42', timeline_id: 'tl_1', user_msg_seq: 12, status: 'running' }, 202),
    );
    const client = createTimelineClient({ fetchImpl: fetchMock as unknown as typeof fetch });

    await expect(
      client.startRun({
        content: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAUA',
      }),
    ).rejects.toThrow(/Base64/i);
    expect(fetchMock).not.toHaveBeenCalled();

    const started = await client.startRun({
      content: '查订单 1001',
      attachments: [{ asset_id: 'ast_9', filename: 'quote.pdf', mime: 'application/pdf', size: 1024 }],
      idempotency_key: 'idem_fixed_1',
    });
    expect(started.run_id).toBe('run_42');
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('/api/v2/agent/timeline/runs');
    expect((init.headers as Record<string, string>)['Idempotency-Key']).toBe('idem_fixed_1');
  });

  it('subscribes to SSE run stream with Last-Event-ID and parses split chunks cleanly', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      sseResponse([
        'id: 101\nevent: thinking\ndata: {"id":"101","run_id":"run_1","type":"thinking","delta":"正在查询"}\n\n',
        'id: 102\nevent: tool_progress\ndata: {"id":"102","run_id":"run_1","step":"query",',
        '"label":"拉取商品详情","status":"running"}\n\nid: 103\nevent: final\ndata: {"id":"103","message":{"msg_id":"m9","seq":9}}\n\n',
      ]),
    );
    const client = createTimelineClient({ fetchImpl: fetchMock as unknown as typeof fetch });

    const seen: TimelineSseEvent[] = [];
    const thinking: string[] = [];
    const finals: unknown[] = [];

    await client.subscribeRunStream('run_1', '100', {
      onEvent: (ev) => seen.push(ev),
      onThinking: (ev) => thinking.push(String(ev.data.delta ?? '')),
      onFinal: (ev) => finals.push(ev.data.message),
    });

    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('/api/v2/agent/timeline/runs/run_1/stream?last_event_id=100');
    expect((init.headers as Record<string, string>)['Last-Event-ID']).toBe('100');
    expect(seen.map((e) => e.event)).toEqual(['thinking', 'tool_progress', 'final']);
    expect(thinking).toEqual(['正在查询']);
    expect(finals).toHaveLength(1);
  });

  it('cancels run and surfaces 409 cancel_forbidden_during_commit', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ run_id: 'run_1', status: 'canceled' }))
      .mockResolvedValueOnce(
        jsonResponse({ error: { code: 'cancel_forbidden_during_commit', message: '写入提交阶段不可取消' } }, 409),
      );
    const client = createTimelineClient({ fetchImpl: fetchMock as unknown as typeof fetch });

    const res = await client.cancelRun('run_1');
    expect(res.status).toBe('canceled');

    await expect(client.cancelRun('run_2')).rejects.toBeInstanceOf(ProtocolApiError);
  });

  it('supports draft helpers, pack catalog, oauth, and signed IM bind_code', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ timeline_id: 'tl_1', last_topic_seq: 0, version: 2 }))
      .mockResolvedValueOnce(jsonResponse({ timeline_id: 'tl_1', last_topic_seq: 0, version: 3 }))
      .mockResolvedValueOnce(jsonResponse({ timeline_id: 'tl_1', last_topic_seq: 0, version: 4 }))
      .mockResolvedValueOnce(jsonResponse({ timeline_id: 'tl_1', last_topic_seq: 0, version: 5 }))
      .mockResolvedValueOnce(jsonResponse({ packs: [{ pack_id: 'p1', title: '商品', version: '1.0.0' }] }))
      .mockResolvedValueOnce(jsonResponse({ authorize_url: 'https://auth.example/go', state: 'st1', expires_at: '2027-01-01T00:05:00Z' }))
      .mockResolvedValueOnce(jsonResponse({ pack_id: 'p1', connected: true, status: 'active' }))
      .mockResolvedValueOnce(jsonResponse({ ok: true, binding: { provider: 'wecom' } }));

    const client = createTimelineClient({ fetchImpl: fetchMock as unknown as typeof fetch });
    await expect(client.patchDraft({ expected_revision: 1, values: { a: 1 } })).resolves.toMatchObject({ version: 2 });
    await expect(client.finishDraft()).resolves.toMatchObject({ version: 3 });
    await expect(client.confirmDraft('tok_1')).resolves.toMatchObject({ version: 4 });
    await expect(client.discardDraft()).resolves.toMatchObject({ version: 5 });

    const packs = await client.listPacks();
    expect(packs[0].pack_id).toBe('p1');

    const oauth = await client.startOAuth('p1', 'https://app/cb');
    expect(oauth.authorize_url).toBe('https://auth.example/go');
    const exchanged = await client.exchangeOAuth('p1', { code: 'c1', state: 'st1' });
    expect(exchanged.connected).toBe(true);

    const bound = await client.bindImCode('signed_code_xyz');
    expect(bound.ok).toBe(true);
    expect((fetchMock.mock.calls[7] as [string])[0]).toBe('/api/v1/channels/bind');
  });

  it('unwraps { timeline, draft/confirm/report } envelopes on draft endpoints and propagates draft.a2ui_form', async () => {
    const sampleForm = {
      draft_id: 'd_9',
      revision: 3,
      preferred_surface: 'side_panel',
      submit_action: 'finish',
      sections: [],
    };
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        jsonResponse({
          timeline: { timeline_id: 'tl_env', last_topic_seq: 1, version: 10 },
          draft: { draft_id: 'd_9', a2ui_form: sampleForm },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          timeline: { timeline_id: 'tl_env', last_topic_seq: 1, version: 11 },
          confirm: { confirm_token: 'tok_9' },
          message: { msg_id: 'm11', seq: 11 },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          timeline: { timeline_id: 'tl_env', last_topic_seq: 1, version: 12 },
          report: { status: 'succeeded' },
          message: { msg_id: 'm12', seq: 12 },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          timeline: { timeline_id: 'tl_env', last_topic_seq: 1, version: 13, active_draft_ref: null },
        }),
      );

    const client = createTimelineClient({ fetchImpl: fetchMock as unknown as typeof fetch });

    const patched = await client.patchDraft({ expected_revision: 2, values: { price: 99 } });
    expect(patched.timeline_id).toBe('tl_env');
    expect(patched.version).toBe(10);
    expect(patched.a2ui_form).toEqual(sampleForm);

    const finished = await client.finishDraft();
    expect(finished.timeline_id).toBe('tl_env');
    expect(finished.version).toBe(11);

    const confirmed = await client.confirmDraft('tok_9');
    expect(confirmed.timeline_id).toBe('tl_env');
    expect(confirmed.version).toBe(12);

    const discarded = await client.discardDraft(true);
    expect(discarded.timeline_id).toBe('tl_env');
    expect(discarded.version).toBe(13);
    expect(discarded.active_draft_ref).toBeNull();
  });
});

describe('ApprovalClient SDK', () => {
  it('lists approvals, unwraps approval detail, and executes all approval actions', async () => {
    const samplePlan = {
      approval_id: 'ap_1',
      pack_id: 'pack_goods',
      operation_id: 'goods.price.update',
      initiator_user_id: 'u_emp',
      status: 'pending_approval',
      diff: [{ field: 'price', label: '售价', before: '100', after: '120', delta: '+20' }],
      created_at: '2027-01-01T00:00:00Z',
    };

    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        jsonResponse({
          approvals: [samplePlan],
          counts: { pending_approval: 2, active_drafts: 1 },
        }),
      )
      .mockResolvedValueOnce(jsonResponse({ approval: samplePlan }))
      .mockResolvedValueOnce(jsonResponse({ approval: { ...samplePlan, status: 'executed', audit_id: 'aud_9' } }))
      .mockResolvedValueOnce(jsonResponse({ approval: { ...samplePlan, status: 'rejected', decision_reason: '折扣过大' } }))
      .mockResolvedValueOnce(jsonResponse({ approval: { ...samplePlan, status: 'pending_approval' } }))
      .mockResolvedValueOnce(jsonResponse({ approval: { ...samplePlan, status: 'executed' } }))
      .mockResolvedValueOnce(jsonResponse({ approval: { ...samplePlan, status: 'withdrawn' } }))
      .mockResolvedValueOnce(jsonResponse({ approval: { ...samplePlan, status: 'executed' } }));

    const client = createApprovalClient({ fetchImpl: fetchMock as unknown as typeof fetch });
    expect(client).toBeInstanceOf(ApprovalClient);

    const list = await client.listApprovals('approver', 'pending_approval');
    expect(list.approvals).toHaveLength(1);
    expect(list.inbox_summary.pending_approval_count).toBe(2);
    expect(list.inbox_summary.active_draft_count).toBe(1);
    expect((fetchMock.mock.calls[0] as [string])[0]).toBe(
      '/api/v2/agent/approvals?role=approver&status=pending_approval',
    );

    const detail = await client.getApproval('ap_1');
    expect(detail.approval_id).toBe('ap_1');

    const approved = await client.approvePlan('ap_1', { comment: '同意调整' });
    expect(approved.status).toBe('executed');
    const [, approveInit] = fetchMock.mock.calls[2] as [string, RequestInit];
    expect((approveInit.headers as Record<string, string>)['Idempotency-Key']).toBeTruthy();

    const rejected = await client.rejectPlan('ap_1', '折扣过大');
    expect(rejected.status).toBe('rejected');

    await expect(
      client.revisePlan('ap_1', { img: 'data:image/jpeg;base64,AAAA' }),
    ).rejects.toThrow(/Base64/i);

    const revised = await client.revisePlan('ap_1', { price: 115 }, '微调价格');
    expect(revised.approval_id).toBe('ap_1');

    const reconciled = await client.reconcilePlan('ap_1');
    expect(reconciled.status).toBe('executed');

    const withdrawn = await client.withdrawPlan('ap_1');
    expect(withdrawn.status).toBe('withdrawn');

    const resumed = await client.resumeAfterOAuth('ap_1');
    expect(resumed.status).toBe('executed');
  });
});
