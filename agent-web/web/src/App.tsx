import { useEffect, useMemo, useState } from 'react';
import { AgentApiClient, createAgentClient } from './api/agentClient';
import { AgentNavRail, AgentTopBar, resolveInitialView } from './components/AgentViewRouter';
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
  StreamEvent,
  WorkbenchSnapshot,
  WorkbenchViewId,
} from './types/workbench';
import { AutomationsView } from './views/AutomationsView';
import { BizAgentView } from './views/BizAgentView';
import { HomeView } from './views/HomeView';
import { IMChannelsView } from './views/IMChannelsView';
import { WorkspaceCopilotView } from './views/WorkspaceCopilotView';

export interface AppProps {
  client?: AgentApiClient;
  initialView?: WorkbenchViewId;
}

function patchMessageInList(list: AssistantMessage[], id: string, ev: StreamEvent): AssistantMessage[] {
  return list.map((m) => {
    if (m.id !== id) return m;
    if (ev.type === 'token' && ev.delta) return { ...m, content: `${m.content}${ev.delta}` };
    if (ev.type === 'tool_call' && ev.toolCall) return { ...m, toolCalls: [...(m.toolCalls ?? []), ev.toolCall] };
    return m;
  });
}

function finishMessageInList(list: AssistantMessage[], id: string): AssistantMessage[] {
  return list.map((m) => (m.id === id ? { ...m, streaming: false } : m));
}

export function App(props: AppProps) {
  return (
    <I18nProvider>
      <AppInner {...props} />
    </I18nProvider>
  );
}

function useStreamSenders(
  client: AgentApiClient,
  globalThreadId: string,
  justNowLabel: string,
  setSnapshot: React.Dispatch<React.SetStateAction<WorkbenchSnapshot>>,
) {
  const [globalSseState, setGlobalSseState] = useState<SseConnectionState>('idle');
  const [globalLastEventId, setGlobalLastEventId] = useState<string>('');
  const [copilotSseState, setCopilotSseState] = useState<SseConnectionState>('idle');
  const [copilotLastEventId, setCopilotLastEventId] = useState<string>('');

  const sendGlobalCommand = async (content: string, assetRefs?: AssetRef[]) => {
    const res = await client.sendAssistantMessage({ scopeKind: 'global', content, assetRefs });
    const msgId = `msg-a-${res.runId}`;
    const placeholder: AssistantMessage = {
      id: msgId, threadId: globalThreadId, scopeKind: 'global', role: 'assistant',
      content: '', createdAt: justNowLabel, runId: res.runId, streaming: true, toolCalls: [],
    };
    setSnapshot((prev) => ({ ...prev, globalThread: { ...prev.globalThread, messages: [...prev.globalThread.messages, res.userMessage, placeholder] } }));
    await client.streamAssistantRun(res.runId, {
      onStatusChange: setGlobalSseState,
      onEvent: (ev) => {
        setGlobalLastEventId(ev.id);
        setSnapshot((prev) => ({ ...prev, globalThread: { ...prev.globalThread, messages: patchMessageInList(prev.globalThread.messages, msgId, ev) } }));
      },
      onComplete: (lastId) => {
        setGlobalLastEventId(lastId); setGlobalSseState('idle');
        setSnapshot((prev) => ({ ...prev, globalThread: { ...prev.globalThread, messages: finishMessageInList(prev.globalThread.messages, msgId) } }));
      },
    });
  };

  const sendWorkspaceMessage = async (params: {
    workspaceId: string; content: string; crossWorkspaceRefs: CrossWorkspaceRef[]; simulateDropReconnect?: boolean;
  }) => {
    const res = await client.sendAssistantMessage({
      scopeKind: 'workspace', workspaceId: params.workspaceId, content: params.content, crossWorkspaceRefs: params.crossWorkspaceRefs,
    });
    const msgId = `msg-a-${res.runId}`;
    const placeholder: AssistantMessage = {
      id: msgId, threadId: `thr-${params.workspaceId}`, scopeKind: 'workspace', workspaceId: params.workspaceId,
      role: 'assistant', content: '', createdAt: justNowLabel, runId: res.runId, streaming: true, toolCalls: [],
    };
    setSnapshot((prev) => ({
      ...prev,
      workspaceThreads: { ...prev.workspaceThreads, [params.workspaceId]: [...(prev.workspaceThreads[params.workspaceId] ?? []), res.userMessage, placeholder] },
    }));
    await client.streamAssistantRun(res.runId, {
      onStatusChange: setCopilotSseState,
      onEvent: (ev) => {
        setCopilotLastEventId(ev.id);
        setSnapshot((prev) => ({
          ...prev,
          workspaceThreads: { ...prev.workspaceThreads, [params.workspaceId]: patchMessageInList(prev.workspaceThreads[params.workspaceId] ?? [], msgId, ev) },
        }));
      },
      onComplete: (lastId) => {
        setCopilotLastEventId(lastId);
        setCopilotSseState(params.simulateDropReconnect ? 'caught_up' : 'idle');
        setSnapshot((prev) => ({
          ...prev,
          workspaceThreads: { ...prev.workspaceThreads, [params.workspaceId]: finishMessageInList(prev.workspaceThreads[params.workspaceId] ?? [], msgId) },
        }));
      },
    }, { dropAfterCount: params.simulateDropReconnect ? 2 : undefined });
  };

  return { globalSseState, globalLastEventId, copilotSseState, copilotLastEventId, sendGlobalCommand, sendWorkspaceMessage };
}

function useWorkbenchController(providedClient?: AgentApiClient, initialView?: WorkbenchViewId) {
  const { t } = useI18n();
  const client = useMemo(() => providedClient ?? createAgentClient({ mode: 'auto' }), [providedClient]);
  const [activeView, setActiveView] = useState<WorkbenchViewId>(() => resolveInitialView(initialView));
  const [snapshot, setSnapshot] = useState<WorkbenchSnapshot>(() => createInitialDemoSnapshot());
  const [activeWorkspaceId, setActiveWorkspaceId] = useState<string>(() => snapshot.workspaces[0]?.workspaceId ?? '');
  const [backendMode, setBackendMode] = useState<'live' | 'demo'>(() => client.getActiveMode());

  useEffect(() => {
    let cancelled = false;
    void client.getWorkbenchSnapshot().then((loaded) => {
      if (cancelled) return;
      setSnapshot(loaded);
      setBackendMode(client.getActiveMode());
      setActiveWorkspaceId((prev) => (loaded.workspaces.some((w) => w.workspaceId === prev) ? prev : loaded.workspaces[0]?.workspaceId ?? ''));
    });
    return () => { cancelled = true; };
  }, [client]);

  const streams = useStreamSenders(client, snapshot.globalThread.threadId, t('common.justNow'), setSnapshot);
  const openWorkspace = (workspaceId: string) => { setActiveWorkspaceId(workspaceId); setActiveView('workspace'); };

  return {
    client, t, activeView, setActiveView, snapshot, setSnapshot, activeWorkspaceId, setActiveWorkspaceId,
    backendMode, openWorkspace, ...streams,
  };
}

function useDomainActions(ctrl: ReturnType<typeof useWorkbenchController>) {
  const { client, snapshot, setSnapshot, t, openWorkspace, sendGlobalCommand } = ctrl;

  const replaceWorkspace = (id: string, next: WorkbenchSnapshot['workspaces'][number]) =>
    setSnapshot((prev) => ({ ...prev, workspaces: prev.workspaces.map((w) => (w.workspaceId === id ? next : w)) }));

  return {
    onDirectEditSku: async (workspaceId: string, skuId: string, patch: { salePrice?: number; suggestedQty?: number }) => {
      replaceWorkspace(workspaceId, await client.applyWorkspaceEdit(workspaceId, { type: 'update_sku_cell', targetId: skuId, payload: patch }));
    },
    onResetDraft: async (workspaceId: string) => {
      replaceWorkspace(workspaceId, await client.applyWorkspaceEdit(workspaceId, { type: 'reset_draft', payload: {} }));
    },
    onUploadR1Asset: async (workspaceId: string, file: File): Promise<AssetRef> => {
      const ws = snapshot.workspaces.find((w) => w.workspaceId === workspaceId);
      const ref = await client.uploadAsset({ file, mode: 'r1_direct_oss', workspaceId, namespace: ws?.namespace ?? 'mall-listing' });
      setSnapshot((prev) => ({
        ...prev,
        workspaces: prev.workspaces.map((w) => (w.workspaceId === workspaceId ? { ...w, assets: [ref, ...w.assets] } : w)),
      }));
      return ref;
    },
    onStageForApproval: async (workspaceId: string) => {
      const { workspace, approval } = await client.stageWorkspaceForApproval(workspaceId);
      setSnapshot((prev) => ({
        ...prev,
        workspaces: prev.workspaces.map((w) => (w.workspaceId === workspaceId ? workspace : w)),
        pendingApprovals: [approval, ...prev.pendingApprovals],
      }));
    },
    onDecideApproval: async (changeId: string, decision: 'approved' | 'rejected') => {
      const updated = await client.decideApproval(changeId, decision);
      setSnapshot((prev) => ({ ...prev, pendingApprovals: prev.pendingApprovals.map((a) => (a.changeId === changeId ? updated : a)) }));
    },
    onLaunchCapability: (cap: BusinessCapability) => {
      if (cap.targetWorkspaceId) openWorkspace(cap.targetWorkspaceId);
      else void sendGlobalCommand(cap.shortcutPrompt);
    },
    onCreateAutomation: async (input: CreateAutomationInput) => {
      const created = await client.createAutomation(input);
      setSnapshot((prev) => ({ ...prev, automations: [created, ...prev.automations] }));
    },
    onToggleAutomation: async (id: string, nextStatus: 'active' | 'paused') => {
      const updated = await client.toggleAutomationStatus(id, nextStatus);
      setSnapshot((prev) => ({ ...prev, automations: prev.automations.map((a) => (a.id === id ? updated : a)) }));
    },
    onRunAutomationNow: async (id: string) => {
      const res = await client.runAutomationNow(id);
      setSnapshot((prev) => ({
        ...prev,
        automations: prev.automations.map((a) => (a.id === id ? res.automation : a)),
        briefings: res.briefing ? [res.briefing, ...prev.briefings] : prev.briefings,
      }));
    },
    onToggleImStreaming: async (channelType: IMChannelType, enabled: boolean) => {
      const updated = await client.updateImChannel(channelType, { streamingReplyEnabled: enabled });
      setSnapshot((prev) => ({ ...prev, imChannels: prev.imChannels.map((c) => (c.channelType === channelType ? updated : c)) }));
    },
    onChangeImConnection: async (channelType: IMChannelType, targetStatus: IMConnectionStatus) => {
      const updated = await client.reconnectImChannel(channelType, targetStatus);
      setSnapshot((prev) => ({ ...prev, imChannels: prev.imChannels.map((c) => (c.channelType === channelType ? updated : c)) }));
    },
    onSendImTest: async (params: { channelType: IMChannelType; mode: 'dm' | 'group_mention'; text: string }) => {
      const exchange = await client.sendImTestMessage(params);
      setSnapshot((prev) => ({
        ...prev,
        imChannels: prev.imChannels.map((c) =>
          c.channelType === params.channelType
            ? { ...c, connectionStatus: 'CONNECTED', lastHeartbeatAt: t('common.justNow'), recentExchanges: [exchange, ...c.recentExchanges].slice(0, 6) }
            : c,
        ),
      }));
      return exchange;
    },
  };
}

function AppInner({ client: providedClient, initialView }: AppProps) {
  const ctrl = useWorkbenchController(providedClient, initialView);
  const actions = useDomainActions(ctrl);
  const { snapshot, activeView, setActiveView, client } = ctrl;
  const pendingCount = snapshot.pendingApprovals.filter((a) => a.status === 'pending').length;
  const connectedImCount = snapshot.imChannels.filter((c) => c.connectionStatus === 'CONNECTED').length;

  return (
    <div className="wb-shell">
      <AgentNavRail
        activeView={activeView} snapshot={snapshot} pendingCount={pendingCount}
        connectedImCount={connectedImCount} onSelectView={setActiveView}
      />
      <div className="wb-main">
        <AgentTopBar activeView={activeView} backendMode={ctrl.backendMode} />
        <main className="wb-content">
          {activeView === 'home' && (
            <HomeView
              globalMessages={snapshot.globalThread.messages} windowTurns={snapshot.globalThread.windowTurns}
              memoryCount={snapshot.globalThread.memoryCount} globalSseState={ctrl.globalSseState}
              globalLastEventId={ctrl.globalLastEventId} pendingApprovals={snapshot.pendingApprovals}
              briefings={snapshot.briefings} workspaces={snapshot.workspaces} capabilities={snapshot.capabilities}
              onSendGlobalCommand={ctrl.sendGlobalCommand}
              onVoiceAsr={async () => (await client.preprocessVoiceAsr()).transcript}
              onPhotoOcr={(file) => client.preprocessPhotoOcr(file)}
              onOpenWorkspace={ctrl.openWorkspace} onDecideApproval={actions.onDecideApproval}
              onLaunchCapability={actions.onLaunchCapability}
            />
          )}
          {activeView === 'biz-agent' && <BizAgentView />}
          {activeView === 'workspace' && (
            <WorkspaceCopilotView
              workspaces={snapshot.workspaces} activeWorkspaceId={ctrl.activeWorkspaceId}
              workspaceThreads={snapshot.workspaceThreads} sseState={ctrl.copilotSseState}
              lastEventId={ctrl.copilotLastEventId} onSelectWorkspace={ctrl.setActiveWorkspaceId}
              onDirectEditSku={actions.onDirectEditSku} onResetDraft={actions.onResetDraft}
              onUploadR1Asset={actions.onUploadR1Asset} onStageForApproval={actions.onStageForApproval}
              onSendWorkspaceMessage={ctrl.sendWorkspaceMessage}
            />
          )}
          {activeView === 'automations' && (
            <AutomationsView
              automations={snapshot.automations} onCreateAutomation={actions.onCreateAutomation}
              onToggleStatus={actions.onToggleAutomation} onRunNow={actions.onRunAutomationNow}
              onOpenWorkspace={ctrl.openWorkspace}
            />
          )}
          {activeView === 'im-channels' && (
            <IMChannelsView
              channels={snapshot.imChannels} onToggleStreaming={actions.onToggleImStreaming}
              onChangeConnection={actions.onChangeImConnection} onSendTestMessage={actions.onSendImTest}
            />
          )}
        </main>
      </div>
    </div>
  );
}

export default App;
