import type {
  AutomationJob,
  AutomationRunRecord,
  AutomationScopeCap,
  CreateAutomationInput,
  IMChannelBot,
  IMChannelType,
  IMTestExchange,
  InboxBriefing,
  WorkbenchSnapshot,
} from '../types/workbench';

/** Strictly permitted domestic IM long-connection channel types (NO one-way webhook bots). */
export const ALLOWED_IM_WS_CHANNELS: readonly IMChannelType[] = [
  'wecom_ws',
  'dingtalk_stream',
  'feishu_ws',
] as const;

export class AutomationScopeViolationError extends Error {
  readonly code = 'ERR_AUTOMATION_SCOPE_FORBIDDEN' as const;
  constructor(scope: string) {
    super(`Cloud scheduled automation strictly forbids scope "${scope}". Only "read" or "stage" is permitted.`);
    this.name = 'AutomationScopeViolationError';
  }
}

export class UnsupportedImChannelError extends Error {
  readonly code = 'ERR_IM_CHANNEL_UNSUPPORTED' as const;
  constructor(channelType: string) {
    super(
      `Unsupported IM channel "${channelType}". Only official two-way long-connection bots are permitted: ${ALLOWED_IM_WS_CHANNELS.join(', ')}. One-way webhook bots are forbidden.`,
    );
    this.name = 'UnsupportedImChannelError';
  }
}

export function nowTimeLabel(): string {
  const d = new Date();
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`;
}

export function demoCreateAutomation(state: WorkbenchSnapshot, input: CreateAutomationInput): AutomationJob {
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
  state.automations = [job, ...state.automations];
  return structuredClone(job);
}

export function demoToggleAutomationStatus(
  state: WorkbenchSnapshot,
  automationId: string,
  nextStatus: 'active' | 'paused',
): AutomationJob {
  const job = state.automations.find((a) => a.id === automationId);
  if (!job) throw new Error(`Automation not found: ${automationId}`);
  if (job.status === 'auto_paused_revoked') {
    throw new Error('创建人权限已撤权（pe revoked），请先在原业务系统恢复权限后再启用');
  }
  job.status = nextStatus;
  return structuredClone(job);
}

export function demoRunAutomationNow(state: WorkbenchSnapshot, automationId: string): {
  automation: AutomationJob;
  run: AutomationRunRecord;
  briefing?: InboxBriefing;
} {
  const job = state.automations.find((a) => a.id === automationId);
  if (!job) throw new Error(`Automation not found: ${automationId}`);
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
  state.briefings = [briefing, ...state.briefings];
  return { automation: structuredClone(job), run, briefing };
}

export function demoSendImTestMessage(
  state: WorkbenchSnapshot,
  params: { channelType: IMChannelType; mode: 'dm' | 'group_mention'; text: string },
): IMTestExchange {
  const bot = state.imChannels.find((c) => c.channelType === params.channelType);
  if (!bot) throw new UnsupportedImChannelError(params.channelType);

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
    outboundReply: `[${bot.displayName} · 双向长连接回复] 已通过 Enterprise Hub MCP（read/stage）处理「${params.text}」：当前草稿校验通过，点击可打开工作区核验。`,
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

export function demoUpdateImChannel(
  state: WorkbenchSnapshot,
  channelType: IMChannelType,
  patch: Partial<
    Pick<
      IMChannelBot,
      'streamingReplyEnabled' | 'dmBidirectional' | 'groupMentionBidirectional' | 'appId' | 'connectionStatus'
    >
  >,
): IMChannelBot {
  const bot = state.imChannels.find((c) => c.channelType === channelType);
  if (!bot) throw new UnsupportedImChannelError(channelType);
  Object.assign(bot, patch);
  if (patch.connectionStatus === 'CONNECTED') {
    bot.lastHeartbeatAt = '刚刚';
    bot.heartbeatLatencyMs = Math.max(18, Math.min(48, bot.heartbeatLatencyMs || 29));
  }
  return structuredClone(bot);
}
