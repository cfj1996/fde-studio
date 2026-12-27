export {
  DRAFT_VERSION_SENTINEL,
  MAX_FOR_EACH_ITEMS,
  MAX_FOR_EACH_CONCURRENCY,
  MAX_PAGINATE_PAGES,
  MAX_READ_ONLY_RETRIES,
  MAX_ASSET_SIZE_BYTES,
  MAX_WIDGET_GZIP_BYTES,
} from './packContract';
export type {
  PackEnvTarget,
  ConnectorAuthMode,
  EndpointKind,
  AssetMode,
  StepOp,
  PackManifest,
  PermissionProviderSpec,
  CircuitBreakerConfig,
  BulkheadConfig,
  RateLimitConfig,
  ResilienceConfig,
  EndpointSpec,
  SystemConnector as PackSystemConnector,
  AssetPolicy as PackAssetPolicy,
  PermissionRequirement,
  EndpointRef,
  AtomicActionSpec,
  GuardrailRule as PackGuardrailRule,
  DLPRule,
  HandoffEdge,
  PackRef,
  SwitchCase,
  StepSpec,
  PipelineSpec,
  Capability,
  ExportedNode,
  KnowledgeDocSpec,
  A2UIComponentNode,
  A2UISurfaceAction,
  CustomWidgetSpec,
  A2UISurface,
  TriggerSpec,
  BusinessPack as CanonicalBusinessPack,
  LockedExport,
  LockedPack,
  PackDepsLock,
  StepOverride,
  LocalOverrides,
  PackValidationError,
  ValidateReport,
  EvalCELReport,
  EnrichedStepTrace,
  GuardrailEvalResult,
  HandoffCandidate,
  ManualReviewLock,
  RunPipelineReport,
  PackageCheck,
  PackageReport,
  StudioPolicy,
  EffectiveStudioPolicy,
  HubCatalogSyncResult,
  HubSubmissionResult,
  WidgetBuildResult,
  WidgetWatchStatus,
  SecretFinding,
  SecretScanReport,
  GitFileStatus,
  GitStatusDiffReport,
  GitCommitPushResult,
  McpDevQueryRequest,
  McpDevQueryResponse,
} from './packContract';

export type EnvTarget = 'dev' | 'staging' | 'prod';
export type DownstreamAuthMode = 'oauth_obo' | 'hub_signed_header' | 'service_account';
export type AssetPolicyMode = 'r1_direct_oss' | 'r2_hub_staging';
export type PermissionMatchMode = 'ALL' | 'ANY';
export type PipelineOperator =
  | 'sequence'
  | 'parallel'
  | 'for_each'
  | 'paginate'
  | 'switch'
  | 'timeout_fallback';
export type SimulationTier = 'L0' | 'L2' | 'L3';
export type ExternalIde = 'code' | 'cursor';

export interface ConnectorEndpoint {
  id: string;
  method: 'GET' | 'POST' | 'PUT' | 'PATCH';
  path: string;
  isMutation: boolean;
  description: string;
}

export interface PermissionProviderConfig {
  endpoint: string;
  celExtractor: string;
  supportsDataScopes: boolean;
  dataScopesExtractor: string;
}

export interface SystemConnector {
  id: string;
  name: string;
  env: EnvTarget;
  baseUrl: string;
  authMode: DownstreamAuthMode;
  permissionProvider: PermissionProviderConfig;
  endpoints: ConnectorEndpoint[];
  resilience: {
    circuitBreakerThreshold: number;
    bulkheadMaxConcurrent: number;
    rateLimitRps: number;
  };
}

export interface AssetPolicy {
  id: string;
  mode: AssetPolicyMode;
  connectorId: string;
  presignEndpointId?: string;
  stagingPrefix: string;
  directFinalBucket: boolean;
  allowedMimes: string[];
  maxSizeBytes: number;
  maxCount: number;
  ttlSeconds: number;
}

export interface PipelineStep {
  id: string;
  name: string;
  operator: PipelineOperator;
  connectorId: string;
  endpointId: string;
  dependsOn: string[];
  /** Optional raw URL override; forbidden by SSRF static validator if set */
  rawUrlOverride?: string;
  maxItems?: number;
  concurrency?: number;
  maxPages?: number;
  conditionExpr?: string;
  timeoutMs?: number;
  fallbackValue?: string;
  retryReadOnly?: boolean;
  retryCount?: number;
  isMutation?: boolean;
}

export interface AtomicAction {
  id: string;
  label: string;
  targetField: string;
  semanticIdField: string;
  description: string;
}

export interface SaveEndpointBinding {
  connectorId: string;
  endpointId: string;
  readbackEndpointId?: string;
  idempotent: boolean;
  businessObjectKeyExpr: string;
}

export type ConditionOp = '==' | '!=' | '>=' | '<=' | '>' | '<' | 'contains' | 'in';

export interface VisualConditionRule {
  id: string;
  field: string;
  op: ConditionOp;
  value: string;
  valueType: 'number' | 'string' | 'boolean';
}

export interface GuardrailRule {
  id: string;
  name: string;
  severity: 'hard_block' | 'require_approval';
  combinator: '&&' | '||';
  conditions: VisualConditionRule[];
  celExpr: string;
  message: string;
}

export interface DlpRule {
  id: string;
  fieldPath: string;
  maskType: 'phone' | 'id_card' | 'cost_price' | 'token_redact';
  celCondition: string;
}

export type CoreCatalogComponentType =
  | 'SkuDataTable'
  | 'FormRenderer'
  | 'DiffViewer'
  | 'ApprovalCard'
  | 'AssetUploader'
  | 'FloorSlotBoard'
  | 'MetricKpiCard'
  | 'StatusTimeline'
  | 'ActionFooter';

export interface A2UIComponentBinding {
  id: string;
  componentType: CoreCatalogComponentType;
  label: string;
  dataPath: string;
  readOnlyInApproval: boolean;
}

export interface CustomWidgetSlotConfig {
  enabled: boolean;
  slotId: string;
  widgetName: string;
  ide: ExternalIde;
  workspacePath: string;
  maxGzipKb: number;
  cspPolicy: string;
  sriSha256: string;
  errorBoundaryFallback: 'DiffViewer' | 'JsonFallbackView';
}

export interface A2UISurfaceConfig {
  surfaceId: string;
  surfaceVersion: string;
  title: string;
  components: A2UIComponentBinding[];
  customWidgetSlot: CustomWidgetSlotConfig;
}

export interface CapabilitySpec {
  id: string;
  name: string;
  description: string;
  requiredPermissionMode: PermissionMatchMode;
  requiredPermissions: string[];
  approvalPermissions: string[];
  assetPolicyId: string;
  pipeline: PipelineStep[];
  atomicActions: AtomicAction[];
  saveEndpoint: SaveEndpointBinding;
  surface: A2UISurfaceConfig;
  guardrails: GuardrailRule[];
  approvalRouteExpr: string;
  dlpRules: DlpRule[];
}

export interface BusinessPack {
  manifest: {
    packId: string;
    namespace: string;
    version: string;
    displayName: string;
    description: string;
  };
  connectors: SystemConnector[];
  selectedConnectorIds: string[];
  assetPolicies: AssetPolicy[];
  capability: CapabilitySpec;
}

export interface ValidationIssue {
  code: string;
  severity: 'error' | 'warning';
  field: string;
  message: string;
}

export interface ValidationResult {
  valid: boolean;
  engine: 'tauri-fde-cli' | 'local-fallback';
  issues: ValidationIssue[];
}

export interface CelEvalResult {
  ok: boolean;
  engine: 'tauri-fde-cli' | 'local-fallback';
  expr: string;
  value: unknown;
  type: string;
  error?: string;
}

export interface StepTrace {
  stepId: string;
  stepName: string;
  operator: PipelineOperator;
  connectorId: string;
  endpointId: string;
  durationMs: number;
  status: 'ok' | 'fallback' | 'skipped' | 'blocked';
  input: Record<string, unknown>;
  output: Record<string, unknown>;
  nullFields: string[];
  fallbackUsed: boolean;
  celTrace?: {
    expr: string;
    result: unknown;
    matched: boolean;
  };
}

export interface GuardrailEvalTrace {
  id: string;
  name: string;
  severity: 'hard_block' | 'require_approval';
  celExpr: string;
  passed: boolean;
  message: string;
}

export interface PipelineRunResult {
  ok: boolean;
  engine: 'tauri-fde-cli' | 'local-fallback';
  errorCode?: string;
  errorMessage?: string;
  capabilityId: string;
  mode: 'query' | 'mutation';
  env: EnvTarget;
  tier: SimulationTier;
  totalDurationMs: number;
  steps: StepTrace[];
  finalDataModel: Record<string, unknown>;
  guardrailResults: GuardrailEvalTrace[];
}

export interface ReviewSubmissionBundle {
  packId: string;
  namespace: string;
  version: string;
  targetEnv: EnvTarget;
  submittedAt: string;
  validationPassed: boolean;
  filesCount: number;
  adminConsoleEndpoint: string;
  containsProdSecrets: false;
  checksumSha256: string;
}
