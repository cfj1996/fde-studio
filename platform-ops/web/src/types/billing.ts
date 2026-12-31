export interface RetailPricingRule {
  scene_code: string;
  title: string;
  billing_unit: string;
  input_micros_per_1m: number;
  output_micros_per_1m: number;
  unit_micros: number;
  markup_bps: number;
  enabled: boolean;
  updated_by: string;
  updated_at: string;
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
  updated_at: string;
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
  reviewed_at?: string;
  reject_reason?: string;
  created_at: string;
  updated_at: string;
}

export interface LedgerEntry {
  id: string;
  tenant_id: string;
  request_id?: string;
  grant_id?: string;
  order_id?: string;
  ref_ledger_id?: string;
  entry_type: string;
  delta_micros: number;
  balance_after_micros: number;
  actor?: string;
  reason?: string;
  created_at: string;
}

export interface OpsTenantProfitRow {
  tenant_id: string;
  tenant_name: string;
  key_mode: string;
  plan: string;
  billing_mode: 'commercial' | 'internal' | 'test' | string;
  total_available_micros: number;
  gift_micros: number;
  purchased_micros: number;
  overdraft_micros: number;
  credit_limit_micros: number;
  total_requests: number;
  total_tokens: number;
  cost_cny_micros: number;
  retail_revenue_micros: number;
  gross_profit_micros: number;
}

export interface OpsProfitSummaryResponse {
  days: number;
  total_cost_cny_micros: number;
  total_revenue_micros: number;
  total_profit_micros: number;
  total_balance_micros: number;
  tenants: OpsTenantProfitRow[];
}

export const MICROS_PER_CNY = 1_000_000;

export function formatCNYFromMicros(micros: number, digits = 2): string {
  const val = (micros || 0) / MICROS_PER_CNY;
  return `¥${val.toFixed(digits)}`;
}

export function formatCNYFromFen(fen: number): string {
  return `¥${((fen || 0) / 100).toFixed(2)}`;
}

export function cnyToMicros(cny: number): number {
  return Math.round((Number(cny) || 0) * MICROS_PER_CNY);
}
