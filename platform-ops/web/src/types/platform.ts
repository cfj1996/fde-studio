export type VendorRole = 'vendor_super_admin' | 'vendor_ops' | 'vendor_billing';

export type ApiMode = 'demo' | 'live';

export type NavTab = 'tenants' | 'gateway' | 'billing' | 'distribution';

export type TenantPlan = 'starter' | 'pro' | 'enterprise';

export type TenantStatus = 'active' | 'suspended' | 'expired';

export type KeyMode = 'platform_managed' | 'byo_key';

export interface Tenant {
  id: string;
  name: string;
  status: TenantStatus;
  plan: TenantPlan;
  seat_limit: number;
  active_seats: number;
  key_mode: KeyMode;
  daily_budget_usd: number;
  monthly_budget_usd: number;
  daily_token_limit: number;
  expires_at: string;
  created_at: string;
}

export interface TenantAdminInvite {
  invite_id: string;
  tenant_id: string;
  email: string;
  role: 'enterprise_admin';
  invite_url: string;
  status: 'pending' | 'accepted' | 'expired';
  expires_at: string;
}

export interface ProvisionTenantRequest {
  name: string;
  plan: TenantPlan;
  seat_limit: number;
  key_mode: KeyMode;
  daily_budget_usd: number;
  monthly_budget_usd: number;
  daily_token_limit: number;
  admin_email: string;
}

export interface ProvisionTenantResponse {
  tenant: Tenant;
  /** One-time plaintext gateway key returned strictly once on creation. Never stored or returned again. */
  gateway_key: string;
  admin_invite: TenantAdminInvite;
}

export interface UpdateTenantRequest {
  plan?: TenantPlan;
  seat_limit?: number;
  key_mode?: KeyMode;
  daily_budget_usd?: number;
  monthly_budget_usd?: number;
  daily_token_limit?: number;
}

export type LLMVendor = 'openai' | 'gemini' | 'qwen' | 'deepseek' | 'vllm_private';

export type ModelTier = 'strong' | 'fast' | 'private';

/**
 * Upstream LLM Provider record.
 * SECURITY INVARIANT: Plaintext API keys are NEVER present on this model.
 * Only masked previews (e.g. `sk-...9a2f`) and KMS `key_version` are ever exposed.
 */
export interface LLMProvider {
  id: string;
  name: string;
  vendor: LLMVendor;
  base_url: string;
  model: string;
  tier: ModelTier;
  priority: number;
  masked_api_key: string;
  key_version: number;
  input_cost_per_1k: number;
  output_cost_per_1k: number;
  enabled: boolean;
  tenant_owner_id?: string;
}

export interface CreateProviderRequest {
  id?: string;
  name: string;
  vendor: LLMVendor;
  base_url: string;
  model: string;
  tier: ModelTier;
  priority: number;
  /** Write-only raw API key submitted to KMS envelope encryption. Never echoed back in plaintext. */
  api_key: string;
  input_cost_per_1k: number;
  output_cost_per_1k: number;
  enabled?: boolean;
  tenant_owner_id?: string;
}

export interface UpdateProviderRequest {
  name?: string;
  base_url?: string;
  model?: string;
  tier?: ModelTier;
  priority?: number;
  api_key?: string;
  input_cost_per_1k?: number;
  output_cost_per_1k?: number;
  enabled?: boolean;
}

export interface ProviderHealth {
  provider_id: string;
  status: 'healthy' | 'degraded' | 'circuit_open';
  latency_ms: number;
  success_count: number;
  error_429_count: number;
  error_5xx_count: number;
  failover_count: number;
  last_error?: string;
  last_checked_at: string;
}

export interface RoutingPolicy {
  id: string;
  tier: ModelTier;
  provider_order: string[];
  timeout_ms: number;
  failover_on_429: boolean;
  failover_on_5xx: boolean;
}

export interface RotateKeyResponse {
  previous_version: number;
  current_version: number;
  rewrapped_count: number;
  rotated_at: string;
}

export type CircuitBreakerStatus = 'OK' | 'NEAR_LIMIT' | 'TRIPPED_HARD_CUTOFF';

/**
 * Aggregated per-tenant usage metrics ONLY.
 * Zero customer prompts, zero business payloads, zero intranet private keys.
 */
export interface TenantUsageSummary {
  tenant_id: string;
  tenant_name: string;
  plan: TenantPlan;
  status: TenantStatus;
  daily_tokens: number;
  daily_token_limit: number;
  daily_spend_usd: number;
  daily_budget_usd: number;
  monthly_tokens: number;
  monthly_spend_usd: number;
  monthly_budget_usd: number;
  request_count_24h: number;
  circuit_breaker: CircuitBreakerStatus;
}

export interface UsageSummaryResponse {
  generated_at: string;
  total_daily_tokens: number;
  total_daily_spend_usd: number;
  total_monthly_spend_usd: number;
  tripped_tenants: number;
  near_limit_tenants: number;
  tenants: TenantUsageSummary[];
}

export interface OfficialPackRelease {
  pack_id: string;
  name: string;
  version: string;
  sha256: string;
  min_hub_version: string;
  release_notes: string;
  published_at: string;
  published_by: string;
}

export interface PublishPackRequest {
  pack_id: string;
  name: string;
  version: string;
  sha256: string;
  min_hub_version: string;
  release_notes: string;
}

export interface TenantPackEntitlement {
  tenant_id: string;
  pack_id: string;
  enabled: boolean;
  updated_at: string;
  updated_by: string;
}

export interface VendorAuditLog {
  id: string;
  timestamp: string;
  operator: string;
  role: VendorRole;
  action: string;
  resource_type: 'tenant' | 'provider' | 'kms' | 'routing_policy' | 'budget' | 'pack' | 'entitlement';
  resource_id: string;
  summary: string;
  result: 'success' | 'denied';
}
