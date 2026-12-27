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
          <h2 style={{ margin: 0, fontSize: 18 }}>Actionable Inbox</h2>
          <div className="fde-muted">
            Zero-chat entry point for unfinished drafts, frozen read-only approvals, and proactive patrol alerts.
          </div>
        </div>
      </div>

      <div className="fde-tabs" role="tablist" aria-label="Actionable Inbox Tabs">
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'drafts'}
          className="fde-tab"
          onClick={() => setActiveTab('drafts')}
        >
          <FileEdit size={14} />
          My Drafts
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
          Pending My Approval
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
          Proactive Alert Inbox
          <Badge tone={alerts.length > 0 ? 'danger' : 'neutral'}>{alerts.length}</Badge>
        </button>
      </div>

      {/* Tab 1: My Drafts */}
      {activeTab === 'drafts' && (
        <div className="fde-stack" data-testid="inbox-tab-drafts">
          {drafts.length === 0 ? (
            <EmptyState
              title="No active drafts"
              description="Uncommitted workspaces will appear here automatically so you can resume across desktop and mobile."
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
                      {diffCount > 0 && <Badge tone="warning">{diffCount} pending changes</Badge>}
                    </div>
                    <div className="fde-muted" style={{ marginTop: 3 }}>
                      Workspace <span className="fde-mono">{ws.workspaceId}</span> · Pack {ws.packVersion} · Updated {ws.updatedAt}
                    </div>
                  </div>
                  <button
                    type="button"
                    className="fde-btn fde-btn-primary fde-btn-sm"
                    onClick={() => onResumeDraft(ws.workspaceId)}
                  >
                    Resume Editing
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
              title="No pending approvals"
              description="High-risk changes routed by CEL approval policies will appear here with frozen read-only snapshots."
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
                        Frozen Surface Visual Verification (Read-Only)
                      </span>
                      <Badge tone="purple">
                        <Lock size={11} />
                        Immutable Snapshot · {activeApproval.packVersion}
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
              title="No proactive alerts"
              description="Cron and Webhook patrol triggers will pre-open drafts and deliver actionable cards here."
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
                    Trigger <span className="fde-mono">{alert.triggerId}</span> · {alert.createdAt}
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
        title="Reject Staged Change"
        message="Rejecting this change cancels execution and records your audit reason in PostgreSQL."
        tone="danger"
        confirmLabel="Reject Change"
        requireReason
        reasonPlaceholder="Explain why this change is rejected..."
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
