import { useCallback, useEffect, useRef, useState } from 'react';
import {
  createDepsLockFromTemplate,
  createPackFromTemplate,
} from '../data/benchmarkTemplates';
import type { FdeCliV2Bridge } from '../ipc/fdeCliBridge';
import {
  createInMemoryStudioEngineBridge,
  createStudioEngineBridge,
  type StudioEngineBridge,
} from '../ipc/studioEngineBridge';
import type {
  BusinessPack,
  EffectiveStudioPolicy,
  LocalOverrides,
  PackDepsLock,
} from '../types/packContract';
import type {
  ProjectCardSummary,
  TenantProfile,
  TopEntryTab,
  ViewportState,
} from '../types/workbench';
import { TenantStore } from '../state/tenantStore';

function createDefaultDemoEngineBridge(): StudioEngineBridge {
  const fallback = createInMemoryStudioEngineBridge({
    projects: [
      {
        summary: {
          projectId: 'proj_mall_refund',
          tenantId: 'tenant_acme',
          name: '商城售后与退款中心',
          namespace: 'order',
          packDir: './packs/order-refund-pack',
          sourceCount: 3,
          sourceSummary: '3 个资料源（OpenAPI / 退款规范 / 订单仓）',
          litCount: 1,
          totalCount: 3,
          pendingProposalCount: 1,
          latestReleaseVersion: '1.0.0',
          updatedAt: '2026-12-28T12:00:00Z',
        },
        pack: createPackFromTemplate('order-refund-pack'),
      },
      {
        summary: {
          projectId: 'proj_nova_wms',
          tenantId: 'tenant_nova',
          name: '诺瓦智能仓储系统',
          namespace: 'store',
          packDir: './packs/store-replenish-pack',
          sourceCount: 2,
          sourceSummary: '2 个资料源（WMS OpenAPI / 盘点制度）',
          litCount: 1,
          totalCount: 2,
          pendingProposalCount: 0,
          latestReleaseVersion: null,
          updatedAt: '2026-12-28T11:00:00Z',
        },
        pack: createPackFromTemplate('store-replenish-pack'),
      },
    ],
  });
  return createStudioEngineBridge(fallback);
}

export interface UseWorkspaceAppControllerParams {
  initialPack: BusinessPack | null;
  initialPackDir: string;
  initialStudioPolicy: EffectiveStudioPolicy | null;
  initialTenants: TenantProfile[];
  cliBridge: FdeCliV2Bridge;
  injectedEngineBridge?: StudioEngineBridge;
}

export function useWorkspaceAppController({
  initialPack,
  initialPackDir,
  initialStudioPolicy,
  initialTenants,
  cliBridge,
  injectedEngineBridge,
}: UseWorkspaceAppControllerParams) {
  const engineBridgeRef = useRef<StudioEngineBridge>(
    injectedEngineBridge ?? createDefaultDemoEngineBridge(),
  );
  const engineBridge = injectedEngineBridge ?? engineBridgeRef.current;

  const tenantStoreRef = useRef<TenantStore>(new TenantStore(initialTenants));
  const [, setTenantTick] = useState(0);

  const [activeEntry, setActiveEntry] = useState<TopEntryTab>('projects');
  const [projects, setProjects] = useState<ProjectCardSummary[]>([]);
  const [activeProject, setActiveProject] = useState<ProjectCardSummary | null>(() =>
    initialPack
      ? {
          projectId: `proj_${initialPack.manifest.id}`,
          tenantId: initialTenants[0]?.tenantId ?? 'tenant_acme',
          name: initialPack.manifest.name || initialPack.manifest.id,
          namespace: initialPack.manifest.namespace,
          packDir: initialPackDir,
          sourceCount: 1,
          litCount: 0,
          totalCount: Object.keys(initialPack.capabilities).length,
          pendingProposalCount: 0,
          updatedAt: new Date().toISOString(),
        }
      : null,
  );
  const [activePack, setActivePack] = useState<BusinessPack | null>(initialPack);
  const [activeViewport, setActiveViewport] = useState<ViewportState>({ x: 40, y: 40, zoom: 0.85 });
  const [depsLock, setDepsLock] = useState<PackDepsLock | null>(() =>
    initialPack ? createDepsLockFromTemplate('order-refund-pack') : null,
  );
  const [localOverrides, setLocalOverrides] = useState<LocalOverrides>({
    connector_urls: {},
    connector_headers: {},
    prod_domain_blocklist: ['*.prod.internal', 'prod.api.internal', 'api.prod.example.com'],
    pack_mounts: {},
    step_overrides: {},
    simulated_permissions: ['order-api::order:read', 'order-api::order:refund', 'wms-api::stock:read'],
    simulated_data_scopes: { store_ids: ['STORE-042'] },
    simulate_approver_confirm: false,
  });
  const [studioPolicy, setStudioPolicy] = useState<EffectiveStudioPolicy | null>(
    initialStudioPolicy,
  );
  const [pageError, setPageError] = useState<string | null>(null);

  useEffect(() => {
    const store = tenantStoreRef.current;
    const unsub = store.subscribe(() => setTenantTick((t) => t + 1));
    const unreg = store.registerResetHook(() => {
      setActiveProject(null);
      setActivePack(null);
      setProjects([]);
      setPageError(null);
      setActiveEntry('projects');
    });
    return () => {
      unsub();
      unreg();
    };
  }, []);

  const tenantState = tenantStoreRef.current.getState();
  const activeTenant = tenantStoreRef.current.getActiveTenant();
  const pendingSwitchTenant = tenantState.pendingSwitchTenantId
    ? tenantState.tenants.find((t) => t.tenantId === tenantState.pendingSwitchTenantId) ?? null
    : null;

  const reloadProjects = useCallback(async () => {
    try {
      const res = await engineBridge.workspaceListProjects(activeTenant.tenantId);
      setProjects(res.projects);
    } catch (err) {
      setPageError(err instanceof Error ? err.message : String(err));
    }
  }, [engineBridge, activeTenant.tenantId]);

  useEffect(() => {
    void reloadProjects();
  }, [reloadProjects]);

  useEffect(() => {
    if (initialStudioPolicy) return;
    let cancelled = false;
    void cliBridge
      .getCachedStudioPolicy()
      .then((policy) => {
        if (!cancelled && policy) setStudioPolicy(policy);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [cliBridge, initialStudioPolicy]);

  const handleOpenProject = async (proj: ProjectCardSummary) => {
    setPageError(null);
    const opened = await engineBridge.workspaceOpenProject(activeTenant.tenantId, proj.packDir);
    const loadedPack =
      (engineBridge.getProjectPack ? await engineBridge.getProjectPack(proj.packDir) : null) ?? {
        manifest: {
          id: `${proj.namespace}-pack`,
          name: proj.name,
          namespace: proj.namespace,
          version: '0.0.0-draft',
        },
        capabilities: {},
        connectors: {},
        surfaces: {},
        knowledge_docs: {},
        global_kb_refs: [],
      };
    setActiveProject(opened.project);
    setActivePack(loadedPack);
    setActiveViewport(opened.viewport);
    setDepsLock(createDepsLockFromTemplate('order-refund-pack'));
  };

  return {
    engineBridge,
    tenantStore: tenantStoreRef.current,
    tenantState,
    activeTenant,
    pendingSwitchTenant,
    activeEntry,
    setActiveEntry,
    projects,
    reloadProjects,
    activeProject,
    setActiveProject,
    activePack,
    setActivePack,
    activeViewport,
    depsLock,
    localOverrides,
    setLocalOverrides,
    studioPolicy,
    pageError,
    handleOpenProject,
  };
}
