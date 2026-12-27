import type {
  AtomicAction,
  DataModel,
  FloorSlot,
  RestrictedWidgetSDK,
  SkuRow,
  WorkspaceState,
} from '../types/a2ui';
import { assertNoRawBase64Media } from './base64Guard';

export type TransportMode = 'ws' | 'sse' | 'local';
export type ConnectionStatus = 'disconnected' | 'connecting' | 'connected' | 'reconnecting';

export interface VersionConflictEvent {
  workspaceId: string;
  localVersion: number;
  serverVersion: number;
  localDraftState: DataModel;
  serverDraftState: DataModel;
  serverBaseSnapshot?: DataModel;
  message: string;
}

export interface StateBusServerEvent {
  type: 'snapshot' | 'state_updated' | 'conflict' | 'tab_activated' | 'error';
  workspaceId: string;
  version?: number;
  draftState?: DataModel;
  baseSnapshot?: DataModel;
  isActive?: boolean;
  message?: string;
}

export interface StateBusResponse {
  status: number;
  version: number;
  draftState: DataModel;
  baseSnapshot?: DataModel;
  message?: string;
}

export interface StateBusTransportAdapter {
  sendAction: (
    workspaceId: string,
    action: AtomicAction,
    headers?: Record<string, string>,
  ) => Promise<StateBusResponse>;
  setActive?: (conversationId: string, workspaceId: string) => Promise<void>;
  undo?: (workspaceId: string) => Promise<StateBusResponse>;
}

export interface WebSocketLike {
  readyState: number;
  onopen: ((ev?: unknown) => void) | null;
  onmessage: ((ev: { data: string }) => void) | null;
  onclose: ((ev?: unknown) => void) | null;
  onerror: ((ev?: unknown) => void) | null;
  send: (data: string) => void;
  close: () => void;
}

export interface EventSourceLike {
  onopen: ((ev?: unknown) => void) | null;
  onmessage: ((ev: { data: string }) => void) | null;
  onerror: ((ev?: unknown) => void) | null;
  close: () => void;
}

export interface StateBusClientOptions {
  baseUrl?: string;
  transportMode?: TransportMode;
  authToken?: string;
  debounceMs?: number;
  reconnectDelayMs?: number;
  maxUndoDepth?: number;
  adapter?: StateBusTransportAdapter;
  createWebSocket?: (url: string) => WebSocketLike;
  createEventSource?: (url: string) => EventSourceLike;
  fetchImpl?: typeof fetch;
}

export interface StateBusListenerMap {
  stateChange: (workspaces: WorkspaceState[]) => void;
  connectionChange: (status: ConnectionStatus) => void;
  conflict: (conflict: VersionConflictEvent) => void;
}

function deepClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function setByPath(target: DataModel, path: string, value: unknown): DataModel {
  const next = deepClone(target);
  const parts = path.split('.').filter(Boolean);
  if (parts.length === 0) return next;
  let cursor: Record<string, unknown> = next;
  for (let i = 0; i < parts.length - 1; i += 1) {
    const segment = parts[i];
    const current = cursor[segment];
    if (current === null || typeof current !== 'object' || Array.isArray(current)) {
      cursor[segment] = {};
    }
    cursor = cursor[segment] as Record<string, unknown>;
  }
  cursor[parts[parts.length - 1]] = value;
  return next;
}

/**
 * Pure domain-level reducer applying semantic stable-ID AtomicActions to a DataModel.
 * Never permits raw array-index JSON Patch mutations.
 */
export function applyAtomicActionToDraft(draft: DataModel, action: AtomicAction): DataModel {
  assertNoRawBase64Media(action.payload);
  const next = deepClone(draft);

  switch (action.type) {
    case 'update_field': {
      const path = String(action.payload.path ?? action.targetId ?? '');
      if (!path) return next;
      return setByPath(next, path, action.payload.value);
    }

    case 'patch_fields': {
      const fields = action.payload.fields;
      if (fields && typeof fields === 'object' && !Array.isArray(fields)) {
        let updated = next;
        for (const [k, v] of Object.entries(fields as Record<string, unknown>)) {
          updated = setByPath(updated, k, v);
        }
        return updated;
      }
      return next;
    }

    case 'update_sku_row': {
      const skuId = action.targetId ?? String(action.payload.skuId ?? '');
      const fieldKey = String(action.payload.collectionKey ?? 'skus');
      const rows = Array.isArray(next[fieldKey]) ? (next[fieldKey] as SkuRow[]) : [];
      const patch = (action.payload.patch ?? {}) as Record<string, unknown>;
      next[fieldKey] = rows.map((row) =>
        row.skuId === skuId ? { ...row, ...patch, skuId: row.skuId } : row,
      );
      return next;
    }

    case 'select_sku_rows': {
      const selectedIds = Array.isArray(action.payload.selectedIds)
        ? (action.payload.selectedIds as string[])
        : [];
      next.selectedSkuIds = [...new Set(selectedIds)];
      return next;
    }

    case 'reorder_floor_slot': {
      const slotId = action.targetId ?? String(action.payload.slotId ?? '');
      const targetSlotId = String(action.payload.targetSlotId ?? '');
      const collectionKey = String(action.payload.collectionKey ?? 'slots');
      const slots = Array.isArray(next[collectionKey])
        ? ([...(next[collectionKey] as FloorSlot[])] as FloorSlot[])
        : [];
      const fromIdx = slots.findIndex((s) => s.slotId === slotId);
      const toIdx = slots.findIndex((s) => s.slotId === targetSlotId);
      if (fromIdx === -1 || toIdx === -1 || fromIdx === toIdx) return next;
      const [moved] = slots.splice(fromIdx, 1);
      slots.splice(toIdx, 0, moved);
      next[collectionKey] = slots.map((s, idx) => ({ ...s, position: idx + 1 }));
      return next;
    }

    case 'replace_slot_sku': {
      const slotId = action.targetId ?? String(action.payload.slotId ?? '');
      const collectionKey = String(action.payload.collectionKey ?? 'slots');
      const slots = Array.isArray(next[collectionKey]) ? (next[collectionKey] as FloorSlot[]) : [];
      next[collectionKey] = slots.map((slot) =>
        slot.slotId === slotId
          ? {
              ...slot,
              skuId: String(action.payload.skuId ?? slot.skuId ?? ''),
              skuName: String(action.payload.skuName ?? slot.skuName ?? ''),
            }
          : slot,
      );
      return next;
    }

    case 'attach_asset_ref': {
      const fieldKey = String(action.payload.fieldKey ?? action.targetId ?? 'assets');
      const existing = Array.isArray(next[fieldKey]) ? [...(next[fieldKey] as unknown[])] : [];
      existing.push(action.payload.assetRef);
      next[fieldKey] = existing;
      return next;
    }

    case 'remove_asset_ref': {
      const fieldKey = String(action.payload.fieldKey ?? 'assets');
      const assetId = action.targetId ?? String(action.payload.assetId ?? '');
      const existing = Array.isArray(next[fieldKey])
        ? (next[fieldKey] as Array<{ assetId?: string }>)
        : [];
      next[fieldKey] = existing.filter((item) => item.assetId !== assetId);
      return next;
    }

    default: {
      if (action.targetId) {
        return setByPath(next, action.targetId, action.payload);
      }
      return { ...next, ...action.payload };
    }
  }
}

interface PendingFlush {
  timer: ReturnType<typeof setTimeout> | null;
  action: AtomicAction;
  resolvers: Array<{ resolve: (ws: WorkspaceState) => void; reject: (err: unknown) => void }>;
}

/**
 * Workspace State Bus Client:
 * - WS/SSE real-time sync with `lastVersion` reconnect catch-up
 * - Debounced optimistic local updates + undo/redo stack (cap 20)
 * - Optimistic concurrency conflict (HTTP 409) detection & resolution
 * - Multi-tab single `isActive` focus switching
 * - Client-side Base64 media blob guard
 */
export class StateBusClient {
  private readonly baseUrl: string;
  private readonly transportMode: TransportMode;
  private readonly authToken?: string;
  private readonly debounceMs: number;
  private readonly reconnectDelayMs: number;
  private readonly maxUndoDepth: number;
  private readonly adapter?: StateBusTransportAdapter;
  private readonly createWebSocket?: (url: string) => WebSocketLike;
  private readonly createEventSource?: (url: string) => EventSourceLike;
  private readonly fetchImpl?: typeof fetch;

  private workspaces = new Map<string, WorkspaceState>();
  private undoStacks = new Map<string, DataModel[]>();
  private redoStacks = new Map<string, DataModel[]>();
  private conflicts = new Map<string, VersionConflictEvent>();
  private pendingFlushes = new Map<string, PendingFlush>();

  private stateListeners = new Set<(workspaces: WorkspaceState[]) => void>();
  private connectionListeners = new Set<(status: ConnectionStatus) => void>();
  private conflictListeners = new Set<(conflict: VersionConflictEvent) => void>();

  private connectionStatus: ConnectionStatus = 'disconnected';
  private activeSocket: WebSocketLike | null = null;
  private activeEventSource: EventSourceLike | null = null;
  private connectedWorkspaceId: string | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private reconnectAttempts = 0;
  private manuallyClosed = false;

  constructor(options: StateBusClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '').replace(/\/$/, '');
    this.transportMode = options.transportMode ?? 'local';
    this.authToken = options.authToken;
    this.debounceMs = options.debounceMs ?? 150;
    this.reconnectDelayMs = options.reconnectDelayMs ?? 300;
    this.maxUndoDepth = options.maxUndoDepth ?? 20;
    this.adapter = options.adapter;
    this.createWebSocket = options.createWebSocket;
    this.createEventSource = options.createEventSource;
    this.fetchImpl = options.fetchImpl ?? (typeof fetch !== 'undefined' ? fetch.bind(globalThis) : undefined);
  }

  seedWorkspaces(list: WorkspaceState[]): void {
    for (const ws of list) {
      assertNoRawBase64Media(ws.draftState);
      assertNoRawBase64Media(ws.baseSnapshot);
      this.workspaces.set(ws.workspaceId, deepClone(ws));
    }
    this.ensureSingleActiveTab();
    this.emitState();
  }

  openWorkspace(ws: WorkspaceState): WorkspaceState {
    assertNoRawBase64Media(ws.draftState);
    assertNoRawBase64Media(ws.baseSnapshot);
    const cloned = deepClone(ws);
    if (cloned.isActive) {
      for (const existing of this.workspaces.values()) {
        existing.isActive = false;
      }
    }
    this.workspaces.set(cloned.workspaceId, cloned);
    this.ensureSingleActiveTab();
    this.emitState();
    return deepClone(this.workspaces.get(cloned.workspaceId)!);
  }

  getWorkspaces(): WorkspaceState[] {
    return Array.from(this.workspaces.values()).map((ws) => deepClone(ws));
  }

  getWorkspace(workspaceId: string): WorkspaceState | undefined {
    const found = this.workspaces.get(workspaceId);
    return found ? deepClone(found) : undefined;
  }

  getActiveWorkspace(): WorkspaceState | undefined {
    for (const ws of this.workspaces.values()) {
      if (ws.isActive) return deepClone(ws);
    }
    const first = this.workspaces.values().next().value;
    return first ? deepClone(first) : undefined;
  }

  getConnectionStatus(): ConnectionStatus {
    return this.connectionStatus;
  }

  getConflict(workspaceId: string): VersionConflictEvent | undefined {
    return this.conflicts.get(workspaceId);
  }

  getUndoRedoCounts(workspaceId: string): { undoCount: number; redoCount: number } {
    return {
      undoCount: this.undoStacks.get(workspaceId)?.length ?? 0,
      redoCount: this.redoStacks.get(workspaceId)?.length ?? 0,
    };
  }

  onStateChange(listener: (workspaces: WorkspaceState[]) => void): () => void {
    this.stateListeners.add(listener);
    return () => {
      this.stateListeners.delete(listener);
    };
  }

  onConnectionChange(listener: (status: ConnectionStatus) => void): () => void {
    this.connectionListeners.add(listener);
    return () => {
      this.connectionListeners.delete(listener);
    };
  }

  onConflict(listener: (conflict: VersionConflictEvent) => void): () => void {
    this.conflictListeners.add(listener);
    return () => {
      this.conflictListeners.delete(listener);
    };
  }

  /**
   * Multi-tab focus switching enforcing strictly ONE active workspace (`isActive = true`).
   */
  async setActiveTab(workspaceId: string): Promise<WorkspaceState> {
    const target = this.workspaces.get(workspaceId);
    if (!target) {
      throw new Error(`Workspace "${workspaceId}" not found`);
    }

    for (const ws of this.workspaces.values()) {
      ws.isActive = ws.workspaceId === workspaceId;
    }
    this.emitState();

    if (this.adapter?.setActive) {
      await this.adapter.setActive(target.conversationId, workspaceId);
    } else if (this.transportMode !== 'local' && this.baseUrl && this.fetchImpl) {
      await this.fetchImpl(`${this.baseUrl}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/activate`, {
        method: 'POST',
        headers: this.buildHeaders(),
        body: JSON.stringify({ conversationId: target.conversationId }),
      });
    }

    return deepClone(target);
  }

  /**
   * Connect to Workspace State Bus via WebSocket or SSE using `lastVersion` for reconnect catch-up.
   */
  connect(workspaceId: string): void {
    this.manuallyClosed = false;
    this.connectedWorkspaceId = workspaceId;
    this.disconnectTransportOnly();

    if (this.transportMode === 'local') {
      this.setConnectionStatus('connected');
      return;
    }

    const currentVersion = this.workspaces.get(workspaceId)?.version ?? 0;
    const tokenQuery = this.authToken ? `&token=${encodeURIComponent(this.authToken)}` : '';
    this.setConnectionStatus(this.reconnectAttempts > 0 ? 'reconnecting' : 'connecting');

    if (this.transportMode === 'ws') {
      const wsBase = this.baseUrl.replace(/^http:/i, 'ws:').replace(/^https:/i, 'wss:');
      const url = `${wsBase}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/ws?lastVersion=${currentVersion}${tokenQuery}`;
      const socket = this.createWebSocket
        ? this.createWebSocket(url)
        : (new WebSocket(url) as unknown as WebSocketLike);
      this.activeSocket = socket;

      socket.onopen = () => {
        this.reconnectAttempts = 0;
        this.setConnectionStatus('connected');
      };

      socket.onmessage = (ev) => {
        this.handleIncomingMessage(ev.data);
      };

      socket.onerror = () => {
        // Reconnect is driven by onclose to avoid duplicate timers.
      };

      socket.onclose = () => {
        if (!this.manuallyClosed) {
          this.scheduleReconnect();
        }
      };
      return;
    }

    if (this.transportMode === 'sse') {
      const url = `${this.baseUrl}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/events?lastVersion=${currentVersion}${tokenQuery}`;
      const es = this.createEventSource
        ? this.createEventSource(url)
        : (new EventSource(url) as unknown as EventSourceLike);
      this.activeEventSource = es;

      es.onopen = () => {
        this.reconnectAttempts = 0;
        this.setConnectionStatus('connected');
      };

      es.onmessage = (ev) => {
        this.handleIncomingMessage(ev.data);
      };

      es.onerror = () => {
        if (!this.manuallyClosed) {
          es.close();
          this.scheduleReconnect();
        }
      };
    }
  }

  disconnect(): void {
    this.manuallyClosed = true;
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.disconnectTransportOnly();
    this.setConnectionStatus('disconnected');
  }

  /**
   * Apply a domain AtomicAction optimistically to local state and flush to server with debounce.
   * Rejects inline Base64 media blobs synchronously before mutating local state.
   */
  applyAction(
    workspaceId: string,
    action: Omit<AtomicAction, 'baseVersion'> & { baseVersion?: number },
    options?: { immediate?: boolean },
  ): Promise<WorkspaceState> {
    assertNoRawBase64Media(action.payload);

    const ws = this.workspaces.get(workspaceId);
    if (!ws) {
      return Promise.reject(new Error(`Workspace "${workspaceId}" not found`));
    }
    if (ws.surface.readOnly) {
      return Promise.reject(new Error(`Workspace "${workspaceId}" is frozen read-only`));
    }

    // Push snapshot to undo stack (capped at maxUndoDepth)
    const undoStack = this.undoStacks.get(workspaceId) ?? [];
    undoStack.push(deepClone(ws.draftState));
    if (undoStack.length > this.maxUndoDepth) {
      undoStack.shift();
    }
    this.undoStacks.set(workspaceId, undoStack);
    this.redoStacks.set(workspaceId, []);

    const expectedBaseVersion = action.baseVersion ?? ws.version;
    const fullAction: AtomicAction = {
      ...action,
      baseVersion: expectedBaseVersion,
      clientRequestId: action.clientRequestId ?? `req-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
    };

    // Optimistic local state update
    ws.draftState = applyAtomicActionToDraft(ws.draftState, fullAction);
    ws.updatedAt = new Date().toISOString();
    this.emitState();

    // Local-only mode increments version directly without remote network hop
    if (this.transportMode === 'local' && !this.adapter) {
      ws.version += 1;
      this.emitState();
      return Promise.resolve(deepClone(ws));
    }

    return new Promise<WorkspaceState>((resolve, reject) => {
      const existing = this.pendingFlushes.get(workspaceId);
      if (existing?.timer) {
        clearTimeout(existing.timer);
      }

      const resolvers = existing ? [...existing.resolvers, { resolve, reject }] : [{ resolve, reject }];
      const flushNow = () => {
        const entry = this.pendingFlushes.get(workspaceId);
        this.pendingFlushes.delete(workspaceId);
        if (!entry) return;
        this.flushActionToServer(workspaceId, entry.action)
          .then((updated) => {
            for (const r of entry.resolvers) r.resolve(updated);
          })
          .catch((err) => {
            for (const r of entry.resolvers) r.reject(err);
          });
      };

      const delay = options?.immediate ? 0 : this.debounceMs;
      if (delay <= 0) {
        this.pendingFlushes.set(workspaceId, { timer: null, action: fullAction, resolvers });
        flushNow();
      } else {
        const timer = setTimeout(flushNow, delay);
        this.pendingFlushes.set(workspaceId, { timer, action: fullAction, resolvers });
      }
    });
  }

  undo(workspaceId: string): WorkspaceState | undefined {
    const ws = this.workspaces.get(workspaceId);
    const undoStack = this.undoStacks.get(workspaceId);
    if (!ws || !undoStack || undoStack.length === 0) return ws ? deepClone(ws) : undefined;

    const redoStack = this.redoStacks.get(workspaceId) ?? [];
    redoStack.push(deepClone(ws.draftState));
    this.redoStacks.set(workspaceId, redoStack);

    ws.draftState = undoStack.pop()!;
    ws.version += 1;
    ws.updatedAt = new Date().toISOString();
    this.emitState();
    return deepClone(ws);
  }

  redo(workspaceId: string): WorkspaceState | undefined {
    const ws = this.workspaces.get(workspaceId);
    const redoStack = this.redoStacks.get(workspaceId);
    if (!ws || !redoStack || redoStack.length === 0) return ws ? deepClone(ws) : undefined;

    const undoStack = this.undoStacks.get(workspaceId) ?? [];
    undoStack.push(deepClone(ws.draftState));
    this.undoStacks.set(workspaceId, undoStack);

    ws.draftState = redoStack.pop()!;
    ws.version += 1;
    ws.updatedAt = new Date().toISOString();
    this.emitState();
    return deepClone(ws);
  }

  /**
   * Resolve a 409 version conflict either by accepting server state or rebasing local draft onto server version.
   */
  resolveConflict(workspaceId: string, strategy: 'accept_server' | 'rebase_local'): WorkspaceState {
    const conflict = this.conflicts.get(workspaceId);
    const ws = this.workspaces.get(workspaceId);
    if (!conflict || !ws) {
      throw new Error(`No active conflict for workspace "${workspaceId}"`);
    }

    if (strategy === 'accept_server') {
      ws.draftState = deepClone(conflict.serverDraftState);
      if (conflict.serverBaseSnapshot) {
        ws.baseSnapshot = deepClone(conflict.serverBaseSnapshot);
      }
      ws.version = conflict.serverVersion;
      ws.status = 'draft';
    } else {
      // Keep local draft fields while fast-forwarding base version to serverVersion for next submit.
      ws.draftState = {
        ...deepClone(conflict.serverDraftState),
        ...deepClone(conflict.localDraftState),
      };
      ws.version = conflict.serverVersion;
      ws.status = 'draft';
    }

    this.conflicts.delete(workspaceId);
    ws.updatedAt = new Date().toISOString();
    this.emitState();
    return deepClone(ws);
  }

  /**
   * Produces a frozen, network-isolated SDK object safe to inject into CustomWidgetSlot.
   */
  createRestrictedWidgetSDK(workspaceId: string, readOnlyOverride?: boolean): RestrictedWidgetSDK {
    const getCurrent = () => {
      const ws = this.workspaces.get(workspaceId);
      if (!ws) throw new Error(`Workspace "${workspaceId}" not found`);
      return ws;
    };

    const initial = getCurrent();
    const sdk: RestrictedWidgetSDK = {
      workspaceId: initial.workspaceId,
      namespace: initial.namespace,
      readOnly: Boolean(readOnlyOverride ?? initial.surface.readOnly),
      getSnapshot: () => {
        const ws = getCurrent();
        return {
          version: ws.version,
          baseSnapshot: deepClone(ws.baseSnapshot),
          draftState: deepClone(ws.draftState),
        };
      },
      dispatchAtomicAction: async (action) => {
        const ws = getCurrent();
        if (readOnlyOverride || ws.surface.readOnly) {
          throw new Error('Cannot dispatch actions in read-only mode');
        }
        assertNoRawBase64Media(action.payload);
        await this.applyAction(workspaceId, action, { immediate: true });
      },
      subscribe: (listener) => {
        return this.onStateChange(() => {
          const ws = this.workspaces.get(workspaceId);
          if (ws) {
            listener({ version: ws.version, draftState: deepClone(ws.draftState) });
          }
        });
      },
    };

    return Object.freeze(sdk);
  }

  private async flushActionToServer(workspaceId: string, action: AtomicAction): Promise<WorkspaceState> {
    const ws = this.workspaces.get(workspaceId);
    if (!ws) {
      throw new Error(`Workspace "${workspaceId}" not found`);
    }

    let response: StateBusResponse;
    if (this.adapter) {
      response = await this.adapter.sendAction(workspaceId, action, this.buildHeaders());
    } else {
      if (!this.fetchImpl) {
        throw new Error('No fetch implementation configured for StateBusClient');
      }
      const res = await this.fetchImpl(
        `${this.baseUrl}/api/v1/workspaces/${encodeURIComponent(workspaceId)}/actions`,
        {
          method: 'POST',
          headers: this.buildHeaders(),
          body: JSON.stringify(action),
        },
      );
      const data = (await res.json()) as Partial<StateBusResponse>;
      response = {
        status: res.status,
        version: data.version ?? ws.version,
        draftState: data.draftState ?? ws.draftState,
        baseSnapshot: data.baseSnapshot,
        message: data.message,
      };
    }

    if (response.status === 409) {
      const conflict: VersionConflictEvent = {
        workspaceId,
        localVersion: action.baseVersion ?? ws.version,
        serverVersion: response.version,
        localDraftState: deepClone(ws.draftState),
        serverDraftState: deepClone(response.draftState),
        serverBaseSnapshot: response.baseSnapshot ? deepClone(response.baseSnapshot) : undefined,
        message:
          response.message ??
          `Version conflict: local v${action.baseVersion ?? ws.version} is behind server v${response.version}`,
      };
      ws.status = 'conflict';
      this.conflicts.set(workspaceId, conflict);
      this.emitConflict(conflict);
      this.emitState();
      return deepClone(ws);
    }

    if (response.status >= 400) {
      throw new Error(response.message ?? `StateBus action failed with HTTP ${response.status}`);
    }

    assertNoRawBase64Media(response.draftState);
    ws.version = response.version;
    ws.draftState = deepClone(response.draftState);
    if (response.baseSnapshot) {
      ws.baseSnapshot = deepClone(response.baseSnapshot);
    }
    ws.status = ws.status === 'conflict' ? 'draft' : ws.status;
    ws.updatedAt = new Date().toISOString();
    this.emitState();
    return deepClone(ws);
  }

  private handleIncomingMessage(raw: string): void {
    let event: StateBusServerEvent;
    try {
      event = JSON.parse(raw) as StateBusServerEvent;
    } catch {
      return;
    }

    const ws = this.workspaces.get(event.workspaceId);
    if (!ws) return;

    if (event.type === 'snapshot' || event.type === 'state_updated') {
      if (event.draftState) {
        assertNoRawBase64Media(event.draftState);
      }
      if (typeof event.version === 'number' && event.version >= ws.version) {
        ws.version = event.version;
        if (event.draftState) ws.draftState = deepClone(event.draftState);
        if (event.baseSnapshot) ws.baseSnapshot = deepClone(event.baseSnapshot);
        if (ws.status === 'conflict') {
          ws.status = 'draft';
          this.conflicts.delete(ws.workspaceId);
        }
        ws.updatedAt = new Date().toISOString();
        this.emitState();
      }
    } else if (event.type === 'tab_activated') {
      for (const item of this.workspaces.values()) {
        item.isActive = item.workspaceId === event.workspaceId;
      }
      this.emitState();
    } else if (event.type === 'conflict' && event.draftState) {
      const conflict: VersionConflictEvent = {
        workspaceId: event.workspaceId,
        localVersion: ws.version,
        serverVersion: event.version ?? ws.version + 1,
        localDraftState: deepClone(ws.draftState),
        serverDraftState: deepClone(event.draftState),
        serverBaseSnapshot: event.baseSnapshot ? deepClone(event.baseSnapshot) : undefined,
        message: event.message ?? 'Workspace updated remotely (409 conflict)',
      };
      ws.status = 'conflict';
      this.conflicts.set(event.workspaceId, conflict);
      this.emitConflict(conflict);
      this.emitState();
    }
  }

  private scheduleReconnect(): void {
    if (!this.connectedWorkspaceId) return;
    this.setConnectionStatus('reconnecting');
    const delay = this.reconnectDelayMs * Math.min(2 ** this.reconnectAttempts, 8);
    this.reconnectAttempts += 1;
    this.reconnectTimer = setTimeout(() => {
      if (!this.manuallyClosed && this.connectedWorkspaceId) {
        this.connect(this.connectedWorkspaceId);
      }
    }, delay);
  }

  private disconnectTransportOnly(): void {
    if (this.activeSocket) {
      this.activeSocket.onclose = null;
      this.activeSocket.close();
      this.activeSocket = null;
    }
    if (this.activeEventSource) {
      this.activeEventSource.onerror = null;
      this.activeEventSource.close();
      this.activeEventSource = null;
    }
  }

  private ensureSingleActiveTab(): void {
    let seenActive = false;
    for (const ws of this.workspaces.values()) {
      if (ws.isActive) {
        if (!seenActive) {
          seenActive = true;
        } else {
          ws.isActive = false;
        }
      }
    }
    if (!seenActive && this.workspaces.size > 0) {
      const first = this.workspaces.values().next().value;
      if (first) first.isActive = true;
    }
  }

  private buildHeaders(): Record<string, string> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
    };
    if (this.authToken) {
      headers.Authorization = `Bearer ${this.authToken}`;
    }
    return headers;
  }

  private setConnectionStatus(status: ConnectionStatus): void {
    this.connectionStatus = status;
    for (const listener of this.connectionListeners) {
      listener(status);
    }
  }

  private emitState(): void {
    const snapshot = this.getWorkspaces();
    for (const listener of this.stateListeners) {
      listener(snapshot);
    }
  }

  private emitConflict(conflict: VersionConflictEvent): void {
    for (const listener of this.conflictListeners) {
      listener(conflict);
    }
  }
}
