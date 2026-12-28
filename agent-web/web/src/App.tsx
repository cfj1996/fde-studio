import { useEffect, useMemo, useState } from 'react';
import {
  Clock,
  Home,
  LayoutPanelLeft,
  Radio,
  ShieldCheck,
} from 'lucide-react';
import { AgentApiClient, createAgentClient } from './api/agentClient';
import { createInitialDemoSnapshot } from './data/demoData';
import { I18nProvider, useI18n } from './i18n';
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

export function App(props: AppProps) {
  return (
    <I18nProvider>
      <AppInner {...props} />
    </I18nProvider>
  );
}

function AppInner({ client: providedClient, initialView }: AppProps) {
  const { locale, setLocale, t } = useI18n();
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
      createdAt: t('common.justNow'),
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
      createdAt: t('common.justNow'),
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
              lastHeartbeatAt: t('common.justNow'),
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
  const headerInfo =
    activeView === 'home'
      ? { title: t('view.home.title'), subtitle: t('view.home.subtitle') }
      : activeView === 'workspace'
        ? { title: t('view.workspace.title'), subtitle: t('view.workspace.subtitle') }
        : activeView === 'automations'
          ? { title: t('view.automations.title'), subtitle: t('view.automations.subtitle') }
          : { title: t('view.imChannels.title'), subtitle: t('view.imChannels.subtitle') };

  return (
    <div className="wb-shell">
      {/* Left Navigation Rail (Desktop >=1024px) / Bottom Tab Bar (Mobile <768px) */}
      <aside className="wb-rail" aria-label={t('shell.navAriaLabel')}>
        <div className="wb-brand">
          <img
            src="/icon.svg"
            alt=""
            width={34}
            height={34}
            style={{ display: 'block', borderRadius: 8, flexShrink: 0 }}
          />
          <div>
            <div className="wb-brand-title">{t('shell.brandTitle')}</div>
            <div className="wb-brand-sub">{t('shell.brandSub')}</div>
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
              {t('shell.nav.home')}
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
              {t('shell.nav.workspace')}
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
              {t('shell.nav.automations')}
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
              {t('shell.nav.imChannels')}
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
            {t('shell.hubMcpBadge', { scope: snapshot.user.tokenScopeCap })}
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
              {backendMode === 'live' ? t('shell.backendLive') : t('shell.backendDemo')}
            </span>
            <span className="wb-badge wb-badge-info">{t('shell.pwaBadge')}</span>
            <div
              className="wb-lang-switch"
              role="group"
              aria-label={t('common.switchLanguage')}
              data-testid="lang-switcher"
            >
              <button
                type="button"
                className="wb-lang-btn"
                aria-pressed={locale === 'zh-CN'}
                onClick={() => setLocale('zh-CN')}
                data-testid="lang-zh-CN"
              >
                {t('common.langZh')}
              </button>
              <button
                type="button"
                className="wb-lang-btn"
                aria-pressed={locale === 'en-US'}
                onClick={() => setLocale('en-US')}
                data-testid="lang-en-US"
              >
                {t('common.langEn')}
              </button>
            </div>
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
