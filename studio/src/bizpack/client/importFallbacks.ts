import type {
  BizOperationDraft,
  BizRequestDraft,
  ImportDraftBundle,
  ScopeItem,
  SimulateTurnResponse,
} from '../bizPackStudioTypes';

const SENSITIVE_HEADERS = new Set(['authorization', 'cookie', 'x-c3-token', 'x-api-key', 'x-auth-token']);

function makeImportedPair(
  prefix: string,
  method: BizRequestDraft['method'],
  path: string,
  title: string,
): [BizRequestDraft, BizOperationDraft] {
  const slug = path.replace(/[^a-z0-9]+/gi, '_').replace(/^_|_$/g, '') || `${prefix}_req`;
  const isWrite = method !== 'GET';
  const reqId = `${prefix}.${slug}`;
  return [
    { id: reqId, effect: isWrite ? 'write' : 'read', method, path, contentType: isWrite ? 'json' : undefined, evidence: [] },
    {
      id: `op.${slug}`, object: 'mall.product', role: isWrite ? 'action' : 'query', aspect: slug,
      title, whenToUse: title, permissionKeys: [], confirm: isWrite ? 'required' : 'none',
      commitMode: 'direct', commitCall: reqId, rules: [], evidence: [],
    },
  ];
}

export function parseRoutesFallback(content: string): ScopeItem[] {
  const trimmed = content.trim();
  if (!trimmed) return [];
  try {
    const parsed = JSON.parse(trimmed) as Array<{ id?: string; name?: string; title?: string; path?: string }>;
    if (Array.isArray(parsed)) {
      return parsed.map((r, i) => ({
        id: r.id || `route_${i + 1}`,
        menu: r.title || r.name || r.path || `菜单 ${i + 1}`,
        path: r.path || `/admin/menu-${i + 1}`,
        status: 'in_scope',
        phase: 1,
        objectIds: [],
      }));
    }
  } catch { /* fallback to regex */ }
  return [...trimmed.matchAll(/path['":\s]+['"]([^'"]+)['"]/g)].map((m, i) => ({
    id: `route_${i + 1}`,
    menu: m[1].replace(/^\/+/, '').replace(/\//g, ' / ') || `菜单 ${i + 1}`,
    path: m[1],
    status: 'in_scope',
    phase: 1,
    objectIds: [],
  }));
}

export function parseOpenApiFallback(content: string): ImportDraftBundle {
  const requests: BizRequestDraft[] = [];
  const operations: BizOperationDraft[] = [];
  const warnings: string[] = [];
  try {
    const doc = JSON.parse(content) as { paths?: Record<string, Record<string, { operationId?: string; summary?: string }>> };
    for (const [path, methods] of Object.entries(doc.paths ?? {})) {
      for (const [rawMethod, spec] of Object.entries(methods)) {
        const method = rawMethod.toUpperCase() as BizRequestDraft['method'];
        if (!['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].includes(method)) continue;
        const [req, op] = makeImportedPair('openapi', method, path, spec.summary || `${method} ${path}`);
        if (spec.operationId) op.id = `op.${spec.operationId}`;
        requests.push(req);
        operations.push(op);
      }
    }
  } catch {
    warnings.push('未能解析为标准 JSON，请粘贴有效的 OpenAPI 3 / Swagger JSON');
  }
  return { sourceFormat: 'openapi', requests, operations, strippedHeaders: [], warnings };
}

export function parseHarOrCurlFallback(content: string): ImportDraftBundle {
  const trimmed = content.trim();
  const stripped = new Set<string>();
  const requests: BizRequestDraft[] = [];
  const operations: BizOperationDraft[] = [];
  if (trimmed.startsWith('{')) {
    try {
      const har = JSON.parse(trimmed) as { log?: { entries?: Array<{ request?: { method?: string; url?: string; headers?: Array<{ name: string }> } }> } };
      for (const entry of har.log?.entries ?? []) {
        const r = entry.request;
        if (!r?.url) continue;
        for (const h of r.headers ?? []) {
          if (SENSITIVE_HEADERS.has(h.name.toLowerCase())) stripped.add(h.name);
        }
        const path = new URL(r.url, 'http://placeholder.local').pathname;
        const method = ((r.method || 'GET').toUpperCase()) as BizRequestDraft['method'];
        const [req, op] = makeImportedPair('har', method, path, `${method} ${path}`);
        requests.push(req);
        operations.push(op);
      }
      return { sourceFormat: 'har', requests, operations, strippedHeaders: [...stripped], warnings: [] };
    } catch {
      return { sourceFormat: 'har', requests: [], operations: [], strippedHeaders: [], warnings: ['HAR JSON 格式无效'] };
    }
  }
  for (const hm of trimmed.matchAll(/(?:-H|--header)\s+['"]([^:'"]+):/gi)) {
    if (SENSITIVE_HEADERS.has(hm[1].trim().toLowerCase())) stripped.add(hm[1].trim());
  }
  const methodMatch = trimmed.match(/(?:-X|--request)\s+(GET|POST|PUT|PATCH|DELETE)/i);
  const urlMatch = trimmed.match(/https?:\/\/[^\s'"]+|['"](\/[^\s'"]+)['"]/i);
  const method = ((methodMatch?.[1] || (trimmed.includes('-d ') || trimmed.includes('--data') ? 'POST' : 'GET')).toUpperCase()) as BizRequestDraft['method'];
  const rawUrl = urlMatch ? (urlMatch[1] || urlMatch[0]) : '/admin/custom/action';
  const path = rawUrl.startsWith('http') ? new URL(rawUrl).pathname : rawUrl;
  const [req, op] = makeImportedPair('curl', method, path, `${method} ${path}`);
  return { sourceFormat: 'curl', requests: [req], operations: [op], strippedHeaders: [...stripped], warnings: [] };
}

export interface RawSimResponse {
  session_id: string;
  reply: string;
  a2ui_form?: {
    draft_id?: string; revision?: number; preferred_surface?: string; submit_action?: string; title?: string;
    sections?: Array<{
      op_id?: string; aspect: string; title: string; preferred_surface?: string;
      layout?: import('@fde/a2ui-kit').UILayoutGroup[];
      missing?: string[];
      rule_errors?: import('@fde/a2ui-kit').A2UIRuleError[];
      legacy_pages?: import('@fde/a2ui-kit').UILegacyPageLink[];
      fields?: Array<string | import('@fde/a2ui-kit').A2UIField>;
    }>;
  };
  a2ui_view?: import('@fde/a2ui-kit').A2UIView;
  confirm?: {
    confirm_token: string; title?: string; summary_title?: string;
    diffs?: Array<{ field: string; before: string; after: string }>;
    rows?: Array<{ field: string; label?: string; before?: string; after?: string }>;
  };
  execution_report?: {
    status: string; http_calls?: string[]; readback_ok?: boolean;
    steps?: Array<{ aspect: string; op_id: string; status: string; readback_verified?: boolean; error?: string }>;
  };
  trace?: SimulateTurnResponse['trace'];
}

export function normalizeSimulateTurnResponse(raw: RawSimResponse): SimulateTurnResponse {
  const a2ui_form = raw.a2ui_form ? {
    draft_id: raw.a2ui_form.draft_id,
    preferred_surface: raw.a2ui_form.preferred_surface,
    title: raw.a2ui_form.title || raw.a2ui_form.sections?.[0]?.title || '运营模拟表单',
    sections: (raw.a2ui_form.sections ?? []).map((sec) => ({
      aspect: sec.aspect,
      title: sec.title,
      fields: (sec.fields ?? []).map((f) => (typeof f === 'string' ? f : (f.label || f.name || ''))),
    })),
  } : undefined;

  const raw_a2ui_form: import('@fde/a2ui-kit').A2UIForm | undefined = raw.a2ui_form ? {
    draft_id: raw.a2ui_form.draft_id || 'sim_draft',
    revision: raw.a2ui_form.revision ?? 1,
    preferred_surface: raw.a2ui_form.preferred_surface || 'side_panel',
    submit_action: raw.a2ui_form.submit_action || 'finish_draft',
    sections: (raw.a2ui_form.sections ?? []).map((sec) => ({
      op_id: sec.op_id || `sim.${sec.aspect}`,
      aspect: sec.aspect,
      title: sec.title,
      preferred_surface: sec.preferred_surface || raw.a2ui_form?.preferred_surface || 'side_panel',
      layout: sec.layout,
      missing: sec.missing ?? [],
      rule_errors: sec.rule_errors ?? [],
      legacy_pages: sec.legacy_pages,
      fields: (sec.fields ?? []).map((f, idx) =>
        typeof f === 'string'
          ? { name: `field_${idx}`, label: f, type: 'string', widget: 'text_input', required: false, value: '' }
          : f,
      ),
    })),
  } : undefined;

  const confirm = raw.confirm ? {
    confirm_token: raw.confirm.confirm_token,
    title: raw.confirm.title || raw.confirm.summary_title || '确认执行操作',
    diffs: Array.isArray(raw.confirm.diffs)
      ? raw.confirm.diffs
      : (raw.confirm.rows ?? []).map((r) => ({
        field: r.label ? `${r.label} (${r.field})` : r.field,
        before: r.before ?? '-',
        after: r.after ?? '-',
      })),
  } : undefined;

  const execution_report = raw.execution_report ? {
    status: (raw.execution_report.status === 'succeeded' || raw.execution_report.status === 'completed' ? 'succeeded' : 'failed') as 'succeeded' | 'failed',
    http_calls: Array.isArray(raw.execution_report.http_calls)
      ? raw.execution_report.http_calls
      : (raw.execution_report.steps ?? []).map((s) => `${s.op_id} [${s.aspect}] (${s.status}${s.error ? `: ${s.error}` : ''})`),
    readback_ok: typeof raw.execution_report.readback_ok === 'boolean'
      ? raw.execution_report.readback_ok
      : (raw.execution_report.steps ?? []).every((s) => s.readback_verified !== false),
  } : undefined;

  return {
    session_id: raw.session_id,
    reply: raw.reply,
    a2ui_form,
    raw_a2ui_form,
    a2ui_view: raw.a2ui_view,
    confirm,
    execution_report,
    trace: raw.trace ?? [],
  };
}
