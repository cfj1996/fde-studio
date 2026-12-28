/**
 * Four-state lighting, map nodes/edges, viewport, and FTS search types
 * (data-model.md §3.3-3.4, §4; contracts/tauri-ipc.md §2).
 */

export type LightState = 'dark' | 'warm' | 'lit' | 'released';
export type MapNodeOrigin = 'extracted' | 'ai_draft' | 'manual';
export type ReviewStatus = 'unreviewed' | 'reviewed';
export type LodLevel = 0 | 1 | 2;
export type CardDisplayMode = 'hidden_in_parent' | 'chip' | 'compact' | 'full';

export type LightingCheckCode =
  | 'INVALID_ID_OR_DOMAIN'
  | 'MISSING_PERMISSIONS'
  | 'PIPELINE_CONTRACT_ERROR'
  | 'WRITE_SAFETY_INCOMPLETE'
  | 'LOCKED_GLOBAL_KB_VIOLATION'
  | 'UNREVIEWED_CHANGES';

export type JumpSection =
  | 'basic'
  | 'permissions'
  | 'pipeline'
  | 'surface_guardrails'
  | 'knowledge'
  | 'review';

export interface LightingCheckItem {
  code: LightingCheckCode;
  passed: boolean;
  label: string;
  detail: string;
  jumpSection?: JumpSection;
}

export interface LightingEvaluationResult {
  canLight: boolean;
  recommendedState: LightState;
  checks: LightingCheckItem[];
  missing: LightingCheckItem[];
}

export interface MapNodeView {
  nodeId: string;
  parentId?: string | null;
  level: LodLevel;
  domainId: string;
  title: string;
  subtitle?: string | null;
  lightState: LightState;
  excluded: boolean;
  origin: MapNodeOrigin;
  reviewStatus: ReviewStatus;
  lockedFields: string[];
  missing: LightingCheckItem[];
  missingCount: number;
  factCount: number;
  litChildCount: number;
  totalChildCount: number;
  x: number;
  y: number;
  w: number;
  h: number;
  lastReleasedVersion?: string | null;
  sourceRemovedWarning?: boolean;
  operationCount?: number;
  litOperationCount?: number;
  confirmedContractCount?: number;
  knowledgeCount?: number;
  routePath?: string | null;
  permissionKey?: string | null;
  updatedAt: string;
}

export type MapEdgeKind = 'handoff' | 'dependency' | 'domain_agg' | 'module_agg';

export interface MapEdgeView {
  edgeId: string;
  sourceNodeId: string;
  targetNodeId: string;
  edgeKind: MapEdgeKind;
  level: LodLevel;
  weight: number;
  label?: string;
  meta?: Record<string, unknown>;
}

export interface ViewportBounds {
  minX: number;
  minY: number;
  maxX: number;
  maxY: number;
}

export interface ViewportState {
  x: number;
  y: number;
  zoom: number;
}

export interface ViewportQueryInput {
  packDir: string;
  bounds: ViewportBounds;
  zoom: number;
  stateFilter?: LightState[];
  domainId?: string | null;
  maxNodes?: number;
}

export interface MapStatsSummary {
  totalCount: number;
  litCount: number;
  releasedCount: number;
  pendingProposals: number;
}

export interface ViewportQueryResult {
  lodLevel: LodLevel;
  nodes: MapNodeView[];
  edges: MapEdgeView[];
  stats: MapStatsSummary;
}

export interface DomainProgressSummary {
  domainId: string;
  litCount: number;
  totalCount: number;
}

export interface MapSearchHit {
  entityType: 'node' | 'fact' | 'rule' | string;
  entityId: string;
  domainId: string;
  title: string;
  snippet: string;
  position?: { x: number; y: number };
}

export interface MapSearchResult {
  hits: MapSearchHit[];
  elapsedMs: number;
}

export interface MapMutateNodeInput {
  packDir: string;
  nodeId: string;
  patch: {
    title?: string;
    subtitle?: string;
    domainId?: string;
    excluded?: boolean;
    position?: { x: number; y: number };
    lightState?: LightState;
    missing?: LightingCheckItem[];
  };
  lockFields?: string[];
  markReviewed?: boolean;
}

export interface MapMutateNodeResult {
  node: MapNodeView;
  domainStats: DomainProgressSummary;
}

export type ProblemTab = 'config_missing' | 'unreviewed_only';
export type EditorPreset = 'vscode' | 'cursor' | 'jetbrains' | 'system';

export interface ProblemIssueItem {
  code: LightingCheckCode;
  message: string;
  fieldPath?: string;
}

export interface ProblemNodeItem {
  nodeId: string;
  nodeTitle: string;
  domainId: string;
  breadcrumb: string[];
  issues: ProblemIssueItem[];
}

export interface ProblemsTotals {
  configMissingNodes: number;
  unreviewedOnlyNodes: number;
  pendingProposals: number;
  unmappedFacts: number;
  unreleasedLitCount?: number;
  byCode: Record<string, number>;
}

export interface MapListProblemsInput {
  packDir: string;
  tab: ProblemTab;
  code?: LightingCheckCode;
  domainId?: string;
  cursor?: string;
  limit?: number;
}

export interface ProblemsPageResult {
  items: ProblemNodeItem[];
  nextCursor?: string;
  totals: ProblemsTotals;
}

export interface OutlineChildItem {
  nodeId: string;
  level: LodLevel;
  title: string;
  lightState: LightState;
  problemCount: number;
  childCount: number;
}

export interface OpenInEditorInput {
  packDir: string;
  sourceId?: string;
  filePath: string;
  line?: number;
  editor?: EditorPreset;
}

export interface OpenInEditorResult {
  opened: boolean;
  resolvedPath?: string;
  fallback?: 'copied_to_clipboard';
}
