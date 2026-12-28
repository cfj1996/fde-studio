import { useMemo, useState } from 'react';
import { GitCompareArrows, Redo2, RefreshCw, Undo2, Wifi, WifiOff } from 'lucide-react';
import type { AtomicAction, WorkspaceState } from '../types/a2ui';
import type { ConnectionStatus, VersionConflictEvent } from '../bus/stateBusClient';
import type { AssetClientLike } from '../bus/assetClient';
import type { CustomWidgetComponent } from '../sandbox/CustomWidgetSlot';
import {
  ActionFooter,
  AlertBanner,
  Badge,
  ConfirmModal,
  DetailDrawer,
  DiffViewer,
  EmptyState,
  computeStructuredDiff,
} from '../catalog';
import { A2UISurfaceRenderer } from '../renderer/A2UISurfaceRenderer';
import { useI18n } from '../i18n';
import type { RestrictedWidgetSDK } from '../types/a2ui';

export interface CollaborativeWorkspaceViewProps {
  workspaces: WorkspaceState[];
  connectionStatus?: ConnectionStatus;
  conflict?: VersionConflictEvent;
  undoCount?: number;
  redoCount?: number;
  assetClient?: AssetClientLike;
  customWidgets?: Record<string, CustomWidgetComponent>;
  getWidgetSdk?: (workspaceId: string) => RestrictedWidgetSDK;
  onSelectTab: (workspaceId: string) => void;
  onDispatchAction: (workspaceId: string, action: Omit<AtomicAction, 'baseVersion'>) => void | Promise<void>;
  onUndo: (workspaceId: string) => void;
  onRedo: (workspaceId: string) => void;
  onResolveConflict?: (workspaceId: string, strategy: 'accept_server' | 'rebase_local') => void;
  onSubmitWorkspace?: (workspace: WorkspaceState) => void;
}

export function CollaborativeWorkspaceView({
  workspaces,
  connectionStatus = 'connected',
  conflict,
  undoCount = 0,
  redoCount = 0,
  assetClient,
  customWidgets,
  getWidgetSdk,
  onSelectTab,
  onDispatchAction,
  onUndo,
  onRedo,
  onResolveConflict,
  onSubmitWorkspace,
}: CollaborativeWorkspaceViewProps) {
  const { t } = useI18n();
  const [diffDrawerOpen, setDiffDrawerOpen] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  const activeWorkspace = useMemo(
    () => workspaces.find((w) => w.isActive) ?? workspaces[0],
    [workspaces],
  );

  const diffs = useMemo(
    () =>
      activeWorkspace
        ? computeStructuredDiff(activeWorkspace.baseSnapshot, activeWorkspace.draftState)
        : [],
    [activeWorkspace],
  );

  if (!activeWorkspace) {
    return (
      <div data-testid="view-collaborative-workspace">
        <EmptyState
          title={t('workspace.emptyTitle')}
          description={t('workspace.emptyDesc')}
        />
      </div>
    );
  }

  const hardGuardrailBlocks = (activeWorkspace.guardrails ?? []).filter(
    (g) => !g.passed && g.severity === 'hard_block',
  );
  const hasConflict = Boolean(conflict && conflict.workspaceId === activeWorkspace.workspaceId);
  const canSubmit = !activeWorkspace.surface.readOnly && !hasConflict && hardGuardrailBlocks.length === 0;

  const handleDispatch = async (action: Omit<AtomicAction, 'baseVersion'>) => {
    setActionError(null);
    try {
      await onDispatchAction(activeWorkspace.workspaceId, action);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t('workspace.actionRejectedFallback'));
    }
  };

  return (
    <div className="fde-stack" data-testid="view-collaborative-workspace">
      {/* Multi-Tab Bar enforcing single isActive focus */}
      <div className="fde-row-between">
        <div className="fde-tabs" role="tablist" aria-label={t('workspace.tabsAria')} style={{ flex: 1 }}>
          {workspaces.map((ws) => {
            const wsDiffCount = computeStructuredDiff(ws.baseSnapshot, ws.draftState).length;
            return (
              <button
                key={ws.workspaceId}
                type="button"
                role="tab"
                aria-selected={ws.isActive}
                data-workspace-tab={ws.workspaceId}
                className="fde-tab"
                onClick={() => onSelectTab(ws.workspaceId)}
              >
                <span>{ws.title}</span>
                <Badge tone={ws.isActive ? 'info' : 'neutral'}>v{ws.version}</Badge>
                {wsDiffCount > 0 && <Badge tone="warning">{wsDiffCount}</Badge>}
              </button>
            );
          })}
        </div>

        <div className="fde-row">
          <Badge tone={connectionStatus === 'connected' ? 'success' : 'warning'}>
            {connectionStatus === 'connected' ? <Wifi size={11} /> : <WifiOff size={11} />}
            {t(`status.${connectionStatus}`)}
          </Badge>
          <button
            type="button"
            className="fde-btn fde-btn-sm"
            aria-label={t('common.undo')}
            disabled={undoCount === 0 || activeWorkspace.surface.readOnly}
            onClick={() => onUndo(activeWorkspace.workspaceId)}
          >
            <Undo2 size={13} />
            {t('workspace.undoBtn', { count: undoCount })}
          </button>
          <button
            type="button"
            className="fde-btn fde-btn-sm"
            aria-label={t('common.redo')}
            disabled={redoCount === 0 || activeWorkspace.surface.readOnly}
            onClick={() => onRedo(activeWorkspace.workspaceId)}
          >
            <Redo2 size={13} />
            {t('workspace.redoBtn', { count: redoCount })}
          </button>
          <button
            type="button"
            className="fde-btn fde-btn-sm"
            onClick={() => setDiffDrawerOpen(true)}
          >
            <GitCompareArrows size={13} />
            {t('workspace.diffBtn', { count: diffs.length })}
          </button>
        </div>
      </div>

      {/* Optimistic Version Conflict (409) Banner */}
      {hasConflict && conflict && (
        <AlertBanner
          tone="danger"
          title={t('workspace.conflictTitle', {
            localVersion: conflict.localVersion,
            serverVersion: conflict.serverVersion,
          })}
          description={conflict.message}
        >
          <div className="fde-row">
            <button
              type="button"
              className="fde-btn fde-btn-sm"
              onClick={() => onResolveConflict?.(activeWorkspace.workspaceId, 'accept_server')}
            >
              <RefreshCw size={12} />
              {t('workspace.acceptServer', { serverVersion: conflict.serverVersion })}
            </button>
            <button
              type="button"
              className="fde-btn fde-btn-primary fde-btn-sm"
              onClick={() => onResolveConflict?.(activeWorkspace.workspaceId, 'rebase_local')}
            >
              {t('workspace.rebaseLocal', { serverVersion: conflict.serverVersion })}
            </button>
          </div>
        </AlertBanner>
      )}

      {actionError && (
        <AlertBanner
          tone="danger"
          title={t('workspace.actionRejectedTitle')}
          description={actionError}
          onDismiss={() => setActionError(null)}
        />
      )}

      {/* Declarative A2UI Surface Renderer */}
      <A2UISurfaceRenderer
        surface={activeWorkspace.surface}
        baseSnapshot={activeWorkspace.baseSnapshot}
        draftState={activeWorkspace.draftState}
        workspaceId={activeWorkspace.workspaceId}
        ownerId={activeWorkspace.ownerId}
        guardrails={activeWorkspace.guardrails}
        assetClient={assetClient}
        customWidgets={customWidgets}
        widgetSdk={getWidgetSdk?.(activeWorkspace.workspaceId)}
        onDispatchAction={handleDispatch}
      />

      {/* Sticky Action Footer */}
      <ActionFooter
        version={activeWorkspace.version}
        dirtyCount={diffs.length}
        blockedReason={
          hasConflict
            ? t('workspace.blockedConflict')
            : hardGuardrailBlocks.length > 0
              ? t('workspace.blockedGuardrails', { count: hardGuardrailBlocks.length })
              : undefined
        }
        statusNote={t('workspace.pinnedStatus', {
          packVersion: activeWorkspace.packVersion,
          surfaceVersion: activeWorkspace.surfaceVersion,
        })}
        actions={[
          {
            id: 'inspect-diff',
            label: t('workspace.reviewDiff', { count: diffs.length }),
            variant: 'secondary',
            onClick: () => setDiffDrawerOpen(true),
          },
          {
            id: 'submit-stage',
            label: t('workspace.stageSubmit'),
            variant: 'primary',
            disabled: !canSubmit,
            onClick: () => setConfirmOpen(true),
          },
        ]}
      />

      <DetailDrawer
        open={diffDrawerOpen}
        title={t('workspace.diffDrawerTitle', { title: activeWorkspace.title })}
        subtitle={t('workspace.diffDrawerSubtitle', {
          workspaceId: activeWorkspace.workspaceId,
          version: activeWorkspace.version,
        })}
        onClose={() => setDiffDrawerOpen(false)}
      >
        <DiffViewer
          baseSnapshot={activeWorkspace.baseSnapshot}
          draftState={activeWorkspace.draftState}
        />
      </DetailDrawer>

      <ConfirmModal
        open={confirmOpen}
        title={t('workspace.confirmTitle')}
        message={t('workspace.confirmMessage', {
          count: diffs.length,
          title: activeWorkspace.title,
          version: activeWorkspace.version,
        })}
        confirmLabel={t('workspace.confirmBtn')}
        onConfirm={() => {
          setConfirmOpen(false);
          onSubmitWorkspace?.(activeWorkspace);
        }}
        onCancel={() => setConfirmOpen(false)}
      />
    </div>
  );
}
