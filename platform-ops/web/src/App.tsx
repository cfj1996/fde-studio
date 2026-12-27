import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  createPlatformClient,
  type PlatformApiClient,
} from './api/platformClient';
import { Header } from './components/Header';
import { Sidebar } from './components/Sidebar';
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
        err instanceof Error ? err.message : '加载平台控制面数据失败',
      );
    } finally {
      setLoading(false);
    }
  }, [client, notify]);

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
    notify('info', `已切换厂商操作角色至 ${nextRole}`);
  }

  function handleApiModeChange(nextMode: ApiMode) {
    client.setMode(nextMode);
    setApiMode(nextMode);
    notify(
      'info',
      nextMode === 'live'
        ? '已切换至 Live API 模式（请求 /platform/v1/*）'
        : '已切换至本地 Demo 演练模式（确定性离线数据）',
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
                关闭
              </button>
            </div>
          )}

          {loading ? (
            <div className="card">
              <div className="card-body">正在加载平台厂商控制面数据...</div>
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
