import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { EvalSuiteSchema, ModuleMetaSchema, UiSpecSchema } from "@fde/protocol";
import {
  EVIDENCE_PRIORITY,
  createStudioApiServer,
  importKnowledgeDoc,
  importOpenApiSpec,
} from "../src/index.js";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "../../..");

const SAMPLE_OPENAPI_YAML = `
openapi: "3.1.0"
info:
  title: Merchant Active Refund
  version: "1.0.0"
paths:
  /micro/mall-extend/merchant/refund:
    post:
      operationId: createMerchantRefund
      summary: 发起商家主动退款
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required:
                - order_no
                - refund_mode
                - reason_code
              properties:
                order_no:
                  type: string
                  description: 订单号
                refund_mode:
                  type: string
                  enum: ["full", "partial"]
                  description: 退款方式
                refund_amount:
                  type: number
                  exclusiveMinimum: 0
                  maximum: 5000
                  description: 退款金额（元）
                reason_code:
                  type: string
                  description: 退款原因
                include_freight:
                  type: boolean
                  description: 是否退还运费
      responses:
        "200":
          description: OK
          content:
            application/json:
              schema:
                type: object
                properties:
                  refund_id:
                    type: string
                  refund_status:
                    type: string
                  refunded_amount:
                    type: number
`;

const SAMPLE_KB_MARKDOWN = `
# 商家主动退款业务规则

关键词：退款、部分退款、全额退款

- 当 \`refund_mode\` 为 \`partial\` 时显示 \`refund_amount\`
- \`refund_amount\` 必填，最大金额不超过 \`upstream.refund_options.max_amount\`
- 如果上游 \`refund_amount\` 可退上限返回 null，表示未核实，不能当成 0，必须阻断提交（block_with_alert）
- 退款接口非幂等，写入超时必须进入人工对账
`;

describe("@fde/studio-api", () => {
  it("enforces evidence priority P1_HAR > P2_SOURCE_AST > P3_API_SPEC > P4_KB", () => {
    expect(EVIDENCE_PRIORITY).toEqual({
      P1_HAR: 4,
      P2_SOURCE_AST: 3,
      P3_API_SPEC: 2,
      P4_KB: 1,
    });
  });

  it("imports OpenAPI YAML and YApi JSON with P3_API_SPEC evidence level", () => {
    const openapiFacts = importOpenApiSpec(SAMPLE_OPENAPI_YAML, "mall-refund.yaml");
    expect(openapiFacts.length).toBeGreaterThan(0);
    expect(openapiFacts.every((f) => f.evidence_level === "P3_API_SPEC")).toBe(true);
    expect(openapiFacts.some((f) => f.kind === "api_endpoint")).toBe(true);
    expect(openapiFacts.some((f) => f.kind === "request_field" && f.subject_key === "field:refund_amount")).toBe(true);
    expect(openapiFacts.some((f) => f.kind === "response_field" && f.subject_key === "response_field:refund_id")).toBe(true);

    const yapiJson = JSON.stringify({
      path: "/micro/mall-extend/orders/detail",
      method: "GET",
      title: "查询订单详情",
      res_body: JSON.stringify({
        type: "object",
        properties: { order_no: { type: "string" }, total_amount: { type: "number" } },
      }),
    });
    const yapiFacts = importOpenApiSpec(yapiJson, "yapi://orders-detail");
    expect(yapiFacts.some((f) => f.kind === "api_endpoint")).toBe(true);
    expect(yapiFacts.some((f) => f.kind === "response_field" && f.subject_key === "response_field:order_no")).toBe(true);
  });

  it("imports Knowledge Doc markdown extracting rules, null semantics, visible_when, and keywords", () => {
    const kbFacts = importKnowledgeDoc(SAMPLE_KB_MARKDOWN, "kb/refund-rules.md");
    expect(kbFacts.length).toBeGreaterThan(0);
    expect(kbFacts.every((f) => f.evidence_level === "P4_KB")).toBe(true);

    const keywords = kbFacts.filter((f) => f.kind === "keyword").map((f) => f.claim_value);
    expect(keywords).toEqual(expect.arrayContaining(["退款", "部分退款", "全额退款"]));

    const nullFact = kbFacts.find((f) => f.kind === "null_semantics");
    expect(nullFact?.claim_value).toBe("block_with_alert");

    const condFact = kbFacts.find((f) => f.kind === "conditional_rule");
    expect(condFact?.subject_key).toBe("field:refund_amount");
    expect(condFact?.claim_value).toEqual({ field: "refund_mode", equals: "partial" });
  });

  it("detects conflicts between OpenAPI and KB and resolves them via REST API", async () => {
    const app = createStudioApiServer({ workspaceRoot: REPO_ROOT });

    const healthRes = await app.inject({ method: "GET", url: "/health" });
    expect(healthRes.statusCode).toBe(200);
    expect(healthRes.json()).toEqual({ status: "ok", service: "studio-api" });

    const oaRes = await app.inject({
      method: "POST",
      url: "/api/v1/import/openapi",
      payload: { content: SAMPLE_OPENAPI_YAML, source_ref: "openapi/refund.yaml" },
    });
    expect(oaRes.statusCode).toBe(200);
    expect(oaRes.json().imported).toBeGreaterThan(0);

    const kbRes = await app.inject({
      method: "POST",
      url: "/api/v1/import/kb",
      payload: { markdown: SAMPLE_KB_MARKDOWN, source_ref: "kb/refund.md" },
    });
    expect(kbRes.statusCode).toBe(200);

    const conflictsRes = await app.inject({ method: "GET", url: "/api/v1/conflicts" });
    expect(conflictsRes.statusCode).toBe(200);
    const { conflicts, open_count } = conflictsRes.json();
    expect(open_count).toBeGreaterThanOrEqual(2); // refund_amount required + max_rule conflicts

    const requiredConflict = conflicts.find(
      (c: { subject_key: string; claim_type: string }) =>
        c.subject_key === "field:refund_amount" && c.claim_type === "required",
    );
    expect(requiredConflict).toBeDefined();
    // P3_API_SPEC has higher priority than P4_KB
    const recommendedFact = requiredConflict.facts.find(
      (f: { fact_id: string }) => f.fact_id === requiredConflict.recommended_fact_id,
    );
    expect(recommendedFact.evidence_level).toBe("P3_API_SPEC");

    // Resolve choosing the KB fact (FDE decides partial refund requires refund_amount)
    const kbFact = requiredConflict.facts.find(
      (f: { evidence_level: string }) => f.evidence_level === "P4_KB",
    );
    const resolveRes = await app.inject({
      method: "POST",
      url: `/api/v1/conflicts/${requiredConflict.conflict_id}/resolve`,
      payload: {
        chosen_fact_id: kbFact.fact_id,
        resolved_by: "fde_zhang",
        reason: "退款金额在部分退款场景由前端条件显示且必填",
      },
    });
    expect(resolveRes.statusCode).toBe(200);
    expect(resolveRes.json().conflict.status).toBe("resolved");
    expect(resolveRes.json().conflict.resolution.chosen_fact_id).toBe(kbFact.fact_id);

    const factsRes = await app.inject({
      method: "GET",
      url: "/api/v1/facts?evidence_level=P4_KB",
    });
    expect(factsRes.statusCode).toBe(200);
    expect(factsRes.json().total).toBeGreaterThan(0);

    await app.close();
  });

  it("generates validated module draft files with evidence_refs", async () => {
    const app = createStudioApiServer({ workspaceRoot: REPO_ROOT });

    await app.inject({
      method: "POST",
      url: "/api/v1/import/openapi",
      payload: { content: SAMPLE_OPENAPI_YAML, source_ref: "openapi/refund.yaml" },
    });
    await app.inject({
      method: "POST",
      url: "/api/v1/import/kb",
      payload: { markdown: SAMPLE_KB_MARKDOWN, source_ref: "kb/refund.md" },
    });

    const draftRes = await app.inject({
      method: "POST",
      url: "/api/v1/drafts/generate",
      payload: {
        systemId: "mall",
        domain: "orders",
        action: "refund-draft",
        title: "商家主动退款草稿",
        kind: "mutation",
        owner: { fde: "fde_zhang", business: "mall_li" },
        risk_level: "funds",
        idempotent: false,
      },
    });

    expect(draftRes.statusCode).toBe(200);
    const draft = draftRes.json();
    expect(draft.module_id).toBe("mall.orders.refund-draft");
    expect(draft.evidence_refs.length).toBeGreaterThan(0);

    // Validate generated JSON files against @fde/protocol schemas
    const parsedMeta = ModuleMetaSchema.parse(JSON.parse(draft.files["module.json"]));
    expect(parsedMeta.status).toBe("draft");
    expect(parsedMeta.evidence_refs.length).toBeGreaterThan(0);

    const parsedUiSpec = UiSpecSchema.parse(JSON.parse(draft.files["ui-spec.json"]));
    expect(parsedUiSpec.module_id).toBe("mall.orders.refund-draft");
    const amountField = parsedUiSpec.views.input_form?.fields.find(
      (f) => f.id === "refund_amount",
    );
    expect(amountField?.visible_when).toEqual({ field: "refund_mode", equals: "partial" });
    expect(amountField?.null_policy).toBe("block_with_alert");

    const parsedEval = EvalSuiteSchema.parse(
      JSON.parse(draft.files["evals/refund-draft.eval.json"]),
    );
    expect(parsedEval.cases.length).toBeGreaterThanOrEqual(2);
    expect(draft.files["contract.yaml"]).toContain("mall.orders.refund-draft");
    expect(draft.files["guide.md"]).toContain("evidence_refs");

    await app.close();
  });

  it("runs L1 lint endpoint against packs/mall-agent-pack with zero errors", async () => {
    const app = createStudioApiServer({ workspaceRoot: REPO_ROOT });

    const lintRes = await app.inject({
      method: "POST",
      url: "/api/v1/packs/lint",
      payload: { packDir: "packs/mall-agent-pack" },
    });

    expect(lintRes.statusCode).toBe(200);
    const body = lintRes.json();
    expect(body.passed).toBe(true);
    expect(body.errors).toEqual([]);

    await app.close();
  });
});
