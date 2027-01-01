import { useCallback, useEffect, useMemo, useState } from 'react';
import { Activity, PowerOff, Server } from 'lucide-react';
import { createBizRuntimeClient, type BizRuntimeClient } from './api/bizRuntimeClient';
import { createControlClient, type ControlPlaneClient } from './api/controlClient';
import type { HubStatusSummaryDTO } from './api/types';
import {
  HubSidebarNav, HubWorkspaceContent, readHubTabFromHash, type WorkspaceTab,
} from './components/HubTabRouter';
import { EnvBadge } from './components/StatusBadges';
import { LanguageSwitcher, useI18n } from './i18n';
import { AcceptInvitePage } from './pages/AcceptInvitePage';
import { LoginPage } from './pages/LoginPage';
import { RegisterPage } from './pages/RegisterPage';
import { ResetPasswordPage } from './pages/ResetPasswordPage';

export type { WorkspaceTab };

// Single-flight refresh promise prevents React 19 StrictMode double-mount from triggering RT replay revocation.
let hubRefreshInFlight: Promise<{ access_token?: string } | null> | null = null;

function refreshHubSessionOnce() {
  if (!hubRefreshInFlight) {
    hubRefreshInFlight = fetch('/hub/api/api/v1/auth/refresh', {
      method: 'POST',
      credentials: 'include',
    })
      .then(async (resp) => (resp.ok ? resp.json().catch(() => null) : null))
      .catch(() => null)
      .finally(() => {
        setTimeout(() => {
          hubRefreshInFlight = null;
        }, 0);
      });
  }
  return hubRefreshInFlight;
}

function parseAuthLinkParams() {
  if (typeof window === 'undefined') {
    return { inviteParams: null, regParams: null, resetParams: null };
  }
  const sp = new URLSearchParams(window.location.search);
  const token = sp.get('token');
  const inviteId = sp.get('invite_id');
  const regId = sp.get('reg_id');
  const resetId = sp.get('reset_id');
  return {
    inviteParams:
      inviteId && token
        ? { inviteId, token, tenantId: sp.get('tenant_id') ?? undefined }
        : null,
    regParams: regId && token ? { regId, token } : null,
    resetParams: resetId && token ? { resetId, token } : null,
  };
}

export interface AppProps {
  client?: ControlPlaneClient;
  bizClient?: BizRuntimeClient;
  initialTab?: WorkspaceTab;
  requireLogin?: boolean;
}

export function App({
  client: injectedClient,
  bizClient: injectedBizClient,
  initialTab = 'biz-packs',
  requireLogin = !injectedClient,
}: AppProps) {
  // Access Token lives strictly in React memory; HttpOnly SameSite=Lax cookie restores session via /refresh.
  const [authToken, setAuthToken] = useState<string | null>(() =>
    !requireLogin ? 'bypass' : null,
  );
  const [sessionChecked, setSessionChecked] = useState(!requireLogin);
  const [isDemoSession, setIsDemoSession] = useState(false);
  const [inviteDismissed, setInviteDismissed] = useState(false);
  const [regDismissed, setRegDismissed] = useState(false);
  const [resetDismissed, setResetDismissed] = useState(false);
  const [showRegister, setShowRegister] = useState(false);
  const [loginPrefill, setLoginPrefill] = useState<{
    tenantId?: string;
    email?: string;
  } | null>(null);
  const { t } = useI18n();

  const controlBaseUrl = import.meta.env.VITE_HUB_CONTROL_URL ?? '/hub/api';
  const defaultMode = import.meta.env.VITE_HUB_CONTROL_MODE === 'live' ? 'live' : 'demo';

  const client = useMemo(
    () =>
      injectedClient ??
      createControlClient({
        baseUrl: controlBaseUrl,
        mode: defaultMode,
        fallbackToDemoOnNetworkError: true,
        initialHubEnv: 'prod',
      }),
    [injectedClient, controlBaseUrl, defaultMode],
  );

  const bizClient = useMemo(
    () =>
      injectedBizClient ??
      createBizRuntimeClient({
        baseUrl: controlBaseUrl,
        mode: client.getMode(),
      }),
    [injectedBizClient, controlBaseUrl, client],
  );

  const [activeTab, setActiveTabState] = useState<WorkspaceTab>(() =>
    readHubTabFromHash(initialTab),
  );
  const setActiveTab = useCallback((tab: WorkspaceTab) => {
    setActiveTabState(tab);
    if (typeof window !== 'undefined' && window.location.hash !== `#/${tab}`) {
      window.history.replaceState(null, '', `#/${tab}`);
    }
  }, []);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onHash = () => setActiveTabState(readHubTabFromHash(initialTab));
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, [initialTab]);

  const [status, setStatus] = useState<HubStatusSummaryDTO | null>(null);
  const [mode, setMode] = useState<'live' | 'demo'>(client.getMode());
  const [pendingReleaseCount, setPendingReleaseCount] = useState(0);
  const showModeSwitcher = import.meta.env.DEV || import.meta.env.MODE === 'test';

  useEffect(() => {
    if (injectedBizClient) return;
    bizClient.configure({
      mode,
      accessToken: authToken === 'bypass' ? null : authToken,
    });
  }, [bizClient, injectedBizClient, mode, authToken]);

  const refreshPendingReleases = useCallback(async () => {
    try {
      const list = await bizClient.listReleaseRequests({ status: 'pending_review' });
      setPendingReleaseCount(list.length);
    } catch {
      // Keep previous pending badge count if transient error occurs
    }
  }, [bizClient]);

  const refreshStatus = useCallback(async () => {
    try {
      const summary = await client.getStatusSummary();
      setStatus(summary);
      setMode(client.getMode());
    } catch {
      // Keep previous status if transient error occurs
    }
  }, [client]);

  useEffect(() => {
    void refreshStatus();
  }, [refreshStatus]);

  useEffect(() => {
    if (!requireLogin || authToken || isDemoSession) {
      void refreshPendingReleases();
    }
  }, [requireLogin, authToken, isDemoSession, mode, refreshPendingReleases]);

  const handleToggleConnectionMode = () => {
    const next = mode === 'demo' ? 'live' : 'demo';
    client.configure({ mode: next });
    setMode(next);
    void refreshStatus();
  };

  const { inviteParams, regParams, resetParams } = useMemo(parseAuthLinkParams, []);

  useEffect(() => {
    if (
      !requireLogin ||
      (inviteParams && !inviteDismissed) ||
      (regParams && !regDismissed) ||
      (resetParams && !resetDismissed) ||
      showRegister
    ) {
      return;
    }
    let cancelled = false;
    (async () => {
      try {
        const data = await refreshHubSessionOnce();
        if (!cancelled && data?.access_token) {
          client.configure({ mode: 'live', adminToken: data.access_token });
          setAuthToken(data.access_token);
          setMode('live');
        }
      } finally {
        if (!cancelled) setSessionChecked(true);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [
    client, requireLogin, inviteParams, inviteDismissed,
    regParams, regDismissed, resetParams, resetDismissed, showRegister,
  ]);

  if (resetParams && !resetDismissed) {
    return (
      <ResetPasswordPage
        resetId={resetParams.resetId}
        token={resetParams.token}
        onDone={(info) => {
          window.history.replaceState({}, '', window.location.pathname);
          if (info) setLoginPrefill({ tenantId: info.tenantId, email: info.email });
          setResetDismissed(true);
        }}
      />
    );
  }

  if ((regParams && !regDismissed) || showRegister) {
    return (
      <RegisterPage
        initialRegId={regParams && !regDismissed ? regParams.regId : undefined}
        initialToken={regParams && !regDismissed ? regParams.token : undefined}
        onBackToLogin={() => {
          if (regParams) window.history.replaceState({}, '', window.location.pathname);
          setRegDismissed(true);
          setShowRegister(false);
        }}
      />
    );
  }

  if (inviteParams && !inviteDismissed) {
    return (
      <AcceptInvitePage
        inviteId={inviteParams.inviteId}
        token={inviteParams.token}
        tenantId={inviteParams.tenantId}
        onDone={(activated) => {
          window.history.replaceState({}, '', window.location.pathname);
          if (activated) {
            setLoginPrefill({ tenantId: activated.tenantId, email: activated.email });
          }
          setInviteDismissed(true);
        }}
      />
    );
  }

  if (requireLogin && !sessionChecked && !isDemoSession) return null;

  if (requireLogin && !authToken && !isDemoSession) {
    return (
      <LoginPage
        defaultTenantId={loginPrefill?.tenantId}
        defaultEmail={loginPrefill?.email}
        onLoginSuccess={({ accessToken }) => {
          setAuthToken(accessToken);
          setIsDemoSession(false);
          client.configure({ mode: 'live', adminToken: accessToken });
          setMode('live');
          void refreshStatus();
        }}
        onEnterDemo={() => {
          setIsDemoSession(true);
          client.configure({ mode: 'demo' });
          setMode('demo');
        }}
        onOpenRegister={() => setShowRegister(true)}
      />
    );
  }

  return (
    <div className="console-shell">
      <aside className="sidebar" aria-label={t('app.nav.aria')}>
        <div className="sidebar-brand">
          <img
            src={`${import.meta.env.BASE_URL}icon.svg`}
            alt=""
            width={34}
            height={34}
            style={{ display: 'block', borderRadius: 8, flexShrink: 0 }}
          />
          <div>
            <div className="sidebar-brand-title">{t('app.brand.title')}</div>
            <div className="sidebar-brand-sub">{t('app.brand.subtitle')}</div>
          </div>
        </div>

        <HubSidebarNav
          activeTab={activeTab}
          status={status}
          pendingReleaseCount={pendingReleaseCount}
          onSelectTab={setActiveTab}
        />

        <div className="sidebar-footer">
          <div>
            <strong>{t('app.footer.boundaryTitle')}</strong>
          </div>
          <div>{t('app.footer.boundaryDesc')}</div>
          {status && (
            <div className="mono">
              {t('app.footer.replicas', { version: status.hubVersion, count: status.replicaCount })}
            </div>
          )}
        </div>
      </aside>

      <div className="main-area">
        <header className="topbar" aria-label={t('app.topbar.aria')}>
          <div className="topbar-left">
            {status ? (
              <>
                <EnvBadge env={status.hubEnv} labelPrefix={t('app.topbar.envPrefix')} />
                <span
                  className={`badge ${
                    status.healthyPermissionProviders === status.totalPermissionProviders
                      ? 'badge-ok'
                      : 'badge-warn'
                  }`}
                  data-testid="topbar-perm-health"
                >
                  <Activity size={12} />
                  {t('app.topbar.permHealth', {
                    healthy: status.healthyPermissionProviders,
                    total: status.totalPermissionProviders,
                  })}
                </span>
                <span
                  className={`badge ${
                    status.openCircuitBreakers > 0 ? 'badge-danger' : 'badge-ok'
                  }`}
                  data-testid="topbar-cb-health"
                >
                  <Server size={12} />
                  {status.openCircuitBreakers > 0
                    ? t('app.topbar.cbOpen', { count: status.openCircuitBreakers })
                    : t('app.topbar.cbClosed')}
                </span>
                {status.activeKillSwitches > 0 && (
                  <span className="badge badge-danger" data-testid="topbar-active-killswitches">
                    <PowerOff size={12} />
                    {t('app.topbar.killSwitchActive', { count: status.activeKillSwitches })}
                  </span>
                )}
              </>
            ) : (
              <span className="muted">{t('app.topbar.connecting')}</span>
            )}
          </div>

          <div className="topbar-right">
            <LanguageSwitcher />
            <span className="badge badge-neutral" data-testid="topbar-connection-mode">
              {mode === 'live' ? t('app.topbar.apiLive') : t('app.topbar.apiDemo')}
            </span>
            {showModeSwitcher && (
              <button type="button" className="btn btn-sm" onClick={handleToggleConnectionMode}>
                {mode === 'demo' ? t('app.topbar.switchToLive') : t('app.topbar.switchToDemo')}
              </button>
            )}
          </div>
        </header>

        <HubWorkspaceContent
          activeTab={activeTab}
          client={client}
          bizClient={bizClient}
          authToken={authToken}
          mode={mode}
          onDataMutated={refreshStatus}
          onReleasesChanged={() => void refreshPendingReleases()}
        />
      </div>
    </div>
  );
}

export default App;
