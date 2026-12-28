/**
 * Thin facade & factory export for Studio Engine IPC Bridge (contracts/tauri-ipc.md).
 * Implementation is split by domain under ./bridge/*.
 */

import type { BusinessPack } from '../types/packContract';
import type {
  ApplyPlanResult,
  ChangeProposalView,
  CreateProjectInput,
  GenerateOrDiffResult,
  ImportArchiveInput,
  ImportArchiveResult,
  IngestionProgressEvent,
  LocalPathInspection,
  MapMutateNodeInput,
  MapMutateNodeResult,
  MapNodeView,
  MapPlanPreview,
  MapPlanRequest,
  MapSearchResult,
  McpProbeInput,
  McpProbeResult,
  NodeCallChainResponse,
  OpenProjectResult,
  ProjectCardSummary,
  ProposalResolutionAction,
  ReleaseClosurePreview,
  ReleaseHistoryResult,
  ReleasePackageInput,
  ReleasePackageResult,
  SourceKind,
  SourceRecord,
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
import { createIngestionFallback } from './bridge/fallbackIngestion';
import { createDiffFallback } from './bridge/fallbackDiff';
import { createReleaseFallback } from './bridge/fallbackRelease';
import { createAiPlanFallback } from './bridge/fallbackAiPlan';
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
  mapSearchFts(input: {
    packDir: string;
    query: string;
    entityTypes?: string[];
    limit?: number;
  }): Promise<MapSearchResult>;
  mapMutateNode(input: MapMutateNodeInput): Promise<MapMutateNodeResult>;
  mapRunDomainLayout(input: { packDir: string; domainId?: string }): Promise<{ updated: number }>;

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
    ...createIngestionFallback(ctx),
    ...createDiffFallback(ctx),
    ...createReleaseFallback(ctx),
    ...createAiPlanFallback(ctx),
  };
}

export function createStudioEngineBridge(
  fallbackAdapter: StudioEngineBridge = createInMemoryStudioEngineBridge(),
  invokeOverride?: TauriInvokeFn,
): StudioEngineBridge {
  return createTauriEngineBridge(fallbackAdapter, invokeOverride);
}

export const studioEngineBridge: StudioEngineBridge = createStudioEngineBridge();
