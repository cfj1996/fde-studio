import type { SseConnectionState, StreamEvent } from '../types/workbench';

export interface StreamCallbacks {
  onStatusChange?: (state: SseConnectionState) => void;
  onEvent: (event: StreamEvent) => void;
  onComplete?: (lastEventId: string) => void;
}

export interface StreamRunOptions {
  lastEventId?: string;
  signal?: AbortSignal;
  /** Demo-only: forces a simulated mid-stream drop after N events and auto-resumes with Last-Event-ID. */
  dropAfterCount?: number;
  eventDelayMs?: number;
  /** Live-only: maximum automatic reconnect attempts using Last-Event-ID on premature drop (default: 3). */
  maxReconnectAttempts?: number;
  /** Live-only: delay in ms before reconnecting (default: 100). */
  reconnectDelayMs?: number;
}

export interface SseFrame {
  id?: string;
  event?: string;
  data: string;
}

export interface StreamRunResult {
  lastEventId: string;
  reconnected: boolean;
  receivedCount: number;
}

export function parseSseFrames(raw: string): SseFrame[] {
  const blocks = raw.replace(/\r\n/g, '\n').split('\n\n');
  const frames: SseFrame[] = [];
  for (const block of blocks) {
    if (!block.trim()) continue;
    let id: string | undefined;
    let event: string | undefined;
    const dataLines: string[] = [];
    for (const line of block.split('\n')) {
      if (line.startsWith(':')) continue;
      if (line.startsWith('id:')) id = line.slice(3).trim();
      else if (line.startsWith('event:')) event = line.slice(6).trim();
      else if (line.startsWith('data:')) dataLines.push(line.slice(5).trimStart());
    }
    if (dataLines.length > 0) {
      frames.push({ id, event, data: dataLines.join('\n') });
    }
  }
  return frames;
}

export function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  if (ms <= 0) return Promise.resolve();
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new DOMException('Aborted', 'AbortError'));
      return;
    }
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, ms);
    const onAbort = () => {
      clearTimeout(timer);
      reject(new DOMException('Aborted', 'AbortError'));
    };
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

export async function streamLiveSseRun(
  fetchImpl: typeof fetch,
  baseUrl: string,
  runId: string,
  callbacks: StreamCallbacks,
  options: StreamRunOptions,
): Promise<StreamRunResult> {
  let cursorId = options.lastEventId ?? '0';
  let receivedCount = 0;
  let reconnected = false;
  let sawDone = false;
  let attempt = 0;
  const maxReconnectAttempts = options.maxReconnectAttempts ?? 3;
  const reconnectDelayMs = options.reconnectDelayMs ?? 100;

  const processRawBlock = (rawBlock: string): void => {
    for (const frame of parseSseFrames(rawBlock)) {
      const parsed = JSON.parse(frame.data) as StreamEvent;
      const evId = frame.id ?? parsed.id;
      if (Number(evId) <= Number(cursorId)) continue;
      const ev: StreamEvent = { ...parsed, id: evId };
      cursorId = evId;
      receivedCount += 1;
      if (ev.type === 'done') sawDone = true;
      callbacks.onEvent(ev);
    }
  };

  while (!sawDone) {
    if (options.signal?.aborted) throw new DOMException('Aborted', 'AbortError');
    const isReconnect = attempt > 0 || (Boolean(options.lastEventId) && options.lastEventId !== '0');
    if (isReconnect) reconnected = true;
    callbacks.onStatusChange?.(isReconnect ? 'reconnecting' : 'streaming');

    const headers: Record<string, string> = { Accept: 'text/event-stream', 'X-Host-Level': 'L3_WEB' };
    if (cursorId && cursorId !== '0') headers['Last-Event-ID'] = cursorId;
    const url = `${baseUrl}/assistant/runs/${encodeURIComponent(runId)}/stream${
      cursorId && cursorId !== '0' ? `?last_event_id=${encodeURIComponent(cursorId)}` : ''
    }`;

    let attemptErr: unknown = null;
    try {
      const res = await fetchImpl(url, { headers, signal: options.signal });
      if (!res.ok) throw new Error(`SSE stream failed with HTTP ${res.status}`);
      if (res.body && typeof res.body.getReader === 'function') {
        await consumeStreamBody(res.body.getReader(), isReconnect, callbacks, processRawBlock);
      } else {
        const text = await res.text();
        if (isReconnect) callbacks.onStatusChange?.('caught_up');
        processRawBlock(text);
      }
    } catch (err) {
      if ((err instanceof DOMException && err.name === 'AbortError') || options.signal?.aborted) throw err;
      attemptErr = err;
    }

    if (sawDone) break;
    if (attempt >= maxReconnectAttempts) {
      callbacks.onStatusChange?.('error');
      if (attemptErr) throw attemptErr;
      throw new Error(`SSE stream ended prematurely before done after ${maxReconnectAttempts} attempts (lastEventId=${cursorId})`);
    }
    attempt += 1;
    reconnected = true;
    callbacks.onStatusChange?.('reconnecting');
    await sleep(reconnectDelayMs, options.signal);
  }

  if (reconnected) callbacks.onStatusChange?.('caught_up');
  callbacks.onComplete?.(cursorId);
  return { lastEventId: cursorId, reconnected, receivedCount };
}

async function consumeStreamBody(
  reader: ReadableStreamDefaultReader<Uint8Array>,
  isReconnect: boolean,
  callbacks: StreamCallbacks,
  processRawBlock: (block: string) => void,
): Promise<void> {
  const decoder = new TextDecoder('utf-8');
  let buffer = '';
  let emittedCaughtUp = false;
  const emitCaughtUp = () => {
    if (isReconnect && !emittedCaughtUp) {
      emittedCaughtUp = true;
      callbacks.onStatusChange?.('caught_up');
    }
  };
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) {
        buffer += decoder.decode();
        break;
      }
      buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n');
      let idx = buffer.indexOf('\n\n');
      while (idx !== -1) {
        const block = buffer.slice(0, idx);
        buffer = buffer.slice(idx + 2);
        if (block.trim()) {
          emitCaughtUp();
          processRawBlock(block);
        }
        idx = buffer.indexOf('\n\n');
      }
    }
    if (buffer.trim()) {
      emitCaughtUp();
      processRawBlock(buffer);
    }
  } finally {
    reader.releaseLock();
  }
}

export async function streamDemoSseRun(
  allEvents: StreamEvent[],
  callbacks: StreamCallbacks,
  options: StreamRunOptions,
  defaultDelayMs: number,
): Promise<StreamRunResult> {
  let cursorId = options.lastEventId ?? '0';
  let receivedCount = 0;
  let reconnected = false;
  const delayMs = options.eventDelayMs ?? defaultDelayMs;

  callbacks.onStatusChange?.(cursorId !== '0' ? 'reconnecting' : 'streaming');
  let emittedBeforeDrop = 0;
  let didDrop = false;

  for (const ev of allEvents) {
    if (Number(ev.id) <= Number(cursorId)) continue;
    if (options.dropAfterCount !== undefined && !didDrop && emittedBeforeDrop >= options.dropAfterCount) {
      didDrop = true;
      reconnected = true;
      callbacks.onStatusChange?.('reconnecting');
      await sleep(delayMs, options.signal);
      callbacks.onStatusChange?.('caught_up');
    }
    await sleep(delayMs, options.signal);
    cursorId = ev.id;
    receivedCount += 1;
    emittedBeforeDrop += 1;
    callbacks.onEvent(ev);
  }

  if (options.lastEventId && options.lastEventId !== '0') {
    reconnected = true;
    callbacks.onStatusChange?.('caught_up');
  }
  callbacks.onComplete?.(cursorId);
  return { lastEventId: cursorId, reconnected, receivedCount };
}
