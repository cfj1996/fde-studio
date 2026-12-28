import React, { useMemo } from 'react';
import type {
  BusinessPack,
  EffectiveStudioPolicy,
  KnowledgeDocSpec,
  LocalOverrides,
  PackDepsLock,
} from '../../types/packContract';
import type {
  GlobalKnowledgeDoc,
  MapStatsSummary,
  ProjectCardSummary,
  ViewportState,
} from '../../types/workbench';
import type { FdeCliV2Bridge } from '../../ipc/fdeCliBridge';
import type { StudioEngineBridge } from '../../ipc/studioEngineBridge';
import {
  focusNodeInViewport,
  resolveLodLevel,
  zoomAtScreenPoint,
} from '../../state/mapViewportEngine';
import { PixiMapCanvas } from './PixiMapCanvas';
import { MapNodeMicroOverlay } from './MapNodeMicroOverlay';
import { CapabilityNodeEditor } from '../editor/CapabilityNodeEditor';
import { EmptyMapGuide } from './stage/EmptyMapGuide';
import { MapCornerControls } from './stage/MapCornerControls';
import { MapStageOverlays } from './stage/MapStageOverlays';
import { useMapStageController } from './stage/useMapStageController';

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
  engineBridge: StudioEngineBridge;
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
  engineBridge,
  cliBridge,
  onPackChange,
  onLocalOverridesChange,
  onBackToProjects,
  onOpenGlobalKb,
  onPromoteToGlobalKb,
  onL3DirtyChange,
  onProjectStatsUpdated,
}) => {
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

  const selectedNodeIds = useMemo(
    () => (ctrl.selectedNodeId ? [ctrl.selectedNodeId] : []),
    [ctrl.selectedNodeId],
  );

  if (ctrl.l3CapId) {
    return (
      <div
        data-testid="l3-fullscreen-editor"
        style={{ minHeight: '100vh', background: 'var(--bg)', padding: '16px 24px' }}
      >
        <div style={{ maxWidth: 1280, margin: '0 auto' }}>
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
              ctrl.setSimulatorOpen(true);
            }}
            bridge={cliBridge}
          />
        </div>
      </div>
    );
  }

  const lodLevel = resolveLodLevel(ctrl.viewport.zoom);
  const isEmptyProject = ctrl.nodes.length === 0 && ctrl.stats.totalCount === 0;
  const activeSimCapId =
    ctrl.selectedNode?.level === 2
      ? ctrl.selectedNode.nodeId
      : Object.keys(pack.capabilities)[0] ?? '';

  return (
    <div
      data-testid="fullscreen-map-stage"
      style={{
        position: 'relative',
        width: '100vw',
        height: '100vh',
        overflow: 'hidden',
        background: '#f8fafc',
      }}
    >
      <PixiMapCanvas
        nodes={ctrl.nodes}
        edges={ctrl.edges}
        viewport={ctrl.viewport}
        selectedNodeIds={selectedNodeIds}
        hoveredNodeId={ctrl.hoveredNodeId}
        highlightedNodeIds={ctrl.highlightedNodeIds}
        highlightedEdgeIds={ctrl.highlightedEdgeIds}
        onViewportChange={ctrl.setViewport}
        onSelectNode={(node) => {
          ctrl.setSelectedNodeId(node?.nodeId ?? null);
          ctrl.setInlineSimResult(null);
        }}
        onDoubleClickNode={(node) => {
          if (node.level === 2) {
            ctrl.enterL3Editor(node.nodeId, 1);
          } else {
            const screenW = typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1440;
            const screenH = typeof window !== 'undefined' && window.innerHeight > 0 ? window.innerHeight : 900;
            ctrl.setViewport(focusNodeInViewport(node, screenW, screenH, node.level === 0 ? 0.45 : 0.9));
          }
        }}
        onHoverNode={(node) => ctrl.setHoveredNodeId(node?.nodeId ?? null)}
        onBackgroundClick={() => {
          if (ctrl.sideMenuOpen) ctrl.setSideMenuOpen(false);
        }}
        onDropFact={async () => {
          await engineBridge.mapGenerateOrDiff({
            packDir: project.packDir,
            mode: 'initialize',
            aiMode: 'deterministic_only',
          });
          await ctrl.refreshViewport();
          await ctrl.refreshUnmapped();
        }}
      />

      <MapNodeMicroOverlay
        nodes={ctrl.microOverlayNodes}
        viewport={ctrl.viewport}
        onInspect={(node) => ctrl.setSelectedNodeId(node.nodeId)}
        onEnterL3={(node) => ctrl.enterL3Editor(node.nodeId, 1)}
        onQuickSimulate={(node) => {
          ctrl.setSelectedNodeId(node.nodeId);
          ctrl.setHighlightedNodeIds([node.nodeId]);
          ctrl.setSimulatorOpen(true);
        }}
      />

      {isEmptyProject && (
        <EmptyMapGuide
          projectName={project.name}
          onAddSources={() => {
            ctrl.setSourcesInitialTab('local');
            ctrl.setSourcesOpen(true);
          }}
          onCreateFirstNode={() => void ctrl.handleManualCreateFirstNode()}
        />
      )}

      <MapCornerControls
        projectName={project.name}
        stats={ctrl.stats}
        stateFilter={ctrl.stateFilter}
        unmappedTotal={ctrl.unmappedTotal}
        viewport={ctrl.viewport}
        lodLevel={lodLevel}
        onToggleSideMenu={() => ctrl.setSideMenuOpen((o) => !o)}
        onOpenSearch={() => ctrl.setSearchOpen(true)}
        onToggleStateFilter={ctrl.toggleFilter}
        onOpenProposals={() => {
          void ctrl.refreshProposals();
          ctrl.setProposalsOpen(true);
        }}
        onOpenAi={() => ctrl.setAiDrawerOpen(true)}
        onOpenGlobalSimulate={() => {
          if (activeSimCapId) {
            const outgoing = ctrl.edges.filter((e) => e.sourceNodeId === activeSimCapId);
            ctrl.setHighlightedNodeIds([activeSimCapId, ...outgoing.map((e) => e.targetNodeId)]);
            ctrl.setHighlightedEdgeIds(outgoing.map((e) => e.edgeId));
          }
          ctrl.setSimulatorOpen(true);
        }}
        onOpenRelease={() => ctrl.setReleaseOpen(true)}
        onToggleUnmapped={() => ctrl.setUnmappedOpen((o) => !o)}
        onZoomOut={() =>
          ctrl.setViewport((vp) => zoomAtScreenPoint(vp, { x: 640, y: 360 }, vp.zoom * 0.75))
        }
        onZoomIn={() =>
          ctrl.setViewport((vp) => zoomAtScreenPoint(vp, { x: 640, y: 360 }, vp.zoom * 1.25))
        }
        onFitViewport={ctrl.handleFitViewport}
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
        cliBridge={cliBridge}
        onPackChange={onPackChange}
        onLocalOverridesChange={onLocalOverridesChange}
        onBackToProjects={onBackToProjects}
        onOpenGlobalKb={onOpenGlobalKb}
        onPromoteToGlobalKb={onPromoteToGlobalKb}
      />
    </div>
  );
};
