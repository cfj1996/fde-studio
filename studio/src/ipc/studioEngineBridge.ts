/**
 * Thin facade & factory export for Studio Engine IPC Bridge (contracts/tauri-ipc.md).
 * Implementation is split by domain under ./bridge/*.
 */

import type { BusinessPack } from '../types/packContract';
import type {
  ApplyPlanResult,
  ChangeProposalView,
  CreateProjectInput,
  FeatureDetail,
  GenerateOrDiffResult,
  ImportArchiveInput,
  ImportArchiveResult,
  IngestionProgressEvent,
  LocalPathInspection,
  MapListProblemsInput,
  MapMutateNodeInput,
  MapMutateNodeResult,
  MapNodeView,
  MapPlanPreview,
  MapPlanRequest,
  MapRebuildResult,
  MapSearchResult,
  McpProbeInput,
  McpProbeResult,
  NodeCallChainResponse,
  OpenInEditorInput,
  OpenInEditorResult,
  OpenProjectResult,
  OperationLightResult,
  OutlineChildItem,
  ProblemsPageResult,
  ProjectCardSummary,
  ProposalResolutionAction,
  RecognitionApplyResult,
  RecognitionPreview,
  RecognitionPreviewRequest,
  RecognitionSettings,
  ReleaseClosurePreview,
  ReleaseHistoryResult,
  ReleasePackageInput,
  ReleasePackageResult,
  SourceKind,
  SourceRecord,
  SourceRole,
  UnmappedFactsPage,
  ViewportQueryInput,
  ViewportQueryResult,
} from '../types/workbench';
import {
  createInMemoryStoreContext,
  type InMemoryBridgeSeed,
} from './bridge/fallbackState';
import { createWorkspaceFallback } from './bridge/fallbackWorkspace';
import { createMapFallback } from './bridge/fallbackMap';
import { createWorkbenchFallback } from './bridge/fallbackWorkbench';
import { createIngestionFallback } from './bridge/fallbackIngestion';
import { createDiffFallback } from './bridge/fallbackDiff';
import { createReleaseFallback } from './bridge/fallbackRelease';
import { createAiPlanFallback } from './bridge/fallbackAiPlan';
import { createRecognitionFallback } from './bridge/fallbackRecognition';
import { createTauriEngineBridge, type TauriInvokeFn } from './bridge/tauriClient';

export {
  NAMESPACE_PATTERN,
  type InMemoryBridgeSeed,
} from './bridge/fallbackState';
export {
  normalizeLightingCheckItem,
  normalizeMapNodeView,
  normalizeProposalView,
  normalizeSourceFactView,
} from './bridge/normalizers';
export {
  createStudioIrClient,
  type IrInvokeFn,
  type StudioIrClient,
} from './bridge/irClient';

export interface StudioEngineBridge {
  workspaceListProjects(tenantId: string): Promise<{ projects: ProjectCardSummary[] }>;
  workspaceCreateProject(input: CreateProjectInput): Promise<{ project: ProjectCardSummary }>;
  workspaceOpenProject(tenantId: string, packDir: string): Promise<OpenProjectResult>;
  workspaceImportArchive(input: ImportArchiveInput): Promise<ImportArchiveResult>;
  workspaceRenameProject(
    tenantId: string,
    projectId: string,
    newName: string,
  ): Promise<{ project: ProjectCardSummary }>;
  workspaceRemoveProject(tenantId: string, projectId: string): Promise<{ removed: boolean }>;

  mapQueryViewport(input: ViewportQueryInput): Promise<ViewportQueryResult>;
  mapGetNode(packDir: string, nodeId: string): Promise<MapNodeView | null>;
  mapSearchFts(input: {
    packDir: string;
    query: string;
    entityTypes?: string[];
    limit?: number;
  }): Promise<MapSearchResult>;
  mapMutateNode(input: MapMutateNodeInput): Promise<MapMutateNodeResult>;
  mapRunDomainLayout(input: { packDir: string; domainId?: string }): Promise<{ updated: number }>;
  mapListProblems(input: MapListProblemsInput): Promise<ProblemsPageResult>;
  mapBatchMarkReviewed(input: {
    packDir: string;
    nodeIds: string[];
  }): Promise<{ updatedCount: number }>;
  mapListChildren(input: {
    packDir: string;
    parentId: string | null;
    stateFilter?: import('../types/workbench').LightState[];
  }): Promise<{ items: OutlineChildItem[] }>;
  openInEditor(input: OpenInEditorInput): Promise<OpenInEditorResult>;

  sourceAddAndIndex(input: {
    packDir: string;
    kind: SourceKind;
    name: string;
    locator: string;
    options?: Record<string, unknown>;
  }): Promise<{ source: SourceRecord; jobId: string }>;
  sourcePickLocalPaths(mode: 'folder' | 'files'): Promise<{ paths: string[] }>;
  sourceInspectLocalPaths(paths: string[]): Promise<{ items: LocalPathInspection[] }>;
  sourceProbeMcp(input: McpProbeInput): Promise<McpProbeResult>;
  sourceRemove(packDir: string, sourceId: string): Promise<{ removed: boolean }>;
  sourceControlJob(input: {
    packDir: string;
    jobId: string;
    action: 'pause' | 'resume' | 'cancel';
  }): Promise<{ jobId: string; status: string }>;
  sourceListUnmappedFacts(input: {
    packDir: string;
    sourceId?: string;
    query?: string;
    page: number;
    pageSize: number;
  }): Promise<UnmappedFactsPage>;
  mapGenerateOrDiff(input: {
    packDir: string;
    sourceIds?: string[];
    mode: 'initialize' | 'incremental_diff';
    aiMode: 'deterministic_only' | 'ai_assisted';
  }): Promise<GenerateOrDiffResult>;
  mapAddFactToMap(packDir: string, factId: string): Promise<MapNodeView>;
  mapPlanWithAi(request: MapPlanRequest): Promise<MapPlanPreview>;
  mapApplyPlanPreview(packDir: string, preview: MapPlanPreview): Promise<ApplyPlanResult>;
  codeGraphGetCallChain(
    packDir: string,
    nodeId: string,
    maxHops?: number,
  ): Promise<NodeCallChainResponse>;
  mapCreateManualNode(
    packDir: string,
    title: string,
    domainSlug?: string,
  ): Promise<MapNodeView>;

  recognitionPreview(request: RecognitionPreviewRequest): Promise<RecognitionPreview>;
  recognitionApply(packDir: string, previewId: string): Promise<RecognitionApplyResult>;
  mapRebuild(packDir: string): Promise<MapRebuildResult>;
  featureGetDetail(packDir: string, nodeId: string): Promise<FeatureDetail>;
  featureUpdatePermissionKey(
    packDir: string,
    nodeId: string,
    permissionKey: string,
  ): Promise<{ permissionKey: string; lockedFields: string[] }>;
  operationSetLight(
    packDir: string,
    nodeId: string,
    opKey: string,
    lit: boolean,
  ): Promise<OperationLightResult>;
  sourceSetRole(packDir: string, sourceId: string, role: SourceRole): Promise<SourceRecord>;
  recognitionSettingsGet(packDir: string): Promise<RecognitionSettings>;
  recognitionSettingsSet(
    packDir: string,
    settings: RecognitionSettings,
  ): Promise<RecognitionSettings>;
  proposalsList(input: {
    packDir: string;
    domainId?: string;
    kind?: string;
    status?: 'pending' | 'accepted' | 'rejected';
    page: number;
    pageSize: number;
  }): Promise<{ items: ChangeProposalView[]; total: number }>;
  proposalsResolve(input: {
    packDir: string;
    decisions: Array<{ proposalId: string; action: ProposalResolutionAction }>;
  }): Promise<{ resolved: number }>;

  releasePreviewClosure(input: {
    packDir: string;
    capabilityIds: string[];
  }): Promise<ReleaseClosurePreview>;
  releasePackageAndRecord(input: ReleasePackageInput): Promise<ReleasePackageResult>;
  releaseListHistory(input: { packDir: string }): Promise<ReleaseHistoryResult>;
  releaseCheckoutFork(input: {
    tenantId: string;
    packDir: string;
    version: string;
    mode: 'readonly_preview' | 'fork_new';
    targetDir?: string;
    newName?: string;
  }): Promise<{ ok?: boolean; targetDir?: string; readOnly: boolean; project?: ProjectCardSummary }>;

  listSources?(packDir: string): Promise<SourceRecord[]>;
  getProjectPack?(packDir: string): Promise<BusinessPack | null>;
  saveProjectPack?(packDir: string, pack: BusinessPack): Promise<void>;
  subscribeIngestionProgress?(handler: (evt: IngestionProgressEvent) => void): () => void;
}

export function createInMemoryStudioEngineBridge(seed?: InMemoryBridgeSeed): StudioEngineBridge {
  const ctx = createInMemoryStoreContext(seed);
  return {
    ...createWorkspaceFallback(ctx),
    ...createMapFallback(ctx),
    ...createWorkbenchFallback(ctx),
    ...createIngestionFallback(ctx),
    ...createDiffFallback(ctx),
    ...createReleaseFallback(ctx),
    ...createAiPlanFallback(ctx),
    ...createRecognitionFallback(ctx),
  };
}

export function createStudioEngineBridge(
  fallbackAdapter: StudioEngineBridge = createInMemoryStudioEngineBridge(),
  invokeOverride?: TauriInvokeFn,
): StudioEngineBridge {
  return createTauriEngineBridge(fallbackAdapter, invokeOverride);
}

export const studioEngineBridge: StudioEngineBridge = createStudioEngineBridge();
