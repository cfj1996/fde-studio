import { useEffect, useRef, useState, type ReactNode } from 'react';
import {
  A2UIFormPanel,
  A2UIViewRenderer,
  type A2UIViewActionPayload,
  type ApprovalClient,
  type TimelineClient,
} from '@fde/a2ui-kit';
import '@fde/a2ui-kit/styles.css';
import { AlertTriangle, ChevronUp, SlidersHorizontal, X } from 'lucide-react';
import { InboxDrawer } from '../components/biz/InboxDrawer';
import { LiveRunStatusBar } from '../components/biz/LiveRunStatusBar';
import { TimelineComposer } from '../components/biz/TimelineComposer';
import { TimelineTopBar } from '../components/biz/TimelineTopBar';
import { MessageCardList } from '../components/chat/MessageCardList';
import { useSingleTimeline } from './useSingleTimeline';
import '../styles/bizAgent.css';

export interface BizAgentViewProps {
  timelineClient?: TimelineClient;
  approvalClient?: ApprovalClient;
  mobileMode?: boolean;
  utilitySlot?: ReactNode;
  onUnauthorized?: () => void;
  onCountsChange?: (counts: { pendingApproval: number; oauthConnected: number }) => void;
  onVoiceTranscribe?: () => Promise<string> | string;
}

function useMobileViewport(override?: boolean): boolean {
  const [narrow, setNarrow] = useState(() => (typeof window !== 'undefined' ? window.innerWidth <= 768 : false));
  useEffect(() => {
    if (override !== undefined || typeof window === 'undefined') return;
    const onResize = () => setNarrow(window.innerWidth <= 768);
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, [override]);
  return override ?? narrow;
}

export function BizAgentView({
  timelineClient,
  approvalClient,
  mobileMode,
  utilitySlot,
  onUnauthorized,
  onCountsChange,
  onVoiceTranscribe,
}: BizAgentViewProps) {
  const mobile = useMobileViewport(mobileMode);
  const [inboxOpen, setInboxOpen] = useState(false);
  const scrollEndRef = useRef<HTMLDivElement | null>(null);

  const tl = useSingleTimeline({
    timelineClient,
    approvalClient,
    onUnauthorized,
    onCountsChange,
  });

  useEffect(() => {
    scrollEndRef.current?.scrollIntoView?.({ behavior: 'smooth' });
  }, [tl.messages.length, tl.thinkingText]);

  const activeForm = tl.timeline?.a2ui_form ?? null;
  const surface = activeForm?.preferred_surface || 'side_panel';
  const showInlineForm = Boolean(activeForm && !mobile && surface === 'inline_card');
  const showDrawerForm = Boolean((activeForm && !showInlineForm && (!mobile || tl.sheetOpen)) || tl.artifactView);
  const activeContextLabel = tl.timeline?.active_draft_ref
    ? `${tl.timeline.active_draft_ref.pack_title || tl.timeline.active_draft_ref.pack_id} · 草稿 v${tl.timeline.active_draft_ref.revision}`
    : null;

  const handleViewAction = (payload: A2UIViewActionPayload) => {
    void tl.sendMessage(payload.label, { trigger_op_id: payload.opId, prefill: payload.prefill });
  };

  const formPanel = activeForm ? (
    <A2UIFormPanel
      form={activeForm}
      busy={tl.busy}
      debounceMs={150}
      onPatchDraft={tl.patchDraft}
      onPatchRows={tl.patchDraftRows}
      onFinishDraft={tl.finishDraft}
      onQueryValueSet={tl.queryValueSet}
      onUploadMedia={async (_ch, file) => {
        const ref = await tl.uploadAttachment(file);
        return { asset_id: ref.asset_id, url: ref.url ?? '', name: ref.filename };
      }}
      onCancel={mobile ? () => tl.setSheetOpen(false) : undefined}
    />
  ) : null;

  return (
    <div
      className={`biz-agent-shell${showDrawerForm ? ' has-form' : ''}${surface === 'hosted_view' ? ' is-hosted-view' : ''}${mobile ? ' is-mobile' : ''}`}
      data-testid="biz-agent-view"
      data-active-surface={activeForm ? surface : tl.artifactView ? 'artifact_view' : 'none'}
    >
      <TimelineTopBar
        activeContextLabel={activeContextLabel}
        pendingApprovalCount={tl.pendingApprovalCount}
        activeDraftCount={tl.activeDraftCount}
        hasActiveForm={Boolean(activeForm)}
        mobile={mobile}
        busy={tl.busy}
        utilitySlot={utilitySlot}
        onOpenInbox={() => {
          setInboxOpen(true);
          void tl.refreshInbox();
        }}
        onStartNewTopic={() => void tl.startNewTopic()}
        onOpenFormSheet={() => tl.setSheetOpen(true)}
      />

      {tl.topicResetConfirmOpen && (
        <div className="biz-topic-prompt" role="alertdialog" data-testid="topic-reset-draft-prompt">
          <span>当前存在未提交草稿，开启新话题前请选择如何处理：</span>
          <div className="biz-chip-list">
            <button
              type="button"
              className="biz-btn-primary"
              onClick={() => void tl.startNewTopic({ park_draft: true })}
              data-testid="topic-reset-park-btn"
            >
              挂起草稿并开启新话题
            </button>
            <button
              type="button"
              className="biz-btn-secondary"
              onClick={() => void tl.startNewTopic({ discard_draft: true })}
              data-testid="topic-reset-discard-btn"
            >
              放弃草稿并开启新话题
            </button>
            <button
              type="button"
              className="biz-btn-secondary"
              onClick={() => tl.setTopicResetConfirmOpen(false)}
            >
              取消
            </button>
          </div>
        </div>
      )}

      {tl.alertMsg && (
        <div className="biz-alert-banner" role="alert">
          <AlertTriangle size={15} aria-hidden="true" />
          <span>{tl.alertMsg}</span>
        </div>
      )}

      <div className="biz-agent-body">
        <section className="biz-chat-pane">
          <div className="biz-chat-scroll" data-testid="timeline-scroll-container">
            {tl.hasMore && (
              <div className="biz-load-older-bar">
                <button
                  type="button"
                  className="biz-btn-secondary"
                  disabled={tl.loadingOlder}
                  onClick={() => void tl.loadOlder()}
                  data-testid="load-older-btn"
                >
                  <ChevronUp size={14} aria-hidden="true" />
                  <span>{tl.loadingOlder ? '正在加载更早历史…' : '加载更早历史消息'}</span>
                </button>
              </div>
            )}

            <MessageCardList
              messages={tl.messages}
              confirmingToken={tl.confirmingToken}
              busyApprovalId={tl.busyApprovalId}
              onAuthorizeOAuth={(p) => void tl.startOAuth(p)}
              onSelectCandidate={(id, label) =>
                void tl.sendMessage(label, { select_candidate_id: id })
              }
              onQuickReply={(txt) => void tl.sendMessage(txt)}
              onConfirmToken={(tok) => void tl.confirmDraft(tok)}
              onWithdrawApproval={(plan) => void tl.withdrawPlan(plan)}
              onReconcileApproval={(id) => void tl.reconcileById(id)}
              onResumeApprovalOAuth={(plan) => void tl.resumeApprovalOAuth(plan)}
              onTriggerRecommendation={(opId, title) =>
                void tl.sendMessage(title, { trigger_op_id: opId })
              }
              onTriggerViewAction={handleViewAction}
              onInspectViewInDrawer={(v) => tl.setArtifactView(v)}
              onResolveDraftConflict={(action) =>
                void tl.sendMessage(tl.lastUserPromptRef.current || '继续处理', {
                  draft_action: action,
                })
              }
            />

            {showInlineForm && (
              <div className="biz-inline-form-card" data-testid="biz-inline-form-surface">
                {formPanel}
              </div>
            )}

            {tl.activeRunId && (
              <LiveRunStatusBar
                runId={tl.activeRunId}
                thinkingText={tl.thinkingText}
                toolSteps={tl.toolSteps}
                canceling={tl.cancelingRun}
                onCancel={() => void tl.cancelRun()}
              />
            )}
            <div ref={scrollEndRef} />
          </div>

          <TimelineComposer
            draftInput={tl.draftInput}
            busy={tl.busy}
            streaming={Boolean(tl.activeRunId)}
            quickSkills={tl.quickSkills}
            attachments={tl.attachments}
            onChange={tl.setDraftInput}
            onSend={(text, opts) => void tl.sendMessage(text, opts)}
            onCancelRun={() => void tl.cancelRun()}
            onStartNewTopic={() => void tl.startNewTopic()}
            onFinishDraft={() => void tl.finishDraft()}
            onAttachmentsChange={tl.setAttachments}
            onUploadAttachment={tl.uploadAttachment}
            onExtractPrefill={async (items) => {
              const names = items.map((i) => i.filename).join('、');
              await tl.sendMessage(`请从已上传附件（${names}）提取字段并预填表单`);
            }}
            onVoiceTranscribe={onVoiceTranscribe}
          />
        </section>

        {showDrawerForm && (
          <div
            className={`biz-form-drawer${mobile ? ' is-sheet' : ''}${surface === 'hosted_view' ? ' is-hosted-view' : ''}`}
            data-testid={surface === 'hosted_view' ? 'biz-hosted-view-surface' : 'biz-side-panel-surface'}
          >
            {mobile && (
              <div className="biz-sheet-handle">
                <SlidersHorizontal size={14} aria-hidden="true" />
                <span>移动端草稿抽屉</span>
              </div>
            )}
            {tl.artifactView && !activeForm ? (
              <div className="a2ui-form-panel" data-testid="artifact-view-drawer">
                <div className="a2ui-panel-header">
                  <strong>{tl.artifactView.title || '数据视图'}</strong>
                  <button
                    type="button"
                    className="biz-btn-secondary"
                    onClick={() => tl.setArtifactView(null)}
                  >
                    <X size={13} aria-hidden="true" />
                    <span>收起</span>
                  </button>
                </div>
                <div className="a2ui-panel-body">
                  <A2UIViewRenderer view={tl.artifactView} onAction={handleViewAction} />
                </div>
              </div>
            ) : (
              formPanel
            )}
          </div>
        )}
      </div>

      <InboxDrawer
        open={inboxOpen}
        onClose={() => setInboxOpen(false)}
        approverList={tl.approverList}
        initiatorList={tl.initiatorList}
        loading={tl.inboxLoading}
        busyId={tl.busyApprovalId}
        error={tl.inboxError}
        onRefresh={() => void tl.refreshInbox()}
        onApprove={tl.approvePlan}
        onReject={tl.rejectPlan}
        onRevise={tl.revisePlan}
        onReconcile={tl.reconcilePlan}
        onWithdraw={tl.withdrawPlan}
        onResumeOAuth={tl.resumeApprovalOAuth}
      />
    </div>
  );
}
