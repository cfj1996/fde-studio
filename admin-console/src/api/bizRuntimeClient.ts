import type {
  AssignCandidateInput, BizAuditListResponse, BizAuditQuery, BizAuditRecord,
  BizPackSlotItem, BizRuntimeClientOptions, BizRuntimeErrorEnvelope, ConformanceReport,
  DeployEnvInput, DiffChange, KillSwitchRule, PackDiffResponse, PackEnvConfigView,
  PackEnvOverview, PackEnvRelease, PackVersionSummary, ProdEnvConfigView,
  RunConformanceInput, SavePackEnvInput, SlotMutationResponse, TenantPackSlot,
  UpsertKillSwitchInput, UpsertProdEnvInput,
} from './bizRuntimeTypes';

export class BizRuntimeApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly breakingChanges?: DiffChange[];

  constructor(code: string, message: string, status: number, breakingChanges?: DiffChange[]) {
    super(message);
    this.name = 'BizRuntimeApiError';
    this.code = code;
    this.status = status;
    this.breakingChanges = breakingChanges;
  }
}

interface DemoState {
  packs: BizPackSlotItem[];
  envs: Record<string, ProdEnvConfigView>;
  packEnvs: Record<string, PackEnvOverview[]>;
  killSwitches: KillSwitchRule[];
  audits: BizAuditRecord[];
}

function createInitialDemoState(): DemoState {
  const now = '2026-12-30T10:30:00Z';
  return {
    packs: [{
      pack_id: 'kp-mall', prod_version: '0.1.0', prev_prod_version: '0.0.9',
      candidate_version: '0.2.0', candidate_testers: ['fde_alice'],
      updated_by: 'admin@acme.com', updated_at: now,
      versions: [
        { pack_id: 'kp-mall', version: '0.2.0', bundle_sha256: '9f8e7d6c5b4a3210fedcba9876543210', security_epoch: 2, uploaded_by: 'studio-dev@acme.com', uploaded_at: now },
        { pack_id: 'kp-mall', version: '0.1.0', bundle_sha256: '1a2b3c4d5e6f708090a0b0c0d0e0f011', security_epoch: 1, uploaded_by: 'studio-dev@acme.com', uploaded_at: '2026-12-28T08:00:00Z' },
      ],
    }],
    envs: {
      'kp-mall': {
        pack_id: 'kp-mall', base_url: 'https://mall.example.com',
        allowed_hosts: ['mall.example.com', 'auth.example.com'],
        oauth_discovery_url: 'https://auth.example.com/.well-known/oauth-authorization-server',
        oauth_client_id: 'fde-hub-kp-mall', has_client_secret: true,
        permission_keys_path: '/api/permission-keys', context_defaults: { store_id: 'S001' },
        allow_private_net: false, updated_by: 'admin@acme.com', updated_at: now,
      },
    },
    packEnvs: {
      'kp-mall': [
        {
          env_id: 'test', env_class: 'test',
          config: { pack_id: 'kp-mall', env_id: 'test', env_class: 'test', base_url: 'https://test-mall.example.com', allowed_hosts: ['test-mall.example.com'], auth_mode: 'custom_header', oauth_discovery_url: '', oauth_client_id: '', has_client_secret: false, auth_header_name: 'x-c3-token', auth_prefix: '', has_tenant_secret: true, permission_keys_path: '/api/permission-keys', context_defaults: { store_id: 'S001' }, updated_by: 'dev@acme.com', updated_at: now },
          release: { pack_id: 'kp-mall', env_id: 'test', env_class: 'test', active_version: '0.2.0', prev_version: '0.1.0', candidate_version: '', candidate_testers: [], release_notes: '测试联调版', breaking_acknowledged: false, updated_by: 'dev@acme.com', updated_at: now },
        },
        {
          env_id: 'staging', env_class: 'staging',
          config: { pack_id: 'kp-mall', env_id: 'staging', env_class: 'staging', base_url: 'https://staging-mall.example.com', allowed_hosts: ['staging-mall.example.com'], auth_mode: 'oauth2_1', oauth_discovery_url: 'https://auth-staging.example.com/.well-known/oauth-authorization-server', oauth_client_id: 'fde-hub-staging', has_client_secret: true, auth_header_name: '', auth_prefix: '', has_tenant_secret: false, permission_keys_path: '/api/permission-keys', context_defaults: {}, updated_by: 'admin@acme.com', updated_at: now },
          release: { pack_id: 'kp-mall', env_id: 'staging', env_class: 'staging', active_version: '0.2.0', prev_version: '', candidate_version: '', candidate_testers: [], release_notes: '', breaking_acknowledged: false, updated_by: 'admin@acme.com', updated_at: now },
        },
        {
          env_id: 'prod', env_class: 'prod',
          config: { pack_id: 'kp-mall', env_id: 'prod', env_class: 'prod', base_url: 'https://mall.example.com', allowed_hosts: ['mall.example.com', 'auth.example.com'], auth_mode: 'oauth2_1', oauth_discovery_url: 'https://auth.example.com/.well-known/oauth-authorization-server', oauth_client_id: 'fde-hub-kp-mall', has_client_secret: true, auth_header_name: '', auth_prefix: '', has_tenant_secret: false, permission_keys_path: '/api/permission-keys', context_defaults: { store_id: 'S001' }, updated_by: 'admin@acme.com', updated_at: now },
          release: { pack_id: 'kp-mall', env_id: 'prod', env_class: 'prod', active_version: '0.1.0', prev_version: '0.0.9', candidate_version: '0.2.0', candidate_testers: ['fde_alice'], release_notes: '', breaking_acknowledged: false, updated_by: 'admin@acme.com', updated_at: now },
        },
      ],
    },
    killSwitches: [
      { pack_id: 'kp-mall', op_id: 'set_member_tier_prices', mode: 'readonly', source: 'manual', reason: '大促期间临时冻结会员等级调价写入', updated_by: 'admin@acme.com', updated_at: now },
      { pack_id: 'kp-mall', op_id: 'sync_flash_coupon', mode: 'disabled', source: 'drift_auto', reason: '上游响应结构连续 3 次漂移，自动熔断停用', updated_by: 'system:drift-guard', updated_at: now },
    ],
    audits: [
      { audit_id: 'aud_001', kind: 'WRITE_INTENT', created_at: '2026-12-30T10:15:00Z', fde_user_id: 'fde_alice', upstream_user_id: 'op_alice', pack_id: 'kp-mall', pack_version: '0.2.0', confirm_token_id: 'cfm_9a8b7c6d', op_id: 'create_product_and_tier_prices', sanitized_input: { sku_code: 'KP-2026-01', title: '有机牛奶礼盒' }, status: 'intent', readback_verified: null },
      { audit_id: 'aud_002', kind: 'WRITE_RESULT', created_at: '2026-12-30T10:15:02Z', fde_user_id: 'fde_alice', upstream_user_id: 'op_alice', pack_id: 'kp-mall', pack_version: '0.2.0', confirm_token_id: 'cfm_9a8b7c6d', op_id: 'create_product_and_tier_prices', sanitized_input: { sku_code: 'KP-2026-01', product_id: 'P-10086' }, status: 'succeeded', readback_verified: null },
      { audit_id: 'aud_003', kind: 'READBACK', created_at: '2026-12-30T10:15:03Z', fde_user_id: 'fde_alice', upstream_user_id: 'op_alice', pack_id: 'kp-mall', pack_version: '0.2.0', confirm_token_id: 'cfm_9a8b7c6d', op_id: 'create_product_and_tier_prices', sanitized_input: { product_id: 'P-10086', verified_prices: 3 }, status: 'succeeded', readback_verified: true },
    ],
  };
}

function buildDemoConformanceReport(): ConformanceReport {
  return {
    passed: true,
    checks: [
      { id: 'discovery_rfc8414', title: 'RFC 8414 发现文档与 PKCE S256', status: 'passed', duration: 18_000_000, detail: '发现元数据完整且启用 S256 与 iss 参数' },
      { id: 'authorize_pkce_redirect', title: '授权重定向与 iss 防混用校验', status: 'passed', duration: 24_000_000, detail: '返回授权码与匹配 issuer' },
      { id: 'token_exchange_replay', title: '授权码换取与防重放校验', status: 'passed', duration: 31_000_000, detail: '首次换取成功，重复提交授权码被拒绝' },
      { id: 'refresh_rotation_replay', title: 'Refresh Token 轮换与重放吊销', status: 'passed', duration: 29_000_000, detail: '旧 RT 重放已触发会话族吊销' },
      { id: 'revoke_rfc7009', title: 'RFC 7009 主动撤销接口', status: 'passed', duration: 15_000_000, detail: '撤销后访问令牌立即失效' },
      { id: 'permission_keys_contract', title: '权限点契约与上游身份映射', status: 'passed', duration: 19_000_000, detail: '返回合法 upstream_user_id 与 permission_keys' },
    ],
  };
}

export class BizRuntimeClient {
  private baseUrl: string;
  private accessToken: string | null;
  private mode: 'live' | 'demo';
  private readonly fetchImpl: typeof fetch;
  private readonly demo: DemoState;

  constructor(options: BizRuntimeClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '/hub/api').replace(/\/+$/, '');
    this.accessToken = options.accessToken ?? null;
    this.mode = options.mode ?? 'demo';
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch.bind(globalThis);
    this.demo = createInitialDemoState();
  }

  getMode(): 'live' | 'demo' { return this.mode; }

  configure(partial: { baseUrl?: string; accessToken?: string | null; mode?: 'live' | 'demo' }): void {
    if (partial.baseUrl !== undefined) this.baseUrl = partial.baseUrl.replace(/\/+$/, '');
    if (partial.accessToken !== undefined) this.accessToken = partial.accessToken;
    if (partial.mode !== undefined) this.mode = partial.mode;
  }

  private async request<T>(method: string, path: string, body: unknown, demoFn: () => T): Promise<T> {
    if (this.mode === 'demo') return demoFn();
    const headers: Record<string, string> = { Accept: 'application/json' };
    if (this.accessToken) headers.Authorization = `Bearer ${this.accessToken}`;
    const init: RequestInit = { method, headers, credentials: 'include' };
    if (body instanceof FormData) init.body = body;
    else if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    const res = await this.fetchImpl(`${this.baseUrl}${path}`, init);
    if (!res.ok) {
      const err = (await res.json().catch(() => ({}))) as BizRuntimeErrorEnvelope;
      throw new BizRuntimeApiError(
        err.error?.code ?? err.code ?? `HTTP_${res.status}`,
        err.error?.message ?? err.message ?? (res.statusText || '请求失败'),
        res.status,
        err.error?.breaking_changes,
      );
    }
    return (await res.json()) as T;
  }

  async listPacks(): Promise<BizPackSlotItem[]> {
    const res = await this.request<{ items: BizPackSlotItem[] }>('GET', '/control/v2/bizruntime/packs', undefined, () => ({ items: structuredClone(this.demo.packs) }));
    return res.items ?? [];
  }

  async uploadPack(file: File | Blob, filename = 'bundle.fdepack'): Promise<PackVersionSummary> {
    const form = new FormData();
    form.append('file', file, filename);
    return this.request<PackVersionSummary>('POST', '/control/v2/bizruntime/packs/upload', form, () => {
      const stem = filename.replace(/\.fdepack$/i, '');
      const packId = stem.split('-v')[0] || 'kp-mall';
      const version = stem.includes('-v') ? stem.split('-v')[1] : `0.${(this.demo.packs[0]?.versions.length ?? 1) + 1}.0`;
      const summary: PackVersionSummary = { pack_id: packId, version, bundle_sha256: `sha256demo${Date.now().toString(16)}`, security_epoch: 2, uploaded_by: 'admin@acme.com', uploaded_at: new Date().toISOString() };
      const existing = this.demo.packs.find((p) => p.pack_id === packId);
      if (existing) existing.versions.unshift(summary);
      else this.demo.packs.push({ pack_id: packId, prod_version: '', prev_prod_version: '', candidate_version: '', candidate_testers: [], updated_by: 'admin@acme.com', updated_at: summary.uploaded_at, versions: [summary] });
      return summary;
    });
  }

  async diffVersions(packId: string, fromVersion: string, toVersion: string): Promise<PackDiffResponse> {
    const qs = new URLSearchParams({ from: fromVersion, to: toVersion }).toString();
    return this.request<PackDiffResponse>('GET', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/diff?${qs}`, undefined, () => ({
      pack_id: packId,
      from_version: fromVersion,
      to_version: toVersion,
      changes: [
        { kind: 'operation', id: 'set_member_tier_prices', action: 'added', breaking: false, reason: '新增会员等级价批量设置写操作' },
        { kind: 'operation', id: 'create_product', action: 'modified', breaking: true, reason: '必填字段 category_id 类型由 string 变更为 int' },
      ],
    }));
  }

  async assignCandidate(packId: string, input: AssignCandidateInput): Promise<TenantPackSlot> {
    const res = await this.request<SlotMutationResponse>('PUT', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/candidate`, input, () => {
      const t = this.demo.packs.find((p) => p.pack_id === packId);
      if (!t) throw new BizRuntimeApiError('not_found', '业务包不存在', 404);
      t.candidate_version = input.version;
      t.candidate_testers = [...input.testers];
      t.updated_at = new Date().toISOString();
      return { slot: structuredClone(t) };
    });
    return res.slot;
  }

  async promoteCandidate(packId: string): Promise<TenantPackSlot> {
    const res = await this.request<SlotMutationResponse>('POST', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/promote`, {}, () => {
      const t = this.demo.packs.find((p) => p.pack_id === packId);
      if (!t || !t.candidate_version) throw new BizRuntimeApiError('no_candidate', '当前无候选版本可转正', 400);
      t.prev_prod_version = t.prod_version;
      t.prod_version = t.candidate_version;
      t.candidate_version = '';
      t.candidate_testers = [];
      t.updated_at = new Date().toISOString();
      return { slot: structuredClone(t) };
    });
    return res.slot;
  }

  async rollbackProd(packId: string): Promise<TenantPackSlot> {
    const res = await this.request<SlotMutationResponse>('POST', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/rollback`, {}, () => {
      const t = this.demo.packs.find((p) => p.pack_id === packId);
      if (!t || !t.prev_prod_version) throw new BizRuntimeApiError('no_prev_version', '无历史正式版本可回滚', 400);
      [t.prod_version, t.prev_prod_version] = [t.prev_prod_version, t.prod_version];
      t.updated_at = new Date().toISOString();
      return { slot: structuredClone(t) };
    });
    return res.slot;
  }

  async getProdEnv(packId: string): Promise<ProdEnvConfigView> {
    return this.request<ProdEnvConfigView>('GET', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/env`, undefined, () =>
      structuredClone(this.demo.envs[packId] ?? { pack_id: packId, base_url: '', allowed_hosts: [], oauth_discovery_url: '', oauth_client_id: '', has_client_secret: false, permission_keys_path: '/api/permission-keys', context_defaults: {}, allow_private_net: false, updated_by: '', updated_at: '' }),
    );
  }

  async saveProdEnv(packId: string, input: UpsertProdEnvInput): Promise<ProdEnvConfigView> {
    return this.request<ProdEnvConfigView>('PUT', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/env`, input, () => {
      const prev = this.demo.envs[packId];
      const next: ProdEnvConfigView = { pack_id: packId, base_url: input.base_url, allowed_hosts: [...input.allowed_hosts], oauth_discovery_url: input.oauth_discovery_url, oauth_client_id: input.oauth_client_id, has_client_secret: Boolean(input.oauth_client_secret?.trim()) || Boolean(prev?.has_client_secret), permission_keys_path: input.permission_keys_path || '/api/permission-keys', context_defaults: { ...(input.context_defaults ?? {}) }, allow_private_net: Boolean(input.allow_private_net), updated_by: 'admin@acme.com', updated_at: new Date().toISOString() };
      this.demo.envs[packId] = next;
      return structuredClone(next);
    });
  }

  async runConformance(packId: string, input: RunConformanceInput = {}): Promise<ConformanceReport> {
    return this.request<ConformanceReport>('POST', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/conformance`, input, () => buildDemoConformanceReport());
  }

  async listPackEnvs(packId: string): Promise<PackEnvOverview[]> {
    const res = await this.request<{ envs: PackEnvOverview[] }>('GET', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/envs`, undefined, () => {
      const existing = this.demo.packEnvs[packId];
      if (existing) return { envs: structuredClone(existing) };
      const mk = (id: 'test' | 'staging' | 'prod'): PackEnvOverview => ({
        env_id: id, env_class: id,
        config: { pack_id: packId, env_id: id, env_class: id, base_url: '', allowed_hosts: [], auth_mode: 'oauth2_1', oauth_discovery_url: '', oauth_client_id: '', has_client_secret: false, auth_header_name: '', auth_prefix: '', has_tenant_secret: false, permission_keys_path: '/api/permission-keys', context_defaults: {}, updated_by: '', updated_at: '' },
        release: { pack_id: packId, env_id: id, env_class: id, active_version: '', prev_version: '', candidate_version: '', candidate_testers: [], release_notes: '', breaking_acknowledged: false, updated_by: '', updated_at: '' },
      });
      this.demo.packEnvs[packId] = [mk('test'), mk('staging'), mk('prod')];
      return { envs: structuredClone(this.demo.packEnvs[packId]) };
    });
    return res.envs ?? [];
  }

  async savePackEnv(packId: string, envId: string, input: SavePackEnvInput): Promise<PackEnvConfigView> {
    return this.request<PackEnvConfigView>('PUT', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/envs/${encodeURIComponent(envId)}`, input, () => {
      const list = this.demo.packEnvs[packId] ?? [];
      const item = list.find((e) => e.env_id === envId);
      const now = new Date().toISOString();
      const next: PackEnvConfigView = {
        pack_id: packId, env_id: envId, env_class: input.env_class ?? (envId === 'prod' ? 'prod' : envId === 'staging' ? 'staging' : 'test'),
        base_url: input.base_url, allowed_hosts: [...input.allowed_hosts], auth_mode: input.auth_mode,
        oauth_discovery_url: input.oauth_discovery_url ?? '', oauth_client_id: input.oauth_client_id ?? '',
        has_client_secret: Boolean(input.oauth_client_secret?.trim()) || Boolean(item?.config.has_client_secret),
        auth_header_name: input.auth_header_name ?? '', auth_prefix: input.auth_prefix ?? '',
        has_tenant_secret: Boolean(input.tenant_secret?.trim()) || Boolean(item?.config.has_tenant_secret),
        permission_keys_path: input.permission_keys_path || '/api/permission-keys',
        context_defaults: { ...(input.context_defaults ?? {}) }, updated_by: 'admin@acme.com', updated_at: now,
      };
      if (item) item.config = next;
      return structuredClone(next);
    });
  }

  async deployPackEnv(packId: string, envId: string, input: DeployEnvInput): Promise<PackEnvRelease> {
    const res = await this.request<{ release: PackEnvRelease }>('POST', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/envs/${encodeURIComponent(envId)}/deploy`, input, () => {
      if (envId === 'prod' && input.version.includes('-')) {
        throw new BizRuntimeApiError('prerelease_forbidden_in_prod', '非生产版本禁止发布到生产环境', 400);
      }
      const list = this.demo.packEnvs[packId] ?? [];
      const item = list.find((e) => e.env_id === envId);
      const now = new Date().toISOString();
      if (!item) throw new BizRuntimeApiError('not_found', '目标环境不存在', 404);
      if (input.candidate_only) {
        item.release.candidate_version = input.version;
        item.release.candidate_testers = [...(input.candidate_testers ?? [])];
      } else {
        if (item.release.active_version && item.release.active_version !== input.version) {
          item.release.prev_version = item.release.active_version;
        }
        item.release.active_version = input.version;
      }
      item.release.release_notes = input.release_notes ?? '';
      item.release.updated_at = now;
      if (envId === 'prod') {
        const pack = this.demo.packs.find((p) => p.pack_id === packId);
        if (pack) {
          pack.prod_version = item.release.active_version;
          pack.prev_prod_version = item.release.prev_version;
        }
      }
      return { release: structuredClone(item.release) };
    });
    return res.release;
  }

  async rollbackPackEnv(packId: string, envId: string): Promise<PackEnvRelease> {
    const res = await this.request<{ release: PackEnvRelease }>('POST', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/envs/${encodeURIComponent(envId)}/rollback`, {}, () => {
      const list = this.demo.packEnvs[packId] ?? [];
      const item = list.find((e) => e.env_id === envId);
      if (!item || !item.release.prev_version) throw new BizRuntimeApiError('no_prev_version', '该环境无上一版本可回滚', 400);
      [item.release.active_version, item.release.prev_version] = [item.release.prev_version, item.release.active_version];
      item.release.updated_at = new Date().toISOString();
      return { release: structuredClone(item.release) };
    });
    return res.release;
  }

  async listKillSwitches(packId?: string): Promise<KillSwitchRule[]> {
    const qs = packId ? `?pack_id=${encodeURIComponent(packId)}` : '';
    const res = await this.request<{ items: KillSwitchRule[] }>('GET', `/control/v2/bizruntime/kill-switches${qs}`, undefined, () => ({
      items: structuredClone(packId ? this.demo.killSwitches.filter((k) => k.pack_id === packId) : this.demo.killSwitches),
    }));
    return res.items ?? [];
  }

  async upsertKillSwitch(input: UpsertKillSwitchInput): Promise<KillSwitchRule> {
    const res = await this.request<{ rule: KillSwitchRule }>('PUT', '/control/v2/bizruntime/kill-switches', input, () => {
      const opId = (input.op_id ?? '').trim();
      const rule: KillSwitchRule = { pack_id: input.pack_id, op_id: opId, mode: input.mode, source: 'manual', reason: input.reason, updated_by: 'admin@acme.com', updated_at: new Date().toISOString() };
      const idx = this.demo.killSwitches.findIndex((k) => k.pack_id === input.pack_id && k.op_id === opId);
      if (idx >= 0) this.demo.killSwitches[idx] = rule;
      else this.demo.killSwitches.unshift(rule);
      return { rule: structuredClone(rule) };
    });
    return res.rule;
  }

  async deleteKillSwitch(packId: string, opId = ''): Promise<{ deleted: boolean }> {
    const qs = new URLSearchParams({ pack_id: packId, op_id: opId }).toString();
    return this.request<{ deleted: boolean }>('DELETE', `/control/v2/bizruntime/kill-switches?${qs}`, undefined, () => {
      this.demo.killSwitches = this.demo.killSwitches.filter((k) => !(k.pack_id === packId && k.op_id === opId));
      return { deleted: true };
    });
  }

  async queryAudit(query: BizAuditQuery = {}): Promise<BizAuditListResponse> {
    const params = new URLSearchParams();
    (['pack_id', 'fde_user_id', 'op_id', 'kind'] as const).forEach((k) => { if (query[k]) params.set(k, String(query[k])); });
    if (query.limit !== undefined) params.set('limit', String(query.limit));
    if (query.offset !== undefined) params.set('offset', String(query.offset));
    const qs = params.toString() ? `?${params.toString()}` : '';
    return this.request<BizAuditListResponse>('GET', `/control/v2/bizruntime/audit${qs}`, undefined, () => {
      const items = this.demo.audits.filter((r) =>
        (!query.pack_id || r.pack_id === query.pack_id) &&
        (!query.fde_user_id || r.fde_user_id.includes(query.fde_user_id)) &&
        (!query.op_id || r.op_id.includes(query.op_id)) &&
        (!query.kind || r.kind === query.kind),
      );
      return { items: structuredClone(items), total: items.length };
    });
  }
}

export function createBizRuntimeClient(options?: BizRuntimeClientOptions): BizRuntimeClient {
  return new BizRuntimeClient(options);
}
