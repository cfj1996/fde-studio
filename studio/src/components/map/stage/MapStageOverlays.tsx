import React, { useMemo, useState } from 'react';
import type {
  BusinessPack,
  EffectiveStudioPolicy,
  KnowledgeDocSpec,
  LocalOverrides,
} from '../../../types/packContract';
import type {
  EditorPreset,
  GlobalKnowledgeDoc,
  ProjectCardSummary,
} from '../../../types/workbench';
import type { FdeCliV2Bridge } from '../../../ipc/fdeCliBridge';
import type { StudioEngineBridge } from '../../../ipc/studioEngineBridge';
import { UnmappedFactsTray } from '../UnmappedFactsTray';
import { SourcesDrawer } from '../SourcesDrawer';
import { RecognitionSettingsModal } from '../sources/RecognitionSettingsModal';
import { ChangeProposalsDrawer } from '../../diff/ChangeProposalsDrawer';
import { PackKnowledgeDrawer } from '../../kb/PackKnowledgeDrawer';
import { VersionHistoryDrawer } from '../../release/VersionHistoryDrawer';
import { SubsetReleaseModal } from '../../release/SubsetReleaseModal';
import { GlobalSearchModal, type CommandPaletteAction } from '../../shell/GlobalSearchModal';
import { LocalOverrideModal } from '../../simulator/LocalOverrideModal';
import { AiDraftDrawer } from '../../AiDraftDrawer';
import { GlobalSimulatorDrawer } from './GlobalSimulatorDrawer';
import { ProjectSettingsModal } from '../workbench/ProjectSettingsModal';
import type { MapStageController } from './useMapStageController';
import { useI18n } from '../../../i18n';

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
  settingsOpen: boolean;
  preferredEditor: EditorPreset;
  onCloseSettings: () => void;
  onChangePreferredEditor: (ed: EditorPreset) => void;
  onWorkbenchDataMutated: () => void;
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
  settingsOpen,
  preferredEditor,
  onCloseSettings,
  onChangePreferredEditor,
  onWorkbenchDataMutated,
  onPackChange,
  onLocalOverridesChange,
  onBackToProjects,
  onOpenGlobalKb,
  onPromoteToGlobalKb,
}) => {
  const { t } = useI18n();
  const [recogSettingsOpen, setRecogSettingsOpen] = useState(false);
  const activeSimCapId =
    ctrl.selectedNode?.level === 2
      ? ctrl.selectedNode.nodeId
      : Object.keys(pack.capabilities)[0] ?? '';

  const paletteCommands: CommandPaletteAction[] = useMemo(
    () => [
      { id: 'back_projects', label: t('ide.cmd.backProjects'), keywords: '返回 项目 projects', run: onBackToProjects },
      { id: 'global_kb', label: t('ide.cmd.globalKb'), keywords: '公司知识库 global kb', run: onOpenGlobalKb },
      {
        id: 'sources',
        label: t('ide.cmd.sources'),
        keywords: '资料源 本地 远程 sources',
        run: () => {
          ctrl.setSourcesInitialTab('local');
          ctrl.setSourcesOpen(true);
        },
      },
      {
        id: 'mcp',
        label: t('ide.cmd.mcp'),
        keywords: 'mcp 服务 配置',
        run: () => {
          ctrl.setSourcesInitialTab('mcp');
          ctrl.setSourcesOpen(true);
        },
      },
      { id: 'pack_kb', label: t('ide.cmd.packKb'), keywords: '项目知识库 pack kb', run: () => ctrl.setPackKbOpen(true) },
      {
        id: 'proposals',
        label: t('ide.cmd.proposals'),
        keywords: '变更提案 资料更新 proposals',
        run: () => {
          void ctrl.refreshProposals();
          ctrl.setProposalsOpen(true);
        },
      },
      { id: 'unmapped', label: t('ide.cmd.unmapped'), keywords: '未归类 接口 unmapped', run: () => ctrl.setUnmappedOpen(true) },
      { id: 'history', label: t('ide.cmd.history'), keywords: '版本历史 草稿 正式版 history', run: () => ctrl.setHistoryOpen(true) },
      { id: 'local_overrides', label: t('ide.cmd.localOverrides'), keywords: '本地环境覆盖 overrides', run: () => ctrl.setOverridesOpen(true) },
      { id: 'recognition', label: t('ide.cmd.recognition'), keywords: '代码识别规则 recognition', run: () => setRecogSettingsOpen(true) },
      {
        id: 'rebuild_map',
        label: t('ide.cmd.rebuildMap'),
        keywords: '重新生成地图 重建 rebuild',
        run: () => {
          void engineBridge.mapRebuild(project.packDir).then(async () => {
            await ctrl.refreshProposals();
            onWorkbenchDataMutated();
          });
        },
      },
      { id: 'ai', label: t('ide.cmd.ai'), keywords: 'ai 助手 copilot', run: () => ctrl.setAiDrawerOpen(true) },
      { id: 'simulate', label: t('ide.action.simulate'), keywords: '试跑 仿真 simulate', run: () => ctrl.setSimulatorOpen(true) },
      { id: 'release', label: t('ide.action.release'), keywords: '发布 打包 release', run: () => ctrl.setReleaseOpen(true) },
    ],
    [t, onBackToProjects, onOpenGlobalKb, ctrl, engineBridge, project.packDir, onWorkbenchDataMutated],
  );

  return (
    <>
      <ProjectSettingsModal
        open={settingsOpen}
        namespace={project.namespace}
        preferredEditor={preferredEditor}
        onChangePreferredEditor={onChangePreferredEditor}
        onOpenSources={() => {
          ctrl.setSourcesInitialTab('local');
          ctrl.setSourcesOpen(true);
        }}
        onOpenMcp={() => {
          ctrl.setSourcesInitialTab('mcp');
          ctrl.setSourcesOpen(true);
        }}
        onOpenOverrides={() => ctrl.setOverridesOpen(true)}
        onOpenRecognitionSettings={() => setRecogSettingsOpen(true)}
        onClose={onCloseSettings}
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
          onWorkbenchDataMutated();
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
            onWorkbenchDataMutated();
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
            onWorkbenchDataMutated();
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
            onWorkbenchDataMutated();
            await ctrl.refreshProposals();
            await ctrl.refreshUnmapped();
            ctrl.setSourcesOpen(false);
            if (mode === 'incremental_diff') ctrl.setProposalsOpen(true);
          } finally {
            ctrl.setSourcesBusy(false);
          }
        }}
        onPlanMapWithAi={(req) => engineBridge.mapPlanWithAi(req)}
        onApplyPlanPreview={async (preview) => {
          const res = await ctrl.handleApplyAiPlanPreview(preview);
          onWorkbenchDataMutated();
          return res;
        }}
        onSetSourceRole={async (sourceId, role) => {
          await engineBridge.sourceSetRole(project.packDir, sourceId, role);
          await ctrl.refreshSources();
        }}
        onPreviewRecognition={(req) => engineBridge.recognitionPreview(req)}
        onApplyRecognition={async (previewId) => {
          const r = await engineBridge.recognitionApply(project.packDir, previewId);
          onWorkbenchDataMutated();
          await ctrl.refreshProposals();
          return r;
        }}
        onOpenRecognitionSettings={() => setRecogSettingsOpen(true)}
      />

      <RecognitionSettingsModal
        open={recogSettingsOpen}
        packDir={project.packDir}
        onClose={() => setRecogSettingsOpen(false)}
        onLoad={(dir) => engineBridge.recognitionSettingsGet(dir)}
        onSave={(dir, s) => engineBridge.recognitionSettingsSet(dir, s)}
      />

      <ChangeProposalsDrawer
        open={ctrl.proposalsOpen}
        proposals={ctrl.proposals}
        onClose={() => ctrl.setProposalsOpen(false)}
        onResolve={async (decisions) => {
          await engineBridge.proposalsResolve({ packDir: project.packDir, decisions });
          await ctrl.refreshProposals();
          onWorkbenchDataMutated();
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
          onWorkbenchDataMutated();
          await ctrl.refreshHistory();
          return res;
        }}
      />

      <GlobalSearchModal
        open={ctrl.searchOpen}
        commands={paletteCommands}
        onClose={() => ctrl.setSearchOpen(false)}
        onSearch={(query) => engineBridge.mapSearchFts({ packDir: project.packDir, query, limit: 30 })}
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
