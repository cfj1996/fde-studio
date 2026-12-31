import type { DraftRowPatch, ValueSetQueryParams } from '@fde/a2ui-kit';
import { BizApiError, type BizSessionClient } from '../api/bizSessionClient';
import type { BizSessionState, OAuthStatus } from '../api/bizSessionTypes';

export function isEmployeeUnauthorized(err: unknown): boolean {
  return err instanceof BizApiError && err.status === 401 && err.code === 'unauthorized';
}

export interface BizSessionActionDeps {
  client: BizSessionClient;
  packId: string;
  session: BizSessionState | null;
  setSession: (s: BizSessionState) => void;
  setOAuthStatus: (o: OAuthStatus) => void;
  setAlertMsg: (msg: string | null) => void;
  setBusy: (b: boolean) => void;
  setConfirmingToken: (t: string | null) => void;
  setSheetOpen: (open: boolean) => void;
  onUnauthorized?: () => void;
}

function createErrorHandler(deps: BizSessionActionDeps) {
  return async (err: unknown): Promise<void> => {
    if (isEmployeeUnauthorized(err)) {
      deps.onUnauthorized?.();
      return;
    }
    if (err instanceof BizApiError && err.code === 'draft_revision_conflict' && deps.session) {
      deps.setAlertMsg('检测到草稿版本冲突（409），已自动同步最新草稿版本，请核对后继续。');
      const fresh = await deps.client.getSession(deps.session.session_id).catch(() => null);
      if (fresh) deps.setSession(fresh);
      return;
    }
    if (err instanceof BizApiError && err.code === 'oauth_reconnect_required') {
      deps.setOAuthStatus({ pack_id: deps.packId, connected: false, status: 'expired' });
      deps.setAlertMsg('业务平台授权已失效（401），请点击「重新授权」恢复。');
      return;
    }
    deps.setAlertMsg(err instanceof Error ? err.message : '请求失败，请稍后重试');
  };
}

export function createBizSessionActions(deps: BizSessionActionDeps) {
  const { client, packId, session, setSession, setOAuthStatus, setAlertMsg, setBusy, setConfirmingToken, setSheetOpen } = deps;
  const handleError = createErrorHandler(deps);

  const runTurn = async (req: {
    content: string;
    select_candidate_id?: string;
    trigger_op_id?: string;
    prefill?: Record<string, unknown>;
  }) => {
    if (!session) return;
    setBusy(true);
    setAlertMsg(null);
    try {
      const next = await client.sendMessage(session.session_id, req);
      setSession(next);
      if (next.a2ui_form) setSheetOpen(true);
    } catch (err) {
      await handleError(err);
    } finally {
      setBusy(false);
    }
  };

  const startOAuth = async () => {
    if (!packId) return;
    setAlertMsg(null);
    try {
      const uri = typeof window !== 'undefined' ? `${window.location.origin}/agent/oauth/callback` : '/agent/oauth/callback';
      const started = await client.startOAuth(packId, uri);
      if (client.getActiveMode() === 'demo') {
        setOAuthStatus(await client.exchangeOAuth(packId, { code: `demo_${packId}`, state: started.state, iss: 'https://kp-mall.demo' }));
        if (session) setSession(await client.getSession(session.session_id));
      } else if (typeof window !== 'undefined') {
        window.location.assign(started.authorize_url);
      }
    } catch (err) {
      await handleError(err);
    }
  };

  const applyPatch = async (req: Parameters<BizSessionClient['patchDraft']>[1]): Promise<number | void> => {
    if (!session) return;
    setAlertMsg(null);
    try {
      const next = await client.patchDraft(session.session_id, req);
      setSession(next);
      return next.a2ui_form?.revision ?? next.active_draft_revision;
    } catch (err) {
      await handleError(err);
    }
  };

  const finishDraft = async () => {
    if (!session) return;
    setBusy(true);
    setAlertMsg(null);
    try { setSession(await client.finishDraft(session.session_id)); }
    catch (err) { await handleError(err); }
    finally { setBusy(false); }
  };

  const confirmDraft = async (token: string) => {
    if (!session) return;
    setConfirmingToken(token);
    setAlertMsg(null);
    try { setSession(await client.confirmDraft(session.session_id, token)); }
    catch (err) { await handleError(err); }
    finally { setConfirmingToken(null); }
  };

  const toggleDegraded = async (nextDegraded: boolean) => {
    if (!session) return;
    setAlertMsg(null);
    try { setSession(await client.setSessionMode(session.session_id, nextDegraded)); }
    catch (err) { await handleError(err); }
  };

  return {
    runTurn,
    startOAuth,
    patchDraft: (expectedRevision: number, aspect: string, values: Record<string, unknown>) =>
      applyPatch({ expected_revision: expectedRevision, section_aspect: aspect, values }),
    patchDraftRows: (expectedRevision: number, patches: DraftRowPatch[]) =>
      applyPatch({ expected_revision: expectedRevision, patches }),
    finishDraft,
    confirmDraft,
    toggleDegraded,
    queryValueSet: (params: ValueSetQueryParams) =>
      session ? client.queryValueSet(session.session_id, params) : Promise.reject(new Error('会话未初始化')),
    uploadMedia: (channelId: string, file: File) =>
      session ? client.uploadMedia(session.session_id, channelId, file) : Promise.reject(new Error('会话未初始化')),
  };
}
