/**
 * Canonical TypeScript contracts for Spec Kit 006:
 * Object-Centric 4-Layer IR (BusinessObject / OperationIR / CapabilityIR / RuntimeEvidence / DepHypergraph)
 * and Tauri IPC payloads defined in `specs/006-evidence-driven-ir-compiler/contracts/tauri-ipc.md`.
 */

export type EvidenceTier = 'source_confirmed' | 'runtime_validated' | 'stale' | 'blocked';
export type OperationEncoding = 'json' | 'form' | 'multipart' | 'query' | 'mcp';
export type OperationRole = 'query' | 'stage' | 'save' | 'readback' | 'gate';
export type ExecutionMode = 'declarative' | 'managed_mcp' | 'wasm_extension';
export type ActionKind = 'query' | 'mutation';
export type Cardinality = 'one_to_one' | 'one_to_many' | 'many_to_one';
export type VerifyEnv = 'dev' | 'staging';

export interface ObjectLink {
  name: string;
  targetObject: string;
  joinKey: string;
  cardinality: Cardinality;
}

export interface BusinessObjectSpec {
  objectId: string;
  systemId: string;
  title: string;
  primaryKey: string;
  stateField?: string;
  states: string[];
  defaultReadbackOp?: string;
  links: ObjectLink[];
  specHash?: string;
}

export interface BusinessObjectSummary extends BusinessObjectSpec {
  capabilityCount: number;
  validatedCount: number;
  staleCount: number;
  updatedAt: string;
}

export interface SourceRef {
  kind: 'har' | 'curl' | 'openapi' | 'code_symbol' | 'mcp';
  locator: string;
  anchor?: string;
}

export interface OperationIRView {
  opId: string;
  connectorId: string;
  method: string;
  normPath: string;
  encoding: OperationEncoding;
  mutation: boolean;
  successCodes: string[];
  requestSchema: Record<string, unknown>;
  responseSchema: Record<string, unknown>;
  contractHash: string;
  evidenceTier: EvidenceTier;
  upstreamStale: boolean;
  sourceRefs: SourceRef[];
  updatedAt: string;
}

export interface CapabilityOperationDep {
  opId: string;
  role: OperationRole;
}

export interface ApprovalHighlightSpec {
  label: string;
  valueExpr: string;
  emphasis: 'neutral' | 'warning' | 'danger';
}

export interface ApprovalEditableFieldSpec {
  id: string;
  label: string;
  type: 'string' | 'number' | 'boolean' | 'select';
  min?: number;
  max?: number;
  options?: string[];
}

export interface ApprovalReviewSpec {
  mode: 'confirm' | 'manual';
  highlights: ApprovalHighlightSpec[];
  editableFields: ApprovalEditableFieldSpec[];
}

export interface ReadbackSpec {
  opId: string;
  matchFields: string[];
  timeoutMs: number;
}

export interface DelegateSpec {
  connectorId: string;
  remoteTool: string;
  prepareTool?: string;
  applyTool?: string;
  readbackTool?: string;
}

export interface RuntimeReceiptView {
  receiptId: string;
  opId: string;
  capabilityId: string;
  env: VerifyEnv;
  boundContractHash: string;
  boundSpecHash: string;
  traceDigest: string;
  readbackMatched: boolean;
  matchedFields: string[];
  scrubbedSummary: Record<string, unknown>;
  validatedAt: string;
  actor?: string;
  role?: string;
  tenantId?: string;
  attestationOrigin?: string;
}

export interface ImportTrafficRequest {
  packDir: string;
  connectorId: string;
  format: 'har' | 'curl';
  rawContent: string;
  sourceName: string;
}

export interface ImportTrafficResponse {
  sourceId: string;
  importedCount: number;
  mergedCount: number;
  skippedStaticAssets: number;
  scrubbedHeadersDropped: number;
  operations: OperationIRView[];
}

export interface ListOperationsRequest {
  packDir: string;
  connectorId?: string;
  evidenceTier?: EvidenceTier;
  query?: string;
  unassignedOnly?: boolean;
  offset?: number;
  limit?: number;
}

export interface ListOperationsResponse {
  items: OperationIRView[];
  total: number;
}

export interface AssembleCapabilityRequest {
  packDir: string;
  objectId: string;
  intent: string;
  seedOpIds: string[];
  codeEvidenceSource?: 'auto' | 'external_mcp' | 'local_graph';
  llm: {
    mode: string;
    hubUrl?: string;
    accessToken?: string;
    ollamaUrl?: string;
    ollamaModel?: string;
    thinkingLevel?: string;
  };
}

export interface AssembleCapabilityResponse {
  capabilityId: string;
  yamlPath: string;
  specHash: string;
  toolTurnsUsed: number;
  tokensUsed: number;
  evidenceRefs: string[];
  validationPassed: boolean;
  warnings: string[];
}

export interface LiveVerifyCapabilityRequest {
  packDir: string;
  capabilityId: string;
  env: VerifyEnv;
  allowedTestHosts: string[];
  inputJson: string;
  confirmWrite: boolean;
  postReadOnlyConfirmed?: boolean;
  useStagingProfile?: boolean;
  overrideFile?: string;
}

export interface LiveVerifyMappedRow {
  field: string;
  label: string;
  rawValue: unknown;
  mappedValue: unknown;
  visibility: 'show' | 'mask' | 'hide_from_ai' | string;
  transformApplied?: string | null;
}

export interface LiveVerifyReceiptScope {
  actor: string;
  role: string;
  tenantId: string;
  env: VerifyEnv;
  attestationOrigin: string;
}

export interface LiveVerifyCapabilityResponse {
  promoted: boolean;
  evidenceTier: EvidenceTier;
  receipt?: RuntimeReceiptView;
  blockingReason?: string | null;
  mappedRows?: LiveVerifyMappedRow[];
  receiptScope?: LiveVerifyReceiptScope | null;
}

export interface IncrementalInvalidationRequest {
  packDir: string;
  sourceId: string;
  changedFiles?: string[];
}

export interface IncrementalDriftItem {
  driftKind: string;
  opId?: string | null;
  capabilityId?: string | null;
  moduleId?: string | null;
  filePath?: string | null;
  fieldPath?: string | null;
  summary: string;
}

export interface IncrementalInvalidationResponse {
  earlyCutoffFiles: number;
  invalidatedOps: string[];
  staleCapabilities: string[];
  proposalsCreated: number;
  changedFiles?: string[];
  driftItems?: IncrementalDriftItem[];
}

export interface SevenGateCheckItem {
  id: string;
  passed: boolean;
  message?: string;
  details: string[];
}

export interface PreflightSevenGatesResponse {
  ok: boolean;
  checks: SevenGateCheckItem[];
}
