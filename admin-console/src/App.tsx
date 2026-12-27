import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Activity,
  BookOpen,
  Cable,
  ClipboardCheck,
  PackageCheck,
  PowerOff,
  Server,
  Shield,
  Users,
} from 'lucide-react';
import {
  createControlClient,
  type ControlPlaneClient,
} from './api/controlClient';
import type { HubStatusSummaryDTO } from './api/types';
import { EnvBadge } from './components/StatusBadges';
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
      <aside className="sidebar" aria-label="Admin Console Navigation">
        <div className="sidebar-brand">
          <div className="sidebar-brand-icon">
            <Shield size={18} />
          </div>
          <div>
            <div className="sidebar-brand-title">Enterprise Hub</div>
            <div className="sidebar-brand-sub">IT &amp; Security Admin Console</div>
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
            <span>Connectors &amp; Secrets</span>
            {status && status.openCircuitBreakers > 0 && (
              <span className="nav-badge danger" title="Open circuit breakers">
                {status.openCircuitBreakers} CB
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
            <span>Submissions Review</span>
            {status && (status.pendingSubmissions ?? 0) > 0 && (
              <span className="nav-badge warn" title="Pending FDE submissions">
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
            <span>Packs &amp; Releases</span>
          </button>

          <button
            type="button"
            className={`nav-item ${activeTab === 'knowledge' ? 'active' : ''}`}
            onClick={() => setActiveTab('knowledge')}
            aria-current={activeTab === 'knowledge' ? 'page' : undefined}
          >
            <BookOpen size={16} />
            <span>Rule Knowledge Base</span>
          </button>

          <button
            type="button"
            className={`nav-item ${activeTab === 'identity' ? 'active' : ''}`}
            onClick={() => setActiveTab('identity')}
            aria-current={activeTab === 'identity' ? 'page' : undefined}
          >
            <Users size={16} />
            <span>Identity &amp; Platform Ops</span>
          </button>

          <button
            type="button"
            className={`nav-item ${activeTab === 'audit' ? 'active' : ''}`}
            onClick={() => setActiveTab('audit')}
            aria-current={activeTab === 'audit' ? 'page' : undefined}
          >
            <PowerOff size={16} />
            <span>Audit, Locks &amp; Kill-Switch</span>
            {status && (status.lockedManualReviews > 0 || status.activeKillSwitches > 0) && (
              <span className="nav-badge danger">
                {status.lockedManualReviews + status.activeKillSwitches}
              </span>
            )}
          </button>
        </nav>

        <div className="sidebar-footer">
          <div>
            <strong>Boundary Isolation (§3.1)</strong>
          </div>
          <div>Zero LLM Loop · Zero Code Sandbox · Zero Business RBAC Table</div>
          {status && (
            <div className="mono">
              {status.hubVersion} · {status.replicaCount} replicas
            </div>
          )}
        </div>
      </aside>

      {/* Main Workspace Area */}
      <div className="main-area">
        <header className="topbar" aria-label="Hub Runtime Health">
          <div className="topbar-left">
            {status ? (
              <>
                <EnvBadge env={status.hubEnv} labelPrefix="ENV" />

                <span
                  className={`badge ${
                    status.healthyPermissionProviders === status.totalPermissionProviders
                      ? 'badge-ok'
                      : 'badge-warn'
                  }`}
                  data-testid="topbar-perm-health"
                >
                  <Activity size={12} />
                  Fail-Closed Perms: {status.healthyPermissionProviders}/
                  {status.totalPermissionProviders} Healthy
                </span>

                <span
                  className={`badge ${
                    status.openCircuitBreakers > 0 ? 'badge-danger' : 'badge-ok'
                  }`}
                  data-testid="topbar-cb-health"
                >
                  <Server size={12} />
                  {status.openCircuitBreakers > 0
                    ? `Circuit Breakers: ${status.openCircuitBreakers} OPEN`
                    : 'Circuit Breakers: All Closed'}
                </span>

                {status.activeKillSwitches > 0 && (
                  <span className="badge badge-danger" data-testid="topbar-active-killswitches">
                    <PowerOff size={12} />
                    {status.activeKillSwitches} Kill-Switch Active
                  </span>
                )}
              </>
            ) : (
              <span className="muted">Connecting to Control Plane...</span>
            )}
          </div>

          <div className="topbar-right">
            <span className="badge badge-neutral" data-testid="topbar-connection-mode">
              API: {mode === 'live' ? 'Live /control/v1' : 'Demo Fallback'}
            </span>
            <button
              type="button"
              className="btn btn-sm"
              onClick={handleToggleConnectionMode}
            >
              Switch to {mode === 'demo' ? 'Live Hub' : 'Demo Mode'}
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
