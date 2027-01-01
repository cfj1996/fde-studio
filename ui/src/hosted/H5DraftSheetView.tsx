import { useCallback, useEffect, useState } from 'react';
import {
  A2UIFormPanel,
  A2UIViewRenderer,
  AttachmentPrefillTrigger,
  ConfirmDiffCard,
  ExecutionReceiptCard,
  MobileBottomSheet,
  ProtocolApiError,
  type A2UIView,
  type A2UIViewActionPayload,
  type ConfirmMessagePayload,
  type DraftRowPatch,
  type EmployeeTimelineState,
  type ExecutionReceipt,
  type TimelineAttachmentRef,
  type TimelineClient,
  type TimelineMessage,
  type ValueSetQueryParams,
} from '@fde/a2ui-kit';
import { AlertTriangle, FileEdit } from 'lucide-react';
import { H5FollowUpBar } from './H5FollowUpBar';

export interface H5DraftSheetViewProps {
  draftId?: string;
  packId?: string;
  opId?: string;
  debounceMs?: number;
  timelineClient: TimelineClient;
  fetchImpl?: typeof fetch;
  onAuthRequired: () => void;
  onOAuthRequired: (packId: string) => void;
  onGoHome: () => void;
}

function findLatestByKind(messages: TimelineMessage[], kind: string): TimelineMessage | null {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    if (messages[i].kind === kind) return messages[i];
  }
  return null;
}

export function H5DraftSheetView({
  packId,
  opId,
  debounceMs = 150,
  timelineClient,
  fetchImpl,
  onAuthRequired,
  onOAuthRequired,
  onGoHome,
}: H5DraftSheetViewProps) {
  const [timeline, setTimeline] = useState<EmployeeTimelineState | null>(null);
  const [messages, setMessages] = useState<TimelineMessage[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [sheetOpen, setSheetOpen] = useState(true);
  const [attachments, setAttachments] = useState<TimelineAttachmentRef[]>([]);
  const [error, setError] = useState<string | null>(null);

  const handleErr = useCallback(
    (err: unknown) => {
      if (err instanceof ProtocolApiError) {
        if (err.status === 401) {
          onAuthRequired();
          return;
        }
        if (err.code === 'oauth_reconnect_required') {
          onOAuthRequired(packId || timeline?.active_draft_ref?.pack_id || '');
          return;
        }
      }
      setError(err instanceof Error ? err.message : '请求失败，请稍后重试');
    },
    [onAuthRequired, onOAuthRequired, packId, timeline?.active_draft_ref?.pack_id],
  );

  const refresh = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const page = await timelineClient.getTimeline({ limit: 30 });
      setTimeline(page.timeline);
      setMessages(page.messages ?? []);
      if (!page.timeline.a2ui_form && opId) {
        const started = await timelineClient.startRun({
          content: `执行操作 ${opId}`,
          pack_id: packId || undefined,
          trigger_op_id: opId,
          origin_channel: 'h5',
        });
        await timelineClient.subscribeRunStream(started.run_id, undefined, {
          onA2UIPatch: (ev) => {
            if (ev.data.a2ui_form) {
              setTimeline((prev) =>
                prev ? { ...prev, a2ui_form: ev.data.a2ui_form as EmployeeTimelineState['a2ui_form'] } : prev,
              );
            }
          },
          onFinal: (ev) => {
            if (ev.data.timeline) setTimeline(ev.data.timeline as EmployeeTimelineState);
            if (ev.data.message) {
              setMessages((prev) => [...prev, ev.data.message as TimelineMessage]);
            }
          },
        });
      }
    } catch (err) {
      handleErr(err);
    } finally {
      setLoading(false);
    }
  }, [handleErr, opId, packId, timelineClient]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const uploadPhoto = async (file: File): Promise<TimelineAttachmentRef> => {
    const fetcher = fetchImpl ?? fetch.bind(globalThis);
    const fd = new FormData();
    fd.append('file', file);
    const res = await fetcher('/api/v2/agent/timeline/attachments', {
      method: 'POST',
      credentials: 'include',
      body: fd,
    });
    if (!res.ok) throw new Error(`上传失败 (HTTP ${res.status})`);
    const data = (await res.json()) as Partial<TimelineAttachmentRef>;
    if (!data.asset_id) throw new Error('上传缺少 asset_id');
    return {
      asset_id: data.asset_id,
      filename: data.filename || file.name,
      mime: data.mime || file.type || 'image/jpeg',
      size: data.size ?? file.size,
      url: data.url,
    };
  };

  const handlePatchDraft = async (rev: number, aspect: string, values: Record<string, unknown>) => {
    try {
      const next = await timelineClient.patchDraft({
        expected_revision: rev,
        section_aspect: aspect,
        values,
      });
      setTimeline(next);
      return next.a2ui_form?.revision ?? next.active_draft_ref?.revision;
    } catch (err) {
      handleErr(err);
    }
  };

  const handlePatchRows = async (rev: number, patches: DraftRowPatch[]) => {
    try {
      const next = await timelineClient.patchDraft({ expected_revision: rev, patches });
      setTimeline(next);
      return next.a2ui_form?.revision ?? next.active_draft_ref?.revision;
    } catch (err) {
      handleErr(err);
    }
  };

  const handleFinishDraft = async () => {
    setBusy(true);
    setError(null);
    try {
      const next = await timelineClient.finishDraft();
      setTimeline(next);
      const page = await timelineClient.getTimeline({ limit: 30 });
      setMessages(page.messages ?? []);
      setSheetOpen(false);
    } catch (err) {
      handleErr(err);
    } finally {
      setBusy(false);
    }
  };

  const handleConfirm = async (token?: string) => {
    if (!token) return;
    setBusy(true);
    setError(null);
    try {
      const next = await timelineClient.confirmDraft(token);
      setTimeline(next);
      const page = await timelineClient.getTimeline({ limit: 30 });
      setMessages(page.messages ?? []);
    } catch (err) {
      handleErr(err);
    } finally {
      setBusy(false);
    }
  };

  const handleViewAction = (payload: A2UIViewActionPayload) => {
    setBusy(true);
    void timelineClient
      .startRun({
        content: payload.label,
        pack_id: packId || timeline?.active_draft_ref?.pack_id,
        trigger_op_id: payload.opId,
        prefill: payload.prefill,
        origin_channel: 'h5',
      })
      .then((started) =>
        timelineClient.subscribeRunStream(started.run_id, undefined, {
          onFinal: (ev) => {
            if (ev.data.timeline) setTimeline(ev.data.timeline as EmployeeTimelineState);
            if (ev.data.message) setMessages((prev) => [...prev, ev.data.message as TimelineMessage]);
          },
        }),
      )
      .catch(handleErr)
      .finally(() => setBusy(false));
  };

  if (loading) {
    return <div className="h5-loading">正在加载移动表单草稿…</div>;
  }

  const latestView = findLatestByKind(messages, 'a2ui_view')?.payload?.a2ui_view as A2UIView | undefined;
  const confirmMsg = findLatestByKind(messages, 'confirm_diff');
  const confirmPayload = confirmMsg?.payload?.confirm as ConfirmMessagePayload | undefined;
  const receipt = findLatestByKind(messages, 'execution_report')?.payload?.execution_report as
    | ExecutionReceipt
    | undefined;
  const activeForm = timeline?.a2ui_form ?? null;

  return (
    <div className="h5-home-stack" data-testid="h5-draft-view">
      {error && (
        <div className="h5-alert is-danger" role="alert">
          <AlertTriangle size={15} aria-hidden="true" />
          <span>{error}</span>
        </div>
      )}

      {latestView && (
        <section className="h5-card" data-testid="hosted-view-section">
          <A2UIViewRenderer view={latestView} onAction={handleViewAction} />
        </section>
      )}

      {activeForm && !sheetOpen && (
        <section className="h5-card">
          <button
            type="button"
            className="h5-btn-primary h5-btn-full"
            onClick={() => setSheetOpen(true)}
            data-testid="reopen-draft-sheet-btn"
          >
            <FileEdit size={15} aria-hidden="true" />
            <span>继续填写移动表单</span>
          </button>
        </section>
      )}

      {activeForm && (
        <MobileBottomSheet
          open={sheetOpen}
          title={activeForm.sections[0]?.title || '业务填单草稿'}
          subtitle={`草稿 v${activeForm.revision}`}
          onClose={() => setSheetOpen(false)}
          footer={
            <button
              type="button"
              className="h5-btn-primary h5-btn-full"
              disabled={busy}
              onClick={() => void handleFinishDraft()}
              data-testid="sheet-submit-draft-btn"
            >
              {activeForm.submit_action || '完成填写'}
            </button>
          }
        >
          <div className="h5-home-stack">
            <AttachmentPrefillTrigger
              attachments={attachments}
              disabled={busy}
              uploadLabel="+ 拍照 / 上传单据预填"
              onUpload={uploadPhoto}
              onAttachmentsChange={setAttachments}
              onExtractPrefill={async (items) => {
                await timelineClient.startRun({
                  content: `请识别附件并预填当前表单`,
                  attachments: items,
                  pack_id: packId || timeline?.active_draft_ref?.pack_id,
                  origin_channel: 'h5',
                });
              }}
            />
            <A2UIFormPanel
              form={activeForm}
              busy={busy}
              debounceMs={debounceMs}
              onPatchDraft={handlePatchDraft}
              onPatchRows={handlePatchRows}
              onFinishDraft={handleFinishDraft}
              onQueryValueSet={(_q: ValueSetQueryParams) =>
                Promise.resolve({ items: [], total: 0, has_more: false })
              }
              onUploadMedia={async (_ch, file) => {
                const ref = await uploadPhoto(file);
                return { asset_id: ref.asset_id, url: ref.url ?? '', name: ref.filename };
              }}
            />
          </div>
        </MobileBottomSheet>
      )}

      {confirmPayload && (
        <ConfirmDiffCard
          title={confirmPayload.summary_title}
          subtitle={`草稿 v${confirmPayload.draft_revision}`}
          rows={confirmPayload.rows ?? []}
          hasHighRisk={confirmPayload.has_high_risk}
          mode="confirm"
          superseded={Boolean(confirmMsg?.payload?.confirm_superseded)}
          executed={Boolean(confirmMsg?.payload?.confirm_executed)}
          busy={busy}
          confirmToken={confirmPayload.confirm_token}
          onConfirm={(tok) => handleConfirm(tok || confirmPayload.confirm_token)}
        />
      )}

      {receipt && <ExecutionReceiptCard receipt={receipt} />}

      {!activeForm && !confirmPayload && !receipt && !latestView && (
        <section className="h5-card">
          <p className="h5-card-desc">当前暂无进行中的表单草稿。</p>
          <button type="button" className="h5-btn-secondary h5-btn-full" onClick={onGoHome}>
            返回待办首页
          </button>
        </section>
      )}

      <H5FollowUpBar
        contextLabel={timeline?.active_draft_ref?.pack_title || packId}
        busy={busy}
        onAskReadOnly={async (q) => {
          const started = await timelineClient.startRun({
            content: q,
            pack_id: packId || timeline?.active_draft_ref?.pack_id,
            origin_channel: 'h5',
          });
          let reply = '已同步至您的时间线。';
          await timelineClient.subscribeRunStream(started.run_id, undefined, {
            onFinal: (ev) => {
              const m = ev.data.message as { content?: string } | undefined;
              if (m?.content) reply = m.content;
            },
          });
          return reply;
        }}
      />
    </div>
  );
}
