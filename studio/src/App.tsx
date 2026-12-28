import React, { useEffect, useState } from 'react';
import {
  createDepsLockFromTemplate,
  createPackFromTemplate,
  type BenchmarkTemplateId,
} from './data/benchmarkTemplates';
import {
  fdeCliV2Bridge,
  FdeSidecarUnavailableError,
  type FdeCliV2Bridge,
} from './ipc/fdeCliBridge';
import type {
  BusinessPack,
  EffectiveStudioPolicy,
  LocalOverrides,
  PackDepsLock,
  PackValidationError,
  WidgetBuildResult,
} from './types/packContract';
import { parseModularPack } from './utils/packSerializer';
import {
  WorkbenchShell,
  type WorkbenchView,
} from './components/shell/WorkbenchShell';
import type { HubConnectionConfig } from './components/shell/ProjectLauncher';
import type { L2EditorSection, RightDrawerTab } from './components/shell/RightDynamicDrawer';
import {
  CapabilityNodeEditor,
  type L2EditorStep,
} from './components/editor/CapabilityNodeEditor';
import {
  MultiTierSimulator,
  type SimulationRegressionSummary,
} from './components/simulator/MultiTierSimulator';
import { LocalOverrideModal } from './components/simulator/LocalOverrideModal';
import { AiDraftDrawer } from './components/AiDraftDrawer';
import { GitSubmitPanel } from './components/ship/GitSubmitPanel';
import { useI18n } from './i18n';

const DEFAULT_HUB_CONFIG: HubConnectionConfig = {
  hubUrl: 'https://hub.internal.example.com',
  profile: 'dev',
  submitterToken: '',
};

function l2SectionToStep(section: L2EditorSection): L2EditorStep {
  if (section === 'pipeline') return 2;
  if (section === 'surface_guardrails') return 3;
  return 1;
}

export interface AppProps {
  initialPack?: BusinessPack | null;
  initialPackDir?: string;
  initialStudioPolicy?: EffectiveStudioPolicy | null;
  bridge?: FdeCliV2Bridge;
}

export const App: React.FC<AppProps> = ({
  initialPack = null,
  initialPackDir = './packs/order-refund-pack',
  initialStudioPolicy = null,
  bridge = fdeCliV2Bridge,
}) => {
  const { t } = useI18n();
  const [shellKey, setShellKey] = useState(0);
  const [pack, setPack] = useState<BusinessPack | null>(initialPack);
  const [packDir, setPackDir] = useState<string>(initialPackDir);
  const [depsLock, setDepsLock] = useState<PackDepsLock | null>(() =>
    initialPack ? createDepsLockFromTemplate('order-refund-pack') : null,
  );
  const [hubConfig, setHubConfig] = useState<HubConnectionConfig>(DEFAULT_HUB_CONFIG);
  const [isSyncingHub, setIsSyncingHub] = useState(false);
  const [launcherError, setLauncherError] = useState<string | null>(null);
  const [recentLocalPaths, setRecentLocalPaths] = useState<string[]>([
    './packs/order-refund-pack',
    './packs/store-replenish-pack',
    './packs/mall-listing-pack',
  ]);

  const [activeView, setActiveView] = useState<WorkbenchView>('graph');
  const [rightDrawer, setRightDrawer] = useState<RightDrawerTab>('inspector');
  const [l2Step, setL2Step] = useState<L2EditorStep>(1);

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

  const [externalDiagnostics, setExternalDiagnostics] = useState<
    PackValidationError[] | undefined
  >(undefined);
  const [studioPolicy, setStudioPolicy] = useState<EffectiveStudioPolicy | null>(
    initialStudioPolicy,
  );
  const [simulationSummary, setSimulationSummary] = useState<SimulationRegressionSummary | null>(
    null,
  );
  const [aiDraftedNodes, setAiDraftedNodes] = useState<string[]>([]);
  const [widgetBuildResults] = useState<Record<string, WidgetBuildResult>>({});

  // Load cached offline Hub StudioPolicy on startup (Review Focus #4)
  useEffect(() => {
    if (initialStudioPolicy) return;
    let cancelled = false;
    (async () => {
      try {
        const policy = await bridge.getCachedStudioPolicy();
        if (!cancelled && policy) {
          setStudioPolicy(policy);
        }
      } catch {
        // Sidecar unavailable in pure browser mode
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [bridge, initialStudioPolicy]);

  const handleOpenLocalPack = async (localPath: string) => {
    const trimmed = localPath.trim();
    if (!trimmed) return;
    setLauncherError(null);
    setPackDir(trimmed);

    try {
      const files = await bridge.readLocalGitPack(trimmed);
      const loaded = parseModularPack(files);
      setPack(loaded);
      setExternalDiagnostics(undefined);
      setRecentLocalPaths((prev) => [trimmed, ...prev.filter((p) => p !== trimmed)].slice(0, 6));
      setShellKey((k) => k + 1);
      // Best-effort load .fde-local.json overrides
      try {
        const diskOverrides = await bridge.readLocalOverrides(trimmed);
        if (diskOverrides && Object.keys(diskOverrides).length > 0) {
          setLocalOverrides((prev) => ({ ...prev, ...diskOverrides }));
        }
      } catch {
        // Optional
      }
    } catch (err) {
      if (err instanceof FdeSidecarUnavailableError) {
        // Standalone browser preview fallback: load matching benchmark template so UI stays navigable
        const fallbackId: BenchmarkTemplateId = trimmed.includes('store')
          ? 'store-replenish-pack'
          : trimmed.includes('mall')
            ? 'mall-listing-pack'
            : 'order-refund-pack';
        setPack(createPackFromTemplate(fallbackId));
        setDepsLock(createDepsLockFromTemplate(fallbackId));
        setRecentLocalPaths((prev) => [trimmed, ...prev.filter((p) => p !== trimmed)].slice(0, 6));
        setShellKey((k) => k + 1);
      } else {
        setLauncherError(err instanceof Error ? err.message : String(err));
      }
    }
  };

  const handleCreateFromTemplate = (
    templateId: BenchmarkTemplateId,
    createdPack: BusinessPack,
  ) => {
    setLauncherError(null);
    setPack(createdPack);
    setDepsLock(createDepsLockFromTemplate(templateId));
    setPackDir(`./packs/${templateId}`);
    setExternalDiagnostics(undefined);
    setSimulationSummary(null);
    setAiDraftedNodes([]);
  };

  const handleSyncHubCatalog = async (cfg: HubConnectionConfig) => {
    setIsSyncingHub(true);
    setLauncherError(null);
    try {
      const res = await bridge.syncHubCatalog({
        hubUrl: cfg.hubUrl,
        token: cfg.submitterToken,
        packDir,
      });
      if (res.studioPolicy) {
        setStudioPolicy(res.studioPolicy);
      }
    } catch (err) {
      if (!(err instanceof FdeSidecarUnavailableError)) {
        setLauncherError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      setIsSyncingHub(false);
    }
  };

  return (
    <WorkbenchShell
      key={shellKey}
      pack={pack}
      depsLock={depsLock}
      hubConfig={hubConfig}
      recentLocalPaths={recentLocalPaths}
      isSyncingHub={isSyncingHub}
      launcherError={launcherError}
      diagnostics={externalDiagnostics}
      activeView={activeView}
      rightDrawer={rightDrawer}
      onPackChange={(next) => {
        setPack(next);
        setExternalDiagnostics(undefined);
      }}
      onOpenLocalPack={(p) => void handleOpenLocalPack(p)}
      onCreateFromTemplate={handleCreateFromTemplate}
      onHubConfigChange={setHubConfig}
      onSyncHubCatalog={(cfg) => void handleSyncHubCatalog(cfg)}
      onActiveViewChange={setActiveView}
      onRightDrawerChange={setRightDrawer}
      onDiagnosticJump={(target) => {
        if (target.l2Section) {
          setL2Step(l2SectionToStep(target.l2Section));
        }
      }}
      renderNodeEditor={(ctx) => {
        const capId = ctx.selectedCapabilityId ?? Object.keys(ctx.pack.capabilities)[0];
        if (!capId) {
          return (
            <section className="card">
              <p className="small muted">{t('app.selectCapForL2')}</p>
            </section>
          );
        }
        return (
          <CapabilityNodeEditor
            pack={ctx.pack}
            capabilityId={capId}
            packDir={packDir}
            packDepsLock={ctx.depsLock ?? undefined}
            activeStep={l2Step}
            onStepChange={setL2Step}
            onChangePack={ctx.onPackChange}
            onBackToGraph={() => ctx.onChangeView('graph')}
            onOpenSimulator={() => ctx.onChangeView('simulator')}
            onSyncKnowledgeFromHub={() => handleSyncHubCatalog(hubConfig)}
            syncingHub={isSyncingHub}
            bridge={bridge}
          />
        );
      }}
      renderSimulator={(ctx) => {
        const capId = ctx.selectedCapabilityId ?? Object.keys(ctx.pack.capabilities)[0];
        if (!capId) {
          return (
            <section className="card">
              <p className="small muted">{t('app.selectCapForSim')}</p>
            </section>
          );
        }
        return (
          <MultiTierSimulator
            pack={ctx.pack}
            capabilityId={capId}
            packDir={packDir}
            overrides={localOverrides}
            onChangeOverrides={setLocalOverrides}
            onHandoffNavigate={(node) => {
              if (ctx.pack.capabilities[node.capabilityId]) {
                ctx.onSelectNode({ kind: 'capability', id: node.capabilityId });
              }
            }}
            onSimulationSummaryChange={setSimulationSummary}
            bridge={bridge}
          />
        );
      }}
      renderAiDrawer={(ctx) => (
        <AiDraftDrawer
          embedded
          pack={ctx.pack}
          packDir={packDir}
          selectedCapabilityId={ctx.selectedCapabilityId}
          studioPolicy={studioPolicy}
          aiDraftedNodes={aiDraftedNodes}
          onApplyDraft={(nextPack, appliedNodes) => {
            ctx.onPackChange(nextPack);
            setAiDraftedNodes((prev) => Array.from(new Set([...prev, ...appliedNodes])));
          }}
          bridge={bridge}
        />
      )}
      renderGitDrawer={(ctx) => (
        <GitSubmitPanel
          pack={ctx.pack}
          packDir={packDir}
          hubConfig={hubConfig}
          simulationSummary={simulationSummary}
          aiDraftedNodes={aiDraftedNodes}
          onMarkAiNodesReviewed={() => setAiDraftedNodes([])}
          widgetBuildResults={widgetBuildResults}
          onJumpToSimulator={() => ctx.onChangeView('simulator')}
          bridge={bridge}
        />
      )}
      renderLocalOverridesOverlay={(ctx) => (
        <LocalOverrideModal
          pack={ctx.pack}
          capabilityId={ctx.selectedCapabilityId}
          packDir={packDir}
          overrides={localOverrides}
          onChangeOverrides={setLocalOverrides}
          onClose={ctx.onClose}
          bridge={bridge}
        />
      )}
    />
  );
};

export default App;
