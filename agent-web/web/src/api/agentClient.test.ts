import { describe, expect, it, vi } from 'vitest';
import {
  ALLOWED_IM_WS_CHANNELS,
  AutomationScopeViolationError,
  UnsupportedImChannelError,
  createAgentClient,
  parseSseFrames,
} from './agentClient';
import { RawMediaBlobForbiddenError, assertNoRawBase64Media } from '@fde/a2ui-kit';
import type { IMChannelType, StreamEvent } from '../types/workbench';

describe('AgentApiClient — SSE Last-Event-ID reconnect & security guards', () => {
  it('replays remaining SSE events cleanly from Last-Event-ID without losing or duplicating tokens', async () => {
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    const runId = 'run-reconnect-demo';
    const events: StreamEvent[] = [
      { id: '1', runId, type: 'token', delta: '第一段', timestamp: '2026-12-27T05:00:01Z' },
      { id: '2', runId, type: 'token', delta: '第二段', timestamp: '2026-12-27T05:00:02Z' },
      { id: '3', runId, type: 'token', delta: '第三段', timestamp: '2026-12-27T05:00:03Z' },
      { id: '4', runId, type: 'token', delta: '第四段', timestamp: '2026-12-27T05:00:04Z' },
      { id: '5', runId, type: 'done', timestamp: '2026-12-27T05:00:05Z' },
    ];
    client.seedRunEventsForTest(runId, events);

    // Phase 1: Initial browser session receives events #1 and #2 before refresh/disconnect
    const phase1Received: StreamEvent[] = [];
    const controller = new AbortController();
    let lastSeenId = '0';

    try {
      await client.streamAssistantRun(
        runId,
        {
          onEvent: (ev) => {
            phase1Received.push(ev);
            lastSeenId = ev.id;
            if (ev.id === '2') {
              controller.abort();
            }
          },
        },
        { eventDelayMs: 1, signal: controller.signal },
      );
    } catch {
      // Expected abort simulating mid-stream browser refresh
    }

    expect(phase1Received.map((e) => e.id)).toEqual(['1', '2']);
    expect(lastSeenId).toBe('2');

    // Phase 2: Reconnect with Last-Event-ID = "2" -> receives ONLY #3, #4, #5
    const phase2Received: StreamEvent[] = [];
    const statuses: string[] = [];
    const result = await client.streamAssistantRun(
      runId,
      {
        onStatusChange: (s) => statuses.push(s),
        onEvent: (ev) => phase2Received.push(ev),
      },
      { lastEventId: lastSeenId, eventDelayMs: 0 },
    );

    expect(phase2Received.map((e) => e.id)).toEqual(['3', '4', '5']);
    expect(result.reconnected).toBe(true);
    expect(result.lastEventId).toBe('5');
    expect(statuses).toContain('reconnecting');
    expect(statuses).toContain('caught_up');

    const fullTranscript = [...phase1Received, ...phase2Received]
      .filter((e) => e.type === 'token')
      .map((e) => e.delta)
      .join('');
    expect(fullTranscript).toBe('第一段第二段第三段第四段');
  });

  it('sends Last-Event-ID header in live SSE mode and parses SSE frames accurately', async () => {
    const rawSse = [
      'id: 3',
      'event: token',
      'data: {"id":"3","runId":"run-live","type":"token","delta":"续传令牌A","timestamp":"2026-12-27T05:00:03Z"}',
      '',
      'id: 4',
      'event: done',
      'data: {"id":"4","runId":"run-live","type":"done","timestamp":"2026-12-27T05:00:04Z"}',
      '',
    ].join('\n');

    expect(parseSseFrames(rawSse)).toHaveLength(2);

    const mockFetch = vi.fn().mockResolvedValue({
      ok: true,
      text: async () => rawSse,
    });

    const client = createAgentClient({
      mode: 'live',
      baseUrl: '/api/v1',
      fetchImpl: mockFetch as unknown as typeof fetch,
    });

    const received: StreamEvent[] = [];
    const result = await client.streamAssistantRun(
      'run-live',
      { onEvent: (ev) => received.push(ev) },
      { lastEventId: '2' },
    );

    expect(mockFetch).toHaveBeenCalledTimes(1);
    const [url, init] = mockFetch.mock.calls[0] as [string, RequestInit];
    expect(url).toContain('/api/v1/assistant/runs/run-live/stream?last_event_id=2');
    expect((init.headers as Record<string, string>)['Last-Event-ID']).toBe('2');
    expect(received.map((e) => e.id)).toEqual(['3', '4']);
    expect(result.reconnected).toBe(true);
  });

  it('reads live SSE incrementally via ReadableStream and auto-reconnects with Last-Event-ID on mid-stream drop', async () => {
    const encoder = new TextEncoder();
    const receivedDuringAttempt1: string[] = [];
    let attempt1MidwayObserved = false;

    let pullIndex = 0;
    const firstStream = new ReadableStream<Uint8Array>({
      pull(controller) {
        if (pullIndex === 0) {
          pullIndex += 1;
          // Split a single SSE frame across two chunks to test incremental TextDecoder framing
          controller.enqueue(
            encoder.encode(
              'id: 1\nevent: token\ndata: {"id":"1","runId":"run-stream","type":"token","delta":"实时增量A",',
            ),
          );
          return;
        }
        if (pullIndex === 1) {
          pullIndex += 1;
          controller.enqueue(
            encoder.encode(
              '"timestamp":"2026-12-27T05:00:01Z"}\n\nid: 2\nevent: token\ndata: {"id":"2","runId":"run-stream","type":"token","delta":"实时增量B","timestamp":"2026-12-27T05:00:02Z"}\n\n',
            ),
          );
          return;
        }
        // Simulate abrupt mid-stream network error BEFORE any `done` event arrives
        controller.error(new Error('network reset mid-stream'));
      },
    });

    const secondStream = new ReadableStream<Uint8Array>({
      start(controller) {
        // Server replays from Last-Event-ID: 2 (including duplicate #2 to prove deduplication)
        controller.enqueue(
          encoder.encode(
            [
              'id: 2',
              'event: token',
              'data: {"id":"2","runId":"run-stream","type":"token","delta":"实时增量B","timestamp":"2026-12-27T05:00:02Z"}',
              '',
              'id: 3',
              'event: token',
              'data: {"id":"3","runId":"run-stream","type":"token","delta":"续传增量C","timestamp":"2026-12-27T05:00:03Z"}',
              '',
              'id: 4',
              'event: done',
              'data: {"id":"4","runId":"run-stream","type":"done","timestamp":"2026-12-27T05:00:04Z"}',
              '',
              '',
            ].join('\n'),
          ),
        );
        controller.close();
      },
    });

    const mockFetch = vi
      .fn()
      .mockResolvedValueOnce({ ok: true, body: firstStream })
      .mockResolvedValueOnce({ ok: true, body: secondStream });

    const client = createAgentClient({
      mode: 'live',
      baseUrl: '/api/v1',
      fetchImpl: mockFetch as unknown as typeof fetch,
    });

    const allEvents: StreamEvent[] = [];
    const statuses: string[] = [];

    const result = await client.streamAssistantRun(
      'run-stream',
      {
        onStatusChange: (s) => statuses.push(s),
        onEvent: (ev) => {
          allEvents.push(ev);
          if (mockFetch.mock.calls.length === 1) {
            receivedDuringAttempt1.push(ev.id);
            if (ev.id === '1') {
              attempt1MidwayObserved = true;
            }
          }
        },
      },
      { maxReconnectAttempts: 2, reconnectDelayMs: 0 },
    );

    expect(mockFetch).toHaveBeenCalledTimes(2);
    // First call had no Last-Event-ID; second auto-reconnect call sent Last-Event-ID: 2
    const [firstUrl, firstInit] = mockFetch.mock.calls[0] as [string, RequestInit];
    expect(firstUrl).toBe('/api/v1/assistant/runs/run-stream/stream');
    expect((firstInit.headers as Record<string, string>)['Last-Event-ID']).toBeUndefined();

    const [secondUrl, secondInit] = mockFetch.mock.calls[1] as [string, RequestInit];
    expect(secondUrl).toBe('/api/v1/assistant/runs/run-stream/stream?last_event_id=2');
    expect((secondInit.headers as Record<string, string>)['Last-Event-ID']).toBe('2');

    expect(attempt1MidwayObserved).toBe(true);
    expect(receivedDuringAttempt1).toEqual(['1', '2']);
    expect(allEvents.map((e) => e.id)).toEqual(['1', '2', '3', '4']);
    expect(
      allEvents
        .filter((e) => e.type === 'token')
        .map((e) => e.delta)
        .join(''),
    ).toBe('实时增量A实时增量B续传增量C');
    expect(result.reconnected).toBe(true);
    expect(result.lastEventId).toBe('4');
    expect(statuses).toContain('streaming');
    expect(statuses).toContain('reconnecting');
    expect(statuses).toContain('caught_up');
  });

  it('strictly rejects Base64 media blobs in messages, workspace actions, and metadata', async () => {
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    const maliciousBase64 =
      'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';

    expect(() => assertNoRawBase64Media({ nested: { img: maliciousBase64 } })).toThrow(
      RawMediaBlobForbiddenError,
    );

    await expect(
      client.sendAssistantMessage({
        scopeKind: 'global',
        content: `请识别图片 ${maliciousBase64}`,
      }),
    ).rejects.toThrow(RawMediaBlobForbiddenError);

    await expect(
      client.applyWorkspaceEdit('ws-replenish-001', {
        type: 'attach_asset',
        targetId: 'SKU-MILK-001',
        payload: { rawImage: maliciousBase64 },
      }),
    ).rejects.toThrow(RawMediaBlobForbiddenError);

    // Valid R1 OSS upload produces structured AssetRef (no Base64)
    const ref = await client.uploadAsset({
      file: { name: 'milk-hero.jpg', type: 'image/jpeg', size: 102400 },
      mode: 'r1_direct_oss',
      workspaceId: 'ws-mall-002',
      namespace: 'mall-listing',
    });
    expect(ref.mode).toBe('r1_direct_oss');
    expect(ref.objectKey).toContain('ws-mall-002');
    expect(() => assertNoRawBase64Media(ref)).not.toThrow();
  });

  it('forbids write/approve scope in cloud automations and forbids one-way IM webhook bots', async () => {
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });

    await expect(
      client.createAutomation({
        name: '夜间自动改价写库',
        description: '非法写库测试',
        cronExpression: '0 2 * * *',
        prompt: '自动批准并写库',
        namespace: 'store-replenish',
        capabilityScope: 'approve' as unknown as 'read',
      }),
    ).rejects.toThrow(AutomationScopeViolationError);

    expect(ALLOWED_IM_WS_CHANNELS).toEqual(['wecom_ws', 'dingtalk_stream', 'feishu_ws']);

    for (const forbiddenWebhook of ['wecom_webhook', 'dingtalk_webhook', 'feishu_webhook']) {
      await expect(
        client.sendImTestMessage({
          channelType: forbiddenWebhook as unknown as IMChannelType,
          mode: 'dm',
          text: 'test',
        }),
      ).rejects.toThrow(UnsupportedImChannelError);
    }
  });
});
