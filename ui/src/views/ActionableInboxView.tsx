import { useState } from 'react';
import { BellRing, FileEdit, Lock, ShieldCheck } from 'lucide-react';
import type { AlertItem, ApprovalItem, WorkspaceState } from '../types/a2ui';
import {
  ApprovalCard,
  Badge,
  ConfirmModal,
  EmptyState,
  computeStructuredDiff,
} from '../catalog';
import { A2UISurfaceRenderer } from '../renderer/A2UISurfaceRenderer';
import { useI18n } from '../i18n';

export type InboxTab = 'drafts' | 'approvals' | 'alerts';

export interface ActionableInboxViewProps {
  drafts: WorkspaceState[];
  approvals: ApprovalItem[];
  alerts: AlertItem[];
  defaultTab?: InboxTab;
  onResumeDraft: (workspaceId: string) => void;
  onApproveChange: (changeId: string) => void;
  onRejectChange: (changeId: string, reason?: string) => void;
  onOpenAlertDraft: (alert: AlertItem) => void;
}

export function ActionableInboxView({
  drafts,
  approvals,
  alerts,
  defaultTab = 'drafts',
  onResumeDraft,
  onApproveChange,
  onRejectChange,
  onOpenAlertDraft,
}: ActionableInboxViewProps) {
  const { t } = useI18n();
  const [activeTab, setActiveTab] = useState<InboxTab>(defaultTab);
  const [selectedApprovalId, setSelectedApprovalId] = useState<string | null>(
    approvals[0]?.changeId ?? null,
  );
  const [rejectTargetId, setRejectTargetId] = useState<string | null>(null);

  const pendingApprovals = approvals.filter((a) => a.status === 'pending' || a.status === 'guardrail_blocked');
  const activeApproval =
    approvals.find((a) => a.changeId === selectedApprovalId) ?? approvals[0] ?? null;

  return (
    <div className="fde-stack" data-testid="view-actionable-inbox">
      <div className="fde-row-between">
        <div>
          <h2 style={{ margin: 0, fontSize: 18 }}>{t('inbox.title')}</h2>
          <div className="fde-muted">
            {t('inbox.subtitle')}
          </div>
        </div>
      </div>

      <div className="fde-tabs" role="tablist" aria-label={t('inbox.tabsAria')}>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'drafts'}
          className="fde-tab"
          onClick={() => setActiveTab('drafts')}
        >
          <FileEdit size={14} />
          {t('inbox.tabDrafts')}
          <Badge tone="neutral">{drafts.length}</Badge>
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'approvals'}
          className="fde-tab"
          onClick={() => setActiveTab('approvals')}
        >
          <ShieldCheck size={14} />
          {t('inbox.tabApprovals')}
          <Badge tone={pendingApprovals.length > 0 ? 'warning' : 'neutral'}>
            {pendingApprovals.length}
          </Badge>
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'alerts'}
          className="fde-tab"
          onClick={() => setActiveTab('alerts')}
        >
          <BellRing size={14} />
          {t('inbox.tabAlerts')}
          <Badge tone={alerts.length > 0 ? 'danger' : 'neutral'}>{alerts.length}</Badge>
        </button>
      </div>

      {/* Tab 1: My Drafts */}
      {activeTab === 'drafts' && (
        <div className="fde-stack" data-testid="inbox-tab-drafts">
          {drafts.length === 0 ? (
            <EmptyState
              title={t('inbox.draftsEmptyTitle')}
              description={t('inbox.draftsEmptyDesc')}
            />
          ) : (
            drafts.map((ws) => {
              const diffCount = computeStructuredDiff(ws.baseSnapshot, ws.draftState).length;
              return (
                <div key={ws.workspaceId} className="fde-card fde-row-between">
                  <div>
                    <div className="fde-row">
                      <span style={{ fontWeight: 600 }}>{ws.title}</span>
                      <Badge tone="info">{ws.namespace}</Badge>
                      <Badge tone="neutral">v{ws.version}</Badge>
                      {diffCount > 0 && (
                        <Badge tone="warning">{t('inbox.pendingChanges', { count: diffCount })}</Badge>
                      )}
                    </div>
                    <div className="fde-muted" style={{ marginTop: 3 }}>
                      {t('inbox.draftMeta', {
                        workspaceId: ws.workspaceId,
                        packVersion: ws.packVersion,
                        updatedAt: ws.updatedAt,
                      })}
                    </div>
                  </div>
                  <button
                    type="button"
                    className="fde-btn fde-btn-primary fde-btn-sm"
                    onClick={() => onResumeDraft(ws.workspaceId)}
                  >
                    {t('inbox.resumeEditing')}
                  </button>
                </div>
              );
            })
          )}
        </div>
      )}

      {/* Tab 2: Pending My Approval (Frozen Read-Only Snapshot) */}
      {activeTab === 'approvals' && (
        <div className="fde-stack" data-testid="inbox-tab-approvals">
          {approvals.length === 0 ? (
            <EmptyState
              title={t('inbox.approvalsEmptyTitle')}
              description={t('inbox.approvalsEmptyDesc')}
            />
          ) : (
            <>
              <div className="fde-row">
                {approvals.map((item) => (
                  <button
                    key={item.changeId}
                    type="button"
                    className={`fde-btn fde-btn-sm ${
                      activeApproval?.changeId === item.changeId ? 'fde-btn-primary' : ''
                    }`}
                    onClick={() => setSelectedApprovalId(item.changeId)}
                  >
                    <Lock size={12} />
                    {item.title}
                  </button>
                ))}
              </div>

              {activeApproval && (
                <div className="fde-stack" data-testid="frozen-approval-review">
                  <ApprovalCard
                    approval={activeApproval}
                    frozenReadOnly
                    onApprove={onApproveChange}
                    onReject={(id) => setRejectTargetId(id)}
                  />
                  {/* Render exact same A2UI surface in strictly frozen read-only mode */}
                  <div className="fde-card fde-stack">
                    <div className="fde-row-between">
                      <span style={{ fontWeight: 600, fontSize: 13 }}>
                        {t('inbox.frozenVisualTitle')}
                      </span>
                      <Badge tone="purple">
                        <Lock size={11} />
                        {t('inbox.immutableSnapshot', { packVersion: activeApproval.packVersion })}
                      </Badge>
                    </div>
                    <A2UISurfaceRenderer
                      surface={{ ...activeApproval.surface, readOnly: true }}
                      baseSnapshot={activeApproval.baseSnapshot}
                      draftState={activeApproval.frozenSnapshot}
                      workspaceId={activeApproval.workspaceId}
                      ownerId={activeApproval.requester}
                      readOnly
                    />
                  </div>
                </div>
              )}
            </>
          )}
        </div>
      )}

      {/* Tab 3: Proactive Alert Inbox */}
      {activeTab === 'alerts' && (
        <div className="fde-stack" data-testid="inbox-tab-alerts">
          {alerts.length === 0 ? (
            <EmptyState
              title={t('inbox.alertsEmptyTitle')}
              description={t('inbox.alertsEmptyDesc')}
            />
          ) : (
            alerts.map((alert) => (
              <div key={alert.alertId} className="fde-card fde-row-between">
                <div className="fde-stack" style={{ gap: 4 }}>
                  <div className="fde-row">
                    <Badge
                      tone={
                        alert.severity === 'critical'
                          ? 'danger'
                          : alert.severity === 'warning'
                            ? 'warning'
                            : 'info'
                      }
                    >
                      {alert.severity.toUpperCase()}
                    </Badge>
                    <span style={{ fontWeight: 600 }}>{alert.title}</span>
                    <Badge tone="neutral">{alert.namespace}</Badge>
                  </div>
                  <div style={{ fontSize: 13, color: 'var(--fde-text-secondary)' }}>{alert.summary}</div>
                  <div className="fde-muted">
                    {t('inbox.triggerLabel', { triggerId: alert.triggerId, createdAt: alert.createdAt })}
                  </div>
                </div>
                <button
                  type="button"
                  className="fde-btn fde-btn-primary fde-btn-sm"
                  onClick={() => onOpenAlertDraft(alert)}
                >
                  {alert.suggestedAction}
                </button>
              </div>
            ))
          )}
        </div>
      )}

      <ConfirmModal
        open={Boolean(rejectTargetId)}
        title={t('inbox.rejectTitle')}
        message={t('inbox.rejectMessage')}
        tone="danger"
        confirmLabel={t('inbox.rejectConfirm')}
        requireReason
        reasonPlaceholder={t('inbox.rejectPlaceholder')}
        onConfirm={(reason) => {
          if (rejectTargetId) {
            onRejectChange(rejectTargetId, reason);
          }
          setRejectTargetId(null);
        }}
        onCancel={() => setRejectTargetId(null)}
      />
    </div>
  );
}
