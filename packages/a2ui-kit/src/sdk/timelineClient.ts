import type { A2UIForm } from '../types';
import { assertNoRawBase64Media } from '../security/base64Guard';
import type {
  CancelRunResponse,
  EmployeeTimelineState,
  ImBindResponse,
  OAuthExchangePayload,
  OAuthStartView,
  OAuthStatusView,
  PackCatalogSummary,
  StartRunRequest,
  StartRunResponse,
  TimelineCursorParams,
  TimelinePageResponse,
  TimelinePatchDraftRequest,
  TimelineSseEvent,
  TopicResetOptions,
  TopicResetResponse,
} from '../types/protocol';
import {
  createIdempotencyKey,
  normalizeInboxSummary,
  parseProtocolError,
  requestJson,
  resolveFetch,
  type SdkClientOptions,
} from './http';

export interface RunStreamHandlers {
  onOpen?: () => void;
  onClose?: () => void;
  onEvent?: (event: TimelineSseEvent) => void;
  onThinking?: (event: TimelineSseEvent) => void;
  onToolProgress?: (event: TimelineSseEvent) => void;
  onA2UIPatch?: (event: TimelineSseEvent) => void;
  onFinal?: (event: TimelineSseEvent) => void;
  onError?: (event: TimelineSseEvent) => void;
}

function parseSseFrame(rawFrame: string): TimelineSseEvent | null {
  const lines = rawFrame.split(/\r?\n/);
  let id: string | undefined;
  let eventName = 'message';
  const dataLines: string[] = [];

  for (const line of lines) {
    if (!line || line.startsWith(':')) continue;
    const sep = line.indexOf(':');
    const field = sep === -1 ? line : line.slice(0, sep);
    let value = sep === -1 ? '' : line.slice(sep + 1);
    if (value.startsWith(' ')) value = value.slice(1);
    if (field === 'id') id = value;
    else if (field === 'event') eventName = value;
    else if (field === 'data') dataLines.push(value);
  }

  if (dataLines.length === 0 && eventName === 'message') return null;
  const rawData = dataLines.join('\n');
  let parsed: Record<string, unknown> = {};
  if (rawData) {
    try {
      const val = JSON.parse(rawData) as unknown;
      parsed = val && typeof val === 'object' ? (val as Record<string, unknown>) : { value: val };
    } catch {
      parsed = { raw: rawData };
    }
  }
  const typeFromData = typeof parsed.type === 'string' ? parsed.type : undefined;
  const runId = typeof parsed.run_id === 'string' ? parsed.run_id : undefined;
  return {
    id: id ?? (typeof parsed.id === 'string' ? parsed.id : undefined),
    event: eventName === 'message' && typeFromData ? typeFromData : eventName,
    run_id: runId,
    data: parsed,
  };
}

function dispatchSseEvent(ev: TimelineSseEvent, handlers: RunStreamHandlers): void {
  handlers.onEvent?.(ev);
  switch (ev.event) {
    case 'thinking':
      handlers.onThinking?.(ev);
      break;
    case 'tool_progress':
      handlers.onToolProgress?.(ev);
      break;
    case 'a2ui_patch':
      handlers.onA2UIPatch?.(ev);
      break;
    case 'final':
      handlers.onFinal?.(ev);
      break;
    case 'error':
      handlers.onError?.(ev);
      break;
    default:
      break;
  }
}

interface TimelineDraftEnvelope {
  timeline: EmployeeTimelineState;
  draft?: { a2ui_form?: A2UIForm | null } | null;
  confirm?: unknown;
  report?: unknown;
  message?: unknown;
}

function unwrapTimelineState(
  raw: EmployeeTimelineState | TimelineDraftEnvelope,
): EmployeeTimelineState {
  if ('timeline' in raw && raw.timeline) {
    const base = raw.timeline;
    const formFromDraft = raw.draft?.a2ui_form;
    if (formFromDraft !== undefined && base.a2ui_form === undefined) {
      return { ...base, a2ui_form: formFromDraft };
    }
    return base;
  }
  return raw as EmployeeTimelineState;
}

export class TimelineClient {
  private readonly baseUrl: string;
  private readonly authBaseUrl: string;
  private readonly fetchImpl: typeof fetch;

  constructor(options: SdkClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '/api/v2/agent').replace(/\/$/, '');
    this.authBaseUrl = (options.authBaseUrl ?? '/api/v1').replace(/\/$/, '');
    this.fetchImpl = resolveFetch(options.fetchImpl);
  }

  async getTimeline(cursor: TimelineCursorParams = {}): Promise<TimelinePageResponse> {
    const sp = new URLSearchParams();
    if (cursor.before_seq !== undefined) sp.set('before_seq', String(cursor.before_seq));
    if (cursor.after_seq !== undefined) sp.set('after_seq', String(cursor.after_seq));
    if (cursor.limit !== undefined) sp.set('limit', String(cursor.limit));
    const qs = sp.toString();
    const res = await requestJson<TimelinePageResponse>(
      this.fetchImpl,
      `${this.baseUrl}/timeline${qs ? `?${qs}` : ''}`,
      { method: 'GET' },
    );
    return {
      ...res,
      inbox_summary: normalizeInboxSummary(res.counts, res.inbox_summary ?? res.timeline?.inbox_summary),
    };
  }

  resetTopic(opts: TopicResetOptions = {}): Promise<TopicResetResponse> {
    return requestJson<TopicResetResponse>(this.fetchImpl, `${this.baseUrl}/timeline/topic-reset`, {
      method: 'POST',
      body: JSON.stringify(opts),
    });
  }

  async startRun(req: StartRunRequest): Promise<StartRunResponse> {
    assertNoRawBase64Media(req);
    const idempotencyKey = req.idempotency_key || createIdempotencyKey('run');
    const { idempotency_key: _ignored, ...payload } = req;
    return requestJson<StartRunResponse>(this.fetchImpl, `${this.baseUrl}/timeline/runs`, {
      method: 'POST',
      headers: { 'Idempotency-Key': idempotencyKey },
      body: JSON.stringify(payload),
    });
  }

  async subscribeRunStream(
    runId: string,
    lastEventId: string | undefined,
    handlers: RunStreamHandlers,
    signal?: AbortSignal,
  ): Promise<void> {
    const qs = lastEventId ? `?last_event_id=${encodeURIComponent(lastEventId)}` : '';
    const headers: Record<string, string> = { Accept: 'text/event-stream' };
    if (lastEventId) headers['Last-Event-ID'] = lastEventId;

    const res = await this.fetchImpl(
      `${this.baseUrl}/timeline/runs/${encodeURIComponent(runId)}/stream${qs}`,
      { method: 'GET', credentials: 'include', headers, signal },
    );
    if (!res.ok) {
      throw await parseProtocolError(res);
    }
    handlers.onOpen?.();

    const reader = res.body?.getReader();
    if (!reader) {
      handlers.onClose?.();
      return;
    }

    const decoder = new TextDecoder();
    let buffer = '';
    try {
      while (true) {
        const { value, done } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const parts = buffer.split(/\r?\n\r?\n/);
        buffer = parts.pop() ?? '';
        for (const frame of parts) {
          const ev = parseSseFrame(frame);
          if (ev) dispatchSseEvent(ev, handlers);
        }
      }
      buffer += decoder.decode();
      if (buffer.trim()) {
        const ev = parseSseFrame(buffer);
        if (ev) dispatchSseEvent(ev, handlers);
      }
    } finally {
      reader.releaseLock();
      handlers.onClose?.();
    }
  }

  cancelRun(runId: string): Promise<CancelRunResponse> {
    return requestJson<CancelRunResponse>(
      this.fetchImpl,
      `${this.baseUrl}/timeline/runs/${encodeURIComponent(runId)}/cancel`,
      { method: 'POST' },
    );
  }

  async patchDraft(req: TimelinePatchDraftRequest): Promise<EmployeeTimelineState> {
    assertNoRawBase64Media(req);
    const raw = await requestJson<EmployeeTimelineState | TimelineDraftEnvelope>(
      this.fetchImpl,
      `${this.baseUrl}/timeline/draft`,
      { method: 'PATCH', body: JSON.stringify(req) },
    );
    return unwrapTimelineState(raw);
  }

  async finishDraft(): Promise<EmployeeTimelineState> {
    const raw = await requestJson<EmployeeTimelineState | TimelineDraftEnvelope>(
      this.fetchImpl,
      `${this.baseUrl}/timeline/draft/finish`,
      { method: 'POST' },
    );
    return unwrapTimelineState(raw);
  }

  async confirmDraft(confirmToken: string): Promise<EmployeeTimelineState> {
    const raw = await requestJson<EmployeeTimelineState | TimelineDraftEnvelope>(
      this.fetchImpl,
      `${this.baseUrl}/timeline/draft/confirm`,
      { method: 'POST', body: JSON.stringify({ confirm_token: confirmToken }) },
    );
    return unwrapTimelineState(raw);
  }

  async discardDraft(park?: boolean): Promise<EmployeeTimelineState> {
    const raw = await requestJson<EmployeeTimelineState | TimelineDraftEnvelope>(
      this.fetchImpl,
      `${this.baseUrl}/timeline/draft/discard`,
      park !== undefined ? { method: 'POST', body: JSON.stringify({ park }) } : { method: 'POST' },
    );
    return unwrapTimelineState(raw);
  }

  async listPacks(): Promise<PackCatalogSummary[]> {
    const raw = await requestJson<PackCatalogSummary[] | { packs?: PackCatalogSummary[] }>(
      this.fetchImpl,
      `${this.baseUrl}/packs`,
      { method: 'GET' },
    );
    return Array.isArray(raw) ? raw : Array.isArray(raw?.packs) ? raw.packs : [];
  }

  getOAuthStatus(packId: string): Promise<OAuthStatusView> {
    return requestJson<OAuthStatusView>(
      this.fetchImpl,
      `${this.baseUrl}/oauth/${encodeURIComponent(packId)}/status`,
      { method: 'GET' },
    );
  }

  startOAuth(packId: string, redirectUri: string): Promise<OAuthStartView> {
    return requestJson<OAuthStartView>(
      this.fetchImpl,
      `${this.baseUrl}/oauth/${encodeURIComponent(packId)}/start`,
      { method: 'POST', body: JSON.stringify({ redirect_uri: redirectUri }) },
    );
  }

  exchangeOAuth(packId: string, req: OAuthExchangePayload): Promise<OAuthStatusView> {
    return requestJson<OAuthStatusView>(
      this.fetchImpl,
      `${this.baseUrl}/oauth/${encodeURIComponent(packId)}/exchange`,
      { method: 'POST', body: JSON.stringify(req) },
    );
  }

  disconnectOAuth(packId: string): Promise<{ disconnected: boolean }> {
    return requestJson<{ disconnected: boolean }>(
      this.fetchImpl,
      `${this.baseUrl}/oauth/${encodeURIComponent(packId)}/disconnect`,
      { method: 'POST' },
    );
  }

  bindImCode(bindCode: string): Promise<ImBindResponse> {
    return requestJson<ImBindResponse>(this.fetchImpl, `${this.authBaseUrl}/channels/bind`, {
      method: 'POST',
      body: JSON.stringify({ bind_code: bindCode }),
    });
  }
}

export function createTimelineClient(options?: SdkClientOptions): TimelineClient {
  return new TimelineClient(options);
}
