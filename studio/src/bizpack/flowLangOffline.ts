/**
 * Offline fallback helpers used ONLY when no Studio Engine backend (Tauri / Go studioserver)
 * is reachable (e.g. standalone web preview or offline unit tests).
 * Real HTTP 4xx/5xx or compiler diagnostics from a reachable server are NEVER masked here.
 */

import {
  collectCapabilityImportCompletions,
  collectImportedCapabilityAliasCompletions,
  extractReferencedCapabilities,
} from './flowLangCapabilityHelpers';
import { resolveNewFlowLangPath, validateFlowLangPath } from './flowLangPaths';
import {
  DEFAULT_FLOWLANG_API_SRC,
  DEFAULT_FLOWLANG_FLOW_SRC,
  DEFAULT_FLOWLANG_FN_SRC,
  type FlowLangCompileResponse,
  type FlowLangCompletionItem,
  type FlowLangDiagnostic,
  type FlowLangDryRunMock,
  type FlowLangDryRunResponse,
  type FlowLangDryRunStep,
  type FlowLangFileEntry,
  type FlowLangFileKind,
  type FlowLangFilesSnapshot,
  type FlowLangModuleConfig,
  type FlowLangPlanCall,
  type FlowLangTaintTrace,
} from './flowLangTypes';

export { resolveNewFlowLangPath, validateFlowLangPath };

const SECRET_PATTERNS: Array<{ re: RegExp; desc: string }> = [
  { re: /^\s*['"]?(baseUrl|base_url)['"]?\s*:/im, desc: 'environment baseUrl/base_url' },
  { re: /\bbearer\s+[A-Za-z0-9._\-+/=]{6,}/i, desc: 'Bearer token' },
  { re: /^\s*['"]?x-c3-token['"]?\s*:\s*['"]?\S+/im, desc: 'x-c3-token credential header' },
  { re: /\b(access_token|refresh_token|client_secret|api_key)\b\s*[:=]/i, desc: 'raw secret/token field' },
  { re: /^\s*['"]?authorization['"]?\s*:\s*['"]?\S+/im, desc: 'Authorization header' },
  { re: /-----BEGIN [A-Z ]*PRIVATE KEY-----/, desc: 'private key material' },
];

const memoryDemoFiles = new Map<string, Map<string, string>>();

export function resetDemoFlowLangStore(): void {
  memoryDemoFiles.clear();
}

export function assertNoSecretsInFlowLang(path: string, content: string): void {
  for (const rule of SECRET_PATTERNS) {
    if (rule.re.test(content)) {
      throw new Error(`安全红线拦截 (${path})：禁止写入 ${rule.desc}`);
    }
  }
}

export function listDemoFlowLangFiles(packDir: string): FlowLangFilesSnapshot {
  const key = packDir.trim() || 'demo';
  let bucket = memoryDemoFiles.get(key);
  if (!bucket) {
    bucket = new Map<string, string>([
      ['apis/mall.api', DEFAULT_FLOWLANG_API_SRC],
      ['fns/common.fn', DEFAULT_FLOWLANG_FN_SRC],
      ['flows/orders_with_store.flow', DEFAULT_FLOWLANG_FLOW_SRC],
    ]);
    memoryDemoFiles.set(key, bucket);
  }
  const apis: FlowLangFileEntry[] = [];
  const fns: FlowLangFileEntry[] = [];
  const flows: FlowLangFileEntry[] = [];
  for (const [path, content] of bucket.entries()) {
    if (path.startsWith('apis/')) apis.push({ path, content });
    else if (path.startsWith('fns/')) fns.push({ path, content });
    else if (path.startsWith('flows/')) flows.push({ path, content });
  }
  apis.sort((a, b) => a.path.localeCompare(b.path));
  fns.sort((a, b) => a.path.localeCompare(b.path));
  flows.sort((a, b) => a.path.localeCompare(b.path));
  return { pack_dir: key, apis, fns, flows, source: 'demo' };
}

export function saveDemoFlowLangFile(packDir: string, relPath: string, content: string): FlowLangFileEntry {
  const cleanPath = validateFlowLangPath(relPath);
  assertNoSecretsInFlowLang(cleanPath, content);
  const key = packDir.trim() || 'demo';
  let bucket = memoryDemoFiles.get(key);
  if (!bucket) {
    listDemoFlowLangFiles(key);
    bucket = memoryDemoFiles.get(key)!;
  }
  bucket.set(cleanPath, content);
  return { path: cleanPath, content };
}

export function offlineCompileFallback(apiSrc: string, flowSrc: string): FlowLangCompileResponse {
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
    return { ok: false, mode: 'offline_fallback', diagnostics };
  }

  const fetchMatches = [...flowSrc.matchAll(/fetch\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*=\s*([a-zA-Z0-9_.]+)/g)];
  const hasBatch = /for_each_batch\s*\{/.test(flowSrc);
  const maxBatches = Number(flowSrc.match(/max_batches\s*:\s*(\d+)/)?.[1] ?? '1');
  const commitMatch = flowSrc.match(/\bcommit\s+([a-zA-Z0-9_.]+)\s*\{/);
  const hasCommit = Boolean(commitMatch);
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

  const stages: FlowLangPlanCall[][] = [];
  fetchMatches.forEach((m, idx) => {
    const isBatched = idx > 0 && hasBatch;
    const call: FlowLangPlanCall = {
      node_id: m[1],
      kind: 'fetch',
      endpoint_id: m[2],
      protocol: 'http',
      effect: 'read',
      worst_case_calls: isBatched ? Math.max(1, maxBatches) : 1,
      concurrency: isBatched ? Math.min(4, Math.max(1, maxBatches)) : 1,
    };
    stages.push([call]);
  });
  if (commitMatch) {
    stages.push([{
      node_id: 'commit',
      kind: 'commit',
      endpoint_id: commitMatch[1],
      protocol: 'http',
      effect: 'write',
      worst_case_calls: 1,
      concurrency: 1,
    }]);
  }

  const worstReads = stages.flat().filter((c) => c.kind === 'fetch').reduce((s, c) => s + c.worst_case_calls, 0);
  const lineage: FlowLangTaintTrace[] = hasPii
    ? [{ field_path: 'sensitive_fields', sensitivity: 'pii', disposition: hasOmit ? 'omitted' : 'exposed' }]
    : [];

  const seed = `${apiSrc.length}:${flowSrc.length}:${flowMatch[1]}`;
  const hex = Array.from(seed)
    .reduce((acc, ch) => ((acc * 31 + ch.charCodeAt(0)) >>> 0), 0x811c9dc5)
    .toString(16)
    .padStart(8, '0');

  return {
    ok: diagnostics.every((d) => d.severity !== 'error'),
    mode: 'offline_fallback',
    digest: `sha256:offline_${hex}`,
    plan: {
      flow_name: flowMatch[1],
      stages,
      worst_case_read_calls: worstReads,
      worst_case_write_calls: hasCommit ? 1 : 0,
      has_commit: hasCommit,
      sensitive_lineage: lineage,
      dependencies: {
        endpoints: stages.flat().map((c) => c.endpoint_id),
        features: hasBatch ? ['for_each_batch'] : [],
      },
      ir_digest: `sha256:offline_${hex}`,
    },
    diagnostics,
  };
}

export interface OfflineCompleteRequest {
  fileKind: FlowLangFileKind | string;
  apiSources: Record<string, string>;
  fnSources?: Record<string, string>;
  flowSources?: Record<string, string>;
  moduleConfig?: FlowLangModuleConfig;
  flowSource?: string;
  envKeys?: string[];
  prefix?: string;
  line?: number;
  col?: number;
}

function detectOfflineImportPrefix(req: OfflineCompleteRequest): string | null {
  const { flowSource, line = 0, col = 0, prefix = '' } = req;
  if (flowSource && line > 0 && col > 0) {
    const lines = flowSource.replace(/\r\n/g, '\n').split('\n');
    if (line >= 1 && line <= lines.length) {
      const before = lines[line - 1].slice(0, Math.min(col - 1, lines[line - 1].length));
      const m = before.match(/^\s*import\b.*\bfrom\s+"([^"]*)$/);
      if (m) return prefix || m[1];
    }
  }
  const trimmed = prefix.trim();
  if (trimmed.startsWith('api/') || trimmed.startsWith('fn/') || trimmed.startsWith('flow/') || trimmed.startsWith('@')) {
    return trimmed;
  }
  return null;
}

function collectLogicalImportItems(req: OfflineCompleteRequest): FlowLangCompletionItem[] {
  const roots = {
    api: req.moduleConfig?.roots?.api?.trim() || 'apis',
    fn: req.moduleConfig?.roots?.fn?.trim() || 'fns',
    flow: req.moduleConfig?.roots?.flow?.trim() || 'flows',
  };
  const items: FlowLangCompletionItem[] = [];
  const addRoot = (sources: Record<string, string> | undefined, rootDir: string, prefix: string, ext: string, desc: string) => {
    if (!sources) return;
    for (const rawKey of Object.keys(sources).sort()) {
      const clean = rawKey.replace(/\\/g, '/').replace(/^\.\//, '');
      if (!clean || clean.includes('..') || clean.startsWith('vendor/')) continue;
      let rel = clean.startsWith(`${rootDir}/`) ? clean.slice(rootDir.length + 1) : clean;
      if (rel.endsWith(ext)) rel = rel.slice(0, -ext.length);
      if (!rel || rel.includes('..') || rel.startsWith('vendor/')) continue;
      const logical = `${prefix}/${rel}`;
      items.push({ label: logical, kind: 'module', detail: `${desc} (${clean})`, insert_text: logical });
    }
  };
  addRoot(req.apiSources, roots.api, 'api', '.api', 'API contract');
  addRoot(req.fnSources, roots.fn, 'fn', '.fn', 'Pure fn library');
  addRoot(req.flowSources, roots.flow, 'flow', '.flow', 'Read-only sub-flow');
  for (const [pkgName, pkg] of Object.entries(req.moduleConfig?.packages ?? {})) {
    for (const [ek, spec] of Object.entries(pkg.exports ?? {})) {
      const label = `${pkgName}/${ek}`;
      items.push({ label, kind: 'module', detail: `package export (${spec.from})`, insert_text: label });
    }
  }
  items.push(...collectCapabilityImportCompletions(req.moduleConfig));
  return items;
}

function collectImportedFnCompletions(req: OfflineCompleteRequest): FlowLangCompletionItem[] {
  if (!req.flowSource || !req.fnSources) return [];
  const fnRoot = req.moduleConfig?.roots?.fn?.trim() || 'fns';
  const items: FlowLangCompletionItem[] = [];
  for (const m of req.flowSource.matchAll(/import\s+([a-zA-Z_][a-zA-Z0-9_]*)\s+from\s+"([^"]+)"/g)) {
    const [, alias, rawPath] = m;
    const candidate = rawPath.startsWith('fn/')
      ? `${fnRoot}/${rawPath.slice(3)}${rawPath.endsWith('.fn') ? '' : '.fn'}`
      : rawPath.replace(/^\.\//, '');
    const src = req.fnSources[candidate] ?? req.fnSources[`${fnRoot}/${candidate}`];
    if (!src) continue;
    for (const fnMatch of src.matchAll(/fn\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*\(([^)]*)\)\s*->\s*([^\n=]+)/g)) {
      const lbl = `${alias}.${fnMatch[1]}`;
      items.push({
        label: lbl,
        kind: 'function',
        detail: `fn ${lbl}(${fnMatch[2].trim()}) -> ${fnMatch[3].trim()}`,
        insert_text: `${lbl}()`,
      });
    }
    for (const typeMatch of src.matchAll(/type\s+([A-Z][a-zA-Z0-9_]*)/g)) {
      const lbl = `${alias}.${typeMatch[1]}`;
      items.push({ label: lbl, kind: 'type', detail: `type ${lbl}`, insert_text: lbl });
    }
  }
  return items;
}

export function offlineCompleteFallback(req: OfflineCompleteRequest): FlowLangCompletionItem[] {
  const importPrefix = detectOfflineImportPrefix(req);
  if (importPrefix !== null) {
    const lp = importPrefix.toLowerCase();
    const seen = new Set<string>();
    return collectLogicalImportItems(req).filter((it) => {
      if (seen.has(it.label) || (lp && !it.label.toLowerCase().startsWith(lp))) return false;
      seen.add(it.label);
      return true;
    });
  }

  const items: FlowLangCompletionItem[] = [];
  for (const src of Object.values(req.apiSources)) {
    for (const m of src.matchAll(/endpoint\s+([a-zA-Z0-9_.]+)/g)) {
      items.push({ label: m[1], kind: 'endpoint', detail: 'endpoint', insert_text: m[1] });
    }
    for (const m of src.matchAll(/type\s+([A-Z][a-zA-Z0-9_]*)/g)) {
      items.push({ label: m[1], kind: 'type', detail: `type ${m[1]}`, insert_text: m[1] });
    }
  }
  items.push(...collectImportedFnCompletions(req));
  items.push(...collectImportedCapabilityAliasCompletions(req.flowSource, req.moduleConfig));
  for (const k of req.envKeys ?? []) {
    items.push({ label: `env.${k}`, kind: 'env', detail: 'environment variable', insert_text: `env.${k}` });
  }
  const kws = req.fileKind === 'api'
    ? ['import', 'from', 'connector', 'endpoint', 'type', 'protocol', 'effect', 'method', 'path', 'input', 'output', 'read', 'write']
    : req.fileKind === 'fn'
      ? ['import', 'from', 'type', 'fn', 'string', 'int', 'decimal', 'bool', 'list', 'map', 'any']
      : ['import', 'from', 'fn', 'flow', 'inputs', 'fetch', 'use', 'parallel', 'for_each_batch', 'output', 'attach', 'derive', 'omit', 'where', 'rules', 'commit'];
  for (const kw of kws) {
    items.push({ label: kw, kind: 'keyword', detail: 'FlowLang keyword', insert_text: kw });
  }
  const lp = (req.prefix ?? '').trim().toLowerCase();
  const seen = new Set<string>();
  return items.filter((it) => {
    if (seen.has(it.label)) return false;
    if (lp && !it.label.toLowerCase().startsWith(lp)) return false;
    seen.add(it.label);
    return true;
  });
}

export function offlineDryRunFallback(
  apiSrc: string,
  flowSrc: string,
  mocks: Record<string, FlowLangDryRunMock>,
  capabilityMocks?: Record<string, unknown>,
  moduleConfig?: FlowLangModuleConfig,
): FlowLangDryRunResponse {
  const compiled = offlineCompileFallback(apiSrc, flowSrc);
  if (!compiled.ok || !compiled.plan) {
    return {
      ok: false,
      mode: 'offline_fallback',
      plan: compiled.plan,
      steps: [],
      diagnostics: compiled.diagnostics,
      error: '离线静态校验未通过，无法试跑',
    };
  }
  const steps: FlowLangDryRunStep[] = [];
  let lastBody: unknown = {};
  compiled.plan.stages.forEach((stage, stageIdx) => {
    for (const call of stage) {
      const mock = mocks[call.endpoint_id];
      const status = mock?.status || 200;
      const body = mock ? mock.body ?? [] : [];
      lastBody = body;
      steps.push({
        stage: stageIdx,
        call_id: call.node_id,
        endpoint_id: call.endpoint_id,
        status,
        duration_ms: 1,
        mock_hit: Boolean(mock),
        output_preview: JSON.stringify(body).slice(0, 180),
      });
    }
  });
  const capCalls = extractReferencedCapabilities(flowSrc, moduleConfig);
  const baseStage = steps.length > 0 ? steps[steps.length - 1].stage + 1 : 0;
  capCalls.forEach((cap, idx) => {
    const hasCapMock = Boolean(capabilityMocks && (cap.fullRef in capabilityMocks || cap.alias in capabilityMocks));
    const hasExample = cap.stub?.example_mock !== undefined;
    const capBody = hasCapMock
      ? (cap.fullRef in (capabilityMocks ?? {}) ? capabilityMocks![cap.fullRef] : capabilityMocks![cap.alias])
      : (hasExample ? cap.stub!.example_mock : {});
    lastBody = capBody;
    steps.push({
      stage: baseStage + idx,
      call_id: cap.nodeId,
      endpoint_id: cap.fullRef,
      status: 200,
      duration_ms: 1,
      mock_hit: hasCapMock || hasExample,
      output_preview: JSON.stringify(capBody).slice(0, 180),
    });
  });
  return {
    ok: true,
    mode: 'offline_fallback',
    output: lastBody,
    plan: compiled.plan,
    steps,
    diagnostics: compiled.diagnostics,
  };
}
