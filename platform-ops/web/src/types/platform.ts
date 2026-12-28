export type VendorRole = 'vendor_super_admin' | 'vendor_ops' | 'vendor_billing';

export type ApiMode = 'demo' | 'live';

export type NavTab = 'tenants' | 'gateway' | 'billing' | 'distribution' | 'operators';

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

// --- Multimodal Model Registry, CNY Pricing & Scenes ---

export type ProviderProtocol =
  | 'gemini_native'
  | 'openai_compat'
  | 'anthropic_native'
  | 'openrouter'
  | 'custom_http';

export type ModelModality =
  | 'chat'
  | 'image'
  | 'video'
  | 'audio_tts'
  | 'audio_asr'
  | 'embedding'
  | 'rerank';

export type ModelSyncStatus = 'discovered' | 'active' | 'deprecated' | 'removed';

export type BillingUnit =
  | 'token'
  | 'image'
  | 'video_second'
  | 'audio_second'
  | 'audio_char'
  | 'request';

export interface ProviderAccount {
  id: string;
  name: string;
  vendor: string;
  protocol: ProviderProtocol;
  base_url: string;
  region?: string;
  masked_api_key: string;
  key_version: number;
  extra_headers?: Record<string, string>;
  tenant_owner_id?: string;
  enabled: boolean;
  sync_status: 'never' | 'syncing' | 'ok' | 'failed';
  last_synced_at?: string;
  last_sync_error?: string;
}

export interface ModelCatalogEntry {
  id: string;
  provider_account_id: string;
  remote_model_id: string;
  display_name: string;
  modality: ModelModality;
  source: 'remote_sync' | 'manual';
  sync_status: ModelSyncStatus;
  enabled: boolean;
  context_window?: number;
  max_output_tokens?: number;
  auto_capabilities: Record<string, unknown>;
  capability_overrides: Record<string, unknown>;
}

export interface FxRate {
  currency: 'CNY' | 'USD' | 'EUR' | 'GBP' | 'JPY';
  rate_to_cny: number;
  source: string;
  updated_at: string;
}

export interface ModelPricingVersion {
  id: string;
  model_catalog_id: string;
  version: number;
  currency: string;
  billing_unit: BillingUnit;
  input_per_1m: number;
  output_per_1m: number;
  cached_input_per_1m: number;
  cache_write_per_1m: number;
  reasoning_per_1m: number;
  unit_price: number;
  source: string;
  effective_from: string;
  effective_to?: string;
  notes?: string;
  created_by?: string;
}

export interface SceneBinding {
  id: string;
  scene_code: string;
  model_catalog_id: string;
  priority: number;
  weight: number;
  override_params?: Record<string, unknown>;
  enabled: boolean;
}

export interface SceneConfig {
  code: string;
  name: string;
  description?: string;
  modality: ModelModality;
  default_params: Record<string, unknown>;
  allow_thinking_override: boolean;
  allowed_thinking_levels: string[];
  timeout_ms: number;
  failover_on_429: boolean;
  failover_on_5xx: boolean;
  enabled: boolean;
  bindings?: SceneBinding[];
}
