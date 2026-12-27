import { useEffect, useMemo, useState } from 'react';
import {
  Clock,
  Home,
  LayoutPanelLeft,
  Radio,
  ShieldCheck,
  Sparkles,
} from 'lucide-react';
import { AgentApiClient, createAgentClient } from './api/agentClient';
import { createInitialDemoSnapshot } from './data/demoData';
import type {
  AssetRef,
  AssistantMessage,
  BusinessCapability,
  CrossWorkspaceRef,
  CreateAutomationInput,
  IMChannelType,
  IMConnectionStatus,
  SseConnectionState,
  WorkbenchSnapshot,
  WorkbenchViewId,
} from './types/workbench';
import { AutomationsView } from './views/AutomationsView';
import { HomeView } from './views/HomeView';
import { IMChannelsView } from './views/IMChannelsView';
import { WorkspaceCopilotView } from './views/WorkspaceCopilotView';

export interface AppProps {
  client?: AgentApiClient;
  initialView?: WorkbenchViewId;
}

function resolveInitialView(explicit?: WorkbenchViewId): WorkbenchViewId {
  if (explicit) return explicit;
  if (typeof window !== 'undefined') {
    const param = new URLSearchParams(window.location.search).get('view');
    if (
      param === 'home' ||
      param === 'workspace' ||
      param === 'automations' ||
      param === 'im-channels'
    ) {
      return param;
    }
  }
  return 'home';
}

const VIEW_TITLES: Record<WorkbenchViewId, { title: string; subtitle: string }> = {
  home: {
    title: '任务工作台首页',
    subtitle: '全局专属助理指令栏 + 待办收件箱 / 草稿箱 / 高频业务能力（零打字直达）',
  },
  workspace: {
    title: '70/30 协同工作区与伴随副驾',
    subtitle: '左侧 70% 主工作区 0-Token 本地直改 · 右侧 30% 单据级隔离上下文副驾',
  },
  automations: {
    title: '云端定时巡检任务',
    subtitle: '服务端合盖稳跑 · 权限严格封顶只读/生成草稿（严禁夜间自动写库）',
  },
  'im-channels': {
    title: '国内 IM 双向长连接机器人',
    subtitle: '企业微信智能机器人 / 钉钉 Stream / 飞书官方长连接（零单向 Webhook 机器人）',
  },
};

export function App({ client: providedClient, initialView }: AppProps) {
  const client = useMemo(
    () => providedClient ?? createAgentClient({ mode: 'auto' }),
    [providedClient],
  );

  const [activeView, setActiveView] = useState<WorkbenchViewId>(() =>
    resolveInitialView(initialView),
  );
  const [snapshot, setSnapshot] = useState<WorkbenchSnapshot>(() =>
    createInitialDemoSnapshot(),
  );
  const [activeWorkspaceId, setActiveWorkspaceId] = useState<string>(
    () => snapshot.workspaces[0]?.workspaceId ?? '',
  );
  const [globalSseState, setGlobalSseState] = useState<SseConnectionState>('idle');
  const [globalLastEventId, setGlobalLastEventId] = useState<string>('');
  const [copilotSseState, setCopilotSseState] = useState<SseConnectionState>('idle');
  const [copilotLastEventId, setCopilotLastEventId] = useState<string>('');
  const [backendMode, setBackendMode] = useState<'live' | 'demo'>(() =>
    client.getActiveMode(),
  );

  useEffect(() => {
    let cancelled = false;
    void client.getWorkbenchSnapshot().then((loaded) => {
      if (cancelled) return;
      setSnapshot(loaded);
      setBackendMode(client.getActiveMode());
      setActiveWorkspaceId((prev) =>
        loaded.workspaces.some((w) => w.workspaceId === prev)
          ? prev
          : loaded.workspaces[0]?.workspaceId ?? '',
      );
    });
    return () => {
      cancelled = true;
    };
  }, [client]);

  function handleOpenWorkspace(workspaceId: string) {
    setActiveWorkspaceId(workspaceId);
    setActiveView('workspace');
  }

  async function handleSendGlobalCommand(content: string, assetRefs?: AssetRef[]) {
    const res = await client.sendAssistantMessage({
      scopeKind: 'global',
      content,
      assetRefs,
    });

    const assistantMsgId = `msg-a-${res.runId}`;
    const placeholder: AssistantMessage = {
      id: assistantMsgId,
      threadId: snapshot.globalThread.threadId,
      scopeKind: 'global',
      role: 'assistant',
      content: '',
      createdAt: '刚刚',
      runId: res.runId,
      streaming: true,
      toolCalls: [],
    };

    setSnapshot((prev) => ({
      ...prev,
      globalThread: {
        ...prev.globalThread,
        messages: [...prev.globalThread.messages, res.userMessage, placeholder],
      },
    }));

    await client.streamAssistantRun(res.runId, {
      onStatusChange: (status) => setGlobalSseState(status),
      onEvent: (ev) => {
        setGlobalLastEventId(ev.id);
        if (ev.type === 'token' && ev.delta) {
          setSnapshot((prev) => ({
            ...prev,
            globalThread: {
              ...prev.globalThread,
              messages: prev.globalThread.messages.map((m) =>
                m.id === assistantMsgId ? { ...m, content: `${m.content}${ev.delta}` } : m,
              ),
            },
          }));
        } else if (ev.type === 'tool_call' && ev.toolCall) {
          setSnapshot((prev) => ({
            ...prev,
            globalThread: {
              ...prev.globalThread,
              messages: prev.globalThread.messages.map((m) =>
                m.id === assistantMsgId
                  ? { ...m, toolCalls: [...(m.toolCalls ?? []), ev.toolCall!] }
                  : m,
              ),
            },
          }));
        }
      },
      onComplete: (lastId) => {
        setGlobalLastEventId(lastId);
        setGlobalSseState('idle');
        setSnapshot((prev) => ({
          ...prev,
          globalThread: {
            ...prev.globalThread,
            messages: prev.globalThread.messages.map((m) =>
              m.id === assistantMsgId ? { ...m, streaming: false } : m,
            ),
          },
        }));
      },
    });
  }

  async function handleDirectEditSku(
    workspaceId: string,
    skuId: string,
    patch: { salePrice?: number; suggestedQty?: number },
  ) {
    const updated = await client.applyWorkspaceEdit(workspaceId, {
      type: 'update_sku_cell',
      targetId: skuId,
      payload: patch,
    });
    setSnapshot((prev) => ({
      ...prev,
      workspaces: prev.workspaces.map((w) =>
        w.workspaceId === workspaceId ? updated : w,
      ),
    }));
  }

  async function handleResetDraft(workspaceId: string) {
    const updated = await client.applyWorkspaceEdit(workspaceId, {
      type: 'reset_draft',
      payload: {},
    });
    setSnapshot((prev) => ({
      ...prev,
      workspaces: prev.workspaces.map((w) =>
        w.workspaceId === workspaceId ? updated : w,
      ),
    }));
  }

  async function handleUploadR1Asset(workspaceId: string, file: File): Promise<AssetRef> {
    const ws = snapshot.workspaces.find((w) => w.workspaceId === workspaceId);
    const ref = await client.uploadAsset({
      file,
      mode: 'r1_direct_oss',
      workspaceId,
      namespace: ws?.namespace ?? 'mall-listing',
    });
    setSnapshot((prev) => ({
      ...prev,
      workspaces: prev.workspaces.map((w) =>
        w.workspaceId === workspaceId ? { ...w, assets: [ref, ...w.assets] } : w,
      ),
    }));
    return ref;
  }

  async function handleStageForApproval(workspaceId: string) {
    const { workspace, approval } = await client.stageWorkspaceForApproval(workspaceId);
    setSnapshot((prev) => ({
      ...prev,
      workspaces: prev.workspaces.map((w) =>
        w.workspaceId === workspaceId ? workspace : w,
      ),
      pendingApprovals: [approval, ...prev.pendingApprovals],
    }));
  }

  async function handleDecideApproval(changeId: string, decision: 'approved' | 'rejected') {
    const updated = await client.decideApproval(changeId, decision);
    setSnapshot((prev) => ({
      ...prev,
      pendingApprovals: prev.pendingApprovals.map((a) =>
        a.changeId === changeId ? updated : a,
      ),
    }));
  }

  async function handleSendWorkspaceMessage(params: {
    workspaceId: string;
    content: string;
    crossWorkspaceRefs: CrossWorkspaceRef[];
    simulateDropReconnect?: boolean;
  }) {
    const res = await client.sendAssistantMessage({
      scopeKind: 'workspace',
      workspaceId: params.workspaceId,
      content: params.content,
      crossWorkspaceRefs: params.crossWorkspaceRefs,
    });

    const assistantMsgId = `msg-a-${res.runId}`;
    const placeholder: AssistantMessage = {
      id: assistantMsgId,
      threadId: `thr-${params.workspaceId}`,
      scopeKind: 'workspace',
      workspaceId: params.workspaceId,
      role: 'assistant',
      content: '',
      createdAt: '刚刚',
      runId: res.runId,
      streaming: true,
      toolCalls: [],
    };

    setSnapshot((prev) => ({
      ...prev,
      workspaceThreads: {
        ...prev.workspaceThreads,
        [params.workspaceId]: [
          ...(prev.workspaceThreads[params.workspaceId] ?? []),
          res.userMessage,
          placeholder,
        ],
      },
    }));

    await client.streamAssistantRun(
      res.runId,
      {
        onStatusChange: (status) => setCopilotSseState(status),
        onEvent: (ev) => {
          setCopilotLastEventId(ev.id);
          if (ev.type === 'token' && ev.delta) {
            setSnapshot((prev) => ({
              ...prev,
              workspaceThreads: {
                ...prev.workspaceThreads,
                [params.workspaceId]: (prev.workspaceThreads[params.workspaceId] ?? []).map((m) =>
                  m.id === assistantMsgId ? { ...m, content: `${m.content}${ev.delta}` } : m,
                ),
              },
            }));
          } else if (ev.type === 'tool_call' && ev.toolCall) {
            setSnapshot((prev) => ({
              ...prev,
              workspaceThreads: {
                ...prev.workspaceThreads,
                [params.workspaceId]: (prev.workspaceThreads[params.workspaceId] ?? []).map((m) =>
                  m.id === assistantMsgId
                    ? { ...m, toolCalls: [...(m.toolCalls ?? []), ev.toolCall!] }
                    : m,
                ),
              },
            }));
          }
        },
        onComplete: (lastId) => {
          setCopilotLastEventId(lastId);
          setCopilotSseState(params.simulateDropReconnect ? 'caught_up' : 'idle');
          setSnapshot((prev) => ({
            ...prev,
            workspaceThreads: {
              ...prev.workspaceThreads,
              [params.workspaceId]: (prev.workspaceThreads[params.workspaceId] ?? []).map((m) =>
                m.id === assistantMsgId ? { ...m, streaming: false } : m,
              ),
            },
          }));
        },
      },
      {
        dropAfterCount: params.simulateDropReconnect ? 2 : undefined,
      },
    );
  }

  function handleLaunchCapability(cap: BusinessCapability) {
    if (cap.targetWorkspaceId) {
      handleOpenWorkspace(cap.targetWorkspaceId);
    } else {
      void handleSendGlobalCommand(cap.shortcutPrompt);
    }
  }

  async function handleCreateAutomation(input: CreateAutomationInput) {
    const created = await client.createAutomation(input);
    setSnapshot((prev) => ({
      ...prev,
      automations: [created, ...prev.automations],
    }));
  }

  async function handleToggleAutomation(id: string, nextStatus: 'active' | 'paused') {
    const updated = await client.toggleAutomationStatus(id, nextStatus);
    setSnapshot((prev) => ({
      ...prev,
      automations: prev.automations.map((a) => (a.id === id ? updated : a)),
    }));
  }

  async function handleRunAutomationNow(id: string) {
    const result = await client.runAutomationNow(id);
    setSnapshot((prev) => ({
      ...prev,
      automations: prev.automations.map((a) => (a.id === id ? result.automation : a)),
      briefings: result.briefing ? [result.briefing, ...prev.briefings] : prev.briefings,
    }));
  }

  async function handleToggleImStreaming(channelType: IMChannelType, enabled: boolean) {
    const updated = await client.updateImChannel(channelType, {
      streamingReplyEnabled: enabled,
    });
    setSnapshot((prev) => ({
      ...prev,
      imChannels: prev.imChannels.map((c) =>
        c.channelType === channelType ? updated : c,
      ),
    }));
  }

  async function handleChangeImConnection(
    channelType: IMChannelType,
    targetStatus: IMConnectionStatus,
  ) {
    const updated = await client.reconnectImChannel(channelType, targetStatus);
    setSnapshot((prev) => ({
      ...prev,
      imChannels: prev.imChannels.map((c) =>
        c.channelType === channelType ? updated : c,
      ),
    }));
  }

  async function handleSendImTest(params: {
    channelType: IMChannelType;
    mode: 'dm' | 'group_mention';
    text: string;
  }) {
    const exchange = await client.sendImTestMessage(params);
    setSnapshot((prev) => ({
      ...prev,
      imChannels: prev.imChannels.map((c) =>
        c.channelType === params.channelType
          ? {
              ...c,
              connectionStatus: 'CONNECTED',
              lastHeartbeatAt: '刚刚',
              recentExchanges: [exchange, ...c.recentExchanges].slice(0, 6),
            }
          : c,
      ),
    }));
    return exchange;
  }

  const pendingCount = snapshot.pendingApprovals.filter((a) => a.status === 'pending').length;
  const connectedImCount = snapshot.imChannels.filter(
    (c) => c.connectionStatus === 'CONNECTED',
  ).length;
  const headerInfo = VIEW_TITLES[activeView];

  return (
    <div className="wb-shell">
      {/* Left Navigation Rail (Desktop >=1024px) / Bottom Tab Bar (Mobile <768px) */}
      <aside className="wb-rail" aria-label="主导航">
        <div className="wb-brand">
          <div className="wb-brand-mark" aria-hidden="true">
            <Sparkles size={18} />
          </div>
          <div>
            <div className="wb-brand-title">FDE 业务助理工作台</div>
            <div className="wb-brand-sub">70% 工作台 · 30% 副驾</div>
          </div>
        </div>

        <nav className="wb-nav">
          <button
            type="button"
            className="wb-nav-btn"
            aria-current={activeView === 'home' ? 'page' : undefined}
            onClick={() => setActiveView('home')}
            data-testid="nav-home"
          >
            <span className="wb-nav-label">
              <Home size={16} />
              首页工作台
            </span>
            {pendingCount > 0 && <span className="wb-badge wb-badge-warning">{pendingCount}</span>}
          </button>

          <button
            type="button"
            className="wb-nav-btn"
            aria-current={activeView === 'workspace' ? 'page' : undefined}
            onClick={() => setActiveView('workspace')}
            data-testid="nav-workspace"
          >
            <span className="wb-nav-label">
              <LayoutPanelLeft size={16} />
              协同工作区
            </span>
            <span className="wb-badge wb-badge-info">{snapshot.workspaces.length}</span>
          </button>

          <button
            type="button"
            className="wb-nav-btn"
            aria-current={activeView === 'automations' ? 'page' : undefined}
            onClick={() => setActiveView('automations')}
            data-testid="nav-automations"
          >
            <span className="wb-nav-label">
              <Clock size={16} />
              云端定时任务
            </span>
            <span className="wb-badge wb-badge-neutral">{snapshot.automations.length}</span>
          </button>

          <button
            type="button"
            className="wb-nav-btn"
            aria-current={activeView === 'im-channels' ? 'page' : undefined}
            onClick={() => setActiveView('im-channels')}
            data-testid="nav-im-channels"
          >
            <span className="wb-nav-label">
              <Radio size={16} />
              IM 长连接机器人
            </span>
            <span className="wb-badge wb-badge-success">
              {connectedImCount}/{snapshot.imChannels.length}
            </span>
          </button>
        </nav>

        <div className="wb-rail-footer">
          <div className="wb-user-chip">
            <div className="wb-user-name">{snapshot.user.displayName}</div>
            <div className="wb-user-meta">
              {snapshot.user.roleLabel} · {snapshot.user.storeLabel}
            </div>
          </div>
          <span className="wb-badge wb-badge-success">
            <ShieldCheck size={12} />
            Hub MCP ({snapshot.user.tokenScopeCap})
          </span>
        </div>
      </aside>

      {/* Main Content Area */}
      <div className="wb-main">
        <header className="wb-topbar">
          <div>
            <h1 className="wb-topbar-title">{headerInfo.title}</h1>
            <div className="wb-muted">{headerInfo.subtitle}</div>
          </div>
          <div className="wb-row">
            <span className="wb-badge wb-badge-neutral" data-testid="backend-mode-badge">
              {backendMode === 'live' ? 'Live Go Server (/api/v1)' : 'Demo 独立仿真模式'}
            </span>
            <span className="wb-badge wb-badge-info">PWA · 桌面双栏 / 移动 H5</span>
          </div>
        </header>

        <main className="wb-content">
          {activeView === 'home' && (
            <HomeView
              globalMessages={snapshot.globalThread.messages}
              windowTurns={snapshot.globalThread.windowTurns}
              memoryCount={snapshot.globalThread.memoryCount}
              globalSseState={globalSseState}
              globalLastEventId={globalLastEventId}
              pendingApprovals={snapshot.pendingApprovals}
              briefings={snapshot.briefings}
              workspaces={snapshot.workspaces}
              capabilities={snapshot.capabilities}
              onSendGlobalCommand={handleSendGlobalCommand}
              onVoiceAsr={async () => (await client.preprocessVoiceAsr()).transcript}
              onPhotoOcr={(file) => client.preprocessPhotoOcr(file)}
              onOpenWorkspace={handleOpenWorkspace}
              onDecideApproval={handleDecideApproval}
              onLaunchCapability={handleLaunchCapability}
            />
          )}

          {activeView === 'workspace' && (
            <WorkspaceCopilotView
              workspaces={snapshot.workspaces}
              activeWorkspaceId={activeWorkspaceId}
              workspaceThreads={snapshot.workspaceThreads}
              sseState={copilotSseState}
              lastEventId={copilotLastEventId}
              onSelectWorkspace={setActiveWorkspaceId}
              onDirectEditSku={handleDirectEditSku}
              onResetDraft={handleResetDraft}
              onUploadR1Asset={handleUploadR1Asset}
              onStageForApproval={handleStageForApproval}
              onSendWorkspaceMessage={handleSendWorkspaceMessage}
            />
          )}

          {activeView === 'automations' && (
            <AutomationsView
              automations={snapshot.automations}
              onCreateAutomation={handleCreateAutomation}
              onToggleStatus={handleToggleAutomation}
              onRunNow={handleRunAutomationNow}
              onOpenWorkspace={handleOpenWorkspace}
            />
          )}

          {activeView === 'im-channels' && (
            <IMChannelsView
              channels={snapshot.imChannels}
              onToggleStreaming={handleToggleImStreaming}
              onChangeConnection={handleChangeImConnection}
              onSendTestMessage={handleSendImTest}
            />
          )}
        </main>
      </div>
    </div>
  );
}

export default App;
