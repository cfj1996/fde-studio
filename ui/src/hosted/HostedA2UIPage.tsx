import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  createApprovalClient,
  createTimelineClient,
  isSafeLegacyPageUrl,
  ProtocolApiError,
  type ApprovalClient,
  type ApprovalPlanView,
  type PackCatalogSummary,
  type TimelineClient,
} from '@fde/a2ui-kit';
import '@fde/a2ui-kit/styles.css';
import { AlertTriangle, Home, RefreshCw } from 'lucide-react';
import { H5ApprovalView } from './H5ApprovalView';
import { H5DraftSheetView } from './H5DraftSheetView';
import { H5HomeView } from './H5HomeView';
import { H5ImBindView } from './H5ImBindView';
import { checkImSsoOrCookie, loginEmployeeCookie, type EmployeeLoginPayload } from './h5Auth';
import { detectImEnvironment, parseH5Route, stripOAuthParamsFromUrl, type ParsedH5Route } from './h5Route';
import { HostedLoginCard, HostedOAuthPrompt } from './HostedSubCards';
import './hosted.css';

export interface HostedA2UIPageProps {
  timelineClient?: TimelineClient;
  approvalClient?: ApprovalClient;
  fetchImpl?: typeof fetch;
  debounceMs?: number;
  onVoiceTranscript?: () => Promise<string> | string;
}

export function HostedA2UIPage({
  timelineClient: providedTimeline,
  approvalClient: providedApproval,
  fetchImpl,
  debounceMs = 150,
  onVoiceTranscript,
}: HostedA2UIPageProps) {
  const timelineClient = useMemo(
    () => providedTimeline ?? createTimelineClient({ fetchImpl }),
    [providedTimeline, fetchImpl],
  );
  const approvalClient = useMemo(
    () => providedApproval ?? createApprovalClient({ fetchImpl }),
    [providedApproval, fetchImpl],
  );

  const [route, setRoute] = useState<ParsedH5Route>(() => parseH5Route());
  const [authChecking, setAuthChecking] = useState(true);
  const [authRequired, setAuthRequired] = useState(false);
  const [loginBusy, setLoginBusy] = useState(false);
  const [loginError, setLoginError] = useState<string | null>(null);
  const [oauthPackId, setOAuthPackId] = useState<string | null>(null);
  const [alertMsg, setAlertMsg] = useState<string | null>(null);

  const [homeApprovals, setHomeApprovals] = useState<ApprovalPlanView[]>([]);
  const [homePacks, setHomePacks] = useState<PackCatalogSummary[]>([]);
  const [homeLoading, setHomeLoading] = useState(false);
  const [reloadTick, setReloadTick] = useState(0);

  const imEnv = useMemo(() => detectImEnvironment(), []);
  const iconSrc = `${import.meta.env.BASE_URL}icon.svg`;

  const bootstrapAuthAndOAuth = useCallback(async () => {
    setAuthChecking(true);
    setAlertMsg(null);
    try {
      const auth = await checkImSsoOrCookie('/api/v1', fetchImpl);
      if (!auth.authenticated) {
        setAuthRequired(true);
        return;
      }
      setAuthRequired(false);

      if (route.oauthCode && route.oauthState && route.packId) {
        await timelineClient.exchangeOAuth(route.packId, {
          code: route.oauthCode,
          state: route.oauthState,
          iss: route.oauthIss,
        });
        stripOAuthParamsFromUrl();
        setOAuthPackId(null);
        if (route.resumeApprovalId) {
          await approvalClient.resumeAfterOAuth(route.resumeApprovalId).catch(() => undefined);
        }
      }
    } catch (err) {
      if (err instanceof ProtocolApiError && err.status === 401) {
        setAuthRequired(true);
        return;
      }
      setAlertMsg(err instanceof Error ? err.message : '初始化失败，请稍后重试');
    } finally {
      setAuthChecking(false);
    }
  }, [approvalClient, fetchImpl, route.oauthCode, route.oauthIss, route.oauthState, route.packId, route.resumeApprovalId, timelineClient]);

  useEffect(() => {
    void bootstrapAuthAndOAuth();
  }, [bootstrapAuthAndOAuth, reloadTick]);

  const loadHomeData = useCallback(async () => {
    if (authChecking || authRequired || route.kind !== 'home') return;
    setHomeLoading(true);
    try {
      const [approvalsRes, packsRes] = await Promise.all([
        approvalClient.listApprovals('approver', 'pending_approval'),
        timelineClient.listPacks().catch(() => [] as PackCatalogSummary[]),
      ]);
      setHomeApprovals(approvalsRes.approvals);
      setHomePacks(packsRes);
    } catch (err) {
      if (err instanceof ProtocolApiError && err.status === 401) {
        setAuthRequired(true);
        return;
      }
      setAlertMsg(err instanceof Error ? err.message : '加载待办列表失败');
    } finally {
      setHomeLoading(false);
    }
  }, [approvalClient, authChecking, authRequired, route.kind, timelineClient]);

  useEffect(() => {
    void loadHomeData();
  }, [loadHomeData, reloadTick]);

  const handleLogin = async (payload: EmployeeLoginPayload) => {
    setLoginBusy(true);
    setLoginError(null);
    try {
      await loginEmployeeCookie(payload, '/api/v1', fetchImpl);
      setAuthRequired(false);
      setReloadTick((n) => n + 1);
    } catch (err) {
      setLoginError(err instanceof Error ? err.message : '登录失败，请检查账号和密码');
    } finally {
      setLoginBusy(false);
    }
  };

  const handleStartOAuth = async (packId: string, resumeApprovalId = '') => {
    if (!packId) return;
    setAlertMsg(null);
    try {
      const url = new URL(window.location.pathname, window.location.origin);
      url.searchParams.set('pack_id', packId);
      if (resumeApprovalId) url.searchParams.set('resume_approval_id', resumeApprovalId);
      const started = await timelineClient.startOAuth(packId, url.toString());
      if (isSafeLegacyPageUrl(started.authorize_url)) {
        window.location.assign(started.authorize_url);
      } else {
        setAlertMsg('授权跳转地址不安全，已拦截。');
      }
    } catch (err) {
      setAlertMsg(err instanceof Error ? err.message : '启动 OAuth 授权失败');
    }
  };

  const goHome = () => {
    if (typeof window !== 'undefined') {
      window.history.replaceState({}, '', '/h5/');
    }
    setOAuthPackId(null);
    setRoute(parseH5Route({ pathname: '/h5/', search: '' }));
  };

  const openApproval = (approvalId: string) => {
    if (typeof window !== 'undefined') {
      window.history.replaceState({}, '', `/h5/approvals/${encodeURIComponent(approvalId)}`);
    }
    setRoute(parseH5Route({ pathname: `/h5/approvals/${encodeURIComponent(approvalId)}`, search: '' }));
  };

  const openQuickAction = (packId: string, opId: string) => {
    const search = `?pack_id=${encodeURIComponent(packId)}&op_id=${encodeURIComponent(opId)}`;
    if (typeof window !== 'undefined') {
      window.history.replaceState({}, '', `/h5/draft/quick${search}`);
    }
    setRoute(parseH5Route({ pathname: '/h5/draft/quick', search }));
  };

  const title =
    route.kind === 'approval'
      ? '业务审批单'
      : route.kind === 'draft'
        ? '快捷办理表单'
        : route.kind === 'bind'
          ? 'IM 安全绑定'
          : 'FDE 视图 · 待办与快捷办理';

  return (
    <div className="h5-shell" data-testid="hosted-a2ui-page" data-im-env={imEnv ?? 'browser'}>
      <header className="h5-topbar">
        <div className="h5-brand">
          <img src={iconSrc} alt="" width={24} height={24} style={{ borderRadius: 6 }} />
          <span className="h5-brand-title">{title}</span>
        </div>
        <div className="h5-badge-row">
          {route.kind !== 'home' && (
            <button type="button" className="h5-btn-secondary" onClick={goHome} data-testid="h5-home-btn">
              <Home size={14} aria-hidden="true" />
              <span>首页</span>
            </button>
          )}
          <button
            type="button"
            className="h5-btn-secondary"
            onClick={() => setReloadTick((n) => n + 1)}
            aria-label="刷新"
          >
            <RefreshCw size={14} aria-hidden="true" />
          </button>
        </div>
      </header>

      <main className="h5-container">
        {alertMsg && (
          <div className="h5-alert" role="alert">
            <AlertTriangle size={15} aria-hidden="true" />
            <span>{alertMsg}</span>
          </div>
        )}

        {authChecking && <div className="h5-loading">正在检查登录状态…</div>}

        {!authChecking && authRequired && (
          <HostedLoginCard busy={loginBusy} error={loginError} onSubmit={handleLogin} />
        )}

        {!authChecking && !authRequired && oauthPackId && (
          <HostedOAuthPrompt
            busy={false}
            onAuthorize={() => void handleStartOAuth(oauthPackId, route.approvalId)}
          />
        )}

        {!authChecking && !authRequired && route.kind === 'home' && (
          <H5HomeView
            pendingApprovals={homeApprovals}
            packs={homePacks}
            loading={homeLoading}
            onOpenApproval={openApproval}
            onQuickAction={(p, op) => openQuickAction(p, op)}
          />
        )}

        {!authChecking && !authRequired && route.kind === 'approval' && (
          <H5ApprovalView
            approvalId={route.approvalId}
            approvalClient={approvalClient}
            timelineClient={timelineClient}
            onAuthRequired={() => setAuthRequired(true)}
            onStartOAuth={(p, appId) => void handleStartOAuth(p, appId)}
            onGoHome={goHome}
            onVoiceTranscript={onVoiceTranscript}
          />
        )}

        {!authChecking && !authRequired && route.kind === 'draft' && (
          <H5DraftSheetView
            draftId={route.draftId || route.sessionId}
            packId={route.packId}
            opId={route.opId}
            debounceMs={debounceMs}
            timelineClient={timelineClient}
            fetchImpl={fetchImpl}
            onAuthRequired={() => setAuthRequired(true)}
            onOAuthRequired={(p) => setOAuthPackId(p || route.packId)}
            onGoHome={goHome}
          />
        )}

        {!authChecking && !authRequired && route.kind === 'bind' && (
          <H5ImBindView
            bindCode={route.bindCode}
            legacyBindRejected={route.legacyBindRejected}
            onConfirmBind={async (code) => {
              const res = await timelineClient.bindImCode(code);
              return res.binding as { channel?: string; external_user_id?: string } | undefined;
            }}
            onGoHome={goHome}
          />
        )}
      </main>
    </div>
  );
}
