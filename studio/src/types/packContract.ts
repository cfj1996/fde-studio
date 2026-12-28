/**
 * Canonical 1:1 Go-aligned BusinessPack, LocalOverrides, fde-cli report,
 * Hub Control Plane, Widget Build, Git Ops, and Dev MCP TypeScript contracts.
 *
 * Mirrors:
 * - hub/internal/pack/types.go
 * - hub/internal/celengine/engine.go (DLPRule)
 * - hub/cmd/fde-cli/main.go, overrides.go, packager.go
 * - studio/src-tauri/src/{guard,widget_build,git_ops,hub_client,mcp_dev_client}.rs
 */

export const DRAFT_VERSION_SENTINEL = '0.0.0-draft';
export const MAX_FOR_EACH_ITEMS = 50;
export const MAX_FOR_EACH_CONCURRENCY = 5;
export const MAX_PAGINATE_PAGES = 10;
export const MAX_READ_ONLY_RETRIES = 3;
export const MAX_ASSET_SIZE_BYTES = 20 * 1024 * 1024;
export const MAX_WIDGET_GZIP_BYTES = 300 * 1024;

export type PackEnvTarget = 'dev' | 'staging' | 'prod';
export type ConnectorAuthMode = 'oauth_obo' | 'hub_signed_header' | 'service_account';
export type EndpointKind = 'query' | 'mutation';
export type AssetMode = 'r1_direct_oss' | 'r2_hub_staging';
export type StepOp = 'sequence' | 'parallel' | 'for_each' | 'paginate' | 'switch' | 'call';

export interface PackManifest {
  id: string;
  name?: string;
  namespace: string;
  version: string;
  description?: string;
  owner?: string;
}

export interface PermissionProviderSpec {
  endpoint_id: string;
  permissions_expr: string;
  data_scopes_expr?: string;
  cache_ttl_seconds?: number;
}

export interface CircuitBreakerConfig {
  failure_threshold?: number;
  open_timeout_seconds?: number;
  half_open_max_requests?: number;
}

export interface BulkheadConfig {
  max_concurrent?: number;
}

export interface RateLimitConfig {
  requests_per_second?: number;
  burst?: number;
}

export interface ResilienceConfig {
  circuit_breaker?: CircuitBreakerConfig;
  bulkhead?: BulkheadConfig;
  rate_limit?: RateLimitConfig;
}

export interface EndpointSpec {
  id?: string;
  method: string;
  path: string;
  kind: EndpointKind;
  idempotent?: boolean;
  timeout?: string;
  headers?: Record<string, string>;
  description?: string;
}

export interface SystemConnector {
  id?: string;
  name?: string;
  env: PackEnvTarget;
  base_url: string;
  auth_mode: ConnectorAuthMode;
  auth_config?: Record<string, string>;
  permission_provider?: PermissionProviderSpec;
  resilience?: ResilienceConfig;
  endpoints: Record<string, EndpointSpec>;
}

export interface AssetPolicy {
  id?: string;
  mode: AssetMode;
  connector_id?: string;
  presign_endpoint_id?: string;
  staging_prefix?: string;
  direct_final_bucket?: boolean;
  allowed_mimes: string[];
  max_size_bytes: number;
  max_count?: number;
  ttl_seconds?: number;
}

export interface PermissionRequirement {
  connector_id?: string;
  match?: 'ALL' | 'ANY';
  keys?: string[];
}

export interface EndpointRef {
  connector_id?: string;
  endpoint_id?: string;
  call?: string;
}

export interface AtomicActionSpec {
  id: string;
  description?: string;
  target_path?: string;
  params_schema?: Record<string, unknown>;
  update_expr?: string;
}

export interface GuardrailRule {
  id: string;
  expr: string;
  message: string;
  source_doc_ref?: string;
}

export interface DLPRule {
  id?: string;
  condition: string;
  path: string;
  action: 'mask' | 'omit';
  mask_value?: string;
}

export interface HandoffEdge {
  id?: string;
  target: string;
  title?: string;
  when_expr?: string;
  param_mapping?: Record<string, string>;
  intent_hints?: string[];
  preference_weight?: number;
}

export interface PackRef {
  pack_id: string;
  version?: string;
  semver_range?: string;
  alias?: string;
}

export interface SwitchCase {
  when: string;
  steps: StepSpec[];
}

export interface StepSpec {
  id: string;
  op: StepOp;
  connector_id?: string;
  endpoint_id?: string;
  call?: string;
  pack_ref?: string;
  export_id?: string;
  params?: Record<string, string>;
  body_expr?: string;
  steps?: StepSpec[];
  items_expr?: string;
  item_var?: string;
  max_items?: number;
  concurrency?: number;
  max_pages?: number;
  cursor_expr?: string;
  cursor_param?: string;
  items_path?: string;
  cases?: SwitchCase[];
  default?: StepSpec[];
  timeout?: string;
  retry?: number;
  on_error?: '' | 'fail' | 'fallback';
  fallback?: unknown;
}

export interface PipelineSpec {
  timeout: string;
  steps: StepSpec[];
  output?: Record<string, string>;
}

export interface Capability {
  id?: string;
  name?: string;
  description?: string;
  domain?: string;
  entities?: string[];
  required_permissions?: PermissionRequirement;
  approval_permissions?: PermissionRequirement;
  input_schema?: Record<string, unknown>;
  query_pipeline?: PipelineSpec;
  surface_id?: string;
  asset_policy?: string;
  atomic_actions?: AtomicActionSpec[];
  guardrails?: GuardrailRule[];
  handoff_edges?: HandoffEdge[];
  approval_route_expr?: string;
  save_endpoint?: EndpointRef;
  save_endpoints?: EndpointRef[];
  readback_endpoint?: EndpointRef;
  business_object_key_expr?: string;
  idempotent?: boolean;
  dlp_rules?: DLPRule[];
  workspace_ttl_seconds?: number;
  deep_link_url?: string;
}

export interface ExportedNode {
  id?: string;
  name?: string;
  description?: string;
  input_schema?: Record<string, unknown>;
  output_schema?: Record<string, unknown>;
  required_permissions?: PermissionRequirement;
  pipeline?: PipelineSpec;
  capability_id?: string;
  sample_response?: Record<string, unknown>;
}

export interface KnowledgeDocSpec {
  doc_id: string;
  title?: string;
  base_revision?: number;
  required_permissions: PermissionRequirement;
  data_scopes?: string[];
  linked_entities?: string[];
  linked_capabilities?: string[];
  anchors?: string[];
  content?: string;
  source_path?: string;
}

export interface A2UIComponentNode {
  id: string;
  type: string;
  props?: Record<string, unknown>;
  bind?: string;
  children?: A2UIComponentNode[];
}

export interface A2UISurfaceAction {
  id: string;
  label: string;
  variant?: string;
  action_type: string;
  requires_confirm?: boolean;
  confirm_title?: string;
  confirm_message?: string;
}

export interface CustomWidgetSpec {
  url: string;
  sri_hash: string;
  max_gzip_bytes?: number;
}

export interface A2UISurface {
  id?: string;
  version?: string;
  title?: string;
  catalog?: string;
  root?: A2UIComponentNode;
  actions?: A2UISurfaceAction[];
  components?: Array<Record<string, unknown>>;
  custom_widget?: CustomWidgetSpec;
}

export interface TriggerSpec {
  id: string;
  type: 'cron' | 'webhook';
  schedule?: string;
  pipeline: PipelineSpec;
  alert_condition: string;
  capability_id?: string;
  channel?: string;
  card_title_expr?: string;
  card_summary_expr?: string;
  recipients?: string[];
}

export type GlobalKBOverridePolicy = 'locked' | 'overridable';

export interface GlobalKBRef {
  doc_id: string;
  base_revision: number;
  override_policy?: GlobalKBOverridePolicy;
  linked_capabilities?: string[];
}

export interface BusinessPack {
  manifest: PackManifest;
  connector_refs?: string[];
  pack_refs?: PackRef[];
  connectors?: Record<string, SystemConnector>;
  asset_policies?: Record<string, AssetPolicy>;
  capabilities: Record<string, Capability>;
  exports?: Record<string, ExportedNode>;
  surfaces?: Record<string, A2UISurface>;
  knowledge_docs?: Record<string, KnowledgeDocSpec>;
  global_kb_refs?: GlobalKBRef[];
  triggers?: TriggerSpec[];
}

export interface LockedExport {
  pack_id?: string;
  export_id?: string;
  version?: string;
  name?: string;
  description?: string;
  input_schema?: Record<string, unknown>;
  output_schema?: Record<string, unknown>;
  required_permissions?: PermissionRequirement;
  sample_response?: Record<string, unknown>;
  dependencies?: string[];
}

export interface LockedPack {
  pack_id?: string;
  version?: string;
  dependencies?: string[];
  pack_refs?: PackRef[];
  exports?: Record<string, LockedExport>;
}

export interface PackDepsLock {
  lock_version?: number;
  generated_at?: string;
  packs?: Record<string, LockedPack>;
  exports?: Record<string, LockedExport>;
}

// --- Local Overrides (.fde-local.json) ---

export interface StepOverride {
  response_json?: unknown;
  status_code?: number;
  delay_ms?: number;
  simulate_timeout?: boolean;
}

export interface LocalOverrides {
  connector_urls?: Record<string, string>;
  connector_headers?: Record<string, Record<string, string>>;
  prod_domain_blocklist?: string[];
  pack_mounts?: Record<string, string>;
  step_overrides?: Record<string, StepOverride>;
  simulated_permissions?: string[];
  simulated_data_scopes?: Record<string, unknown>;
  simulate_approver_confirm?: boolean;
}

// --- Go fde-cli JSON Reports (1:1 match with hub/cmd/fde-cli/) ---

export interface PackValidationError {
  code: string;
  path: string;
  message: string;
}

export interface ValidateReport {
  valid: boolean;
  pack_id?: string;
  namespace?: string;
  version?: string;
  error_count: number;
  errors: PackValidationError[];
}

export interface EvalCELReport {
  ok: boolean;
  kind: 'any' | 'bool' | 'string' | string;
  result?: unknown;
  type?: string;
  error?: string;
}

export interface EnrichedStepTrace {
  step_id: string;
  op: StepOp | string;
  input?: unknown;
  output?: unknown;
  error?: string;
  duration_ms: number;
  fallback_used?: boolean;
  null_fields?: string[];
  request_url?: string;
  sanitized_headers?: Record<string, string>;
  authorization_stripped?: boolean;
  children?: EnrichedStepTrace[];
}

export interface GuardrailEvalResult {
  rule_id: string;
  expr: string;
  passed: boolean;
  message: string;
  source_doc_ref?: string;
  error?: string;
}

export interface HandoffCandidate {
  id?: string;
  target: string;
  capability_id?: string;
  pack_id?: string;
  title?: string;
  mapped_params?: Record<string, unknown>;
  intent_hints?: string[];
  preference_weight?: number;
}

export interface ManualReviewLock {
  locked: boolean;
  status: string;
  business_object_key?: string;
  retry_count: number;
  reason: string;
}

export interface RunPipelineReport {
  ok: boolean;
  error_code?: string;
  error_message?: string;
  output: Record<string, unknown>;
  steps: Record<string, unknown>;
  traces: EnrichedStepTrace[];
  trace_id?: string;
  guardrail_results: GuardrailEvalResult[];
  handoff_candidates: HandoffCandidate[];
  manual_review_lock?: ManualReviewLock;
}

export interface PackageCheck {
  name: string;
  passed: boolean;
  message?: string;
  details?: string[];
}

export interface PackageReport {
  ok: boolean;
  archive_path?: string;
  sha256?: string;
  files_count: number;
  checks: PackageCheck[];
  errors: string[];
}

// --- Studio Policy, Hub Sync, Widget Build, Git Ops, Dev MCP ---

export interface StudioPolicy {
  allow_personal_byo_key: boolean;
  hub_url?: string;
  updated_at?: string;
  signature?: string;
}

export interface EffectiveStudioPolicy {
  allow_personal_byo_key: boolean;
  enforced_offline: boolean;
  tampered: boolean;
  source: string;
  hub_url: string;
  updated_at: string;
  reason: string;
}

export interface HubCatalogSyncResult {
  connectors: unknown;
  exports: unknown;
  knowledgeDocs: unknown;
  studioPolicy: EffectiveStudioPolicy;
  lockfilePath: string;
  policyCachePath: string;
}

export interface HubSubmissionResult {
  id: string;
  pack_id: string;
  status: string;
  sha256: string;
  review_url: string;
  knowledge_conflicts: Array<Record<string, unknown>>;
  raw?: unknown;
}

export interface WidgetBuildResult {
  ok: boolean;
  slotId: string;
  bundlePath: string;
  logicalUrl: string;
  sriHash: string;
  rawBytes: number;
  gzipBytes: number;
  maxGzipBytes: number;
  forbiddenApis: string[];
  buildStdout: string;
  buildStderr: string;
  errors: string[];
}

export interface WidgetWatchStatus {
  watching: boolean;
  widgetDir: string;
  slotId: string;
  eventName: string;
  initialFingerprint: string;
}

export interface SecretFinding {
  filePath: string;
  rule: string;
  message: string;
}

export interface SecretScanReport {
  clean: boolean;
  filesScanned: number;
  excludedLocalOverride: boolean;
  findings: SecretFinding[];
}

export interface GitFileStatus {
  path: string;
  status: string;
}

export interface GitStatusDiffReport {
  isGitRepo: boolean;
  branch: string;
  files: GitFileStatus[];
  diff: string;
  clean: boolean;
}

export interface GitCommitPushResult {
  committed: boolean;
  pushed: boolean;
  commitHash: string;
  stdout: string;
  stderr: string;
  message: string;
}

export interface McpDevQueryRequest {
  transport: 'stdio' | 'http' | 'streamable_http';
  method: 'tools/list' | 'resources/list' | 'resources/read';
  params?: Record<string, unknown>;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  url?: string;
  headers?: Record<string, string>;
  timeoutMs?: number;
}

export interface McpDevQueryResponse {
  ok: boolean;
  transport: string;
  method: string;
  result: unknown;
  error?: string;
}
