import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  RawMediaBlobForbiddenError,
  StateBusClient,
  createDemoWorkspaces,
  type EventSourceLike,
  type VersionConflictEvent,
  type WebSocketLike,
} from '../index';

describe('StateBusClient (WS/SSE lastVersion catch-up, Debounce, 409 Conflict, Multi-Tab, Base64 Guard)', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('connects via WebSocket with lastVersion and catches up on reconnect', async () => {
    vi.useFakeTimers();
    const openedUrls: string[] = [];
    const sockets: WebSocketLike[] = [];

    const bus = new StateBusClient({
      baseUrl: 'https://hub.example.com',
      transportMode: 'ws',
      reconnectDelayMs: 50,
      createWebSocket: (url) => {
        openedUrls.push(url);
        const sock: WebSocketLike = {
          readyState: 1,
          onopen: null,
          onmessage: null,
          onclose: null,
          onerror: null,
          send: vi.fn(),
          close: vi.fn(),
        };
        sockets.push(sock);
        return sock;
      },
    });

    const [ws] = createDemoWorkspaces();
    ws.version = 2;
    bus.seedWorkspaces([ws]);

    bus.connect(ws.workspaceId);
    expect(openedUrls[0]).toContain(`lastVersion=2`);
    sockets[0].onopen?.();
    expect(bus.getConnectionStatus()).toBe('connected');

    // Simulate network drop -> automatic reconnect with lastVersion=2
    sockets[0].onclose?.();
    expect(bus.getConnectionStatus()).toBe('reconnecting');
    vi.advanceTimersByTime(60);
    expect(openedUrls.length).toBe(2);
    expect(openedUrls[1]).toContain('lastVersion=2');

    // Server sends catch-up snapshot at v5
    sockets[1].onopen?.();
    sockets[1].onmessage?.({
      data: JSON.stringify({
        type: 'snapshot',
        workspaceId: ws.workspaceId,
        version: 5,
        draftState: { ...ws.draftState, note: 'Caught up from server v5' },
      }),
    });

    expect(bus.getWorkspace(ws.workspaceId)?.version).toBe(5);
    expect(bus.getWorkspace(ws.workspaceId)?.draftState.note).toBe('Caught up from server v5');
    bus.disconnect();
  });

  it('supports SSE transport catch-up via lastVersion', () => {
    const sseUrls: string[] = [];
    let activeEs: EventSourceLike | null = null;

    const bus = new StateBusClient({
      baseUrl: 'https://hub.example.com',
      transportMode: 'sse',
      createEventSource: (url) => {
        sseUrls.push(url);
        activeEs = {
          onopen: null,
          onmessage: null,
          onerror: null,
          close: vi.fn(),
        };
        return activeEs;
      },
    });

    const [ws] = createDemoWorkspaces();
    ws.version = 1;
    bus.seedWorkspaces([ws]);

    bus.connect(ws.workspaceId);
    expect(sseUrls[0]).toContain('/events?lastVersion=1');
    activeEs!.onopen?.();
    activeEs!.onmessage?.({
      data: JSON.stringify({
        type: 'state_updated',
        workspaceId: ws.workspaceId,
        version: 4,
        draftState: { ...ws.draftState, note: 'SSE live push v4' },
      }),
    });

    expect(bus.getWorkspace(ws.workspaceId)?.version).toBe(4);
    expect(bus.getWorkspace(ws.workspaceId)?.draftState.note).toBe('SSE live push v4');
    bus.disconnect();
  });

  it('applies optimistic local updates immediately and coalesces server calls via debounce', async () => {
    vi.useFakeTimers();
    const sendAction = vi.fn(async (_wsId, action) => ({
      status: 200,
      version: (action.baseVersion ?? 1) + 1,
      draftState: { note: action.payload.value },
    }));

    const bus = new StateBusClient({
      transportMode: 'ws',
      debounceMs: 100,
      adapter: { sendAction },
    });

    const [ws] = createDemoWorkspaces();
    ws.version = 3;
    bus.seedWorkspaces([ws]);

    const p1 = bus.applyAction(ws.workspaceId, {
      type: 'update_field',
      targetId: 'note',
      payload: { path: 'note', value: 'First keystroke' },
    });
    expect(bus.getWorkspace(ws.workspaceId)?.draftState.note).toBe('First keystroke');

    const p2 = bus.applyAction(ws.workspaceId, {
      type: 'update_field',
      targetId: 'note',
      payload: { path: 'note', value: 'Final debounced value' },
    });
    expect(bus.getWorkspace(ws.workspaceId)?.draftState.note).toBe('Final debounced value');
    expect(sendAction).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(110);
    await Promise.all([p1, p2]);

    expect(sendAction).toHaveBeenCalledTimes(1);
    expect(bus.getWorkspace(ws.workspaceId)?.version).toBe(4);
  });

  it('detects optimistic concurrency 409 conflict and resolves via accept_server or rebase_local', async () => {
    const conflicts: VersionConflictEvent[] = [];
    const sendAction = vi.fn(async () => ({
      status: 409,
      version: 9,
      draftState: { note: 'Concurrent mobile edit v9', storeId: 'STORE-SH-018' },
      message: 'Stale baseVersion 3; server is at v9',
    }));

    const bus = new StateBusClient({
      transportMode: 'ws',
      debounceMs: 0,
      adapter: { sendAction },
    });
    bus.onConflict((c) => conflicts.push(c));

    const [ws] = createDemoWorkspaces();
    ws.version = 3;
    bus.seedWorkspaces([ws]);

    await bus.applyAction(
      ws.workspaceId,
      { type: 'update_field', targetId: 'note', payload: { path: 'note', value: 'Desktop edit' } },
      { immediate: true },
    );

    expect(conflicts).toHaveLength(1);
    expect(conflicts[0].localVersion).toBe(3);
    expect(conflicts[0].serverVersion).toBe(9);
    expect(bus.getWorkspace(ws.workspaceId)?.status).toBe('conflict');

    // Accept server state clears conflict and fast-forwards version
    const resolved = bus.resolveConflict(ws.workspaceId, 'accept_server');
    expect(resolved.version).toBe(9);
    expect(resolved.draftState.note).toBe('Concurrent mobile edit v9');
    expect(resolved.status).toBe('draft');
    expect(bus.getConflict(ws.workspaceId)).toBeUndefined();
  });

  it('enforces single active tab (isActive) focus switching and undo/redo', async () => {
    const bus = new StateBusClient({ transportMode: 'local' });
    const list = createDemoWorkspaces();
    bus.seedWorkspaces(list);

    expect(bus.getWorkspaces().filter((w) => w.isActive).map((w) => w.workspaceId)).toEqual([
      'ws-store-018',
    ]);

    await bus.setActiveTab('ws-mall-floor-03');
    expect(bus.getWorkspaces().filter((w) => w.isActive).map((w) => w.workspaceId)).toEqual([
      'ws-mall-floor-03',
    ]);

    await bus.applyAction('ws-mall-floor-03', {
      type: 'update_field',
      targetId: 'floorTitle',
      payload: { path: 'floorTitle', value: 'Spring Festival Deals' },
    });
    expect(bus.getWorkspace('ws-mall-floor-03')?.draftState.floorTitle).toBe('Spring Festival Deals');

    bus.undo('ws-mall-floor-03');
    expect(bus.getWorkspace('ws-mall-floor-03')?.draftState.floorTitle).toBe('Winter Fresh Picks');

    bus.redo('ws-mall-floor-03');
    expect(bus.getWorkspace('ws-mall-floor-03')?.draftState.floorTitle).toBe('Spring Festival Deals');
  });

  it('rejects raw Base64 media blobs client-side before modifying workspace state', () => {
    const bus = new StateBusClient({ transportMode: 'local' });
    const [ws] = createDemoWorkspaces();
    bus.seedWorkspaces([ws]);

    expect(() =>
      bus.applyAction(ws.workspaceId, {
        type: 'update_field',
        targetId: 'evidencePhoto',
        payload: {
          path: 'evidencePhoto',
          value: 'data:image/jpeg;base64,/9j/4AAQSkZJRgABAQAAAQABAAD/',
        },
      }),
    ).toThrow(RawMediaBlobForbiddenError);
  });
});
