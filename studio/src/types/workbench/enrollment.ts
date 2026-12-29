/**
 * Canonical TypeScript contracts for Spec Kit 008 (1:1 aligned with Rust Tauri IPC):
 * Cold Catalog Multi-Facet Index, Dual-Track AI Agent Enrollment Drawer,
 * Pipeline Strip, Zero-JSONPath Semantic Mapping, Staging Auth Capsule & Git SSOT Sync.
 */
import type {
  ActionKind,
  EvidenceTier,
  ExecutionMode,
  ObjectLink,
  VerifyEnv,
} from './ir';

export type ColdCatalogFacet = 'all' | 'route' | 'directory' | 'openapi_tag' | 'traffic_prefix';
export type SideEffectClass =
  | 'read_only'
  | 'read_only_confirmed'
  | 'unknown_needs_review'
  | 'mutation';
export type InputTargetKind = 'path' | 'query' | 'body' | 'header';
export type FieldVisibility = 'show' | 'mask' | 'hide_from_ai';
export type EnrollmentMode = 'new_module' | 'incremental_add';
export type EnrollmentPatchAction =
  | 'apply_patches'
  | 'ai_revise'
  | 'undo'
  | 'toggle_lock'
  | 'confirm_post_readonly'
  | 'toggle_split'
  | 'toggle_include'
  | 'set_side_effect';

export interface ColdCatalogSummary {
  codeRepoCount: number;
  openapiCount: number;
  trafficCount: number;
  candidateUnitCount: number;
  totalOpsCount: number;
  enrolledModuleCount: number;
  unresolvedCount: number;
  failedFilesCount: number;
}

export interface ColdCatalogFacetCounts {
  route: number;
  directory: number;
  openapiTag: number;
  trafficPrefix: number;
}

export interface ColdCatalogUnitView {
  unitId: string;
  title: string;
  slug: string;
  facet: string;
  sourceKinds: string[];
  sourceGlobs: string[];
  opCount: number;
  primaryOpCount: number;
  sharedOpCount: number;
  externalOpCount: number;
  enrolled: boolean;
  enrolledModuleId?: string | null;
  samplePaths: string[];
}

export interface UnresolvedCallSiteView {
  siteId: string;
  sourceId: string;
  filePath: string;
  line: number;
  rawUrl: string;
  method: string;
  style: string;
  reason: string;
}

export interface FailedParseFileView {
  sourceId: string;
  filePath: string;
  ext: string;
  reason: string;
}

export interface CatalogSearchUnitsRequest {
  packDir: string;
  query?: string;
  facet?: ColdCatalogFacet;
  includeUnresolved?: boolean;
  limit?: number;
  offset?: number;
}

export interface CatalogSearchUnitsResponse {
  summary: ColdCatalogSummary;
  facets: ColdCatalogFacetCounts;
  items: ColdCatalogUnitView[];
  total: number;
  unresolvedCallSites: UnresolvedCallSiteView[];
  failedFiles: FailedParseFileView[];
}

export interface EscalationReasonView {
  code: string;
  message: string;
  opId?: string;
}

export interface ParamWiringView {
  targetParam: string;
  sourceExpr: string;
}

export interface ProposalPipelineStep {
  stepId: string;
  opId: string;
  connectorId: string;
  method: string;
  normPath: string;
  role: string;
  parallelGroup?: string | null;
  dependsOn: string[];
  required: boolean;
  fallbackValue?: unknown;
  paramWiring: ParamWiringView[];
  forEachField?: string | null;
  maxBatchSize?: number | null;
}

export interface PermissionUnionView {
  match: string;
  keys: string[];
  connectors: string[];
}

export interface InputMappingRow {
  field: string;
  target: InputTargetKind | string;
  encoding: string;
  required: boolean;
  evidenceAnchor?: string | null;
  locked: boolean;
}

export interface OutputMappingRow {
  sourceField: string;
  targetField: string;
  label: string;
  visibility: FieldVisibility;
  transformKind?: string | null;
  transformLabel?: string | null;
  enumMap?: Record<string, string> | null;
  unitScale?: number | null;
  reversible: boolean;
  evidenceAnchor?: string | null;
  locked: boolean;
}

export interface ProposalCapabilityDraft {
  capabilityId: string;
  name: string;
  description?: string | null;
  actionKind: ActionKind;
  executionMode: ExecutionMode;
  escalationReasons: EscalationReasonView[];
  sideEffectClass: SideEffectClass;
  requiresPostReadOnlyConfirm: boolean;
  postReadOnlyConfirmed: boolean;
  alreadyEnrolled: boolean;
  included?: boolean;
  approvalRequired?: boolean;
  pipelineSteps: ProposalPipelineStep[];
  permissionUnion: PermissionUnionView;
  inputMappings: InputMappingRow[];
  outputMappings: OutputMappingRow[];
  prunedFieldCount: number;
  writeBlockers: string[];
  lockedFields: string[];
}

export interface SplitSuggestionView {
  suggestedModuleId: string;
  title: string;
  reason: string;
  opIds: string[];
  accepted: boolean;
}

export interface DependencyRefView {
  opId: string;
  connectorId: string;
  method: string;
  normPath: string;
  ownership: 'primary_owner' | 'shared_ref' | 'external_dep' | string;
  targetModuleId: string;
  fanInModules: number;
}

export interface ProposalToolTraceItem {
  step: number;
  toolName: string;
  argsSummary: string;
  resultSummary: string;
  durationMs: number;
  evidenceRefs: string[];
}

export interface ProposalPatchItem {
  patchId: string;
  op: string;
  path: string;
  value?: unknown;
  summary: string;
  touchesLockedField: boolean;
}

export interface EnrollmentProposalSpec {
  proposalId: string;
  mode: EnrollmentMode;
  targetModuleId?: string | null;
  moduleId: string;
  moduleTitle: string;
  moduleSlug: string;
  objectId: string;
  primaryKey: string;
  sourceKinds: string[];
  moduleScopeGlobs: string[];
  splitSuggestions: SplitSuggestionView[];
  capabilities: ProposalCapabilityDraft[];
  sharedDependencies: DependencyRefView[];
  externalDependencies: DependencyRefView[];
  objectLinks: ObjectLink[];
}

export interface EnrollmentProposalEnvelope {
  proposalId: string;
  jobId: string;
  revision: number;
  canUndo: boolean;
  cached: boolean;
  tokensUsed: number;
  toolTrace: ProposalToolTraceItem[];
  pendingPatches: ProposalPatchItem[];
  proposal: EnrollmentProposalSpec;
}

export interface StartEnrollmentProposalRequest {
  packDir: string;
  mode: EnrollmentMode;
  seedUnitIds: string[];
  targetModuleId?: string;
  prompt?: string;
  llm?: Record<string, unknown>;
}

export interface PatchEnrollmentProposalRequest {
  packDir: string;
  proposalId: string;
  action: EnrollmentPatchAction;
  prompt?: string;
  patches?: ProposalPatchItem[];
  lockField?: { capabilityId: string; fieldPath: string; locked: boolean };
  postConfirmations?: Array<{ capabilityId: string; confirmed: boolean }>;
  splitDecisions?: Array<{ suggestedModuleId: string; accepted: boolean }>;
  includeDecisions?: Array<{ capabilityId: string; included: boolean }>;
  sideEffectDecisions?: Array<{ capabilityId: string; sideEffectClass: SideEffectClass }>;
  llm?: Record<string, unknown>;
}

export interface AcceptEnrollmentProposalRequest {
  packDir: string;
  proposalId: string;
  postReadOnlyConfirmations?: Array<{ capabilityId: string; confirmed: boolean }>;
  acceptedSplitModuleIds?: string[];
}

export interface AcceptEnrollmentProposalResponse {
  moduleId: string;
  moduleYamlPath: string;
  writtenCapabilities: string[];
  writtenConnectors: string[];
  writtenObjects: string[];
  workspaceJsonUpdated: boolean;
  receiptsLockPath: string;
}

export interface EnrolledModuleCapabilityItem {
  capabilityId: string;
  name: string;
  actionKind: ActionKind;
  executionMode: ExecutionMode;
  evidenceTier: EvidenceTier;
  sideEffectClass: SideEffectClass;
  driftStatus: string;
  lockedFields: string[];
}

export interface EnrolledModuleView {
  moduleId: string;
  title: string;
  slug: string;
  objectId: string;
  statusLight: string;
  driftStatus: string;
  driftCount: number;
  sourceGlobs: string[];
  connectors: string[];
  capabilities: EnrolledModuleCapabilityItem[];
  objectLinks: ObjectLink[];
  sharedDependencies: DependencyRefView[];
  externalDependencies: DependencyRefView[];
}

export interface EnrollmentListModulesResponse {
  modules: EnrolledModuleView[];
  coldCatalogCount: number;
  unresolvedCount: number;
}

export interface StagingAuthProfile {
  env: VerifyEnv;
  actor?: string;
  role?: string;
  tenantId?: string;
  allowedTestHosts: string[];
  connectorUrls: Record<string, string>;
  connectorHeaders: Record<string, Record<string, string>>;
}

export interface CapabilityYamlDocument {
  capabilityId: string;
  yamlPath: string;
  yamlText: string;
  specHash: string;
  parsed?: Record<string, unknown>;
  lockedFields: string[];
  sideEffectClass: SideEffectClass;
  postReadOnlyConfirmed: boolean;
  escalationReasons: EscalationReasonView[];
}

export interface HydrateHotIndexResponse {
  modulesLoaded: number;
  objectsLoaded: number;
  operationsLoaded: number;
  capabilitiesLoaded: number;
  receiptsLoaded: number;
}
