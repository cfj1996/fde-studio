import { useCallback, useState } from 'react';
import type { ApprovalClient, ApprovalPlanView } from '@fde/a2ui-kit';

export interface UseInboxApprovalsOptions {
  approvalClient: ApprovalClient;
  onAfterMutation?: () => Promise<void> | void;
}

export function useInboxApprovals({
  approvalClient,
  onAfterMutation,
}: UseInboxApprovalsOptions) {
  const [approverList, setApproverList] = useState<ApprovalPlanView[]>([]);
  const [initiatorList, setInitiatorList] = useState<ApprovalPlanView[]>([]);
  const [pendingApprovalCount, setPendingApprovalCount] = useState(0);
  const [inboxLoading, setInboxLoading] = useState(false);
  const [busyApprovalId, setBusyApprovalId] = useState<string | null>(null);
  const [inboxError, setInboxError] = useState<string | null>(null);

  const refreshInbox = useCallback(async () => {
    setInboxLoading(true);
    setInboxError(null);
    try {
      const [asApprover, asInitiator] = await Promise.all([
        approvalClient.listApprovals('approver').catch(() => ({
          approvals: [] as ApprovalPlanView[],
          inbox_summary: { pending_approval_count: 0, active_draft_count: 0 },
        })),
        approvalClient.listApprovals('initiator').catch(() => ({
          approvals: [] as ApprovalPlanView[],
          inbox_summary: { pending_approval_count: 0, active_draft_count: 0 },
        })),
      ]);
      setApproverList(asApprover.approvals);
      setInitiatorList(asInitiator.approvals);
      const pending = asApprover.approvals.filter((a) => a.status === 'pending_approval').length;
      setPendingApprovalCount(pending);
    } catch (err) {
      setInboxError(err instanceof Error ? err.message : '加载待办审批失败');
    } finally {
      setInboxLoading(false);
    }
  }, [approvalClient]);

  const runMutation = useCallback(
    async (approvalId: string, fn: () => Promise<ApprovalPlanView>) => {
      setBusyApprovalId(approvalId);
      setInboxError(null);
      try {
        await fn();
        await Promise.all([refreshInbox(), onAfterMutation?.()]);
      } catch (err) {
        setInboxError(err instanceof Error ? err.message : '审批操作失败');
      } finally {
        setBusyApprovalId(null);
      }
    },
    [onAfterMutation, refreshInbox],
  );

  return {
    approverList,
    initiatorList,
    pendingApprovalCount,
    setPendingApprovalCount,
    inboxLoading,
    busyApprovalId,
    inboxError,
    refreshInbox,
    approvePlan: (plan: ApprovalPlanView, comment?: string) =>
      runMutation(plan.approval_id, () =>
        approvalClient.approvePlan(plan.approval_id, {
          expected_plan_digest: plan.plan_digest,
          reason: comment,
        }),
      ),
    rejectPlan: (plan: ApprovalPlanView, reason: string) =>
      runMutation(plan.approval_id, () => approvalClient.rejectPlan(plan.approval_id, reason)),
    revisePlan: (plan: ApprovalPlanView, fields: Record<string, unknown>, comment?: string) =>
      runMutation(plan.approval_id, () =>
        approvalClient.revisePlan(plan.approval_id, fields, comment, plan.plan_digest),
      ),
    reconcilePlan: (plan: ApprovalPlanView) =>
      runMutation(plan.approval_id, () => approvalClient.reconcilePlan(plan.approval_id)),
    reconcileById: (id: string) =>
      runMutation(id, () => approvalClient.reconcilePlan(id)),
    withdrawPlan: (plan: ApprovalPlanView) =>
      runMutation(plan.approval_id, () => approvalClient.withdrawPlan(plan.approval_id)),
    resumeApprovalOAuth: (plan: ApprovalPlanView) =>
      runMutation(plan.approval_id, () => approvalClient.resumeAfterOAuth(plan.approval_id)),
  };
}
