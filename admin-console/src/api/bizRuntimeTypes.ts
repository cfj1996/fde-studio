export type RiskLevel = 'high' | 'medium' | 'low';

export interface BizRuntimeErrorEnvelope {
  error?: {
    code?: string;
    message?: string;
    from_version?: string;
    to_version?: string;
    breaking_changes?: DiffChange[];
    highest_risk?: RiskLevel | string;
    high_risk_count?: number;
    diff_summary?: DiffReport;
  };
  code?: string;
  message?: string;
}

export type PackVersionStatus = 'uploaded' | 'revoked';

export interface PackVersionSummary {
  tenant_id?: string;
  pack_id: string;
  version: string;
  bundle_sha256: string;
  security_epoch: number;
  release_notes?: string;
  prerelease?: boolean;
  status?: PackVersionStatus | string;
  revoked_at?: string;
  revoked_by?: string;
  revoked_reason?: string;
  uploaded_by: string;
  uploaded_at: string;
}

export interface UploadPackResponse extends PackVersionSummary {
  release_request_id?: string;
  approval_status?: ReleaseRequestStatus | string;
  risk_level?: RiskLevel | string;
  staging_verified?: boolean;
}

export interface TenantPackSlot {
  pack_id: string;
  prod_version: string;
  prev_prod_version: string;
  candidate_version: string;
  candidate_testers: string[];
  updated_by: string;
  updated_at: string;
}

export interface BizPackSlotItem extends TenantPackSlot {
  versions: PackVersionSummary[];
}

export interface DiffChange {
  kind: string;
  id: string;
  action: 'added' | 'modified' | 'removed';
  breaking: boolean;
  risk_level?: RiskLevel;
  reason: string;
}

export interface DiffReport {
  changes: DiffChange[];
  breaking_count: number;
  high_risk_count: number;
  highest_risk?: RiskLevel | string;
}

export interface PackDiffResponse {
  pack_id: string;
  from_version: string;
  to_version: string;
  changes: DiffChange[];
  highest_risk?: RiskLevel | string;
  high_risk_count?: number;
  breaking_count?: number;
}

export interface AssignCandidateInput {
  version: string;
  testers: string[];
}

export interface SlotMutationResponse {
  slot: TenantPackSlot;
}

export interface ProdEnvConfigView {
  pack_id: string;
  base_url: string;
  allowed_hosts: string[];
  oauth_discovery_url: string;
  oauth_client_id: string;
  has_client_secret: boolean;
  permission_keys_path: string;
  context_defaults: Record<string, string>;
  allow_private_net: boolean;
  updated_by: string;
  updated_at: string;
}

export interface UpsertProdEnvInput {
  base_url: string;
  allowed_hosts: string[];
  oauth_discovery_url: string;
  oauth_client_id: string;
  oauth_client_secret?: string;
  permission_keys_path: string;
  context_defaults?: Record<string, string>;
  allow_private_net?: boolean;
}

export type ConformanceCheckStatus = 'passed' | 'failed' | 'skipped';

export interface ConformanceCheckItem {
  id: string;
  title: string;
  status: ConformanceCheckStatus;
  duration: number;
  detail: string;
}

export interface ConformanceReport {
  passed: boolean;
  checks: ConformanceCheckItem[];
}

export interface RunConformanceInput {
  test_username?: string;
  redirect_uri?: string;
}

export type KillSwitchMode = 'readonly' | 'disabled';
export type KillSwitchSource = 'manual' | 'drift_auto';

export interface KillSwitchRule {
  pack_id: string;
  op_id: string;
  mode: KillSwitchMode;
  source: KillSwitchSource;
  reason: string;
  updated_by: string;
  updated_at: string;
}

export interface UpsertKillSwitchInput {
  pack_id: string;
  op_id?: string;
  mode: KillSwitchMode;
  reason: string;
}

export type BizAuditEventKind = 'WRITE_INTENT' | 'WRITE_RESULT' | 'READBACK';

export interface BizAuditRecord {
  audit_id: string;
  kind: BizAuditEventKind;
  created_at: string;
  timestamp?: string;
  tenant_id?: string;
  fde_user_id: string;
  upstream_user_id: string;
  session_id?: string;
  pack_id: string;
  pack_version: string;
  pack_digest?: string;
  policy_epoch?: number;
  draft_id?: string;
  confirm_token_id: string;
  op_id: string;
  step_id?: string;
  idempotency_key?: string;
  sanitized_input?: Record<string, unknown>;
  status: string;
  readback_verified?: boolean | null;
  error_message?: string;
}

export interface BizAuditQuery {
  pack_id?: string;
  fde_user_id?: string;
  op_id?: string;
  kind?: BizAuditEventKind | '';
  limit?: number;
  offset?: number;
}

export interface BizAuditListResponse {
  items: BizAuditRecord[];
  total: number;
}

export type PackEnvClass = 'test' | 'sandbox' | 'staging' | 'prod';
export type PackEnvAuthMode = 'oauth2_1' | 'tenant_secret' | 'custom_header' | 'none';

export interface PackEnvConfigView {
  pack_id: string;
  env_id: string;
  env_class: PackEnvClass;
  base_url: string;
  allowed_hosts: string[];
  auth_mode: PackEnvAuthMode;
  oauth_discovery_url: string;
  oauth_client_id: string;
  has_client_secret: boolean;
  auth_header_name: string;
  auth_prefix: string;
  has_tenant_secret: boolean;
  permission_keys_path: string;
  context_defaults: Record<string, string>;
  updated_by: string;
  updated_at: string;
}

export interface SavePackEnvInput {
  env_class?: PackEnvClass;
  base_url: string;
  allowed_hosts: string[];
  auth_mode: PackEnvAuthMode;
  oauth_discovery_url?: string;
  oauth_client_id?: string;
  oauth_client_secret?: string;
  auth_header_name?: string;
  auth_prefix?: string;
  tenant_secret?: string;
  permission_keys_path?: string;
  context_defaults?: Record<string, string>;
}

export interface PackEnvRelease {
  pack_id: string;
  env_id: string;
  env_class: PackEnvClass;
  active_version: string;
  prev_version: string;
  candidate_version: string;
  candidate_testers: string[];
  release_notes: string;
  breaking_acknowledged: boolean;
  updated_by: string;
  updated_at: string;
}

export interface PackEnvOverview {
  env_id: string;
  env_class: PackEnvClass;
  config: PackEnvConfigView;
  release: PackEnvRelease;
}

export interface DeployEnvInput {
  version: string;
  env_class?: PackEnvClass;
  candidate_only?: boolean;
  candidate_testers?: string[];
  release_notes?: string;
  confirm_breaking?: boolean;
}

export type ReleaseRequestStatus =
  | 'pending_review'
  | 'approved'
  | 'rejected'
  | 'active'
  | 'superseded'
  | 'cancelled';

export interface ReleaseRequestItem {
  id: string;
  tenant_id: string;
  pack_id: string;
  version: string;
  env_id: string;
  bundle_sha256: string;
  status: ReleaseRequestStatus;
  candidate_only: boolean;
  candidate_testers: string[];
  release_notes: string;
  risk_level: RiskLevel | string;
  diff_summary: DiffReport;
  staging_verified: boolean;
  emergency_override: boolean;
  override_reason?: string;
  requested_by: string;
  requested_at: string;
  reviewed_by?: string;
  reviewed_at?: string;
  decision_note?: string;
}

export type ReleaseAuditAction =
  | 'upload'
  | 'submit_review'
  | 'approve'
  | 'reject'
  | 'deploy'
  | 'rollback'
  | 'revoke';

export interface ReleaseAuditEvent {
  event_id: string;
  tenant_id: string;
  pack_id: string;
  version?: string;
  env_id?: string;
  request_id?: string;
  action: ReleaseAuditAction | string;
  actor: string;
  bundle_sha256?: string;
  risk_level?: RiskLevel | string;
  detail?: Record<string, unknown>;
  created_at: string;
}

export interface ListReleaseRequestsParams {
  status?: string;
  pack_id?: string;
  env_id?: string;
}

export interface SubmitReleaseRequestInput {
  pack_id: string;
  version: string;
  env_id?: string;
  candidate_only?: boolean;
  candidate_testers?: string[];
  release_notes?: string;
}

export interface ApproveReleaseInput {
  decision_note?: string;
  release_notes?: string;
  confirm_high_risk?: boolean;
  confirm_breaking?: boolean;
  emergency_override?: boolean;
  override_reason?: string;
  candidate_only?: boolean;
  candidate_testers?: string[];
}

export interface RejectReleaseInput {
  decision_note: string;
}

export interface RevokeVersionInput {
  reason: string;
}

export interface RollbackEnvInput {
  target_version?: string;
}

export interface BizRuntimeClientOptions {
  baseUrl?: string;
  accessToken?: string | null;
  mode?: 'live' | 'demo';
  fetchImpl?: typeof fetch;
}

export * from './bizRuntimeCapabilityTypes';

