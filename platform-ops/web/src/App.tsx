import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  createPlatformClient,
  type PlatformApiClient,
} from './api/platformClient';
import { Header } from './components/Header';
import { Sidebar } from './components/Sidebar';
import { useI18n } from './i18n';
import { BillingQuotaPage } from './pages/BillingQuotaPage';
import { DistributionPage } from './pages/DistributionPage';
import { LoginPage } from './pages/LoginPage';
import { ModelGatewayPage } from './pages/ModelGatewayPage';
import { OperatorsPage } from './pages/OperatorsPage';
import { TenantsPage } from './pages/TenantsPage';
import type {
  ApiMode,
  LLMProvider,
  NavTab,
  OfficialPackRelease,
  ProviderHealth,
  RoutingPolicy,
  Tenant,
  TenantPackEntitlement,
  UsageSummaryResponse,
  VendorAuditLog,
  VendorRole,
} from './types/platform';

const VALID_OPS_TABS: NavTab[] = ['tenants', 'gateway', 'billing', 'distribution', 'operators'];

function readOpsTabFromHash(fallback: NavTab): NavTab {
  if (typeof window === 'undefined') return fallback;
  const raw = window.location.hash.replace(/^#\/?/, '').split('?')[0] as NavTab;
  return VALID_OPS_TABS.includes(raw) ? raw : fallback;
}

// Single-flight refresh promise prevents React 19 StrictMode double-mount from triggering RT replay revocation.
let opsRefreshInFlight: Promise<{
  access_token?: string;
  operator?: { role?: string; username?: string };
} | null> | null = null;

function refreshOpsSessionOnce() {
  if (!opsRefreshInFlight) {
    opsRefreshInFlight = fetch('/ops/api/platform/v1/auth/refresh', {
      method: 'POST',
      credentials: 'include',
    })
      .then(async (resp) => (resp.ok ? resp.json().catch(() => null) : null))
      .catch(() => null)
      .finally(() => {
        setTimeout(() => {
          opsRefreshInFlight = null;
        }, 0);
      });
  }
  return opsRefreshInFlight;
}

export interface AppProps {
  initialClient?: PlatformApiClient;
  initialRole?: VendorRole;
  initialMode?: ApiMode;
  initialTab?: NavTab;
  requireLogin?: boolean;
}

export function App({
  initialClient,
  initialRole = 'vendor_super_admin',
  initialMode = 'live',
  initialTab = 'tenants',
  requireLogin = !initialClient,
}: AppProps) {
  // Access Token lives strictly in React memory (long-lived RT stays in HttpOnly SameSite=Lax cookie).
  const [vendorToken, setVendorToken] = useState<string | null>(() =>
    !requireLogin ? 'test-bypass' : null,
  );
  const [sessionChecked, setSessionChecked] = useState(!requireLogin);
  const { t } = useI18n();
  const client = useMemo(
    () =>
      initialClient ??
      createPlatformClient({
        mode: initialMode,
        role: initialRole,
      }),
    [initialClient, initialMode, initialRole],
  );

  const [role, setRole] = useState<VendorRole>(initialRole);
  const [operatorName, setOperatorName] = useState<string>('admin');
  const [apiMode] = useState<ApiMode>(() => initialClient?.getMode() ?? initialMode);
  const [activeTab, setActiveTabState] = useState<NavTab>(() =>
    readOpsTabFromHash(initialTab),
  );
  const setActiveTab = useCallback((tab: NavTab) => {
    setActiveTabState(tab);
    if (typeof window !== 'undefined' && window.location.hash !== `#/${tab}`) {
      window.history.replaceState(null, '', `#/${tab}`);
    }
  }, []);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onHash = () => setActiveTabState(readOpsTabFromHash(initialTab));
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, [initialTab]);
  const [toast, setToast] = useState<{ kind: 'info' | 'error'; text: string } | null>(
    null,
  );

  const [tenants, setTenants] = useState<Tenant[]>([]);
  const [providers, setProviders] = useState<LLMProvider[]>([]);
  const [healthList, setHealthList] = useState<ProviderHealth[]>([]);
  const [policies, setPolicies] = useState<RoutingPolicy[]>([]);
  const [usage, setUsage] = useState<UsageSummaryResponse | null>(null);
  const [packs, setPacks] = useState<OfficialPackRelease[]>([]);
  const [entitlements, setEntitlements] = useState<TenantPackEntitlement[]>([]);
  const [auditLogs, setAuditLogs] = useState<VendorAuditLog[]>([]);
  const [loading, setLoading] = useState(true);

  const notify = useCallback((kind: 'info' | 'error', text: string) => {
    setToast({ kind, text });
  }, []);

  const refreshAll = useCallback(async () => {
    try {
      const [
        nextTenants,
        nextProviders,
        nextHealth,
        nextPolicies,
        nextUsage,
        nextPacks,
        nextAudit,
      ] = await Promise.all([
        client.listTenants(),
        client.listProviders(),
        client.listProviderHealth(),
        client.listRoutingPolicies(),
        client.getUsageSummary(),
        client.listPacks(),
        client.listAuditLogs(),
      ]);
      const nextEntitlements = await client.listEntitlements(nextTenants);

      setTenants(nextTenants);
      setProviders(nextProviders);
      setHealthList(nextHealth);
      setPolicies(nextPolicies);
      setUsage(nextUsage);
      setPacks(nextPacks);
      setEntitlements(nextEntitlements);
      setAuditLogs(nextAudit);
    } catch (err) {
      notify(
        'error',
        err instanceof Error ? err.message : t('app.loadError'),
      );
    } finally {
      setLoading(false);
    }
  }, [client, notify, t]);

  useEffect(() => {
    client.setRole(role);
  }, [client, role]);

  useEffect(() => {
    if (vendorToken && vendorToken !== 'test-bypass') {
      client.setToken(vendorToken);
    }
  }, [client, vendorToken]);

  useEffect(() => {
    if (requireLogin && !vendorToken) return;
    client.setMode(apiMode);
    void refreshAll();
  }, [client, apiMode, refreshAll, requireLogin, vendorToken]);

  async function handleLogout() {
    try {
      await fetch('/ops/api/platform/v1/auth/logout', {
        method: 'POST',
        credentials: 'include',
        headers:
          vendorToken && vendorToken !== 'test-bypass'
            ? { Authorization: `Bearer ${vendorToken}` }
            : undefined,
      });
    } catch {
      // ignore network errors on logout
    }
    client.setToken('');
    setVendorToken(null);
  }

  useEffect(() => {
    if (!requireLogin) return;
    let cancelled = false;
    (async () => {
      try {
        const data = await refreshOpsSessionOnce();
        if (!cancelled && data?.access_token) {
          client.setToken(data.access_token);
          if (data.operator?.role) {
            client.setRole(data.operator.role as VendorRole);
            setRole(data.operator.role as VendorRole);
          }
          if (data.operator?.username) {
            client.setOperator(data.operator.username);
            setOperatorName(data.operator.username);
          }
          setVendorToken(data.access_token);
        }
      } finally {
        if (!cancelled) setSessionChecked(true);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [client, requireLogin]);

  if (requireLogin && !sessionChecked) {
    return null;
  }

  if (requireLogin && !vendorToken) {
    return (
      <LoginPage
        onLoginSuccess={({ token, username, role: nextRole }) => {
          const r = (nextRole as VendorRole) || 'vendor_super_admin';
          client.setToken(token);
          client.setRole(r);
          if (username) {
            client.setOperator(username);
            setOperatorName(username);
          }
          setRole(r);
          setVendorToken(token);
        }}
      />
    );
  }

  return (
    <div className="app-shell">
      <Header />

      <div className="app-body">
        <Sidebar
          activeTab={activeTab}
          onSelectTab={setActiveTab}
          tenantCount={tenants.length}
          providerCount={providers.length}
          trippedCount={usage?.tripped_tenants ?? 0}
          packCount={packs.length}
          username={operatorName}
          role={role}
          onLogout={() => void handleLogout()}
        />

        <main className="main-content">
          {toast && (
            <div
              className={`toast-banner ${toast.kind}`}
              role="status"
              data-testid="platform-toast"
            >
              <span>{toast.text}</span>
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                onClick={() => setToast(null)}
              >
                {t('common.close')}
              </button>
            </div>
          )}

          {loading ? (
            <div className="card">
              <div className="card-body">{t('common.loading')}</div>
            </div>
          ) : (
            <>
              {activeTab === 'tenants' && (
                <TenantsPage
                  client={client}
                  role={role}
                  tenants={tenants}
                  onRefresh={refreshAll}
                  onNotify={notify}
                />
              )}
              {activeTab === 'gateway' && (
                <ModelGatewayPage
                  client={client}
                  role={role}
                  providers={providers}
                  healthList={healthList}
                  policies={policies}
                  tenants={tenants}
                  onRefresh={refreshAll}
                  onNotify={notify}
                />
              )}
              {activeTab === 'billing' && (
                <BillingQuotaPage
                  client={client}
                  role={role}
                  usage={usage}
                  onRefresh={refreshAll}
                  onNotify={notify}
                />
              )}
              {activeTab === 'distribution' && (
                <DistributionPage
                  client={client}
                  role={role}
                  tenants={tenants}
                  packs={packs}
                  entitlements={entitlements}
                  auditLogs={auditLogs}
                  onRefresh={refreshAll}
                  onNotify={notify}
                />
              )}
              {activeTab === 'operators' && role === 'vendor_super_admin' && (
                <OperatorsPage client={client} currentUsername={operatorName} />
              )}
            </>
          )}
        </main>
      </div>
    </div>
  );
}

export default App;
