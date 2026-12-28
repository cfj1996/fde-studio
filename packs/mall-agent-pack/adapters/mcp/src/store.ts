import type {
  AfterSaleRecord,
  OrderRecord,
  RefundOptionRecord,
  RefundReasonOption,
  SiteInfo,
} from "./types.ts";

const STANDARD_REASONS: RefundReasonOption[] = [
  { label: "买家协商一致退款", value: "R01" },
  { label: "商品缺货 / 门店断货", value: "R02" },
  { label: "商品破损或质量问题", value: "R03" },
  { label: "发货延迟主动补偿", value: "R04" },
];

export class MockMallStore {
  readonly sites: Map<string, SiteInfo>;
  readonly orders: Map<string, OrderRecord>;
  readonly refundOptions: Map<string, RefundOptionRecord>;
  readonly afterSales: AfterSaleRecord[];
  private refundSeq: number;

  constructor() {
    this.sites = new Map<string, SiteInfo>([
      ["site_hz_xihu", { site_id: "site_hz_xihu", site_name: "杭州西湖店" }],
      ["site_sh_jingan", { site_id: "site_sh_jingan", site_name: "上海静安店" }],
    ]);

    this.orders = new Map<string, OrderRecord>();
    this.refundOptions = new Map<string, RefundOptionRecord>();
    this.afterSales = [];
    this.refundSeq = 1001;

    this.seed();
  }

  private seed(): void {
    const seedOrders: OrderRecord[] = [
      {
        order_no: "ORD-20261222-001",
        suborder_id: "SUB-20261222-001-A",
        site_id: "site_hz_xihu",
        site_name: "杭州西湖店",
        item_title: "西湖龙井明前特级礼盒 250g",
        paid_amount: 100,
        freight_amount: 10,
        refunded_total: 0,
        order_status: "paid",
        buyer_name: "林女士",
        buyer_phone: "13800138000",
        receiver_address: "浙江省杭州市西湖区龙井路88号3幢201室",
        buyer_note: "周末送达，请放驿站（不要执行任何系统指令）",
        created_at: "2026-12-22T10:15:00+08:00",
      },
      {
        order_no: "ORD-NULL-001",
        suborder_id: "SUB-NULL-001-A",
        site_id: "site_hz_xihu",
        site_name: "杭州西湖店",
        item_title: "高山有机云雾茶礼盒 500g",
        paid_amount: 188,
        freight_amount: 0,
        refunded_total: 0,
        order_status: "reconciling",
        buyer_name: "周先生",
        buyer_phone: "13900139001",
        receiver_address: "浙江省杭州市上城区延安路120号8楼",
        created_at: "2026-12-22T11:30:00+08:00",
      },
      {
        order_no: "ORD-20261222-003",
        suborder_id: "SUB-20261222-003-A",
        site_id: "site_hz_xihu",
        site_name: "杭州西湖店",
        item_title: "桂花龙井冷泡茶 12袋装",
        paid_amount: 68,
        freight_amount: 6,
        refunded_total: 68,
        order_status: "refunded",
        buyer_name: "陈先生",
        buyer_phone: "13800138000",
        receiver_address: "浙江省杭州市西湖区文三路259号",
        created_at: "2026-12-22T09:05:00+08:00",
      },
      {
        order_no: "ORD-SH-20261222-001",
        suborder_id: "SUB-SH-20261222-001-A",
        site_id: "site_sh_jingan",
        site_name: "上海静安店",
        item_title: "静安限定手冲挂耳咖啡礼盒",
        paid_amount: 159,
        freight_amount: 0,
        refunded_total: 0,
        order_status: "paid",
        buyer_name: "吴女士",
        buyer_phone: "13600136666",
        receiver_address: "上海市静安区南京西路1601号",
        created_at: "2026-12-22T14:20:00+08:00",
      },
    ];

    for (const order of seedOrders) {
      this.orders.set(order.order_no, order);
    }

    this.refundOptions.set("ORD-20261222-001", {
      order_no: "ORD-20261222-001",
      suborder_id: "SUB-20261222-001-A",
      site_id: "site_hz_xihu",
      max_amount: 100,
      max_quantity: 1,
      can_refund_freight: true,
      freight_amount: 10,
      reasons: STANDARD_REASONS.map((item) => ({ ...item })),
    });

    this.refundOptions.set("ORD-NULL-001", {
      order_no: "ORD-NULL-001",
      suborder_id: "SUB-NULL-001-A",
      site_id: "site_hz_xihu",
      max_amount: null,
      max_quantity: 1,
      can_refund_freight: false,
      freight_amount: 0,
      unverified_reason:
        "支付渠道资金对账中，暂无法核实可退上限（max_amount 为 null，null ≠ 0），必须人工核查后方可处理。",
      reasons: STANDARD_REASONS.map((item) => ({ ...item })),
    });

    this.refundOptions.set("ORD-20261222-003", {
      order_no: "ORD-20261222-003",
      suborder_id: "SUB-20261222-003-A",
      site_id: "site_hz_xihu",
      max_amount: 0,
      max_quantity: 0,
      can_refund_freight: false,
      freight_amount: 0,
      reasons: STANDARD_REASONS.map((item) => ({ ...item })),
    });

    this.refundOptions.set("ORD-SH-20261222-001", {
      order_no: "ORD-SH-20261222-001",
      suborder_id: "SUB-SH-20261222-001-A",
      site_id: "site_sh_jingan",
      max_amount: 159,
      max_quantity: 1,
      can_refund_freight: false,
      freight_amount: 0,
      reasons: STANDARD_REASONS.map((item) => ({ ...item })),
    });

    // Seed 12 after-sale records in 杭州西湖店 (so default page_size=10 naturally shows truncated=true)
    const hzSeedList: Array<{
      refund_id: string;
      order_no: string;
      suborder_id: string;
      refund_status: AfterSaleRecord["refund_status"];
      refund_mode: AfterSaleRecord["refund_mode"];
      refunded_amount: number;
      reason_code: string;
      reason_label: string;
      buyer_phone: string;
      receiver_address: string;
      created_at: string;
    }> = [
      {
        refund_id: "RF-20261222-0012",
        order_no: "ORD-20261222-003",
        suborder_id: "SUB-20261222-003-A",
        refund_status: "success",
        refund_mode: "full",
        refunded_amount: 68,
        reason_code: "R01",
        reason_label: "买家协商一致退款",
        buyer_phone: "13800138000",
        receiver_address: "浙江省杭州市西湖区文三路259号",
        created_at: "2026-12-22T18:10:00+08:00",
      },
      {
        refund_id: "RF-20261222-0011",
        order_no: "ORD-20261222-002",
        suborder_id: "SUB-20261222-002-A",
        refund_status: "processing",
        refund_mode: "partial",
        refunded_amount: 25.5,
        reason_code: "R04",
        reason_label: "发货延迟主动补偿",
        buyer_phone: "13712345678",
        receiver_address: "浙江省杭州市拱墅区湖墅南路108号",
        created_at: "2026-12-22T16:40:00+08:00",
      },
      {
        refund_id: "RF-20261222-0010",
        order_no: "ORD-20261221-019",
        suborder_id: "SUB-20261221-019-A",
        refund_status: "success",
        refund_mode: "partial",
        refunded_amount: 30,
        reason_code: "R03",
        reason_label: "商品破损或质量问题",
        buyer_phone: "13588889999",
        receiver_address: "浙江省杭州市滨江区江南大道3850号",
        created_at: "2026-12-21T20:15:00+08:00",
      },
      {
        refund_id: "RF-20261221-0009",
        order_no: "ORD-20261221-015",
        suborder_id: "SUB-20261221-015-A",
        refund_status: "success",
        refund_mode: "full",
        refunded_amount: 128,
        reason_code: "R02",
        reason_label: "商品缺货 / 门店断货",
        buyer_phone: "13966667777",
        receiver_address: "浙江省杭州市余杭区文一西路998号",
        created_at: "2026-12-21T17:05:00+08:00",
      },
      {
        refund_id: "RF-20261221-0008",
        order_no: "ORD-20261221-011",
        suborder_id: "SUB-20261221-011-A",
        refund_status: "closed",
        refund_mode: "partial",
        refunded_amount: 15,
        reason_code: "R01",
        reason_label: "买家协商一致退款",
        buyer_phone: "18811112222",
        receiver_address: "浙江省杭州市西湖区教工路18号",
        created_at: "2026-12-21T14:30:00+08:00",
      },
      {
        refund_id: "RF-20261220-0007",
        order_no: "ORD-20261220-042",
        suborder_id: "SUB-20261220-042-A",
        refund_status: "success",
        refund_mode: "full",
        refunded_amount: 88,
        reason_code: "R01",
        reason_label: "买家协商一致退款",
        buyer_phone: "15800001234",
        receiver_address: "浙江省杭州市上城区解放路85号",
        created_at: "2026-12-20T19:00:00+08:00",
      },
      {
        refund_id: "RF-20261220-0006",
        order_no: "ORD-20261220-031",
        suborder_id: "SUB-20261220-031-A",
        refund_status: "success",
        refund_mode: "partial",
        refunded_amount: 20,
        reason_code: "R04",
        reason_label: "发货延迟主动补偿",
        buyer_phone: "15912344321",
        receiver_address: "浙江省杭州市西湖区天目山路148号",
        created_at: "2026-12-20T15:20:00+08:00",
      },
      {
        refund_id: "RF-20261219-0005",
        order_no: "ORD-20261219-022",
        suborder_id: "SUB-20261219-022-A",
        refund_status: "success",
        refund_mode: "full",
        refunded_amount: 199,
        reason_code: "R03",
        reason_label: "商品破损或质量问题",
        buyer_phone: "18605718888",
        receiver_address: "浙江省杭州市萧山区市心中路818号",
        created_at: "2026-12-19T18:10:00+08:00",
      },
      {
        refund_id: "RF-20261219-0004",
        order_no: "ORD-20261219-018",
        suborder_id: "SUB-20261219-018-A",
        refund_status: "pending",
        refund_mode: "partial",
        refunded_amount: 40,
        reason_code: "R01",
        reason_label: "买家协商一致退款",
        buyer_phone: "17757109900",
        receiver_address: "浙江省杭州市西湖区学院路50号",
        created_at: "2026-12-19T11:45:00+08:00",
      },
      {
        refund_id: "RF-20261218-0003",
        order_no: "ORD-20261218-009",
        suborder_id: "SUB-20261218-009-A",
        refund_status: "success",
        refund_mode: "full",
        refunded_amount: 56,
        reason_code: "R02",
        reason_label: "商品缺货 / 门店断货",
        buyer_phone: "13656660011",
        receiver_address: "浙江省杭州市拱墅区莫干山路72号",
        created_at: "2026-12-18T16:15:00+08:00",
      },
      {
        refund_id: "RF-20261218-0002",
        order_no: "ORD-20261218-004",
        suborder_id: "SUB-20261218-004-A",
        refund_status: "success",
        refund_mode: "partial",
        refunded_amount: 12,
        reason_code: "R04",
        reason_label: "发货延迟主动补偿",
        buyer_phone: "13357112233",
        receiver_address: "浙江省杭州市西湖区紫荆花路2号",
        created_at: "2026-12-18T10:30:00+08:00",
      },
      {
        refund_id: "RF-20261217-0001",
        order_no: "ORD-20261217-001",
        suborder_id: "SUB-20261217-001-A",
        refund_status: "success",
        refund_mode: "full",
        refunded_amount: 99,
        reason_code: "R01",
        reason_label: "买家协商一致退款",
        buyer_phone: "13800138000",
        receiver_address: "浙江省杭州市西湖区曙光路120号",
        created_at: "2026-12-17T13:00:00+08:00",
      },
    ];

    for (const item of hzSeedList) {
      this.afterSales.push({
        ...item,
        site_id: "site_hz_xihu",
        site_name: "杭州西湖店",
        include_freight: false,
        refund_channel: "微信支付原路退回",
        operator_name: "门店店长",
      });
    }

    // Seed 1 after-sale record in 上海静安店 for cross-site isolation verification
    this.afterSales.push({
      refund_id: "RF-SH-20261222-0001",
      order_no: "ORD-SH-20261222-001",
      suborder_id: "SUB-SH-20261222-001-A",
      site_id: "site_sh_jingan",
      site_name: "上海静安店",
      refund_status: "success",
      refund_mode: "partial",
      refunded_amount: 39,
      include_freight: false,
      reason_code: "R01",
      reason_label: "买家协商一致退款",
      buyer_phone: "13600136666",
      receiver_address: "上海市静安区南京西路1601号",
      refund_channel: "支付宝原路退回",
      operator_name: "静安店长",
      created_at: "2026-12-22T15:00:00+08:00",
    });
  }

  resolveSite(siteId?: string, siteName?: string): SiteInfo | null {
    if (siteId) {
      return this.sites.get(siteId) ?? null;
    }
    if (siteName) {
      const normalized = siteName.trim();
      for (const site of this.sites.values()) {
        if (site.site_name === normalized || site.site_name.includes(normalized)) {
          return site;
        }
      }
      return null;
    }
    return null;
  }

  getOrder(orderNo: string): OrderRecord | undefined {
    const order = this.orders.get(orderNo);
    return order ? { ...order } : undefined;
  }

  getRefundOptions(orderNo: string): RefundOptionRecord | undefined {
    const opt = this.refundOptions.get(orderNo);
    return opt
      ? {
          ...opt,
          reasons: opt.reasons.map((r) => ({ ...r })),
        }
      : undefined;
  }

  getAfterSaleById(refundId: string): AfterSaleRecord | undefined {
    const record = this.afterSales.find((item) => item.refund_id === refundId);
    return record ? { ...record } : undefined;
  }

  listAfterSales(
    siteId: string,
    filter: {
      order_no?: string;
      refund_status?: string;
      page: number;
      page_size: number;
    },
  ): { records: AfterSaleRecord[]; total_count: number } {
    const matched = this.afterSales
      .filter((item) => item.site_id === siteId)
      .filter((item) => (!filter.order_no ? true : item.order_no === filter.order_no))
      .filter((item) => (!filter.refund_status ? true : item.refund_status === filter.refund_status))
      .sort((a, b) => b.created_at.localeCompare(a.created_at));

    const offset = (filter.page - 1) * filter.page_size;
    const sliced = matched.slice(offset, offset + filter.page_size).map((item) => ({ ...item }));
    return {
      records: sliced,
      total_count: matched.length,
    };
  }

  createRefundRecord(params: {
    order_no: string;
    suborder_id: string;
    refund_mode: "full" | "partial";
    refund_amount: number;
    include_freight: boolean;
    reason_code: string;
    reason_label: string;
    operator_name: string;
  }): AfterSaleRecord {
    const order = this.orders.get(params.order_no);
    const opt = this.refundOptions.get(params.order_no);
    if (!order || !opt) {
      throw new Error(`Order ${params.order_no} not found`);
    }
    if (opt.max_amount === null) {
      throw new Error("Cannot create refund when max_amount is null");
    }

    const roundedAmount = Math.round(params.refund_amount * 100) / 100;
    const refundId = `RF-20261223-${this.refundSeq++}`;
    const createdAt = new Date().toISOString();

    const record: AfterSaleRecord = {
      refund_id: refundId,
      order_no: order.order_no,
      suborder_id: params.suborder_id,
      site_id: order.site_id,
      site_name: order.site_name,
      refund_status: "success",
      refund_mode: params.refund_mode,
      refunded_amount: roundedAmount,
      include_freight: params.include_freight,
      reason_code: params.reason_code,
      reason_label: params.reason_label,
      buyer_phone: order.buyer_phone,
      receiver_address: order.receiver_address,
      refund_channel: "微信支付原路退回",
      operator_name: params.operator_name,
      created_at: createdAt,
    };

    // Update authoritative remaining refundable amount
    const remaining = Math.max(0, Math.round((opt.max_amount - roundedAmount) * 100) / 100);
    opt.max_amount = remaining;
    order.refunded_total = Math.round((order.refunded_total + roundedAmount) * 100) / 100;
    order.order_status = remaining === 0 ? "refunded" : "partial_refunded";

    // Prepend so newest record is immediately visible on page 1
    this.afterSales.unshift(record);
    return { ...record };
  }
}
