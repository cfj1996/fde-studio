import { parseCapabilityStubJson, validateZeroSourceStub } from '../flowLangCapabilityHelpers';
import type { CapabilityPackageStub } from '../flowLangTypes';

export { parseCapabilityStubJson, validateZeroSourceStub };

export type HubCapabilityPreviewEnv = 'test' | 'staging';

export interface CapabilityStubClientOptions {
  fetchImpl?: typeof fetch;
}

export interface HubCapabilityPreviewRequest {
  consumer_pack_id: string;
  provider_pack_id: string;
  export_key: string;
  env_id: HubCapabilityPreviewEnv;
  inputs: Record<string, unknown>;
}

export interface HubCapabilityPreviewResponse {
  ok: boolean;
  provider_pack_id: string;
  provider_version?: string;
  export_key: string;
  env_id: HubCapabilityPreviewEnv;
  output: unknown;
}

export class CapabilityStubError extends Error {
  readonly code: string;
  readonly status: number;

  constructor(message: string, code = 'capability_stub_error', status = 400) {
    super(message);
    this.name = 'CapabilityStubError';
    this.code = code;
    this.status = status;
  }
}

function normalizeBaseUrl(hubUrl: string): string {
  const base = hubUrl.trim().replace(/\/+$/, '');
  if (!base) throw new CapabilityStubError('Hub 地址不能为空', 'invalid_hub_url', 400);
  return base;
}

function requireToken(token: string): string {
  const clean = token.trim();
  if (!clean) throw new CapabilityStubError('缺少 Hub 访问令牌，请先登录', 'unauthorized', 401);
  return clean;
}

function resolveFetch(opts?: CapabilityStubClientOptions): typeof fetch {
  const fn = opts?.fetchImpl ?? (typeof fetch === 'function' ? fetch : undefined);
  if (!fn) throw new CapabilityStubError('当前环境不可用 fetch', 'fetch_unavailable', 500);
  return fn;
}

async function parseErrorResponse(resp: Response, fallbackMap: Record<number, string>): Promise<CapabilityStubError> {
  const body = (await resp.json().catch(() => null)) as {
    error?: { code?: string; message?: string } | string;
    code?: string;
    message?: string;
  } | null;
  const code =
    typeof body?.error === 'object' && body.error?.code
      ? body.error.code
      : (body?.code || `http_${resp.status}`);
  const msg =
    (typeof body?.error === 'object' && body.error?.message) ||
    (typeof body?.error === 'string' && body.error) ||
    body?.message ||
    fallbackMap[resp.status] ||
    `Hub 请求失败 (HTTP ${resp.status})`;
  return new CapabilityStubError(msg, code, resp.status);
}

export async function fetchHubContractStub(
  hubUrl: string,
  token: string,
  packId: string,
  version: string,
  opts?: CapabilityStubClientOptions,
): Promise<CapabilityPackageStub> {
  const base = normalizeBaseUrl(hubUrl);
  const bearer = requireToken(token);
  const pid = packId.trim();
  const ver = version.trim();
  if (!pid || !ver) throw new CapabilityStubError('packId 与 version 不能为空', 'invalid_input', 400);
  const fetchFn = resolveFetch(opts);
  const url = `${base}/control/v2/bizruntime/packs/${encodeURIComponent(pid)}/versions/${encodeURIComponent(ver)}/contract-stub`;
  const resp = await fetchFn(url, {
    method: 'GET',
    headers: { Authorization: `Bearer ${bearer}`, Accept: 'application/json' },
  });
  if (!resp.ok) {
    throw await parseErrorResponse(resp, {
      401: '登录已过期或令牌无效，请重新登录 Hub (401)',
      403: '无权拉取该能力包的契约存根 (403)',
      409: '目标能力包版本状态冲突或未发布契约存根 (409)',
    });
  }
  try {
    return validateZeroSourceStub(await resp.json());
  } catch (err) {
    throw new CapabilityStubError(err instanceof Error ? err.message : String(err), 'source_leak_forbidden', 422);
  }
}

export async function previewHubCapability(
  hubUrl: string,
  token: string,
  req: HubCapabilityPreviewRequest,
  opts?: CapabilityStubClientOptions,
): Promise<HubCapabilityPreviewResponse> {
  const envRaw = String((req as { env_id?: unknown }).env_id ?? '').trim().toLowerCase();
  if (envRaw !== 'test' && envRaw !== 'staging') {
    throw new CapabilityStubError(
      envRaw === 'prod'
        ? '禁止在生产环境 (prod) 执行能力测试代理，仅允许 test 或 staging 环境'
        : `不支持的预览环境 "${envRaw}"，仅允许 test 或 staging`,
      'prod_preview_forbidden',
      403,
    );
  }
  const base = normalizeBaseUrl(hubUrl);
  const bearer = requireToken(token);
  if (!req.provider_pack_id.trim() || !req.export_key.trim()) {
    throw new CapabilityStubError('provider_pack_id 与 export_key 不能为空', 'invalid_input', 400);
  }
  const fetchFn = resolveFetch(opts);
  const resp = await fetchFn(`${base}/api/v2/bizruntime/capability-preview`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${bearer}`, 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify({
      consumer_pack_id: req.consumer_pack_id.trim() || 'local-draft',
      provider_pack_id: req.provider_pack_id.trim(),
      export_key: req.export_key.trim(),
      env_id: envRaw,
      inputs: req.inputs ?? {},
    }),
  });
  if (!resp.ok) {
    throw await parseErrorResponse(resp, {
      401: '登录已过期或令牌无效，无法调用 Hub 测试代理 (401)',
      403: '无权调用该能力的非生产测试代理，或目标环境被禁止 (403)',
      409: '目标能力在当前测试环境未激活或版本冲突 (409)',
    });
  }
  const data = (await resp.json()) as Partial<HubCapabilityPreviewResponse>;
  if (!data.ok) throw new CapabilityStubError('Hub 能力预览未返回成功结果', 'preview_failed', 500);
  return {
    ok: true,
    provider_pack_id: data.provider_pack_id || req.provider_pack_id,
    provider_version: data.provider_version,
    export_key: data.export_key || req.export_key,
    env_id: envRaw,
    output: data.output,
  };
}
