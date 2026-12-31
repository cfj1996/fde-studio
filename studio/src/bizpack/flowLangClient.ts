import { resolveStudioServerUrl } from './client/studioTransport';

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

export interface FlowLangStagePlan {
  stage: number;
  fetches: string[];
}

export interface FlowLangExecutionPlan {
  flow_name: string;
  stages: FlowLangStagePlan[];
  worst_case_read_calls: number;
  worst_case_write_calls: number;
  has_commit: boolean;
  taint_warnings?: string[];
  ir_digest?: string;
}

export interface FlowLangCompileResponse {
  ok: boolean;
  mode: 'live' | 'offline-preview';
  digest?: string;
  plan?: FlowLangExecutionPlan;
  diagnostics: FlowLangDiagnostic[];
  error?: string;
}

export interface FlowLangEvalResponse {
  ok: boolean;
  mode: 'live' | 'offline-preview';
  value?: unknown;
  outputType?: string;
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

function detectStudioBaseUrl(): string {
  const env = (import.meta as unknown as { env?: Record<string, string | undefined> }).env;
  const legacyUrl = (env?.VITE_STUDIO_ENGINE_URL || '').trim().replace(/\/$/, '');
  return resolveStudioServerUrl() || legacyUrl;
}

function offlineCompilePreview(apiSrc: string, flowSrc: string): FlowLangCompileResponse {
  const diagnostics: FlowLangDiagnostic[] = [];
  const flowMatch = flowSrc.match(/flow\s+([a-zA-Z_][a-zA-Z0-9_]*)/);
  if (!flowMatch) {
    diagnostics.push({
      code: 'E_SYNTAX_UNEXPECTED',
      severity: 'error',
      message: '未找到有效的 flow <name> { ... } 声明',
      help: '示例: flow orders_with_store { ... }',
      span: { file: 'main.flow', line: 1, col: 1 },
    });
    return { ok: false, mode: 'offline-preview', diagnostics };
  }

  const fetches = [...flowSrc.matchAll(/fetch\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*=/g)].map((m) => m[1]);
  const hasBatch = /for_each_batch\s*\{/.test(flowSrc);
  const maxBatches = Number(flowSrc.match(/max_batches\s*:\s*(\d+)/)?.[1] ?? '1');
  const hasCommit = /\bcommit\s+[a-zA-Z0-9_.]+\s*\{/.test(flowSrc);
  const hasPii = /@(pii|confidential|secret)/.test(apiSrc);
  const hasOmit = /\bomit\s+/.test(flowSrc);

  if (hasPii && !hasOmit) {
    diagnostics.push({
      code: 'E_SEC_TAINT_EXPOSED',
      severity: 'error',
      message: '输出中可能暴露 @pii / @confidential 字段，请使用 omit 或脱敏函数处理',
      help: '在 output 管道中添加 omit cost_fen, store.contact_phone',
      span: { file: 'main.flow', line: 1, col: 1 },
    });
  }

  const stages: FlowLangStagePlan[] = [];
  if (fetches.length > 0) {
    stages.push({ stage: 0, fetches: [fetches[0]] });
    if (fetches.length > 1) {
      stages.push({ stage: 1, fetches: fetches.slice(1) });
    }
  }

  const worstReads = Math.max(1, fetches.length) + (hasBatch ? Math.max(0, maxBatches - 1) : 0);
  const digestSeed = `${apiSrc.length}:${flowSrc.length}:${flowMatch[1]}`;
  const hex = Array.from(digestSeed)
    .reduce((acc, ch) => ((acc * 31 + ch.charCodeAt(0)) >>> 0), 0x811c9dc5)
    .toString(16)
    .padStart(8, '0');

  return {
    ok: diagnostics.every((d) => d.severity !== 'error'),
    mode: 'offline-preview',
    digest: `sha256:offline_${hex}`,
    plan: {
      flow_name: flowMatch[1],
      stages,
      worst_case_read_calls: worstReads,
      worst_case_write_calls: hasCommit ? 1 : 0,
      has_commit: hasCommit,
      ir_digest: `sha256:offline_${hex}`,
    },
    diagnostics,
  };
}

export async function compileFlowLangSpec(
  apiFilename: string,
  apiSrc: string,
  flowFilename: string,
  flowSrc: string,
): Promise<FlowLangCompileResponse> {
  const baseUrl = detectStudioBaseUrl();
  if (!baseUrl || typeof fetch !== 'function') {
    return offlineCompilePreview(apiSrc, flowSrc);
  }
  try {
    const resp = await fetch(`${baseUrl}/studio/v2/flowlang/protocol`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        version: 'v1',
        method: 'compile_flow',
        params: {
          filename: flowFilename,
          src: flowSrc,
          files: { [apiFilename]: apiSrc },
        },
      }),
    });
    if (!resp.ok) return offlineCompilePreview(apiSrc, flowSrc);
    const data = (await resp.json()) as {
      ok: boolean;
      result?: { digest?: string; plan?: FlowLangExecutionPlan };
      diagnostics?: FlowLangDiagnostic[];
      error?: string;
    };
    return {
      ok: Boolean(data.ok),
      mode: 'live',
      digest: data.result?.digest ?? data.result?.plan?.ir_digest,
      plan: data.result?.plan,
      diagnostics: data.diagnostics ?? [],
      error: data.error,
    };
  } catch {
    return offlineCompilePreview(apiSrc, flowSrc);
  }
}

export async function evalFlowLangExpression(
  exprSrc: string,
  varsJson: string,
): Promise<FlowLangEvalResponse> {
  let vars: Record<string, unknown> = {};
  try {
    vars = varsJson.trim() ? (JSON.parse(varsJson) as Record<string, unknown>) : {};
  } catch (err) {
    return {
      ok: false,
      mode: 'offline-preview',
      diagnostics: [],
      error: `变量 JSON 格式错误: ${(err as Error).message}`,
    };
  }

  const baseUrl = detectStudioBaseUrl();
  if (baseUrl && typeof fetch === 'function') {
    try {
      const env: Record<string, string> = {};
      for (const k of Object.keys(vars)) env[k] = 'any';
      const resp = await fetch(`${baseUrl}/studio/v2/flowlang/protocol`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          version: 'v1',
          method: 'eval_expr',
          params: { filename: '<sandbox>', src: exprSrc, env, vars },
        }),
      });
      if (resp.ok) {
        const data = (await resp.json()) as {
          ok: boolean;
          result?: { value?: unknown; output_type?: string };
          diagnostics?: FlowLangDiagnostic[];
          error?: string;
        };
        return {
          ok: Boolean(data.ok),
          mode: 'live',
          value: data.result?.value,
          outputType: data.result?.output_type,
          diagnostics: data.diagnostics ?? [],
          error: data.error,
        };
      }
    } catch {
      // Fall through to offline preview
    }
  }
  return {
    ok: exprSrc.trim().length > 0,
    mode: 'offline-preview',
    value: `已静态校验表达式 (${exprSrc.trim()})；连接本地 Go Studio Engine 后将返回实时定点数求值结果`,
    diagnostics: [],
  };
}
