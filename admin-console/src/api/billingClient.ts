import type {
  BillingOrder,
  BillingOverviewResponse,
  BillingPackage,
  LedgerEntry,
  TenantUsageAnalytics,
} from './billingTypes';

export interface HubBillingClient {
  getOverview(): Promise<BillingOverviewResponse>;
  getUsage(days?: number): Promise<TenantUsageAnalytics>;
  listPackages(): Promise<BillingPackage[]>;
  listOrders(): Promise<BillingOrder[]>;
  createOrder(input: {
    package_id: string;
    transfer_voucher: string;
    transfer_note?: string;
    invoice_title?: string;
    idempotency_key?: string;
  }): Promise<BillingOrder>;
  listLedger(limit?: number): Promise<LedgerEntry[]>;
  updateControls(input: {
    daily_alert_micros: number;
    actor_daily_limit_micros: number;
  }): Promise<void>;
}

const DEMO_PACKAGES: BillingPackage[] = [
  { id: 'pkg_starter_99', code: 'starter-99', title: '入门体验包', description: '适合小团队快速试用：¥99 实充 + ¥10 赠金', price_fen: 9900, grant_micros: 99_000_000, bonus_micros: 10_000_000, valid_days: 365, status: 'active', sort_order: 10 },
  { id: 'pkg_pro_499', code: 'pro-499', title: '团队标准包', description: '推荐成长团队：¥499 实充 + ¥80 赠金（永不过期本金）', price_fen: 49900, grant_micros: 499_000_000, bonus_micros: 80_000_000, valid_days: 0, status: 'active', sort_order: 20 },
  { id: 'pkg_enterprise_1999', code: 'enterprise-1999', title: '企业尊享包', description: '高频业务首选：¥1999 实充 + ¥400 赠金，支持对公开票', price_fen: 199900, grant_micros: 1_999_000_000, bonus_micros: 400_000_000, valid_days: 0, status: 'active', sort_order: 30 },
];

export function createHubBillingClient(opts: {
  baseUrl?: string;
  accessToken?: string | null;
  mode: 'live' | 'demo';
}): HubBillingClient {
  const baseUrl = (opts.baseUrl ?? '/hub/api').replace(/\/+$/, '');
  const isDemo = opts.mode === 'demo';
  const demoOrders: BillingOrder[] = [];
  let demoAlert = 50_000_000;
  let demoActorCap = 10_000_000;

  async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
    const headers: Record<string, string> = { 'Content-Type': 'application/json' };
    if (opts.accessToken) {
      headers['Authorization'] = `Bearer ${opts.accessToken}`;
    }
    const resp = await fetch(`${baseUrl}${path}`, {
      ...init,
      credentials: 'include',
      headers,
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      const msg = data?.error?.message || data?.error || data?.message || resp.statusText;
      throw new Error(typeof msg === 'string' ? msg : '账单服务请求失败');
    }
    return data as T;
  }

  return {
    async getOverview() {
      if (isDemo) {
        const soon = new Date(Date.now() + 5 * 86400_000).toISOString();
        return {
          key_mode: 'platform_managed',
          summary: {
            tenant_id: 'default',
            billing_mode: 'commercial',
            purchased_micros: 499_000_000,
            gift_micros: 50_000_000,
            expiring_soon_micros: 50_000_000,
            total_available_micros: 549_000_000,
            overdraft_micros: 0,
            credit_limit_micros: 100_000_000,
            daily_alert_micros: demoAlert,
            actor_daily_limit_micros: demoActorCap,
            active_grants: [
              { id: 'gr_demo_gift', tenant_id: 'default', source: 'onboarding_gift', initial_micros: 50_000_000, remaining_micros: 50_000_000, priority: 10, invoiceable: false, expires_at: soon, note: '新企业开通体验金', created_at: new Date().toISOString() },
              { id: 'gr_demo_buy', tenant_id: 'default', source: 'package_purchase', initial_micros: 499_000_000, remaining_micros: 499_000_000, priority: 50, invoiceable: true, note: '团队标准包实充本金', created_at: new Date().toISOString() },
            ],
          },
        };
      }
      return request<BillingOverviewResponse>('/control/v1/billing/overview');
    },
    async getUsage(days = 30) {
      if (isDemo) {
        const today = new Date().toISOString().slice(0, 10);
        return {
          days,
          total_requests: 128,
          total_tokens: 486_000,
          total_retail_micros: 12_450_000,
          by_day: [{ key: today, label: today, requests: 128, total_tokens: 486_000, retail_cost_micros: 12_450_000 }],
          by_scene: [
            { key: 'studio_map_plan', label: 'studio_map_plan', requests: 86, total_tokens: 340_000, retail_cost_micros: 9_200_000 },
            { key: 'agent_reasoning', label: 'agent_reasoning', requests: 42, total_tokens: 146_000, retail_cost_micros: 3_250_000 },
          ],
          by_actor: [{ key: 'chenfangjie', label: '陈方杰', requests: 128, total_tokens: 486_000, retail_cost_micros: 12_450_000 }],
          by_pack: [{ key: 'kp-mall', label: 'kp-mall', requests: 128, total_tokens: 486_000, retail_cost_micros: 12_450_000 }],
          recent_events: [
            { request_id: 'req_demo_1', scene_code: 'studio_map_plan', fde_user_id: 'u1', actor_name: '陈方杰', pack_id: 'kp-mall', client_app: 'studio', prompt_tokens: 2400, completion_tokens: 800, total_tokens: 3200, retail_cost_micros: 57_600, grant_pool: 'gift', created_at: new Date().toISOString() },
          ],
        };
      }
      return request<TenantUsageAnalytics>(`/control/v1/billing/usage?days=${days}`);
    },
    async listPackages() {
      if (isDemo) return [...DEMO_PACKAGES];
      const res = await request<{ packages: BillingPackage[] }>('/control/v1/billing/packages');
      return res.packages ?? [];
    },
    async listOrders() {
      if (isDemo) return [...demoOrders];
      const res = await request<{ orders: BillingOrder[] }>('/control/v1/billing/orders');
      return res.orders ?? [];
    },
    async createOrder(input) {
      if (isDemo) {
        const pkg = DEMO_PACKAGES.find((p) => p.id === input.package_id) ?? DEMO_PACKAGES[0];
        const ord: BillingOrder = {
          order_id: `ord_demo_${demoOrders.length + 1}`,
          tenant_id: 'default',
          package_id: pkg.id,
          package_title: pkg.title,
          amount_fen: pkg.price_fen,
          grant_micros: pkg.grant_micros,
          bonus_micros: pkg.bonus_micros,
          valid_days: pkg.valid_days,
          status: 'pending_review',
          transfer_voucher: input.transfer_voucher,
          transfer_note: input.transfer_note,
          invoice_title: input.invoice_title,
          created_at: new Date().toISOString(),
        };
        demoOrders.unshift(ord);
        return ord;
      }
      const res = await request<{ order: BillingOrder }>('/control/v1/billing/orders', {
        method: 'POST',
        body: JSON.stringify(input),
      });
      return res.order;
    },
    async listLedger(limit = 100) {
      if (isDemo) {
        return [
          { id: 'led_demo_1', entry_type: 'grant', delta_micros: 50_000_000, balance_after_micros: 50_000_000, actor: 'system', reason: '新企业开通体验金', created_at: new Date().toISOString() },
          { id: 'led_demo_2', entry_type: 'consume', delta_micros: -57_600, balance_after_micros: 49_942_400, actor: '陈方杰', reason: 'studio_map_plan', request_id: 'req_demo_1', created_at: new Date().toISOString() },
        ];
      }
      const res = await request<{ entries: LedgerEntry[] }>(`/control/v1/billing/ledger?limit=${limit}`);
      return res.entries ?? [];
    },
    async updateControls(input) {
      if (isDemo) {
        demoAlert = input.daily_alert_micros;
        demoActorCap = input.actor_daily_limit_micros;
        return;
      }
      await request('/control/v1/billing/controls', {
        method: 'PUT',
        body: JSON.stringify(input),
      });
    },
  };
}
