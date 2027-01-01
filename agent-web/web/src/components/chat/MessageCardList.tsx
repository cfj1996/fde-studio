import {
  A2UIViewRenderer,
  ConfirmDiffCard,
  ExecutionReceiptCard,
  type A2UIViewActionPayload,
  type ApprovalPlanView,
  type TimelineMessage,
} from '@fde/a2ui-kit';
import {
  AlertCircle,
  KeyRound,
  ListChecks,
  MessageSquareText,
  PanelRightOpen,
} from 'lucide-react';
import {
  extractA2UIView,
  extractApprovalPayload,
  extractConfirmPayload,
  extractExecutionReceipt,
  extractMessageContent,
  type DisambiguateCandidate,
  type FallbackPrompt,
} from '../../views/timelineHelpers';
import { formatMessageTime, MarkdownText } from './MarkdownText';

export interface MessageCardListProps {
  messages: TimelineMessage[];
  confirmingToken?: string | null;
  busyApprovalId?: string | null;
  onAuthorizeOAuth: (packId?: string) => void;
  onSelectCandidate: (candidateId: string, label: string) => void;
  onQuickReply: (text: string) => void;
  onConfirmToken: (confirmToken: string) => void;
  onWithdrawApproval?: (plan: ApprovalPlanView) => void;
  onReconcileApproval?: (approvalId: string) => void;
  onResumeApprovalOAuth?: (plan: ApprovalPlanView) => void;
  onTriggerRecommendation: (opId: string, title: string) => void;
  onTriggerViewAction?: (payload: A2UIViewActionPayload) => void;
  onInspectViewInDrawer?: (view: import('@fde/a2ui-kit').A2UIView) => void;
  onResolveDraftConflict?: (action: 'park' | 'discard') => void;
}

function OAuthPromptCard({
  packId,
  onAuthorize,
}: {
  packId?: string;
  onAuthorize: (packId?: string) => void;
}) {
  return (
    <div className="biz-card biz-card-oauth" data-testid="oauth-prompt-card">
      <div className="biz-card-head">
        <KeyRound size={15} aria-hidden="true" />
        <strong>需要业务系统授权{packId ? `（${packId}）` : ''}</strong>
      </div>
      <p className="biz-card-desc">
        请先完成个人身份 OAuth 授权（凭证仅存服务端），授权完成后自动回到当前对话继续办理。
      </p>
      <button type="button" className="biz-btn-primary" onClick={() => onAuthorize(packId)}>
        去授权 / 重新授权
      </button>
    </div>
  );
}

function DisambiguateCard({
  candidates,
  onSelect,
}: {
  candidates: DisambiguateCandidate[];
  onSelect: (id: string, label: string) => void;
}) {
  return (
    <div className="biz-card biz-card-disambiguate" data-testid="disambiguate-card">
      <div className="biz-card-head">
        <ListChecks size={15} aria-hidden="true" />
        <strong>请选择目标对象或能力</strong>
      </div>
      <div className="biz-candidate-list">
        {candidates.map((cand) => (
          <button
            key={cand.id}
            type="button"
            className="biz-candidate-btn"
            onClick={() => onSelect(cand.id, cand.label)}
          >
            <div className="biz-candidate-label">{cand.label}</div>
            <div className="biz-candidate-fields">
              {Object.entries(cand.fields ?? {}).map(([k, v]) => (
                <span key={k} className="biz-meta-tag">{k}: {v}</span>
              ))}
            </div>
          </button>
        ))}
      </div>
    </div>
  );
}

function FallbackQuestionCard({
  prompt,
  onQuickReply,
}: {
  prompt: FallbackPrompt;
  onQuickReply: (text: string) => void;
}) {
  return (
    <div className="biz-card biz-card-fallback" data-testid="fallback-question-card">
      <div className="biz-card-head">
        <MessageSquareText size={15} aria-hidden="true" />
        <strong>补充信息 · {prompt.title}</strong>
      </div>
      {prompt.hint && <p className="biz-card-desc">{prompt.hint}</p>}
      {prompt.options && prompt.options.length > 0 && (
        <div className="biz-chip-list">
          {prompt.options.map((opt) => (
            <button key={opt} type="button" className="biz-chip-btn" onClick={() => onQuickReply(opt)}>
              {opt}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function MessageCardList({
  messages,
  confirmingToken,
  busyApprovalId,
  onAuthorizeOAuth,
  onSelectCandidate,
  onQuickReply,
  onConfirmToken,
  onWithdrawApproval,
  onReconcileApproval,
  onResumeApprovalOAuth,
  onTriggerRecommendation,
  onTriggerViewAction,
  onInspectViewInDrawer,
  onResolveDraftConflict,
}: MessageCardListProps) {
  return (
    <div className="biz-message-list" data-testid="biz-message-list">
      {messages.map((msg) => {
        if (msg.kind === 'topic_boundary') {
          return (
            <div
              key={msg.msg_id}
              className="biz-topic-divider"
              role="separator"
              data-testid="topic-boundary-divider"
            >
              <span>── 以上为历史，开始新话题 ──</span>
            </div>
          );
        }

        const content = extractMessageContent(msg);
        const timeLabel = formatMessageTime(msg.created_at);
        const candidates = (msg.payload?.candidates as DisambiguateCandidate[] | undefined) ?? undefined;
        const fallbackPrompt = (msg.payload?.fallback_prompt as FallbackPrompt | undefined) ?? undefined;
        const { confirm, superseded, executed } = extractConfirmPayload(msg);
        const approvalPlan = extractApprovalPayload(msg);
        const receipt = extractExecutionReceipt(msg);
        const a2uiView = extractA2UIView(msg);

        return (
          <article key={msg.msg_id} className={`biz-msg is-${msg.role}`}>
            {content && (
              <div className={`biz-bubble is-${msg.role}${msg.kind === 'error' ? ' is-error' : ''}`}>
                {msg.kind === 'error' && <AlertCircle size={14} aria-hidden="true" />}
                {msg.role === 'user' ? <span>{content}</span> : <MarkdownText content={content} />}
              </div>
            )}

            {msg.kind === 'oauth_prompt' && (
              <OAuthPromptCard packId={msg.pack_id} onAuthorize={onAuthorizeOAuth} />
            )}

            {msg.kind === 'disambiguate' && candidates && candidates.length > 0 && (
              <DisambiguateCard candidates={candidates} onSelect={onSelectCandidate} />
            )}

            {msg.kind === 'fallback_question' && fallbackPrompt && (
              <FallbackQuestionCard prompt={fallbackPrompt} onQuickReply={onQuickReply} />
            )}

            {msg.kind === 'draft_conflict' && onResolveDraftConflict && (
              <div className="biz-card" data-testid="draft-conflict-card">
                <div className="biz-card-head">
                  <strong>存在未提交草稿</strong>
                </div>
                <p className="biz-card-desc">请先选择挂起或放弃当前草稿，再继续新的跨包写入操作。</p>
                <div className="biz-chip-list">
                  <button
                    type="button"
                    className="biz-btn-primary"
                    onClick={() => onResolveDraftConflict('park')}
                  >
                    挂起当前草稿并继续
                  </button>
                  <button
                    type="button"
                    className="biz-btn-secondary"
                    onClick={() => onResolveDraftConflict('discard')}
                  >
                    放弃草稿并继续
                  </button>
                </div>
              </div>
            )}

            {msg.kind === 'confirm_diff' && confirm && (
              <ConfirmDiffCard
                title={confirm.summary_title}
                subtitle={`草稿 v${confirm.draft_revision}`}
                rows={confirm.rows ?? []}
                hasHighRisk={confirm.has_high_risk}
                mode="confirm"
                superseded={superseded}
                executed={executed}
                busy={confirmingToken === confirm.confirm_token}
                confirmToken={confirm.confirm_token}
                onConfirm={(tok) => onConfirmToken(tok || confirm.confirm_token)}
              />
            )}

            {msg.kind === 'approval_card' && approvalPlan && (
              <ConfirmDiffCard
                title={approvalPlan.summary_title || approvalPlan.operation_title || approvalPlan.operation_id}
                subtitle={`审批单 ${approvalPlan.approval_id} · ${approvalPlan.pack_title || approvalPlan.pack_id}`}
                rows={approvalPlan.diff ?? []}
                hasHighRisk={Boolean(approvalPlan.has_high_risk)}
                mode="initiator_pending"
                status={approvalPlan.status}
                busy={busyApprovalId === approvalPlan.approval_id}
                decisionReason={approvalPlan.decision_reason}
                onWithdraw={
                  approvalPlan.status === 'pending_approval' && onWithdrawApproval
                    ? () => onWithdrawApproval(approvalPlan)
                    : undefined
                }
                onResumeOAuth={
                  approvalPlan.status === 'oauth_pending' && onResumeApprovalOAuth
                    ? () => onResumeApprovalOAuth(approvalPlan)
                    : undefined
                }
              />
            )}

            {msg.kind === 'execution_report' && receipt && (
              <ExecutionReceiptCard
                receipt={receipt}
                reconciling={Boolean(receipt.approval_id && busyApprovalId === receipt.approval_id)}
                onReconcile={
                  receipt.approval_id && onReconcileApproval
                    ? () => onReconcileApproval(receipt.approval_id!)
                    : undefined
                }
                onRecommendationClick={(opId) => {
                  const matched = receipt.recommendations?.find((r) => r.op_id === opId);
                  onTriggerRecommendation(opId, matched?.title || matched?.reason || opId);
                }}
              />
            )}

            {msg.kind === 'a2ui_view' && a2uiView && (
              <div className="biz-card biz-card-a2ui-view" data-testid="a2ui-view-card">
                {onInspectViewInDrawer && (
                  <div className="biz-card-head">
                    <strong>{a2uiView.title || '业务视图'}</strong>
                    <button
                      type="button"
                      className="biz-btn-secondary"
                      onClick={() => onInspectViewInDrawer(a2uiView)}
                    >
                      <PanelRightOpen size={13} aria-hidden="true" />
                      <span>在右侧展开</span>
                    </button>
                  </div>
                )}
                <A2UIViewRenderer view={a2uiView} onAction={onTriggerViewAction} />
              </div>
            )}

            {timeLabel && (
              <div className="biz-msg-meta">
                {msg.pack_id ? `${msg.pack_id} · ` : ''}
                {timeLabel}
              </div>
            )}
          </article>
        );
      })}
    </div>
  );
}
