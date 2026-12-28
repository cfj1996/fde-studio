import type {
  ApiMode,
  BillingUnit,
  FxRate,
  ModelCatalogEntry,
  ModelModality,
  ModelPricingVersion,
  ProviderAccount,
  ProviderProtocol,
  SceneConfig,
} from '../types/platform';
import { maskSecret } from '../utils/masking';

export interface SyncModelsResult {
  account_id: string;
  discovered_total: number;
  created: number;
  updated: number;
  removed: number;
  synced_at: string;
}

export class RegistryClient {
  private readonly mode: ApiMode;
  private readonly baseUrl: string;
  private readonly getToken?: () => string;
  private accounts: ProviderAccount[];
  private models: ModelCatalogEntry[];
  private fxRates: FxRate[];
  private pricingByModel: Record<string, ModelPricingVersion[]>;
  private scenes: SceneConfig[];

  constructor(mode: ApiMode = 'demo', baseUrl = '/ops/api', getToken?: () => string) {
    this.mode = mode;
    this.baseUrl = baseUrl;
    this.getToken = getToken;
    const now = new Date().toISOString();
    this.accounts = [
      {
        id: 'pa_gemini_demo',
        name: 'Gemini 主账号',
        vendor: 'gemini',
        protocol: 'gemini_native',
        base_url: 'https://generativelanguage.googleapis.com',
        masked_api_key: 'AIza...9f2c',
        key_version: 1,
        enabled: true,
        sync_status: 'ok',
        last_synced_at: now,
      },
    ];
    this.models = [
      {
        id: 'mdl_gm25_pro',
        provider_account_id: 'pa_gemini_demo',
        remote_model_id: 'models/gemini-2.5-pro',
        display_name: 'Gemini 2.5 Pro',
        modality: 'chat',
        source: 'remote_sync',
        sync_status: 'active',
        enabled: true,
        context_window: 1048576,
        max_output_tokens: 65536,
        auto_capabilities: { supports_thinking: true, thinking_levels: ['none', 'low', 'medium', 'high'], supports_tools: true, supports_vision: true },
        capability_overrides: {},
      },
      {
        id: 'mdl_gm_imagen3',
        provider_account_id: 'pa_gemini_demo',
        remote_model_id: 'models/imagen-3.0-generate-002',
        display_name: 'Imagen 3',
        modality: 'image',
        source: 'remote_sync',
        sync_status: 'active',
        enabled: true,
        auto_capabilities: { image_sizes: ['1024x1024', '2K', '4K'] },
        capability_overrides: {},
      },
      {
        id: 'mdl_gm_veo2',
        provider_account_id: 'pa_gemini_demo',
        remote_model_id: 'models/veo-2.0-generate-001',
        display_name: 'Veo 2',
        modality: 'video',
        source: 'remote_sync',
        sync_status: 'discovered',
        enabled: false,
        auto_capabilities: { video_resolutions: ['720p', '1080p'], video_durations: [5, 8] },
        capability_overrides: {},
      },
    ];
    this.fxRates = [
      { currency: 'CNY', rate_to_cny: 1.0, source: 'system', updated_at: now },
      { currency: 'USD', rate_to_cny: 7.2, source: 'default', updated_at: now },
      { currency: 'EUR', rate_to_cny: 7.8, source: 'default', updated_at: now },
    ];
    this.pricingByModel = {
      mdl_gm25_pro: [
        {
          id: 'prc_demo_1',
          model_catalog_id: 'mdl_gm25_pro',
          version: 1,
          currency: 'CNY',
          billing_unit: 'token',
          input_per_1m: 9.0,
          output_per_1m: 72.0,
          cached_input_per_1m: 2.25,
          cache_write_per_1m: 0,
          reasoning_per_1m: 72.0,
          unit_price: 0,
          source: 'manual',
          effective_from: now,
          notes: '初始基准价（CNY）',
        },
      ],
    };
    this.scenes = [
      {
        code: 'agent_reasoning',
        name: '智能体深度推理',
        description: '默认启用中等思考等级，允许业务按需提升至 high',
        modality: 'chat',
        default_params: { thinking_level: 'medium' },
        allow_thinking_override: true,
        allowed_thinking_levels: ['none', 'low', 'medium', 'high'],
        timeout_ms: 45000,
        failover_on_429: true,
        failover_on_5xx: true,
        enabled: true,
        bindings: [
          { id: 'sb_demo_1', scene_code: 'agent_reasoning', model_catalog_id: 'mdl_gm25_pro', priority: 1, weight: 100, enabled: true },
        ],
      },
    ];
  }

  private async liveJson<T>(path: string, init: RequestInit = {}): Promise<T> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      ...(init.headers as Record<string, string> | undefined),
    };
    const token = this.getToken?.();
    if (token) {
      headers['Authorization'] = `Bearer ${token}`;
    }
    const resp = await fetch(`${this.baseUrl}${path}`, {
      ...init,
      credentials: 'include',
      headers,
    });
    if (!resp.ok) {
      const txt = await resp.text();
      throw new Error(`HTTP ${resp.status}: ${txt}`);
    }
    return (await resp.json()) as T;
  }

  async listProviderAccounts(): Promise<ProviderAccount[]> {
    if (this.mode === 'live') {
      const data = await this.liveJson<{ provider_accounts: ProviderAccount[] }>('/platform/v1/provider-accounts');
      return data.provider_accounts ?? [];
    }
    return this.accounts.map((a) => ({ ...a }));
  }

  async createProviderAccount(input: {
    name: string;
    vendor: string;
    protocol: ProviderProtocol;
    base_url: string;
    api_key: string;
    region?: string;
    tenant_owner_id?: string;
  }): Promise<ProviderAccount> {
    if (this.mode === 'live') {
      return this.liveJson<ProviderAccount>('/platform/v1/provider-accounts', {
        method: 'POST',
        body: JSON.stringify(input),
      });
    }
    const acc: ProviderAccount = {
      id: `pa_${Date.now()}`,
      name: input.name,
      vendor: input.vendor,
      protocol: input.protocol,
      base_url: input.base_url,
      region: input.region,
      masked_api_key: maskSecret(input.api_key),
      key_version: 1,
      tenant_owner_id: input.tenant_owner_id,
      enabled: true,
      sync_status: 'never',
    };
    this.accounts.push(acc);
    return acc;
  }

  async updateProviderAccount(
    id: string,
    patch: {
      name?: string;
      base_url?: string;
      region?: string;
      api_key?: string;
      enabled?: boolean;
    },
  ): Promise<ProviderAccount> {
    if (this.mode === 'live') {
      const data = await this.liveJson<ProviderAccount | { provider_account: ProviderAccount }>(
        `/platform/v1/provider-accounts/${id}`,
        {
          method: 'PATCH',
          body: JSON.stringify(patch),
        },
      );
      return 'provider_account' in data ? data.provider_account : data;
    }
    const acc = this.accounts.find((a) => a.id === id);
    if (!acc) {
      throw new Error(`provider account ${id} not found`);
    }
    if (patch.name !== undefined && patch.name.trim()) acc.name = patch.name.trim();
    if (patch.base_url !== undefined && patch.base_url.trim()) acc.base_url = patch.base_url.trim();
    if (patch.region !== undefined) acc.region = patch.region.trim();
    if (patch.enabled !== undefined) acc.enabled = patch.enabled;
    if (patch.api_key && patch.api_key.trim()) {
      acc.masked_api_key = maskSecret(patch.api_key.trim());
      acc.key_version += 1;
    }
    return { ...acc };
  }

  async deleteProviderAccount(id: string): Promise<void> {
    if (this.mode === 'live') {
      await this.liveJson<{ status: string }>(`/platform/v1/provider-accounts/${id}`, {
        method: 'DELETE',
      });
      return;
    }
    this.accounts = this.accounts.filter((a) => a.id !== id);
    this.models = this.models.filter((m) => m.provider_account_id !== id);
  }

  async testProviderAccountDraft(input: {
    vendor: string;
    protocol: ProviderProtocol;
    base_url: string;
    region?: string;
    api_key: string;
  }): Promise<{ ok: boolean; discovered_count: number }> {
    if (this.mode === 'live') {
      return this.liveJson<{ ok: boolean; discovered_count: number }>(
        '/platform/v1/provider-accounts/test',
        {
          method: 'POST',
          body: JSON.stringify(input),
        },
      );
    }
    return { ok: true, discovered_count: 1 };
  }

  async testProviderAccount(accountId: string): Promise<{ ok: boolean; discovered_count: number }> {
    if (this.mode === 'live') {
      return this.liveJson<{ ok: boolean; discovered_count: number }>(
        `/platform/v1/provider-accounts/${accountId}/test`,
        {
          method: 'POST',
        },
      );
    }
    const count = this.models.filter((m) => m.provider_account_id === accountId).length;
    return { ok: true, discovered_count: count };
  }

  async syncAccountModels(accountId: string): Promise<SyncModelsResult> {
    if (this.mode === 'live') {
      return this.liveJson<SyncModelsResult>(`/platform/v1/provider-accounts/${accountId}/sync-models`, {
        method: 'POST',
      });
    }
    const now = new Date().toISOString();
    const acc = this.accounts.find((a) => a.id === accountId);
    if (acc) {
      acc.sync_status = 'ok';
      acc.last_synced_at = now;
    }
    const count = this.models.filter((m) => m.provider_account_id === accountId).length;
    return { account_id: accountId, discovered_total: count, created: 0, updated: count, removed: 0, synced_at: now };
  }

  async listModels(filter?: { modality?: string; provider_account_id?: string }): Promise<ModelCatalogEntry[]> {
    if (this.mode === 'live') {
      const qs = new URLSearchParams();
      if (filter?.modality) qs.set('modality', filter.modality);
      if (filter?.provider_account_id) qs.set('provider_account_id', filter.provider_account_id);
      const data = await this.liveJson<{ models: ModelCatalogEntry[] }>(`/platform/v1/models?${qs.toString()}`);
      return data.models ?? [];
    }
    return this.models
      .filter((m) => (!filter?.modality || m.modality === filter.modality))
      .filter((m) => (!filter?.provider_account_id || m.provider_account_id === filter.provider_account_id))
      .map((m) => ({ ...m }));
  }

  async patchModel(id: string, patch: { enabled?: boolean; display_name?: string; modality?: ModelModality; capability_overrides?: Record<string, unknown> }): Promise<ModelCatalogEntry> {
    if (this.mode === 'live') {
      return this.liveJson<ModelCatalogEntry>(`/platform/v1/models/${id}`, {
        method: 'PATCH',
        body: JSON.stringify(patch),
      });
    }
    const m = this.models.find((item) => item.id === id);
    if (!m) throw new Error('model not found');
    Object.assign(m, patch);
    if (patch.enabled && m.sync_status === 'discovered') m.sync_status = 'active';
    return { ...m };
  }

  async listFxRates(): Promise<FxRate[]> {
    if (this.mode === 'live') {
      const data = await this.liveJson<{ fx_rates: FxRate[] }>('/platform/v1/fx-rates');
      return data.fx_rates ?? [];
    }
    return this.fxRates.map((r) => ({ ...r }));
  }

  async upsertFxRate(currency: FxRate['currency'], rate_to_cny: number): Promise<FxRate> {
    if (this.mode === 'live') {
      return this.liveJson<FxRate>('/platform/v1/fx-rates', {
        method: 'PUT',
        body: JSON.stringify({ currency, rate_to_cny }),
      });
    }
    const now = new Date().toISOString();
    const existing = this.fxRates.find((r) => r.currency === currency);
    if (existing) {
      existing.rate_to_cny = rate_to_cny;
      existing.updated_at = now;
      return { ...existing };
    }
    const created: FxRate = { currency, rate_to_cny, source: 'manual', updated_at: now };
    this.fxRates.push(created);
    return created;
  }

  async listModelPricing(modelId: string): Promise<ModelPricingVersion[]> {
    if (this.mode === 'live') {
      const data = await this.liveJson<{ pricing_versions: ModelPricingVersion[] }>(`/platform/v1/models/${modelId}/pricing`);
      return data.pricing_versions ?? [];
    }
    return (this.pricingByModel[modelId] ?? []).map((p) => ({ ...p }));
  }

  async createModelPricing(
    modelId: string,
    input: {
      currency: string;
      billing_unit: BillingUnit;
      input_per_1m?: number;
      output_per_1m?: number;
      cached_input_per_1m?: number;
      cache_write_per_1m?: number;
      reasoning_per_1m?: number;
      unit_price?: number;
      notes?: string;
    },
  ): Promise<ModelPricingVersion[]> {
    if (this.mode === 'live') {
      const data = await this.liveJson<{ pricing_versions: ModelPricingVersion[] }>(`/platform/v1/models/${modelId}/pricing`, {
        method: 'POST',
        body: JSON.stringify(input),
      });
      return data.pricing_versions ?? [];
    }
    const now = new Date().toISOString();
    const list = this.pricingByModel[modelId] ?? [];
    for (const item of list) {
      if (!item.effective_to) item.effective_to = now;
    }
    const next: ModelPricingVersion = {
      id: `prc_${Date.now()}`,
      model_catalog_id: modelId,
      version: list.length + 1,
      currency: input.currency,
      billing_unit: input.billing_unit,
      input_per_1m: input.input_per_1m ?? 0,
      output_per_1m: input.output_per_1m ?? 0,
      cached_input_per_1m: input.cached_input_per_1m ?? 0,
      cache_write_per_1m: input.cache_write_per_1m ?? 0,
      reasoning_per_1m: input.reasoning_per_1m ?? 0,
      unit_price: input.unit_price ?? 0,
      source: 'manual',
      effective_from: now,
      notes: input.notes,
    };
    this.pricingByModel[modelId] = [next, ...list];
    return this.pricingByModel[modelId].map((p) => ({ ...p }));
  }

  async listScenes(): Promise<SceneConfig[]> {
    if (this.mode === 'live') {
      const data = await this.liveJson<{ scenes: SceneConfig[] }>('/platform/v1/scenes');
      return data.scenes ?? [];
    }
    return this.scenes.map((s) => ({ ...s, bindings: [...(s.bindings ?? [])] }));
  }

  async upsertScene(input: {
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
    bindings: Array<{ model_catalog_id: string; priority: number }>;
  }): Promise<SceneConfig> {
    if (this.mode === 'live') {
      return this.liveJson<SceneConfig>(`/platform/v1/scenes/${encodeURIComponent(input.code)}`, {
        method: 'PUT',
        body: JSON.stringify(input),
      });
    }
    const sc: SceneConfig = {
      ...input,
      enabled: true,
      bindings: input.bindings.map((b, i) => ({
        id: `sb_${Date.now()}_${i}`,
        scene_code: input.code,
        model_catalog_id: b.model_catalog_id,
        priority: b.priority,
        weight: 100,
        enabled: true,
      })),
    };
    const idx = this.scenes.findIndex((s) => s.code === sc.code);
    if (idx >= 0) this.scenes[idx] = sc;
    else this.scenes.push(sc);
    return sc;
  }
}
