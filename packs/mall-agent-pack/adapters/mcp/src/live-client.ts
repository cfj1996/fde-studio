import { RuntimeError } from "./runtime.ts";
import type {
  AfterSaleListFilter,
  AfterSaleRecord,
  CreateRefundInput,
  MallBackendAdapter,
  OrderRecord,
  RefundOptionRecord,
  RefundReasonOption,
  SiteInfo,
  SubOrderSummary,
} from "./types.ts";

export interface LiveClientConfig {
  baseUrl: string;
  sjid: string;
  siteName: string;
  token: string;
  username: string;
  storeId?: string;
  dryRun?: boolean;
  timeoutMs?: number;
}

interface ApiEnvelope<T = unknown> {
  code?: number | string;
  success?: boolean;
  message?: string;
  msg?: string;
  body?: T;
}

const REFUND_STATUS_MAP: Record<number, string> = {
  101: "pending(用户申请退款)",
  102: "processing(商家同意退款中)",
  103: "rejected(商家拒绝退款)",
  104: "success(退款成功)",
  201: "pending(申请退货退款)",
  202: "processing(商家同意退货)",
  203: "rejected(商家拒绝退货)",
  204: "processing(买家已填物流)",
  205: "processing(商家确认收货)",
  206: "rejected(商家拒绝收货)",
  207: "success(退货退款成功)",
  301: "processing(主动退款处理中)",
  302: "success(主动退款成功)",
  888: "closed(用户撤销)",
  889: "closed(超时关闭)",
};

const REFUND_STATUS_NAME_TO_CODE: Record<string, number> = {
  pending: 101,
  processing: 102,
  rejected: 103,
  success: 104,
  closed: 888,
};

export function parseJwtClaims(token: string): { merchantId?: string; userKey?: string; exp?: number } {
  try {
    const parts = token.split(".");
    if (parts.length < 2) return {};
    const jsonStr = Buffer.from(parts[1], "base64url").toString("utf8");
    const outer = JSON.parse(jsonStr) as { payload?: string; exp?: number };
    const result: { merchantId?: string; userKey?: string; exp?: number } = { exp: outer.exp };
    if (typeof outer.payload === "string") {
      const inner = JSON.parse(outer.payload) as { merchantId?: string; userKey?: string };
      if (inner.merchantId) result.merchantId = String(inner.merchantId);
      if (inner.userKey) result.userKey = String(inner.userKey);
    }
    return result;
  } catch {
    return {};
  }
}

function mapRefundStatus(code: unknown): string {
  const num = Number(code);
  if (Number.isFinite(num) && REFUND_STATUS_MAP[num]) {
    return REFUND_STATUS_MAP[num];
  }
  return code != null ? `status_${String(code)}` : "unknown";
}

function composeAddress(obj?: Record<string, unknown> | null): string {
  if (!obj) return "";
  const parts = [
    obj.receiverState,
    obj.receiverCity,
    obj.receiverDistrict,
    obj.receiverStreet,
    obj.receiverAddress,
  ]
    .filter((v) => typeof v === "string" && v.trim().length > 0)
    .map((v) => String(v).trim());
  return parts.join("");
}

export class LiveMallClient implements MallBackendAdapter {
  readonly mode = "live" as const;
  private readonly cfg: LiveClientConfig;

  constructor(cfg: LiveClientConfig) {
    this.cfg = {
      ...cfg,
      baseUrl: cfg.baseUrl.replace(/\/+$/, ""),
      timeoutMs: cfg.timeoutMs ?? 15000,
    };
  }

  resolveSite(siteId?: string, siteName?: string): SiteInfo | null {
    if (siteId && siteId.trim() === this.cfg.sjid) {
      return { site_id: this.cfg.sjid, site_name: this.cfg.siteName };
    }
    if (
      siteName &&
      (siteName.trim() === this.cfg.siteName || this.cfg.siteName.includes(siteName.trim()))
    ) {
      return { site_id: this.cfg.sjid, site_name: this.cfg.siteName };
    }
    return null;
  }

  private async requestJson<T>(
    method: "GET" | "POST",
    apiPath: string,
    options: { query?: Record<string, string | number | undefined>; body?: Record<string, unknown> } = {},
  ): Promise<T> {
    const url = new URL(`${this.cfg.baseUrl}${apiPath.startsWith("/") ? apiPath : `/${apiPath}`}`);
    if (options.query) {
      for (const [k, v] of Object.entries(options.query)) {
        if (v !== undefined && v !== null && v !== "") {
          url.searchParams.set(k, String(v));
        }
      }
    }

    const headers: Record<string, string> = {
      "x-c3-sjid": this.cfg.sjid,
      "x-c3-site": this.cfg.sjid,
      "x-c3-token": this.cfg.token,
      "x-c3-username": this.cfg.username || "-",
      Accept: "application/json",
    };
    if (this.cfg.storeId) {
      headers["x-c3-storeid"] = this.cfg.storeId;
    }
    if (method === "POST") {
      headers["Content-Type"] = "application/json";
    }

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), this.cfg.timeoutMs);

    let res: Response;
    try {
      res = await fetch(url, {
        method,
        headers,
        body: method === "POST" ? JSON.stringify(options.body ?? {}) : undefined,
        signal: controller.signal,
      });
    } catch (err) {
      clearTimeout(timer);
      throw new RuntimeError(
        "UPSTREAM_NETWORK_ERROR",
        `调用测试环境接口失败（${method} ${apiPath}）：${err instanceof Error ? err.message : String(err)}`,
        502,
      );
    } finally {
      clearTimeout(timer);
    }

    if (res.status === 401) {
      throw new RuntimeError("UPSTREAM_UNAUTHORIZED", "x-c3-token 已失效或无权限（HTTP 401），请更新临时 token。", 401);
    }

    let envelope: ApiEnvelope<T>;
    try {
      envelope = (await res.json()) as ApiEnvelope<T>;
    } catch {
      throw new RuntimeError(
        "UPSTREAM_INVALID_JSON",
        `上游接口 ${apiPath} 返回非 JSON 响应（HTTP ${res.status}）。`,
        502,
      );
    }

    const codeNum = Number(envelope.code);
    if (codeNum === 401) {
      throw new RuntimeError("UPSTREAM_UNAUTHORIZED", "x-c3-token 已失效（code=401），请更新临时 token。", 401);
    }

    const ok = envelope.success === true || envelope.code === 0 || envelope.code === "0" || envelope.code === "0000";
    if (!res.ok || !ok) {
      throw new RuntimeError(
        "UPSTREAM_BUSINESS_ERROR",
        `上游接口 ${apiPath} 返回错误（code=${String(envelope.code)}）：${envelope.message || envelope.msg || "未知错误"}`,
        res.ok ? 422 : res.status,
        { upstream_code: envelope.code, api_path: apiPath },
      );
    }

    return envelope.body as T;
  }

  private mapRawRefundRecord(raw: Record<string, unknown>): AfterSaleRecord {
    const orderObj = (raw.order && typeof raw.order === "object" ? raw.order : null) as Record<string, unknown> | null;
    const rawPhone =
      (typeof raw.applierPhone === "string" && raw.applierPhone) ||
      (typeof raw.receiverMobile === "string" && raw.receiverMobile) ||
      (typeof orderObj?.receiverMobile === "string" && orderObj.receiverMobile) ||
      "";
    const receiverMobile =
      (typeof raw.receiverMobile === "string" && raw.receiverMobile) ||
      (typeof orderObj?.receiverMobile === "string" && orderObj.receiverMobile) ||
      "";
    const statusCode = raw.status !== undefined && raw.status !== null ? Number(raw.status) : undefined;

    return {
      refund_id: raw.id !== undefined && raw.id !== null ? String(raw.id) : String(raw.refundNo ?? ""),
      refund_no: typeof raw.refundNo === "string" ? raw.refundNo : undefined,
      order_no: typeof raw.orderId === "string" ? raw.orderId : "",
      suborder_id: raw.orderItemId !== undefined && raw.orderItemId !== null ? String(raw.orderItemId) : "",
      site_id: raw.sjid !== undefined && raw.sjid !== null ? String(raw.sjid) : this.cfg.sjid,
      site_name: this.cfg.siteName,
      dept_id: (raw.deptid as string | number | null | undefined) ?? null,
      dept_name: typeof raw.deptName === "string" ? raw.deptName : null,
      goods_name: typeof raw.goodsName === "string" ? raw.goodsName : undefined,
      refund_status: mapRefundStatus(raw.status),
      refund_status_code: Number.isFinite(statusCode) ? statusCode : undefined,
      refund_mode: Number(raw.refundAll) === 1 ? "full" : "partial",
      refunded_amount: Number(raw.money ?? 0),
      include_freight: Number(raw.postFee ?? 0) > 0,
      reason_code: "",
      reason_label:
        (typeof raw.refundReason === "string" && raw.refundReason) ||
        (typeof raw.applierReason === "string" && raw.applierReason) ||
        "",
      buyer_phone: rawPhone,
      receiver_mobile: receiverMobile || undefined,
      receiver_address: composeAddress(orderObj),
      refund_channel: "原路退回",
      operator_name: typeof raw.updateBy === "string" ? raw.updateBy : this.cfg.username,
      created_at:
        (typeof raw.applierTime === "string" && raw.applierTime) ||
        (typeof raw.refundTime === "string" && raw.refundTime) ||
        "",
      refund_time: typeof raw.refundTime === "string" ? raw.refundTime : null,
    };
  }

  async listAfterSales(
    _siteId: string,
    filter: AfterSaleListFilter,
  ): Promise<{ records: AfterSaleRecord[]; total_count: number }> {
    const body: Record<string, unknown> = {
      pageNo: filter.page,
      pageSize: filter.page_size,
      orderBy: 2,
    };
    if (filter.order_no) body.orderNo = filter.order_no;
    if (filter.refund_no) body.refundNo = filter.refund_no;
    if (filter.keyword) body.keyword = filter.keyword;
    if (filter.refund_status) {
      const asNum = Number(filter.refund_status);
      if (Number.isInteger(asNum)) {
        body.refundStatus = asNum;
      } else if (REFUND_STATUS_NAME_TO_CODE[filter.refund_status]) {
        body.refundStatus = REFUND_STATUS_NAME_TO_CODE[filter.refund_status];
      }
    }
    const effectiveStoreId = filter.store_id || this.cfg.storeId;
    if (effectiveStoreId) {
      const asNum = Number(effectiveStoreId);
      body.storeIdList = [Number.isFinite(asNum) ? asNum : effectiveStoreId];
    }

    const resBody = await this.requestJson<{
      records?: Array<Record<string, unknown>>;
      total?: number;
    }>("POST", "/mall-extend/refund/pageQuery", { body });

    const rawRecords = Array.isArray(resBody?.records) ? resBody.records : [];
    const records = rawRecords.map((item) => this.mapRawRefundRecord(item));
    const total = Number(resBody?.total ?? records.length);

    return {
      records,
      total_count: Number.isFinite(total) ? total : records.length,
    };
  }

  async getOrder(orderNo: string): Promise<OrderRecord | undefined> {
    const raw = await this.requestJson<Record<string, unknown>>(
      "GET",
      `/order/admin/order/detailInfo/${encodeURIComponent(orderNo)}`,
    );
    if (!raw || !raw.tid) {
      return undefined;
    }

    const detailArr = Array.isArray(raw.detail) ? (raw.detail as Array<Record<string, unknown>>) : [];
    const suborders: SubOrderSummary[] = detailArr.map((item) => ({
      suborder_id: String(item.oid ?? ""),
      title: String(item.title ?? ""),
      num: Number(item.num ?? 0),
      payment: Number(item.payment ?? 0),
      num_iid: item.numIid != null ? Number(item.numIid) : null,
      sku_id: item.skuId != null ? Number(item.skuId) : null,
      sku_unique_code: item.skuUniqueCode != null ? String(item.skuUniqueCode) : null,
      refund_state_name: typeof item.refundStateName === "string" ? item.refundStateName : null,
      refunded_fee: item.refundedFee != null ? Number(item.refundedFee) : null,
      unable_refund_explain: typeof item.unableRefundExplain === "string" ? item.unableRefundExplain : null,
      is_show_refund: typeof item.isShowRefund === "boolean" ? item.isShowRefund : undefined,
    }));

    const first = suborders[0];
    const refundedTotal = suborders.reduce((sum, s) => sum + (s.refunded_fee ?? 0), 0);

    return {
      order_no: String(raw.tid),
      suborder_id: first ? first.suborder_id : "",
      site_id: this.cfg.sjid,
      site_name: this.cfg.siteName,
      dept_id: (raw.deptId as string | number | null | undefined) ?? null,
      dept_name: typeof raw.deptName === "string" ? raw.deptName : null,
      item_title: first ? first.title : "",
      paid_amount: Number(raw.payment ?? 0),
      freight_amount: Number(raw.postFee ?? 0),
      refunded_total: Math.round(refundedTotal * 100) / 100,
      order_status: String(raw.status ?? ""),
      show_order_status: typeof raw.showOrderStatus === "string" ? raw.showOrderStatus : undefined,
      buyer_name: String(raw.receiverName || raw.buyerNick || ""),
      buyer_phone: String(raw.agentMobile || raw.receiverMobile || ""),
      receiver_mobile: typeof raw.receiverMobile === "string" ? raw.receiverMobile : undefined,
      receiver_address: composeAddress(raw),
      buyer_note: typeof raw.buyerMessage === "string" && raw.buyerMessage.trim() ? raw.buyerMessage : undefined,
      created_at: typeof raw.intime === "string" ? raw.intime : "",
      suborders,
    };
  }

  async getRefundOptions(orderNo: string, suborderId?: string): Promise<RefundOptionRecord | undefined> {
    let resolvedOid = suborderId?.trim();
    if (!resolvedOid) {
      const order = await this.getOrder(orderNo);
      if (!order) {
        return undefined;
      }
      if (order.suborders && order.suborders.length > 1) {
        throw new RuntimeError(
          "SUBORDER_REQUIRED",
          `订单 ${orderNo} 包含 ${order.suborders.length} 个子订单（${order.suborders.map((s) => `${s.suborder_id}:${s.title}`).join("；")}），请明确传入 suborder_id（oid）。`,
          400,
        );
      }
      resolvedOid = order.suborder_id;
    }
    if (!resolvedOid) {
      throw new RuntimeError("MISSING_SUBORDER_ID", `无法从订单 ${orderNo} 解析子订单号（oid）。`, 400);
    }

    const raw = await this.requestJson<Record<string, unknown>>("GET", "/order/merchant/queryRefund", {
      query: { tid: orderNo, oid: resolvedOid },
    });
    if (!raw) {
      return undefined;
    }

    const rawMax = raw.maxRefundMoney;
    const maxAmount =
      rawMax === null || rawMax === undefined || rawMax === ""
        ? null
        : Number.isFinite(Number(rawMax))
          ? Number(rawMax)
          : null;

    const rawReasons = Array.isArray(raw.refundReasons)
      ? (raw.refundReasons as Array<Record<string, unknown>>)
      : [];
    const reasons: RefundReasonOption[] = rawReasons.map((r) => ({
      label: String(r.dictName ?? r.label ?? r.dictCode ?? ""),
      value: String(r.dictCode ?? r.value ?? ""),
    }));

    const rawTypes = Array.isArray(raw.refundTypes)
      ? (raw.refundTypes as Array<Record<string, unknown>>)
      : [];
    const refund_types: RefundReasonOption[] = rawTypes.map((t) => ({
      label: String(t.dictName ?? t.label ?? t.dictCode ?? ""),
      value: String(t.dictCode ?? t.value ?? ""),
    }));

    const goods = (raw.merchantRefundGoodsVO && typeof raw.merchantRefundGoodsVO === "object"
      ? raw.merchantRefundGoodsVO
      : {}) as Record<string, unknown>;

    return {
      order_no: orderNo,
      suborder_id: resolvedOid,
      site_id: this.cfg.sjid,
      max_amount: maxAmount,
      max_quantity: Number(goods.leftNum ?? goods.num ?? 0),
      already_refunded: raw.refundMoney != null ? Number(raw.refundMoney) : null,
      can_refund_freight: Boolean(raw.tradingPostfee),
      freight_amount: Number(raw.postFee ?? 0),
      unverified_reason:
        maxAmount === null
          ? "上游 /order/merchant/queryRefund 返回的 maxRefundMoney 为 null（未核实，null ≠ 0），已阻断提交。"
          : undefined,
      reasons,
      refund_types,
      merchant_refund_goods: {
        title: typeof goods.title === "string" ? goods.title : undefined,
        num: goods.num != null ? Number(goods.num) : undefined,
        left_num: goods.leftNum != null ? Number(goods.leftNum) : undefined,
        num_iid: goods.numIid != null ? Number(goods.numIid) : null,
        sku_id: goods.skuId != null ? Number(goods.skuId) : null,
        sku_unique_code: goods.skuUniqueCode != null ? String(goods.skuUniqueCode) : null,
        payment: goods.payment != null ? Number(goods.payment) : undefined,
      },
    };
  }

  async getAfterSaleById(refundIdOrNo: string): Promise<AfterSaleRecord | undefined> {
    let numericId = refundIdOrNo.trim();
    if (!/^\d+$/.test(numericId)) {
      const lookup = await this.listAfterSales(this.cfg.sjid, {
        refund_no: numericId,
        page: 1,
        page_size: 1,
      });
      if (lookup.records.length === 0) {
        return undefined;
      }
      numericId = lookup.records[0].refund_id;
    }

    const raw = await this.requestJson<Record<string, unknown>>(
      "GET",
      "/mall-extend/refund/combine/getByRefundId",
      { query: { refundId: numericId } },
    );
    if (!raw || !raw.refund || typeof raw.refund !== "object") {
      return undefined;
    }

    const refundObj = raw.refund as Record<string, unknown>;
    const agentObj = (raw.agent && typeof raw.agent === "object" ? raw.agent : null) as Record<string, unknown> | null;
    const mapped = this.mapRawRefundRecord(refundObj);
    if (!mapped.buyer_phone && typeof agentObj?.mobile === "string") {
      mapped.buyer_phone = agentObj.mobile;
    }
    return mapped;
  }

  async createRefundRecord(params: CreateRefundInput): Promise<{ refund_id: string; record?: AfterSaleRecord }> {
    const goods = params.refund_options.merchant_refund_goods || {};
    const defaultRefundType = params.refund_options.refund_types?.[0]?.value ?? "1";
    const refundTypeVal = /^\d+$/.test(defaultRefundType) ? Number(defaultRefundType) : defaultRefundType;
    const refundReasonVal = /^\d+$/.test(params.reason_code) ? Number(params.reason_code) : params.reason_code;
    const oidVal = /^\d+$/.test(params.suborder_id) ? Number(params.suborder_id) : params.suborder_id;

    const payload: Record<string, unknown> = {
      tid: params.order_no,
      oid: oidVal,
      returnAmount: Math.round(params.refund_amount * 100) / 100,
      maxRefundMoney: params.max_amount,
      goodsNum: goods.num ?? 1,
      num: goods.num ?? 1,
      numIid: goods.num_iid ?? undefined,
      skuId: goods.sku_id ?? null,
      skuUniqueCode: goods.sku_unique_code ?? "0",
      refundType: refundTypeVal,
      refundReason: refundReasonVal,
      refundRemark: params.refund_remark || "",
      postFee: params.include_freight,
      deductComm: false,
      deductCommission: false,
      orderRefundIncome: {},
      markPayment: false,
      assistsUsersRefund: 1,
      refundTeamLeader: false,
      refundStoreLeader: false,
      refundStoreManager: false,
    };

    if (this.cfg.dryRun) {
      throw new RuntimeError(
        "DRY_RUN_BLOCKED",
        `当前处于 MALL_DEMO_DRY_RUN=1 演练模式，已拦截真实提交 /micro/mall-extend/merchant/refund（校验均已通过，拟退 ¥${payload.returnAmount}）。`,
        422,
        { dry_run_payload: payload },
      );
    }

    const resBody = await this.requestJson<Record<string, unknown> | boolean | null>(
      "POST",
      "/mall-extend/merchant/refund",
      { body: payload },
    );

    if (resBody === false) {
      throw new RuntimeError("UPSTREAM_REFUND_FAILED", "主动退款提交返回 false，请人工核查订单状态。", 422);
    }

    if (resBody && typeof resBody === "object" && resBody.id != null) {
      return {
        refund_id: String(resBody.id),
        record: this.mapRawRefundRecord(resBody),
      };
    }

    // Fallback readback discovery: query latest after-sale for this order_no
    const latest = await this.listAfterSales(this.cfg.sjid, {
      order_no: params.order_no,
      page: 1,
      page_size: 5,
    });
    if (latest.records.length > 0) {
      return {
        refund_id: latest.records[0].refund_id,
        record: latest.records[0],
      };
    }

    throw new RuntimeError(
      "READBACK_PENDING",
      "主动退款请求已受理，但暂未立即查到新售后单（可能异步生效中），请稍后通过售后列表核对，切勿重复提交！",
      202,
    );
  }
}
