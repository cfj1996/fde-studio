/**
 * FlowLang v1 Studio IDE TypeScript contracts.
 * Aligned with flowlang/go/plan.go, protocol.go, protocol_ide.go, protocol_dryrun.go,
 * hub/pkg/studioserver/flowlang_handler.go, and Tauri bizpack_studio/flowlang_files.rs.
 */

export interface FlowLangSpan {
  file: string;
  line: number;
  col: number;
}

export interface FlowLangDiagnostic {
  code: string;
  severity: 'error' | 'warning';
  message: string;
  help?: string;
  span?: FlowLangSpan;
}

export interface FlowLangPlanInput {
  name: string;
  type: string;
  required: boolean;
  has_default?: boolean;
  doc?: string;
}

export interface FlowLangPlanCall {
  node_id: string;
  kind: 'fetch' | 'commit' | string;
  endpoint_id: string;
  protocol: string;
  effect: 'read' | 'write' | 'destructive' | string;
  worst_case_calls: number;
  concurrency: number;
  degradable?: boolean;
  doc?: string;
}

export interface FlowLangTaintTrace {
  field_path: string;
  sensitivity?: string;
  disposition: 'omitted' | 'masked' | 'exposed' | string;
}

export interface FlowLangDependencySummary {
  endpoints: string[];
  features: string[];
  sensitive_fields?: string[];
}

/** Legacy stage shape preserved solely for graceful normalization. */
export interface LegacyFlowLangStagePlan {
  stage: number;
  fetches: string[];
}

export interface FlowLangExecutionPlan {
  flow_name: string;
  title?: string;
  doc?: string;
  inputs?: FlowLangPlanInput[];
  output_type?: string;
  stages: FlowLangPlanCall[][];
  worst_case_read_calls: number;
  worst_case_write_calls: number;
  has_commit: boolean;
  sensitive_lineage?: FlowLangTaintTrace[];
  dynamic_warnings?: FlowLangDiagnostic[];
  dependencies?: FlowLangDependencySummary;
  taint_warnings?: string[];
  ir_digest?: string;
}

export type FlowLangClientMode = 'live' | 'offline_fallback';

export interface FlowLangCompileResponse {
  ok: boolean;
  mode: FlowLangClientMode;
  digest?: string;
  plan?: FlowLangExecutionPlan;
  diagnostics: FlowLangDiagnostic[];
  error?: string;
}

export interface FlowLangEvalResponse {
  ok: boolean;
  mode: FlowLangClientMode;
  value?: unknown;
  outputType?: string;
  diagnostics: FlowLangDiagnostic[];
  error?: string;
}

export type FlowLangFileKind = 'api' | 'fn' | 'flow';

export const MAX_FLOWLANG_DEPTH = 4;

export interface FlowLangModuleRoots {
  api?: string;
  fn?: string;
  flow?: string;
}

export interface FlowLangVendorExportSpec {
  from: string;
  symbols?: string[];
  effect?: string;
  deprecated?: string;
}

export interface FlowLangVendorPackageConfig {
  vendor_dir: string;
  exports: Record<string, FlowLangVendorExportSpec>;
}

export interface CapabilityStubFieldSpec {
  type: string;
  required?: boolean;
  sensitivity?: '' | 'pii' | 'confidential' | 'opaque' | string;
  fields?: Record<string, CapabilityStubFieldSpec>;
  elem?: CapabilityStubFieldSpec;
}

export interface CapabilityExportStub {
  effect: 'read' | string;
  inputs?: Record<string, CapabilityStubFieldSpec>;
  output?: Record<string, CapabilityStubFieldSpec>;
  output_type?: string;
  worst_case_read_calls: number;
  deprecated?: string;
  summary?: string;
  example_mock?: unknown;
}

export interface CapabilityPackageStub {
  pack_id: string;
  version?: string;
  bundle_sha256?: string;
  exported_contract_sha256?: string;
  exports: Record<string, CapabilityExportStub>;
}

export interface FlowLangModuleConfig {
  roots?: FlowLangModuleRoots;
  aliases?: Record<string, string>;
  packages?: Record<string, FlowLangVendorPackageConfig>;
  capabilities?: Record<string, CapabilityPackageStub>;
}

export interface FlowLangFileEntry {
  path: string;
  content: string;
}

export interface FlowLangFilesSnapshot {
  pack_dir: string;
  apis: FlowLangFileEntry[];
  fns: FlowLangFileEntry[];
  flows: FlowLangFileEntry[];
  module_config?: FlowLangModuleConfig;
  source?: 'tauri' | 'http' | 'demo';
}

export interface FlowLangSaveResponse {
  ok: boolean;
  pack_dir: string;
  path: string;
  bytes: number;
}

export interface FlowLangFormatResponse {
  ok: boolean;
  mode: FlowLangClientMode;
  formatted: string;
  error?: string;
}

export interface FlowLangImportAPIResponse {
  ok: boolean;
  mode: FlowLangClientMode;
  api_source: string;
  endpoint_count: number;
  error?: string;
}

export interface FlowLangCompletionItem {
  label: string;
  kind: 'endpoint' | 'type' | 'connector' | 'env' | 'function' | 'variable' | 'keyword' | 'module' | string;
  detail: string;
  insert_text: string;
}

export interface FlowLangCompleteResponse {
  ok: boolean;
  mode: FlowLangClientMode;
  items: FlowLangCompletionItem[];
  error?: string;
}

export interface FlowLangHoverResponse {
  ok: boolean;
  mode: FlowLangClientMode;
  symbol?: string;
  kind?: string;
  markdown?: string;
  error?: string;
}

export interface FlowLangDryRunMock {
  status?: number;
  body?: unknown;
  error?: string;
}

export interface DryRunFlowRequest {
  apiSources: Record<string, string>;
  fnSources?: Record<string, string>;
  flowSources?: Record<string, string>;
  moduleConfig?: FlowLangModuleConfig;
  flowName: string;
  flowSource: string;
  inputs: Record<string, unknown>;
  env?: Record<string, unknown>;
  mocks: Record<string, FlowLangDryRunMock>;
  capability_mocks?: Record<string, unknown>;
}

export interface FlowLangDryRunStep {
  stage: number;
  call_id: string;
  endpoint_id: string;
  status: number;
  duration_ms: number;
  mock_hit: boolean;
  output_preview: string;
}

export interface FlowLangDryRunResponse {
  ok: boolean;
  mode: FlowLangClientMode;
  output?: unknown;
  plan?: FlowLangExecutionPlan;
  steps: FlowLangDryRunStep[];
  rule_violations?: Array<{ id?: string; message?: string }>;
  diagnostics: FlowLangDiagnostic[];
  error?: string;
}

export const DEFAULT_FLOWLANG_API_SRC = `connector mall_erp {
  protocol: http
}

type Order {
  id: string
  order_no: string
  status: string
  store_id?: string
  amount_fen: int
  cost_fen: int @confidential
}

type Store {
  id: string
  name: string
  @pii
  contact_phone: string
}

endpoint mall.orders.list {
  connector: mall_erp
  effect: read
  method: POST
  path: "/admin/orders/page"
  input {
    status?: string
    page_size: int = 50
  }
  output: list<Order>
}

endpoint mall.stores.batch_get {
  connector: mall_erp
  effect: read
  method: POST
  path: "/admin/stores/batch"
  input {
    store_ids: list<string>
  }
  output: list<Store>
}
`;

export const DEFAULT_FLOWLANG_FN_SRC = `/// 共享金额与定价纯函数库
fn fen_to_yuan(fen: int) -> decimal = fen / 100

fn discount_yuan(fen: int, rate: decimal) -> decimal = fen / 100 * rate
`;

export const DEFAULT_FLOWLANG_FLOW_SRC = `import mall from "./mall.api"

fn fen_to_yuan(fen: int) -> decimal = fen / 100

/// 分页查询订单并批量关联门店信息
@title("订单与门店聚合查询")
flow orders_with_store {
  inputs {
    status?: string
    page_size: int = 50
  }

  fetch orders = mall.orders.list {
    with { status: input.status, page_size: input.page_size }
  }

  fetch stores = mall.stores.batch_get {
    for_each_batch {
      from: orders
      pick: store_id
      distinct: true
      batch_size: 50
      max_batches: 5
    }
    with { store_ids: batch }
  }

  output orders {
    attach stores on store_id == id as store
    derive { amount_yuan: fen_to_yuan(amount_fen) }
    omit cost_fen, store.contact_phone
  }
}
`;

function normalizeStageRow(rawStage: unknown): FlowLangPlanCall[] {
  if (Array.isArray(rawStage)) {
    return rawStage
      .filter((item): item is Record<string, unknown> => Boolean(item && typeof item === 'object'))
      .map((c) => ({
        node_id: String(c.node_id ?? c.endpoint_id ?? 'call'),
        kind: String(c.kind ?? 'fetch'),
        endpoint_id: String(c.endpoint_id ?? c.node_id ?? 'unknown'),
        protocol: String(c.protocol ?? 'http'),
        effect: String(c.effect ?? (c.kind === 'commit' ? 'write' : 'read')),
        worst_case_calls: Number(c.worst_case_calls ?? 1),
        concurrency: Number(c.concurrency ?? 1),
        degradable: Boolean(c.degradable),
        doc: typeof c.doc === 'string' ? c.doc : undefined,
      }));
  }
  if (rawStage && typeof rawStage === 'object' && Array.isArray((rawStage as LegacyFlowLangStagePlan).fetches)) {
    const legacy = rawStage as LegacyFlowLangStagePlan;
    return legacy.fetches.map((name) => ({
      node_id: name,
      kind: 'fetch',
      endpoint_id: name,
      protocol: 'http',
      effect: 'read',
      worst_case_calls: 1,
      concurrency: 1,
    }));
  }
  return [];
}

/**
 * Normalizes a raw ExecutionPlan payload from Go (`stages: PlanCall[][]`)
 * or legacy mock shape (`stages: { stage, fetches }[]`) into canonical `PlanCall[][]`.
 */
export function normalizeExecutionPlan(raw: unknown): FlowLangExecutionPlan | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const p = raw as Record<string, unknown>;
  const rawStages = Array.isArray(p.stages) ? p.stages : [];
  const stages = rawStages.map(normalizeStageRow).filter((row) => row.length > 0);
  return {
    flow_name: String(p.flow_name ?? ''),
    title: typeof p.title === 'string' ? p.title : undefined,
    doc: typeof p.doc === 'string' ? p.doc : undefined,
    inputs: Array.isArray(p.inputs) ? (p.inputs as FlowLangPlanInput[]) : undefined,
    output_type: typeof p.output_type === 'string' ? p.output_type : undefined,
    stages,
    worst_case_read_calls: Number(p.worst_case_read_calls ?? 0),
    worst_case_write_calls: Number(p.worst_case_write_calls ?? 0),
    has_commit: Boolean(p.has_commit),
    sensitive_lineage: Array.isArray(p.sensitive_lineage) ? (p.sensitive_lineage as FlowLangTaintTrace[]) : undefined,
    dynamic_warnings: Array.isArray(p.dynamic_warnings) ? (p.dynamic_warnings as FlowLangDiagnostic[]) : undefined,
    dependencies: p.dependencies && typeof p.dependencies === 'object'
      ? (p.dependencies as FlowLangDependencySummary)
      : undefined,
    taint_warnings: Array.isArray(p.taint_warnings) ? (p.taint_warnings as string[]) : undefined,
    ir_digest: typeof p.ir_digest === 'string' ? p.ir_digest : undefined,
  };
}
