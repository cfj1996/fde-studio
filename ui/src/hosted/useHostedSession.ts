import { useCallback, useEffect, useState } from 'react';
import { isSafeLegacyPageUrl, type DraftRowPatch } from '@fde/a2ui-kit';
import {
  HostedApiError,
  type EmployeeLoginPayload,
  type HostedSendMessageRequest,
  type HostedSessionApi,
  type HostedSessionState,
} from './hostedSessionApi';

export interface ParsedHostedParams {
  sessionId: string;
  packId: string;
  opId: string;
  oauthCode: string;
  oauthState: string;
  oauthIss: string;
}

export function parseHostedQuery(): ParsedHostedParams {
  if (typeof window === 'undefined') {
    return { sessionId: '', packId: '', opId: '', oauthCode: '', oauthState: '', oauthIss: '' };
  }
  const sp = new URLSearchParams(window.location.search);
  return {
    sessionId: (sp.get('session_id') ?? '').trim(),
    packId: (sp.get('pack_id') ?? '').trim(),
    opId: (sp.get('op_id') ?? '').trim(),
    oauthCode: (sp.get('code') ?? '').trim(),
    oauthState: (sp.get('state') ?? '').trim(),
    oauthIss: (sp.get('iss') ?? '').trim(),
  };
}

function stripOAuthParamsFromUrl(): void {
  if (typeof window === 'undefined') return;
  const url = new URL(window.location.href);
  url.searchParams.delete('code');
  url.searchParams.delete('state');
  url.searchParams.delete('iss');
  window.history.replaceState({}, '', `${url.pathname}${url.search}${url.hash}`);
}

function buildSafeOAuthRedirectUri(
  session: HostedSessionState | null,
  packId: string,
  opId: string,
): string {
  if (typeof window === 'undefined') return '/h5/';
  const url = new URL(window.location.pathname, window.location.origin);
  if (session?.session_id) url.searchParams.set('session_id', session.session_id);
  const resolvedPack = session?.pack_id || packId;
  if (resolvedPack) url.searchParams.set('pack_id', resolvedPack);
  if (opId) url.searchParams.set('op_id', opId);
  return url.toString();
}

export function useHostedSession(api: HostedSessionApi) {
  const [params, setParams] = useState<ParsedHostedParams>(() => parseHostedQuery());
  const [session, setSession] = useState<HostedSessionState | null>(null);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [confirmingToken, setConfirmingToken] = useState<string | null>(null);
  const [authRequired, setAuthRequired] = useState(false);
  const [oauthReconnect, setOAuthReconnect] = useState(false);
  const [alertMsg, setAlertMsg] = useState<string | null>(null);
  const [loginError, setLoginError] = useState<string | null>(null);

  const handleApiError = useCallback(
    async (err: unknown, currentSession?: HostedSessionState | null) => {
      if (err instanceof HostedApiError) {
        if (err.code === 'oauth_reconnect_required') {
          setOAuthReconnect(true);
          setAlertMsg('业务平台 OAuth 授权已失效，请点击「去授权」恢复。');
          return;
        }
        if (err.status === 401) {
          setAuthRequired(true);
          return;
        }
        if (err.code === 'draft_revision_conflict' && currentSession) {
          setAlertMsg('检测到草稿版本冲突（409），已自动刷新最新草稿，请核对后继续。');
          const fresh = await api.getSession(currentSession.session_id).catch(() => null);
          if (fresh) setSession(fresh);
          return;
        }
      }
      setAlertMsg(err instanceof Error ? err.message : '请求失败，请稍后重试');
    },
    [api],
  );

  const loadSession = useCallback(
    async (target: ParsedHostedParams) => {
      if (!target.sessionId && !target.packId) return;
      setLoading(true);
      setAlertMsg(null);
      try {
        if (target.oauthCode && target.oauthState && target.packId) {
          await api.exchangeOAuth(target.packId, {
            code: target.oauthCode,
            state: target.oauthState,
            iss: target.oauthIss,
          });
          stripOAuthParamsFromUrl();
          setOAuthReconnect(false);
        }
        let loaded = target.sessionId
          ? await api.getSession(target.sessionId)
          : await api.createSession(target.packId);
        if (!target.sessionId && target.opId && !loaded.oauth_required && !loaded.a2ui_form) {
          loaded = await api.sendMessage(loaded.session_id, {
            content: `执行操作 ${target.opId}`,
            trigger_op_id: target.opId,
          });
        }
        setAuthRequired(false);
        setOAuthReconnect(Boolean(loaded.oauth_required));
        setSession(loaded);
      } catch (err) {
        await handleApiError(err, null);
      } finally {
        setLoading(false);
      }
    },
    [api, handleApiError],
  );

  useEffect(() => {
    void loadSession(params);
  }, [loadSession, params]);

  const login = async (payload: EmployeeLoginPayload) => {
    setBusy(true);
    setLoginError(null);
    try {
      await api.loginEmployee(payload);
      setAuthRequired(false);
      await loadSession(params);
    } catch (err) {
      setLoginError(err instanceof Error ? err.message : '登录失败，请检查账号和密码');
    } finally {
      setBusy(false);
    }
  };

  const startOAuth = async () => {
    const packId = session?.pack_id || params.packId;
    if (!packId) return;
    setBusy(true);
    setAlertMsg(null);
    try {
      const uri = buildSafeOAuthRedirectUri(session, packId, params.opId);
      const started = await api.startOAuth(packId, uri);
      if (isSafeLegacyPageUrl(started.authorize_url) && typeof window !== 'undefined') {
        window.location.assign(started.authorize_url);
      } else {
        setAlertMsg('授权跳转地址不安全，已拦截。');
      }
    } catch (err) {
      await handleApiError(err, session);
    } finally {
      setBusy(false);
    }
  };

  const patchDraft = async (
    expectedRevision: number,
    aspect: string,
    values: Record<string, unknown>,
  ): Promise<number | void> => {
    if (!session) return;
    setAlertMsg(null);
    try {
      const next = await api.patchDraft(session.session_id, {
        expected_revision: expectedRevision,
        section_aspect: aspect,
        values,
      });
      setSession(next);
      return next.a2ui_form?.revision ?? next.active_draft_revision;
    } catch (err) {
      await handleApiError(err, session);
    }
  };

  const patchRows = async (
    expectedRevision: number,
    patches: DraftRowPatch[],
  ): Promise<number | void> => {
    if (!session) return;
    setAlertMsg(null);
    try {
      const next = await api.patchDraft(session.session_id, {
        expected_revision: expectedRevision,
        patches,
      });
      setSession(next);
      return next.a2ui_form?.revision ?? next.active_draft_revision;
    } catch (err) {
      await handleApiError(err, session);
    }
  };

  const finishDraft = async () => {
    if (!session) return;
    setBusy(true);
    setAlertMsg(null);
    try {
      setSession(await api.finishDraft(session.session_id));
    } catch (err) {
      await handleApiError(err, session);
    } finally {
      setBusy(false);
    }
  };

  const confirmDraft = async (token: string) => {
    if (!session) return;
    setConfirmingToken(token);
    setAlertMsg(null);
    try {
      setSession(await api.confirmDraft(session.session_id, token));
    } catch (err) {
      await handleApiError(err, session);
    } finally {
      setConfirmingToken(null);
    }
  };

  const sendAction = async (req: HostedSendMessageRequest) => {
    if (!session) return;
    setBusy(true);
    setAlertMsg(null);
    try {
      setSession(await api.sendMessage(session.session_id, req));
    } catch (err) {
      await handleApiError(err, session);
    } finally {
      setBusy(false);
    }
  };

  return {
    params,
    setParams,
    session,
    loading,
    busy,
    confirmingToken,
    authRequired,
    oauthReconnect,
    alertMsg,
    loginError,
    loadSession,
    login,
    startOAuth,
    patchDraft,
    patchRows,
    finishDraft,
    confirmDraft,
    sendAction,
  };
}
