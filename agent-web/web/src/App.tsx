import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  createApprovalClient,
  createTimelineClient,
  type ApprovalClient,
  type ApprovalPlanView,
  type TimelineClient,
} from '@fde/a2ui-kit';
import { AgentApiClient, createAgentClient } from './api/agentClient';
import {
  AgentNavRail,
  AgentTopBar,
  AgentUtilityControls,
  resolveInitialView,
} from './components/AgentViewRouter';
import { AgentLoginPanel } from './components/auth/AgentLoginPanel';
import { useEmployeeAuthGate } from './components/auth/useEmployeeAuthGate';
import { InboxPanel } from './components/biz/InboxPanel';
import { createInitialDemoSnapshot } from './data/demoData';
import { I18nProvider } from './i18n';
import type { WorkbenchSnapshot, WorkbenchViewId } from './types/workbench';
import { AutomationsView } from './views/AutomationsView';
import { BizAgentView } from './views/BizAgentView';

export interface AppProps {
  client?: AgentApiClient;
  timelineClient?: TimelineClient;
  approvalClient?: ApprovalClient;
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

function useApprovalsPage(approvalClient: ApprovalClient, active: boolean) {
  const [approverList, setApproverList] = useState<ApprovalPlanView[]>([]);
  const [initiatorList, setInitiatorList] = useState<ApprovalPlanView[]>([]);
  const [loading, setLoading] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [a, i] = await Promise.all([
        approvalClient.listApprovals('approver').catch(() => ({ approvals: [] as ApprovalPlanView[] })),
        approvalClient.listApprovals('initiator').catch(() => ({ approvals: [] as ApprovalPlanView[] })),
      ]);
      setApproverList(a.approvals);
      setInitiatorList(i.approvals);
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载审批列表失败');
    } finally {
      setLoading(false);
    }
  }, [approvalClient]);

  useEffect(() => {
    if (active) void refresh();
  }, [active, refresh]);

  const mutate = useCallback(
    async (id: string, fn: () => Promise<unknown>) => {
      setBusyId(id);
      setError(null);
      try {
        await fn();
        await refresh();
      } catch (err) {
        setError(err instanceof Error ? err.message : '审批操作失败');
      } finally {
        setBusyId(null);
      }
    },
    [refresh],
  );

  return {
    approverList,
    initiatorList,
    loading,
    busyId,
    error,
    refresh,
    onApprove: (p: ApprovalPlanView, comment?: string) =>
      mutate(p.approval_id, () =>
        approvalClient.approvePlan(p.approval_id, { expected_plan_digest: p.plan_digest, reason: comment }),
      ),
    onReject: (p: ApprovalPlanView, reason: string) =>
      mutate(p.approval_id, () => approvalClient.rejectPlan(p.approval_id, reason)),
    onRevise: (p: ApprovalPlanView, fields: Record<string, unknown>, comment?: string) =>
      mutate(p.approval_id, () =>
        approvalClient.revisePlan(p.approval_id, fields, comment, p.plan_digest),
      ),
    onReconcile: (p: ApprovalPlanView) =>
      mutate(p.approval_id, () => approvalClient.reconcilePlan(p.approval_id)),
    onWithdraw: (p: ApprovalPlanView) =>
      mutate(p.approval_id, () => approvalClient.withdrawPlan(p.approval_id)),
    onResumeOAuth: (p: ApprovalPlanView) =>
      mutate(p.approval_id, () => approvalClient.resumeAfterOAuth(p.approval_id)),
  };
}

function AppInner({
  client: providedClient,
  timelineClient: providedTimeline,
  approvalClient: providedApproval,
  initialView,
  authMode,
  authFetchImpl,
  authBaseUrl,
}: AppProps) {
  const auth = useEmployeeAuthGate({ providedClient, authMode, authFetchImpl, authBaseUrl });
  const authBlocked = auth.gateState === 'checking' || auth.gateState === 'unauthorized';
  const client = useMemo(() => providedClient ?? createAgentClient({ mode: 'auto' }), [providedClient]);
  const timelineClient = useMemo(() => providedTimeline ?? createTimelineClient(), [providedTimeline]);
  const approvalClient = useMemo(() => providedApproval ?? createApprovalClient(), [providedApproval]);

  const [activeView, setActiveView] = useState<WorkbenchViewId>(() => resolveInitialView(initialView));
  const [snapshot, setSnapshot] = useState<WorkbenchSnapshot>(() => createInitialDemoSnapshot());
  const [navCounts, setNavCounts] = useState({ pendingApproval: 0, oauthConnected: 0 });

  useEffect(() => {
    if (authBlocked) return;
    let cancelled = false;
    void client
      .getWorkbenchSnapshot()
      .then((loaded) => {
        if (!cancelled) setSnapshot(loaded);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, [client, authBlocked, auth.authRevision]);

  const approvalsPage = useApprovalsPage(approvalClient, !authBlocked && activeView === 'approvals');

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

  const isBizAgentView = activeView === 'biz-agent';
  const utilityControls = (
    <AgentUtilityControls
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
        pendingApprovalCount={navCounts.pendingApproval}
        oauthConnectedCount={navCounts.oauthConnected}
        onSelectView={setActiveView}
      />
      <div className="wb-main">
        {!isBizAgentView && (
          <AgentTopBar
            activeView={activeView}
            authUser={auth.authUser}
            loggingOut={auth.loggingOut}
            onLogout={() => void auth.handleLogout()}
          />
        )}
        <main className={`wb-content${isBizAgentView ? ' is-fullbleed' : ''}`}>
          {/* Keep single timeline mounted across navigation switches so draft & scroll never reset */}
          <div
            style={{ display: isBizAgentView ? 'flex' : 'none', flex: 1, minHeight: 0, width: '100%' }}
            aria-hidden={!isBizAgentView}
          >
            <BizAgentView
              key={auth.authRevision}
              timelineClient={timelineClient}
              approvalClient={approvalClient}
              utilitySlot={utilityControls}
              onUnauthorized={auth.handleUnauthorized}
              onCountsChange={setNavCounts}
            />
          </div>

          {activeView === 'approvals' && (
            <div className="wb-card" data-testid="approvals-page-view">
              <InboxPanel
                approverList={approvalsPage.approverList}
                initiatorList={approvalsPage.initiatorList}
                loading={approvalsPage.loading}
                busyId={approvalsPage.busyId}
                error={approvalsPage.error}
                onRefresh={() => void approvalsPage.refresh()}
                onApprove={approvalsPage.onApprove}
                onReject={approvalsPage.onReject}
                onRevise={approvalsPage.onRevise}
                onReconcile={approvalsPage.onReconcile}
                onWithdraw={approvalsPage.onWithdraw}
                onResumeOAuth={approvalsPage.onResumeOAuth}
              />
            </div>
          )}

          {activeView === 'reminders' && (
            <AutomationsView
              automations={effectiveSnapshot.automations}
              onToggleStatus={async (id, nextStatus) => {
                const updated = await client.toggleAutomationStatus(id, nextStatus);
                setSnapshot((prev) => ({
                  ...prev,
                  automations: prev.automations.map((a) => (a.id === id ? updated : a)),
                }));
              }}
              onRunNow={async (id) => {
                const res = await client.runAutomationNow(id);
                setSnapshot((prev) => ({
                  ...prev,
                  automations: prev.automations.map((a) => (a.id === id ? res.automation : a)),
                  briefings: res.briefing ? [res.briefing, ...prev.briefings] : prev.briefings,
                }));
              }}
              onOpenWorkspace={() => setActiveView('biz-agent')}
            />
          )}
        </main>
      </div>
    </div>
  );
}

export default App;
