import type { KillSwitchRule } from "@fde/protocol";
import { exportJWK, generateKeyPair, SignJWT, type JSONWebKeySet, type KeyLike } from "jose";
import { beforeAll, describe, expect, it } from "vitest";
import {
  DEFAULT_APPROVAL_EXECUTION_SECRET,
  createMockMallServer,
  redactPii,
  verifyBusinessRequest,
  type AuthVerifierProvider,
} from "../src/index.js";

describe("mock-mall", () => {
  let privateKey: KeyLike;
  let jwks: JSONWebKeySet;

  beforeAll(async () => {
    const pair = await generateKeyPair("ES256");
    privateKey = pair.privateKey;
    const publicJwk = await exportJWK(pair.publicKey);
    publicJwk.kid = "test-key-1";
    publicJwk.alg = "ES256";
    publicJwk.use = "sig";
    jwks = { keys: [publicJwk] };
  });

  async function signAgentToken(overrides: Record<string, unknown> = {}): Promise<string> {
    const payload = {
      iss: "https://auth.company.internal",
      sub: "u_manager_1",
      aud: "mall",
      act: { client_id: "codex" },
      site: "site_001",
      data_scope: { site_ids: ["site_001", "site_002"] },
      scope:
        "mod:mall.orders.detail:read mod:mall.orders.refund-options:read mod:mall.orders.refund:stage mod:mall.orders.after-sale-detail:read",
      pe: 5,
      jti: "jti_123",
      ...overrides,
    };

    return new SignJWT(payload)
      .setProtectedHeader({ alg: "ES256", kid: "test-key-1" })
      .setExpirationTime("10m")
      .sign(privateKey);
  }

  function makeProvider(opts?: {
    pe?: number;
    killSwitches?: KillSwitchRule[];
  }): AuthVerifierProvider {
    return {
      async getJwks() {
        return jwks;
      },
      async getUserPolicyEpoch() {
        return opts?.pe ?? 5;
      },
      async getKillSwitches() {
        return opts?.killSwitches ?? [];
      },
    };
  }

  describe("PII redaction", () => {
    it("masks buyer_phone, receiver_mobile, and receiver_address without mutating input", () => {
      const original = {
        order_no: "ORD-1",
        buyer_phone: "13800138000",
        receiver_mobile: "13912345678",
        receiver_address: "浙江省杭州市西湖区某某路1号",
        nested: {
          buyer_phone: "13600009999",
        },
      };

      const redacted = redactPii(original);
      expect(redacted.buyer_phone).toBe("138****8000");
      expect(redacted.receiver_mobile).toBe("139****5678");
      expect(redacted.receiver_address).toBe("浙江省杭州市****");
      expect(redacted.nested.buyer_phone).toBe("136****9999");
      // Original is untouched
      expect(original.buyer_phone).toBe("13800138000");
    });
  });

  describe("6-step auth protocol verifier", () => {
    it("enforces default-deny for unbound endpoint or missing token/site", async () => {
      const token = await signAgentToken();
      const provider = makeProvider();

      const unbound = await verifyBusinessRequest(
        {
          token,
          expectedAud: "mall",
          requiredModule: undefined,
          requiredAction: "read",
          requestSiteId: "site_001",
        },
        provider,
      );
      expect(unbound.ok).toBe(false);
      if (!unbound.ok) expect(unbound.code).toBe("UNBOUND_ENDPOINT");

      const noToken = await verifyBusinessRequest(
        {
          token: undefined,
          expectedAud: "mall",
          requiredModule: "mall.orders.detail",
          requiredAction: "read",
          requestSiteId: "site_001",
        },
        provider,
      );
      expect(noToken.ok).toBe(false);
      if (!noToken.ok) expect(noToken.status).toBe(401);

      const noSite = await verifyBusinessRequest(
        {
          token,
          expectedAud: "mall",
          requiredModule: "mall.orders.detail",
          requiredAction: "read",
          requestSiteId: undefined,
        },
        provider,
      );
      expect(noSite.ok).toBe(false);
      if (!noSite.ok) expect(noSite.code).toBe("MISSING_SITE_ID");
    });

    it("rejects wrong audience, missing scope, cross-site access, and revoked pe", async () => {
      const provider = makeProvider({ pe: 5 });

      // Wrong audience
      const wmsToken = await signAgentToken({
        aud: "wms",
        scope: "mod:wms.stock.query:read",
      });
      const audRes = await verifyBusinessRequest(
        {
          token: wmsToken,
          expectedAud: "mall",
          requiredModule: "mall.orders.detail",
          requiredAction: "read",
          requestSiteId: "site_001",
        },
        provider,
      );
      expect(audRes.ok).toBe(false);
      if (!audRes.ok) expect(audRes.code).toBe("INVALID_AUDIENCE");

      // Missing scope
      const readOnlyToken = await signAgentToken({
        scope: "mod:mall.orders.detail:read",
      });
      const scopeRes = await verifyBusinessRequest(
        {
          token: readOnlyToken,
          expectedAud: "mall",
          requiredModule: "mall.orders.refund",
          requiredAction: "stage",
          requestSiteId: "site_001",
        },
        provider,
      );
      expect(scopeRes.ok).toBe(false);
      if (!scopeRes.ok) expect(scopeRes.code).toBe("INSUFFICIENT_SCOPE");

      // Cross-site access
      const validToken = await signAgentToken();
      const siteRes = await verifyBusinessRequest(
        {
          token: validToken,
          expectedAud: "mall",
          requiredModule: "mall.orders.detail",
          requiredAction: "read",
          requestSiteId: "site_003",
        },
        provider,
      );
      expect(siteRes.ok).toBe(false);
      if (!siteRes.ok) expect(siteRes.code).toBe("SITE_SCOPE_VIOLATION");

      // Revoked policy epoch
      const revokedProvider = makeProvider({ pe: 6 });
      const peRes = await verifyBusinessRequest(
        {
          token: validToken,
          expectedAud: "mall",
          requiredModule: "mall.orders.detail",
          requiredAction: "read",
          requestSiteId: "site_001",
        },
        revokedProvider,
      );
      expect(peRes.ok).toBe(false);
      if (!peRes.ok) expect(peRes.code).toBe("POLICY_EPOCH_REVOKED");
    });

    it("enforces kill-switch rules (readonly blocks stage, allows read; disabled blocks all)", async () => {
      const token = await signAgentToken();

      const readonlyProvider = makeProvider({
        killSwitches: [
          {
            rule_id: "ks_1",
            scope_type: "module",
            target_id: "mall.orders.refund",
            mode: "readonly",
            reason: "Incident mitigation",
            created_by: "ops_1",
            created_at: new Date().toISOString(),
          },
        ],
      });

      const readAllowed = await verifyBusinessRequest(
        {
          token,
          expectedAud: "mall",
          requiredModule: "mall.orders.detail",
          requiredAction: "read",
          requestSiteId: "site_001",
        },
        readonlyProvider,
      );
      expect(readAllowed.ok).toBe(true);

      const stageBlocked = await verifyBusinessRequest(
        {
          token,
          expectedAud: "mall",
          requiredModule: "mall.orders.refund",
          requiredAction: "stage",
          requestSiteId: "site_001",
        },
        readonlyProvider,
      );
      expect(stageBlocked.ok).toBe(false);
      if (!stageBlocked.ok) expect(stageBlocked.code).toBe("KILL_SWITCH_READONLY");

      const disabledProvider = makeProvider({
        killSwitches: [
          {
            rule_id: "ks_2",
            scope_type: "site",
            target_id: "site_001",
            mode: "disabled",
            reason: "Site maintenance",
            created_by: "ops_1",
            created_at: new Date().toISOString(),
          },
        ],
      });

      const disabledBlocked = await verifyBusinessRequest(
        {
          token,
          expectedAud: "mall",
          requiredModule: "mall.orders.detail",
          requiredAction: "read",
          requestSiteId: "site_001",
        },
        disabledProvider,
      );
      expect(disabledBlocked.ok).toBe(false);
      if (!disabledBlocked.ok) expect(disabledBlocked.code).toBe("KILL_SWITCH_DISABLED");
    });
  });

  describe("mock-mall HTTP endpoints", () => {
    it("returns redacted order detail and blocks cross-site order access", async () => {
      const app = createMockMallServer({ authProvider: makeProvider() });
      const token = await signAgentToken();

      const health = await app.inject({ method: "GET", url: "/health" });
      expect(health.statusCode).toBe(200);

      const detailRes = await app.inject({
        method: "GET",
        url: "/micro/mall-extend/order/detail?order_no=ORD-20261222-001&site_id=site_001",
        headers: { authorization: `Bearer ${token}` },
      });
      expect(detailRes.statusCode).toBe(200);
      const detail = detailRes.json();
      expect(detail.order_no).toBe("ORD-20261222-001");
      expect(detail.suborder_id).toBe("SUB-001");
      expect(detail.paid_amount).toBe(120);
      expect(detail.buyer_phone).toBe("138****8000");
      expect(detail.receiver_address).toBe("浙江省杭州市****");

      // Cross-site order with site_001 token requesting site_003
      const crossSiteRes = await app.inject({
        method: "GET",
        url: "/micro/mall-extend/order/detail?order_no=ORD-SITE3-001&site_id=site_003",
        headers: { authorization: `Bearer ${token}` },
      });
      expect(crossSiteRes.statusCode).toBe(403);
      expect(crossSiteRes.json().error).toBe("SITE_SCOPE_VIOLATION");

      // Attempting to query ORD-SITE3-001 with site_id=site_001 is also blocked
      const orderSiteMismatch = await app.inject({
        method: "GET",
        url: "/micro/mall-extend/order/detail?order_no=ORD-SITE3-001&site_id=site_001",
        headers: { authorization: `Bearer ${token}` },
      });
      expect(orderSiteMismatch.statusCode).toBe(403);
      expect(orderSiteMismatch.json().error).toBe("CROSS_SITE_ORDER_ACCESS");

      await app.close();
    });

    it("returns null max_amount for ORD-NULL-001 and supports refund + readback", async () => {
      const app = createMockMallServer({ authProvider: makeProvider() });
      const token = await signAgentToken();

      const nullOpts = await app.inject({
        method: "GET",
        url: "/micro/mall-extend/merchant/refund/options?order_no=ORD-NULL-001&suborder_id=SUB-NULL&site_id=site_001",
        headers: { authorization: `Bearer ${token}` },
      });
      expect(nullOpts.statusCode).toBe(200);
      expect(nullOpts.json().max_amount).toBeNull();

      const refundRes = await app.inject({
        method: "POST",
        url: "/micro/mall-extend/merchant/refund",
        headers: {
          "x-approval-center-token": DEFAULT_APPROVAL_EXECUTION_SECRET,
          "x-site-id": "site_001",
        },
        payload: {
          order_no: "ORD-20261222-001",
          suborder_id: "SUB-001",
          refund_mode: "partial",
          refund_amount: 50,
          reason_code: "NEGOTIATED_REFUND",
        },
      });
      expect(refundRes.statusCode).toBe(200);
      const { refund_id } = refundRes.json();
      expect(refund_id).toMatch(/^RF-/);

      // Readback by refund_id
      const rbById = await app.inject({
        method: "GET",
        url: `/micro/mall-extend/refund/combine/getByRefundId?refund_id=${refund_id}&site_id=site_001`,
        headers: { authorization: `Bearer ${token}` },
      });
      expect(rbById.statusCode).toBe(200);
      expect(rbById.json().refunded_amount).toBe(50);
      expect(rbById.json().buyer_phone).toBe("138****8000");

      // Readback by order_no
      const rbByOrder = await app.inject({
        method: "GET",
        url: `/micro/mall-extend/refund/combine/getByRefundId?order_no=ORD-20261222-001&site_id=site_001`,
        headers: { authorization: `Bearer ${token}` },
      });
      expect(rbByOrder.statusCode).toBe(200);
      expect(rbByOrder.json().refund_id).toBe(refund_id);

      await app.close();
    });

    it("simulates 504 timeout on ORD-TIMEOUT-001 for both not_applied and applied_silently", async () => {
      // Case 1: not_applied (default)
      const appNotApplied = createMockMallServer({
        authProvider: makeProvider(),
        timeoutBehavior: "not_applied",
      });
      const res1 = await appNotApplied.inject({
        method: "POST",
        url: "/micro/mall-extend/merchant/refund",
        headers: {
          "x-approval-center-token": DEFAULT_APPROVAL_EXECUTION_SECRET,
          "x-site-id": "site_001",
        },
        payload: {
          order_no: "ORD-TIMEOUT-001",
          suborder_id: "SUB-TO",
          refund_mode: "partial",
          refund_amount: 40,
          reason_code: "QUALITY_ISSUE",
        },
      });
      expect(res1.statusCode).toBe(504);

      const rb1 = await appNotApplied.inject({
        method: "GET",
        url: "/micro/mall-extend/refund/combine/getByRefundId?order_no=ORD-TIMEOUT-001&site_id=site_001",
        headers: { "x-approval-center-token": DEFAULT_APPROVAL_EXECUTION_SECRET },
      });
      expect(rb1.statusCode).toBe(404);
      await appNotApplied.close();

      // Case 2: applied_silently
      const appSilent = createMockMallServer({
        authProvider: makeProvider(),
        timeoutBehavior: "applied_silently",
      });
      const res2 = await appSilent.inject({
        method: "POST",
        url: "/micro/mall-extend/merchant/refund",
        headers: {
          "x-approval-center-token": DEFAULT_APPROVAL_EXECUTION_SECRET,
          "x-site-id": "site_001",
        },
        payload: {
          order_no: "ORD-TIMEOUT-001",
          suborder_id: "SUB-TO",
          refund_mode: "partial",
          refund_amount: 40,
          reason_code: "QUALITY_ISSUE",
        },
      });
      expect(res2.statusCode).toBe(504);

      const rb2 = await appSilent.inject({
        method: "GET",
        url: "/micro/mall-extend/refund/combine/getByRefundId?order_no=ORD-TIMEOUT-001&site_id=site_001",
        headers: { "x-approval-center-token": DEFAULT_APPROVAL_EXECUTION_SECRET },
      });
      expect(rb2.statusCode).toBe(200);
      expect(rb2.json().refunded_amount).toBe(40);
      await appSilent.close();
    });
  });
});
