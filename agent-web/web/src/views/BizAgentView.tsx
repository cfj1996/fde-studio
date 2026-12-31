import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { A2UIFormPanel, type A2UIViewActionPayload } from '@fde/a2ui-kit';
import '@fde/a2ui-kit/styles.css';
import { AlertTriangle, SlidersHorizontal } from 'lucide-react';
import { BizSessionClient, createBizSessionClient } from '../api/bizSessionClient';
import type { AvailablePack, BizSessionState, OAuthStatus, PackCapabilities } from '../api/bizSessionTypes';
import { BizAgentTopBar, ComposerBar, deriveQuickPrompts } from '../components/biz/BizAgentBars';
import { MessageCardList } from '../components/chat/MessageCardList';
import { createBizSessionActions, isEmployeeUnauthorized } from './useBizSessionActions';
import '../styles/bizAgent.css';

const FALLBACK_PACK_ID = 'kp-mall';

export interface BizAgentViewProps {
  client?: BizSessionClient;
  packId?: string;
  mobileMode?: boolean;
  utilitySlot?: ReactNode;
  onUnauthorized?: () => void;
}

function readUrlPackId(): string {
  if (typeof window === 'undefined') return '';
  const params = new URLSearchParams(window.location.search);
  return (params.get('pack') ?? params.get('pack_id') ?? '').trim();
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

function useAvailablePacks(
  client: BizSessionClient,
  propPackId: string | undefined,
  onUnauthorized?: () => void,
) {
  const [availablePacks, setAvailablePacks] = useState<AvailablePack[]>([]);
  const [selectedPackId, setSelectedPackId] = useState<string>(() => readUrlPackId() || propPackId?.trim() || '');

  useEffect(() => {
    const trimmedProp = propPackId?.trim();
    if (trimmedProp && !readUrlPackId()) setSelectedPackId(trimmedProp);
  }, [propPackId]);

  useEffect(() => {
    let active = true;
    void client
      .listPacks()
      .then((packs) => {
        if (!active) return;
        setAvailablePacks(packs);
        setSelectedPackId((prev) => prev || packs[0]?.pack_id || FALLBACK_PACK_ID);
      })
      .catch((err) => {
        if (!active) return;
        if (isEmployeeUnauthorized(err)) {
          onUnauthorized?.();
          return;
        }
        setSelectedPackId((prev) => prev || FALLBACK_PACK_ID);
      });
    return () => { active = false; };
  }, [client, onUnauthorized]);

  return { availablePacks, selectedPackId, setSelectedPackId };
}

function useBizSessionBootstrap(
  client: BizSessionClient,
  packId: string,
  setSession: (s: BizSessionState | null) => void,
  setOAuthStatus: (o: OAuthStatus | null) => void,
  setCapabilities: (c: PackCapabilities | null) => void,
  setAlertMsg: (msg: string | null) => void,
  onUnauthorized?: () => void,
) {
  useEffect(() => {
    if (!packId) return;
    let active = true;
    const run = async () => {
      if (typeof window !== 'undefined') {
        const params = new URLSearchParams(window.location.search);
        const code = params.get('code');
        const state = params.get('state');
        if (code && state) {
          try {
            await client.exchangeOAuth(packId, { code, state, iss: params.get('iss') ?? '' });
            window.history.replaceState({}, '', window.location.pathname);
          } catch (err) {
            if (active) setAlertMsg(err instanceof Error ? err.message : 'OAuth 回调换取失败');
          }
        }
      }
      try {
        const [status, caps, created] = await Promise.all([
          client.getOAuthStatus(packId).catch(() => null),
          client.getCapabilities(packId).catch(() => null),
          client.createSession({ pack_id: packId }),
        ]);
        if (!active) return;
        if (status) setOAuthStatus(status);
        setCapabilities(caps);
        setSession(created);
      } catch (err) {
        if (!active) return;
        if (isEmployeeUnauthorized(err)) {
          onUnauthorized?.();
          return;
        }
        setAlertMsg(err instanceof Error ? err.message : '初始化业务会话失败');
      }
    };
    void run();
    return () => { active = false; };
  }, [client, packId, setAlertMsg, setCapabilities, setOAuthStatus, setSession, onUnauthorized]);
}

export function BizAgentView({
  client: providedClient,
  packId,
  mobileMode,
  utilitySlot,
  onUnauthorized,
}: BizAgentViewProps) {
  const client = useMemo(() => providedClient ?? createBizSessionClient({ mode: 'auto' }), [providedClient]);
  const mobile = useMobileViewport(mobileMode);
  const { availablePacks, selectedPackId, setSelectedPackId } = useAvailablePacks(client, packId, onUnauthorized);
  const [session, setSession] = useState<BizSessionState | null>(null);
  const [oauthStatus, setOAuthStatus] = useState<OAuthStatus | null>(null);
  const [capabilities, setCapabilities] = useState<PackCapabilities | null>(null);
  const [draftInput, setDraftInput] = useState('');
  const [busy, setBusy] = useState(false);
  const [confirmingToken, setConfirmingToken] = useState<string | null>(null);
  const [alertMsg, setAlertMsg] = useState<string | null>(null);
  const [sheetOpen, setSheetOpen] = useState(true);

  useBizSessionBootstrap(
    client, selectedPackId, setSession, setOAuthStatus, setCapabilities, setAlertMsg, onUnauthorized,
  );
  const actions = createBizSessionActions({
    client, packId: selectedPackId, session, setSession, setOAuthStatus,
    setAlertMsg, setBusy, setConfirmingToken, setSheetOpen, onUnauthorized,
  });

  const handleSelectPack = (nextPackId: string) => {
    if (!nextPackId || nextPackId === selectedPackId) return;
    setAlertMsg(null);
    setSession(null);
    setOAuthStatus(null);
    setCapabilities(null);
    setSelectedPackId(nextPackId);
  };

  const quickPrompts = useMemo(() => deriveQuickPrompts(capabilities), [capabilities]);
  const activeForm = !session?.degraded ? (session?.a2ui_form ?? null) : null;
  const surface = activeForm?.preferred_surface || 'side_panel';
  const showInlineForm = Boolean(activeForm && !mobile && surface === 'inline_card');
  const showDrawerForm = Boolean(activeForm && !showInlineForm && (!mobile || sheetOpen));
  const showDegradedFinish = Boolean(session?.degraded && session.active_draft_id && !session.fallback_prompt);

  const handleViewAction = (payload: A2UIViewActionPayload) => {
    void actions.runTurn({ content: payload.label, trigger_op_id: payload.opId, prefill: payload.prefill });
  };

  const formPanel = activeForm ? (
    <A2UIFormPanel
      form={activeForm} busy={busy} debounceMs={150}
      onPatchDraft={actions.patchDraft} onPatchRows={actions.patchDraftRows}
      onFinishDraft={actions.finishDraft} onQueryValueSet={actions.queryValueSet}
      onUploadMedia={actions.uploadMedia} onCancel={mobile ? () => setSheetOpen(false) : undefined}
    />
  ) : null;

  return (
    <div
      className={`biz-agent-shell${showDrawerForm ? ' has-form' : ''}${surface === 'hosted_view' ? ' is-hosted-view' : ''}${mobile ? ' is-mobile' : ''}`}
      data-testid="biz-agent-view"
      data-active-surface={activeForm ? surface : session?.degraded ? 'degraded' : 'none'}
    >
      <BizAgentTopBar
        session={session} oauthStatus={oauthStatus} packId={selectedPackId || FALLBACK_PACK_ID}
        availablePacks={availablePacks} mobile={mobile} utilitySlot={utilitySlot}
        onSelectPack={handleSelectPack}
        onToggleDegraded={(d) => void actions.toggleDegraded(d)}
        onStartOAuth={() => void actions.startOAuth()}
        onOpenSheet={() => setSheetOpen(true)}
      />
      {alertMsg && <div className="biz-alert-banner" role="alert"><AlertTriangle size={15} aria-hidden="true" /><span>{alertMsg}</span></div>}
      <div className="biz-agent-body">
        <section className="biz-chat-pane">
          <div className="biz-chat-scroll">
            <MessageCardList
              messages={session?.messages ?? []} confirmingToken={confirmingToken}
              onAuthorizeOAuth={() => void actions.startOAuth()}
              onSelectCandidate={(id, label) => void actions.runTurn({ content: label, select_candidate_id: id })}
              onQuickReply={(txt) => void actions.runTurn({ content: txt })}
              onConfirmToken={(tok) => void actions.confirmDraft(tok)}
              onTriggerRecommendation={(opId, title) => void actions.runTurn({ content: title, trigger_op_id: opId })}
              onTriggerViewAction={handleViewAction}
            />
            {showInlineForm && (
              <div className="biz-inline-form-card" data-testid="biz-inline-form-surface">{formPanel}</div>
            )}
          </div>
          <ComposerBar
            draftInput={draftInput} busy={busy} showDegradedFinish={showDegradedFinish}
            quickPrompts={quickPrompts}
            onChange={setDraftInput} onQuickPrompt={(txt) => void actions.runTurn({ content: txt })}
            onFinishDraft={() => void actions.finishDraft()}
            onSubmit={(e) => {
              e.preventDefault();
              if (!draftInput.trim()) return;
              const text = draftInput.trim();
              setDraftInput('');
              void actions.runTurn({ content: text });
            }}
          />
        </section>
        {showDrawerForm && (
          <div
            className={`biz-form-drawer${mobile ? ' is-sheet' : ''}${surface === 'hosted_view' ? ' is-hosted-view' : ''}`}
            data-testid={surface === 'hosted_view' ? 'biz-hosted-view-surface' : 'biz-side-panel-surface'}
          >
            {mobile && <div className="biz-sheet-handle"><SlidersHorizontal size={14} aria-hidden="true" /><span>移动端草稿抽屉</span></div>}
            {formPanel}
          </div>
        )}
      </div>
    </div>
  );
}
