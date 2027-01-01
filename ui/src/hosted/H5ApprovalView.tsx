import { useCallback, useEffect, useState } from 'react';
import {
  ConfirmDiffCard,
  ExecutionReceiptCard,
  ProtocolApiError,
  type ApprovalClient,
  type ApprovalPlanView,
  type ExecutionReceipt,
  type TimelineClient,
} from '@fde/a2ui-kit';
import { AlertTriangle, ArrowLeft, ShieldAlert } from 'lucide-react';
import { H5FollowUpBar } from './H5FollowUpBar';

export interface H5ApprovalViewProps {
  approvalId: string;
  approvalClient: ApprovalClient;
  timelineClient: TimelineClient;
  onAuthRequired: () => void;
  onStartOAuth: (packId: string, resumeApprovalId: string) => void;
  onGoHome: () => void;
  onVoiceTranscript?: () => Promise<string> | string;
}

function buildReceipt(plan: ApprovalPlanView): ExecutionReceipt | null {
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

export function H5ApprovalView({
  approvalId,
  approvalClient,
  timelineClient,
  onAuthRequired,
  onStartOAuth,
  onGoHome,
  onVoiceTranscript,
}: H5ApprovalViewProps) {
  const [plan, setPlan] = useState<ApprovalPlanView | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [forbidden, setForbidden] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadApproval = useCallback(async () => {
    setLoading(true);
    setError(null);
    setForbidden(false);
    try {
      const loaded = await approvalClient.getApproval(approvalId);
      setPlan(loaded);
    } catch (err) {
      if (err instanceof ProtocolApiError) {
        if (err.status === 401) {
          onAuthRequired();
          return;
        }
        if (err.status === 403 || err.status === 404) {
          setForbidden(true);
          return;
        }
      }
      setError(err instanceof Error ? err.message : '加载审批单失败');
    } finally {
      setLoading(false);
    }
  }, [approvalClient, approvalId, onAuthRequired]);

  useEffect(() => {
    void loadApproval();
  }, [loadApproval]);

  const runAction = async (fn: () => Promise<ApprovalPlanView>) => {
    setBusy(true);
    setError(null);
    try {
      const updated = await fn();
      setPlan(updated);
    } catch (err) {
      if (err instanceof ProtocolApiError && err.status === 401) {
        onAuthRequired();
        return;
      }
      setError(err instanceof Error ? err.message : '审批操作失败');
    } finally {
      setBusy(false);
    }
  };

  const handleReadOnlyFollowUp = async (question: string): Promise<string> => {
    const started = await timelineClient.startRun({
      content: `[只读追问·审批单 ${approvalId}] ${question}`,
      pack_id: plan?.pack_id,
      origin_channel: 'h5',
    });
    let answer = '';
    await timelineClient.subscribeRunStream(started.run_id, undefined, {
      onFinal: (ev) => {
        const msg = ev.data.message as { content?: string; payload?: { content?: string } } | undefined;
        answer = msg?.content || msg?.payload?.content || '已完成只读查询，结果已同步至您的时间线。';
      },
      onThinking: (ev) => {
        if (!answer && typeof ev.data.delta === 'string') {
          answer = ev.data.delta;
        }
      },
    });
    return answer || '已收到只读查询结果。';
  };

  if (loading) {
    return <div className="h5-loading">正在加载独立脱敏审批单…</div>;
  }

  if (forbidden) {
    return (
      <section className="h5-card" data-testid="h5-approval-forbidden">
        <div className="h5-card-head">
          <ShieldAlert size={18} aria-hidden="true" />
          <h2 className="h5-card-title">无权查看此审批单</h2>
        </div>
        <p className="h5-card-desc">
          该独立审批视图严格遵循租户与审批人权限边界，仅发起人或指定审批人可访问。
        </p>
        <button type="button" className="h5-btn-secondary h5-btn-full" onClick={onGoHome}>
          <ArrowLeft size={14} aria-hidden="true" />
          <span>返回我的待办</span>
        </button>
      </section>
    );
  }

  if (!plan) {
    return (
      <section className="h5-card">
        <div className="h5-alert is-danger" role="alert">
          <AlertTriangle size={15} aria-hidden="true" />
          <span>{error || '未找到审批单'}</span>
        </div>
      </section>
    );
  }

  const receipt = buildReceipt(plan);

  return (
    <div className="h5-home-stack" data-testid="h5-approval-view">
      {error && (
        <div className="h5-alert is-danger" role="alert">
          <AlertTriangle size={15} aria-hidden="true" />
          <span>{error}</span>
        </div>
      )}

      <ConfirmDiffCard
        title={plan.summary_title || plan.operation_title || plan.operation_id}
        subtitle={`审批单 ${plan.approval_id} · 发起人 ${plan.initiator_name || plan.initiator_user_id} · ${plan.pack_title || plan.pack_id}`}
        rows={plan.diff ?? []}
        hasHighRisk={Boolean(plan.has_high_risk || plan.diff?.some((r) => r.high_risk))}
        mode="approval"
        status={plan.status}
        busy={busy}
        editableFields={plan.editable_fields}
        decisionReason={plan.decision_reason}
        onApprove={(comment) =>
          runAction(() =>
            approvalClient.approvePlan(plan.approval_id, {
              expected_plan_digest: plan.plan_digest,
              reason: comment,
            }),
          )
        }
        onReject={(reason) => runAction(() => approvalClient.rejectPlan(plan.approval_id, reason))}
        onRevise={
          (plan.editable_fields?.length ?? 0) > 0
            ? (fields, comment) =>
                runAction(() =>
                  approvalClient.revisePlan(plan.approval_id, fields, comment, plan.plan_digest),
                )
            : undefined
        }
        onResumeOAuth={
          plan.status === 'oauth_pending'
            ? () => onStartOAuth(plan.pack_id, plan.approval_id)
            : undefined
        }
      />

      {receipt && (
        <ExecutionReceiptCard
          receipt={receipt}
          reconciling={busy}
          onReconcile={
            plan.status === 'manual_review'
              ? () => runAction(() => approvalClient.reconcilePlan(plan.approval_id))
              : undefined
          }
        />
      )}

      <H5FollowUpBar
        contextLabel={plan.pack_title || plan.pack_id}
        busy={busy}
        onAskReadOnly={handleReadOnlyFollowUp}
        onVoiceTranscript={onVoiceTranscript}
      />
    </div>
  );
}
