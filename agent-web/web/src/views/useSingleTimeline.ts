import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  createApprovalClient,
  createTimelineClient,
  ProtocolApiError,
  type A2UIView,
  type ApprovalClient,
  type DraftRowPatch,
  type EmployeeTimelineState,
  type PackCatalogSummary,
  type TimelineAttachmentRef,
  type TimelineClient,
  type TimelineMessage,
  type ValueSetQueryParams,
} from '@fde/a2ui-kit';
import {
  deriveQuickSkillsFromPacks,
  loadSavedComposerDraft,
  persistComposerDraft,
  uploadTimelineAttachment,
} from './timelineHelpers';
import { useInboxApprovals } from './useInboxApprovals';
import { useTimelineSseRun } from './useTimelineSseRun';

export interface UseSingleTimelineOptions {
  timelineClient?: TimelineClient;
  approvalClient?: ApprovalClient;
  onUnauthorized?: () => void;
  onCountsChange?: (counts: { pendingApproval: number; oauthConnected: number }) => void;
}

export function useSingleTimeline({
  timelineClient: providedTimeline,
  approvalClient: providedApproval,
  onUnauthorized,
  onCountsChange,
}: UseSingleTimelineOptions) {
  const timelineClient = useMemo(
    () => providedTimeline ?? createTimelineClient(),
    [providedTimeline],
  );
  const approvalClient = useMemo(
    () => providedApproval ?? createApprovalClient(),
    [providedApproval],
  );

  const [timeline, setTimeline] = useState<EmployeeTimelineState | null>(null);
  const [messages, setMessages] = useState<TimelineMessage[]>([]);
  const [hasMore, setHasMore] = useState(false);
  const [nextBeforeSeq, setNextBeforeSeq] = useState<number | undefined>(undefined);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [packs, setPacks] = useState<PackCatalogSummary[]>([]);

  const [draftInput, setDraftInputState] = useState<string>(() => loadSavedComposerDraft());
  const [attachments, setAttachments] = useState<TimelineAttachmentRef[]>([]);
  const [busy, setBusy] = useState(false);
  const [alertMsg, setAlertMsg] = useState<string | null>(null);
  const [confirmingToken, setConfirmingToken] = useState<string | null>(null);
  const [topicResetConfirmOpen, setTopicResetConfirmOpen] = useState(false);
  const [artifactView, setArtifactView] = useState<A2UIView | null>(null);
  const [sheetOpen, setSheetOpen] = useState(true);
  const lastUserPromptRef = useRef<string>('');

  const setDraftInput = useCallback((val: string) => {
    setDraftInputState(val);
    persistComposerDraft(val);
  }, []);

  const handleApiError = useCallback(
    async (err: unknown) => {
      if (err instanceof ProtocolApiError) {
        if (err.status === 401 && err.code === 'unauthorized') {
          onUnauthorized?.();
          return;
        }
        if (err.code === 'draft_revision_conflict') {
          setAlertMsg('检测到草稿版本冲突（409），已自动同步最新草稿，请核对后继续。');
          const refreshed = await timelineClient.getTimeline({ limit: 50 }).catch(() => null);
          if (refreshed) {
            setTimeline(refreshed.timeline);
            setMessages(refreshed.messages);
          }
          return;
        }
      }
      setAlertMsg(err instanceof Error ? err.message : '请求失败，请稍后重试');
    },
    [onUnauthorized, timelineClient],
  );

  const loadTimeline = useCallback(async () => {
    try {
      if (typeof window !== 'undefined') {
        const sp = new URLSearchParams(window.location.search);
        const code = sp.get('code');
        const state = sp.get('state');
        const packId = sp.get('pack_id') || sp.get('pack') || '';
        if (code && state && packId) {
          await timelineClient
            .exchangeOAuth(packId, { code, state, iss: sp.get('iss') ?? '' })
            .catch((e) => setAlertMsg(e instanceof Error ? e.message : 'OAuth 回调换取失败'));
          window.history.replaceState({}, '', window.location.pathname);
        }
      }
      const [page, packList] = await Promise.all([
        timelineClient.getTimeline({ limit: 50 }),
        timelineClient.listPacks().catch(() => [] as PackCatalogSummary[]),
      ]);
      setTimeline(page.timeline);
      setMessages(page.messages ?? []);
      setHasMore(Boolean(page.has_more));
      setNextBeforeSeq(page.next_before_seq);
      setPacks(packList);
      return page;
    } catch (err) {
      await handleApiError(err);
      return null;
    }
  }, [handleApiError, timelineClient]);

  const inbox = useInboxApprovals({ approvalClient, onAfterMutation: async () => { await loadTimeline(); } });

  const appendMessage = useCallback((msg: TimelineMessage) => {
    setMessages((prev) => (prev.some((m) => m.msg_id === msg.msg_id) ? prev : [...prev, msg]));
  }, []);

  const sse = useTimelineSseRun({
    timelineClient,
    onTimelineUpdate: setTimeline,
    onAppendMessage: appendMessage,
    onArtifactView: setArtifactView,
    onFormOpened: () => setSheetOpen(true),
    onStreamFinished: () => void inbox.refreshInbox(),
    onError: handleApiError,
    onAlert: setAlertMsg,
  });

  useEffect(() => {
    void loadTimeline();
    void inbox.refreshInbox();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loadTimeline]);

  useEffect(() => {
    const oauthConnected = packs.filter((p) => p.oauth_connected).length;
    onCountsChange?.({ pendingApproval: inbox.pendingApprovalCount, oauthConnected });
  }, [packs, inbox.pendingApprovalCount, onCountsChange]);

  const loadOlder = useCallback(async () => {
    if (!hasMore || !nextBeforeSeq || loadingOlder) return;
    setLoadingOlder(true);
    try {
      const page = await timelineClient.getTimeline({ before_seq: nextBeforeSeq, limit: 50 });
      setMessages((prev) => {
        const seen = new Set(prev.map((m) => m.msg_id));
        const older = (page.messages ?? []).filter((m) => !seen.has(m.msg_id));
        return [...older, ...prev];
      });
      setHasMore(Boolean(page.has_more));
      setNextBeforeSeq(page.next_before_seq);
    } catch (err) {
      await handleApiError(err);
    } finally {
      setLoadingOlder(false);
    }
  }, [handleApiError, hasMore, loadingOlder, nextBeforeSeq, timelineClient]);

  const sendMessage = useCallback(
    async (
      content: string,
      opts?: {
        trigger_op_id?: string;
        pack_id?: string;
        select_candidate_id?: string;
        prefill?: Record<string, unknown>;
        draft_action?: 'park' | 'discard';
      },
    ) => {
      setBusy(true);
      setAlertMsg(null);
      lastUserPromptRef.current = content;
      const currentAttachments = attachments;
      setAttachments([]);

      appendMessage({
        msg_id: `local_u_${Date.now()}`,
        seq: (messages[messages.length - 1]?.seq ?? 0) + 1,
        role: 'user',
        kind: 'text',
        content,
        attachments: currentAttachments.length > 0 ? currentAttachments : undefined,
        created_at: new Date().toISOString(),
      });

      try {
        await sse.executeRun({
          content,
          pack_id: opts?.pack_id,
          trigger_op_id: opts?.trigger_op_id,
          select_candidate_id: opts?.select_candidate_id,
          prefill: opts?.prefill,
          draft_action: opts?.draft_action,
          attachments: currentAttachments.length > 0 ? currentAttachments : undefined,
          origin_channel: 'web',
        });
      } finally {
        setBusy(false);
      }
    },
    [appendMessage, attachments, messages, sse],
  );

  const startNewTopic = useCallback(
    async (opts?: { park_draft?: boolean; discard_draft?: boolean }) => {
      setAlertMsg(null);
      try {
        const res = await timelineClient.resetTopic({
          ...opts,
          expected_version: timeline?.version,
        });
        setTimeline(res.timeline);
        appendMessage(res.boundary_message);
        setTopicResetConfirmOpen(false);
      } catch (err) {
        if (err instanceof ProtocolApiError && (err.status === 409 || err.code === 'active_draft_exists')) {
          setTopicResetConfirmOpen(true);
          return;
        }
        await handleApiError(err);
      }
    },
    [appendMessage, handleApiError, timeline?.version, timelineClient],
  );

  const patchDraft = useCallback(
    async (expectedRevision: number, aspect: string, values: Record<string, unknown>) => {
      try {
        const next = await timelineClient.patchDraft({ expected_revision: expectedRevision, section_aspect: aspect, values });
        setTimeline(next);
        return next.a2ui_form?.revision ?? next.active_draft_ref?.revision;
      } catch (err) {
        await handleApiError(err);
      }
    },
    [handleApiError, timelineClient],
  );

  const patchDraftRows = useCallback(
    async (expectedRevision: number, patches: DraftRowPatch[]) => {
      try {
        const next = await timelineClient.patchDraft({ expected_revision: expectedRevision, patches });
        setTimeline(next);
        return next.a2ui_form?.revision ?? next.active_draft_ref?.revision;
      } catch (err) {
        await handleApiError(err);
      }
    },
    [handleApiError, timelineClient],
  );

  const finishDraft = useCallback(async () => {
    setBusy(true);
    try {
      setTimeline(await timelineClient.finishDraft());
      const page = await timelineClient.getTimeline({ limit: 50 });
      setMessages(page.messages);
      void inbox.refreshInbox();
    } catch (err) {
      await handleApiError(err);
    } finally {
      setBusy(false);
    }
  }, [handleApiError, inbox, timelineClient]);

  const confirmDraft = useCallback(
    async (token: string) => {
      setConfirmingToken(token);
      try {
        setTimeline(await timelineClient.confirmDraft(token));
        const page = await timelineClient.getTimeline({ limit: 50 });
        setMessages(page.messages);
        void inbox.refreshInbox();
      } catch (err) {
        await handleApiError(err);
      } finally {
        setConfirmingToken(null);
      }
    },
    [handleApiError, inbox, timelineClient],
  );

  const startOAuth = useCallback(
    async (packId?: string) => {
      const targetPack = packId || timeline?.active_draft_ref?.pack_id || packs[0]?.pack_id || '';
      if (!targetPack) return;
      try {
        const uri =
          typeof window !== 'undefined'
            ? `${window.location.origin}/agent/oauth/callback?pack_id=${encodeURIComponent(targetPack)}`
            : '/agent/oauth/callback';
        const started = await timelineClient.startOAuth(targetPack, uri);
        if (typeof window !== 'undefined') window.location.assign(started.authorize_url);
      } catch (err) {
        await handleApiError(err);
      }
    },
    [handleApiError, packs, timeline?.active_draft_ref?.pack_id, timelineClient],
  );

  const quickSkills = useMemo(() => deriveQuickSkillsFromPacks(packs), [packs]);

  return {
    timeline,
    messages,
    hasMore,
    loadingOlder,
    packs,
    quickSkills,
    activeDraftCount: timeline?.active_draft_ref ? 1 : 0,
    ...inbox,
    ...sse,
    draftInput,
    setDraftInput,
    attachments,
    setAttachments,
    busy,
    alertMsg,
    setAlertMsg,
    confirmingToken,
    topicResetConfirmOpen,
    setTopicResetConfirmOpen,
    artifactView,
    setArtifactView,
    sheetOpen,
    setSheetOpen,
    lastUserPromptRef,
    loadOlder,
    sendMessage,
    startNewTopic,
    patchDraft,
    patchDraftRows,
    finishDraft,
    confirmDraft,
    startOAuth,
    uploadAttachment: (file: File) => uploadTimelineAttachment(file),
    queryValueSet: (_params: ValueSetQueryParams) =>
      Promise.resolve({ items: [], total: 0, has_more: false }),
  };
}
