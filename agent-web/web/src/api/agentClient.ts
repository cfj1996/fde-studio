import { assertNoRawBase64Media } from './base64Guard';
import { createInitialDemoSnapshot, evaluateWorkspaceGuardrails } from '../data/demoData';
import type {
  AssetMode,
  AssetRef,
  AssistantMessage,
  AtomicAction,
  AutomationJob,
  AutomationRunRecord,
  AutomationScopeCap,
  CrossWorkspaceRef,
  CreateAutomationInput,
  IMChannelBot,
  IMChannelType,
  IMConnectionStatus,
  IMTestExchange,
  InboxBriefing,
  PendingApprovalCard,
  StreamEvent,
  ThreadScopeKind,
  WorkbenchSnapshot,
  WorkspaceTab,
} from '../types/workbench';

export const ALLOWED_IM_WS_CHANNELS: readonly IMChannelType[] = [
  'wecom_ws',
  'dingtalk_stream',
  'feishu_ws',
] as const;

export class AutomationScopeViolationError extends Error {
  readonly code = 'ERR_AUTOMATION_WRITE_FORBIDDEN' as const;

  constructor(scope: string) {
    super(`云端定时任务仅限只读（read）或生成草稿（stage），严禁配置写库/审批权限（收到: ${scope}）`);
    this.name = 'AutomationScopeViolationError';
  }
}

export class UnsupportedImChannelError extends Error {
  readonly code = 'ERR_WEBHOOK_BOT_FORBIDDEN' as const;

  constructor(channel: string) {
    super(
      `仅允许国内 IM 双向 WebSocket 长连接机器人（wecom_ws / dingtalk_stream / feishu_ws），禁止接入单向 Webhook 通知机器人（收到: ${channel}）`,
    );
    this.name = 'UnsupportedImChannelError';
  }
}

export interface SendMessageRequest {
  scopeKind: ThreadScopeKind;
  workspaceId?: string;
  content: string;
  assetRefs?: AssetRef[];
  crossWorkspaceRefs?: CrossWorkspaceRef[];
}

export interface SendMessageResponse {
  runId: string;
  userMessage: AssistantMessage;
  events: StreamEvent[];
}

export interface StreamCallbacks {
  onEvent: (event: StreamEvent) => void;
  onStatusChange?: (status: 'streaming' | 'reconnecting' | 'caught_up' | 'error') => void;
  onComplete?: (lastEventId: string) => void;
}

export interface StreamRunOptions {
  lastEventId?: string;
  /** Optional simulated drop after receiving N events so UI/tests can verify Last-Event-ID catch-up. */
  dropAfterCount?: number;
  /** Interval in ms between demo stream events (0 for instant in unit tests). */
  eventDelayMs?: number;
  /** Maximum automatic reconnect attempts if a live SSE stream ends/errors before `done` (default 3). */
  maxReconnectAttempts?: number;
  /** Delay in ms before reconnecting a dropped live SSE stream (default 100ms). */
  reconnectDelayMs?: number;
  signal?: AbortSignal;
}

export interface SseFrame {
  id?: string;
  event?: string;
  data: string;
}

/**
 * Parses a standard text/event-stream payload into SSE frames preserving `id` (`Last-Event-ID`).
 */
export function parseSseFrames(raw: string): SseFrame[] {
  const blocks = raw.replace(/\r\n/g, '\n').split('\n\n');
  const frames: SseFrame[] = [];
  for (const block of blocks) {
    const trimmed = block.trim();
    if (!trimmed) continue;
    let id: string | undefined;
    let event: string | undefined;
    const dataLines: string[] = [];
    for (const line of trimmed.split('\n')) {
      if (line.startsWith(':')) continue;
      if (line.startsWith('id:')) {
        id = line.slice(3).trim();
      } else if (line.startsWith('event:')) {
        event = line.slice(6).trim();
      } else if (line.startsWith('data:')) {
        dataLines.push(line.slice(5).trimStart());
      }
    }
    if (dataLines.length > 0) {
      frames.push({ id, event, data: dataLines.join('\n') });
    }
  }
  return frames;
}

export interface AgentClientOptions {
  baseUrl?: string;
  mode?: 'auto' | 'demo' | 'live';
  fetchImpl?: typeof fetch;
  /** Milliseconds between streamed tokens in demo mode (default 20ms). */
  demoStreamDelayMs?: number;
}

function nowTimeLabel(): string {
  const d = new Date();
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`;
}

function pseudoSha256(seed: string): string {
  let h1 = 0xdeadbeef ^ seed.length;
  let h2 = 0x41c6ce57 ^ seed.length;
  for (let i = 0; i < seed.length; i += 1) {
    const ch = seed.charCodeAt(i);
    h1 = Math.imul(h1 ^ ch, 2654435761);
    h2 = Math.imul(h2 ^ ch, 1597334677);
  }
  const part1 = (h1 >>> 0).toString(16).padStart(8, '0');
  const part2 = (h2 >>> 0).toString(16).padStart(8, '0');
  return `${part1}${part2}${part1}${part2}`;
}

function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  if (ms <= 0) return Promise.resolve();
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, ms);
    const onAbort = () => {
      clearTimeout(timer);
      reject(new DOMException('Aborted', 'AbortError'));
    };
    if (signal) {
      if (signal.aborted) {
        clearTimeout(timer);
        reject(new DOMException('Aborted', 'AbortError'));
        return;
      }
      signal.addEventListener('abort', onAbort, { once: true });
    }
  });
}

export class AgentApiClient {
  private readonly baseUrl: string;
  private readonly mode: 'auto' | 'demo' | 'live';
  private readonly fetchImpl?: typeof fetch;
  private readonly demoStreamDelayMs: number;
  private activeBackendMode: 'live' | 'demo';
  private demoState: WorkbenchSnapshot;
  private runEventStore = new Map<string, StreamEvent[]>();
  private runCounter = 100;

  constructor(options: AgentClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '/api/v1').replace(/\/$/, '');
    this.mode = options.mode ?? 'auto';
    this.fetchImpl = options.fetchImpl ?? (typeof fetch !== 'undefined' ? fetch.bind(globalThis) : undefined);
    this.demoStreamDelayMs = options.demoStreamDelayMs ?? 18;
    this.activeBackendMode = this.mode === 'live' ? 'live' : 'demo';
    this.demoState = createInitialDemoSnapshot();
  }

  getActiveMode(): 'live' | 'demo' {
    return this.activeBackendMode;
  }

  private async tryLiveJson<T>(path: string, init?: RequestInit): Promise<T | null> {
    if (this.mode === 'demo' || !this.fetchImpl) {
      this.activeBackendMode = 'demo';
      return null;
    }
    try {
      const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
        ...init,
        headers: {
          'Content-Type': 'application/json',
          'X-Host-Level': 'L3_WEB',
          ...(init?.headers ?? {}),
        },
      });
      if (!res.ok) {
        if (this.mode === 'live') {
          throw new Error(`HTTP ${res.status}: ${res.statusText}`);
        }
        this.activeBackendMode = 'demo';
        return null;
      }
      this.activeBackendMode = 'live';
      return (await res.json()) as T;
    } catch (err) {
      if (this.mode === 'live') {
        throw err;
      }
      this.activeBackendMode = 'demo';
      return null;
    }
  }

  async getWorkbenchSnapshot(): Promise<WorkbenchSnapshot> {
    const live = await this.tryLiveJson<WorkbenchSnapshot>('/workbench');
    if (live) {
      return live;
    }
    return structuredClone(this.demoState);
  }

  /**
   * Uploads media strictly via R1 Direct-to-OSS or R2 Hub Staging, returning structured AssetRef.
   * Rejects any raw Base64 data URI string passed in metadata or file content.
   */
  async uploadAsset(params: {
    file: File | { name: string; type: string; size: number };
    mode: AssetMode;
    workspaceId: string;
    namespace: string;
    ownerId?: string;
    extraMeta?: Record<string, unknown>;
  }): Promise<AssetRef> {
    assertNoRawBase64Media(params.extraMeta ?? {});
    assertNoRawBase64Media(params.file.name);

    const ownerId = params.ownerId ?? this.demoState.user.userId;
    const safeName = params.file.name.replace(/[^a-zA-Z0-9._-\u4e00-\u9fa5]/g, '_');
    const assetId = `ast-${params.mode === 'r1_direct_oss' ? 'r1' : 'r2'}-${Date.now().toString(36)}`;
    const objectKey =
      params.mode === 'r1_direct_oss'
        ? `staging/${params.namespace}/${params.workspaceId}/${assetId}-${safeName}`
        : `hub-r2/${params.namespace}/${params.workspaceId}/${assetId}-${safeName}`;

    const live = await this.tryLiveJson<AssetRef>('/assets/register', {
      method: 'POST',
      body: JSON.stringify({
        mode: params.mode,
        workspaceId: params.workspaceId,
        namespace: params.namespace,
        fileName: safeName,
        mime: params.file.type || 'application/octet-stream',
        sizeBytes: params.file.size,
      }),
    });
    if (live) {
      return live;
    }

    const ref: AssetRef = {
      assetId,
      mode: params.mode,
      provider: params.mode === 'r1_direct_oss' ? 'aliyun-oss-presigned' : 'hub-r2-staging',
      bucket: params.mode === 'r1_direct_oss' ? 'mall-media-staging' : 'fde-hub-staging',
      objectKey,
      mime: params.file.type || 'image/jpeg',
      sizeBytes: params.file.size || 128400,
      sha256: pseudoSha256(`${objectKey}:${params.file.size}`),
      workspaceId: params.workspaceId,
      namespace: params.namespace,
      ownerId,
      fileName: safeName,
    };

    const ws = this.demoState.workspaces.find((w) => w.workspaceId === params.workspaceId);
    if (ws) {
      ws.assets = [ref, ...ws.assets];
    }
    return ref;
  }

  /**
   * Multimodal preprocessor hook: Voice ASR -> structured text + optional R2 AssetRef (no Base64).
   */
  async preprocessVoiceAsr(sampleText?: string): Promise<{ transcript: string; confidence: number }> {
    const transcript =
      sampleText ??
      '把华东旗舰店临期 2 天以内的鲜奶和吐司按成本价 88% 试算调价，不要破 80% 红线';
    assertNoRawBase64Media(transcript);
    return { transcript, confidence: 0.96 };
  }

  /**
   * Multimodal preprocessor hook: Photo OCR / Barcode upload -> R2 AssetRef + structured OCR extraction.
   */
  async preprocessPhotoOcr(
    file: File | { name: string; type: string; size: number },
    workspaceId = 'global-command',
  ): Promise<{ extractedText: string; barcode: string; assetRef: AssetRef }> {
    const assetRef = await this.uploadAsset({
      file,
      mode: 'r2_hub_staging',
      workspaceId,
      namespace: 'store-replenish',
    });
    return {
      extractedText: `识别条码 6901234560018（鲜活高钙鲜奶 950ml · 批次 2026-12-29 临期），已生成 R2 凭证 ${assetRef.assetId}`,
      barcode: '6901234560018',
      assetRef,
    };
  }

  /**
   * Submits a message to either the rolling global assistant thread or an isolated workspace sub-thread.
   * Strictly blocks any raw Base64 media blobs before sending.
   */
  async sendAssistantMessage(req: SendMessageRequest): Promise<SendMessageResponse> {
    // Spec §6.7: strict client-side Base64 media blob rejection
    assertNoRawBase64Media(req);

    const live = await this.tryLiveJson<SendMessageResponse>('/assistant/messages', {
      method: 'POST',
      body: JSON.stringify(req),
    });
    if (live) {
      if (live.events?.length) {
        this.runEventStore.set(live.runId, live.events);
      }
      return live;
    }

    this.runCounter += 1;
    const runId = `run-${this.runCounter}`;
    const threadId =
      req.scopeKind === 'workspace' && req.workspaceId
        ? `thr-${req.workspaceId}`
        : this.demoState.globalThread.threadId;

    const userMessage: AssistantMessage = {
      id: `msg-u-${Date.now()}-${this.runCounter}`,
      threadId,
      scopeKind: req.scopeKind,
      workspaceId: req.workspaceId,
      role: 'user',
      content: req.content,
      createdAt: nowTimeLabel(),
      assetRefs: req.assetRefs,
      crossRefs: req.crossWorkspaceRefs,
      runId,
    };

    const events = this.buildDemoStreamEvents(runId, req);
    this.runEventStore.set(runId, events);

    return { runId, userMessage, events };
  }

  private buildDemoStreamEvents(runId: string, req: SendMessageRequest): StreamEvent[] {
    const ts = new Date().toISOString();
    const events: StreamEvent[] = [];
    let seq = 1;

    if (req.scopeKind === 'workspace' && req.workspaceId) {
      const ws = this.demoState.workspaces.find((w) => w.workspaceId === req.workspaceId);
      const refSummary =
        req.crossWorkspaceRefs && req.crossWorkspaceRefs.length > 0
          ? `已仅注入跨工作区精简摘要（${req.crossWorkspaceRefs.map((r) => `@${r.title}`).join('、')}，未读取其历史对话）。`
          : '';

      events.push({
        id: String(seq++),
        runId,
        type: 'tool_call',
        toolCall: {
          name: `${ws?.namespace ?? 'workspace'}.evaluate_cel_and_stage`,
          scope: 'stage',
          status: 'done',
        },
        timestamp: ts,
      });

      const chunks = [
        `[${req.workspaceId} 隔离上下文] `,
        refSummary,
        `已针对「${ws?.title ?? req.workspaceId}」解析指令「${req.content.slice(0, 32)}」。`,
        `所有价格与补货建议均已通过 CEL 80% 成本底线校验（Token 封顶 read/stage，绝不绕过真人审批）。`,
        `您可以在左侧工作区直接点击单元格微调，确认 Diff 后一键提交审批。`,
      ].filter(Boolean);

      for (const delta of chunks) {
        events.push({
          id: String(seq++),
          runId,
          type: 'token',
          delta,
          timestamp: ts,
        });
      }
    } else {
      events.push({
        id: String(seq++),
        runId,
        type: 'tool_call',
        toolCall: {
          name: 'hub.discover_domain(global_triage)',
          scope: 'read',
          status: 'done',
        },
        timestamp: ts,
      });

      const chunks = [
        '收到指令，已通过 Enterprise Hub（read/stage 封顶）完成跨域检索：',
        `针对「${req.content.slice(0, 36)}」，当前检测到 2 份进行中草稿与 2 笔待审批单据。`,
        '建议直接点击下方「华东旗舰店·效期调价与补货草稿」卡片进入 70/30 协同工作区完成核验与提交。',
      ];
      for (const delta of chunks) {
        events.push({
          id: String(seq++),
          runId,
          type: 'token',
          delta,
          timestamp: ts,
        });
      }
    }

    events.push({
      id: String(seq++),
      runId,
      type: 'done',
      timestamp: ts,
    });

    return events;
  }

  /**
   * Streams assistant run events with full `Last-Event-ID` reconnect catch-up support.
   * - In live mode: fetches `/api/v1/assistant/runs/{runId}/stream` with `Last-Event-ID` header.
   * - In demo mode (or fallback): replays all buffered events strictly after `lastEventId`.
   * - When `dropAfterCount` is provided, simulates a mid-stream network drop/page refresh and
   *   automatically reconnects with `Last-Event-ID` so ZERO tokens are lost or duplicated!
   */
  async streamAssistantRun(
    runId: string,
    callbacks: StreamCallbacks,
    options: StreamRunOptions = {},
  ): Promise<{ lastEventId: string; reconnected: boolean; receivedCount: number }> {
    let cursorId = options.lastEventId ?? '0';
    let receivedCount = 0;
    let reconnected = false;
    const delayMs = options.eventDelayMs ?? this.demoStreamDelayMs;

    // Live SSE over fetch streaming when backend is in live mode
    if (this.activeBackendMode === 'live' && this.fetchImpl) {
      const maxReconnectAttempts = options.maxReconnectAttempts ?? 3;
      const reconnectDelayMs = options.reconnectDelayMs ?? 100;
      let sawDone = false;
      let attempt = 0;

      const processRawBlock = (rawBlock: string): void => {
        const frames = parseSseFrames(rawBlock);
        for (const frame of frames) {
          const parsed = JSON.parse(frame.data) as StreamEvent;
          const evId = frame.id ?? parsed.id;
          if (Number(evId) <= Number(cursorId)) {
            continue;
          }
          const ev: StreamEvent = { ...parsed, id: evId };
          cursorId = evId;
          receivedCount += 1;
          if (ev.type === 'done') {
            sawDone = true;
          }
          callbacks.onEvent(ev);
        }
      };

      while (!sawDone) {
        if (options.signal?.aborted) {
          throw new DOMException('Aborted', 'AbortError');
        }

        const isReconnectAttempt = attempt > 0 || (Boolean(options.lastEventId) && options.lastEventId !== '0');
        if (isReconnectAttempt) {
          reconnected = true;
        }
        callbacks.onStatusChange?.(isReconnectAttempt ? 'reconnecting' : 'streaming');

        const headers: Record<string, string> = {
          Accept: 'text/event-stream',
          'X-Host-Level': 'L3_WEB',
        };
        if (cursorId && cursorId !== '0') {
          headers['Last-Event-ID'] = cursorId;
        }

        const url = `${this.baseUrl}/assistant/runs/${encodeURIComponent(runId)}/stream${
          cursorId && cursorId !== '0' ? `?last_event_id=${encodeURIComponent(cursorId)}` : ''
        }`;

        let attemptErr: unknown = null;
        try {
          const res = await this.fetchImpl(url, { headers, signal: options.signal });
          if (!res.ok) {
            throw new Error(`SSE stream failed with HTTP ${res.status}`);
          }

          if (res.body && typeof res.body.getReader === 'function') {
            const reader = res.body.getReader();
            const decoder = new TextDecoder('utf-8');
            let buffer = '';
            let emittedCaughtUp = false;

            try {
              while (true) {
                const { done, value } = await reader.read();
                if (done) {
                  buffer += decoder.decode();
                  break;
                }
                buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n');

                let boundaryIdx = buffer.indexOf('\n\n');
                while (boundaryIdx !== -1) {
                  const frameBlock = buffer.slice(0, boundaryIdx);
                  buffer = buffer.slice(boundaryIdx + 2);
                  if (frameBlock.trim()) {
                    if (isReconnectAttempt && !emittedCaughtUp) {
                      emittedCaughtUp = true;
                      callbacks.onStatusChange?.('caught_up');
                    }
                    processRawBlock(frameBlock);
                  }
                  boundaryIdx = buffer.indexOf('\n\n');
                }
              }

              if (buffer.trim()) {
                if (isReconnectAttempt && !emittedCaughtUp) {
                  emittedCaughtUp = true;
                  callbacks.onStatusChange?.('caught_up');
                }
                processRawBlock(buffer);
              }
            } finally {
              reader.releaseLock();
            }
          } else {
            // Fallback for simple test mocks where Response.body is null
            const text = await res.text();
            if (isReconnectAttempt) {
              callbacks.onStatusChange?.('caught_up');
            }
            processRawBlock(text);
          }
        } catch (err) {
          if (err instanceof DOMException && err.name === 'AbortError') {
            throw err;
          }
          if (options.signal?.aborted) {
            throw err;
          }
          attemptErr = err;
        }

        if (sawDone) {
          break;
        }

        if (attempt >= maxReconnectAttempts) {
          callbacks.onStatusChange?.('error');
          if (attemptErr) {
            throw attemptErr;
          }
          throw new Error(
            `SSE stream ended prematurely before done after ${maxReconnectAttempts} reconnect attempts (lastEventId=${cursorId})`,
          );
        }

        attempt += 1;
        reconnected = true;
        callbacks.onStatusChange?.('reconnecting');
        await sleep(reconnectDelayMs, options.signal);
      }

      if (reconnected) {
        callbacks.onStatusChange?.('caught_up');
      }
      callbacks.onComplete?.(cursorId);
      return { lastEventId: cursorId, reconnected, receivedCount };
    }

    // Deterministic demo/mock reconnectable SSE buffer
    const allEvents = this.runEventStore.get(runId) ?? [];
    callbacks.onStatusChange?.(cursorId !== '0' ? 'reconnecting' : 'streaming');

    let emittedBeforeDrop = 0;
    let didDrop = false;

    for (const ev of allEvents) {
      if (Number(ev.id) <= Number(cursorId)) {
        continue;
      }

      if (
        options.dropAfterCount !== undefined &&
        !didDrop &&
        emittedBeforeDrop >= options.dropAfterCount
      ) {
        // Simulate mid-stream connection drop / browser refresh, then reconnect with Last-Event-ID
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

  /**
   * Registers an explicit sequence of events for a runId (useful for deterministic reconnect testing).
   */
  seedRunEventsForTest(runId: string, events: StreamEvent[]): void {
    this.runEventStore.set(runId, events);
  }

  async applyWorkspaceEdit(workspaceId: string, action: AtomicAction): Promise<WorkspaceTab> {
    assertNoRawBase64Media(action);

    const live = await this.tryLiveJson<WorkspaceTab>(
      `/workspaces/${encodeURIComponent(workspaceId)}/actions`,
      {
        method: 'POST',
        body: JSON.stringify(action),
      },
    );
    if (live) {
      return live;
    }

    const ws = this.demoState.workspaces.find((w) => w.workspaceId === workspaceId);
    if (!ws) {
      throw new Error(`Workspace not found: ${workspaceId}`);
    }

    if (action.type === 'update_sku_cell' && action.targetId) {
      ws.items = ws.items.map((item) => {
        if (item.skuId !== action.targetId) return item;
        return {
          ...item,
          salePrice:
            typeof action.payload.salePrice === 'number' ? action.payload.salePrice : item.salePrice,
          suggestedQty:
            typeof action.payload.suggestedQty === 'number'
              ? action.payload.suggestedQty
              : item.suggestedQty,
        };
      });
    } else if (action.type === 'reset_draft') {
      ws.items = ws.items.map((item) => ({
        ...item,
        salePrice: item.originalSalePrice,
        suggestedQty: item.originalSuggestedQty,
      }));
    } else if (action.type === 'attach_asset' && action.targetId && action.payload.assetRef) {
      const ref = action.payload.assetRef as AssetRef;
      ws.items = ws.items.map((item) =>
        item.skuId === action.targetId ? { ...item, imageAssetRef: ref } : item,
      );
    }

    ws.version += 1;
    ws.updatedAt = `2026-12-27 ${nowTimeLabel().slice(0, 5)}`;
    ws.guardrails = evaluateWorkspaceGuardrails(ws.items);
    return structuredClone(ws);
  }

  async stageWorkspaceForApproval(workspaceId: string): Promise<{
    workspace: WorkspaceTab;
    approval: PendingApprovalCard;
  }> {
    const live = await this.tryLiveJson<{ workspace: WorkspaceTab; approval: PendingApprovalCard }>(
      `/workspaces/${encodeURIComponent(workspaceId)}/stage`,
      { method: 'POST' },
    );
    if (live) {
      return live;
    }

    const ws = this.demoState.workspaces.find((w) => w.workspaceId === workspaceId);
    if (!ws) {
      throw new Error(`Workspace not found: ${workspaceId}`);
    }
    const hardFailed = ws.guardrails.some((g) => g.severity === 'hard_block' && !g.passed);
    if (hardFailed) {
      throw new Error('CEL 业务硬护栏未通过，已阻断提交审批');
    }

    ws.status = 'pending_approval';
    ws.version += 1;

    const approval: PendingApprovalCard = {
      changeId: `chg-${Date.now().toString(36)}`,
      workspaceId: ws.workspaceId,
      title: `${ws.title}（v${ws.version} 提审）`,
      namespace: ws.namespace,
      packVersion: ws.packVersion,
      requester: `${this.demoState.user.displayName}（${this.demoState.user.roleLabel}）`,
      approverRoute: ws.approverRoute,
      summary: `已冻结草稿快照，包含 ${ws.items.length} 个 SKU 明细，等待真人独立审批落库`,
      diffCount: ws.items.filter(
        (i) => i.salePrice !== i.originalSalePrice || i.suggestedQty !== i.originalSuggestedQty,
      ).length,
      guardrailPassed: true,
      createdAt: '刚刚',
      status: 'pending',
    };
    this.demoState.pendingApprovals = [approval, ...this.demoState.pendingApprovals];

    return { workspace: structuredClone(ws), approval };
  }

  async decideApproval(
    changeId: string,
    decision: 'approved' | 'rejected',
  ): Promise<PendingApprovalCard> {
    const endpoint = decision === 'approved' ? 'confirm' : 'reject';
    const live = await this.tryLiveJson<PendingApprovalCard>(
      `/approvals/${encodeURIComponent(changeId)}/${endpoint}`,
      { method: 'POST' },
    );
    if (live) {
      return live;
    }

    const found = this.demoState.pendingApprovals.find((a) => a.changeId === changeId);
    if (!found) {
      throw new Error(`Approval not found: ${changeId}`);
    }
    found.status = decision;
    return structuredClone(found);
  }

  async createAutomation(input: CreateAutomationInput): Promise<AutomationJob> {
    assertNoRawBase64Media(input);
    const scope = input.capabilityScope as string;
    if (scope !== 'read' && scope !== 'stage') {
      throw new AutomationScopeViolationError(scope);
    }
    if (input.notifyImChannel && !ALLOWED_IM_WS_CHANNELS.includes(input.notifyImChannel)) {
      throw new UnsupportedImChannelError(input.notifyImChannel);
    }

    const live = await this.tryLiveJson<AutomationJob>('/automations', {
      method: 'POST',
      body: JSON.stringify(input),
    });
    if (live) {
      return live;
    }

    const job: AutomationJob = {
      id: `auto-${Date.now().toString(36)}`,
      name: input.name.trim(),
      description: input.description.trim() || '云端服务端定时巡检任务（仅限只读/生成草稿）',
      cronExpression: input.cronExpression.trim(),
      cronHuman: input.cronHuman?.trim() || `Cron (${input.cronExpression.trim()}) · 云端执行`,
      prompt: input.prompt.trim(),
      namespace: input.namespace,
      capabilityScope: input.capabilityScope as AutomationScopeCap,
      status: 'active',
      runsOnServer: true,
      nextRunAt: '按计划下个窗口执行（合盖不中断）',
      notifyImChannel: input.notifyImChannel,
      runs: [],
    };
    this.demoState.automations = [job, ...this.demoState.automations];
    return structuredClone(job);
  }

  async toggleAutomationStatus(
    automationId: string,
    nextStatus: 'active' | 'paused',
  ): Promise<AutomationJob> {
    const live = await this.tryLiveJson<AutomationJob>(
      `/automations/${encodeURIComponent(automationId)}/status`,
      {
        method: 'PATCH',
        body: JSON.stringify({ status: nextStatus }),
      },
    );
    if (live) {
      return live;
    }

    const job = this.demoState.automations.find((a) => a.id === automationId);
    if (!job) {
      throw new Error(`Automation not found: ${automationId}`);
    }
    if (job.status === 'auto_paused_revoked') {
      throw new Error('创建人权限已撤权（pe revoked），请先在原业务系统恢复权限后再启用');
    }
    job.status = nextStatus;
    return structuredClone(job);
  }

  async runAutomationNow(automationId: string): Promise<{
    automation: AutomationJob;
    run: AutomationRunRecord;
    briefing?: InboxBriefing;
  }> {
    const live = await this.tryLiveJson<{
      automation: AutomationJob;
      run: AutomationRunRecord;
      briefing?: InboxBriefing;
    }>(`/automations/${encodeURIComponent(automationId)}/run`, { method: 'POST' });
    if (live) {
      return live;
    }

    const job = this.demoState.automations.find((a) => a.id === automationId);
    if (!job) {
      throw new Error(`Automation not found: ${automationId}`);
    }

    const now = `2026-12-27 ${nowTimeLabel()}`;
    if (job.status === 'auto_paused_revoked') {
      const blockedRun: AutomationRunRecord = {
        runId: `run-${Date.now().toString(36)}`,
        automationId: job.id,
        startedAt: now,
        finishedAt: now,
        status: 'blocked_revoked',
        summary: 'UserActiveChecker 拦截：创建人已撤权（pe revoked），拒绝执行',
      };
      job.runs = [blockedRun, ...job.runs];
      return { automation: structuredClone(job), run: blockedRun };
    }

    const briefingId = `brief-${Date.now().toString(36)}`;
    const draftWsId = job.namespace === 'mall-listing' ? 'ws-mall-002' : 'ws-replenish-001';
    const run: AutomationRunRecord = {
      runId: `run-${Date.now().toString(36)}`,
      automationId: job.id,
      startedAt: now,
      finishedAt: now,
      status: 'findings_triaged',
      summary: `云端手动触发完成（权限封顶 ${job.capabilityScope}，零写库）：发现 2 条需关注项，已写入待办收件箱`,
      inboxItemId: briefingId,
      draftWorkspaceId: job.capabilityScope === 'stage' ? draftWsId : undefined,
    };

    const briefing: InboxBriefing = {
      id: briefingId,
      source: 'automation',
      automationId: job.id,
      title: `${job.name} · 立即巡检简报`,
      summary: run.summary,
      severity: 'warning',
      workspaceId: draftWsId,
      suggestedAction: job.capabilityScope === 'stage' ? '打开生成草稿' : '查看工作区',
      createdAt: '刚刚',
      read: false,
    };

    job.lastRunAt = now.slice(0, 16);
    job.runs = [run, ...job.runs];
    this.demoState.briefings = [briefing, ...this.demoState.briefings];
    return { automation: structuredClone(job), run, briefing };
  }

  async updateImChannel(
    channelType: IMChannelType,
    patch: Partial<
      Pick<
        IMChannelBot,
        | 'streamingReplyEnabled'
        | 'dmBidirectional'
        | 'groupMentionBidirectional'
        | 'appId'
        | 'connectionStatus'
      >
    >,
  ): Promise<IMChannelBot> {
    if (!ALLOWED_IM_WS_CHANNELS.includes(channelType)) {
      throw new UnsupportedImChannelError(channelType);
    }
    assertNoRawBase64Media(patch);

    const live = await this.tryLiveJson<IMChannelBot>(
      `/im/channels/${encodeURIComponent(channelType)}`,
      {
        method: 'PATCH',
        body: JSON.stringify(patch),
      },
    );
    if (live) {
      return live;
    }

    const bot = this.demoState.imChannels.find((c) => c.channelType === channelType);
    if (!bot) {
      throw new UnsupportedImChannelError(channelType);
    }
    Object.assign(bot, patch);
    if (patch.connectionStatus === 'CONNECTED') {
      bot.lastHeartbeatAt = '刚刚';
      bot.heartbeatLatencyMs = Math.max(18, Math.min(48, bot.heartbeatLatencyMs || 29));
    }
    return structuredClone(bot);
  }

  async reconnectImChannel(
    channelType: IMChannelType,
    targetStatus: IMConnectionStatus = 'CONNECTED',
  ): Promise<IMChannelBot> {
    if (!ALLOWED_IM_WS_CHANNELS.includes(channelType)) {
      throw new UnsupportedImChannelError(channelType);
    }
    const bot = this.demoState.imChannels.find((c) => c.channelType === channelType);
    if (!bot) {
      throw new UnsupportedImChannelError(channelType);
    }
    if (targetStatus === 'CONNECTED') {
      bot.reconnectCount += 1;
    }
    return this.updateImChannel(channelType, { connectionStatus: targetStatus });
  }

  async sendImTestMessage(params: {
    channelType: IMChannelType;
    mode: 'dm' | 'group_mention';
    text: string;
  }): Promise<IMTestExchange> {
    if (!ALLOWED_IM_WS_CHANNELS.includes(params.channelType)) {
      throw new UnsupportedImChannelError(params.channelType);
    }
    assertNoRawBase64Media(params);

    const live = await this.tryLiveJson<IMTestExchange>(
      `/im/channels/${encodeURIComponent(params.channelType)}/test`,
      {
        method: 'POST',
        body: JSON.stringify(params),
      },
    );
    if (live) {
      return live;
    }

    const bot = this.demoState.imChannels.find((c) => c.channelType === params.channelType);
    if (!bot) {
      throw new UnsupportedImChannelError(params.channelType);
    }

    const frameByChannel: Record<IMChannelType, string[]> = {
      wecom_ws: [
        `← RECV aibot_msg_callback (chat_type=${params.mode === 'dm' ? 'single' : 'group_at'})`,
        '→ SEND aibot_respond_msg (aibot_subscribe, stream=true, chunk=1/3, finish=false)',
        '→ SEND aibot_respond_msg (stream=true, chunk=3/3, finish=true)',
      ],
      dingtalk_stream: [
        `← RECV CALLBACK /v1.0/im/bot/messages/get (conversationType=${params.mode === 'dm' ? '1:DM' : '2:GROUP_AT'})`,
        '→ SEND ACK (200 OK via WSS ticket frame)',
        '→ SEND STREAM_REPLY (AI Card delta chunk 1..3, finish=true)',
      ],
      feishu_ws: [
        `← RECV Event v2 im.message.receive_v1 (chat_type=${params.mode === 'dm' ? 'p2p' : 'group_mention'})`,
        '→ SEND Event v2 ACK (<150ms, no public webhook)',
        '→ SEND PATCH interactive_card (streaming element delta 1..3, done=true)',
      ],
    };

    const exchange: IMTestExchange = {
      id: `im-test-${Date.now().toString(36)}`,
      channelType: params.channelType,
      mode: params.mode,
      inboundText: params.text,
      outboundReply: `[${bot.displayName} · 双向长连接回复] 已通过 Enterprise Hub MCP（read/stage）处理「${params.text}」：当前华东旗舰店临期草稿 ws-replenish-001 共 3 个 SKU，均通过 80% 成本护栏，点击可打开工作区核验。`,
      protocolFrames: frameByChannel[params.channelType],
      streamChunks: bot.streamingReplyEnabled ? 3 : 1,
      latencyMs: bot.heartbeatLatencyMs + 185,
      timestamp: nowTimeLabel(),
    };

    bot.connectionStatus = 'CONNECTED';
    bot.lastHeartbeatAt = '刚刚';
    bot.recentExchanges = [exchange, ...bot.recentExchanges].slice(0, 6);
    return exchange;
  }
}

export function createAgentClient(options?: AgentClientOptions): AgentApiClient {
  return new AgentApiClient(options);
}
