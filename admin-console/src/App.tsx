import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Activity,
  BookOpen,
  Cable,
  ClipboardCheck,
  PackageCheck,
  PowerOff,
  Server,
  UserPlus,
  Users,
} from 'lucide-react';
import {
  createControlClient,
  type ControlPlaneClient,
} from './api/controlClient';
import type { HubStatusSummaryDTO } from './api/types';
import { EnvBadge } from './components/StatusBadges';
import { LanguageSwitcher, useI18n } from './i18n';
import { ConnectorsPage } from './pages/ConnectorsPage';
import { PacksPage } from './pages/PacksPage';
import { IdentityOpsPage } from './pages/IdentityOpsPage';
import { AuditKillSwitchPage } from './pages/AuditKillSwitchPage';
import { SubmissionsReviewPage } from './pages/SubmissionsReviewPage';
import { KnowledgeBasePage } from './pages/KnowledgeBasePage';
import { AccountsPage } from './pages/AccountsPage';
import { AcceptInvitePage } from './pages/AcceptInvitePage';
import { LoginPage } from './pages/LoginPage';
import { RegisterPage } from './pages/RegisterPage';
import { ResetPasswordPage } from './pages/ResetPasswordPage';

export type WorkspaceTab =
  | 'connectors'
  | 'submissions'
  | 'packs'
  | 'knowledge'
  | 'identity'
  | 'accounts'
  | 'audit';

const VALID_HUB_TABS: WorkspaceTab[] = [
  'connectors',
  'submissions',
  'packs',
  'knowledge',
  'identity',
  'accounts',
  'audit',
];

function readHubTabFromHash(fallback: WorkspaceTab): WorkspaceTab {
  if (typeof window === 'undefined') return fallback;
  const raw = window.location.hash.replace(/^#\/?/, '').split('?')[0] as WorkspaceTab;
  return VALID_HUB_TABS.includes(raw) ? raw : fallback;
}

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

export interface AppProps {
  client?: ControlPlaneClient;
  initialTab?: WorkspaceTab;
  requireLogin?: boolean;
}

export function App({
  client: injectedClient,
  initialTab = 'connectors',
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
  const client = useMemo(
    () =>
      injectedClient ??
      createControlClient({
        baseUrl: import.meta.env.VITE_HUB_CONTROL_URL ?? '/hub/api',
        mode: import.meta.env.VITE_HUB_CONTROL_MODE === 'live' ? 'live' : 'demo',
        fallbackToDemoOnNetworkError: true,
        initialHubEnv: 'prod',
      }),
    [injectedClient],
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

  const handleToggleConnectionMode = () => {
    const next = mode === 'demo' ? 'live' : 'demo';
    client.configure({ mode: next });
    setMode(next);
    void refreshStatus();
  };

  // Detect one-time invite link: ?invite_id=...&token=...
  const inviteParams = useMemo(() => {
    if (typeof window === 'undefined') return null;
    const sp = new URLSearchParams(window.location.search);
    const inviteId = sp.get('invite_id');
    const token = sp.get('token');
    if (inviteId && token) {
      return { inviteId, token, tenantId: sp.get('tenant_id') ?? undefined };
    }
    return null;
  }, []);

  // Detect one-time enterprise registration link: ?reg_id=...&token=...
  const regParams = useMemo(() => {
    if (typeof window === 'undefined') return null;
    const sp = new URLSearchParams(window.location.search);
    const regId = sp.get('reg_id');
    const token = sp.get('token');
    if (regId && token) {
      return { regId, token };
    }
    return null;
  }, []);

  // Detect one-time password reset link: ?reset_id=...&token=...
  const resetParams = useMemo(() => {
    if (typeof window === 'undefined') return null;
    const sp = new URLSearchParams(window.location.search);
    const resetId = sp.get('reset_id');
    const token = sp.get('token');
    if (resetId && token) {
      return { resetId, token };
    }
    return null;
  }, []);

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
  }, [client, requireLogin, inviteParams, inviteDismissed, regParams, regDismissed, resetParams, resetDismissed, showRegister]);

  if (resetParams && !resetDismissed) {
    return (
      <ResetPasswordPage
        resetId={resetParams.resetId}
        token={resetParams.token}
        onDone={(info) => {
          window.history.replaceState({}, '', window.location.pathname);
          if (info) {
            setLoginPrefill({ tenantId: info.tenantId, email: info.email });
          }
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
          if (regParams) {
            window.history.replaceState({}, '', window.location.pathname);
          }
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
            setLoginPrefill({
              tenantId: activated.tenantId,
              email: activated.email,
            });
          }
          setInviteDismissed(true);
        }}
      />
    );
  }

  if (requireLogin && !sessionChecked && !isDemoSession) {
    return null;
  }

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
      {/* Left Sidebar Navigation */}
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

        <nav className="sidebar-nav">
          <button
            type="button"
            className={`nav-item ${activeTab === 'connectors' ? 'active' : ''}`}
            onClick={() => setActiveTab('connectors')}
            aria-current={activeTab === 'connectors' ? 'page' : undefined}
          >
            <Cable size={16} />
            <span>{t('app.nav.connectors')}</span>
            {status && status.openCircuitBreakers > 0 && (
              <span className="nav-badge danger" title={t('app.nav.connectors.cbTooltip')}>
                {t('app.nav.connectors.cbBadge', { count: status.openCircuitBreakers })}
              </span>
            )}
          </button>

          <button
            type="button"
            className={`nav-item ${activeTab === 'submissions' ? 'active' : ''}`}
            onClick={() => setActiveTab('submissions')}
            aria-current={activeTab === 'submissions' ? 'page' : undefined}
          >
            <ClipboardCheck size={16} />
            <span>{t('app.nav.submissions')}</span>
            {status && (status.pendingSubmissions ?? 0) > 0 && (
              <span className="nav-badge warn" title={t('app.nav.submissions.pendingTooltip')}>
                {status.pendingSubmissions}
              </span>
            )}
          </button>

          <button
            type="button"
            className={`nav-item ${activeTab === 'packs' ? 'active' : ''}`}
            onClick={() => setActiveTab('packs')}
            aria-current={activeTab === 'packs' ? 'page' : undefined}
          >
            <PackageCheck size={16} />
            <span>{t('app.nav.packs')}</span>
          </button>

          <button
            type="button"
            className={`nav-item ${activeTab === 'knowledge' ? 'active' : ''}`}
            onClick={() => setActiveTab('knowledge')}
            aria-current={activeTab === 'knowledge' ? 'page' : undefined}
          >
            <BookOpen size={16} />
            <span>{t('app.nav.knowledge')}</span>
          </button>

          <button
            type="button"
            className={`nav-item ${activeTab === 'accounts' ? 'active' : ''}`}
            onClick={() => setActiveTab('accounts')}
            aria-current={activeTab === 'accounts' ? 'page' : undefined}
          >
            <UserPlus size={16} />
            <span>账号与邀请</span>
          </button>

          <button
            type="button"
            className={`nav-item ${activeTab === 'identity' ? 'active' : ''}`}
            onClick={() => setActiveTab('identity')}
            aria-current={activeTab === 'identity' ? 'page' : undefined}
          >
            <Users size={16} />
            <span>{t('app.nav.identity')}</span>
          </button>

          <button
            type="button"
            className={`nav-item ${activeTab === 'audit' ? 'active' : ''}`}
            onClick={() => setActiveTab('audit')}
            aria-current={activeTab === 'audit' ? 'page' : undefined}
          >
            <PowerOff size={16} />
            <span>{t('app.nav.audit')}</span>
            {status && (status.lockedManualReviews > 0 || status.activeKillSwitches > 0) && (
              <span className="nav-badge danger">
                {status.lockedManualReviews + status.activeKillSwitches}
              </span>
            )}
          </button>
        </nav>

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

      {/* Main Workspace Area */}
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
            <button
              type="button"
              className="btn btn-sm"
              onClick={handleToggleConnectionMode}
            >
              {mode === 'demo' ? t('app.topbar.switchToLive') : t('app.topbar.switchToDemo')}
            </button>
          </div>
        </header>

        <main className="workspace-body">
          {activeTab === 'connectors' && (
            <ConnectorsPage client={client} onDataMutated={refreshStatus} />
          )}
          {activeTab === 'submissions' && (
            <SubmissionsReviewPage client={client} onDataMutated={refreshStatus} />
          )}
          {activeTab === 'packs' && (
            <PacksPage client={client} onDataMutated={refreshStatus} />
          )}
          {activeTab === 'knowledge' && (
            <KnowledgeBasePage client={client} onDataMutated={refreshStatus} />
          )}
          {activeTab === 'accounts' && (
            <AccountsPage
              accessToken={authToken === 'bypass' ? null : authToken}
              mode={mode}
            />
          )}
          {activeTab === 'identity' && (
            <IdentityOpsPage client={client} onDataMutated={refreshStatus} />
          )}
          {activeTab === 'audit' && (
            <AuditKillSwitchPage client={client} onDataMutated={refreshStatus} />
          )}
        </main>
      </div>
    </div>
  );
}

export default App;
