import React, { useMemo, useState } from 'react';
import {
  createDepsLockFromTemplate,
  createPackFromTemplate,
  type BenchmarkTemplateId,
} from '../../data/benchmarkTemplates';
import {
  MAX_FOR_EACH_CONCURRENCY,
  MAX_FOR_EACH_ITEMS,
  MAX_PAGINATE_PAGES,
  MAX_READ_ONLY_RETRIES,
  type BusinessPack,
  type Capability,
  type PackDepsLock,
  type PackEnvTarget,
  type PackValidationError,
  type StepSpec,
} from '../../types/packContract';
import { PackTopologyGraph } from '../graph/PackTopologyGraph';
import { AssetTreeSidebar } from './AssetTreeSidebar';
import { GlobalHeader } from './GlobalHeader';
import { ProjectLauncher, type HubConnectionConfig } from './ProjectLauncher';
import type { StudioAuthSession } from '../../auth/studioAuth';
import {
  RightDynamicDrawer,
  type DiagnosticJumpTarget,
  type L2EditorSection,
  type RightDrawerTab,
  type SelectedNodeRef,
} from './RightDynamicDrawer';
import { useI18n } from '../../i18n';

export type WorkbenchView = 'graph' | 'node_editor' | 'simulator';

export interface WorkbenchSlotContext {
  pack: BusinessPack;
  depsLock: PackDepsLock | null;
  selectedCapabilityId: string | null;
  selectedNodeRef: SelectedNodeRef | null;
  focusedL2Section: L2EditorSection;
  focusedFieldPath: string | null;
  diagnostics: PackValidationError[];
  onPackChange: (nextPack: BusinessPack) => void;
  onSelectNode: (ref: SelectedNodeRef) => void;
  onChangeView: (view: WorkbenchView) => void;
  onOpenDrawer: (tab: RightDrawerTab) => void;
}

export interface WorkbenchShellProps {
  /** Controlled pack; if omitted, WorkbenchShell manages pack state starting at ProjectLauncher. */
  pack?: BusinessPack | null;
  initialPack?: BusinessPack | null;
  depsLock?: PackDepsLock | null;
  gitBranch?: string;
  targetEnv?: PackEnvTarget;
  /** External diagnostics (e.g. from real Go `fde-cli validate --draft`). Falls back to deterministic local checks. */
  diagnostics?: PackValidationError[];
  hubConfig?: HubConnectionConfig;
  recentLocalPaths?: string[];
  isSyncingHub?: boolean;
  launcherError?: string | null;
  authSession?: StudioAuthSession | null;
  onOpenAuth?: () => void;
  onLogout?: () => void;

  /** Controlled navigation state (optional — works seamlessly in uncontrolled mode too). */
  activeView?: WorkbenchView;
  selectedCapabilityId?: string | null;
  selectedNodeRef?: SelectedNodeRef | null;
  rightDrawer?: RightDrawerTab;

  /** Callbacks for Wave 3B integration. */
  onPackChange?: (pack: BusinessPack) => void;
  onOpenLocalPack?: (localPath: string) => void;
  onCreateFromTemplate?: (templateId: BenchmarkTemplateId, createdPack: BusinessPack) => void;
  onHubConfigChange?: (next: HubConnectionConfig) => void;
  onSyncHubCatalog?: (config: HubConnectionConfig) => void;
  onOpenLocalOverrides?: () => void;
  onActiveViewChange?: (view: WorkbenchView) => void;
  onSelectedCapabilityChange?: (capId: string | null) => void;
  onSelectedNodeChange?: (ref: SelectedNodeRef | null) => void;
  onRightDrawerChange?: (tab: RightDrawerTab) => void;
  onDiagnosticJump?: (target: DiagnosticJumpTarget) => void;

  /** Composable Wave 3B render slots. */
  renderNodeEditor?: (ctx: WorkbenchSlotContext) => React.ReactNode;
  renderSimulator?: (ctx: WorkbenchSlotContext) => React.ReactNode;
  renderAiDrawer?: (ctx: WorkbenchSlotContext) => React.ReactNode;
  renderGitDrawer?: (ctx: WorkbenchSlotContext) => React.ReactNode;
  renderInspectorExtra?: (ref: SelectedNodeRef, pack: BusinessPack) => React.ReactNode;
  renderLocalOverridesOverlay?: (ctx: WorkbenchSlotContext & { onClose: () => void }) => React.ReactNode;
}

function checkStepsQuick(
  pack: BusinessPack,
  steps: StepSpec[] | undefined,
  prefix: string,
  inLoop: boolean,
  errors: PackValidationError[],
): void {
  if (!steps) return;
  steps.forEach((step, idx) => {
    const path = `${prefix}.steps[${idx}]`;
    if (step.retry !== undefined && (step.retry < 0 || step.retry > MAX_READ_ONLY_RETRIES)) {
      errors.push({
        code: 'CAP_EXCEEDED',
        path: `${path}.retry`,
        message: `retry (${step.retry}) must be in [0, ${MAX_READ_ONLY_RETRIES}]`,
      });
    }
    if (step.op === 'for_each') {
      if (!step.max_items || step.max_items <= 0 || step.max_items > MAX_FOR_EACH_ITEMS) {
        errors.push({
          code: 'CAP_EXCEEDED',
          path: `${path}.max_items`,
          message: `for_each max_items must be in [1, ${MAX_FOR_EACH_ITEMS}]`,
        });
      }
      if (!step.concurrency || step.concurrency <= 0 || step.concurrency > MAX_FOR_EACH_CONCURRENCY) {
        errors.push({
          code: 'CAP_EXCEEDED',
          path: `${path}.concurrency`,
          message: `for_each concurrency must be in [1, ${MAX_FOR_EACH_CONCURRENCY}]`,
        });
      }
      checkStepsQuick(pack, step.steps, path, true, errors);
    } else if (step.op === 'paginate') {
      if (!step.max_pages || step.max_pages <= 0 || step.max_pages > MAX_PAGINATE_PAGES) {
        errors.push({
          code: 'CAP_EXCEEDED',
          path: `${path}.max_pages`,
          message: `paginate max_pages must be in [1, ${MAX_PAGINATE_PAGES}]`,
        });
      }
    } else if (step.op === 'call') {
      if (step.connector_id && step.endpoint_id) {
        const ep = pack.connectors?.[step.connector_id]?.endpoints?.[step.endpoint_id];
        if (!ep) {
          errors.push({
            code: 'UNDECLARED_ENDPOINT',
            path,
            message: `Endpoint ${step.connector_id}.${step.endpoint_id} is not declared`,
          });
        } else if (ep.kind === 'mutation' && (inLoop || (step.retry ?? 0) > 0)) {
          errors.push({
            code: 'MUTATION_IN_LOOP_OR_RETRY',
            path,
            message: `Mutation endpoint ${ep.id ?? step.endpoint_id} is forbidden inside loop or with retry > 0`,
          });
        }
      }
    } else if (step.op === 'sequence' || step.op === 'parallel') {
      checkStepsQuick(pack, step.steps, path, inLoop, errors);
    } else if (step.op === 'switch') {
      (step.cases ?? []).forEach((c, ci) =>
        checkStepsQuick(pack, c.steps, `${path}.cases[${ci}]`, inLoop, errors),
      );
      checkStepsQuick(pack, step.default, `${path}.default`, inLoop, errors);
    }
  });
}

/**
 * Lightweight client-side mirror of Go `hub/internal/pack/loader.go` static checks
 * used when external `fde-cli validate` diagnostics have not been supplied yet.
 */
export function runQuickStaticChecks(pack: BusinessPack): PackValidationError[] {
  const errors: PackValidationError[] = [];
  if (!pack.manifest.id?.trim()) {
    errors.push({ code: 'INVALID_MANIFEST', path: 'manifest.id', message: 'manifest.id is required' });
  }
  if (!/^[a-z][a-z0-9_-]*$/.test(pack.manifest.namespace || '')) {
    errors.push({
      code: 'NAMESPACE_VIOLATION',
      path: 'manifest.namespace',
      message: `invalid namespace "${pack.manifest.namespace}"`,
    });
  }

  const nsPrefix = `${pack.manifest.namespace}.`;
  for (const [capKey, cap] of Object.entries(pack.capabilities ?? {})) {
    const capPath = `capabilities.${capKey}`;
    if (pack.manifest.namespace && !capKey.startsWith(nsPrefix)) {
      errors.push({
        code: 'NAMESPACE_VIOLATION',
        path: capPath,
        message: `capability "${capKey}" must start with "${nsPrefix}"`,
      });
    }
    if (cap.surface_id && !pack.surfaces?.[cap.surface_id]) {
      errors.push({
        code: 'UNKNOWN_SURFACE',
        path: `${capPath}.surface_id`,
        message: `surface "${cap.surface_id}" is not declared`,
      });
    }
    if (
      (cap.save_endpoints && cap.save_endpoints.length > 1) ||
      (cap.save_endpoint && cap.save_endpoints && cap.save_endpoints.length > 0)
    ) {
      errors.push({
        code: 'MULTIPLE_WRITE_ENDPOINTS',
        path: `${capPath}.save_endpoints`,
        message: 'Strict single-write-endpoint rule violated',
      });
    }
    if (cap.query_pipeline) {
      if (!cap.query_pipeline.timeout?.trim()) {
        errors.push({
          code: 'MISSING_TIMEOUT',
          path: `${capPath}.query_pipeline.timeout`,
          message: 'pipeline timeout is mandatory',
        });
      }
      checkStepsQuick(pack, cap.query_pipeline.steps, `${capPath}.query_pipeline`, false, errors);
    }
  }

  for (const [docKey, doc] of Object.entries(pack.knowledge_docs ?? {})) {
    if (!doc.required_permissions?.keys || doc.required_permissions.keys.length === 0) {
      errors.push({
        code: 'KNOWLEDGE_MISSING_PERMISSIONS',
        path: `knowledge_docs.${docKey}.required_permissions`,
        message: `knowledge doc "${docKey}" must declare required_permissions.keys`,
      });
    }
  }

  return errors;
}

const DEFAULT_HUB_CONFIG: HubConnectionConfig = {
  hubUrl: 'https://hub.internal.example.com',
  profile: 'dev',
  submitterToken: '',
};

export const WorkbenchShell: React.FC<WorkbenchShellProps> = ({
  pack: controlledPack,
  initialPack = null,
  depsLock: controlledDepsLock,
  gitBranch = 'main',
  targetEnv,
  diagnostics: controlledDiagnostics,
  hubConfig: controlledHubConfig,
  recentLocalPaths = [],
  isSyncingHub = false,
  launcherError = null,
  authSession = null,
  onOpenAuth,
  onLogout,
  activeView: controlledActiveView,
  selectedCapabilityId: controlledCapId,
  selectedNodeRef: controlledNodeRef,
  rightDrawer: controlledRightDrawer,
  onPackChange,
  onOpenLocalPack,
  onCreateFromTemplate,
  onHubConfigChange,
  onSyncHubCatalog,
  onOpenLocalOverrides,
  onActiveViewChange,
  onSelectedCapabilityChange,
  onSelectedNodeChange,
  onRightDrawerChange,
  onDiagnosticJump,
  renderNodeEditor,
  renderSimulator,
  renderAiDrawer,
  renderGitDrawer,
  renderInspectorExtra,
  renderLocalOverridesOverlay,
}) => {
  const { t } = useI18n();
  const [internalPack, setInternalPack] = useState<BusinessPack | null>(initialPack);
  const [internalDepsLock, setInternalDepsLock] = useState<PackDepsLock | null>(null);
  const [showLauncher, setShowLauncher] = useState<boolean>(
    (controlledPack ?? initialPack) === null,
  );
  const [internalHubConfig, setInternalHubConfig] = useState<HubConnectionConfig>(
    controlledHubConfig ?? DEFAULT_HUB_CONFIG,
  );
  const [internalView, setInternalView] = useState<WorkbenchView>('graph');
  const [internalCapId, setInternalCapId] = useState<string | null>(() => {
    const p = controlledPack ?? initialPack;
    return p ? Object.keys(p.capabilities)[0] ?? null : null;
  });
  const [internalNodeRef, setInternalNodeRef] = useState<SelectedNodeRef | null>(null);
  const [internalDrawer, setInternalDrawer] = useState<RightDrawerTab>('inspector');
  const [focusedL2Section, setFocusedL2Section] = useState<L2EditorSection>('permissions_kb');
  const [focusedFieldPath, setFocusedFieldPath] = useState<string | null>(null);
  const [localOverridesOpen, setLocalOverridesOpen] = useState(false);

  const pack = controlledPack !== undefined ? controlledPack : internalPack;
  const depsLock = controlledDepsLock !== undefined ? controlledDepsLock : internalDepsLock;
  const hubConfig = controlledHubConfig ?? internalHubConfig;
  const activeView = controlledActiveView ?? internalView;
  const selectedCapabilityId =
    controlledCapId !== undefined
      ? controlledCapId
      : internalCapId ?? (pack ? Object.keys(pack.capabilities)[0] ?? null : null);
  const selectedNodeRef = controlledNodeRef !== undefined ? controlledNodeRef : internalNodeRef;
  const rightDrawer = controlledRightDrawer !== undefined ? controlledRightDrawer : internalDrawer;

  const diagnostics = useMemo(() => {
    if (controlledDiagnostics) return controlledDiagnostics;
    if (!pack) return [];
    return runQuickStaticChecks(pack);
  }, [controlledDiagnostics, pack]);

  const setPack = (next: BusinessPack) => {
    if (controlledPack === undefined) setInternalPack(next);
    onPackChange?.(next);
  };

  const setHubConfig = (next: HubConnectionConfig) => {
    if (!controlledHubConfig) setInternalHubConfig(next);
    onHubConfigChange?.(next);
  };

  const setActiveView = (view: WorkbenchView) => {
    if (controlledActiveView === undefined) setInternalView(view);
    onActiveViewChange?.(view);
  };

  const setSelectedCapabilityId = (capId: string | null) => {
    if (controlledCapId === undefined) setInternalCapId(capId);
    onSelectedCapabilityChange?.(capId);
  };

  const setSelectedNodeRef = (ref: SelectedNodeRef | null) => {
    if (controlledNodeRef === undefined) setInternalNodeRef(ref);
    onSelectedNodeChange?.(ref);
  };

  const setRightDrawer = (tab: RightDrawerTab) => {
    if (controlledRightDrawer === undefined) setInternalDrawer(tab);
    onRightDrawerChange?.(tab);
  };

  const handleCreateFromTemplate = (templateId: BenchmarkTemplateId) => {
    const nextPack = createPackFromTemplate(templateId);
    const nextLock = createDepsLockFromTemplate(templateId);
    setPack(nextPack);
    if (controlledDepsLock === undefined) setInternalDepsLock(nextLock);
    const firstCap = Object.keys(nextPack.capabilities)[0] ?? null;
    setSelectedCapabilityId(firstCap);
    setSelectedNodeRef(firstCap ? { kind: 'capability', id: firstCap } : null);
    setActiveView('graph');
    setRightDrawer('inspector');
    setShowLauncher(false);
    onCreateFromTemplate?.(templateId, nextPack);
  };

  const handleOpenLocalPack = (localPath: string) => {
    if (onOpenLocalPack) {
      onOpenLocalPack(localPath);
      return;
    }
    // Standalone fallback: open default benchmark pack so UI remains navigable without sidecar
    handleCreateFromTemplate('order-refund-pack');
  };

  const handleSelectNode = (ref: SelectedNodeRef) => {
    setSelectedNodeRef(ref);
    if (ref.kind === 'capability') {
      setSelectedCapabilityId(ref.id);
    } else if ('capabilityId' in ref && ref.capabilityId) {
      setSelectedCapabilityId(ref.capabilityId);
    }
    setRightDrawer('inspector');
  };

  const handleDrillDownCapability = (capId: string, section?: L2EditorSection) => {
    setSelectedCapabilityId(capId);
    setSelectedNodeRef({ kind: 'capability', id: capId });
    if (section) setFocusedL2Section(section);
    setActiveView('node_editor');
  };

  const handleSelectDiagnostic = (target: DiagnosticJumpTarget) => {
    setFocusedFieldPath(target.fieldPath);
    if (target.nodeRef) {
      setSelectedNodeRef(target.nodeRef);
    }
    if (target.capabilityId) {
      setSelectedCapabilityId(target.capabilityId);
      if (target.l2Section) setFocusedL2Section(target.l2Section);
      setActiveView('node_editor');
    } else if (target.nodeRef) {
      setRightDrawer('inspector');
    }
    onDiagnosticJump?.(target);
  };

  const handleAddCapability = () => {
    if (!pack) return;
    const ns = pack.manifest.namespace || 'pack';
    let idx = Object.keys(pack.capabilities).length + 1;
    let newId = `${ns}.capability_${idx}`;
    while (pack.capabilities[newId]) {
      idx += 1;
      newId = `${ns}.capability_${idx}`;
    }
    const newCap: Capability = {
      id: newId,
      name: t('shell.newCapName', { idx }),
      description: t('shell.newCapDesc'),
      entities: [],
      query_pipeline: { timeout: '10s', steps: [] },
      guardrails: [],
      handoff_edges: [],
    };
    const nextPack: BusinessPack = {
      ...pack,
      capabilities: {
        ...pack.capabilities,
        [newId]: newCap,
      },
    };
    setPack(nextPack);
    handleSelectNode({ kind: 'capability', id: newId });
  };

  const handleDuplicateCapability = (capId: string) => {
    if (!pack || !pack.capabilities[capId]) return;
    let copyIdx = 2;
    let copyId = `${capId}_copy`;
    while (pack.capabilities[copyId]) {
      copyId = `${capId}_copy_${copyIdx}`;
      copyIdx += 1;
    }
    const cloned = JSON.parse(JSON.stringify(pack.capabilities[capId])) as Capability;
    cloned.id = copyId;
    cloned.name = `${cloned.name || capId} ${t('shell.copySuffix')}`;
    const nextPack: BusinessPack = {
      ...pack,
      capabilities: {
        ...pack.capabilities,
        [copyId]: cloned,
      },
    };
    setPack(nextPack);
    handleSelectNode({ kind: 'capability', id: copyId });
  };

  if (!pack || showLauncher) {
    return (
      <ProjectLauncher
        hubConfig={hubConfig}
        recentLocalPaths={recentLocalPaths}
        isLoading={isSyncingHub}
        errorMessage={launcherError}
        authSession={authSession}
        onOpenAuth={onOpenAuth}
        onLogout={onLogout}
        onHubConfigChange={setHubConfig}
        onOpenLocalPack={handleOpenLocalPack}
        onCreateFromTemplate={handleCreateFromTemplate}
        onTestHubCatalogSync={onSyncHubCatalog}
      />
    );
  }

  const slotCtx: WorkbenchSlotContext = {
    pack,
    depsLock,
    selectedCapabilityId,
    selectedNodeRef,
    focusedL2Section,
    focusedFieldPath,
    diagnostics,
    onPackChange: setPack,
    onSelectNode: handleSelectNode,
    onChangeView: setActiveView,
    onOpenDrawer: setRightDrawer,
  };

  const activeCapability = selectedCapabilityId ? pack.capabilities[selectedCapabilityId] : undefined;

  return (
    <div className="workbench-shell" data-testid="workbench-shell" data-active-view={activeView}>
      <GlobalHeader
        pack={pack}
        gitBranch={gitBranch}
        targetEnv={targetEnv}
        diagnostics={diagnostics}
        isSyncingHub={isSyncingHub}
        aiDrawerOpen={rightDrawer === 'ai'}
        authSession={authSession}
        onOpenAuth={onOpenAuth}
        onLogout={onLogout}
        onOpenLauncher={() => setShowLauncher(true)}
        onOpenDiagnostics={() => setRightDrawer('diagnostics')}
        onSyncHubCatalog={() => onSyncHubCatalog?.(hubConfig)}
        onToggleAiCopilot={() => setRightDrawer(rightDrawer === 'ai' ? null : 'ai')}
        onOpenLocalOverrides={() => {
          setLocalOverridesOpen(true);
          onOpenLocalOverrides?.();
        }}
        onOpenPreSubmitCheck={() => setRightDrawer('git')}
      />

      <div style={{ display: 'flex', flex: 1, minHeight: 0, alignItems: 'flex-start' }}>
        {/* Left Column: Asset Tree Sidebar */}
        <AssetTreeSidebar
          pack={pack}
          depsLock={depsLock}
          selectedNodeRef={selectedNodeRef}
          selectedCapabilityId={selectedCapabilityId}
          diagnostics={diagnostics}
          onSelectNode={handleSelectNode}
          onDrillDownCapability={(capId) => handleDrillDownCapability(capId)}
          onAddCapability={handleAddCapability}
          onDuplicateCapability={handleDuplicateCapability}
          onOpenGitDrawer={() => setRightDrawer('git')}
        />

        {/* Center Column: 3-View Switcher + Workspace Canvas */}
        <main
          data-testid="workbench-center-canvas"
          style={{
            flex: 1,
            minWidth: 0,
            padding: '14px 18px',
            display: 'flex',
            flexDirection: 'column',
            gap: 14,
          }}
        >
          {/* 3-View Center Switch Bar */}
          <div
            role="tablist"
            aria-label={t('shell.viewSwitcherAria')}
            data-testid="center-view-switcher"
            style={{
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              gap: 10,
              flexWrap: 'wrap',
              background: 'var(--surface)',
              border: '1px solid var(--border)',
              borderRadius: 8,
              padding: '8px 12px',
            }}
          >
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
              {(
                [
                  { id: 'graph', label: t('shell.view.graph') },
                  { id: 'node_editor', label: t('shell.view.nodeEditor') },
                  { id: 'simulator', label: t('shell.view.simulator') },
                ] as Array<{ id: WorkbenchView; label: string }>
              ).map((tab) => (
                <button
                  key={tab.id}
                  type="button"
                  role="tab"
                  aria-selected={activeView === tab.id}
                  data-testid={`view-tab-${tab.id}`}
                  className={activeView === tab.id ? 'btn-sm' : 'btn-secondary btn-sm'}
                  onClick={() => setActiveView(tab.id)}
                >
                  {tab.label}
                </button>
              ))}
            </div>

            {selectedCapabilityId && (
              <div className="small muted" data-testid="active-capability-indicator">
                {t('shell.activeCapability')} <code className="mono">{selectedCapabilityId}</code>
              </div>
            )}
          </div>

          {/* Active Center View */}
          {activeView === 'graph' && (
            <PackTopologyGraph
              pack={pack}
              diagnostics={diagnostics}
              selectedNodeRef={selectedNodeRef}
              onSelectNode={handleSelectNode}
              onDrillDownCapability={(capId) => handleDrillDownCapability(capId)}
            />
          )}

          {activeView === 'node_editor' &&
            (renderNodeEditor ? (
              renderNodeEditor(slotCtx)
            ) : (
              <section className="card" data-testid="node-editor-slot-fallback">
                <div className="card-header-row">
                  <div>
                    <h2 style={{ margin: 0, fontSize: 16 }}>
                      {t('shell.fallback.l2Title')}{' '}
                      <span className="mono">{selectedCapabilityId ?? t('common.none')}</span>
                    </h2>
                    <div className="muted small">
                      {activeCapability?.name || t('shell.fallback.l2Desc')}
                    </div>
                  </div>
                  <div style={{ display: 'flex', gap: 6 }}>
                    {(
                      [
                        { id: 'permissions_kb', label: t('shell.fallback.l2Sec1') },
                        { id: 'pipeline', label: t('shell.fallback.l2Sec2') },
                        { id: 'surface_guardrails', label: t('shell.fallback.l2Sec3') },
                      ] as Array<{ id: L2EditorSection; label: string }>
                    ).map((sec) => (
                      <button
                        key={sec.id}
                        type="button"
                        data-testid={`l2-section-${sec.id}`}
                        className={focusedL2Section === sec.id ? 'btn-sm' : 'btn-secondary btn-sm'}
                        onClick={() => setFocusedL2Section(sec.id)}
                      >
                        {sec.label}
                      </button>
                    ))}
                  </div>
                </div>

                {focusedFieldPath && (
                  <div className="notice-warn mono" data-testid="diagnostic-focused-field">
                    {t('shell.fallback.focusedField', { field: focusedFieldPath })}
                  </div>
                )}

                <p className="small muted" style={{ margin: 0 }}>
                  {t('shell.fallback.l2Hint')}
                </p>
              </section>
            ))}

          {activeView === 'simulator' &&
            (renderSimulator ? (
              renderSimulator(slotCtx)
            ) : (
              <section className="card" data-testid="simulator-slot-fallback">
                <h2 style={{ margin: '0 0 6px 0', fontSize: 16 }}>
                  {t('shell.fallback.simTitle')}
                </h2>
                <p className="small muted" style={{ margin: 0 }}>
                  {t('shell.fallback.simHint')}
                </p>
              </section>
            ))}
        </main>

        {/* Right Column: Mutually Exclusive Dynamic Drawer */}
        <RightDynamicDrawer
          pack={pack}
          depsLock={depsLock}
          activeDrawer={rightDrawer}
          selectedNodeRef={selectedNodeRef}
          diagnostics={diagnostics}
          gitBranch={gitBranch}
          onChangeDrawer={setRightDrawer}
          onSelectNode={handleSelectNode}
          onDrillDownCapability={handleDrillDownCapability}
          onSelectDiagnostic={handleSelectDiagnostic}
          renderInspectorExtra={renderInspectorExtra}
          renderAiDrawer={renderAiDrawer ? () => renderAiDrawer(slotCtx) : undefined}
          renderGitDrawer={renderGitDrawer ? () => renderGitDrawer(slotCtx) : undefined}
        />
      </div>

      {/* Optional Local Overrides Overlay Slot */}
      {localOverridesOpen &&
        renderLocalOverridesOverlay &&
        renderLocalOverridesOverlay({
          ...slotCtx,
          onClose: () => setLocalOverridesOpen(false),
        })}
    </div>
  );
};
