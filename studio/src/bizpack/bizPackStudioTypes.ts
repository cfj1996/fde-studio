/**
 * BizPack v0.2 Studio Workbench frontend types.
 * Aligned with Go studioserver (/studio/v2/*) and Rust bizpack_studio commands.
 */

export type ScopeStatus = 'in_scope' | 'out_of_scope';
export type EvidenceSourceType = 'code' | 'doc' | 'api' | 'manual';
export type EvidenceDriftStatus = 'ok' | 'shifted' | 'drifted' | 'missing';
export type ConflictDecision = 'code' | 'doc' | 'custom';
export type ImportSourceFormat = 'manual' | 'openapi' | 'har' | 'curl';
export type ProjectEnvKind = 'local' | 'test' | 'staging' | 'prod';

export interface AuthBindingDraft {
  source: 'user_oauth' | 'tenant_secret';
  key?: string;
  in: 'header' | 'query' | 'body';
  name: string;
  prefix?: string;
}

export interface ProjectEnvironmentProfile {
  id: string;
  name: string;
  kind: ProjectEnvKind;
  baseUrl: string;
  hubUrl?: string;
  authBinding?: AuthBindingDraft;
  contextDefaults: Record<string, string>;
  hasToken: boolean;
  updatedAt?: string;
}

export interface CreateProjectLocalEnvInput {
  name?: string;
  baseUrl: string;
  token?: string;
}

export interface BizPackProjectSummary {
  id: string; name: string; packDir: string; version: string; currentProdVersion: string;
  inScopeCount: number; totalScopeCount: number; unresolvedConflicts: number; driftedCount: number; updatedAt: string;
}

export interface BizPackManifest {
  apiVersion: string; id: string; title: string; version: string; securityEpoch: number;
}

export interface ScopeItem {
  id: string; menu: string; path?: string; status: ScopeStatus;
  phase?: number; fallbackNote?: string; legacyPagePath?: string; objectIds?: string[];
}

export interface BizFieldDraft {
  name: string; title: string; type: string; wire?: string; codec?: string; ref?: string;
  enumValues?: string[]; sensitivity?: 'normal' | 'confidential'; opaqueToLlm?: boolean; required?: boolean;
}

export interface BizRelationDraft {
  name: string; to: string; cardinality: 'one' | 'many';
  loadRequest?: string; outOfScope?: boolean; fallbackHint?: string; legacyPagePath?: string;
}

export interface BizRuleDraft {
  id: string; expr: string; message: string; evidence: string[]; confirmedBy?: string;
}

export interface BizRequestDraft {
  id: string; effect: 'read' | 'write'; method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  path: string; contentType?: string; evidence: string[];
}

export interface BizOperationDraft {
  id: string; object: string; role: 'create' | 'update' | 'delete' | 'action' | 'query';
  aspect: string; title: string; whenToUse: string; permissionKeys: string[];
  confirm: 'required' | 'none'; commitMode: 'direct' | 'read_modify_write';
  commitCall: string; mergeGroup?: string; rules: BizRuleDraft[]; evidence: string[];
}

export interface BizA2uiPreviewSpec {
  id: string; forOperation: string; preferredSurface: 'side_panel' | 'modal' | 'inline';
  widget: string; rowLabelField: string; columns: string[]; batchFill: string[];
  disabledRule?: string; disabledReason?: string; mobileCompact?: string;
  sampleRows: Array<{ id: string; label: string; status: string; values: Record<string, string> }>;
}

export interface BizObjectValidation {
  structureOk: boolean; evidenceOk: boolean; testedOk: boolean; issues: string[];
}

export interface BizObjectDraft {
  id: string; scopeRef: string; title: string; identityKey: string; identityDisplay: string;
  summaryFields: string[]; mappingId: string; fields: BizFieldDraft[]; relations: BizRelationDraft[];
  evidence: string[]; a2uiPreview?: BizA2uiPreviewSpec; validation: BizObjectValidation;
}

export interface EvidenceItem {
  id: string; sourceType: EvidenceSourceType; material: string; file: string;
  symbol: string; lines: string; contentHash: string; status: EvidenceDriftStatus;
}

export interface ConflictRecord {
  id: string; subject: string;
  codeSays: { text: string; evidence: string };
  docSays: { text: string; evidence: string };
  status: 'open' | 'resolved';
  resolution?: { adopted: ConflictDecision; resolvedBy: string; resolvedAt: string; note: string };
}

export interface LocalEnvView {
  baseUrl: string; contextDefaults: Record<string, string>; hasToken: boolean; updatedAt?: string;
}

export interface ReferenceMaterial {
  id: string; kind: 'folder' | 'doc' | 'mcp' | 'openapi'; label: string; locator: string; attached: boolean;
}

export interface DiffProposal {
  id: string; targetKind: 'object' | 'field' | 'operation' | 'rule' | 'scope'; targetId: string;
  title: string; summary: string; beforeSnippet: string; afterSnippet: string;
  mentions: string[]; status: 'pending' | 'accepted' | 'rejected';
  rulePatch?: { operationId: string; rule: BizRuleDraft };
  fieldPatch?: { objectId: string; field: BizFieldDraft };
}

export interface AssistantMessage {
  id: string; role: 'user' | 'assistant'; content: string; mentions?: string[]; createdAt: string;
}

export interface McpServerConfig {
  id: string;
  name: string;
  transport: 'http' | 'stdio';
  endpoint: string;
  purpose?: string;
  enabled: boolean;
}

export interface BizUISectionDraft {
  id: string;
  forOperation: string;
  extends?: string;
  title: string;
  preferredSurface: string;
  overrides: Record<string, unknown>;
}

export interface BizUIViewDraft {
  id: string;
  forOperation: string;
  title: string;
  preferredSurface: string;
  blocks: Array<Record<string, unknown>>;
}

export type StudioAiActionKind =
  | 'upsert_environment'
  | 'set_env_vars'
  | 'attach_material'
  | 'upsert_mcp_server'
  | 'update_scope'
  | 'create_object'
  | 'propose_rule'
  | 'upsert_ui_section'
  | 'upsert_ui_view'
  | 'propose_flowlang_diff'
  | 'open_import'
  | 'run_validation';

export interface StudioAiActionCard {
  id: string;
  kind: StudioAiActionKind;
  title: string;
  summary: string;
  payload: Record<string, unknown>;
  status: 'pending' | 'applied' | 'rejected';
  resultMessage?: string;
}

export interface StudioAiChatEntry {
  id: string;
  role: 'user' | 'assistant';
  content: string;
  mode?: 'gateway' | 'local-intent';
  actions?: StudioAiActionCard[];
  createdAt: string;
}

export interface BizPackWorkspaceSnapshot {
  packDir: string; manifest: BizPackManifest; scopes: ScopeItem[]; objects: BizObjectDraft[];
  requests: BizRequestDraft[]; operations: BizOperationDraft[]; conflicts: ConflictRecord[];
  evidence: EvidenceItem[]; localEnv: LocalEnvView; environments?: ProjectEnvironmentProfile[];
  activeEnvId?: string; materials: ReferenceMaterial[]; proposals: DiffProposal[];
  uiSections?: BizUISectionDraft[];
  uiViews?: BizUIViewDraft[];
}

export interface ImportDraftBundle {
  sourceFormat: ImportSourceFormat; requests: BizRequestDraft[]; operations: BizOperationDraft[];
  strippedHeaders: string[]; warnings: string[];
}

export interface ValidateResponse {
  valid: boolean; publishable: boolean; pack_id: string; version: string;
  issues: Array<{ code: string; severity: 'error' | 'warning'; path: string; message: string }>;
  unresolved_conflicts: number;
}

export interface RescanReport {
  scanned_at: string; total_evidence: number; drifted_count: number; shifted_count: number;
  entries: Array<{ evidence_id: string; file: string; symbol: string; status: EvidenceDriftStatus; expected_hash: string; actual_hash: string }>;
  affected_objects: string[]; affected_operations: string[];
}

export interface TestRunResponse {
  passed: boolean;
  offline_results: Array<{ name: string; passed: boolean; error?: string }>;
  online_results: Array<{ name: string; kind: string; passed: boolean; error?: string; warning?: string }>;
}

export interface OAuthConformanceReport {
  passed: boolean;
  checks: Array<{ id: string; title: string; status: 'passed' | 'failed' | 'skipped'; duration: number; detail: string }>;
}

export interface PackBuildResponse {
  pack_id: string; version: string; filename: string; bundle_sha256: string;
  archive_base64: string; size_bytes: number;
  diff: Array<{ kind: string; id: string; action: 'added' | 'modified' | 'removed'; breaking: boolean; reason: string }>;
}

export type HubApprovalStatus =
  | 'pending_review'
  | 'approved'
  | 'rejected'
  | 'active'
  | 'superseded'
  | 'cancelled'
  | string;

export interface HubUploadResult {
  uploaded: boolean;
  packId: string;
  version: string;
  hubUrl: string;
  message: string;
  releaseRequestId?: string;
  approvalStatus?: HubApprovalStatus;
  riskLevel?: string;
  stagingVerified?: boolean;
  decisionNote?: string;
}

export interface HubReleaseRequest {
  id: string;
  tenant_id?: string;
  pack_id: string;
  version: string;
  env_id: string;
  bundle_sha256?: string;
  status: HubApprovalStatus;
  risk_level?: string;
  staging_verified?: boolean;
  release_notes?: string;
  requested_by?: string;
  requested_at?: string;
  reviewed_by?: string;
  reviewed_at?: string;
  decision_note?: string;
}

export interface SimTraceStep {
  stage: string; status: 'ok' | 'warn' | 'blocked' | 'error'; summary: string; detail?: Record<string, unknown>;
}

export interface SimulateTurnRequest {
  pack_dir: string; session_id?: string; message: string; base_url?: string;
  permission_keys?: string[]; context_params?: Record<string, string>;
  draft_patch?: {
    section_aspect?: string;
    values?: Record<string, unknown>;
    patches?: import('@fde/a2ui-kit').DraftRowPatch[];
  };
  finish_draft?: boolean; confirm_token?: string;
}

export interface SimulateTurnResponse {
  session_id: string; reply: string;
  a2ui_form?: { draft_id?: string; preferred_surface?: string; title: string; sections: Array<{ aspect: string; title: string; fields: string[] }> };
  raw_a2ui_form?: import('@fde/a2ui-kit').A2UIForm;
  a2ui_view?: import('@fde/a2ui-kit').A2UIView;
  confirm?: { confirm_token: string; title: string; diffs: Array<{ field: string; before: string; after: string }> };
  execution_report?: { status: 'succeeded' | 'failed'; http_calls: string[]; readback_ok: boolean };
  trace: SimTraceStep[];
}

export interface SimulateValueSetRequest {
  pack_dir: string;
  session_id?: string;
  base_url?: string;
  context_params?: Record<string, string>;
  value_set_id: string;
  q?: string;
  parent_id?: string;
  cursor?: string;
  limit?: number;
  ids?: string[];
  deps?: Record<string, string>;
}

export interface SimulateUploadRequest {
  pack_dir: string;
  session_id?: string;
  base_url?: string;
  context_params?: Record<string, string>;
  channel_id: string;
  filename?: string;
}

export interface BizPackStudioClient {
  listProjects(): Promise<BizPackProjectSummary[]>;
  createProject(name: string, packDir: string, localEnv?: CreateProjectLocalEnvInput): Promise<BizPackProjectSummary>;
  deleteProject(packDir: string): Promise<void>;
  loadWorkspace(packDir: string): Promise<BizPackWorkspaceSnapshot>;
  saveScope(packDir: string, scopes: ScopeItem[]): Promise<ScopeItem[]>;
  saveObject(packDir: string, object: BizObjectDraft): Promise<BizObjectDraft>;
  saveOperation(packDir: string, operation: BizOperationDraft): Promise<BizOperationDraft>;
  saveUISection?(packDir: string, section: BizUISectionDraft): Promise<BizUISectionDraft>;
  saveUIView?(packDir: string, view: BizUIViewDraft): Promise<BizUIViewDraft>;
  resolveConflict(packDir: string, conflictId: string, decision: ConflictDecision, resolvedBy: string, note: string): Promise<ConflictRecord>;
  setLocalEnv(packDir: string, baseUrl: string, contextDefaults: Record<string, string>, tokenOpt?: string): Promise<LocalEnvView>;
  saveEnvironments(packDir: string, environments: ProjectEnvironmentProfile[], activeEnvId?: string): Promise<ProjectEnvironmentProfile[]>;
  uploadToHub(
    hubUrl: string,
    authToken: string,
    archiveBase64: string,
    targetEnv?: ProjectEnvironmentProfile,
    opts?: { autoDeploy?: boolean; releaseNotes?: string },
  ): Promise<HubUploadResult>;
  listReleaseRequests?(
    hubUrl: string,
    authToken: string,
    packId: string,
    envId?: string,
  ): Promise<HubReleaseRequest[]>;
  importRoutes(content: string, format: string): Promise<ScopeItem[]>;
  importOpenApi(content: string): Promise<ImportDraftBundle>;
  importHarOrCurl(content: string): Promise<ImportDraftBundle>;
  validatePack(packDir: string): Promise<ValidateResponse>;
  rescanEvidence(packDir: string, sourceRoot?: string): Promise<RescanReport>;
  runTests(packDir: string, runOnline?: boolean): Promise<TestRunResponse>;
  runOAuthConformance(discoveryUrl: string, baseUrl: string, clientId: string): Promise<OAuthConformanceReport>;
  buildPack(packDir: string, previousPackDir?: string): Promise<PackBuildResponse>;
  simulateTurn(req: SimulateTurnRequest): Promise<SimulateTurnResponse>;
  simulateValueSet?(req: SimulateValueSetRequest): Promise<import('@fde/a2ui-kit').ValueSetQueryResult>;
  simulateUpload?(req: SimulateUploadRequest, file: File): Promise<import('@fde/a2ui-kit').UploadMediaResult>;
}
