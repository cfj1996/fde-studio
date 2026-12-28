import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Activity,
  BookOpen,
  Cable,
  ClipboardCheck,
  PackageCheck,
  PowerOff,
  Server,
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

export type WorkspaceTab =
  | 'connectors'
  | 'submissions'
  | 'packs'
  | 'knowledge'
  | 'identity'
  | 'audit';

export interface AppProps {
  client?: ControlPlaneClient;
  initialTab?: WorkspaceTab;
}

export function App({ client: injectedClient, initialTab = 'connectors' }: AppProps) {
  const { t } = useI18n();
  const client = useMemo(
    () =>
      injectedClient ??
      createControlClient({
        baseUrl: import.meta.env.VITE_HUB_CONTROL_URL ?? '',
        mode: import.meta.env.VITE_HUB_CONTROL_MODE === 'live' ? 'live' : 'demo',
        fallbackToDemoOnNetworkError: true,
        initialHubEnv: 'prod',
      }),
    [injectedClient],
  );

  const [activeTab, setActiveTab] = useState<WorkspaceTab>(initialTab);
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

  return (
    <div className="console-shell">
      {/* Left Sidebar Navigation */}
      <aside className="sidebar" aria-label={t('app.nav.aria')}>
        <div className="sidebar-brand">
          <img
            src="/icon.svg"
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
