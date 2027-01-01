import {
  detectFlowLangBaseUrl,
  listFlowLangFiles,
  resolveFlowLangFetch,
  saveFlowLangFile,
  type FlowLangFilesClientOptions,
} from './flowLangFilesClient';
import {
  offlineCompileFallback,
  offlineCompleteFallback,
  offlineDryRunFallback,
  resetDemoFlowLangStore,
} from './flowLangOffline';
import {
  buildFlowLangFilesMap,
  normalizeSourceMap,
  resolveNewFlowLangPath,
  validateFlowLangPath,
} from './flowLangPaths';
import {
  normalizeExecutionPlan,
  type FlowLangCompileResponse,
  type FlowLangCompleteResponse,
  type FlowLangCompletionItem,
  type FlowLangDiagnostic,
  type FlowLangDryRunMock,
  type FlowLangDryRunResponse,
  type FlowLangDryRunStep,
  type FlowLangEvalResponse,
  type FlowLangFileKind,
  type FlowLangFormatResponse,
  type FlowLangHoverResponse,
  type FlowLangImportAPIResponse,
  type FlowLangModuleConfig,
} from './flowLangTypes';

export * from './flowLangTypes';
export { listFlowLangFiles, resetDemoFlowLangStore, resolveNewFlowLangPath, saveFlowLangFile, validateFlowLangPath };

export type FlowLangClientOptions = FlowLangFilesClientOptions;

export interface FlowLangModuleSources {
  apiSources?: Record<string, string>;
  fnSources?: Record<string, string>;
  flowSources?: Record<string, string>;
  moduleConfig?: FlowLangModuleConfig;
}

export type FlowLangCompileOptions = FlowLangClientOptions & FlowLangModuleSources;

interface RawProtocolEnvelope {
  ok?: boolean;
  result?: Record<string, unknown>;
  diagnostics?: FlowLangDiagnostic[];
  error?: string;
}

type ProtocolCallOutcome =
  | { kind: 'unreachable' }
  | { kind: 'http_error'; status: number; message: string }
  | { kind: 'ok'; data: RawProtocolEnvelope };

async function callProtocol(
  method: string,
  params: Record<string, unknown>,
  opts?: FlowLangClientOptions,
): Promise<ProtocolCallOutcome> {
  const baseUrl = detectFlowLangBaseUrl(opts?.baseUrl);
  const fetchFn = resolveFlowLangFetch(opts);
  if (!baseUrl || !fetchFn) return { kind: 'unreachable' };

  let resp: Response;
  try {
    resp = await fetchFn(`${baseUrl}/studio/v2/flowlang/protocol`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ version: 'v1', method, params }),
    });
  } catch (err) {
    if (err instanceof TypeError) return { kind: 'unreachable' };
    return { kind: 'http_error', status: 0, message: err instanceof Error ? err.message : String(err) };
  }

  if (!resp.ok) {
    const body = (await resp.json().catch(() => null)) as { error?: { message?: string } | string } | null;
    const msg =
      typeof body?.error === 'string'
        ? body.error
        : body?.error?.message || `FlowLang 引擎请求失败 (HTTP ${resp.status})`;
    return { kind: 'http_error', status: resp.status, message: msg };
  }

  const data = (await resp.json()) as RawProtocolEnvelope;
  return { kind: 'ok', data };
}

export async function compileFlowLangSpec(
  apiFilename: string,
  apiSrc: string,
  flowFilename: string,
  flowSrc: string,
  extraFiles?: Record<string, string>,
  opts?: FlowLangCompileOptions,
): Promise<FlowLangCompileResponse> {
  const apiSources = normalizeSourceMap(opts?.apiSources);
  const fnSources = normalizeSourceMap(opts?.fnSources);
  const flowSources = normalizeSourceMap(opts?.flowSources);
  for (const [k, v] of Object.entries(extraFiles ?? {})) {
    const clean = k.replace(/\\/g, '/').replace(/^\.\//, '');
    if (clean.endsWith('.fn')) fnSources[clean] = v;
    else if (clean.endsWith('.flow')) flowSources[clean] = v;
    else apiSources[clean] = v;
  }
  if (apiFilename) apiSources[apiFilename.replace(/^\.\//, '')] = apiSrc;
  if (flowFilename) flowSources[flowFilename.replace(/^\.\//, '')] = flowSrc;

  const outcome = await callProtocol(
    'compile_flow',
    {
      filename: flowFilename,
      src: flowSrc,
      files: buildFlowLangFilesMap(apiFilename, apiSrc, [extraFiles, opts?.apiSources, opts?.fnSources, opts?.flowSources]),
      api_sources: apiSources,
      fn_sources: fnSources,
      flow_sources: flowSources,
      ...(opts?.moduleConfig ? { module_config: opts.moduleConfig } : {}),
    },
    opts,
  );
  if (outcome.kind === 'unreachable') {
    return offlineCompileFallback(apiSrc, flowSrc);
  }
  if (outcome.kind === 'http_error') {
    return { ok: false, mode: 'live', diagnostics: [], error: outcome.message };
  }
  const { data } = outcome;
  const plan = normalizeExecutionPlan(data.result?.plan);
  const digest = typeof data.result?.digest === 'string' ? data.result.digest : plan?.ir_digest;
  return {
    ok: Boolean(data.ok),
    mode: 'live',
    digest,
    plan,
    diagnostics: Array.isArray(data.diagnostics) ? data.diagnostics : [],
    error: data.error,
  };
}

export async function evalFlowLangExpression(
  exprSrc: string,
  varsJson: string,
  opts?: FlowLangClientOptions,
): Promise<FlowLangEvalResponse> {
  let vars: Record<string, unknown> = {};
  try {
    vars = varsJson.trim() ? (JSON.parse(varsJson) as Record<string, unknown>) : {};
  } catch (err) {
    return {
      ok: false,
      mode: 'offline_fallback',
      diagnostics: [],
      error: `变量 JSON 格式错误: ${(err as Error).message}`,
    };
  }
  const env: Record<string, string> = {};
  for (const k of Object.keys(vars)) env[k] = 'any';

  const outcome = await callProtocol('eval_expr', { filename: '<sandbox>', src: exprSrc, env, vars }, opts);
  if (outcome.kind === 'unreachable') {
    return {
      ok: exprSrc.trim().length > 0,
      mode: 'offline_fallback',
      value: `已静态校验表达式 (${exprSrc.trim()})；连接本地 Go Studio Engine 后将返回实时定点数求值结果`,
      diagnostics: [],
    };
  }
  if (outcome.kind === 'http_error') {
    return { ok: false, mode: 'live', diagnostics: [], error: outcome.message };
  }
  const res = outcome.data.result ?? {};
  return {
    ok: Boolean(outcome.data.ok),
    mode: 'live',
    value: res.value,
    outputType: typeof res.type === 'string' ? res.type : (typeof res.output_type === 'string' ? res.output_type : undefined),
    diagnostics: Array.isArray(outcome.data.diagnostics) ? outcome.data.diagnostics : [],
    error: outcome.data.error,
  };
}

export async function formatFlowLangSource(
  source: string,
  opts?: FlowLangClientOptions,
): Promise<FlowLangFormatResponse> {
  const outcome = await callProtocol('format', { source }, opts);
  if (outcome.kind === 'unreachable') {
    const cleaned = `${source.replace(/\r\n/g, '\n').split('\n').map((l) => l.replace(/[ \t]+$/g, '')).join('\n').trimEnd()}\n`;
    return { ok: true, mode: 'offline_fallback', formatted: cleaned };
  }
  if (outcome.kind === 'http_error') {
    return { ok: false, mode: 'live', formatted: source, error: outcome.message };
  }
  const formatted = typeof outcome.data.result?.formatted === 'string' ? outcome.data.result.formatted : source;
  return { ok: Boolean(outcome.data.ok), mode: 'live', formatted, error: outcome.data.error };
}

export async function importFlowLangAPI(
  format: 'openapi' | 'har' | 'curl' | 'auto',
  content: string,
  moduleName = 'imported',
  opts?: FlowLangClientOptions,
): Promise<FlowLangImportAPIResponse> {
  const outcome = await callProtocol('import_api', { format, content, module: moduleName }, opts);
  if (outcome.kind === 'unreachable') {
    const trimmed = content.trim();
    if (!trimmed) {
      return { ok: false, mode: 'offline_fallback', api_source: '', endpoint_count: 0, error: '导入内容不能为空' };
    }
    const urlMatch = trimmed.match(/https?:\/\/[^\s'"]+/);
    const pathPart = urlMatch ? new URL(urlMatch[0]).pathname : '/api/imported';
    const methodMatch = trimmed.match(/-X\s+(GET|POST|PUT|PATCH|DELETE)/i);
    const method = (methodMatch?.[1] || 'GET').toUpperCase();
    const epId = `${moduleName}.${pathPart.replace(/^\/+|\/+$/g, '').replace(/[^a-zA-Z0-9]+/g, '_') || 'endpoint'}`;
    const apiSrc = `connector ${moduleName}_api {\n  protocol: http\n}\n\nendpoint ${epId} {\n  connector: ${moduleName}_api\n  effect: ${method === 'GET' ? 'read' : 'write'}\n  method: ${method}\n  path: "${pathPart}"\n  output: any\n}\n`;
    return { ok: true, mode: 'offline_fallback', api_source: apiSrc, endpoint_count: 1 };
  }
  if (outcome.kind === 'http_error') {
    return { ok: false, mode: 'live', api_source: '', endpoint_count: 0, error: outcome.message };
  }
  const res = outcome.data.result ?? {};
  return {
    ok: Boolean(outcome.data.ok),
    mode: 'live',
    api_source: typeof res.api_source === 'string' ? res.api_source : '',
    endpoint_count: Number(res.endpoint_count ?? 0),
    error: outcome.data.error,
  };
}

export async function completeFlowLang(
  req: {
    fileKind: FlowLangFileKind;
    apiSources: Record<string, string>;
    fnSources?: Record<string, string>;
    flowSources?: Record<string, string>;
    moduleConfig?: FlowLangModuleConfig;
    flowSource?: string;
    envKeys?: string[];
    prefix?: string;
    line?: number;
    col?: number;
  },
  opts?: FlowLangClientOptions,
): Promise<FlowLangCompleteResponse> {
  const outcome = await callProtocol(
    'complete',
    {
      file_kind: req.fileKind,
      api_sources: req.apiSources,
      fn_sources: req.fnSources ?? {},
      flow_sources: req.flowSources ?? {},
      ...(req.moduleConfig ? { module_config: req.moduleConfig } : {}),
      flow_source: req.flowSource ?? '',
      env_keys: req.envKeys ?? [],
      prefix: req.prefix ?? '',
      line: req.line ?? 0,
      col: req.col ?? 0,
    },
    opts,
  );
  if (outcome.kind === 'unreachable') {
    return {
      ok: true,
      mode: 'offline_fallback',
      items: offlineCompleteFallback(req),
    };
  }
  if (outcome.kind === 'http_error') {
    return { ok: false, mode: 'live', items: [], error: outcome.message };
  }
  const rawItems = outcome.data.result?.items;
  return {
    ok: Boolean(outcome.data.ok),
    mode: 'live',
    items: Array.isArray(rawItems) ? (rawItems as FlowLangCompletionItem[]) : [],
    error: outcome.data.error,
  };
}

export async function hoverFlowLang(
  req: {
    symbol: string;
    apiSources: Record<string, string>;
    fnSources?: Record<string, string>;
    flowSources?: Record<string, string>;
    moduleConfig?: FlowLangModuleConfig;
    envKeys?: string[];
  },
  opts?: FlowLangClientOptions,
): Promise<FlowLangHoverResponse> {
  const outcome = await callProtocol(
    'hover',
    {
      symbol: req.symbol,
      api_sources: req.apiSources,
      fn_sources: req.fnSources ?? {},
      flow_sources: req.flowSources ?? {},
      ...(req.moduleConfig ? { module_config: req.moduleConfig } : {}),
      env_keys: req.envKeys ?? [],
    },
    opts,
  );
  if (outcome.kind === 'unreachable') {
    return { ok: false, mode: 'offline_fallback', symbol: req.symbol };
  }
  if (outcome.kind === 'http_error') {
    return { ok: false, mode: 'live', error: outcome.message };
  }
  const res = outcome.data.result ?? {};
  return {
    ok: Boolean(outcome.data.ok),
    mode: 'live',
    symbol: typeof res.symbol === 'string' ? res.symbol : req.symbol,
    kind: typeof res.kind === 'string' ? res.kind : undefined,
    markdown: typeof res.markdown === 'string' ? res.markdown : undefined,
    error: outcome.data.error,
  };
}

export async function dryRunFlowLang(
  req: {
    apiSources: Record<string, string>;
    fnSources?: Record<string, string>;
    flowSources?: Record<string, string>;
    moduleConfig?: FlowLangModuleConfig;
    flowName: string;
    flowSource: string;
    inputs: Record<string, unknown>;
    env?: Record<string, unknown>;
    mocks: Record<string, FlowLangDryRunMock>;
  },
  opts?: FlowLangClientOptions,
): Promise<FlowLangDryRunResponse> {
  const normalizedApis: Record<string, string> = {};
  for (const [k, v] of Object.entries(req.apiSources)) {
    const clean = k.replace(/^\.\//, '');
    normalizedApis[clean] = v;
    const base = clean.split('/').pop() || clean;
    if (!normalizedApis[base]) normalizedApis[base] = v;
    if (!normalizedApis[`./${base}`]) normalizedApis[`./${base}`] = v;
  }
  const outcome = await callProtocol(
    'dry_run_flow',
    {
      api_sources: normalizedApis,
      fn_sources: normalizeSourceMap(req.fnSources),
      flow_sources: normalizeSourceMap(req.flowSources),
      ...(req.moduleConfig ? { module_config: req.moduleConfig } : {}),
      flow_name: req.flowName,
      flow_source: req.flowSource,
      inputs: req.inputs,
      env: req.env ?? {},
      mocks: req.mocks,
    },
    opts,
  );
  if (outcome.kind === 'unreachable') {
    return offlineDryRunFallback(Object.values(req.apiSources).join('\n'), req.flowSource, req.mocks);
  }
  if (outcome.kind === 'http_error') {
    return { ok: false, mode: 'live', steps: [], diagnostics: [], error: outcome.message };
  }
  const res = outcome.data.result ?? {};
  return {
    ok: Boolean(outcome.data.ok),
    mode: 'live',
    output: res.output,
    plan: normalizeExecutionPlan(res.plan),
    steps: Array.isArray(res.steps) ? (res.steps as FlowLangDryRunStep[]) : [],
    rule_violations: Array.isArray(res.rule_violations)
      ? (res.rule_violations as Array<{ id?: string; message?: string }>)
      : undefined,
    diagnostics: Array.isArray(outcome.data.diagnostics) ? outcome.data.diagnostics : [],
    error: outcome.data.error,
  };
}
