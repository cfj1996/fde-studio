import React, { useState } from 'react';
import type {
  BusinessPack,
  EffectiveStudioPolicy,
  KnowledgeDocSpec,
  LocalOverrides,
} from '../../../types/packContract';
import type {
  GlobalKnowledgeDoc,
  ProjectCardSummary,
} from '../../../types/workbench';
import type { FdeCliV2Bridge } from '../../../ipc/fdeCliBridge';
import type { StudioEngineBridge } from '../../../ipc/studioEngineBridge';
import { MapSideMenu } from '../MapSideMenu';
import { NodeInspectorDrawer } from '../NodeInspectorDrawer';
import { UnmappedFactsTray } from '../UnmappedFactsTray';
import { SourcesDrawer } from '../SourcesDrawer';
import { RecognitionSettingsModal } from '../sources/RecognitionSettingsModal';
import { ChangeProposalsDrawer } from '../../diff/ChangeProposalsDrawer';
import { PackKnowledgeDrawer } from '../../kb/PackKnowledgeDrawer';
import { VersionHistoryDrawer } from '../../release/VersionHistoryDrawer';
import { SubsetReleaseModal } from '../../release/SubsetReleaseModal';
import { GlobalSearchModal } from '../../shell/GlobalSearchModal';
import { LocalOverrideModal } from '../../simulator/LocalOverrideModal';
import { AiDraftDrawer } from '../../AiDraftDrawer';
import { GlobalSimulatorDrawer } from './GlobalSimulatorDrawer';
import type { MapStageController } from './useMapStageController';

export interface MapStageOverlaysProps {
  ctrl: MapStageController;
  project: ProjectCardSummary;
  pack: BusinessPack;
  globalDocs: GlobalKnowledgeDoc[];
  localOverrides: LocalOverrides;
  studioPolicy: EffectiveStudioPolicy | null;
  isOffline: boolean;
  hubUrl?: string;
  accessToken?: string;
  engineBridge: StudioEngineBridge;
  cliBridge?: FdeCliV2Bridge;
  onPackChange: (nextPack: BusinessPack) => void;
  onLocalOverridesChange: (next: LocalOverrides) => void;
  onBackToProjects: () => void;
  onOpenGlobalKb: () => void;
  onPromoteToGlobalKb: (doc: KnowledgeDocSpec) => Promise<void> | void;
}

export const MapStageOverlays: React.FC<MapStageOverlaysProps> = ({
  ctrl,
  project,
  pack,
  globalDocs,
  localOverrides,
  studioPolicy,
  isOffline,
  hubUrl,
  accessToken,
  engineBridge,
  cliBridge,
  onPackChange,
  onLocalOverridesChange,
  onBackToProjects,
  onOpenGlobalKb,
  onPromoteToGlobalKb,
}) => {
  const [recogSettingsOpen, setRecogSettingsOpen] = useState(false);
  const activeSimCapId =
    ctrl.selectedNode?.level === 2
      ? ctrl.selectedNode.nodeId
      : Object.keys(pack.capabilities)[0] ?? '';

  return (
    <>
      <MapSideMenu
        open={ctrl.sideMenuOpen}
        project={project}
        pendingProposalCount={ctrl.stats.pendingProposals}
        mcpSourceCount={ctrl.sources.filter((s) => s.kind === 'mcp_dev').length}
        onClose={() => ctrl.setSideMenuOpen(false)}
        onBackToProjects={onBackToProjects}
        onOpenGlobalKb={onOpenGlobalKb}
        onOpenSources={() => {
          ctrl.setSourcesInitialTab('local');
          ctrl.setSourcesOpen(true);
        }}
        onOpenMcpConfig={() => {
          ctrl.setSourcesInitialTab('mcp');
          ctrl.setSourcesOpen(true);
        }}
        onOpenPackKb={() => ctrl.setPackKbOpen(true)}
        onOpenProposals={() => {
          void ctrl.refreshProposals();
          ctrl.setProposalsOpen(true);
        }}
        onOpenVersionHistory={() => ctrl.setHistoryOpen(true)}
        onOpenLocalOverrides={() => ctrl.setOverridesOpen(true)}
        onOpenRecognitionSettings={() => setRecogSettingsOpen(true)}
        onRebuildMap={async () => {
          await engineBridge.mapRebuild(project.packDir);
          await ctrl.refreshViewport();
          await ctrl.refreshProposals();
        }}
      />

      <NodeInspectorDrawer
        node={ctrl.selectedNode}
        evaluation={ctrl.selectedEvaluation}
        readOnly={project.readOnly}
        onClose={() => ctrl.setSelectedNodeId(null)}
        onUpdateNode={async (patch, lockFields) => {
          if (!ctrl.selectedNode) return;
          await engineBridge.mapMutateNode({
            packDir: project.packDir,
            nodeId: ctrl.selectedNode.nodeId,
            patch,
            lockFields,
          });
          await ctrl.refreshViewport();
        }}
        onMarkReviewedAndLight={async () => {
          if (!ctrl.selectedNode) return;
          await engineBridge.mapMutateNode({
            packDir: project.packDir,
            nodeId: ctrl.selectedNode.nodeId,
            patch: { excluded: false },
            markReviewed: true,
          });
          await ctrl.refreshViewport();
        }}
        onToggleExcluded={async (excluded) => {
          if (!ctrl.selectedNode) return;
          await engineBridge.mapMutateNode({
            packDir: project.packDir,
            nodeId: ctrl.selectedNode.nodeId,
            patch: { excluded },
          });
          await ctrl.refreshViewport();
        }}
        onJumpToFix={ctrl.handleJumpToFix}
        onEnterL3={() => {
          if (ctrl.selectedNode) ctrl.enterL3Editor(ctrl.selectedNode.nodeId, 1);
        }}
        onRunInlineSimulate={() => {
          if (!ctrl.selectedNode) return;
          const node = ctrl.selectedNode;
          ctrl.syncPackCapabilitiesWithNodes([node]);
          ctrl.setHighlightedNodeIds([node.nodeId]);
          const blockers = (ctrl.selectedEvaluation?.checks ?? []).filter(
            (c) => !c.passed && c.code !== 'UNREVIEWED_CHANGES',
          );
          if (blockers.length > 0) {
            ctrl.setInlineSimResult({
              ok: false,
              summary: `单节点试跑受阻（缺 ${blockers.length} 项：${blockers.map((b) => b.label).join('、')}），请点击上方「去修复」或进入 L3 精编补齐。`,
            });
          } else {
            ctrl.setInlineSimResult({
              ok: true,
              summary: `单节点试跑通过：${node.title}（契约校验与生产写锁隔离正常，可点击右上角「▶ 全局试跑」展开多档仿真）`,
            });
          }
        }}
        onLoadCallChain={(nodeId) => engineBridge.codeGraphGetCallChain(project.packDir, nodeId, 3)}
        onLoadFeatureDetail={(nodeId) => engineBridge.featureGetDetail(project.packDir, nodeId)}
        onUpdatePermissionKey={async (nodeId, pk) => { const r = await engineBridge.featureUpdatePermissionKey(project.packDir, nodeId, pk); await ctrl.refreshViewport(); return r; }}
        onSetOperationLight={async (nodeId, opKey, lit) => { const r = await engineBridge.operationSetLight(project.packDir, nodeId, opKey, lit); await ctrl.refreshViewport(); return r; }}
        inlineSimResult={ctrl.inlineSimResult}
      />

      <UnmappedFactsTray
        open={ctrl.unmappedOpen}
        items={ctrl.unmappedItems}
        total={ctrl.unmappedTotal}
        page={ctrl.unmappedPage}
        pageSize={10}
        searchQuery={ctrl.unmappedQuery}
        onSearchChange={(q) => {
          ctrl.setUnmappedPage(1);
          ctrl.setUnmappedQuery(q);
        }}
        onPageChange={ctrl.setUnmappedPage}
        onAddFactToMap={async () => {
          await engineBridge.mapGenerateOrDiff({
            packDir: project.packDir,
            mode: 'initialize',
            aiMode: 'deterministic_only',
          });
          await ctrl.refreshViewport();
          await ctrl.refreshUnmapped();
        }}
        onClose={() => ctrl.setUnmappedOpen(false)}
      />

      <SourcesDrawer
        open={ctrl.sourcesOpen}
        packDir={project.packDir}
        initialTab={ctrl.sourcesInitialTab}
        sources={ctrl.sources}
        activeJobs={ctrl.activeJobs}
        hubUrl={hubUrl}
        accessToken={accessToken}
        busy={ctrl.sourcesBusy}
        onClose={() => ctrl.setSourcesOpen(false)}
        onAddSource={async (input) => {
          ctrl.setSourcesBusy(true);
          try {
            await engineBridge.sourceAddAndIndex({ packDir: project.packDir, ...input });
            await ctrl.refreshSources();
            await ctrl.refreshUnmapped();
          } finally {
            ctrl.setSourcesBusy(false);
          }
        }}
        onRemoveSource={async (sourceId) => {
          ctrl.setSourcesBusy(true);
          try {
            await engineBridge.sourceRemove(project.packDir, sourceId);
            await ctrl.refreshSources();
            await ctrl.refreshUnmapped();
          } finally {
            ctrl.setSourcesBusy(false);
          }
        }}
        onPickLocalPaths={async (mode) => (await engineBridge.sourcePickLocalPaths(mode)).paths}
        onInspectLocalPaths={async (paths) => (await engineBridge.sourceInspectLocalPaths(paths)).items}
        onProbeMcp={(input) => engineBridge.sourceProbeMcp(input)}
        onControlJob={async (jobId, action) => {
          await engineBridge.sourceControlJob({ packDir: project.packDir, jobId, action });
          await ctrl.refreshSources();
        }}
        onGenerateMap={async (mode, aiMode) => {
          ctrl.setSourcesBusy(true);
          try {
            await engineBridge.mapGenerateOrDiff({ packDir: project.packDir, mode, aiMode });
            const wide = await engineBridge.mapQueryViewport({
              packDir: project.packDir,
              bounds: { minX: -5000, minY: -5000, maxX: 50000, maxY: 50000 },
              zoom: 0.85,
              stateFilter: ctrl.stateFilter,
              maxNodes: 1500,
            });
            ctrl.syncPackCapabilitiesWithNodes(wide.nodes);
            ctrl.fitCameraToNodes(wide.nodes);
            await ctrl.refreshViewport();
            await ctrl.refreshProposals();
            await ctrl.refreshUnmapped();
            ctrl.setSourcesOpen(false);
            if (mode === 'incremental_diff') {
              ctrl.setProposalsOpen(true);
            }
          } finally {
            ctrl.setSourcesBusy(false);
          }
        }}
        onPlanMapWithAi={(req) => engineBridge.mapPlanWithAi(req)}
        onApplyPlanPreview={ctrl.handleApplyAiPlanPreview}
        onSetSourceRole={async (sourceId, role) => { await engineBridge.sourceSetRole(project.packDir, sourceId, role); await ctrl.refreshSources(); }}
        onPreviewRecognition={(req) => engineBridge.recognitionPreview(req)}
        onApplyRecognition={async (previewId) => { const r = await engineBridge.recognitionApply(project.packDir, previewId); await ctrl.refreshViewport(); await ctrl.refreshProposals(); return r; }}
        onOpenRecognitionSettings={() => setRecogSettingsOpen(true)}
      />

      <RecognitionSettingsModal open={recogSettingsOpen} packDir={project.packDir} onClose={() => setRecogSettingsOpen(false)} onLoad={(dir) => engineBridge.recognitionSettingsGet(dir)} onSave={(dir, s) => engineBridge.recognitionSettingsSet(dir, s)} />

      <ChangeProposalsDrawer
        open={ctrl.proposalsOpen}
        proposals={ctrl.proposals}
        onClose={() => ctrl.setProposalsOpen(false)}
        onResolve={async (decisions) => {
          await engineBridge.proposalsResolve({ packDir: project.packDir, decisions });
          await ctrl.refreshProposals();
          await ctrl.refreshViewport();
          await ctrl.refreshUnmapped();
        }}
      />

      <PackKnowledgeDrawer
        open={ctrl.packKbOpen}
        pack={pack}
        globalDocs={globalDocs}
        onClose={() => ctrl.setPackKbOpen(false)}
        onChangePack={onPackChange}
        onPromoteToGlobalKb={onPromoteToGlobalKb}
      />

      <VersionHistoryDrawer
        open={ctrl.historyOpen}
        drafts={ctrl.historyData.drafts}
        releases={ctrl.historyData.releases}
        currentCapabilityIds={Object.keys(pack.capabilities)}
        onClose={() => ctrl.setHistoryOpen(false)}
        onPreviewVersion={async (ver) => {
          await engineBridge.releaseCheckoutFork({
            tenantId: project.tenantId,
            packDir: project.packDir,
            version: ver,
            mode: 'readonly_preview',
          });
        }}
        onForkVersion={async (ver) => {
          await engineBridge.releaseCheckoutFork({
            tenantId: project.tenantId,
            packDir: project.packDir,
            version: ver,
            mode: 'fork_new',
          });
        }}
      />

      <SubsetReleaseModal
        open={ctrl.releaseOpen}
        packDir={project.packDir}
        namespace={project.namespace}
        nodes={ctrl.nodes}
        gates={ctrl.releaseGates}
        isOffline={isOffline}
        onClose={() => ctrl.setReleaseOpen(false)}
        onPreviewClosure={(capabilityIds) =>
          engineBridge.releasePreviewClosure({ packDir: project.packDir, capabilityIds })
        }
        onExecuteRelease={async (input) => {
          const res = await engineBridge.releasePackageAndRecord({ packDir: project.packDir, ...input });
          await ctrl.refreshViewport();
          await ctrl.refreshHistory();
          return res;
        }}
      />

      <GlobalSearchModal
        open={ctrl.searchOpen}
        onClose={() => ctrl.setSearchOpen(false)}
        onSearch={(query) =>
          engineBridge.mapSearchFts({ packDir: project.packDir, query, limit: 30 })
        }
        onSelectHit={ctrl.handleSelectSearchHit}
      />

      <GlobalSimulatorDrawer
        open={ctrl.simulatorOpen}
        pack={pack}
        packDir={project.packDir}
        activeSimCapId={activeSimCapId}
        highlightedNodeIds={ctrl.highlightedNodeIds}
        localOverrides={localOverrides}
        cliBridge={cliBridge}
        onChangeOverrides={onLocalOverridesChange}
        onOpenLocalOverrides={() => ctrl.setOverridesOpen(true)}
        onHandoffNavigate={(capId) =>
          ctrl.setHighlightedNodeIds((prev) => Array.from(new Set([...prev, capId])))
        }
        onClose={() => {
          ctrl.setSimulatorOpen(false);
          ctrl.setHighlightedNodeIds([]);
          ctrl.setHighlightedEdgeIds([]);
        }}
      />

      <AiDraftDrawer
        open={ctrl.aiDrawerOpen}
        pack={pack}
        packDir={project.packDir}
        selectedCapabilityId={ctrl.selectedNode?.level === 2 ? ctrl.selectedNode.nodeId : undefined}
        studioPolicy={studioPolicy}
        aiDraftedNodes={ctrl.aiDraftedNodes}
        onClose={() => ctrl.setAiDrawerOpen(false)}
        onApplyDraft={(nextPack, applied) => {
          onPackChange(nextPack);
          ctrl.setAiDraftedNodes((prev) => Array.from(new Set([...prev, ...applied])));
        }}
        bridge={cliBridge}
      />

      {ctrl.overridesOpen && (
        <LocalOverrideModal
          pack={pack}
          capabilityId={ctrl.selectedNode?.level === 2 ? ctrl.selectedNode.nodeId : undefined}
          packDir={project.packDir}
          overrides={localOverrides}
          onChangeOverrides={onLocalOverridesChange}
          onClose={() => ctrl.setOverridesOpen(false)}
          bridge={cliBridge}
        />
      )}
    </>
  );
};
