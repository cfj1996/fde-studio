import { randomUUID } from "node:crypto";
import cors from "@fastify/cors";
import Fastify, { type FastifyInstance } from "fastify";
import { z } from "zod";
import { DEFAULT_MALL_PII_FIELDS, redactPii } from "./pii.js";
import {
  type AuthVerifierProvider,
  createHttpAuthVerifierProvider,
  extractBearerToken,
  verifyBusinessRequest,
} from "./verifier.js";

export type TimeoutBehavior = "not_applied" | "applied_silently";

export interface SeededOrder {
  order_no: string;
  site_id: string;
  suborder_id: string;
  paid_amount: number;
  freight_amount: number;
  max_amount: number | null;
  buyer_phone: string;
  receiver_mobile: string;
  receiver_address: string;
  order_status: string;
  supports_freight_refund: boolean;
}

export interface RefundRecord {
  refund_id: string;
  order_no: string;
  suborder_id: string;
  site_id: string;
  refund_mode: "full" | "partial";
  refunded_amount: number;
  reason_code: string;
  include_freight: boolean;
  refund_status: string;
  buyer_phone: string;
  created_at: string;
}

export interface MockMallServerOptions {
  authCenterUrl?: string;
  authProvider?: AuthVerifierProvider;
  approvalExecutionSecret?: string;
  timeoutBehavior?: TimeoutBehavior;
  logger?: boolean;
}

export const DEFAULT_APPROVAL_EXECUTION_SECRET = "fde-approval-center-exec-secret";

export const DEFAULT_REFUND_REASONS = [
  { label: "协商一致退款", value: "NEGOTIATED_REFUND" },
  { label: "商品缺货", value: "OUT_OF_STOCK" },
  { label: "商品质量问题", value: "QUALITY_ISSUE" },
  { label: "物流异常", value: "LOGISTICS_ISSUE" },
] as const;

export function createSeededOrders(): Map<string, SeededOrder> {
  const orders: SeededOrder[] = [
    {
      order_no: "ORD-20261222-001",
      site_id: "site_001",
      suborder_id: "SUB-001",
      paid_amount: 120,
      freight_amount: 10,
      max_amount: 100,
      buyer_phone: "13800138000",
      receiver_mobile: "13800138000",
      receiver_address: "浙江省杭州市西湖区某某路1号",
      order_status: "PAID",
      supports_freight_refund: true,
    },
    {
      order_no: "ORD-NULL-001",
      site_id: "site_001",
      suborder_id: "SUB-NULL",
      paid_amount: 150,
      freight_amount: 0,
      max_amount: null,
      buyer_phone: "13900139000",
      receiver_mobile: "13900139000",
      receiver_address: "上海市浦东新区示例路88号",
      order_status: "PAID",
      supports_freight_refund: false,
    },
    {
      order_no: "ORD-TIMEOUT-001",
      site_id: "site_001",
      suborder_id: "SUB-TO",
      paid_amount: 80,
      freight_amount: 0,
      max_amount: 80,
      buyer_phone: "13700137000",
      receiver_mobile: "13700137000",
      receiver_address: "北京市朝阳区测试路9号",
      order_status: "PAID",
      supports_freight_refund: false,
    },
    {
      order_no: "ORD-SITE3-001",
      site_id: "site_003",
      suborder_id: "SUB-S3",
      paid_amount: 60,
      freight_amount: 0,
      max_amount: 60,
      buyer_phone: "13600136000",
      receiver_mobile: "13600136000",
      receiver_address: "深圳市南山区科技路6号",
      order_status: "PAID",
      supports_freight_refund: false,
    },
  ];

  const map = new Map<string, SeededOrder>();
  for (const order of orders) {
    map.set(order.order_no, order);
  }
  return map;
}

const RefundBodySchema = z.object({
  order_no: z.string().min(1),
  suborder_id: z.string().min(1).optional(),
  refund_mode: z.enum(["full", "partial"]),
  refund_amount: z.number().positive().optional(),
  reason_code: z.string().min(1),
  include_freight: z.boolean().optional().default(false),
  site_id: z.string().min(1).optional(),
});

export function createMockMallServer(options: MockMallServerOptions = {}): FastifyInstance {
  const app = Fastify({ logger: options.logger ?? false });
  app.register(cors, { origin: true });

  const authProvider =
    options.authProvider ??
    createHttpAuthVerifierProvider(
      options.authCenterUrl ?? process.env.AUTH_CENTER_URL ?? "http://127.0.0.1:4001",
    );
  const executionSecret =
    options.approvalExecutionSecret ??
    process.env.APPROVAL_EXECUTION_SECRET ??
    DEFAULT_APPROVAL_EXECUTION_SECRET;
  const timeoutBehavior: TimeoutBehavior = options.timeoutBehavior ?? "not_applied";

  const orders = createSeededOrders();
  const refundsById = new Map<string, RefundRecord>();
  const refundsByOrder = new Map<string, RefundRecord[]>();

  function isApprovalCenterExec(headerValue: string | string[] | undefined): boolean {
    if (typeof headerValue !== "string") return false;
    return headerValue === executionSecret;
  }

  app.get("/health", async () => {
    return { status: "ok", service: "mock-mall" };
  });

  app.get("/micro/mall-extend/order/detail", async (request, reply) => {
    const query = request.query as Record<string, string | undefined>;
    const orderNo = query.order_no;
    const siteId = query.site_id;

    if (!isApprovalCenterExec(request.headers["x-approval-center-token"])) {
      const authResult = await verifyBusinessRequest(
        {
          token: extractBearerToken(request.headers.authorization),
          expectedAud: "mall",
          requiredModule: "mall.orders.detail",
          requiredAction: "read",
          requestSiteId: siteId,
        },
        authProvider,
      );
      if (!authResult.ok) {
        return reply.code(authResult.status).send({
          error: authResult.code,
          message: authResult.message,
        });
      }
    } else if (!siteId) {
      return reply.code(400).send({
        error: "MISSING_SITE_ID",
        message: "Query parameter site_id is required",
      });
    }

    if (!orderNo) {
      return reply.code(400).send({
        error: "MISSING_ORDER_NO",
        message: "Query parameter order_no is required",
      });
    }

    const order = orders.get(orderNo);
    if (!order) {
      return reply.code(404).send({
        error: "ORDER_NOT_FOUND",
        message: `Order ${orderNo} not found`,
      });
    }

    if (order.site_id !== siteId) {
      return reply.code(403).send({
        error: "CROSS_SITE_ORDER_ACCESS",
        message: `Order ${orderNo} does not belong to site ${siteId}`,
      });
    }

    return redactPii(
      {
        order_no: order.order_no,
        suborder_id: order.suborder_id,
        paid_amount: order.paid_amount,
        freight_amount: order.freight_amount,
        buyer_phone: order.buyer_phone,
        receiver_mobile: order.receiver_mobile,
        receiver_address: order.receiver_address,
        order_status: order.order_status,
      },
      DEFAULT_MALL_PII_FIELDS,
    );
  });

  app.get("/micro/mall-extend/merchant/refund/options", async (request, reply) => {
    const query = request.query as Record<string, string | undefined>;
    const orderNo = query.order_no;
    const suborderId = query.suborder_id;
    const siteId = query.site_id;

    if (!isApprovalCenterExec(request.headers["x-approval-center-token"])) {
      const authResult = await verifyBusinessRequest(
        {
          token: extractBearerToken(request.headers.authorization),
          expectedAud: "mall",
          requiredModule: "mall.orders.refund-options",
          requiredAction: "read",
          requestSiteId: siteId,
        },
        authProvider,
      );
      if (!authResult.ok) {
        return reply.code(authResult.status).send({
          error: authResult.code,
          message: authResult.message,
        });
      }
    } else if (!siteId) {
      return reply.code(400).send({
        error: "MISSING_SITE_ID",
        message: "Query parameter site_id is required",
      });
    }

    if (!orderNo) {
      return reply.code(400).send({
        error: "MISSING_ORDER_NO",
        message: "Query parameter order_no is required",
      });
    }

    const order = orders.get(orderNo);
    if (!order) {
      return reply.code(404).send({
        error: "ORDER_NOT_FOUND",
        message: `Order ${orderNo} not found`,
      });
    }

    if (order.site_id !== siteId) {
      return reply.code(403).send({
        error: "CROSS_SITE_ORDER_ACCESS",
        message: `Order ${orderNo} does not belong to site ${siteId}`,
      });
    }

    if (suborderId && suborderId !== order.suborder_id) {
      return reply.code(404).send({
        error: "SUBORDER_NOT_FOUND",
        message: `Suborder ${suborderId} does not match order ${orderNo}`,
      });
    }

    return {
      max_amount: order.max_amount,
      reasons: DEFAULT_REFUND_REASONS,
      supports_freight_refund: order.supports_freight_refund,
    };
  });

  app.post("/micro/mall-extend/merchant/refund", async (request, reply) => {
    const parsedBody = RefundBodySchema.safeParse(request.body);
    if (!parsedBody.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST_BODY",
        message: parsedBody.error.issues.map((i) => `${i.path.join(".")}: ${i.message}`).join("; "),
      });
    }
    const body = parsedBody.data;
    const headerSiteId =
      typeof request.headers["x-site-id"] === "string" ? request.headers["x-site-id"] : undefined;
    const requestSiteId = body.site_id ?? headerSiteId;

    if (!isApprovalCenterExec(request.headers["x-approval-center-token"])) {
      const authResult = await verifyBusinessRequest(
        {
          token: extractBearerToken(request.headers.authorization),
          expectedAud: "mall",
          requiredModule: "mall.orders.refund",
          requiredAction: "stage",
          requestSiteId,
        },
        authProvider,
      );
      if (!authResult.ok) {
        return reply.code(authResult.status).send({
          error: authResult.code,
          message: authResult.message,
        });
      }
    }

    const order = orders.get(body.order_no);
    if (!order) {
      return reply.code(404).send({
        error: "ORDER_NOT_FOUND",
        message: `Order ${body.order_no} not found`,
      });
    }

    if (requestSiteId && order.site_id !== requestSiteId) {
      return reply.code(403).send({
        error: "CROSS_SITE_ORDER_ACCESS",
        message: `Order ${body.order_no} does not belong to site ${requestSiteId}`,
      });
    }

    if (body.suborder_id && body.suborder_id !== order.suborder_id) {
      return reply.code(404).send({
        error: "SUBORDER_NOT_FOUND",
        message: `Suborder ${body.suborder_id} does not match order ${body.order_no}`,
      });
    }

    if (order.max_amount === null) {
      return reply.code(422).send({
        error: "NULL_CAP_UNVERIFIED",
        message: "Order max_amount is null (unverified)",
      });
    }

    const refundedAmount =
      body.refund_mode === "full" ? order.max_amount : body.refund_amount;
    if (
      typeof refundedAmount !== "number" ||
      refundedAmount < 0.01 ||
      refundedAmount > order.max_amount
    ) {
      return reply.code(422).send({
        error: "INVALID_REFUND_AMOUNT",
        message: `refund_amount must be between 0.01 and ${order.max_amount}`,
      });
    }

    const record: RefundRecord = {
      refund_id: `RF-${randomUUID().slice(0, 8).toUpperCase()}`,
      order_no: order.order_no,
      suborder_id: order.suborder_id,
      site_id: order.site_id,
      refund_mode: body.refund_mode,
      refunded_amount: refundedAmount,
      reason_code: body.reason_code,
      include_freight: body.include_freight,
      refund_status: "REFUNDED",
      buyer_phone: order.buyer_phone,
      created_at: new Date().toISOString(),
    };

    const persistRefund = () => {
      refundsById.set(record.refund_id, record);
      const list = refundsByOrder.get(order.order_no) ?? [];
      list.push(record);
      refundsByOrder.set(order.order_no, list);
    };

    if (order.order_no === "ORD-TIMEOUT-001") {
      if (timeoutBehavior === "applied_silently") {
        persistRefund();
      }
      return reply.code(504).send({
        error: "GATEWAY_TIMEOUT",
        message: "Simulated upstream timeout on ORD-TIMEOUT-001",
      });
    }

    persistRefund();
    return {
      refund_id: record.refund_id,
      refund_status: record.refund_status,
      refunded_amount: record.refunded_amount,
    };
  });

  app.get("/micro/mall-extend/refund/combine/getByRefundId", async (request, reply) => {
    const query = request.query as Record<string, string | undefined>;
    const refundId = query.refund_id;
    const orderNo = query.order_no;
    const siteId = query.site_id;

    if (!isApprovalCenterExec(request.headers["x-approval-center-token"])) {
      const authResult = await verifyBusinessRequest(
        {
          token: extractBearerToken(request.headers.authorization),
          expectedAud: "mall",
          requiredModule: "mall.orders.after-sale-detail",
          requiredAction: "read",
          requestSiteId: siteId,
        },
        authProvider,
      );
      if (!authResult.ok) {
        return reply.code(authResult.status).send({
          error: authResult.code,
          message: authResult.message,
        });
      }
    } else if (!siteId) {
      return reply.code(400).send({
        error: "MISSING_SITE_ID",
        message: "Query parameter site_id is required",
      });
    }

    if (!refundId && !orderNo) {
      return reply.code(400).send({
        error: "MISSING_LOOKUP_KEY",
        message: "Either refund_id or order_no query parameter is required",
      });
    }

    let record: RefundRecord | undefined;
    if (refundId) {
      record = refundsById.get(refundId);
    } else if (orderNo) {
      const list = refundsByOrder.get(orderNo);
      record = list && list.length > 0 ? list[list.length - 1] : undefined;
    }

    if (!record) {
      return reply.code(404).send({
        error: "REFUND_NOT_FOUND",
        message: "No matching refund record found",
      });
    }

    if (record.site_id !== siteId) {
      return reply.code(403).send({
        error: "CROSS_SITE_REFUND_ACCESS",
        message: `Refund ${record.refund_id} does not belong to site ${siteId}`,
      });
    }

    return redactPii(
      {
        refund_id: record.refund_id,
        order_no: record.order_no,
        refund_status: record.refund_status,
        refunded_amount: record.refunded_amount,
        buyer_phone: record.buyer_phone,
        created_at: record.created_at,
      },
      ["buyer_phone"],
    );
  });

  return app;
}
