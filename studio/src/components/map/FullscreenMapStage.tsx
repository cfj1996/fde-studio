import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  BusinessPack,
  EffectiveStudioPolicy,
  KnowledgeDocSpec,
  LocalOverrides,
  PackDepsLock,
} from '../../types/packContract';
import type {
  GlobalKnowledgeDoc,
  JumpSection,
  MapStatsSummary,
  ProjectCardSummary,
  ViewportState,
} from '../../types/workbench';
import type { FdeCliV2Bridge } from '../../ipc/fdeCliBridge';
import { createStudioIrClient, type StudioEngineBridge, type StudioIrClient } from '../../ipc/studioEngineBridge';
import { focusNodeInViewport } from '../../state/mapViewportEngine';
import {
  loadWorkbenchLayout,
  saveWorkbenchLayout,
  type WorkbenchLayoutState,
} from '../../state/workbenchLayoutStore';
import { CapabilityNodeEditor } from '../editor/CapabilityNodeEditor';
import { StudioIrWorkbenchPane } from '../workbench/StudioIrWorkbenchPane';
import { MapCenterStage } from './stage/MapCenterStage';
import { MapDockedInspector } from './stage/MapDockedInspector';
import { MapStageOverlays } from './stage/MapStageOverlays';
import { useMapStageController } from './stage/useMapStageController';
import { useWorkbenchProblemsState } from './stage/useWorkbenchProblemsState';
import { WorkbenchMapLayout } from './workbench/WorkbenchMapLayout';
import { StepBar } from './workbench/StepBar';
import { OutlineTree } from './workbench/OutlineTree';
import { ProblemsPanel } from './workbench/ProblemsPanel';

export interface FullscreenMapStageProps {
  project: ProjectCardSummary;
  pack: BusinessPack;
  depsLock?: PackDepsLock | null;
  globalDocs: GlobalKnowledgeDoc[];
  localOverrides: LocalOverrides;
  studioPolicy?: EffectiveStudioPolicy | null;
  isOffline?: boolean;
  hubUrl?: string;
  accessToken?: string;
  initialViewport?: ViewportState;
  initialCenterMode?: 'workbench' | 'canvas';
  engineBridge: StudioEngineBridge;
  irClient?: StudioIrClient;
  cliBridge?: FdeCliV2Bridge;
  onPackChange: (nextPack: BusinessPack) => void;
  onLocalOverridesChange: (next: LocalOverrides) => void;
  onBackToProjects: () => void;
  onOpenGlobalKb: () => void;
  onPromoteToGlobalKb: (doc: KnowledgeDocSpec) => Promise<void> | void;
  onL3DirtyChange?: (dirty: boolean) => void;
  onProjectStatsUpdated?: (stats: MapStatsSummary) => void;
}

export const FullscreenMapStage: React.FC<FullscreenMapStageProps> = ({
  project,
  pack,
  depsLock = null,
  globalDocs,
  localOverrides,
  studioPolicy = null,
  isOffline = false,
  hubUrl,
  accessToken,
  initialViewport = { x: 40, y: 40, zoom: 0.85 },
  initialCenterMode = 'canvas',
  engineBridge,
  irClient,
  cliBridge,
  onPackChange,
  onLocalOverridesChange,
  onBackToProjects,
  onOpenGlobalKb,
  onPromoteToGlobalKb,
  onL3DirtyChange,
  onProjectStatsUpdated,
}) => {
  const activeIrClient = useMemo(() => irClient ?? createStudioIrClient(), [irClient]);
  const [irRefreshToken, setIrRefreshToken] = useState(0);
  const [centerMode, setCenterMode] = useState<'workbench' | 'canvas'>(initialCenterMode);
  const ctrl = useMapStageController({
    project,
    pack,
    globalDocs,
    initialViewport,
    engineBridge,
    onPackChange,
    onL3DirtyChange,
    onProjectStatsUpdated,
  });

  const wb = useWorkbenchProblemsState({
    packDir: project.packDir,
    engineBridge,
    refreshViewport: ctrl.refreshViewport,
  });

  const [layout, setLayout] = useState<WorkbenchLayoutState>(() =>
    loadWorkbenchLayout(project.projectId),
  );

  const updateLayout = useCallback(
    (updater: (prev: WorkbenchLayoutState) => WorkbenchLayoutState) => {
      setLayout((prev) => {
        const next = updater(prev);
        saveWorkbenchLayout(project.projectId, next);
        return next;
      });
    },
    [project.projectId],
  );

  useEffect(() => {
    if (ctrl.selectedNodeId) {
      updateLayout((p) => (p.inspectorOpen ? p : { ...p, inspectorOpen: true }));
    }
  }, [ctrl.selectedNodeId, updateLayout]);

  const selectedNodeIds = useMemo(
    () => (ctrl.selectedNodeId ? [ctrl.selectedNodeId] : []),
    [ctrl.selectedNodeId],
  );

  const selectedAncestors = useMemo(() => {
    if (!ctrl.selectedNode) return [];
    const list: string[] = [];
    if (ctrl.selectedNode.domainId && ctrl.selectedNode.domainId !== ctrl.selectedNode.nodeId) {
      list.push(ctrl.selectedNode.domainId);
    }
    if (
      ctrl.selectedNode.parentId &&
      ctrl.selectedNode.parentId !== ctrl.selectedNode.domainId &&
      ctrl.selectedNode.parentId !== ctrl.selectedNode.nodeId
    ) {
      list.push(ctrl.selectedNode.parentId);
    }
    return list;
  }, [ctrl.selectedNode]);

  const domains = useMemo(
    () =>
      wb.rootDomains.length > 0
        ? wb.rootDomains
        : ctrl.nodes.filter((n) => n.level === 0).map((n) => ({ id: n.domainId, title: n.title })),
    [wb.rootDomains, ctrl.nodes],
  );

  const focusNodeOnCanvas = useCallback(
    async (nodeId: string) => {
      ctrl.setSelectedNodeId(nodeId);
      ctrl.setInlineSimResult(null);
      let target = ctrl.nodes.find((n) => n.nodeId === nodeId) ?? null;
      if (!target) {
        try {
          target = await engineBridge.mapGetNode(project.packDir, nodeId);
          if (target) ctrl.setSelectedNodeFallback(target);
        } catch {
          target = null;
        }
      }
      if (target) {
        const w = typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1440;
        const h = typeof window !== 'undefined' && window.innerHeight > 0 ? window.innerHeight : 900;
        ctrl.setViewport(focusNodeInViewport(target, w, h, target.level === 0 ? 0.35 : 0.9));
      }
    },
    [ctrl, engineBridge, project.packDir],
  );

  const handleJumpToSection = useCallback(
    (nodeId: string, section: JumpSection) => {
      void focusNodeOnCanvas(nodeId);
      if (section === 'pipeline' || section === 'surface_guardrails') {
        ctrl.enterL3Editor(nodeId, section === 'pipeline' ? 2 : 3);
      } else {
        updateLayout((p) => ({ ...p, inspectorOpen: true }));
        wb.focusInspector(section);
      }
    },
    [focusNodeOnCanvas, ctrl, updateLayout, wb],
  );

  const openGlobalSimulate = useCallback(() => {
    const activeCapId =
      ctrl.selectedNode?.level === 2
        ? ctrl.selectedNode.nodeId
        : Object.keys(pack.capabilities)[0] ?? '';
    if (activeCapId) {
      const outgoing = ctrl.edges.filter((e) => e.sourceNodeId === activeCapId);
      ctrl.setHighlightedNodeIds([activeCapId, ...outgoing.map((e) => e.targetNodeId)]);
      ctrl.setHighlightedEdgeIds(outgoing.map((e) => e.edgeId));
    }
    ctrl.setSimulatorOpen(true);
  }, [ctrl, pack.capabilities]);

  const totals = wb.problemPage?.totals;

  return (
    <>
      <WorkbenchMapLayout
        layout={layout}
        onChangeLayout={updateLayout}
        hasCommandPaletteOpen={ctrl.searchOpen}
        hasSplitEditorOpen={Boolean(ctrl.l3CapId)}
        hasSelection={Boolean(ctrl.selectedNodeId)}
        onOpenCommandPalette={() => ctrl.setSearchOpen(true)}
        onCloseCommandPalette={() => ctrl.setSearchOpen(false)}
        onCloseSplitEditor={ctrl.exitL3Editor}
        onClearSelection={() => ctrl.setSelectedNodeId(null)}
        onFitViewport={ctrl.handleFitViewport}
        onSimulateSelected={openGlobalSimulate}
        topBar={
          <StepBar
            projectName={project.name}
            sourcesCount={Math.max(project.sourceCount, ctrl.sources.length)}
            totalNodes={ctrl.stats.totalCount}
            litCount={ctrl.stats.litCount}
            releasedCount={ctrl.stats.releasedCount}
            unreleasedLitCount={totals?.unreleasedLitCount ?? 0}
            configMissingNodes={totals?.configMissingNodes ?? 0}
            unreviewedOnlyNodes={totals?.unreviewedOnlyNodes ?? 0}
            pendingProposals={ctrl.stats.pendingProposals}
            simulatedPassedInSession={wb.simulatedPassedInSession}
            onBackToProjects={onBackToProjects}
            onOpenSources={() => {
              ctrl.setSourcesInitialTab('local');
              ctrl.setSourcesOpen(true);
            }}
            onGenerateOrFitMap={() => {
              if (ctrl.stats.totalCount === 0) {
                ctrl.setSourcesInitialTab('local');
                ctrl.setSourcesOpen(true);
              } else {
                ctrl.handleFitViewport();
              }
            }}
            onFocusProblems={() => {
              updateLayout((p) => ({ ...p, problemsOpen: true }));
              const first = wb.problemPage?.items[0];
              if (first) focusNodeOnCanvas(first.nodeId);
            }}
            onOpenSimulate={openGlobalSimulate}
            onOpenRelease={() => ctrl.setReleaseOpen(true)}
            onOpenCommandPalette={() => ctrl.setSearchOpen(true)}
            onOpenSettings={() => wb.setSettingsOpen(true)}
          />
        }
        leftPane={
          <OutlineTree
            open={layout.outlineOpen}
            width={layout.outlineWidth}
            loadChildren={wb.loadOutlineChildren}
            selectedNodeId={ctrl.selectedNodeId}
            selectedAncestors={selectedAncestors}
            refreshToken={wb.outlineRefreshToken}
            onSelectNode={focusNodeOnCanvas}
            onOpenDetail={(nid) => ctrl.enterL3Editor(nid, 1)}
            onClose={() => updateLayout((p) => ({ ...p, outlineOpen: false }))}
          />
        }
        defaultCenterMode={initialCenterMode}
        centerMode={centerMode}
        onChangeCenterMode={setCenterMode}
        workbenchPane={
          <StudioIrWorkbenchPane
            packDir={project.packDir}
            namespace={project.namespace}
            projectTitle={project.name}
            sourcesCount={Math.max(project.sourceCount, ctrl.sources.length)}
            pack={pack}
            irClient={activeIrClient}
            refreshToken={irRefreshToken}
            onOpenTrafficImport={() => { ctrl.setSourcesInitialTab('traffic'); ctrl.setSourcesOpen(true); }}
            onOpenRelease={() => ctrl.setReleaseOpen(true)}
            onBackToProjects={onBackToProjects}
            onSwitchToCanvas={() => setCenterMode('canvas')}
            onOpenSimulate={openGlobalSimulate}
            onOpenCommandPalette={() => ctrl.setSearchOpen(true)}
            onOpenSettings={() => wb.setSettingsOpen(true)}
            onDataMutated={() => void wb.bumpWorkbenchData()}
          />
        }
        centerPane={
          <MapCenterStage
            project={project}
            ctrl={ctrl}
            selectedNodeIds={selectedNodeIds}
            engineBridge={engineBridge}
            toastMessage={wb.toastMessage}
            onShowToast={wb.showToast}
            onOpenInspector={() => updateLayout((p) => ({ ...p, inspectorOpen: true }))}
            onOpenGlobalSimulate={openGlobalSimulate}
            onOpenInEditor={wb.handleOpenInEditor}
            onBumpWorkbenchData={wb.bumpWorkbenchData}
          />
        }
        splitRightPane={
          ctrl.l3CapId ? (
            <CapabilityNodeEditor
              pack={pack}
              capabilityId={ctrl.l3CapId}
              packDir={project.packDir}
              packDepsLock={depsLock ?? undefined}
              activeStep={ctrl.l3Step}
              onStepChange={ctrl.setL3Step}
              onChangePack={(nextPack) => {
                onL3DirtyChange?.(true);
                onPackChange(nextPack);
              }}
              onBackToGraph={ctrl.exitL3Editor}
              onOpenSimulator={() => {
                const target = ctrl.l3CapId;
                ctrl.exitL3Editor();
                ctrl.setSelectedNodeId(target);
                openGlobalSimulate();
              }}
              bridge={cliBridge}
            />
          ) : undefined
        }
        rightPane={
          <MapDockedInspector
            project={project}
            ctrl={ctrl}
            engineBridge={engineBridge}
            width={layout.inspectorWidth}
            focusSection={wb.inspectorFocusSection}
            focusRequestId={wb.inspectorFocusReqId}
            onClose={() => {
              ctrl.setSelectedNodeId(null);
              updateLayout((p) => ({ ...p, inspectorOpen: false }));
            }}
            onJumpToSection={handleJumpToSection}
            onRunInlineSimulate={openGlobalSimulate}
            onOpenInEditor={wb.handleOpenInEditor}
            onBumpWorkbenchData={wb.bumpWorkbenchData}
          />
        }
        bottomPane={
          <ProblemsPanel
            open={layout.problemsOpen}
            height={layout.problemsHeight}
            activeTab={wb.problemsTab}
            onTabChange={wb.setProblemsTab}
            problemPage={wb.problemPage}
            proposals={ctrl.proposals}
            loading={wb.problemsLoading}
            selectedNodeId={ctrl.selectedNodeId}
            domainFilter={wb.problemDomainFilter}
            codeFilter={wb.problemCodeFilter}
            domains={domains}
            onDomainFilterChange={wb.setProblemDomainFilter}
            onCodeFilterChange={wb.setProblemCodeFilter}
            onLoadMore={wb.problemPage?.nextCursor ? () => void wb.refreshProblems(wb.problemPage?.nextCursor, true) : undefined}
            onSelectProblemNode={(item) => focusNodeOnCanvas(item.nodeId)}
            onFixProblemNode={(item, section) => handleJumpToSection(item.nodeId, section)}
            onBatchConfirm={wb.handleBatchMarkReviewed}
            onSelectProposal={() => {
              void ctrl.refreshProposals();
              ctrl.setProposalsOpen(true);
            }}
            onOpenUnmapped={() => ctrl.setUnmappedOpen(true)}
            onClose={() => updateLayout((p) => ({ ...p, problemsOpen: false }))}
          />
        }
      />

      <MapStageOverlays
        ctrl={ctrl}
        project={project}
        pack={pack}
        globalDocs={globalDocs}
        localOverrides={localOverrides}
        studioPolicy={studioPolicy}
        isOffline={isOffline}
        hubUrl={hubUrl}
        accessToken={accessToken}
        engineBridge={engineBridge}
        irClient={activeIrClient}
        cliBridge={cliBridge}
        settingsOpen={wb.settingsOpen}
        preferredEditor={wb.preferredEditor}
        onCloseSettings={() => wb.setSettingsOpen(false)}
        onChangePreferredEditor={wb.setPreferredEditor}
        onWorkbenchDataMutated={() => void wb.bumpWorkbenchData()}
        onTrafficImported={() => setIrRefreshToken((n) => n + 1)}
        onPackChange={onPackChange}
        onLocalOverridesChange={onLocalOverridesChange}
        onBackToProjects={onBackToProjects}
        onOpenGlobalKb={onOpenGlobalKb}
        onPromoteToGlobalKb={onPromoteToGlobalKb}
      />
    </>
  );
};
