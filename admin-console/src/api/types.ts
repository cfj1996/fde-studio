export type HubEnvironment = 'dev' | 'staging' | 'prod';

export type DownstreamAuthMode =
  | 'oauth_obo'
  | 'hub_signed_header'
  | 'service_account';

export type CircuitBreakerState = 'closed' | 'half_open' | 'open';

export type PermissionHealthStatus = 'healthy' | 'degraded_fail_closed';

export type AssetPolicyMode = 'r1_direct_oss' | 'r2_hub_staging';

export interface ConnectorSecretEnvelope {
  cipher: 'AES-256-GCM';
  kmsKeyAlias: string;
  keyVersion: number;
  encryptedAt: string;
  lastRotatedBy: string;
  plaintextStored: false;
}

export interface PermissionProviderConfig {
  endpoint: string;
  celExtractor: string;
  cacheTtlSeconds: number;
  failClosed: true;
  status: PermissionHealthStatus;
  lastProbeAt: string;
  lastProbeLatencyMs: number;
}

export interface ConnectorResilienceConfig {
  circuitBreakerState: CircuitBreakerState;
  failureThreshold: number;
  cooldownSeconds: number;
  bulkheadMaxConcurrent: number;
  rateLimitRps: number;
  rateLimitBurst: number;
}

export interface ConnectorDTO {
  id: string;
  name: string;
  systemDomain: string;
  env: HubEnvironment;
  baseUrl: string;
  authMode: DownstreamAuthMode;
  assetPolicy: AssetPolicyMode;
  secretEnvelope: ConnectorSecretEnvelope;
  permissionProvider: PermissionProviderConfig;
  resilience: ConnectorResilienceConfig;
  updatedAt: string;
}

export interface UpsertConnectorInput {
  id: string;
  name: string;
  systemDomain: string;
  env: HubEnvironment;
  baseUrl: string;
  authMode: DownstreamAuthMode;
  assetPolicy: AssetPolicyMode;
  permissionEndpoint: string;
  permissionCelExtractor: string;
  permissionCacheTtlSeconds: number;
  failureThreshold: number;
  cooldownSeconds: number;
  bulkheadMaxConcurrent: number;
  rateLimitRps: number;
  rateLimitBurst: number;
  secretMaterial?: string;
}

export interface KeyRotationResultDTO {
  connectorId: string;
  previousKeyVersion: number;
  newKeyVersion: number;
  rotatedAt: string;
  rotatedBy: string;
  cipher: 'AES-256-GCM';
  traceId: string;
}

export interface PermissionProbeResultDTO {
  connectorId: string;
  userId: string;
  status: 'ok' | 'denied_fail_closed';
  failClosedEnforced: true;
  bypassedCache: boolean;
  latencyMs: number;
  namespacedPermissions: string[];
  dataScopes: Record<string, string[]>;
  errorCode?: string;
  errorMessage?: string;
  probedAt: string;
}

export interface PackConnectorBinding {
  connectorId: string;
  requiredEnv: HubEnvironment;
}

export interface PendingPackReleaseDTO {
  releaseId: string;
  packId: string;
  namespace: string;
  version: string;
  surfaceVersion: string;
  submittedBy: string;
  submittedAt: string;
  changeSummary: string;
  capabilitiesCount: number;
  celGuardrailsCount: number;
  staticCheckPassed: boolean;
  connectorBindings: PackConnectorBinding[];
}

export interface EnvMismatchDetail {
  connectorId: string;
  connectorEnv: HubEnvironment;
  hubEnv: HubEnvironment;
}

export interface EnvMatchCheckResult {
  matched: boolean;
  hubEnv: HubEnvironment;
  mismatches: EnvMismatchDetail[];
  errorCode?: 'ErrEnvMismatch';
}

export interface CanaryStrategy {
  mode: 'users' | 'stores';
  targets: string[];
  percentage: number;
}

export interface InstalledPackDTO {
  packId: string;
  namespace: string;
  env: HubEnvironment;
  activeVersion: string;
  previousVersion: string | null;
  canaryVersion: string | null;
  canaryStrategy: CanaryStrategy | null;
  status: 'active' | 'canary' | 'rolled_back';
  connectorSlots: string[];
  installedAt: string;
  installedBy: string;
}

export interface PinnedWorkspaceDTO {
  workspaceId: string;
  ownerId: string;
  ownerName: string;
  packId: string;
  pinnedPackVersion: string;
  pinnedSurfaceVersion: string;
  status: 'draft' | 'pending_approval';
  updatedAt: string;
  compatibleWithActive: boolean;
}

export interface PackGovernanceSnapshotDTO {
  hubEnv: HubEnvironment;
  pendingReleases: PendingPackReleaseDTO[];
  installedPacks: InstalledPackDTO[];
  pinnedWorkspaces: PinnedWorkspaceDTO[];
}

export interface LegacyUserMappingDTO {
  id: string;
  hubUserId: string;
  displayName: string;
  connectorId: string;
  legacyEmployeeId: string;
  siteId: string;
  updatedAt: string;
}

export interface UpsertLegacyMappingInput {
  id?: string;
  hubUserId: string;
  displayName: string;
  connectorId: string;
  legacyEmployeeId: string;
  siteId: string;
}

export type PlatformAdminRole = 'platform_admin' | 'auditor' | 'operator';

export interface PlatformAdminDTO {
  userId: string;
  displayName: string;
  email: string;
  role: PlatformAdminRole;
  pe: number;
  lastActiveAt: string;
}

export interface RevocationRecordDTO {
  id: string;
  userId: string;
  previousPe: number;
  newPe: number;
  revokedBy: string;
  revokedAt: string;
  reason: string;
  effectiveWithinSeconds: 3;
  traceId: string;
}

export interface IdentityOpsSnapshotDTO {
  legacyMappings: LegacyUserMappingDTO[];
  platformAdmins: PlatformAdminDTO[];
  recentRevocations: RevocationRecordDTO[];
}

export type AuditOutcome =
  | 'committed'
  | 'blocked_cel'
  | 'denied_permission'
  | 'manual_review'
  | 'kill_switched'
  | 'unlocked'
  | 'revoked'
  | 'key_rotated'
  | 'submission_approved'
  | 'submission_rejected'
  | 'knowledge_hot_edited';

export interface AuditDiffSnapshot {
  before: Record<string, unknown>;
  after: Record<string, unknown>;
  maskedFields: string[];
  strippedHeaders: string[];
}

export interface AuditRecordDTO {
  id: string;
  timestamp: string;
  traceId: string;
  traceparent: string;
  actorId: string;
  packId: string;
  capabilityId: string;
  connectorId: string;
  actionType: string;
  outcome: AuditOutcome;
  piiMasked: true;
  summary: string;
  diffSnapshot: AuditDiffSnapshot;
}

export interface AuditQueryFilter {
  traceId?: string;
  outcome?: AuditOutcome | 'all';
  packId?: string;
}

export type ManualReviewDecision =
  | 'confirm_downstream_committed'
  | 'abort_and_unlock';

export interface ManualReviewLockDTO {
  changeId: string;
  businessObjectKey: string;
  packId: string;
  capabilityId: string;
  connectorId: string;
  actorId: string;
  traceId: string;
  lockedAt: string;
  timeoutReason: string;
  readbackResult: string;
  frozenDiff: {
    before: Record<string, unknown>;
    after: Record<string, unknown>;
  };
  status: 'locked' | 'resolved_confirmed' | 'resolved_aborted';
  resolvedBy?: string;
  resolvedAt?: string;
  resolutionNote?: string;
}

export type KillSwitchScope = 'global' | 'pack' | 'capability';
export type KillSwitchMode = 'readonly' | 'disabled';

export interface KillSwitchDTO {
  id: string;
  scope: KillSwitchScope;
  targetId: string;
  targetLabel: string;
  mode: KillSwitchMode;
  active: boolean;
  reason: string;
  activatedBy: string;
  activatedAt: string | null;
}

export interface ActivateKillSwitchInput {
  id?: string;
  scope: KillSwitchScope;
  targetId: string;
  targetLabel: string;
  mode: KillSwitchMode;
  reason: string;
}

export interface HubStatusSummaryDTO {
  hubEnv: HubEnvironment;
  hubVersion: string;
  replicaCount: number;
  connectionMode: 'live' | 'demo';
  healthyPermissionProviders: number;
  totalPermissionProviders: number;
  openCircuitBreakers: number;
  lockedManualReviews: number;
  activeKillSwitches: number;
  pendingSubmissions?: number;
}

// --- Submissions Review & Governed Rule KB (Task 7 / Spec §3.2, §8.3) ---

export type KnowledgeResolutionAction = 'keep_live' | 'overwrite';

export type SubmissionStatus = 'pending_review' | 'approved' | 'rejected';

export interface SubmissionValidationCheck {
  id: string;
  name: string;
  passed: boolean;
  detail: string;
}

export interface SubmissionSimulationScenario {
  name: string;
  capability_id: string;
  status: 'passed' | 'failed';
  note?: string;
}

export interface SubmissionSimulationSummary {
  total_cases: number;
  passed_cases: number;
  failed_cases: number;
  last_run_at: string;
  scenarios: SubmissionSimulationScenario[];
}

export interface SubmissionWidgetBundle {
  slot_id: string;
  sri_hash: string;
  gzip_kb: number;
}

export interface SubmissionPackDiff {
  previous_version: string | null;
  capabilities_added: string[];
  capabilities_modified: string[];
  capabilities_removed: string[];
  guardrails_summary: string[];
  connector_refs: string[];
  pack_refs: string[];
  widgets_bundled: SubmissionWidgetBundle[];
}

export interface SubmissionKnowledgeDocDraft {
  doc_id: string;
  title: string;
  base_revision: number;
  content_md: string;
  required_permissions: string[];
  data_scopes?: string[];
  linked_entities?: string[];
  linked_capabilities?: string[];
}

export interface KnowledgeConflictDTO {
  doc_id: string;
  title: string;
  base_revision: number;
  live_revision: number;
  submitted_content_md: string;
  live_content_md: string;
  live_updated_by: string;
  live_updated_at: string;
  default_resolution: KnowledgeResolutionAction;
}

export interface PackSubmissionDTO {
  id: string;
  pack_id: string;
  namespace: string;
  draft_version: string;
  formal_version?: string | null;
  target_env?: HubEnvironment | null;
  status: SubmissionStatus;
  submitted_by: string;
  submitted_at: string;
  change_summary: string;
  archive_sha256: string;
  archive_size_bytes: number;
  validation_checks: SubmissionValidationCheck[];
  simulation_summary: SubmissionSimulationSummary;
  pack_diff: SubmissionPackDiff;
  knowledge_docs: SubmissionKnowledgeDocDraft[];
  knowledge_conflicts: KnowledgeConflictDTO[];
  reviewed_by?: string | null;
  reviewed_at?: string | null;
  rejection_reason?: string | null;
  applied_knowledge_resolutions?: Record<string, KnowledgeResolutionAction>;
}

export interface ApproveSubmissionPayload {
  formal_version: string;
  env: HubEnvironment;
  knowledge_resolutions?: Record<string, KnowledgeResolutionAction>;
}

export type RuleDocumentSource = 'pack_import' | 'admin_hot_edit';

export interface RuleDocumentDTO {
  doc_id: string;
  title: string;
  content_md: string;
  revision: number;
  required_permissions: string[];
  data_scopes: string[];
  linked_entities: string[];
  linked_capabilities: string[];
  source: RuleDocumentSource;
  updated_by: string;
  updated_at: string;
  pack_id?: string | null;
}

export interface UpsertKnowledgeDocPayload {
  title: string;
  content_md: string;
  required_permissions: string[];
  data_scopes?: string[];
  linked_entities?: string[];
  linked_capabilities?: string[];
  change_note?: string;
}

export interface RuleDocumentRevisionDTO {
  doc_id: string;
  revision: number;
  title: string;
  content_md: string;
  required_permissions: string[];
  data_scopes: string[];
  linked_entities: string[];
  source: RuleDocumentSource;
  changed_by: string;
  changed_at: string;
  change_note: string;
}

