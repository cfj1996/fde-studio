export interface CreditGrant {
  id: string;
  tenant_id: string;
  source: string;
  order_id?: string;
  initial_micros: number;
  remaining_micros: number;
  priority: number;
  invoiceable: boolean;
  expires_at?: string;
  note?: string;
  created_at: string;
}

export interface TenantBalanceSummary {
  tenant_id: string;
  billing_mode: 'commercial' | 'internal' | 'test' | string;
  purchased_micros: number;
  gift_micros: number;
  expiring_soon_micros: number;
  total_available_micros: number;
  overdraft_micros: number;
  credit_limit_micros: number;
  credit_expires_at?: string;
  daily_alert_micros: number;
  actor_daily_limit_micros: number;
  active_grants: CreditGrant[];
}

export interface BillingOverviewResponse {
  summary: TenantBalanceSummary;
  key_mode: string;
}

export interface DimensionUsageStat {
  key: string;
  label: string;
  requests: number;
  total_tokens: number;
  retail_cost_micros: number;
}

export interface CustomerUsageEvent {
  request_id: string;
  scene_code: string;
  fde_user_id?: string;
  actor_name?: string;
  pack_id?: string;
  client_app?: string;
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  retail_cost_micros: number;
  grant_pool: string;
  created_at: string;
}

export interface TenantUsageAnalytics {
  days: number;
  total_requests: number;
  total_tokens: number;
  total_retail_micros: number;
  by_day: DimensionUsageStat[];
  by_scene: DimensionUsageStat[];
  by_actor: DimensionUsageStat[];
  by_pack: DimensionUsageStat[];
  recent_events: CustomerUsageEvent[];
}

export interface BillingPackage {
  id: string;
  code: string;
  title: string;
  description: string;
  price_fen: number;
  grant_micros: number;
  bonus_micros: number;
  valid_days: number;
  status: string;
  sort_order: number;
}

export interface BillingOrder {
  order_id: string;
  tenant_id: string;
  package_id: string;
  package_title: string;
  amount_fen: number;
  grant_micros: number;
  bonus_micros: number;
  valid_days: number;
  status: 'pending_review' | 'paid' | 'rejected' | 'cancelled' | string;
  transfer_voucher?: string;
  transfer_note?: string;
  invoice_title?: string;
  created_by?: string;
  reviewed_by?: string;
  reject_reason?: string;
  created_at: string;
}

export interface LedgerEntry {
  id: string;
  entry_type: string;
  delta_micros: number;
  balance_after_micros: number;
  actor?: string;
  reason?: string;
  order_id?: string;
  request_id?: string;
  created_at: string;
}

export const MICROS_PER_CNY = 1_000_000;

export function formatCNYFromMicros(micros: number, digits = 2): string {
  return `¥${((micros || 0) / MICROS_PER_CNY).toFixed(digits)}`;
}

export function formatCNYFromFen(fen: number): string {
  return `¥${((fen || 0) / 100).toFixed(2)}`;
}
