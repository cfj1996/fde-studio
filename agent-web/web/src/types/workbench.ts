/**
 * Core contracts for the Enterprise Web Business Assistant Workbench.
 * Aligned cleanly with `@fde-studio/ui` A2UI/Workspace/AssetRef contracts
 * and `agent-web/server` store, brain, automation, and two-way IM WS models.
 */

export type WorkbenchViewId = 'home' | 'biz-agent' | 'workspace' | 'automations' | 'im-channels';

export type HostLevel = 'L0_TEXT' | 'L1_LINK' | 'L2_IM' | 'L2_5_H5' | 'L3_WEB';

/** R1 Direct-to-OSS or R2 Hub Staging — raw Base64 blobs are strictly forbidden. */
export type AssetMode = 'r1_direct_oss' | 'r2_hub_staging';

export interface AssetRef {
  assetId: string;
  mode: AssetMode;
  provider?: string;
  bucket?: string;
  objectKey: string;
  mime: string;
  sizeBytes: number;
  sha256: string;
  workspaceId: string;
  namespace: string;
  ownerId: string;
  expiresAt?: string;
  directFinalBucket?: boolean;
  fileName?: string;
}

export interface GuardrailResult {
  ruleId: string;
  name: string;
  passed: boolean;
  severity: 'hard_block' | 'warning';
  message: string;
  celExpr: string;
  violatingSkuIds?: string[];
}

export interface AtomicAction {
  /** Stable domain action type (never raw array index JSON patch). */
  type: string;
  /** Stable semantic entity ID (e.g. SKU-MILK-001). */
  targetId?: string;
  /** Structured payload — strictly validated against Base64 data URIs. */
  payload: Record<string, unknown>;
  baseVersion?: number;
  clientRequestId?: string;
}

export interface WorkspaceSkuItem {
  skuId: string;
  skuName: string;
  category: string;
  currentStock: number;
  daysToExpiry?: number;
  costPrice: number;
  originalSalePrice: number;
  salePrice: number;
  originalSuggestedQty: number;
  suggestedQty: number;
  slotCode?: string;
  imageAssetRef?: AssetRef;
}

export type WorkspaceStatus = 'draft' | 'staged' | 'pending_approval' | 'submitted';

export interface WorkspaceTab {
  workspaceId: string;
  title: string;
  namespace: string;
  packId: string;
  packVersion: string;
  surfaceId: string;
  surfaceVersion: string;
  ownerId: string;
  status: WorkspaceStatus;
  version: number;
  approverRoute: string;
  updatedAt: string;
  summary: string;
  items: WorkspaceSkuItem[];
  guardrails: GuardrailResult[];
  assets: AssetRef[];
}

export type ThreadScopeKind = 'global' | 'workspace';

/**
 * Lightweight cross-workspace summary reference (`@引用其他草稿摘要`).
 * Intentionally carries ONLY structured summary metadata — NEVER raw chat history.
 */
export interface CrossWorkspaceRef {
  workspaceId: string;
  title: string;
  namespace: string;
  summary: string;
  dirtyCount: number;
  status: WorkspaceStatus;
}

export interface ToolCallBadge {
  name: string;
  scope: 'read' | 'stage';
  status: 'running' | 'done';
}

export interface AssistantMessage {
  id: string;
  threadId: string;
  scopeKind: ThreadScopeKind;
  workspaceId?: string;
  role: 'user' | 'assistant' | 'system';
  content: string;
  createdAt: string;
  assetRefs?: AssetRef[];
  crossRefs?: CrossWorkspaceRef[];
  runId?: string;
  streaming?: boolean;
  toolCalls?: ToolCallBadge[];
}

export interface StreamEvent {
  /** Monotonic sequence ID used for SSE `Last-Event-ID` reconnect catch-up. */
  id: string;
  runId: string;
  type: 'token' | 'tool_call' | 'workspace_patch' | 'done' | 'error';
  delta?: string;
  toolCall?: ToolCallBadge;
  patch?: {
    workspaceId: string;
    skuId: string;
    salePrice?: number;
    suggestedQty?: number;
  };
  error?: string;
  timestamp: string;
}

export type SseConnectionState = 'idle' | 'streaming' | 'reconnecting' | 'caught_up' | 'error';

export interface PendingApprovalCard {
  changeId: string;
  workspaceId: string;
  title: string;
  namespace: string;
  packVersion: string;
  requester: string;
  approverRoute: string;
  summary: string;
  diffCount: number;
  guardrailPassed: boolean;
  createdAt: string;
  status: 'pending' | 'approved' | 'rejected';
}

export interface InboxBriefing {
  id: string;
  source: 'automation' | 'patrol';
  automationId?: string;
  title: string;
  summary: string;
  severity: 'critical' | 'warning' | 'info';
  workspaceId?: string;
  suggestedAction: string;
  createdAt: string;
  read: boolean;
}

export interface BusinessCapability {
  id: string;
  title: string;
  namespace: string;
  domainTag: string;
  description: string;
  shortcutPrompt: string;
  targetWorkspaceId?: string;
  scopeCap: 'read' | 'stage';
}

/**
 * Cloud scheduled automation — strictly capped to `read` or `stage`.
 * NEVER allows `approve` or direct overnight production writes.
 */
export type AutomationScopeCap = 'read' | 'stage';
export type AutomationStatus = 'active' | 'paused' | 'auto_paused_revoked';

export interface AutomationRunRecord {
  runId: string;
  automationId: string;
  startedAt: string;
  finishedAt: string;
  status: 'findings_triaged' | 'silent_archived' | 'blocked_revoked' | 'failed';
  summary: string;
  inboxItemId?: string;
  draftWorkspaceId?: string;
}

export interface AutomationJob {
  id: string;
  name: string;
  description: string;
  cronExpression: string;
  cronHuman: string;
  prompt: string;
  namespace: string;
  capabilityScope: AutomationScopeCap;
  status: AutomationStatus;
  pauseReason?: string;
  runsOnServer: true;
  lastRunAt?: string;
  nextRunAt: string;
  notifyImChannel?: IMChannelType;
  runs: AutomationRunRecord[];
}

export interface CreateAutomationInput {
  name: string;
  description: string;
  cronExpression: string;
  cronHuman?: string;
  prompt: string;
  namespace: string;
  capabilityScope: AutomationScopeCap;
  notifyImChannel?: IMChannelType;
}

/**
 * Domestic IM Two-Way WebSocket Long-Connection Bots ONLY.
 * Strictly NO one-way notification/webhook bots.
 */
export type IMChannelType = 'wecom_ws' | 'dingtalk_stream' | 'feishu_ws';
export type IMConnectionStatus = 'CONNECTED' | 'RECONNECTING' | 'DISCONNECTED';

export interface IMTestExchange {
  id: string;
  channelType: IMChannelType;
  mode: 'dm' | 'group_mention';
  inboundText: string;
  outboundReply: string;
  protocolFrames: string[];
  streamChunks: number;
  latencyMs: number;
  timestamp: string;
}

export interface IMChannelBot {
  channelType: IMChannelType;
  displayName: string;
  vendorLabel: string;
  transportMode: 'outbound_websocket_long_connection';
  wsEndpoint: string;
  protocolDetail: string;
  connectionStatus: IMConnectionStatus;
  heartbeatLatencyMs: number;
  streamingReplyEnabled: boolean;
  dmBidirectional: boolean;
  groupMentionBidirectional: boolean;
  appId: string;
  maskedSecret: string;
  lastHeartbeatAt: string;
  reconnectCount: number;
  recentExchanges: IMTestExchange[];
}

export interface WorkbenchSnapshot {
  user: {
    userId: string;
    displayName: string;
    roleLabel: string;
    storeLabel: string;
    tokenScopeCap: 'read/stage';
  };
  globalThread: {
    threadId: string;
    windowTurns: number;
    memoryCount: number;
    messages: AssistantMessage[];
  };
  workspaces: WorkspaceTab[];
  workspaceThreads: Record<string, AssistantMessage[]>;
  pendingApprovals: PendingApprovalCard[];
  briefings: InboxBriefing[];
  capabilities: BusinessCapability[];
  automations: AutomationJob[];
  imChannels: IMChannelBot[];
}
