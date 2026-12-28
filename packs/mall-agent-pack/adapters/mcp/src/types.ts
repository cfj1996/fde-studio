export interface AuthSession {
  actor_id: string;
  actor_name: string;
  active_site_id: string;
  active_site_name: string;
  active_store_id?: string;
  active_store_name?: string;
  granted_permissions: string[];
  revoked?: boolean;
  mode: "mock" | "live";
}

export interface ModuleEntry {
  module_id: string;
  system_id: string;
  domain: string;
  title: string;
  kind: "read" | "mutation";
  version: string;
  status: string;
  contract_digest?: string;
  keywords: string[];
  required_permissions: string[];
  unauthorized_policy?: "explain" | "hidden";
  pii_fields?: string[];
  risk_notice?: string;
  upstream?: string[];
  downstream?: string[];
  path: string;
  has_guide: boolean;
  has_ui_spec: boolean;
  has_contract: boolean;
}

export interface PackIndex {
  pack_name: string;
  system_id: string;
  version: string;
  module_count: number;
  modules: ModuleEntry[];
}

export interface UiFieldOption {
  label: string;
  value: string | number | boolean;
}

export interface UiFieldSpec {
  id: string;
  label: string;
  type: "text" | "number" | "radio" | "select" | "checkbox" | "date" | "oss_media";
  required?: boolean;
  options?: UiFieldOption[];
  options_from?: string;
  min?: number;
  max_from?: string;
  visible_when?: {
    field: string;
    equals: string | number | boolean;
  };
}

export interface UiSpec {
  spec_version: string;
  module_id: string;
  targets: {
    native_react: boolean;
    hosted_web: boolean;
    text_fallback: boolean;
  };
  views: {
    input_form?: {
      component: string;
      title: string;
      fields: UiFieldSpec[];
    };
    approval_card?: {
      component: string;
      title: string;
      diff_fields: string[];
      risk_notice: string;
    };
    result_card?: {
      component: string;
      title: string;
      columns?: Array<{ key: string; label: string }>;
      pagination?: {
        max_page_size: number;
        projection_fields: string[];
      };
      truth_bindings: string[];
    };
    text_fallback?: {
      prompt_template: string;
      approval_link_template: string;
    };
  };
}

export interface LoadedModule {
  meta: ModuleEntry;
  guide: string;
  ui_spec: UiSpec | null;
  contract_raw: string | null;
}

export interface SiteInfo {
  site_id: string;
  site_name: string;
}

export interface RefundReasonOption {
  label: string;
  value: string;
}

export interface SubOrderSummary {
  suborder_id: string;
  title: string;
  num: number;
  payment: number;
  num_iid?: number | null;
  sku_id?: number | null;
  sku_unique_code?: string | null;
  refund_state_name?: string | null;
  refunded_fee?: number | null;
  unable_refund_explain?: string | null;
  is_show_refund?: boolean;
}

export interface OrderRecord {
  order_no: string;
  suborder_id: string;
  site_id: string;
  site_name: string;
  dept_id?: string | number | null;
  dept_name?: string | null;
  item_title: string;
  paid_amount: number;
  freight_amount: number;
  refunded_total: number;
  order_status: string;
  show_order_status?: string;
  buyer_name: string;
  buyer_phone: string;
  receiver_mobile?: string;
  receiver_address: string;
  buyer_note?: string;
  created_at: string;
  suborders?: SubOrderSummary[];
}

export interface MerchantRefundGoodsMeta {
  title?: string;
  num?: number;
  left_num?: number;
  num_iid?: number | null;
  sku_id?: number | null;
  sku_unique_code?: string | null;
  payment?: number;
}

export interface RefundOptionRecord {
  order_no: string;
  suborder_id: string;
  site_id: string;
  max_amount: number | null;
  max_quantity: number;
  already_refunded?: number | null;
  can_refund_freight: boolean;
  freight_amount: number;
  unverified_reason?: string;
  reasons: RefundReasonOption[];
  refund_types?: RefundReasonOption[];
  merchant_refund_goods?: MerchantRefundGoodsMeta;
}

export interface AfterSaleRecord {
  refund_id: string;
  refund_no?: string;
  order_no: string;
  suborder_id: string;
  site_id: string;
  site_name: string;
  dept_id?: string | number | null;
  dept_name?: string | null;
  goods_name?: string;
  refund_status: string;
  refund_status_code?: number;
  refund_mode: "full" | "partial";
  refunded_amount: number;
  include_freight: boolean;
  reason_code: string;
  reason_label: string;
  buyer_phone: string;
  receiver_mobile?: string;
  receiver_address: string;
  refund_channel: string;
  operator_name: string;
  created_at: string;
  refund_time?: string | null;
}

export interface StagedDraftValues {
  order_no: string;
  suborder_id: string;
  refund_mode: "full" | "partial";
  refund_amount?: number;
  reason_code?: string;
  refund_remark?: string;
  include_freight: boolean;
}

export interface ChangeRecord {
  change_id: string;
  module_id: string;
  module_version: string;
  contract_digest: string;
  actor_id: string;
  actor_name: string;
  site_id: string;
  site_name: string;
  status: "awaiting_approval" | "blocked" | "applied" | "rejected";
  blocked: boolean;
  blocked_code?: string;
  blocked_reason?: string;
  snapshot_hash: string;
  active_token: string | null;
  issued_token_hash: string;
  created_at: string;
  expires_at: string;
  confirmed_at?: string;
  draft: StagedDraftValues;
  authoritative_upstream: {
    order_detail: Record<string, unknown>;
    refund_options: RefundOptionRecord;
  };
  readback: Record<string, unknown> | null;
}

export interface AfterSaleListFilter {
  order_no?: string;
  refund_no?: string;
  keyword?: string;
  refund_status?: string;
  store_id?: string;
  page: number;
  page_size: number;
}

export interface CreateRefundInput {
  order_no: string;
  suborder_id: string;
  refund_mode: "full" | "partial";
  refund_amount: number;
  max_amount: number;
  include_freight: boolean;
  reason_code: string;
  reason_label: string;
  refund_remark?: string;
  operator_name: string;
  refund_options: RefundOptionRecord;
}

export interface MallBackendAdapter {
  readonly mode: "mock" | "live";
  resolveSite(siteId?: string, siteName?: string): SiteInfo | null;
  getOrder(orderNo: string): Promise<OrderRecord | undefined>;
  getRefundOptions(orderNo: string, suborderId?: string): Promise<RefundOptionRecord | undefined>;
  getAfterSaleById(refundIdOrNo: string): Promise<AfterSaleRecord | undefined>;
  listAfterSales(
    siteId: string,
    filter: AfterSaleListFilter,
  ): Promise<{ records: AfterSaleRecord[]; total_count: number }>;
  createRefundRecord(params: CreateRefundInput): Promise<{ refund_id: string; record?: AfterSaleRecord }>;
}
