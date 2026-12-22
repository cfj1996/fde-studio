import { describe, expect, it } from "vitest";
import {
  AgentJwtClaimsSchema,
  canTransition,
  computeContractDigest,
  formatScope,
  ModuleMetaSchema,
  parseScope,
  UiSpecSchema,
} from "../src/index.js";

describe("@fde/protocol", () => {
  it("validates module_id format and rejects approve in agent actions", () => {
    const valid = ModuleMetaSchema.safeParse({
      module_id: "mall.orders.refund",
      title: "商家主动退款",
      kind: "mutation",
      version: "1.0.0",
      status: "published",
      owner: { fde: "fde_zhang", business: "mall_li" },
      actions: ["stage"],
      keywords: ["退款"],
      unauthorized_policy: "explain",
      data_scope_dimension: "site",
      pii_fields: ["buyer_phone"],
      idempotent: false,
      risk_level: "funds",
      upstream: ["mall.orders.detail"],
      downstream: ["mall.orders.after-sale-detail"],
      evidence_refs: ["fact_1"],
    });
    expect(valid.success).toBe(true);

    const badAction = ModuleMetaSchema.safeParse({
      ...(valid.success ? valid.data : {}),
      actions: ["approve"],
    });
    expect(badAction.success).toBe(false);
  });

  it("rejects JWT claims when site is outside data_scope.site_ids", () => {
    const res = AgentJwtClaimsSchema.safeParse({
      iss: "https://auth.company.internal",
      sub: "u_10086",
      aud: "mall",
      act: { client_id: "codex" },
      site: "site_003",
      data_scope: { site_ids: ["site_001", "site_002"] },
      scope: formatScope("mall.orders.detail", "read"),
      pe: 1,
      exp: 1766400000,
      jti: "jti_1",
    });
    expect(res.success).toBe(false);
    expect(parseScope("mod:mall.orders.detail:read mod:mall.orders.refund:stage")).toEqual([
      { moduleId: "mall.orders.detail", action: "read" },
      { moduleId: "mall.orders.refund", action: "stage" },
    ]);
  });

  it("rejects script or HTML injection in ui-spec labels and templates", () => {
    const res = UiSpecSchema.safeParse({
      spec_version: "1.0.0",
      module_id: "mall.orders.refund",
      targets: { native_react: false, hosted_web: true, text_fallback: true },
      views: {
        input_form: {
          component: "SeseForm",
          title: "<script>alert(1)</script>",
          fields: [{ id: "mode", label: "方式", type: "text" }],
        },
      },
    });
    expect(res.success).toBe(false);
  });

  it("enforces ChangePlan state transitions including uncertain -> manual_review", () => {
    expect(canTransition("awaiting_input", "awaiting_approval")).toBe(true);
    expect(canTransition("awaiting_approval", "uncertain")).toBe(true);
    expect(canTransition("uncertain", "manual_review")).toBe(true);
    expect(canTransition("manual_review", "applied")).toBe(true);
    expect(canTransition("applied", "awaiting_approval")).toBe(false);
    expect(canTransition("uncertain", "awaiting_approval")).toBe(false);
  });

  it("produces identical contract_digest across YAML comment/key-order changes, different on semantic change", () => {
    const yamlA = `# comment\nopenapi: "3.1.0"\ninfo:\n  title: Refund\n  version: "1.0.0"\n`;
    const yamlB = `info:\n  version: "1.0.0"\n  title: Refund\nopenapi: "3.1.0"\n`;
    const yamlC = `openapi: "3.1.0"\ninfo:\n  title: RefundV2\n  version: "1.0.0"\n`;
    expect(computeContractDigest(yamlA)).toBe(computeContractDigest(yamlB));
    expect(computeContractDigest(yamlA)).toMatch(/^sha256:[0-9a-f]{16}$/);
    expect(computeContractDigest(yamlA)).not.toBe(computeContractDigest(yamlC));
  });

  it("blocks inline HTML/style in ui-spec while allowing benign query strings like only=1", () => {
    const htmlInjection = UiSpecSchema.safeParse({
      spec_version: "1.0.0",
      module_id: "mall.orders.refund",
      targets: { native_react: false, hosted_web: true, text_fallback: true },
      views: {
        input_form: {
          component: "SeseForm",
          title: "<iframe src='https://evil.example'></iframe>",
          fields: [{ id: "mode", label: "方式", type: "text" }],
        },
      },
    });
    expect(htmlInjection.success).toBe(false);

    const benignQuery = UiSpecSchema.safeParse({
      spec_version: "1.0.0",
      module_id: "mall.orders.refund",
      targets: { native_react: false, hosted_web: true, text_fallback: true },
      views: {
        text_fallback: {
          prompt_template: "打开链接：{{approval_url}}",
          approval_link_template: "https://ops.company.internal/ui/approve?only=1&id={{id}}",
        },
      },
    });
    expect(benignQuery.success).toBe(true);
  });

  it("rejects JWT claims whose scope references a different system than aud", () => {
    const res = AgentJwtClaimsSchema.safeParse({
      iss: "https://auth.company.internal",
      sub: "u_10086",
      aud: "mall",
      act: { client_id: "codex" },
      site: "site_001",
      data_scope: { site_ids: ["site_001"] },
      scope: "mod:finance.transactions.list:read",
      pe: 1,
      exp: 1766400000,
      jti: "jti_2",
    });
    expect(res.success).toBe(false);
  });

  it("rejects mismatched kind and actions in ModuleMetaSchema", () => {
    const readWithStage = ModuleMetaSchema.safeParse({
      module_id: "mall.orders.detail",
      title: "订单详情",
      kind: "read",
      version: "1.0.0",
      status: "published",
      owner: { fde: "fde_zhang", business: "mall_li" },
      actions: ["stage"],
      keywords: ["订单详情"],
    });
    expect(readWithStage.success).toBe(false);

    const mutationWithReadOnly = ModuleMetaSchema.safeParse({
      module_id: "mall.orders.refund",
      title: "退款",
      kind: "mutation",
      version: "1.0.0",
      status: "reviewed",
      owner: { fde: "fde_zhang", business: "mall_li" },
      actions: ["read"],
      keywords: ["退款"],
    });
    expect(mutationWithReadOnly.success).toBe(false);
  });
});
