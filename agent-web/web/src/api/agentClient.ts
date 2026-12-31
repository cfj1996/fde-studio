import { assertNoRawBase64Media } from '@fde/a2ui-kit';
import { createInitialDemoSnapshot } from '../data/demoData';
import type {
  AssetMode,
  AssetRef,
  AssistantMessage,
  AtomicAction,
  AutomationJob,
  AutomationRunRecord,
  CreateAutomationInput,
  CrossWorkspaceRef,
  IMChannelBot,
  IMChannelType,
  IMConnectionStatus,
  IMTestExchange,
  InboxBriefing,
  StreamEvent,
  ThreadScopeKind,
  WorkbenchSnapshot,
  WorkspaceTab,
} from '../types/workbench';
import {
  ALLOWED_IM_WS_CHANNELS,
  AutomationScopeViolationError,
  UnsupportedImChannelError,
  demoCreateAutomation,
  demoRunAutomationNow,
  demoSendImTestMessage,
  demoToggleAutomationStatus,
  demoUpdateImChannel,
  nowTimeLabel,
} from './agentAutomationImDemo';
import {
  parseSseFrames,
  streamDemoSseRun,
  streamLiveSseRun,
  type SseFrame,
  type StreamCallbacks,
  type StreamRunOptions,
  type StreamRunResult,
} from './agentSseStream';

export {
  ALLOWED_IM_WS_CHANNELS,
  AutomationScopeViolationError,
  UnsupportedImChannelError,
  parseSseFrames,
  type SseFrame,
  type StreamCallbacks,
  type StreamRunOptions,
  type StreamRunResult,
};

export interface SendMessageRequest {
  scopeKind: ThreadScopeKind;
  workspaceId?: string;
  content: string;
  assetRefs?: AssetRef[];
  crossWorkspaceRefs?: CrossWorkspaceRef[];
}

export interface SendMessageResponse {
  runId: string;
  threadId: string;
  userMessage: AssistantMessage;
}

export interface AgentClientOptions {
  baseUrl?: string;
  mode?: 'auto' | 'demo' | 'live';
  fetchImpl?: typeof fetch;
  demoStreamDelayMs?: number;
}

function pseudoSha256(seed: string): string {
  let h1 = 0x811c9dc5;
  let h2 = 0x01000193;
  for (let i = 0; i < seed.length; i += 1) {
    const ch = seed.charCodeAt(i);
    h1 = Math.imul(h1 ^ ch, 0x01000193) >>> 0;
    h2 = Math.imul(h2 ^ (ch + i), 0x27d4eb2d) >>> 0;
  }
  return `${h1.toString(16).padStart(8, '0')}${h2.toString(16).padStart(8, '0')}`.repeat(4).slice(0, 64);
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
    this.baseUrl = (options.baseUrl ?? `${import.meta.env.BASE_URL}api/api/v1`).replace(/\/$/, '');
    this.mode = options.mode ?? 'auto';
    this.fetchImpl = options.fetchImpl ?? (typeof fetch !== 'undefined' ? fetch.bind(globalThis) : undefined);
    this.demoStreamDelayMs = options.demoStreamDelayMs ?? 35;
    this.activeBackendMode = this.mode === 'demo' ? 'demo' : 'live';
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
        credentials: 'include',
        ...init,
        headers: {
          'Content-Type': 'application/json',
          'X-Host-Level': 'L3_WEB',
          ...(init?.headers ?? {}),
        },
      });
      if (!res.ok) {
        if (this.mode === 'live') throw new Error(`Agent BFF ${path} returned HTTP ${res.status}`);
        this.activeBackendMode = 'demo';
        return null;
      }
      this.activeBackendMode = 'live';
      return (await res.json()) as T;
    } catch (err) {
      if (this.mode === 'live') throw err;
      this.activeBackendMode = 'demo';
      return null;
    }
  }

  async getWorkbenchSnapshot(): Promise<WorkbenchSnapshot> {
    const live = await this.tryLiveJson<WorkbenchSnapshot>('/workbench');
    if (live) return live;
    return structuredClone(this.demoState);
  }

  async uploadAsset(params: {
    file: { name: string; type: string; size: number };
    mode: AssetMode;
    workspaceId: string;
    namespace: string;
  }): Promise<AssetRef> {
    assertNoRawBase64Media(params);
    const live = await this.tryLiveJson<AssetRef>('/assets/upload', {
      method: 'POST',
      body: JSON.stringify({
        fileName: params.file.name,
        mime: params.file.type || 'image/jpeg',
        sizeBytes: params.file.size,
        mode: params.mode,
        workspaceId: params.workspaceId,
        namespace: params.namespace,
      }),
    });
    if (live) {
      assertNoRawBase64Media(live);
      return live;
    }
    const safeName = params.file.name.replace(/[^a-zA-Z0-9._-]/g, '_');
    const assetId = `asset-${Date.now().toString(36)}`;
    return {
      assetId,
      mode: params.mode,
      provider: params.mode === 'r1_direct_oss' ? 'aliyun-oss' : 'hub-staging',
      bucket: params.mode === 'r1_direct_oss' ? 'fde-prod-media' : 'fde-staging-tmp',
      objectKey: `uploads/${params.namespace}/${params.workspaceId}/${assetId}-${safeName}`,
      mime: params.file.type || 'image/jpeg',
      sizeBytes: params.file.size,
      sha256: pseudoSha256(`${params.file.name}:${params.file.size}`),
      workspaceId: params.workspaceId,
      namespace: params.namespace,
      ownerId: this.demoState.user.userId,
      directFinalBucket: params.mode === 'r1_direct_oss',
      fileName: params.file.name,
    };
  }

  async sendAssistantMessage(req: SendMessageRequest): Promise<SendMessageResponse> {
    assertNoRawBase64Media(req);
    const live = await this.tryLiveJson<SendMessageResponse>('/assistant/messages', {
      method: 'POST',
      body: JSON.stringify(req),
    });
    if (live) return live;

    this.runCounter += 1;
    const runId = `run-${this.runCounter}`;
    const threadId = req.scopeKind === 'workspace' && req.workspaceId ? `thr-${req.workspaceId}` : this.demoState.globalThread.threadId;
    const userMessage: AssistantMessage = {
      id: `msg-u-${this.runCounter}`,
      threadId,
      scopeKind: req.scopeKind,
      workspaceId: req.workspaceId,
      role: 'user',
      content: req.content,
      createdAt: nowTimeLabel(),
      assetRefs: req.assetRefs,
      crossRefs: req.crossWorkspaceRefs,
    };
    this.runEventStore.set(runId, [
      { id: '1', runId, type: 'token', delta: `已收到指令「${req.content}」。`, timestamp: new Date().toISOString() },
      { id: '2', runId, type: 'done', timestamp: new Date().toISOString() },
    ]);
    return { runId, threadId, userMessage };
  }

  async streamAssistantRun(
    runId: string,
    callbacks: StreamCallbacks,
    options: StreamRunOptions = {},
  ): Promise<StreamRunResult> {
    if (this.activeBackendMode === 'live' && this.fetchImpl) {
      return streamLiveSseRun(this.fetchImpl, this.baseUrl, runId, callbacks, options);
    }
    return streamDemoSseRun(this.runEventStore.get(runId) ?? [], callbacks, options, this.demoStreamDelayMs);
  }

  seedRunEventsForTest(runId: string, events: StreamEvent[]): void {
    this.runEventStore.set(runId, events);
  }

  async applyWorkspaceEdit(workspaceId: string, action: AtomicAction): Promise<WorkspaceTab> {
    assertNoRawBase64Media(action);
    const live = await this.tryLiveJson<WorkspaceTab>(`/workspaces/${encodeURIComponent(workspaceId)}/actions`, {
      method: 'POST',
      body: JSON.stringify(action),
    });
    if (live) return live;
    const ws = this.demoState.workspaces.find((w) => w.workspaceId === workspaceId);
    if (!ws) throw new Error(`Workspace not found: ${workspaceId}`);
    ws.version += 1;
    ws.updatedAt = nowTimeLabel();
    return structuredClone(ws);
  }

  async createAutomation(input: CreateAutomationInput): Promise<AutomationJob> {
    assertNoRawBase64Media(input);
    const scope = input.capabilityScope as string;
    if (scope !== 'read' && scope !== 'stage') throw new AutomationScopeViolationError(scope);
    if (input.notifyImChannel && !ALLOWED_IM_WS_CHANNELS.includes(input.notifyImChannel)) {
      throw new UnsupportedImChannelError(input.notifyImChannel);
    }
    const live = await this.tryLiveJson<AutomationJob>('/automations', { method: 'POST', body: JSON.stringify(input) });
    return live ?? demoCreateAutomation(this.demoState, input);
  }

  async toggleAutomationStatus(automationId: string, nextStatus: 'active' | 'paused'): Promise<AutomationJob> {
    const live = await this.tryLiveJson<AutomationJob>(`/automations/${encodeURIComponent(automationId)}/status`, {
      method: 'PATCH',
      body: JSON.stringify({ status: nextStatus }),
    });
    return live ?? demoToggleAutomationStatus(this.demoState, automationId, nextStatus);
  }

  async runAutomationNow(automationId: string): Promise<{
    automation: AutomationJob;
    run: AutomationRunRecord;
    briefing?: InboxBriefing;
  }> {
    const live = await this.tryLiveJson<{ automation: AutomationJob; run: AutomationRunRecord; briefing?: InboxBriefing }>(
      `/automations/${encodeURIComponent(automationId)}/run`,
      { method: 'POST' },
    );
    return live ?? demoRunAutomationNow(this.demoState, automationId);
  }

  async updateImChannel(
    channelType: IMChannelType,
    patch: Partial<
      Pick<IMChannelBot, 'streamingReplyEnabled' | 'dmBidirectional' | 'groupMentionBidirectional' | 'appId' | 'connectionStatus'>
    >,
  ): Promise<IMChannelBot> {
    if (!ALLOWED_IM_WS_CHANNELS.includes(channelType)) throw new UnsupportedImChannelError(channelType);
    assertNoRawBase64Media(patch);
    const live = await this.tryLiveJson<IMChannelBot>(`/im/channels/${encodeURIComponent(channelType)}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    });
    return live ?? demoUpdateImChannel(this.demoState, channelType, patch);
  }

  async reconnectImChannel(channelType: IMChannelType, targetStatus: IMConnectionStatus = 'CONNECTED'): Promise<IMChannelBot> {
    if (!ALLOWED_IM_WS_CHANNELS.includes(channelType)) throw new UnsupportedImChannelError(channelType);
    const bot = this.demoState.imChannels.find((c) => c.channelType === channelType);
    if (!bot) throw new UnsupportedImChannelError(channelType);
    if (targetStatus === 'CONNECTED') bot.reconnectCount += 1;
    return this.updateImChannel(channelType, { connectionStatus: targetStatus });
  }

  async sendImTestMessage(params: {
    channelType: IMChannelType;
    mode: 'dm' | 'group_mention';
    text: string;
  }): Promise<IMTestExchange> {
    if (!ALLOWED_IM_WS_CHANNELS.includes(params.channelType)) throw new UnsupportedImChannelError(params.channelType);
    assertNoRawBase64Media(params);
    const live = await this.tryLiveJson<IMTestExchange>(`/im/channels/${encodeURIComponent(params.channelType)}/test`, {
      method: 'POST',
      body: JSON.stringify(params),
    });
    return live ?? demoSendImTestMessage(this.demoState, params);
  }
}

export function createAgentClient(options?: AgentClientOptions): AgentApiClient {
  return new AgentApiClient(options);
}
