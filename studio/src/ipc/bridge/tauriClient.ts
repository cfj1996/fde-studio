/**
 * Thin Tauri IPC invoke/event adapter wrapping exact Rust commands from
 * contracts/tauri-ipc.md with response normalization.
 */

import type {
  ApplyPlanResult,
  ChangeProposalView,
  FeatureDetail,
  IngestionProgressEvent,
  MapMutateNodeResult,
  MapNodeView,
  MapPlanPreview,
  MapRebuildResult,
  NodeCallChainResponse,
  OperationLightResult,
  RecognitionApplyResult,
  RecognitionPreview,
  RecognitionSettings,
  SourceFactView,
  SourceRecord,
  UnmappedFactsPage,
  ViewportQueryResult,
} from '../../types/workbench';
import { isTauriRuntime } from '../fdeCliBridge';
import type { StudioEngineBridge } from '../studioEngineBridge';
import {
  normalizeMapNodeView,
  normalizeProposalView,
  normalizeSourceFactView,
  type RawMissingItem,
} from './normalizers';

export type TauriInvokeFn = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

async function getTauriInvoke(): Promise<TauriInvokeFn | null> {
  if (!isTauriRuntime()) return null;
  try {
    const mod = await import('@tauri-apps/api/core');
    return mod.invoke;
  } catch {
    return null;
  }
}

export function createTauriEngineBridge(
  fallbackAdapter: StudioEngineBridge,
  invokeOverride?: TauriInvokeFn,
): StudioEngineBridge {
  async function invokeOrFallback<T>(
    cmd: string,
    args: Record<string, unknown>,
    fallback: () => Promise<T>,
  ): Promise<T> {
    const inv = invokeOverride ?? (await getTauriInvoke());
    return inv ? inv<T>(cmd, args) : fallback();
  }

  return {
    workspaceListProjects(tenantId) {
      return invokeOrFallback('workspace_list_projects', { tenantId }, () =>
        fallbackAdapter.workspaceListProjects(tenantId),
      );
    },
    workspaceCreateProject(input) {
      return invokeOrFallback('workspace_create_project', { ...input }, () =>
        fallbackAdapter.workspaceCreateProject(input),
      );
    },
    workspaceOpenProject(tenantId, packDir) {
      return invokeOrFallback('workspace_open_project', { tenantId, packDir }, () =>
        fallbackAdapter.workspaceOpenProject(tenantId, packDir),
      );
    },
    workspaceImportArchive(input) {
      return invokeOrFallback('workspace_import_archive', { ...input }, () =>
        fallbackAdapter.workspaceImportArchive(input),
      );
    },
    workspaceRenameProject(tenantId, projectId, newName) {
      return invokeOrFallback('workspace_rename_project', { tenantId, projectId, newName }, () =>
        fallbackAdapter.workspaceRenameProject(tenantId, projectId, newName),
      );
    },
    workspaceRemoveProject(tenantId, projectId) {
      return invokeOrFallback('workspace_remove_project', { tenantId, projectId }, () =>
        fallbackAdapter.workspaceRemoveProject(tenantId, projectId),
      );
    },
    async mapQueryViewport(input) {
      const raw = await invokeOrFallback<ViewportQueryResult>('map_query_viewport', { ...input }, () =>
        fallbackAdapter.mapQueryViewport(input),
      );
      return {
        ...raw,
        nodes: (raw.nodes ?? []).map((n) =>
          normalizeMapNodeView(n as MapNodeView & { missing?: RawMissingItem[] }),
        ),
      };
    },
    async mapGetNode(packDir, nodeId) {
      const raw = await invokeOrFallback<MapNodeView | null>(
        'map_get_node',
        { packDir, nodeId },
        () => fallbackAdapter.mapGetNode(packDir, nodeId),
      );
      return raw ? normalizeMapNodeView(raw as MapNodeView & { missing?: RawMissingItem[] }) : null;
    },
    mapSearchFts(input) {
      return invokeOrFallback('map_search_fts', { ...input }, () =>
        fallbackAdapter.mapSearchFts(input),
      );
    },
    async mapMutateNode(input) {
      const raw = await invokeOrFallback<MapMutateNodeResult>('map_mutate_node', { ...input }, () =>
        fallbackAdapter.mapMutateNode(input),
      );
      return {
        ...raw,
        node: normalizeMapNodeView(raw.node as MapNodeView & { missing?: RawMissingItem[] }),
      };
    },
    async mapRunDomainLayout(input) {
      const raw = await invokeOrFallback<{ updated?: number; updatedNodes?: number }>(
        'map_run_domain_layout',
        { ...input },
        () => fallbackAdapter.mapRunDomainLayout(input),
      );
      return { updated: raw.updated ?? raw.updatedNodes ?? 0 };
    },
    mapListProblems(input) {
      return invokeOrFallback('map_list_problems', { ...input }, () =>
        fallbackAdapter.mapListProblems(input),
      );
    },
    mapBatchMarkReviewed(input) {
      return invokeOrFallback('map_batch_mark_reviewed', { ...input }, () =>
        fallbackAdapter.mapBatchMarkReviewed(input),
      );
    },
    mapListChildren(input) {
      return invokeOrFallback('map_list_children', { ...input }, () =>
        fallbackAdapter.mapListChildren(input),
      );
    },
    openInEditor(input) {
      return invokeOrFallback('open_in_editor', { ...input }, () =>
        fallbackAdapter.openInEditor(input),
      );
    },
    sourceAddAndIndex(input) {
      return invokeOrFallback('source_add_and_index', { ...input }, () =>
        fallbackAdapter.sourceAddAndIndex(input),
      );
    },
    sourcePickLocalPaths(mode) {
      return invokeOrFallback('source_pick_local_paths', { mode }, () =>
        fallbackAdapter.sourcePickLocalPaths(mode),
      );
    },
    sourceInspectLocalPaths(paths) {
      return invokeOrFallback('source_inspect_local_paths', { paths }, () =>
        fallbackAdapter.sourceInspectLocalPaths(paths),
      );
    },
    sourceProbeMcp(input) {
      return invokeOrFallback('source_probe_mcp', { input }, () =>
        fallbackAdapter.sourceProbeMcp(input),
      );
    },
    sourceRemove(packDir, sourceId) {
      return invokeOrFallback('source_remove', { packDir, sourceId }, () =>
        fallbackAdapter.sourceRemove(packDir, sourceId),
      );
    },
    sourceControlJob(input) {
      return invokeOrFallback('source_control_job', { ...input }, () =>
        fallbackAdapter.sourceControlJob(input),
      );
    },
    async sourceListUnmappedFacts(input) {
      const raw = await invokeOrFallback<UnmappedFactsPage>(
        'source_list_unmapped_facts',
        { ...input },
        () => fallbackAdapter.sourceListUnmappedFacts(input),
      );
      return {
        ...raw,
        items: (raw.items ?? []).map((f) =>
          normalizeSourceFactView(f as SourceFactView & { payloadJson?: unknown }),
        ),
      };
    },
    mapGenerateOrDiff(input) {
      return invokeOrFallback('map_generate_or_diff', { ...input }, () =>
        fallbackAdapter.mapGenerateOrDiff(input),
      );
    },
    async mapAddFactToMap(packDir, factId) {
      const raw = await invokeOrFallback<MapNodeView>(
        'map_add_fact_to_map',
        { packDir, factId },
        () => fallbackAdapter.mapAddFactToMap(packDir, factId),
      );
      return normalizeMapNodeView(raw as MapNodeView & { missing?: RawMissingItem[] });
    },
    mapPlanWithAi(request) {
      return invokeOrFallback<MapPlanPreview>('map_plan_with_ai', { request }, () =>
        fallbackAdapter.mapPlanWithAi(request),
      );
    },
    mapApplyPlanPreview(packDir, preview) {
      return invokeOrFallback<ApplyPlanResult>(
        'map_apply_plan_preview',
        { packDir, preview },
        () => fallbackAdapter.mapApplyPlanPreview(packDir, preview),
      );
    },
    codeGraphGetCallChain(packDir, nodeId, maxHops = 3) {
      return invokeOrFallback<NodeCallChainResponse>(
        'code_graph_get_call_chain',
        { packDir, nodeId, maxHops },
        () => fallbackAdapter.codeGraphGetCallChain(packDir, nodeId, maxHops),
      );
    },
    async mapCreateManualNode(packDir, title, domainSlug) {
      const raw = await invokeOrFallback<MapNodeView>(
        'map_create_manual_node',
        { packDir, title, domainSlug },
        () => fallbackAdapter.mapCreateManualNode(packDir, title, domainSlug),
      );
      return normalizeMapNodeView(raw as MapNodeView & { missing?: RawMissingItem[] });
    },
    recognitionPreview(request) {
      return invokeOrFallback<RecognitionPreview>('recognition_preview', { request }, () =>
        fallbackAdapter.recognitionPreview(request),
      );
    },
    recognitionApply(packDir, previewId) {
      return invokeOrFallback<RecognitionApplyResult>(
        'recognition_apply',
        { packDir, previewId },
        () => fallbackAdapter.recognitionApply(packDir, previewId),
      );
    },
    mapRebuild(packDir) {
      return invokeOrFallback<MapRebuildResult>('map_rebuild', { packDir }, () =>
        fallbackAdapter.mapRebuild(packDir),
      );
    },
    featureGetDetail(packDir, nodeId) {
      return invokeOrFallback<FeatureDetail>('feature_get_detail', { packDir, nodeId }, () =>
        fallbackAdapter.featureGetDetail(packDir, nodeId),
      );
    },
    featureUpdatePermissionKey(packDir, nodeId, permissionKey) {
      return invokeOrFallback<{ permissionKey: string; lockedFields: string[] }>(
        'feature_update_permission_key',
        { packDir, nodeId, permissionKey },
        () => fallbackAdapter.featureUpdatePermissionKey(packDir, nodeId, permissionKey),
      );
    },
    operationSetLight(packDir, nodeId, opKey, lit) {
      return invokeOrFallback<OperationLightResult>(
        'operation_set_light',
        { packDir, nodeId, opKey, lit },
        () => fallbackAdapter.operationSetLight(packDir, nodeId, opKey, lit),
      );
    },
    sourceSetRole(packDir, sourceId, role) {
      return invokeOrFallback<SourceRecord>('source_set_role', { packDir, sourceId, role }, () =>
        fallbackAdapter.sourceSetRole(packDir, sourceId, role),
      );
    },
    recognitionSettingsGet(packDir) {
      return invokeOrFallback<RecognitionSettings>('recognition_settings_get', { packDir }, () =>
        fallbackAdapter.recognitionSettingsGet(packDir),
      );
    },
    recognitionSettingsSet(packDir, settings) {
      return invokeOrFallback<RecognitionSettings>(
        'recognition_settings_set',
        { packDir, settings },
        () => fallbackAdapter.recognitionSettingsSet(packDir, settings),
      );
    },
    async proposalsList(input) {
      const raw = await invokeOrFallback<{ items: ChangeProposalView[]; total: number }>(
        'proposals_list',
        { ...input },
        () => fallbackAdapter.proposalsList(input),
      );
      return {
        ...raw,
        items: (raw.items ?? []).map((p) =>
          normalizeProposalView(
            p as ChangeProposalView & { beforeJson?: unknown; proposedJson?: unknown },
          ),
        ),
      };
    },
    proposalsResolve(input) {
      return invokeOrFallback('proposals_resolve', { ...input }, () =>
        fallbackAdapter.proposalsResolve(input),
      );
    },
    releasePreviewClosure(input) {
      return invokeOrFallback('release_preview_closure', { ...input }, () =>
        fallbackAdapter.releasePreviewClosure(input),
      );
    },
    releasePackageAndRecord(input) {
      return invokeOrFallback('release_package_and_record', { ...input }, () =>
        fallbackAdapter.releasePackageAndRecord(input),
      );
    },
    releaseListHistory(input) {
      return invokeOrFallback('release_list_history', { ...input }, () =>
        fallbackAdapter.releaseListHistory(input),
      );
    },
    releaseCheckoutFork(input) {
      return invokeOrFallback('release_checkout_fork', { ...input }, () =>
        fallbackAdapter.releaseCheckoutFork(input),
      );
    },
    async listSources(packDir) {
      const res = await invokeOrFallback<{ sources: SourceRecord[] }>(
        'source_list',
        { packDir },
        async () => ({
          sources: fallbackAdapter.listSources ? await fallbackAdapter.listSources(packDir) : [],
        }),
      );
      return res.sources ?? [];
    },
    getProjectPack(packDir) {
      return fallbackAdapter.getProjectPack
        ? fallbackAdapter.getProjectPack(packDir)
        : Promise.resolve(null);
    },
    saveProjectPack(packDir, pack) {
      return fallbackAdapter.saveProjectPack
        ? fallbackAdapter.saveProjectPack(packDir, pack)
        : Promise.resolve();
    },
    subscribeIngestionProgress(handler) {
      if (isTauriRuntime()) {
        let disposed = false;
        let unlistenFn: (() => void) | null = null;
        void import('@tauri-apps/api/event')
          .then(({ listen }) =>
            listen<IngestionProgressEvent>('studio://ingestion-progress', (event) => {
              if (!disposed && event.payload) handler(event.payload);
            }),
          )
          .then((unlisten) => {
            if (disposed) unlisten();
            else unlistenFn = unlisten;
          })
          .catch(() => {});
        return () => {
          disposed = true;
          unlistenFn?.();
        };
      }
      return fallbackAdapter.subscribeIngestionProgress
        ? fallbackAdapter.subscribeIngestionProgress(handler)
        : () => {};
    },
  };
}
