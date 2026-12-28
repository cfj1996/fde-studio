import { useEffect, useMemo, useState } from 'react';
import { History, Inbox, LayoutPanelLeft, MessageSquare } from 'lucide-react';
import type {
  AlertItem,
  ApprovalItem,
  AtomicAction,
  ChatIntentMessage,
  ExecutionRecord,
  HostLevel,
  MultimodalHandoff,
  WorkspaceState,
} from '../types/a2ui';
import {
  StateBusClient,
  type ConnectionStatus,
  type VersionConflictEvent,
} from '../bus/stateBusClient';
import type { AssetClientLike } from '../bus/assetClient';
import type { CustomWidgetComponent } from '../sandbox/CustomWidgetSlot';
import { Badge, computeStructuredDiff } from '../catalog';
import { useI18n } from '../i18n';
import { ChatIntentView } from '../views/ChatIntentView';
import { CollaborativeWorkspaceView } from '../views/CollaborativeWorkspaceView';
import { ActionableInboxView, type InboxTab } from '../views/ActionableInboxView';
import { ExecutionAuditView } from '../views/ExecutionAuditView';
import {
  createDemoAlerts,
  createDemoApprovals,
  createDemoExecutions,
  createDemoMessages,
  createDemoWorkspaces,
} from '../data/demoFixtures';

export type EndUserViewId = 'chat' | 'workspace' | 'inbox' | 'audit';

export interface FdeWorkspaceAppProps {
  initialView?: EndUserViewId;
  initialInboxTab?: InboxTab;
  hostLevel?: HostLevel;
  stateBus?: StateBusClient;
  assetClient?: AssetClientLike;
  customWidgets?: Record<string, CustomWidgetComponent>;
  initialWorkspaces?: WorkspaceState[];
  initialApprovals?: ApprovalItem[];
  initialAlerts?: AlertItem[];
  initialExecutions?: ExecutionRecord[];
  initialMessages?: ChatIntentMessage[];
}

export function FdeWorkspaceApp({
  initialView = 'workspace',
  initialInboxTab = 'drafts',
  hostLevel = 'L2_5_H5',
  stateBus,
  assetClient,
  customWidgets,
  initialWorkspaces,
  initialApprovals,
  initialAlerts,
  initialExecutions,
  initialMessages,
}: FdeWorkspaceAppProps) {
  const { t } = useI18n();
  const bus = useMemo(() => {
    if (stateBus) return stateBus;
    const localBus = new StateBusClient({ transportMode: 'local' });
    localBus.seedWorkspaces(initialWorkspaces ?? createDemoWorkspaces());
    return localBus;
  }, [stateBus, initialWorkspaces]);

  const [activeView, setActiveView] = useState<EndUserViewId>(initialView);
  const [workspaces, setWorkspaces] = useState<WorkspaceState[]>(() => bus.getWorkspaces());
  const [connectionStatus, setConnectionStatus] = useState<ConnectionStatus>(() =>
    bus.getConnectionStatus(),
  );
  const [conflicts, setConflicts] = useState<Record<string, VersionConflictEvent>>({});
  const [approvals, setApprovals] = useState<ApprovalItem[]>(
    () => initialApprovals ?? createDemoApprovals(),
  );
  const [alerts, setAlerts] = useState<AlertItem[]>(() => initialAlerts ?? createDemoAlerts());
  const [executions, setExecutions] = useState<ExecutionRecord[]>(
    () => initialExecutions ?? createDemoExecutions(),
  );
  const [messages, setMessages] = useState<ChatIntentMessage[]>(
    () => initialMessages ?? createDemoMessages(),
  );

  useEffect(() => {
    setWorkspaces(bus.getWorkspaces());
    const unsubState = bus.onStateChange((next) => setWorkspaces(next));
    const unsubConn = bus.onConnectionChange((status) => setConnectionStatus(status));
    const unsubConflict = bus.onConflict((conflict) => {
      setConflicts((prev) => ({ ...prev, [conflict.workspaceId]: conflict }));
    });
    return () => {
      unsubState();
      unsubConn();
      unsubConflict();
    };
  }, [bus]);

  const activeWorkspace = workspaces.find((w) => w.isActive) ?? workspaces[0];
  const undoRedo = activeWorkspace
    ? bus.getUndoRedoCounts(activeWorkspace.workspaceId)
    : { undoCount: 0, redoCount: 0 };

  const pendingInboxCount =
    approvals.filter((a) => a.status === 'pending').length + alerts.length;

  const handleOpenWorkspace = (workspaceId: string) => {
    void bus.setActiveTab(workspaceId);
    setActiveView('workspace');
  };

  const handleSendTextIntent = (text: string) => {
    const nowLabel = new Date().toISOString().slice(11, 16);
    const targetWs =
      text.toLowerCase().includes('mall') || text.toLowerCase().includes('floor')
        ? workspaces.find((w) => w.namespace === 'mall') ?? workspaces[0]
        : workspaces[0];

    setMessages((prev) => [
      ...prev,
      { id: `u-${Date.now()}`, role: 'user', text, timestamp: nowLabel },
      {
        id: `a-${Date.now() + 1}`,
        role: 'assistant',
        text: targetWs
          ? t('app.intentPrepared', { title: targetWs.title })
          : t('app.intentNoWorkspace'),
        linkedWorkspaceId: targetWs?.workspaceId,
        linkedWorkspaceTitle: targetWs?.title,
        timestamp: nowLabel,
      },
    ]);
  };

  const handleMultimodalHandoff = (handoff: MultimodalHandoff) => {
    const nowLabel = new Date().toISOString().slice(11, 16);
    const targetWs = workspaces[0];
    setMessages((prev) => [
      ...prev,
      {
        id: `mm-${Date.now()}`,
        role: 'user',
        text:
          handoff.transcript ??
          (handoff.barcodeValue
            ? t('app.scannedBarcode', { barcode: handoff.barcodeValue })
            : t('app.capturedStructured', { kind: handoff.kind })),
        handoff,
        linkedWorkspaceId: targetWs?.workspaceId,
        linkedWorkspaceTitle: targetWs?.title,
        timestamp: nowLabel,
      },
    ]);
  };

  const handleDispatchAction = async (
    workspaceId: string,
    action: Omit<AtomicAction, 'baseVersion'>,
  ) => {
    await bus.applyAction(workspaceId, action);
  };

  const handleResolveConflict = (
    workspaceId: string,
    strategy: 'accept_server' | 'rebase_local',
  ) => {
    bus.resolveConflict(workspaceId, strategy);
    setConflicts((prev) => {
      const next = { ...prev };
      delete next[workspaceId];
      return next;
    });
  };

  const handleSubmitWorkspace = (workspace: WorkspaceState) => {
    const changeId = `chg-${Date.now().toString().slice(-6)}`;
    const diffCount = computeStructuredDiff(workspace.baseSnapshot, workspace.draftState).length;
    const newApproval: ApprovalItem = {
      changeId,
      workspaceId: workspace.workspaceId,
      title: `${workspace.title} (v${workspace.version})`,
      namespace: workspace.namespace,
      packVersion: workspace.packVersion,
      surfaceVersion: workspace.surfaceVersion,
      requester: workspace.ownerId,
      approverRoute: 'ROUTE_DOMAIN_APPROVER',
      status: 'pending',
      requiresHumanConfirm: true,
      guardrails: workspace.guardrails ?? [],
      baseSnapshot: workspace.baseSnapshot,
      frozenSnapshot: workspace.draftState,
      surface: { ...workspace.surface, readOnly: true },
      createdAt: new Date().toISOString(),
    };
    setApprovals((prev) => [newApproval, ...prev]);
    setExecutions((prev) => [
      {
        executionId: `exec-${Date.now().toString().slice(-5)}`,
        changeId,
        workspaceId: workspace.workspaceId,
        title: newApproval.title,
        namespace: workspace.namespace,
        packVersion: workspace.packVersion,
        status: 'pending_approval',
        readbackStatus: 'pending',
        traceId: `hub-tr-${Math.random().toString(16).slice(2, 12)}`,
        diffCount,
        baseSnapshot: workspace.baseSnapshot,
        finalSnapshot: workspace.draftState,
        approvalSteps: [
          {
            id: 'step-stage',
            label: t('app.stepStaged'),
            status: 'completed',
            actor: workspace.ownerId,
            timestamp: new Date().toISOString(),
          },
          {
            id: 'step-approve',
            label: t('app.stepAwaitingApproval'),
            status: 'active',
            actor: 'ROUTE_DOMAIN_APPROVER',
          },
        ],
        createdAt: new Date().toISOString(),
        updatedAt: new Date().toISOString(),
      },
      ...prev,
    ]);
    setActiveView('inbox');
  };

  const handleApproveChange = (changeId: string) => {
    const target = approvals.find((a) => a.changeId === changeId);
    setApprovals((prev) =>
      prev.map((item) => (item.changeId === changeId ? { ...item, status: 'approved' } : item)),
    );
    if (target) {
      setExecutions((prev) => {
        const exists = prev.some((e) => e.changeId === changeId);
        if (exists) {
          return prev.map((e) =>
            e.changeId === changeId
              ? {
                  ...e,
                  status: 'succeeded',
                  readbackStatus: 'verified',
                  updatedAt: new Date().toISOString(),
                }
              : e,
          );
        }
        return [
          {
            executionId: `exec-${Date.now().toString().slice(-5)}`,
            changeId,
            workspaceId: target.workspaceId,
            title: target.title,
            namespace: target.namespace,
            packVersion: target.packVersion,
            status: 'succeeded',
            readbackStatus: 'verified',
            traceId: `hub-tr-${Math.random().toString(16).slice(2, 12)}`,
            diffCount: computeStructuredDiff(target.baseSnapshot, target.frozenSnapshot).length,
            baseSnapshot: target.baseSnapshot,
            finalSnapshot: target.frozenSnapshot,
            approvalSteps: [
              { id: 'c1', label: t('app.stepCelVerified'), status: 'completed' },
              { id: 'c2', label: t('app.stepHumanConfirmed'), status: 'completed' },
              { id: 'c3', label: t('app.stepSingleWriteDone'), status: 'completed' },
            ],
            createdAt: target.createdAt,
            updatedAt: new Date().toISOString(),
          },
          ...prev,
        ];
      });
    }
  };

  const handleRejectChange = (changeId: string) => {
    setApprovals((prev) =>
      prev.map((item) => (item.changeId === changeId ? { ...item, status: 'rejected' } : item)),
    );
  };

  const handleOpenAlertDraft = (alert: AlertItem) => {
    setAlerts((prev) => prev.map((a) => (a.alertId === alert.alertId ? { ...a, acknowledged: true } : a)));
    handleOpenWorkspace(alert.workspaceId);
  };

  return (
    <div className="fde-app" data-testid="fde-workspace-app">
      <aside className="fde-sidebar" aria-label={t('app.navAria')}>
        <div className="fde-brand">
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <img
              src="/icon.svg"
              alt=""
              width={30}
              height={30}
              style={{ display: 'block', borderRadius: 7, flexShrink: 0 }}
            />
            <div>
              <div className="fde-brand-title">{t('app.brandTitle')}</div>
              <div className="fde-brand-sub">{t('app.brandSub')}</div>
            </div>
          </div>
          <Badge tone="info">{hostLevel}</Badge>
        </div>

        <nav className="fde-nav">
          <button
            type="button"
            className="fde-nav-btn"
            aria-current={activeView === 'chat' ? 'page' : undefined}
            onClick={() => setActiveView('chat')}
          >
            <span className="fde-nav-btn-left">
              <MessageSquare size={15} />
              {t('app.nav.chat')}
            </span>
          </button>

          <button
            type="button"
            className="fde-nav-btn"
            aria-current={activeView === 'workspace' ? 'page' : undefined}
            onClick={() => setActiveView('workspace')}
          >
            <span className="fde-nav-btn-left">
              <LayoutPanelLeft size={15} />
              {t('app.nav.workspace')}
            </span>
            <Badge tone="neutral">{workspaces.length}</Badge>
          </button>

          <button
            type="button"
            className="fde-nav-btn"
            aria-current={activeView === 'inbox' ? 'page' : undefined}
            onClick={() => setActiveView('inbox')}
          >
            <span className="fde-nav-btn-left">
              <Inbox size={15} />
              {t('app.nav.inbox')}
            </span>
            {pendingInboxCount > 0 && <Badge tone="warning">{pendingInboxCount}</Badge>}
          </button>

          <button
            type="button"
            className="fde-nav-btn"
            aria-current={activeView === 'audit' ? 'page' : undefined}
            onClick={() => setActiveView('audit')}
          >
            <span className="fde-nav-btn-left">
              <History size={15} />
              {t('app.nav.audit')}
            </span>
            <Badge tone="neutral">{executions.length}</Badge>
          </button>
        </nav>
      </aside>

      <main className="fde-main">
        {activeView === 'chat' && (
          <ChatIntentView
            messages={messages}
            hostLevel={hostLevel}
            onSendTextIntent={handleSendTextIntent}
            onMultimodalHandoff={handleMultimodalHandoff}
            onOpenWorkspace={handleOpenWorkspace}
          />
        )}

        {activeView === 'workspace' && (
          <CollaborativeWorkspaceView
            workspaces={workspaces}
            connectionStatus={connectionStatus}
            conflict={activeWorkspace ? conflicts[activeWorkspace.workspaceId] : undefined}
            undoCount={undoRedo.undoCount}
            redoCount={undoRedo.redoCount}
            assetClient={assetClient}
            customWidgets={customWidgets}
            getWidgetSdk={(wsId) => bus.createRestrictedWidgetSDK(wsId)}
            onSelectTab={(wsId) => void bus.setActiveTab(wsId)}
            onDispatchAction={handleDispatchAction}
            onUndo={(wsId) => bus.undo(wsId)}
            onRedo={(wsId) => bus.redo(wsId)}
            onResolveConflict={handleResolveConflict}
            onSubmitWorkspace={handleSubmitWorkspace}
          />
        )}

        {activeView === 'inbox' && (
          <ActionableInboxView
            drafts={workspaces}
            approvals={approvals}
            alerts={alerts}
            defaultTab={initialInboxTab}
            onResumeDraft={handleOpenWorkspace}
            onApproveChange={handleApproveChange}
            onRejectChange={handleRejectChange}
            onOpenAlertDraft={handleOpenAlertDraft}
          />
        )}

        {activeView === 'audit' && <ExecutionAuditView records={executions} />}
      </main>
    </div>
  );
}
