import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { buildPackIndex, lintPack } from "../src/index.js";

const tempDirs: string[] = [];

function createFixturePack(overrides?: {
  refundMeta?: Record<string, unknown>;
  refundUiSpec?: Record<string, unknown>;
  detailMeta?: Record<string, unknown>;
  optionsMeta?: Record<string, unknown>;
}): string {
  const dir = mkdtempSync(join(tmpdir(), "fde-pack-test-"));
  tempDirs.push(dir);

  writeFileSync(
    join(dir, "manifest.json"),
    JSON.stringify(
      {
        pack_name: "test-pack",
        system_id: "mall",
        display_name: "Test Mall Pack",
        version: "1.0.0",
        auth_center_url: "https://auth.company.internal",
        approval_center_url: "https://ops.company.internal/ui/approve",
        api_base_url: "https://mall-api.company.internal",
      },
      null,
      2,
    ),
  );

  const writeMod = (
    rel: string,
    meta: Record<string, unknown>,
    contractYaml: string,
    uiSpec?: Record<string, unknown>,
  ) => {
    const modDir = join(dir, "modules", rel);
    mkdirSync(join(modDir, "evals"), { recursive: true });
    writeFileSync(join(modDir, "module.json"), JSON.stringify(meta, null, 2));
    writeFileSync(join(modDir, "contract.yaml"), contractYaml);
    writeFileSync(join(modDir, "guide.md"), `# ${meta.title}\n`);
    writeFileSync(
      join(modDir, "evals", "basic.eval.json"),
      JSON.stringify({
        module_id: meta.module_id,
        cases: [
          {
            id: "c1",
            name: "basic",
            user_utterance: "test",
            actor_role: "manager",
            site_id: "site_001",
            granted_scopes: [`mod:${meta.module_id}:${(meta.actions as string[])[0]}`],
            expected_outcome: "matched",
          },
        ],
      }),
    );
    if (uiSpec) {
      writeFileSync(join(modDir, "ui-spec.json"), JSON.stringify(uiSpec, null, 2));
    }
  };

  writeMod(
    "orders/detail",
    {
      module_id: "mall.orders.detail",
      title: "订单详情",
      kind: "read",
      version: "1.0.0",
      status: "published",
      owner: { fde: "fde_a", business: "biz_a" },
      actions: ["read"],
      keywords: ["订单详情"],
      unauthorized_policy: "explain",
      data_scope_dimension: "site",
      pii_fields: ["buyer_phone"],
      idempotent: true,
      risk_level: "low",
      upstream: [],
      downstream: ["mall.orders.refund"],
      evidence_refs: ["fact_1"],
      ...overrides?.detailMeta,
    },
    `openapi: "3.1.0"
info:
  title: Order Detail
  version: "1.0.0"
paths:
  /order/detail:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  order_no: { type: string }
`,
  );

  writeMod(
    "orders/refund-options",
    {
      module_id: "mall.orders.refund-options",
      title: "可退金额",
      kind: "read",
      version: "1.0.0",
      status: "published",
      owner: { fde: "fde_a", business: "biz_a" },
      actions: ["read"],
      keywords: ["可退金额"],
      unauthorized_policy: "explain",
      data_scope_dimension: "site",
      pii_fields: [],
      idempotent: true,
      risk_level: "low",
      upstream: ["mall.orders.detail"],
      downstream: ["mall.orders.refund"],
      evidence_refs: ["fact_2"],
      ...overrides?.optionsMeta,
    },
    `openapi: "3.1.0"
info:
  title: Refund Options
  version: "1.0.0"
paths:
  /refund/options:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  max_amount: { type: ["number", "null"] }
                  reasons: { type: array }
`,
  );

  writeMod(
    "orders/refund",
    {
      module_id: "mall.orders.refund",
      title: "主动退款",
      kind: "mutation",
      version: "1.0.0",
      status: "reviewed",
      owner: { fde: "fde_a", business: "biz_a" },
      actions: ["stage"],
      keywords: ["主动退款"],
      unauthorized_policy: "explain",
      data_scope_dimension: "site",
      pii_fields: ["buyer_phone"],
      idempotent: true,
      risk_level: "funds",
      upstream: ["mall.orders.detail", "mall.orders.refund-options"],
      downstream: [],
      evidence_refs: ["fact_3"],
      ...overrides?.refundMeta,
    },
    `openapi: "3.1.0"
info:
  title: Merchant Refund
  version: "1.0.0"
x-fde:
  readback:
    response_schema:
      type: object
      properties:
        refund_id: { type: string }
        refund_status: { type: string }
paths:
  /merchant/refund:
    post:
      responses:
        "200":
          description: ok
`,
    {
      spec_version: "1.0.0",
      module_id: "mall.orders.refund",
      targets: { native_react: false, hosted_web: true, text_fallback: true },
      views: {
        input_form: {
          component: "SeseForm",
          title: "发起退款",
          fields: [
            {
              id: "refund_amount",
              label: "金额",
              type: "number",
              max_from: "upstream.refund_options.max_amount",
              null_policy: "block_with_alert",
            },
            {
              id: "reason_code",
              label: "原因",
              type: "select",
              options_from: "upstream.refund_options.reasons",
            },
          ],
        },
        result_card: {
          component: "InfoCard",
          title: "结果",
          truth_bindings: ["readback.refund_id", "readback.refund_status"],
        },
      },
      ...overrides?.refundUiSpec,
    },
  );

  return dir;
}

afterEach(() => {
  while (tempDirs.length > 0) {
    rmSync(tempDirs.pop()!, { recursive: true, force: true });
  }
});

describe("@fde/pack-tools", () => {
  it("builds index with contract_digest and passes lint for a valid pack", () => {
    const dir = createFixturePack();
    const { index, checksums } = buildPackIndex(dir);
    expect(index.module_count).toBe(3);
    expect(index.modules[0].contract_digest).toMatch(/^sha256:[0-9a-f]{16}$/);
    expect(checksums["manifest.json"]).toBeTruthy();

    const report = lintPack(dir);
    expect(report.errors).toEqual([]);
    expect(report.warnings).toEqual([]);
  });

  it("detects broken upstream reference and circular upstream dependencies", () => {
    const brokenDir = createFixturePack({
      refundMeta: { upstream: ["mall.orders.nonexistent"] },
    });
    const brokenReport = lintPack(brokenDir);
    expect(brokenReport.errors.some((e) => e.code === "BROKEN_REFERENCE")).toBe(true);

    const cycleDir = createFixturePack({
      detailMeta: { upstream: ["mall.orders.refund-options"] },
      optionsMeta: { upstream: ["mall.orders.detail"] },
    });
    const cycleReport = lintPack(cycleDir);
    expect(cycleReport.errors.some((e) => e.code === "UPSTREAM_CYCLE")).toBe(true);
  });

  it("detects exact keyword collision across modules", () => {
    const dir = createFixturePack({
      detailMeta: { keywords: ["主动退款"] },
    });
    const report = lintPack(dir);
    expect(report.errors.some((e) => e.code === "KEYWORD_COLLISION")).toBe(true);
  });

  it("rejects dangling ui-spec max_from and truth_bindings references", () => {
    const dir = createFixturePack({
      refundUiSpec: {
        views: {
          input_form: {
            component: "SeseForm",
            title: "发起退款",
            fields: [
              {
                id: "refund_amount",
                label: "金额",
                type: "number",
                max_from: "upstream.refund_options.nonexistent_field",
              },
            ],
          },
          result_card: {
            component: "InfoCard",
            title: "结果",
            truth_bindings: ["readback.missing_field"],
          },
        },
      },
    });
    const report = lintPack(dir);
    expect(report.errors.some((e) => e.code === "DANGLING_UI_BINDING")).toBe(true);
    expect(report.errors.filter((e) => e.code === "DANGLING_UI_BINDING")).toHaveLength(2);
  });

  it("warns on non-idempotent funds mutation in reviewed status and blocks published without signoff", () => {
    const reviewedDir = createFixturePack({
      refundMeta: { idempotent: false, risk_level: "funds", status: "reviewed" },
    });
    const reviewedReport = lintPack(reviewedDir);
    expect(reviewedReport.errors).toEqual([]);
    expect(reviewedReport.warnings.some((w) => w.code === "SIGN_OFF_REQUIRED")).toBe(true);

    const publishedDir = createFixturePack({
      refundMeta: { idempotent: false, risk_level: "funds", status: "published" },
    });
    const publishedReport = lintPack(publishedDir);
    expect(publishedReport.errors.some((e) => e.code === "SIGN_OFF_REQUIRED")).toBe(true);
  });

  it("rejects broken x-fde.readback_module reference and ambiguous upstream action slugs", () => {
    const dir = createFixturePack();
    // 1. Point x-fde.readback_module to a nonexistent intra-pack module
    writeFileSync(
      join(dir, "modules", "orders", "refund", "contract.yaml"),
      `openapi: "3.1.0"
info:
  title: Merchant Refund
  version: "1.0.0"
x-fde:
  readback_module: mall.orders.nonexistent
  readback:
    response_schema:
      type: object
      properties:
        refund_id: { type: string }
        refund_status: { type: string }
paths:
  /merchant/refund:
    post:
      responses:
        "200":
          description: ok
`,
    );
    // 2. Add a second upstream with colliding action slug "refund-options" under another domain
    const extraDir = join(dir, "modules", "finance", "refund-options");
    mkdirSync(join(extraDir, "evals"), { recursive: true });
    writeFileSync(
      join(extraDir, "module.json"),
      JSON.stringify({
        module_id: "mall.finance.refund-options",
        title: "财务退款选项",
        kind: "read",
        version: "1.0.0",
        status: "published",
        owner: { fde: "fde_a", business: "biz_a" },
        actions: ["read"],
        keywords: ["财务退款选项"],
        upstream: [],
        downstream: [],
      }),
    );
    writeFileSync(join(extraDir, "contract.yaml"), `openapi: "3.1.0"\ninfo:\n  title: Fin\n  version: "1.0.0"\npaths: {}\n`);
    writeFileSync(join(extraDir, "guide.md"), "# Fin\n");
    writeFileSync(
      join(extraDir, "evals", "basic.eval.json"),
      JSON.stringify({
        module_id: "mall.finance.refund-options",
        cases: [
          {
            id: "f1",
            name: "basic",
            user_utterance: "test",
            actor_role: "manager",
            site_id: "site_001",
            granted_scopes: ["mod:mall.finance.refund-options:read"],
            expected_outcome: "matched",
          },
        ],
      }),
    );
    writeFileSync(
      join(dir, "modules", "orders", "refund", "module.json"),
      JSON.stringify({
        module_id: "mall.orders.refund",
        title: "主动退款",
        kind: "mutation",
        version: "1.0.0",
        status: "reviewed",
        owner: { fde: "fde_a", business: "biz_a" },
        actions: ["stage"],
        keywords: ["主动退款"],
        idempotent: true,
        risk_level: "funds",
        upstream: ["mall.orders.detail", "mall.orders.refund-options", "mall.finance.refund-options"],
        downstream: [],
      }),
    );

    const report = lintPack(dir);
    expect(report.errors.some((e) => e.code === "BROKEN_REFERENCE" && e.message.includes("mall.orders.nonexistent"))).toBe(true);
    expect(report.errors.some((e) => e.code === "AMBIGUOUS_UI_BINDING")).toBe(true);
  });
});
