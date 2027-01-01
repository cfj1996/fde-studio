import { useState } from 'react';
import {
  ConfirmDiffCard,
  ExecutionReceiptCard,
  type ApprovalPlanView,
  type ExecutionReceipt,
} from '@fde/a2ui-kit';
import { RefreshCw } from 'lucide-react';

export type InboxTabId = 'approver' | 'initiator' | 'done';

export interface InboxPanelProps {
  approverList: ApprovalPlanView[];
  initiatorList: ApprovalPlanView[];
  loading?: boolean;
  busyId?: string | null;
  error?: string | null;
  onRefresh: () => void;
  onApprove: (plan: ApprovalPlanView, comment?: string) => Promise<void>;
  onReject: (plan: ApprovalPlanView, reason: string) => Promise<void>;
  onRevise: (plan: ApprovalPlanView, fields: Record<string, unknown>, comment?: string) => Promise<void>;
  onReconcile: (plan: ApprovalPlanView) => Promise<void>;
  onWithdraw: (plan: ApprovalPlanView) => Promise<void>;
  onResumeOAuth: (plan: ApprovalPlanView) => Promise<void>;
}

const DONE_STATUSES = new Set(['executed', 'rejected', 'withdrawn', 'expired_by_upgrade']);

function extractReceipt(plan: ApprovalPlanView): ExecutionReceipt | null {
  if (plan.readback && typeof plan.readback === 'object' && 'steps' in plan.readback) {
    return plan.readback as ExecutionReceipt;
  }
  if (plan.status === 'executed' || plan.status === 'manual_review' || plan.audit_id) {
    return {
      approval_id: plan.approval_id,
      draft_id: plan.draft_id,
      status: plan.status,
      steps: [
        {
          op_id: plan.operation_id,
          title: plan.operation_title || plan.operation_id,
          status: plan.status === 'manual_review' ? 'unknown_outcome' : 'succeeded',
          readback_verified: plan.status === 'executed',
        },
      ],
      readback_verified: plan.status === 'executed',
      audit_id: plan.audit_id,
      data_source: plan.pack_title || plan.pack_id,
      executed_at: plan.updated_at || plan.created_at,
    };
  }
  return null;
}

export function InboxPanel({
  approverList,
  initiatorList,
  loading = false,
  busyId = null,
  error = null,
  onRefresh,
  onApprove,
  onReject,
  onRevise,
  onReconcile,
  onWithdraw,
  onResumeOAuth,
}: InboxPanelProps) {
  const [tab, setTab] = useState<InboxTabId>('approver');

  const pendingToApprove = approverList.filter((a) => !DONE_STATUSES.has(a.status));
  const activeInitiated = initiatorList.filter((a) => !DONE_STATUSES.has(a.status));
  const doneMap = new Map<string, ApprovalPlanView>();
  for (const item of [...approverList, ...initiatorList]) {
    if (DONE_STATUSES.has(item.status)) {
      doneMap.set(item.approval_id, item);
    }
  }
  const doneList = Array.from(doneMap.values());

  const activeItems =
    tab === 'approver' ? pendingToApprove : tab === 'initiator' ? activeInitiated : doneList;

  return (
    <div className="wb-stack" data-testid="inbox-panel">
      <div className="biz-inbox-tabs" role="tablist" aria-label="审批收件箱分类">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'approver'}
          className={`biz-chip-btn${tab === 'approver' ? ' is-active' : ''}`}
          onClick={() => setTab('approver')}
          data-testid="inbox-tab-approver"
        >
          待我审批 ({pendingToApprove.length})
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'initiator'}
          className={`biz-chip-btn${tab === 'initiator' ? ' is-active' : ''}`}
          onClick={() => setTab('initiator')}
          data-testid="inbox-tab-initiator"
        >
          我发起的 ({activeInitiated.length})
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'done'}
          className={`biz-chip-btn${tab === 'done' ? ' is-active' : ''}`}
          onClick={() => setTab('done')}
          data-testid="inbox-tab-done"
        >
          已完成 ({doneList.length})
        </button>
        <button
          type="button"
          className="biz-btn-secondary"
          disabled={loading}
          onClick={onRefresh}
          style={{ marginLeft: 'auto' }}
          data-testid="inbox-refresh-btn"
        >
          <RefreshCw size={13} aria-hidden="true" />
          <span>刷新</span>
        </button>
      </div>

      {error && (
        <div className="biz-alert-banner" role="alert">
          {error}
        </div>
      )}

      <div className="biz-inbox-body">
        {loading && activeItems.length === 0 ? (
          <div className="wb-muted">正在加载审批单…</div>
        ) : activeItems.length === 0 ? (
          <div className="wb-muted" data-testid="inbox-empty-state">
            当前分类下暂无审批单据。
          </div>
        ) : (
          activeItems.map((plan) => {
            const receipt = extractReceipt(plan);
            const isApproverMode = tab === 'approver' && plan.status === 'pending_approval';
            const mode = isApproverMode ? 'approval' : 'initiator_pending';
            const itemBusy = busyId === plan.approval_id;
            return (
              <div key={plan.approval_id} className="wb-stack" data-testid={`inbox-item-${plan.approval_id}`}>
                <ConfirmDiffCard
                  title={plan.summary_title || plan.operation_title || plan.operation_id}
                  subtitle={`审批单 ${plan.approval_id} · 发起人 ${plan.initiator_name || plan.initiator_user_id} · ${plan.pack_title || plan.pack_id}`}
                  rows={plan.diff ?? []}
                  hasHighRisk={Boolean(plan.has_high_risk || plan.diff?.some((r) => r.high_risk))}
                  mode={mode}
                  status={plan.status}
                  busy={itemBusy}
                  editableFields={plan.editable_fields}
                  decisionReason={plan.decision_reason}
                  onApprove={isApproverMode ? (comment) => onApprove(plan, comment) : undefined}
                  onReject={isApproverMode ? (reason) => onReject(plan, reason) : undefined}
                  onRevise={
                    isApproverMode && (plan.editable_fields?.length ?? 0) > 0
                      ? (fields, comment) => onRevise(plan, fields, comment)
                      : undefined
                  }
                  onWithdraw={
                    tab === 'initiator' && plan.status === 'pending_approval'
                      ? () => onWithdraw(plan)
                      : undefined
                  }
                  onResumeOAuth={
                    plan.status === 'oauth_pending' ? () => onResumeOAuth(plan) : undefined
                  }
                />
                {receipt && (
                  <ExecutionReceiptCard
                    receipt={receipt}
                    reconciling={itemBusy}
                    onReconcile={
                      plan.status === 'manual_review' ? () => onReconcile(plan) : undefined
                    }
                  />
                )}
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}
