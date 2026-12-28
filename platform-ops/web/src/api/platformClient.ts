import type {
  ApiMode,
  CircuitBreakerStatus,
  CreateProviderRequest,
  LLMProvider,
  OfficialPackRelease,
  ProviderHealth,
  ProvisionTenantRequest,
  ProvisionTenantResponse,
  PublishPackRequest,
  RotateKeyResponse,
  RoutingPolicy,
  Tenant,
  TenantAdminInvite,
  TenantPackEntitlement,
  TenantUsageSummary,
  UpdateProviderRequest,
  UpdateTenantRequest,
  UsageSummaryResponse,
  VendorAuditLog,
  VendorRole,
} from '../types/platform';
import { maskSecret } from '../utils/masking';
import { getRolePermissions } from '../utils/rbac';
import { createDemoSeedState, type DemoStoreState } from './demoData';

export interface PlatformClientOptions {
  mode?: ApiMode;
  baseUrl?: string;
  role?: VendorRole;
  operator?: string;
  token?: string;
}

export class PlatformApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(message: string, status = 500, code = 'PLATFORM_API_ERROR') {
    super(message);
    this.name = 'PlatformApiError';
    this.status = status;
    this.code = code;
  }
}

type RawAdminInviteResponse =
  | TenantAdminInvite
  | {
      invite: {
        invite_id: string;
        tenant_id: string;
        email: string;
        role?: string;
        status?: 'pending' | 'accepted' | 'expired';
        expires_at: string;
      };
      invite_token?: string;
      invite_url: string;
    };

function normalizeAdminInvite(raw?: RawAdminInviteResponse | null): TenantAdminInvite | null {
  if (!raw) return null;
  if ('invite' in raw && raw.invite) {
    return {
      invite_id: raw.invite.invite_id,
      tenant_id: raw.invite.tenant_id,
      email: raw.invite.email,
      role: 'enterprise_admin',
      invite_url: raw.invite_url,
      status: raw.invite.status ?? 'pending',
      expires_at: raw.invite.expires_at,
    };
  }
  return raw as TenantAdminInvite;
}

export function computeCircuitBreaker(
  dailyTokens: number,
  dailyTokenLimit: number,
  dailySpend: number,
  dailyBudget: number,
  monthlySpend: number,
  monthlyBudget: number,
): CircuitBreakerStatus {
  const dailySpendRatio = dailyBudget > 0 ? dailySpend / dailyBudget : 0;
  const monthlySpendRatio = monthlyBudget > 0 ? monthlySpend / monthlyBudget : 0;
  const dailyTokenRatio = dailyTokenLimit > 0 ? dailyTokens / dailyTokenLimit : 0;
  const maxRatio = Math.max(dailySpendRatio, monthlySpendRatio, dailyTokenRatio);

  if (maxRatio >= 1) {
    return 'TRIPPED_HARD_CUTOFF';
  }
  if (maxRatio >= 0.8) {
    return 'NEAR_LIMIT';
  }
  return 'OK';
}

function sanitizeProviderRecord(raw: Partial<LLMProvider> & Record<string, unknown>): LLMProvider {
  const masked =
    typeof raw.masked_api_key === 'string' && raw.masked_api_key.length > 0
      ? raw.masked_api_key
      : '***';
  return {
    id: String(raw.id ?? ''),
    name: String(raw.name ?? ''),
    vendor: (raw.vendor as LLMProvider['vendor']) ?? 'openai',
    base_url: String(raw.base_url ?? ''),
    model: String(raw.model ?? ''),
    tier: (raw.tier as LLMProvider['tier']) ?? 'strong',
    priority: Number(raw.priority ?? 1),
    masked_api_key: masked,
    key_version: Number(raw.key_version ?? 1),
    input_cost_per_1k: Number(raw.input_cost_per_1k ?? 0),
    output_cost_per_1k: Number(raw.output_cost_per_1k ?? 0),
    enabled: Boolean(raw.enabled ?? true),
    tenant_owner_id: raw.tenant_owner_id ? String(raw.tenant_owner_id) : undefined,
  };
}

export class PlatformApiClient {
  private mode: ApiMode;
  private baseUrl: string;
  private role: VendorRole;
  private operator: string;
  private token: string;
  private demo: DemoStoreState;

  constructor(options: PlatformClientOptions = {}) {
    this.mode = options.mode ?? 'demo';
    this.baseUrl = (options.baseUrl ?? '/ops/api').replace(/\/$/, '');
    this.role = options.role ?? 'vendor_super_admin';
    this.operator = options.operator ?? 'ops-admin@vendor.io';
    this.token = options.token ?? '';
    this.demo = createDemoSeedState();
  }

  getMode(): ApiMode {
    return this.mode;
  }

  setMode(mode: ApiMode): void {
    this.mode = mode;
  }

  getRole(): VendorRole {
    return this.role;
  }

  setRole(role: VendorRole): void {
    this.role = role;
  }

  getOperator(): string {
    return this.operator;
  }

  setOperator(operator: string): void {
    this.operator = operator;
  }

  setToken(token: string): void {
    this.token = token;
  }

  getToken(): string {
    return this.token;
  }

  private assertPermission(allowed: boolean, actionName: string): void {
    if (!allowed) {
      this.appendDemoAudit(
        actionName,
        'tenant',
        'rbac-guard',
        `角色 ${this.role} 无权执行 ${actionName}`,
        'denied',
      );
      throw new PlatformApiError(
        `权限不足：角色 ${this.role} 禁止执行该操作 (${actionName})`,
        403,
        'FORBIDDEN_VENDOR_ROLE',
      );
    }
  }

  private appendDemoAudit(
    action: string,
    resourceType: VendorAuditLog['resource_type'],
    resourceId: string,
    summary: string,
    result: 'success' | 'denied' = 'success',
  ): void {
    this.demo.sequence += 1;
    this.demo.auditLogs.unshift({
      id: `aud-${this.demo.sequence}`,
      timestamp: new Date().toISOString(),
      operator: this.operator,
      role: this.role,
      action,
      resource_type: resourceType,
      resource_id: resourceId,
      summary,
      result,
    });
  }

  private async liveFetch<T>(path: string, init: RequestInit = {}, retried = false): Promise<T> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      'X-Vendor-Role': this.role,
      'X-Vendor-Operator': this.operator,
      ...(init.headers as Record<string, string> | undefined),
    };
    if (this.token) {
      headers['Authorization'] = `Bearer ${this.token}`;
    }

    let response: Response;
    try {
      response = await fetch(`${this.baseUrl}${path}`, {
        ...init,
        credentials: 'include',
        headers,
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Network error';
      throw new PlatformApiError(
        `无法连接到平台控制面后端 (${path}): ${msg}。可切换至 Demo 模式进行离线演练。`,
        0,
        'NETWORK_UNREACHABLE',
      );
    }

    if (response.status === 401 && !retried && !path.includes('/auth/')) {
      try {
        const refResp = await fetch('/ops/api/platform/v1/auth/refresh', {
          method: 'POST',
          credentials: 'include',
        });
        if (refResp.ok) {
          const refData = (await refResp.json().catch(() => ({}))) as { access_token?: string };
          if (refData.access_token) {
            this.token = refData.access_token;
            return this.liveFetch<T>(path, init, true);
          }
        }
      } catch {
        // fall through to 401 error
      }
    }

    if (!response.ok) {
      let detail = response.statusText;
      try {
        const body = (await response.json()) as {
          error?: string | { code?: string; message?: string };
          message?: string;
        };
        if (typeof body.error === 'string') {
          detail = body.error;
        } else if (body.error && typeof body.error === 'object' && body.error.message) {
          detail = body.error.message;
        } else if (body.message) {
          detail = body.message;
        }
      } catch {
        // ignore JSON parse failure on non-JSON error responses
      }
      throw new PlatformApiError(detail || `HTTP ${response.status}`, response.status);
    }

    return (await response.json()) as T;
  }

  // -------------------- Tenants & Provisioning --------------------

  async listTenants(): Promise<Tenant[]> {
    if (this.mode === 'live') {
      const data = await this.liveFetch<Tenant[] | { tenants: Tenant[] }>('/platform/v1/tenants');
      return Array.isArray(data) ? data : data.tenants ?? [];
    }
    return this.demo.tenants.map((t) => ({ ...t }));
  }

  async provisionTenant(req: ProvisionTenantRequest): Promise<ProvisionTenantResponse> {
    if (this.mode === 'live') {
      const raw = await this.liveFetch<{
        tenant: Tenant;
        gateway_key: string;
        admin_invite?: RawAdminInviteResponse;
      }>('/platform/v1/tenants', {
        method: 'POST',
        body: JSON.stringify(req),
      });
      return {
        tenant: raw.tenant,
        gateway_key: raw.gateway_key,
        admin_invite: normalizeAdminInvite(raw.admin_invite) ?? {
          invite_id: '',
          tenant_id: raw.tenant.id,
          email: req.admin_email,
          role: 'enterprise_admin',
          invite_url: '',
          status: 'pending',
          expires_at: '',
        },
      };
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canProvisionTenant, 'tenant.provision');

    this.demo.sequence += 1;
    const slug =
      req.name
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^-|-$/g, '') || `corp-${this.demo.sequence}`;
    const tenantId = `tenant-${slug.slice(0, 16)}-${this.demo.sequence}`;
    const now = new Date();
    const expires = new Date(now.getTime() + 365 * 24 * 60 * 60 * 1000);
    const inviteExpires = new Date(now.getTime() + 72 * 60 * 60 * 1000);

    const tenant: Tenant = {
      id: tenantId,
      name: req.name.trim(),
      status: 'active',
      plan: req.plan,
      seat_limit: req.seat_limit,
      active_seats: 1,
      key_mode: req.key_mode,
      daily_budget_usd: req.daily_budget_usd,
      monthly_budget_usd: req.monthly_budget_usd,
      daily_token_limit: req.daily_token_limit,
      expires_at: expires.toISOString(),
      created_at: now.toISOString(),
    };

    const oneTimeGatewayKey = `fde_gw_live_${this.demo.sequence}_${Math.abs(
      Array.from(tenantId).reduce((acc, ch) => (acc * 31 + ch.charCodeAt(0)) | 0, 7),
    )
      .toString(16)
      .padStart(8, '0')}9c4e`;

    const inviteId = `inv-${this.demo.sequence}`;
    const adminInvite: TenantAdminInvite = {
      invite_id: inviteId,
      tenant_id: tenantId,
      email: req.admin_email.trim() || `admin@${slug}.example.com`,
      role: 'enterprise_admin',
      invite_url: `https://admin.fde-studio.local/onboarding/accept?tenant=${tenantId}&invite=${inviteId}&token=once_${this.demo.sequence}x7a`,
      status: 'pending',
      expires_at: inviteExpires.toISOString(),
    };

    this.demo.tenants.unshift(tenant);
    this.demo.usageByTenant[tenantId] = {
      tenant_id: tenantId,
      daily_tokens: 0,
      daily_spend_usd: 0,
      monthly_tokens: 0,
      monthly_spend_usd: 0,
      request_count_24h: 0,
    };

    this.appendDemoAudit(
      'tenant.provision',
      'tenant',
      tenantId,
      `开通新租户 "${tenant.name}" (方案: ${tenant.plan}, 席位: ${tenant.seat_limit}, 密钥模式: ${tenant.key_mode})`,
    );

    return {
      tenant: { ...tenant },
      gateway_key: oneTimeGatewayKey,
      admin_invite: adminInvite,
    };
  }

  async updateTenant(tenantId: string, patch: UpdateTenantRequest): Promise<Tenant> {
    if (this.mode === 'live') {
      const raw = await this.liveFetch<Tenant | { tenant: Tenant }>(
        `/platform/v1/tenants/${encodeURIComponent(tenantId)}`,
        {
          method: 'PATCH',
          body: JSON.stringify(patch),
        },
      );
      return 'tenant' in raw ? raw.tenant : raw;
    }

    const perms = getRolePermissions(this.role);
    const isBudgetOnly =
      patch.plan === undefined && patch.seat_limit === undefined && patch.key_mode === undefined;
    if (isBudgetOnly) {
      this.assertPermission(perms.canEditBudgets, 'budget.update');
    } else {
      this.assertPermission(perms.canProvisionTenant, 'tenant.update');
    }

    const tenant = this.demo.tenants.find((t) => t.id === tenantId);
    if (!tenant) {
      throw new PlatformApiError(`未找到租户 ${tenantId}`, 404, 'TENANT_NOT_FOUND');
    }

    if (patch.plan !== undefined) tenant.plan = patch.plan;
    if (patch.seat_limit !== undefined) tenant.seat_limit = patch.seat_limit;
    if (patch.key_mode !== undefined) tenant.key_mode = patch.key_mode;
    if (patch.daily_budget_usd !== undefined) tenant.daily_budget_usd = patch.daily_budget_usd;
    if (patch.monthly_budget_usd !== undefined) {
      tenant.monthly_budget_usd = patch.monthly_budget_usd;
    }
    if (patch.daily_token_limit !== undefined) tenant.daily_token_limit = patch.daily_token_limit;

    this.appendDemoAudit(
      isBudgetOnly ? 'budget.update' : 'tenant.update',
      isBudgetOnly ? 'budget' : 'tenant',
      tenantId,
      `更新租户 ${tenant.name} 预算/配额：日上限 $${tenant.daily_budget_usd}，月上限 $${tenant.monthly_budget_usd}，日 Token 上限 ${tenant.daily_token_limit.toLocaleString()}`,
    );

    return { ...tenant };
  }

  async suspendTenant(tenantId: string, reason = 'Vendor operator manual freeze'): Promise<Tenant> {
    if (this.mode === 'live') {
      const raw = await this.liveFetch<Tenant | { tenant: Tenant }>(
        `/platform/v1/tenants/${encodeURIComponent(tenantId)}/suspend`,
        {
          method: 'POST',
          body: JSON.stringify({ reason }),
        },
      );
      return 'tenant' in raw ? raw.tenant : raw;
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canSuspendTenant, 'tenant.suspend');

    const tenant = this.demo.tenants.find((t) => t.id === tenantId);
    if (!tenant) {
      throw new PlatformApiError(`未找到租户 ${tenantId}`, 404, 'TENANT_NOT_FOUND');
    }
    tenant.status = 'suspended';
    this.appendDemoAudit(
      'tenant.suspend',
      'tenant',
      tenantId,
      `冻结租户 "${tenant.name}" 网关访问权限（原因：${reason}）`,
    );
    return { ...tenant };
  }

  async resumeTenant(tenantId: string): Promise<Tenant> {
    if (this.mode === 'live') {
      const raw = await this.liveFetch<Tenant | { tenant: Tenant }>(
        `/platform/v1/tenants/${encodeURIComponent(tenantId)}/resume`,
        {
          method: 'POST',
        },
      );
      return 'tenant' in raw ? raw.tenant : raw;
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canSuspendTenant, 'tenant.resume');

    const tenant = this.demo.tenants.find((t) => t.id === tenantId);
    if (!tenant) {
      throw new PlatformApiError(`未找到租户 ${tenantId}`, 404, 'TENANT_NOT_FOUND');
    }
    tenant.status = 'active';
    this.appendDemoAudit(
      'tenant.resume',
      'tenant',
      tenantId,
      `恢复租户 "${tenant.name}" 正常服务与网关访问`,
    );
    return { ...tenant };
  }

  async issueAdminInvite(
    tenantId: string,
    email: string,
    ttlHours = 72,
  ): Promise<TenantAdminInvite> {
    if (this.mode === 'live') {
      const raw = await this.liveFetch<RawAdminInviteResponse>(
        `/platform/v1/tenants/${encodeURIComponent(tenantId)}/admin-invite`,
        {
          method: 'POST',
          body: JSON.stringify({ email, ttl_hours: ttlHours }),
        },
      );
      const normalized = normalizeAdminInvite(raw);
      if (!normalized) {
        throw new PlatformApiError('管理员邀请响应格式无效', 500, 'INVALID_RESPONSE');
      }
      return normalized;
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canIssueAdminInvite, 'tenant.admin_invite');

    const tenant = this.demo.tenants.find((t) => t.id === tenantId);
    if (!tenant) {
      throw new PlatformApiError(`未找到租户 ${tenantId}`, 404, 'TENANT_NOT_FOUND');
    }
    this.demo.sequence += 1;
    const inviteId = `inv-${this.demo.sequence}`;
    const invite: TenantAdminInvite = {
      invite_id: inviteId,
      tenant_id: tenantId,
      email: email.trim(),
      role: 'enterprise_admin',
      invite_url: `https://admin.fde-studio.local/onboarding/accept?tenant=${tenantId}&invite=${inviteId}&token=once_${this.demo.sequence}k9p`,
      status: 'pending',
      expires_at: new Date(Date.now() + ttlHours * 3600 * 1000).toISOString(),
    };
    this.appendDemoAudit(
      'tenant.admin_invite',
      'tenant',
      tenantId,
      `为租户 "${tenant.name}" 签发企业管理员一次性初始化邀请 (${invite.email})`,
    );
    return invite;
  }

  // -------------------- LLM Key Pool & Tiered Routing --------------------

  async listProviders(): Promise<LLMProvider[]> {
    if (this.mode === 'live') {
      const data = await this.liveFetch<
        Array<Partial<LLMProvider> & Record<string, unknown>> | { providers: Array<Partial<LLMProvider> & Record<string, unknown>> }
      >('/platform/v1/providers');
      const items = Array.isArray(data) ? data : data.providers ?? [];
      return items.map(sanitizeProviderRecord);
    }
    return this.demo.providers.map((p) => ({ ...p }));
  }

  async createProvider(req: CreateProviderRequest): Promise<LLMProvider> {
    if (this.mode === 'live') {
      const created = await this.liveFetch<Partial<LLMProvider> & Record<string, unknown>>(
        '/platform/v1/providers',
        {
          method: 'POST',
          body: JSON.stringify(req),
        },
      );
      return sanitizeProviderRecord(created);
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canManageProviders, 'provider.create');

    this.demo.sequence += 1;
    const providerId =
      req.id?.trim() ||
      `prov-${req.vendor}-${req.tier}-${this.demo.sequence}`;
    // SECURITY: Immediately mask raw API key. Never store plaintext in UI store.
    const maskedKey = maskSecret(req.api_key);

    const provider: LLMProvider = {
      id: providerId,
      name: req.name.trim(),
      vendor: req.vendor,
      base_url: req.base_url.trim(),
      model: req.model.trim(),
      tier: req.tier,
      priority: req.priority,
      masked_api_key: maskedKey,
      key_version: this.demo.kmsKeyVersion,
      input_cost_per_1k: req.input_cost_per_1k,
      output_cost_per_1k: req.output_cost_per_1k,
      enabled: req.enabled ?? true,
      tenant_owner_id: req.tenant_owner_id?.trim() || undefined,
    };

    this.demo.providers.push(provider);
    this.demo.providerHealth.push({
      provider_id: providerId,
      status: 'healthy',
      latency_ms: 310,
      success_count: 0,
      error_429_count: 0,
      error_5xx_count: 0,
      failover_count: 0,
      last_checked_at: new Date().toISOString(),
    });

    // If platform-pooled (no tenant owner), also append to tier routing policy order
    if (!provider.tenant_owner_id) {
      const policy = this.demo.routingPolicies.find((pol) => pol.tier === provider.tier);
      if (policy && !policy.provider_order.includes(providerId)) {
        policy.provider_order.push(providerId);
      }
    }

    this.appendDemoAudit(
      'provider.create',
      'provider',
      providerId,
      `新增 ${provider.tier} 层上游模型 "${provider.name}" (${provider.vendor}/${provider.model})，密钥已信封加密存储 (${maskedKey})`,
    );

    return { ...provider };
  }

  async updateProvider(providerId: string, patch: UpdateProviderRequest): Promise<LLMProvider> {
    if (this.mode === 'live') {
      const updated = await this.liveFetch<Partial<LLMProvider> & Record<string, unknown>>(
        '/platform/v1/providers',
        {
          method: 'PUT',
          body: JSON.stringify({ id: providerId, ...patch }),
        },
      );
      return sanitizeProviderRecord(updated);
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canManageProviders, 'provider.update');

    const provider = this.demo.providers.find((p) => p.id === providerId);
    if (!provider) {
      throw new PlatformApiError(`未找到模型提供商 ${providerId}`, 404, 'PROVIDER_NOT_FOUND');
    }

    if (patch.name !== undefined) provider.name = patch.name;
    if (patch.base_url !== undefined) provider.base_url = patch.base_url;
    if (patch.model !== undefined) provider.model = patch.model;
    if (patch.tier !== undefined) provider.tier = patch.tier;
    if (patch.priority !== undefined) provider.priority = patch.priority;
    if (patch.input_cost_per_1k !== undefined) provider.input_cost_per_1k = patch.input_cost_per_1k;
    if (patch.output_cost_per_1k !== undefined) {
      provider.output_cost_per_1k = patch.output_cost_per_1k;
    }
    if (patch.enabled !== undefined) provider.enabled = patch.enabled;
    if (patch.api_key && patch.api_key.trim().length > 0) {
      provider.masked_api_key = maskSecret(patch.api_key);
      provider.key_version = this.demo.kmsKeyVersion;
    }

    this.appendDemoAudit(
      'provider.update',
      'provider',
      providerId,
      `更新上游模型 "${provider.name}" 状态为 ${provider.enabled ? '启用' : '停用'}`,
    );

    return { ...provider };
  }

  async rotateKmsKey(): Promise<RotateKeyResponse> {
    if (this.mode === 'live') {
      return this.liveFetch<RotateKeyResponse>('/platform/v1/providers/rotate-key', {
        method: 'POST',
      });
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canRotateKeys, 'kms.rotate_key');

    const prev = this.demo.kmsKeyVersion;
    const next = prev + 1;
    this.demo.kmsKeyVersion = next;
    for (const p of this.demo.providers) {
      p.key_version = next;
    }

    const rotatedAt = new Date().toISOString();
    this.appendDemoAudit(
      'kms.rotate_key',
      'kms',
      `kek-v${next}`,
      `完成 AES-256-GCM 主密钥轮换 v${prev} -> v${next}，共重封装 ${this.demo.providers.length} 组上游密文密钥`,
    );

    return {
      previous_version: prev,
      current_version: next,
      rewrapped_count: this.demo.providers.length,
      rotated_at: rotatedAt,
    };
  }

  async listProviderHealth(): Promise<ProviderHealth[]> {
    if (this.mode === 'live') {
      const data = await this.liveFetch<ProviderHealth[] | { health: ProviderHealth[] }>(
        '/platform/v1/providers/health',
      );
      return Array.isArray(data) ? data : data.health ?? [];
    }
    return this.demo.providerHealth.map((h) => ({ ...h }));
  }

  async listRoutingPolicies(): Promise<RoutingPolicy[]> {
    if (this.mode === 'live') {
      const data = await this.liveFetch<RoutingPolicy[] | { policies: RoutingPolicy[] }>(
        '/platform/v1/routing-policies',
      );
      return Array.isArray(data) ? data : data.policies ?? [];
    }
    return this.demo.routingPolicies.map((p) => ({
      ...p,
      provider_order: [...p.provider_order],
    }));
  }

  async updateRoutingPolicy(policy: RoutingPolicy): Promise<RoutingPolicy> {
    if (this.mode === 'live') {
      return this.liveFetch<RoutingPolicy>('/platform/v1/routing-policies', {
        method: 'PUT',
        body: JSON.stringify(policy),
      });
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canEditRoutingPolicies, 'routing_policy.update');

    const idx = this.demo.routingPolicies.findIndex((p) => p.tier === policy.tier);
    const saved: RoutingPolicy = {
      ...policy,
      provider_order: [...policy.provider_order],
    };
    if (idx >= 0) {
      this.demo.routingPolicies[idx] = saved;
    } else {
      this.demo.routingPolicies.push(saved);
    }

    this.appendDemoAudit(
      'routing_policy.update',
      'routing_policy',
      saved.id,
      `更新 ${saved.tier} 层故障切换顺序：[${saved.provider_order.join(' -> ')}]，429切换=${saved.failover_on_429}，5xx切换=${saved.failover_on_5xx}，超时=${saved.timeout_ms}ms`,
    );

    return {
      ...saved,
      provider_order: [...saved.provider_order],
    };
  }

  // -------------------- Token Metering & Budget Circuit-Breaker --------------------

  async getUsageSummary(): Promise<UsageSummaryResponse> {
    if (this.mode === 'live') {
      return this.liveFetch<UsageSummaryResponse>('/platform/v1/usage/summary');
    }

    const tenants: TenantUsageSummary[] = this.demo.tenants.map((tenant) => {
      const raw = this.demo.usageByTenant[tenant.id] ?? {
        tenant_id: tenant.id,
        daily_tokens: 0,
        daily_spend_usd: 0,
        monthly_tokens: 0,
        monthly_spend_usd: 0,
        request_count_24h: 0,
      };
      const breaker = computeCircuitBreaker(
        raw.daily_tokens,
        tenant.daily_token_limit,
        raw.daily_spend_usd,
        tenant.daily_budget_usd,
        raw.monthly_spend_usd,
        tenant.monthly_budget_usd,
      );
      return {
        tenant_id: tenant.id,
        tenant_name: tenant.name,
        plan: tenant.plan,
        status: tenant.status,
        daily_tokens: raw.daily_tokens,
        daily_token_limit: tenant.daily_token_limit,
        daily_spend_usd: raw.daily_spend_usd,
        daily_budget_usd: tenant.daily_budget_usd,
        monthly_tokens: raw.monthly_tokens,
        monthly_spend_usd: raw.monthly_spend_usd,
        monthly_budget_usd: tenant.monthly_budget_usd,
        request_count_24h: raw.request_count_24h,
        circuit_breaker: breaker,
      };
    });

    const totalDailyTokens = tenants.reduce((s, t) => s + t.daily_tokens, 0);
    const totalDailySpend = Number(
      tenants.reduce((s, t) => s + t.daily_spend_usd, 0).toFixed(2),
    );
    const totalMonthlySpend = Number(
      tenants.reduce((s, t) => s + t.monthly_spend_usd, 0).toFixed(2),
    );
    const trippedCount = tenants.filter(
      (t) => t.circuit_breaker === 'TRIPPED_HARD_CUTOFF',
    ).length;
    const nearCount = tenants.filter((t) => t.circuit_breaker === 'NEAR_LIMIT').length;

    return {
      generated_at: new Date().toISOString(),
      total_daily_tokens: totalDailyTokens,
      total_daily_spend_usd: totalDailySpend,
      total_monthly_spend_usd: totalMonthlySpend,
      tripped_tenants: trippedCount,
      near_limit_tenants: nearCount,
      tenants,
    };
  }

  // -------------------- Official Pack Distribution & Vendor Audit --------------------

  async listPacks(): Promise<OfficialPackRelease[]> {
    if (this.mode === 'live') {
      const data = await this.liveFetch<OfficialPackRelease[] | { packs: OfficialPackRelease[] }>(
        '/platform/v1/packs',
      );
      return Array.isArray(data) ? data : data.packs ?? [];
    }
    return this.demo.packs.map((p) => ({ ...p }));
  }

  async publishPack(req: PublishPackRequest): Promise<OfficialPackRelease> {
    if (this.mode === 'live') {
      return this.liveFetch<OfficialPackRelease>('/platform/v1/packs', {
        method: 'POST',
        body: JSON.stringify(req),
      });
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canPublishPacks, 'pack.publish');

    const release: OfficialPackRelease = {
      pack_id: req.pack_id.trim(),
      name: req.name.trim() || req.pack_id.trim(),
      version: req.version.trim(),
      sha256: req.sha256.trim(),
      min_hub_version: req.min_hub_version.trim(),
      release_notes: req.release_notes.trim(),
      published_at: new Date().toISOString(),
      published_by: this.operator,
    };

    const existingIdx = this.demo.packs.findIndex((p) => p.pack_id === release.pack_id);
    if (existingIdx >= 0) {
      this.demo.packs[existingIdx] = release;
    } else {
      this.demo.packs.unshift(release);
    }

    this.appendDemoAudit(
      'pack.publish',
      'pack',
      `${release.pack_id}@${release.version}`,
      `发布官方 FDE 能力包 ${release.pack_id} v${release.version} (min_hub: ${release.min_hub_version}, sha256: ${release.sha256.slice(0, 12)}...)`,
    );

    return { ...release };
  }

  async listEntitlements(tenants?: Tenant[]): Promise<TenantPackEntitlement[]> {
    if (this.mode === 'live') {
      const targetTenants = tenants ?? (await this.listTenants());
      const results: TenantPackEntitlement[] = [];
      for (const tenant of targetTenants) {
        try {
          const data = await this.liveFetch<
            OfficialPackRelease[] | { packs: OfficialPackRelease[] }
          >(`/catalog/v1/tenants/${encodeURIComponent(tenant.id)}/packs`);
          const entitledPacks = Array.isArray(data) ? data : data.packs ?? [];
          for (const p of entitledPacks) {
            results.push({
              tenant_id: tenant.id,
              pack_id: p.pack_id,
              enabled: true,
              updated_at: p.published_at ?? new Date().toISOString(),
              updated_by: 'platform-sync',
            });
          }
        } catch {
          // continue fetching other tenants
        }
      }
      return results;
    }
    return this.demo.entitlements.map((e) => ({ ...e }));
  }

  async setTenantPackEntitlement(
    tenantId: string,
    packId: string,
    enabled: boolean,
  ): Promise<TenantPackEntitlement> {
    if (this.mode === 'live') {
      return this.liveFetch<TenantPackEntitlement>(
        `/platform/v1/tenants/${encodeURIComponent(tenantId)}/entitlements`,
        {
          method: 'PUT',
          body: JSON.stringify({ pack_id: packId, enabled }),
        },
      );
    }

    const perms = getRolePermissions(this.role);
    this.assertPermission(perms.canManageEntitlements, 'entitlement.update');

    const now = new Date().toISOString();
    const existing = this.demo.entitlements.find(
      (e) => e.tenant_id === tenantId && e.pack_id === packId,
    );
    if (existing) {
      existing.enabled = enabled;
      existing.updated_at = now;
      existing.updated_by = this.operator;
    } else {
      this.demo.entitlements.push({
        tenant_id: tenantId,
        pack_id: packId,
        enabled,
        updated_at: now,
        updated_by: this.operator,
      });
    }

    this.appendDemoAudit(
      enabled ? 'entitlement.grant' : 'entitlement.revoke',
      'entitlement',
      `${tenantId}:${packId}`,
      `${enabled ? '授予' : '撤销'}租户 ${tenantId} 对官方包 ${packId} 的分发授权`,
    );

    return {
      tenant_id: tenantId,
      pack_id: packId,
      enabled,
      updated_at: now,
      updated_by: this.operator,
    };
  }

  async listAuditLogs(): Promise<VendorAuditLog[]> {
    if (this.mode === 'live') {
      const data = await this.liveFetch<VendorAuditLog[] | { logs: VendorAuditLog[] }>(
        '/platform/v1/audit',
      );
      return Array.isArray(data) ? data : data.logs ?? [];
    }
    return this.demo.auditLogs.map((l) => ({ ...l }));
  }
}

export function createPlatformClient(options?: PlatformClientOptions): PlatformApiClient {
  return new PlatformApiClient(options);
}
