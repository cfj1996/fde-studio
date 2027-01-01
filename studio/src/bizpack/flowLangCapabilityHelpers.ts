import type {
  CapabilityExportStub,
  CapabilityPackageStub,
  FlowLangCompletionItem,
  FlowLangModuleConfig,
} from './flowLangTypes';

export const CAPABILITY_STUB_DETAIL_TAG = '第三方能力存根 (只读 · 零源码)';

export interface ReferencedCapabilityCall {
  nodeId: string;
  alias: string;
  pkgKey: string;
  providerPackId: string;
  exportKey: string;
  fullRef: string;
  stub?: CapabilityExportStub;
  withBlock?: string;
}

export function resolveCapabilityRef(
  importPath: string,
  capabilities?: Record<string, CapabilityPackageStub>,
): { pkgKey: string; providerPackId: string; exportKey: string; fullRef: string; stub?: CapabilityExportStub } | null {
  const clean = importPath.trim();
  if (!clean) return null;
  if (capabilities) {
    for (const [pkgKey, pkgStub] of Object.entries(capabilities)) {
      const prefix = `${pkgKey}/`;
      if (clean.startsWith(prefix)) {
        const exportKey = clean.slice(prefix.length);
        if (exportKey) {
          return {
            pkgKey,
            providerPackId: pkgStub.pack_id || pkgKey,
            exportKey,
            fullRef: `${pkgKey}/${exportKey}`,
            stub: pkgStub.exports?.[exportKey],
          };
        }
      }
    }
  }
  if (clean.startsWith('@')) {
    const parts = clean.split('/');
    if (parts.length >= 3 && parts[0].length > 1 && parts[1].length > 0) {
      const pkgKey = `${parts[0]}/${parts[1]}`;
      const exportKey = parts.slice(2).join('/');
      return { pkgKey, providerPackId: pkgKey, exportKey, fullRef: `${pkgKey}/${exportKey}` };
    }
  }
  return null;
}

export function collectCapabilityImportCompletions(moduleConfig?: FlowLangModuleConfig): FlowLangCompletionItem[] {
  const caps = moduleConfig?.capabilities;
  if (!caps) return [];
  const items: FlowLangCompletionItem[] = [];
  for (const pkgName of Object.keys(caps).sort()) {
    const pkgStub = caps[pkgName];
    for (const exportKey of Object.keys(pkgStub.exports ?? {}).sort()) {
      const label = `${pkgName}/${exportKey}`;
      items.push({
        label,
        kind: 'module',
        detail: CAPABILITY_STUB_DETAIL_TAG,
        insert_text: label,
      });
    }
  }
  return items;
}

export function collectImportedCapabilityAliasCompletions(
  flowSource?: string,
  moduleConfig?: FlowLangModuleConfig,
): FlowLangCompletionItem[] {
  if (!flowSource) return [];
  const items: FlowLangCompletionItem[] = [];
  for (const m of flowSource.matchAll(/import\s+([a-zA-Z_][a-zA-Z0-9_]*)\s+from\s+"([^"]+)"/g)) {
    const [, alias, rawPath] = m;
    const resolved = resolveCapabilityRef(rawPath, moduleConfig?.capabilities);
    if (!resolved) continue;
    const summary = resolved.stub?.summary ? ` · ${resolved.stub.summary}` : '';
    items.push({
      label: alias,
      kind: 'module',
      detail: `${CAPABILITY_STUB_DETAIL_TAG} · ${resolved.fullRef}${summary}`,
      insert_text: alias,
    });
  }
  return items;
}

export function extractReferencedCapabilities(
  flowSource: string,
  moduleConfig?: FlowLangModuleConfig,
): ReferencedCapabilityCall[] {
  const aliasMap = new Map<string, ReturnType<typeof resolveCapabilityRef>>();
  for (const m of flowSource.matchAll(/import\s+([a-zA-Z_][a-zA-Z0-9_]*)\s+from\s+"([^"]+)"/g)) {
    const resolved = resolveCapabilityRef(m[2], moduleConfig?.capabilities);
    if (resolved) aliasMap.set(m[1], resolved);
  }
  if (aliasMap.size === 0) return [];

  const calls: ReferencedCapabilityCall[] = [];
  const useRe = /\buse\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*=\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*\{([^}]*(?:\{[^}]*\}[^}]*)*)\}/g;
  for (const m of flowSource.matchAll(useRe)) {
    const [, nodeId, alias, body] = m;
    const resolved = aliasMap.get(alias);
    if (!resolved) continue;
    const withMatch = body.match(/\bwith\s*\{([^}]*)\}/);
    calls.push({
      nodeId,
      alias,
      pkgKey: resolved.pkgKey,
      providerPackId: resolved.providerPackId,
      exportKey: resolved.exportKey,
      fullRef: resolved.fullRef,
      stub: resolved.stub,
      withBlock: withMatch?.[1],
    });
  }
  if (calls.length === 0) {
    for (const [alias, resolved] of aliasMap.entries()) {
      if (!resolved) continue;
      calls.push({
        nodeId: alias,
        alias,
        pkgKey: resolved.pkgKey,
        providerPackId: resolved.providerPackId,
        exportKey: resolved.exportKey,
        fullRef: resolved.fullRef,
        stub: resolved.stub,
      });
    }
  }
  return calls;
}

export function resolveCapabilityPreviewInputs(
  call: ReferencedCapabilityCall,
  flowInputs: Record<string, unknown>,
): Record<string, unknown> {
  if (!call.withBlock?.trim()) return { ...flowInputs };
  const resolved: Record<string, unknown> = {};
  for (const m of call.withBlock.matchAll(/([a-zA-Z_][a-zA-Z0-9_]*)\s*:\s*([^,\n}]+)/g)) {
    const key = m[1].trim();
    const expr = m[2].trim();
    if (expr.startsWith('input.')) {
      const field = expr.slice('input.'.length).trim();
      if (field in flowInputs) resolved[key] = flowInputs[field];
    } else if ((expr.startsWith('"') && expr.endsWith('"')) || (expr.startsWith("'") && expr.endsWith("'"))) {
      resolved[key] = expr.slice(1, -1);
    } else if (expr === 'true' || expr === 'false') {
      resolved[key] = expr === 'true';
    } else if (/^-?\d+(?:\.\d+)?$/.test(expr)) {
      resolved[key] = Number(expr);
    } else if (key in flowInputs) {
      resolved[key] = flowInputs[key];
    }
  }
  return Object.keys(resolved).length > 0 ? resolved : { ...flowInputs };
}

export function buildDefaultCapabilityMocks(moduleConfig?: FlowLangModuleConfig): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [pkgKey, pkgStub] of Object.entries(moduleConfig?.capabilities ?? {})) {
    for (const [exportKey, exp] of Object.entries(pkgStub.exports ?? {})) {
      if (exp.example_mock !== undefined) {
        out[`${pkgKey}/${exportKey}`] = exp.example_mock;
      }
    }
  }
  return out;
}

const FORBIDDEN_SOURCE_KEYS = new Set([
  'source', 'sources', 'flow_source', 'flow_sources', 'api_source', 'api_sources',
  'fn_source', 'fn_sources', 'files', 'code', 'raw_source', 'archive_base64',
  'secrets', 'credentials', 'vendor_dir',
]);

export function validateZeroSourceStub(raw: unknown): CapabilityPackageStub {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    throw new Error('无效的契约存根响应格式');
  }
  const obj = raw as Record<string, unknown>;
  for (const key of Object.keys(obj)) {
    if (FORBIDDEN_SOURCE_KEYS.has(key.toLowerCase())) {
      throw new Error(`安全校验拦截：契约存根禁止包含源码或敏感字段 "${key}"`);
    }
  }
  const packId = typeof obj.pack_id === 'string' ? obj.pack_id.trim() : '';
  if (!packId) throw new Error('契约存根缺少 pack_id');
  if (!obj.exports || typeof obj.exports !== 'object' || Array.isArray(obj.exports)) {
    throw new Error('契约存根缺少 exports 声明');
  }
  const exportsMap: Record<string, CapabilityExportStub> = {};
  for (const [ek, rawExp] of Object.entries(obj.exports as Record<string, unknown>)) {
    if (!rawExp || typeof rawExp !== 'object' || Array.isArray(rawExp)) continue;
    const exp = rawExp as Record<string, unknown>;
    for (const k of Object.keys(exp)) {
      if (FORBIDDEN_SOURCE_KEYS.has(k.toLowerCase())) {
        throw new Error(`安全校验拦截：导出项 "${ek}" 禁止包含源码字段 "${k}"`);
      }
    }
    const effect = typeof exp.effect === 'string' && exp.effect.trim() ? exp.effect.trim().toLowerCase() : 'read';
    if (effect !== 'read') {
      throw new Error(`能力导出 "${ek}" 声明了非法副作用 "${effect}"（仅允许 read）`);
    }
    exportsMap[ek] = {
      effect: 'read',
      ...(exp.inputs && typeof exp.inputs === 'object' ? { inputs: exp.inputs as CapabilityExportStub['inputs'] } : {}),
      ...(exp.output && typeof exp.output === 'object' ? { output: exp.output as CapabilityExportStub['output'] } : {}),
      ...(typeof exp.output_type === 'string' ? { output_type: exp.output_type } : {}),
      worst_case_read_calls: Number(exp.worst_case_read_calls ?? 0),
      ...(typeof exp.deprecated === 'string' ? { deprecated: exp.deprecated } : {}),
      ...(typeof exp.summary === 'string' ? { summary: exp.summary } : {}),
      ...(exp.example_mock !== undefined ? { example_mock: exp.example_mock } : {}),
    };
  }
  return {
    pack_id: packId,
    ...(typeof obj.version === 'string' ? { version: obj.version } : {}),
    ...(typeof obj.bundle_sha256 === 'string' ? { bundle_sha256: obj.bundle_sha256 } : {}),
    ...(typeof obj.exported_contract_sha256 === 'string' ? { exported_contract_sha256: obj.exported_contract_sha256 } : {}),
    exports: exportsMap,
  };
}

export function parseCapabilityStubJson(rawJson: string): CapabilityPackageStub {
  let parsed: unknown;
  try {
    parsed = JSON.parse(rawJson);
  } catch (err) {
    throw new Error(`契约存根 JSON 解析失败: ${(err as Error).message}`);
  }
  return validateZeroSourceStub(parsed);
}

