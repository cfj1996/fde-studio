import type { PlatformApiClient } from './platformClient';
import type {
  BillingOrder,
  BillingPackage,
  LedgerEntry,
  OpsProfitSummaryResponse,
  RetailPricingRule,
} from '../types/billing';

export interface OpsBillingApi {
  getProfitSummary(days?: number): Promise<OpsProfitSummaryResponse>;
  listRetailPricing(): Promise<RetailPricingRule[]>;
  upsertRetailPricing(rule: Partial<RetailPricingRule>): Promise<RetailPricingRule>;
  listPackages(): Promise<BillingPackage[]>;
  upsertPackage(pkg: Partial<BillingPackage>): Promise<BillingPackage>;
  grantTenant(tenantId: string, amountMicros: number, validDays: number, reason: string): Promise<void>;
  adjustTenant(tenantId: string, entryType: 'adjustment' | 'refund', deltaMicros: number, reason: string, refLedgerId?: string): Promise<void>;
  updateAccount(tenantId: string, payload: {
    billing_mode?: string;
    credit_limit_micros?: number;
    credit_expires_at?: string;
  }): Promise<void>;
  getTenantLedger(tenantId: string, limit?: number): Promise<{ entries: LedgerEntry[] }>;
  listOrders(status?: string): Promise<BillingOrder[]>;
  approveOrder(orderId: string): Promise<BillingOrder>;
  rejectOrder(orderId: string, reason: string): Promise<BillingOrder>;
}

const DEMO_RULES: RetailPricingRule[] = [
  { scene_code: 'studio_map_plan', title: 'Studio 全能规划与建模', billing_unit: 'token', input_micros_per_1m: 12_000_000, output_micros_per_1m: 36_000_000, unit_micros: 0, markup_bps: 13000, enabled: true, updated_by: 'system', updated_at: new Date().toISOString() },
  { scene_code: 'agent_reasoning', title: 'Agent 业务推理', billing_unit: 'token', input_micros_per_1m: 10_000_000, output_micros_per_1m: 30_000_000, unit_micros: 0, markup_bps: 13000, enabled: true, updated_by: 'system', updated_at: new Date().toISOString() },
];

const DEMO_PACKAGES: BillingPackage[] = [
  { id: 'pkg_starter_99', code: 'starter-99', title: '入门体验包', description: '¥99 实充 + ¥10 赠金', price_fen: 9900, grant_micros: 99_000_000, bonus_micros: 10_000_000, valid_days: 365, status: 'active', sort_order: 10, updated_at: new Date().toISOString() },
  { id: 'pkg_pro_499', code: 'pro-499', title: '团队标准包', description: '¥499 实充 + ¥80 赠金', price_fen: 49900, grant_micros: 499_000_000, bonus_micros: 80_000_000, valid_days: 0, status: 'active', sort_order: 20, updated_at: new Date().toISOString() },
];

export function createOpsBillingApi(client: PlatformApiClient): OpsBillingApi {
  const isDemo = () => client.getMode() === 'demo';
  const demoOrders: BillingOrder[] = [
    {
      order_id: 'ord_demo_001',
      tenant_id: 'tenant-acmecorp-retail',
      package_id: 'pkg_pro_499',
      package_title: '团队标准包',
      amount_fen: 49900,
      grant_micros: 499_000_000,
      bonus_micros: 80_000_000,
      valid_days: 0,
      status: 'pending_review',
      transfer_voucher: 'BANK-2026-00192',
      invoice_title: 'Acme Retail Ltd.',
      created_by: 'admin@acme.local',
      created_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    },
  ];
  const demoRules = [...DEMO_RULES];
  const demoPackages = [...DEMO_PACKAGES];
  let demoGiftMicros = 50_000_000;

  async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      'X-Vendor-Role': client.getRole(),
      'X-Vendor-Operator': client.getOperator(),
    };
    const token = client.getToken();
    if (token) headers['Authorization'] = `Bearer ${token}`;
    const resp = await fetch(`/ops/api${path}`, { ...init, credentials: 'include', headers });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      const msg = data?.error?.message || data?.message || resp.statusText;
      throw new Error(msg);
    }
    return data as T;
  }

  return {
    async getProfitSummary(days = 30) {
      if (isDemo()) {
        return {
          days,
          total_cost_cny_micros: 120_000_000,
          total_revenue_micros: 185_000_000,
          total_profit_micros: 65_000_000,
          total_balance_micros: 499_000_000 + demoGiftMicros,
          tenants: [
            {
              tenant_id: 'tenant-acmecorp-retail',
              tenant_name: 'Acme Retail',
              key_mode: 'platform_managed',
              plan: 'pro',
              billing_mode: 'commercial',
              total_available_micros: 499_000_000 + demoGiftMicros,
              gift_micros: demoGiftMicros,
              purchased_micros: 499_000_000,
              overdraft_micros: 0,
              credit_limit_micros: 100_000_000,
              total_requests: 320,
              total_tokens: 1_520_000,
              cost_cny_micros: 120_000_000,
              retail_revenue_micros: 185_000_000,
              gross_profit_micros: 65_000_000,
            },
          ],
        };
      }
      return request<OpsProfitSummaryResponse>(`/platform/v1/billing/profit-summary?days=${days}`);
    },
    async listRetailPricing() {
      if (isDemo()) return [...demoRules];
      const res = await request<{ rules: RetailPricingRule[] }>('/platform/v1/billing/retail-pricing');
      return res.rules ?? [];
    },
    async upsertRetailPricing(rule) {
      if (isDemo()) {
        const next = { ...demoRules[0], ...rule, updated_at: new Date().toISOString() } as RetailPricingRule;
        const idx = demoRules.findIndex((r) => r.scene_code === next.scene_code);
        if (idx >= 0) demoRules[idx] = next;
        else demoRules.push(next);
        return next;
      }
      const res = await request<{ rule: RetailPricingRule }>('/platform/v1/billing/retail-pricing', {
        method: 'PUT',
        body: JSON.stringify(rule),
      });
      return res.rule;
    },
    async listPackages() {
      if (isDemo()) return [...demoPackages];
      const res = await request<{ packages: BillingPackage[] }>('/platform/v1/billing/packages');
      return res.packages ?? [];
    },
    async upsertPackage(pkg) {
      if (isDemo()) {
        const next = { ...demoPackages[0], ...pkg, id: pkg.id || `pkg_${Date.now()}`, updated_at: new Date().toISOString() } as BillingPackage;
        const idx = demoPackages.findIndex((p) => p.id === next.id);
        if (idx >= 0) demoPackages[idx] = next;
        else demoPackages.push(next);
        return next;
      }
      const res = await request<{ package: BillingPackage }>('/platform/v1/billing/packages', {
        method: 'POST',
        body: JSON.stringify(pkg),
      });
      return res.package;
    },
    async grantTenant(tenantId, amountMicros, validDays, reason) {
      if (isDemo()) {
        demoGiftMicros += amountMicros;
        return;
      }
      await request(`/platform/v1/billing/tenants/${encodeURIComponent(tenantId)}/grant`, {
        method: 'POST',
        body: JSON.stringify({ amount_micros: amountMicros, valid_days: validDays, reason }),
      });
    },
    async adjustTenant(tenantId, entryType, deltaMicros, reason, refLedgerId) {
      if (isDemo()) return;
      await request(`/platform/v1/billing/tenants/${encodeURIComponent(tenantId)}/adjust`, {
        method: 'POST',
        body: JSON.stringify({ entry_type: entryType, delta_micros: deltaMicros, reason, ref_ledger_id: refLedgerId || '' }),
      });
    },
    async updateAccount(tenantId, payload) {
      if (isDemo()) return;
      await request(`/platform/v1/billing/tenants/${encodeURIComponent(tenantId)}/account`, {
        method: 'PUT',
        body: JSON.stringify(payload),
      });
    },
    async getTenantLedger(tenantId, limit = 100) {
      if (isDemo()) return { entries: [] };
      return request<{ entries: LedgerEntry[] }>(`/platform/v1/billing/tenants/${encodeURIComponent(tenantId)}/ledger?limit=${limit}`);
    },
    async listOrders(status = '') {
      if (isDemo()) return status ? demoOrders.filter((o) => o.status === status) : [...demoOrders];
      const q = status ? `?status=${encodeURIComponent(status)}` : '';
      const res = await request<{ orders: BillingOrder[] }>(`/platform/v1/billing/orders${q}`);
      return res.orders ?? [];
    },
    async approveOrder(orderId) {
      if (isDemo()) {
        const ord = demoOrders.find((o) => o.order_id === orderId)!;
        ord.status = 'paid';
        return { ...ord };
      }
      const res = await request<{ order: BillingOrder }>(`/platform/v1/billing/orders/${encodeURIComponent(orderId)}/approve`, {
        method: 'POST',
      });
      return res.order;
    },
    async rejectOrder(orderId, reason) {
      if (isDemo()) {
        const ord = demoOrders.find((o) => o.order_id === orderId)!;
        ord.status = 'rejected';
        ord.reject_reason = reason;
        return { ...ord };
      }
      const res = await request<{ order: BillingOrder }>(`/platform/v1/billing/orders/${encodeURIComponent(orderId)}/reject`, {
        method: 'POST',
        body: JSON.stringify({ reason }),
      });
      return res.order;
    },
  };
}
