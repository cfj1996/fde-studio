import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { AlertTriangle, CheckCircle2, KeyRound, Layers, Send, ShieldCheck, SlidersHorizontal } from 'lucide-react';
import { BizApiError, BizSessionClient, createBizSessionClient } from '../api/bizSessionClient';
import type { BizSessionState, OAuthStatus } from '../api/bizSessionTypes';
import { A2UIFormPanel } from '../components/a2ui/A2UIFormPanel';
import { MessageCardList } from '../components/chat/MessageCardList';
import '../styles/bizAgent.css';

export interface BizAgentViewProps {
  client?: BizSessionClient;
  packId?: string;
  mobileMode?: boolean;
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

function useBizSessionBootstrap(
  client: BizSessionClient,
  packId: string,
  setSession: (s: BizSessionState) => void,
  setOAuthStatus: (o: OAuthStatus) => void,
  setAlertMsg: (msg: string | null) => void,
) {
  useEffect(() => {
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
      const [status, created] = await Promise.all([
        client.getOAuthStatus(packId).catch(() => null),
        client.createSession({ pack_id: packId }),
      ]);
      if (!active) return;
      if (status) setOAuthStatus(status);
      setSession(created);
    };
    void run();
    return () => { active = false; };
  }, [client, packId, setAlertMsg, setOAuthStatus, setSession]);
}

function useBizSessionActions(
  client: BizSessionClient,
  packId: string,
  session: BizSessionState | null,
  setSession: (s: BizSessionState) => void,
  setOAuthStatus: (o: OAuthStatus) => void,
  setAlertMsg: (msg: string | null) => void,
  setBusy: (b: boolean) => void,
  setConfirmingToken: (t: string | null) => void,
  setSheetOpen: (open: boolean) => void,
) {
  const handleError = async (err: unknown) => {
    if (err instanceof BizApiError && err.code === 'draft_revision_conflict' && session) {
      setAlertMsg('检测到草稿版本冲突（409），已自动同步最新草稿版本，请核对后继续。');
      const fresh = await client.getSession(session.session_id).catch(() => null);
      if (fresh) setSession(fresh);
      return;
    }
    if (err instanceof BizApiError && err.code === 'oauth_reconnect_required') {
      setOAuthStatus({ pack_id: packId, connected: false, status: 'expired' });
      setAlertMsg('业务平台授权已失效（401），请点击「重新授权」恢复。');
      return;
    }
    setAlertMsg(err instanceof Error ? err.message : '请求失败，请稍后重试');
  };

  const runTurn = async (req: { content: string; select_candidate_id?: string; trigger_op_id?: string }) => {
    if (!session) return;
    setBusy(true); setAlertMsg(null);
    try {
      const next = await client.sendMessage(session.session_id, req);
      setSession(next);
      if (next.a2ui_form) setSheetOpen(true);
    } catch (err) { await handleError(err); } finally { setBusy(false); }
  };

  const startOAuth = async () => {
    setAlertMsg(null);
    try {
      const uri = typeof window !== 'undefined' ? `${window.location.origin}/agent/oauth/callback` : '/agent/oauth/callback';
      const started = await client.startOAuth(packId, uri);
      if (client.getActiveMode() === 'demo') {
        setOAuthStatus(await client.exchangeOAuth(packId, { code: `demo_${packId}`, state: started.state, iss: 'https://kp-mall.demo' }));
        if (session) setSession(await client.getSession(session.session_id));
      } else if (typeof window !== 'undefined') window.location.assign(started.authorize_url);
    } catch (err) { await handleError(err); }
  };

  const patchDraft = async (aspect: string, values: Record<string, unknown>, expectedRevision: number) => {
    if (!session) return;
    setAlertMsg(null);
    try { setSession(await client.patchDraft(session.session_id, { expected_revision: expectedRevision, section_aspect: aspect, values })); }
    catch (err) { await handleError(err); }
  };

  const finishDraft = async () => {
    if (!session) return;
    setBusy(true); setAlertMsg(null);
    try { setSession(await client.finishDraft(session.session_id)); }
    catch (err) { await handleError(err); } finally { setBusy(false); }
  };

  const confirmDraft = async (token: string) => {
    if (!session) return;
    setConfirmingToken(token); setAlertMsg(null);
    try { setSession(await client.confirmDraft(session.session_id, token)); }
    catch (err) { await handleError(err); } finally { setConfirmingToken(null); }
  };

  const toggleDegraded = async (nextDegraded: boolean) => {
    if (!session) return;
    setAlertMsg(null);
    try { setSession(await client.setSessionMode(session.session_id, nextDegraded)); }
    catch (err) { await handleError(err); }
  };

  return { runTurn, startOAuth, patchDraft, finishDraft, confirmDraft, toggleDegraded };
}

interface TopBarProps {
  session: BizSessionState | null; oauthStatus: OAuthStatus | null; packId: string; mobile: boolean;
  onToggleDegraded: (nextDegraded: boolean) => void; onStartOAuth: () => void; onOpenSheet: () => void;
}

function BizAgentTopBar({
  session, oauthStatus, packId, mobile, onToggleDegraded, onStartOAuth, onOpenSheet,
}: TopBarProps) {
  const slotLabel = session?.slot === 'prod' ? '正式版' : '候选验收版';
  const needsAuth = Boolean(session?.oauth_required || (oauthStatus && !oauthStatus.connected));
  return (
    <header className="biz-topbar">
      <div className="biz-topbar-left">
        <span className="biz-pack-name">{session?.pack_id ?? packId}</span>
        <span className="biz-meta-tag">v{session?.pack_version || '0.2.1'}</span>
        <span className={`biz-pill ${session?.slot === 'prod' ? 'is-success' : 'is-warn'}`} data-testid="pack-slot-badge">{slotLabel}</span>
        {needsAuth ? (
          <button type="button" className="biz-btn-warn" onClick={onStartOAuth}><KeyRound size={13} aria-hidden="true" /><span>重新授权</span></button>
        ) : (
          <span className="biz-pill is-success"><ShieldCheck size={13} aria-hidden="true" />OAuth 已连接</span>
        )}
      </div>
      <div className="biz-topbar-right">
        <div className="biz-mode-switch" role="group" aria-label="交互模式切换">
          <button type="button" className={!session?.degraded ? 'is-active' : ''} onClick={() => onToggleDegraded(false)}>标准表单</button>
          <button type="button" className={session?.degraded ? 'is-active' : ''} onClick={() => onToggleDegraded(true)}>纯对话降级</button>
        </div>
        {mobile && session && !session.degraded && session.a2ui_form && (
          <button type="button" className="biz-btn-secondary" onClick={onOpenSheet}><Layers size={14} aria-hidden="true" />打开草稿表单</button>
        )}
      </div>
    </header>
  );
}

interface ComposerBarProps {
  draftInput: string;
  busy: boolean;
  showDegradedFinish: boolean;
  onChange: (val: string) => void;
  onSubmit: (e: FormEvent) => void;
  onQuickPrompt: (text: string) => void;
  onFinishDraft: () => void;
}

function ComposerBar({
  draftInput, busy, showDegradedFinish, onChange, onSubmit, onQuickPrompt, onFinishDraft,
}: ComposerBarProps) {
  return (
    <div className="biz-composer-wrap">
      <div className="biz-quick-starters">
        {['创建商品并带等级价格', '配置等级价格', '春季外套同名消歧'].map((prompt) => (
          <button key={prompt} type="button" className="biz-chip-btn" disabled={busy} onClick={() => onQuickPrompt(prompt)}>{prompt}</button>
        ))}
        {showDegradedFinish && (
          <button type="button" className="biz-btn-primary" disabled={busy} onClick={onFinishDraft}><CheckCircle2 size={14} aria-hidden="true" />完成填写</button>
        )}
      </div>
      <form className="biz-composer" onSubmit={onSubmit}>
        <input
          type="text" value={draftInput} disabled={busy}
          placeholder="输入业务指令（如：创建商品并带等级价格 / 把黑卡价改成 158）..."
          onChange={(e) => onChange(e.target.value)}
        />
        <button type="submit" className="biz-btn-primary" disabled={busy || !draftInput.trim()}><Send size={14} aria-hidden="true" /><span>发送</span></button>
      </form>
    </div>
  );
}

export function BizAgentView({ client: providedClient, packId = 'kp-mall', mobileMode }: BizAgentViewProps) {
  const client = useMemo(() => providedClient ?? createBizSessionClient({ mode: 'auto' }), [providedClient]);
  const mobile = useMobileViewport(mobileMode);
  const [session, setSession] = useState<BizSessionState | null>(null);
  const [oauthStatus, setOAuthStatus] = useState<OAuthStatus | null>(null);
  const [draftInput, setDraftInput] = useState('');
  const [busy, setBusy] = useState(false);
  const [confirmingToken, setConfirmingToken] = useState<string | null>(null);
  const [alertMsg, setAlertMsg] = useState<string | null>(null);
  const [sheetOpen, setSheetOpen] = useState(true);

  useBizSessionBootstrap(client, packId, setSession, setOAuthStatus, setAlertMsg);
  const actions = useBizSessionActions(client, packId, session, setSession, setOAuthStatus, setAlertMsg, setBusy, setConfirmingToken, setSheetOpen);

  const showForm = Boolean(session && !session.degraded && session.a2ui_form && (!mobile || sheetOpen));
  const showDegradedFinish = Boolean(session?.degraded && session.active_draft_id && !session.fallback_prompt);

  return (
    <div className={`biz-agent-shell${showForm ? ' has-form' : ''}${mobile ? ' is-mobile' : ''}`} data-testid="biz-agent-view">
      <BizAgentTopBar
        session={session} oauthStatus={oauthStatus} packId={packId} mobile={mobile}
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
            />
          </div>
          <ComposerBar
            draftInput={draftInput} busy={busy} showDegradedFinish={showDegradedFinish}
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
        {showForm && session?.a2ui_form && (
          <div className={`biz-form-drawer${mobile ? ' is-sheet' : ''}`}>
            {mobile && <div className="biz-sheet-handle"><SlidersHorizontal size={14} aria-hidden="true" /><span>移动端草稿抽屉</span></div>}
            <A2UIFormPanel
              form={session.a2ui_form} mobileMode={mobile} submitting={busy}
              onPatchDraft={actions.patchDraft} onFinishDraft={actions.finishDraft}
              onClose={mobile ? () => setSheetOpen(false) : undefined}
            />
          </div>
        )}
      </div>
    </div>
  );
}
