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
import { ModelGatewayPage } from './pages/ModelGatewayPage';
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

export interface AppProps {
  initialClient?: PlatformApiClient;
  initialRole?: VendorRole;
  initialMode?: ApiMode;
  initialTab?: NavTab;
}

export function App({
  initialClient,
  initialRole = 'vendor_super_admin',
  initialMode = 'demo',
  initialTab = 'tenants',
}: AppProps) {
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
  const [apiMode, setApiMode] = useState<ApiMode>(initialMode);
  const [activeTab, setActiveTab] = useState<NavTab>(initialTab);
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
    client.setMode(apiMode);
    void refreshAll();
  }, [client, apiMode, refreshAll]);

  function handleRoleChange(nextRole: VendorRole) {
    client.setRole(nextRole);
    setRole(nextRole);
    notify('info', t('app.roleSwitched', { role: nextRole }));
  }

  function handleApiModeChange(nextMode: ApiMode) {
    client.setMode(nextMode);
    setApiMode(nextMode);
    notify(
      'info',
      nextMode === 'live'
        ? t('app.modeSwitchedLive')
        : t('app.modeSwitchedDemo'),
    );
  }

  return (
    <div className="app-shell">
      <Header
        role={role}
        onRoleChange={handleRoleChange}
        apiMode={apiMode}
        onApiModeChange={handleApiModeChange}
      />

      <div className="app-body">
        <Sidebar
          activeTab={activeTab}
          onSelectTab={setActiveTab}
          tenantCount={tenants.length}
          providerCount={providers.length}
          trippedCount={usage?.tripped_tenants ?? 0}
          packCount={packs.length}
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
            </>
          )}
        </main>
      </div>
    </div>
  );
}

export default App;
