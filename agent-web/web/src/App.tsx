import { useEffect, useMemo, useState } from 'react';
import { AgentApiClient, createAgentClient } from './api/agentClient';
import type { BizSessionClient } from './api/bizSessionClient';
import {
  AgentNavRail,
  AgentTopBar,
  AgentUtilityControls,
  resolveInitialView,
} from './components/AgentViewRouter';
import { AgentLoginPanel } from './components/auth/AgentLoginPanel';
import { useEmployeeAuthGate } from './components/auth/useEmployeeAuthGate';
import { createInitialDemoSnapshot } from './data/demoData';
import { I18nProvider, useI18n } from './i18n';
import type {
  CreateAutomationInput,
  IMChannelType,
  IMConnectionStatus,
  WorkbenchSnapshot,
  WorkbenchViewId,
} from './types/workbench';
import { AutomationsView } from './views/AutomationsView';
import { BizAgentView } from './views/BizAgentView';
import { IMChannelsView } from './views/IMChannelsView';

export interface AppProps {
  client?: AgentApiClient;
  bizClient?: BizSessionClient;
  initialView?: WorkbenchViewId;
  authMode?: 'auto' | 'live' | 'demo';
  authFetchImpl?: typeof fetch;
  authBaseUrl?: string;
}

export function App(props: AppProps) {
  return (
    <I18nProvider>
      <AppInner {...props} />
    </I18nProvider>
  );
}

function useWorkbenchController(
  providedClient?: AgentApiClient,
  initialView?: WorkbenchViewId,
  authBlocked = false,
  authRevision = 0,
) {
  const { t } = useI18n();
  const client = useMemo(() => providedClient ?? createAgentClient({ mode: 'auto' }), [providedClient]);
  const [activeView, setActiveView] = useState<WorkbenchViewId>(() => resolveInitialView(initialView));
  const [snapshot, setSnapshot] = useState<WorkbenchSnapshot>(() => createInitialDemoSnapshot());
  const [backendMode, setBackendMode] = useState<'live' | 'demo'>(() => client.getActiveMode());

  useEffect(() => {
    if (authBlocked) return;
    let cancelled = false;
    void client
      .getWorkbenchSnapshot()
      .then((loaded) => {
        if (cancelled) return;
        setSnapshot(loaded);
        setBackendMode(client.getActiveMode());
      })
      .catch(() => {
        // Keep current snapshot if live workbench endpoint rejects; auth gate handles 401.
      });
    return () => {
      cancelled = true;
    };
  }, [client, authBlocked, authRevision]);

  return { client, t, activeView, setActiveView, snapshot, setSnapshot, backendMode };
}

function useDomainActions(ctrl: ReturnType<typeof useWorkbenchController>) {
  const { client, setSnapshot, t } = ctrl;

  return {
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

function AppInner({
  client: providedClient,
  bizClient,
  initialView,
  authMode,
  authFetchImpl,
  authBaseUrl,
}: AppProps) {
  const auth = useEmployeeAuthGate({ providedClient, authMode, authFetchImpl, authBaseUrl });
  const authBlocked = auth.gateState === 'checking' || auth.gateState === 'unauthorized';
  const ctrl = useWorkbenchController(providedClient, initialView, authBlocked, auth.authRevision);
  const actions = useDomainActions(ctrl);
  const { snapshot, activeView, setActiveView } = ctrl;

  if (auth.gateState === 'checking') {
    return <div className="auth-gate-shell" data-testid="auth-checking-state">正在验证员工登录状态...</div>;
  }
  if (auth.gateState === 'unauthorized') {
    return <AgentLoginPanel onSuccess={auth.handleLoginSuccess} authOptions={auth.authOptions} />;
  }

  const effectiveSnapshot = auth.authUser
    ? {
        ...snapshot,
        user: {
          ...snapshot.user,
          userId: auth.authUser.user_id,
          displayName: auth.authUser.display_name,
          roleLabel: auth.authUser.role || snapshot.user.roleLabel,
        },
      }
    : snapshot;
  const connectedImCount = effectiveSnapshot.imChannels.filter((c) => c.connectionStatus === 'CONNECTED').length;

  const isBizAgentView = activeView === 'biz-agent';
  const utilityControls = (
    <AgentUtilityControls
      backendMode={ctrl.backendMode}
      authUser={auth.authUser}
      loggingOut={auth.loggingOut}
      onLogout={() => void auth.handleLogout()}
    />
  );

  return (
    <div className="wb-shell">
      <AgentNavRail
        activeView={activeView}
        snapshot={effectiveSnapshot}
        connectedImCount={connectedImCount}
        onSelectView={setActiveView}
      />
      <div className="wb-main">
        {!isBizAgentView && (
          <AgentTopBar
            activeView={activeView}
            backendMode={ctrl.backendMode}
            authUser={auth.authUser}
            loggingOut={auth.loggingOut}
            onLogout={() => void auth.handleLogout()}
          />
        )}
        <main className={`wb-content${isBizAgentView ? ' is-fullbleed' : ''}`}>
          {isBizAgentView && (
            <BizAgentView
              key={auth.authRevision}
              client={bizClient}
              utilitySlot={utilityControls}
              onUnauthorized={auth.handleUnauthorized}
            />
          )}
          {activeView === 'automations' && (
            <AutomationsView
              automations={effectiveSnapshot.automations}
              onCreateAutomation={actions.onCreateAutomation}
              onToggleStatus={actions.onToggleAutomation}
              onRunNow={actions.onRunAutomationNow}
              onOpenWorkspace={() => setActiveView('biz-agent')}
            />
          )}
          {activeView === 'im-channels' && (
            <IMChannelsView
              channels={effectiveSnapshot.imChannels}
              onToggleStreaming={actions.onToggleImStreaming}
              onChangeConnection={actions.onChangeImConnection}
              onSendTestMessage={actions.onSendImTest}
            />
          )}
        </main>
      </div>
    </div>
  );
}

export default App;
