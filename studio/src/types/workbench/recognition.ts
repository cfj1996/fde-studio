/**
 * 005-frontend-skeleton-recognition IPC contracts (1:1 with Rust `recognition::model` &
 * `specs/005-frontend-skeleton-recognition/contracts/tauri-ipc.md`).
 */

import type { LlmConnectionConfig } from './aiPlan';

export type SourceRole = 'auto' | 'structure' | 'contract' | 'knowledge' | 'tooling';
export type EffectiveSourceRole = 'structure' | 'contract' | 'knowledge' | 'tooling';

export type TitleSource =
  | 'route_title'
  | 'route_name'
  | 'router_file'
  | 'directory'
  | 'lexicon'
  | 'heuristic'
  | 'ai'
  | 'manual';

export interface LangRule {
  glob: string;
  language: string;
  extractor: string;
}

export interface RecognitionSettings {
  langRules: LangRule[];
  aliases: Record<string, string>;
  entryFiles: string[];
  docExcludeGlobs: string[];
  sourceRoles?: Record<string, SourceRole>;
}

export interface FileReportMetrics {
  parsed: number;
  textFallback: number;
  excluded: number;
  failed: number;
  unparsedByExt: Record<string, number>;
}

export interface CallSiteReportMetrics {
  total: number;
  uniqueOperations: number;
  dynamic: number;
  methodUnknown: number;
}

export interface RouteReportMetrics {
  total: number;
  features: number;
  subpages: number;
  titleFromRoute: number;
  duplicateConflicts: number;
}

export interface BindingReportMetrics {
  ownedOperations: number;
  unassignedOperations: number;
  bindingRate: number;
}

export interface NamingReportMetrics {
  duplicateTitleRate: number;
  verbOnlyTitles: number;
}

export interface ContractReportMetrics {
  confirmed: number;
  draft: number;
}

export interface EntryReportMetrics {
  entryFiles: string[];
  routerFiles: string[];
  fallbackHeuristic: boolean;
}

export interface RecognitionReport {
  files: FileReportMetrics;
  callSites: CallSiteReportMetrics;
  routes: RouteReportMetrics;
  binding: BindingReportMetrics;
  naming: NamingReportMetrics;
  contracts: ContractReportMetrics;
  entry: EntryReportMetrics;
}

export interface PreviewSubPage {
  key: string;
  routePath: string;
  title?: string;
  componentFile?: string;
}

export interface PreviewFeature {
  key: string;
  title: string;
  titleSource: TitleSource;
  confidence: number;
  routePath: string;
  componentFile?: string;
  subPages: PreviewSubPage[];
  ownedOperationCount: number;
  refOperationCount: number;
  knowledgeCount: number;
}

export interface PreviewModule {
  key: string;
  title: string;
  titleSource: TitleSource;
  confidence: number;
  features: PreviewFeature[];
}

export interface PreviewDomain {
  key: string;
  title: string;
  titleSource: TitleSource;
  confidence: number;
  modules: PreviewModule[];
}

export interface PreviewOperation {
  key: string;
  method: string;
  path: string;
  callSiteCount: number;
  sampleSite: string;
}

export interface RecognitionPreviewRequest {
  packDir: string;
  sourceIds?: string[];
  aiRefine?: {
    llm: LlmConnectionConfig;
    userIntent?: string;
  };
}

export interface RecognitionPreview {
  previewId: string;
  domains: PreviewDomain[];
  unassignedOperations: PreviewOperation[];
  report: RecognitionReport;
  warnings: string[];
  isExistingMap: boolean;
}

export interface RecognitionApplyResult {
  createdNodes: number;
  updatedNodes: number;
  preservedManualNodes: number;
  proposalsCreated: number;
  appliedMode: 'initialize' | 'merge_with_lock_protection';
}

export interface MapRebuildResult {
  replacedNodes: number;
  preservedManualNodes: number;
  proposalsCreated: number;
  report: RecognitionReport;
}

export interface FeatureOperationCallSite {
  file: string;
  line: number;
  style: string;
}

export interface FeatureOperationView {
  opKey: string;
  method: string;
  path: string;
  relation: 'owned' | 'ref';
  ownerFeatureTitle?: string;
  callSites: FeatureOperationCallSite[];
  lightState: 'dark' | 'warm' | 'lit' | 'released';
  contractStatus: 'draft' | 'confirmed';
  contractSource?: string;
  paramSkeleton: string[];
}

export interface FeatureKnowledgeView {
  factId: string;
  title: string;
  anchor?: string;
  score: number;
  method: 'path_proximity' | 'fts' | 'both';
}

export interface FeatureDetail {
  nodeId: string;
  key: string;
  title: string;
  titleSource: TitleSource;
  routePath: string;
  componentFile?: string;
  permissionKey?: string;
  lockedFields: string[];
  subPages: PreviewSubPage[];
  operations: FeatureOperationView[];
  knowledge: FeatureKnowledgeView[];
}

export interface OperationLightResult {
  opKey: string;
  lightState: 'dark' | 'warm' | 'lit';
  warning?: string;
  featureLightState: 'dark' | 'warm' | 'lit' | 'released';
  featureLitCount: number;
  featureTotalCount: number;
}
