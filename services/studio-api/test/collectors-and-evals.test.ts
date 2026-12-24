import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import {
  FactStore,
  createStudioApiServer,
  importOpenApiSpec,
  parseJavaSpringSource,
  parseVueRouterSource,
  parseVueSfcSource,
  runPackEvals,
} from "../src/index.js";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "../../..");
const MALL_PACK_DIR = path.join(REPO_ROOT, "packs/mall-agent-pack");

const SAMPLE_JAVA_SOURCE = `
package com.company.mall.orders;

import jakarta.validation.Valid;
import jakarta.validation.constraints.*;
import java.math.BigDecimal;
import org.springframework.security.access.prepost.PreAuthorize;
import org.springframework.web.bind.annotation.*;

@RestController
@RequestMapping("/micro/mall-extend/merchant")
public class MerchantRefundController {

    private final RefundService refundService;

    @GetMapping("/orders/{orderNo}")
    @RequiresPermissions("mall:orders:detail")
    public OrderDetailResponse getOrderDetail(@PathVariable String orderNo) {
        return refundService.getOrder(orderNo);
    }

    @PostMapping("/refund")
    @PreAuthorize("hasAuthority('mall:orders:refund')")
    public RefundResponse createMerchantRefund(@Valid @RequestBody RefundRequest request) {
        return refundService.refund(request);
    }

    @DeleteMapping("/refund/{refundId}")
    @PreAuthorize("hasRole('FINANCE_ADMIN')")
    public void cancelRefund(@PathVariable String refundId) {
        refundService.cancel(refundId);
    }
}

public class RefundRequest {
    @NotBlank
    private String orderNo;

    @NotNull
    @DecimalMin("0.01")
    @DecimalMax("1000")
    private BigDecimal refundAmount;

    @NotBlank
    @Size(min = 2, max = 64)
    private String reasonCode;

    @Min(1)
    @Max(100)
    private Integer retryCount;
}

public enum RefundStatus {
    PENDING("pending"),
    APPROVED("approved"),
    REJECTED("rejected"),
    MANUAL_REVIEW("manual_review");

    private final String code;
    RefundStatus(String code) { this.code = code; }
}
`;

const SAMPLE_OPENAPI_FOR_CONFLICT = `
openapi: "3.1.0"
info:
  title: Merchant Active Refund
  version: "1.0.0"
paths:
  /micro/mall-extend/merchant/refund:
    post:
      operationId: createMerchantRefund
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required:
                - order_no
              properties:
                order_no:
                  type: string
                refund_amount:
                  type: number
                  maximum: 5000
                reason_code:
                  type: string
`;

const SAMPLE_VUE_SFC = `
<template>
  <el-form :model="form" :rules="rules">
    <el-form-item label="退款方式" prop="refund_mode">
      <el-radio-group v-model="form.refund_mode">
        <el-radio label="full">全额退款</el-radio>
        <el-radio label="partial">部分退款</el-radio>
      </el-radio-group>
    </el-form-item>

    <el-form-item
      label="退款金额"
      prop="refund_amount"
      v-if="form.refund_mode === 'partial'"
    >
      <el-input-number v-model="form.refund_amount" />
    </el-form-item>

    <el-button v-permission="'mall:orders:refund'" @click="submitRefund">
      提交退款
    </el-button>
    <el-button v-perm="['mall:orders:detail', 'mall:orders:audit']">
      查看日志
    </el-button>
  </el-form>
</template>

<script setup lang="ts">
import { reactive } from "vue";
import request from "@/utils/request";

const form = reactive({
  order_no: "",
  refund_mode: "full",
  refund_amount: 0,
});

const rules = reactive({
  order_no: [{ required: true, message: "请输入订单号", trigger: "blur" }],
  refund_amount: [
    { required: true, message: "请输入退款金额", trigger: "change" },
    { type: "number", min: 0.01, max: 2000, message: "金额需在 0.01 - 2000 之间" },
  ],
});

async function submitRefund() {
  await request.post("/micro/mall-extend/merchant/refund", form);
}

async function fetchOptions(orderNo: string) {
  await request.get("/micro/mall-extend/merchant/refund-options", { params: { orderNo } });
}
</script>
`;

const SAMPLE_VUE_ROUTER = `
import type { RouteRecordRaw } from "vue-router";

export const orderRoutes: RouteRecordRaw[] = [
  {
    path: "/orders",
    name: "OrdersLayout",
    meta: { title: "订单中心", roles: ["clerk", "manager"] },
    children: [
      {
        path: "/orders/refund",
        name: "OrderRefund",
        meta: {
          title: "商家主动退款",
          permissions: ["mall:orders:refund", "mall:orders:detail"],
          roles: ["manager"],
        },
      },
    ],
  },
];
`;

describe("Phase 2 Track 1: Source Collectors & L3 Eval Runner", () => {
  it("extracts endpoints, permissions, DTO validation rules, and enums from Java/Spring source (P2_SOURCE_AST)", () => {
    const facts = parseJavaSpringSource(SAMPLE_JAVA_SOURCE, "src/MerchantRefundController.java");

    expect(facts.length).toBeGreaterThan(0);
    expect(facts.every((f) => f.evidence_level === "P2_SOURCE_AST")).toBe(true);

    // Endpoints
    const endpoints = facts.filter((f) => f.kind === "api_endpoint");
    expect(endpoints.map((e) => e.subject_key)).toEqual(
      expect.arrayContaining([
        "endpoint:GET:/micro/mall-extend/merchant/orders/{orderNo}",
        "endpoint:POST:/micro/mall-extend/merchant/refund",
        "endpoint:DELETE:/micro/mall-extend/merchant/refund/{refundId}",
      ]),
    );
    const refundEp = endpoints.find(
      (e) => e.subject_key === "endpoint:POST:/micro/mall-extend/merchant/refund",
    );
    expect(refundEp?.claim_value).toMatchObject({
      method: "POST",
      path: "/micro/mall-extend/merchant/refund",
      handler: "createMerchantRefund",
      requestBodyDto: "RefundRequest",
    });

    // Permissions
    const perms = facts.filter((f) => f.kind === "permission").map((p) => p.subject_key);
    expect(perms).toEqual(
      expect.arrayContaining([
        "permission:mall:orders:detail",
        "permission:mall:orders:refund",
        "permission:FINANCE_ADMIN",
      ]),
    );

    // DTO fields & validation rules
    const refundAmountRequired = facts.find(
      (f) => f.subject_key === "field:refund_amount" && f.claim_type === "required",
    );
    expect(refundAmountRequired?.claim_value).toBe(true);

    const refundAmountMax = facts.find(
      (f) => f.subject_key === "field:refund_amount" && f.claim_type === "max_rule",
    );
    expect(refundAmountMax?.claim_value).toBe(1000);

    const refundAmountMin = facts.find(
      (f) => f.subject_key === "field:refund_amount" && f.claim_type === "min_rule",
    );
    expect(refundAmountMin?.claim_value).toBe(0.01);

    const reasonSize = facts.find(
      (f) => f.subject_key === "field:reason_code" && f.claim_type === "size_rule",
    );
    expect(reasonSize?.claim_value).toEqual({ min: 2, max: 64 });

    // Enum constants
    const enumFact = facts.find(
      (f) => f.kind === "state_enum" && f.subject_key === "enum:RefundStatus",
    );
    expect(enumFact?.claim_value).toEqual(["PENDING", "APPROVED", "REJECTED", "MANUAL_REVIEW"]);
  });

  it("extracts Vue SFC directives, conditional visibility, form rules, API calls, and Vue Router permissions (P2_SOURCE_AST)", () => {
    const sfcFacts = parseVueSfcSource(SAMPLE_VUE_SFC, "src/views/OrderRefund.vue");
    expect(sfcFacts.length).toBeGreaterThan(0);
    expect(sfcFacts.every((f) => f.evidence_level === "P2_SOURCE_AST")).toBe(true);

    // v-permission & v-perm
    const sfcPerms = sfcFacts.filter((f) => f.kind === "permission").map((f) => f.subject_key);
    expect(sfcPerms).toEqual(
      expect.arrayContaining([
        "permission:mall:orders:refund",
        "permission:mall:orders:detail",
        "permission:mall:orders:audit",
      ]),
    );

    // el-form-item v-if conditional visibility
    const condFact = sfcFacts.find(
      (f) => f.kind === "conditional_rule" && f.subject_key === "field:refund_amount",
    );
    expect(condFact?.claim_type).toBe("visible_when");
    expect(condFact?.claim_value).toEqual({ field: "refund_mode", equals: "partial" });

    // el-form validation rules
    const formMax = sfcFacts.find(
      (f) =>
        f.kind === "form_rule" &&
        f.subject_key === "field:refund_amount" &&
        f.claim_type === "max_rule",
    );
    expect(formMax?.claim_value).toBe(2000);

    const formReq = sfcFacts.find(
      (f) =>
        f.kind === "form_rule" &&
        f.subject_key === "field:order_no" &&
        f.claim_type === "required",
    );
    expect(formReq?.claim_value).toBe(true);

    // API calls
    const endpoints = sfcFacts.filter((f) => f.kind === "api_endpoint").map((f) => f.subject_key);
    expect(endpoints).toEqual(
      expect.arrayContaining([
        "endpoint:POST:/micro/mall-extend/merchant/refund",
        "endpoint:GET:/micro/mall-extend/merchant/refund-options",
      ]),
    );

    // Vue Router
    const routerFacts = parseVueRouterSource(SAMPLE_VUE_ROUTER, "src/router/orders.ts");
    expect(routerFacts.length).toBeGreaterThan(0);
    expect(routerFacts.every((f) => f.evidence_level === "P2_SOURCE_AST")).toBe(true);

    const refundRoute = routerFacts.find(
      (f) => f.kind === "route" && f.subject_key === "route:/orders/refund",
    );
    expect(refundRoute?.claim_value).toMatchObject({
      path: "/orders/refund",
      name: "OrderRefund",
      permissions: ["mall:orders:refund", "mall:orders:detail"],
      roles: ["manager"],
    });

    const routerPerms = routerFacts
      .filter((f) => f.kind === "permission")
      .map((f) => f.subject_key);
    expect(routerPerms).toEqual(
      expect.arrayContaining([
        "permission:mall:orders:refund",
        "permission:mall:orders:detail",
        "permission:role:manager",
      ]),
    );
  });

  it("detects P2 Java source vs P3 OpenAPI conflicts and prioritizes P2_SOURCE_AST over P3_API_SPEC", async () => {
    const store = new FactStore();
    const openApiFacts = importOpenApiSpec(SAMPLE_OPENAPI_FOR_CONFLICT, "openapi/refund.yaml");
    const javaFacts = parseJavaSpringSource(SAMPLE_JAVA_SOURCE, "src/MerchantRefundController.java");

    store.addFacts(openApiFacts);
    store.addFacts(javaFacts);

    const conflicts = store.listConflicts("open");

    // 1. refund_amount required conflict: Java @NotNull (true, P2) vs OpenAPI optional (false, P3)
    const reqConflict = conflicts.find(
      (c) => c.subject_key === "field:refund_amount" && c.claim_type === "required",
    );
    expect(reqConflict).toBeDefined();
    const recommendedReq = reqConflict!.facts.find(
      (f) => f.fact_id === reqConflict!.recommended_fact_id,
    );
    expect(recommendedReq?.evidence_level).toBe("P2_SOURCE_AST");
    expect(recommendedReq?.claim_value).toBe(true);

    // 2. refund_amount max_rule conflict: Java @DecimalMax("1000") (P2) vs OpenAPI maximum: 5000 (P3)
    const maxConflict = conflicts.find(
      (c) => c.subject_key === "field:refund_amount" && c.claim_type === "max_rule",
    );
    expect(maxConflict).toBeDefined();
    const recommendedMax = maxConflict!.facts.find(
      (f) => f.fact_id === maxConflict!.recommended_fact_id,
    );
    expect(recommendedMax?.evidence_level).toBe("P2_SOURCE_AST");
    expect(recommendedMax?.claim_value).toBe(1000);

    // Also verify via REST API endpoints
    const app = createStudioApiServer({ workspaceRoot: REPO_ROOT });
    const oaRes = await app.inject({
      method: "POST",
      url: "/api/v1/import/openapi",
      payload: { content: SAMPLE_OPENAPI_FOR_CONFLICT, source_ref: "openapi/refund.yaml" },
    });
    expect(oaRes.statusCode).toBe(200);

    const javaRes = await app.inject({
      method: "POST",
      url: "/api/v1/import/java-source",
      payload: { content: SAMPLE_JAVA_SOURCE, sourceRef: "src/MerchantRefundController.java" },
    });
    expect(javaRes.statusCode).toBe(200);
    expect(javaRes.json().imported).toBeGreaterThan(0);
    expect(
      javaRes
        .json()
        .conflicts.some(
          (c: { subject_key: string; claim_type: string }) =>
            c.subject_key === "field:refund_amount" && c.claim_type === "max_rule",
        ),
    ).toBe(true);

    const vueRes = await app.inject({
      method: "POST",
      url: "/api/v1/import/vue-source",
      payload: { content: SAMPLE_VUE_SFC, sourceRef: "src/views/OrderRefund.vue", kind: "sfc" },
    });
    expect(vueRes.statusCode).toBe(200);
    expect(vueRes.json().imported).toBeGreaterThan(0);

    const routerRes = await app.inject({
      method: "POST",
      url: "/api/v1/import/vue-source",
      payload: { content: SAMPLE_VUE_ROUTER, sourceRef: "src/router/orders.ts", kind: "router" },
    });
    expect(routerRes.statusCode).toBe(200);
    expect(routerRes.json().imported).toBeGreaterThan(0);

    await app.close();
  });

  it("runs L3 conversation evals against packs/mall-agent-pack and passes >= 95% gate (direct and REST API)", async () => {
    const directReport = runPackEvals(MALL_PACK_DIR);
    expect(directReport.totalCases).toBeGreaterThanOrEqual(15);
    expect(directReport.failedCases).toBe(0);
    expect(directReport.passedCases).toBe(directReport.totalCases);
    expect(directReport.passRate).toBe(1);
    expect(directReport.minPassRate).toBe(0.95);
    expect(directReport.gatePassed).toBe(true);

    // Spot-check key scenarios
    const byId = new Map(directReport.results.map((r) => [r.case_id, r]));
    expect(byId.get("fde-perm-01")?.actual_outcome).toBe("unauthorized_hidden");
    expect(byId.get("list-01-wait-ship-in-own-site")?.actual_outcome).toBe("matched");
    expect(byId.get("return-s2-manager-return-and-refund")?.actual_outcome).toBe("applied");
    expect(byId.get("refund-s1-clerk-unauthorized")?.actual_outcome).toBe("unauthorized_explain");
    expect(byId.get("refund-s2-manager-partial-refund")?.actual_outcome).toBe("applied");
    expect(byId.get("refund-s2-manager-partial-refund")?.resolved_upstreams).toEqual([
      "mall.orders.detail",
      "mall.orders.refund-options",
    ]);
    expect(byId.get("refund-s3-timeout-non-idempotent")?.actual_outcome).toBe(
      "uncertain_manual_review",
    );
    expect(byId.get("refund-s4-revoked-during-approval")?.actual_outcome).toBe("rejected");
    expect(byId.get("refund-s5-kill-switch-readonly")?.actual_outcome).toBe("blocked_kill_switch");
    expect(byId.get("refund-s6-cross-site-blocked")?.actual_outcome).toBe("blocked_cross_site");

    // REST API POST /api/v1/evals/run
    const app = createStudioApiServer({ workspaceRoot: REPO_ROOT });
    const res = await app.inject({
      method: "POST",
      url: "/api/v1/evals/run",
      payload: { packDir: "packs/mall-agent-pack", minPassRate: 0.95 },
    });
    expect(res.statusCode).toBe(200);
    const apiReport = res.json();
    expect(apiReport.totalCases).toBe(directReport.totalCases);
    expect(apiReport.passedCases).toBe(directReport.passedCases);
    expect(apiReport.passRate).toBeGreaterThanOrEqual(0.95);
    expect(apiReport.gatePassed).toBe(true);

    await app.close();
  });
});
