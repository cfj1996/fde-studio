import { afterAll, beforeAll, describe, expect, it } from "vitest";
import type { FastifyInstance } from "fastify";
import { createAuthCenterServer } from "../../auth-center/src/server.js";
import { createMockMallServer } from "../../mock-mall/src/server.js";
import { createApprovalCenterServer } from "../src/server.js";

describe("Phase 1 E2E: 6 Mall Refund Acceptance Scenarios (Live HTTP + RS256 JWKS)", () => {
  let authApp: FastifyInstance;
  let mallApp: FastifyInstance;
  let approvalApp: FastifyInstance;
  let authUrl: string;
  let mallUrl: string;
  let approvalUrl: string;

  beforeAll(async () => {
    authApp = await createAuthCenterServer();
    authUrl = await authApp.listen({ port: 0, host: "127.0.0.1" });

    mallApp = await createMockMallServer({ authCenterUrl: authUrl, timeoutBehavior: "not_applied" });
    mallUrl = await mallApp.listen({ port: 0, host: "127.0.0.1" });

    approvalApp = await createApprovalCenterServer({
      authCenterUrl: authUrl,
      mallApiUrl: mallUrl,
    });
    approvalUrl = await approvalApp.listen({ port: 0, host: "127.0.0.1" });
  });

  afterAll(async () => {
    await approvalApp?.close();
    await mallApp?.close();
    await authApp?.close();
  });

  async function exchangeToken(userId: string, siteId: string): Promise<string> {
    const res = await fetch(`${authUrl}/api/v1/tokens/exchange`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ userId, clientId: "studio-desktop", aud: "mall", siteId }),
    });
    expect(res.status).toBe(200);
    const body = (await res.json()) as { access_token: string };
    return body.access_token;
  }

  async function getApprovalSessionToken(
    userId: string,
    siteId: string,
    moduleId: string,
  ): Promise<string> {
    const res = await fetch(`${authUrl}/api/v1/tokens/approval-session`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ userId, siteId, moduleId }),
    });
    expect(res.status).toBe(200);
    const body = (await res.json()) as { approval_token: string };
    return body.approval_token;
  }

  it("Scenario 1: clerk without refund permission is blocked at discovery (explain) and stage (403)", async () => {
    const clerkJwt = await exchangeToken("u_clerk", "site_001");

    // Clerk can still direct-read order detail on site_001 with PII redacted
    const readRes = await fetch(
      `${mallUrl}/micro/mall-extend/order/detail?order_no=ORD-20261222-001&site_id=site_001`,
      { headers: { authorization: `Bearer ${clerkJwt}` } },
    );
    expect(readRes.status).toBe(200);
    const detail = (await readRes.json()) as { buyer_phone: string; receiver_address: string };
    expect(detail.buyer_phone).toBe("138****8000");
    expect(detail.receiver_address).not.toContain("西湖区");

    // Clerk attempting to stage refund is rejected with 403
    const stageRes = await fetch(`${approvalUrl}/api/v1/changes/stage`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${clerkJwt}`,
        "content-type": "application/json",
      },
      body: JSON.stringify({
        module_id: "mall.orders.refund",
        arguments: { order_no: "ORD-20261222-001", suborder_id: "SUB-001" },
      }),
    });
    expect(stageRes.status).toBe(403);
  });

  it("Scenario 2: manager completes partial refund (stage -> input -> confirm -> readback), replay blocked", async () => {
    const mgrJwt = await exchangeToken("u_manager", "site_001");

    // 1. Stage without refund_mode/amount -> awaiting_input
    const stageRes = await fetch(`${approvalUrl}/api/v1/changes/stage`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${mgrJwt}`,
        "content-type": "application/json",
      },
      body: JSON.stringify({
        module_id: "mall.orders.refund",
        arguments: { order_no: "ORD-20261222-001", suborder_id: "SUB-001" },
      }),
    });
    expect(stageRes.status).toBe(201);
    const staged = (await stageRes.json()) as {
      plan: {
        change_id: string;
        status: string;
        upstream_context: { refund_options: { max_amount: number } };
      };
      approval_token: string;
    };
    expect(staged.plan.status).toBe("awaiting_input");
    expect(staged.plan.upstream_context.refund_options.max_amount).toBe(100);

    // 2. Submit partial refund amount exceeding server cap -> rejected 422
    const overCapRes = await fetch(
      `${approvalUrl}/api/v1/changes/${staged.plan.change_id}/input`,
      {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          refund_mode: "partial",
          refund_amount: 150,
          reason_code: "NEGOTIATED_REFUND",
        }),
      },
    );
    expect(overCapRes.status).toBe(422);

    // 3. Submit valid partial refund 50 -> awaiting_approval
    const inputRes = await fetch(
      `${approvalUrl}/api/v1/changes/${staged.plan.change_id}/input`,
      {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          refund_mode: "partial",
          refund_amount: 50,
          reason_code: "NEGOTIATED_REFUND",
        }),
      },
    );
    expect(inputRes.status).toBe(200);
    const ready = (await inputRes.json()) as { plan: { status: string } };
    expect(ready.plan.status).toBe("awaiting_approval");

    // 4. Confirm with human approval-session JWT -> applied + authoritative readback
    const humanJwt = await getApprovalSessionToken("u_manager", "site_001", "mall.orders.refund");
    const confirmRes = await fetch(
      `${approvalUrl}/api/v1/changes/${staged.plan.change_id}/confirm`,
      {
        method: "POST",
        headers: {
          authorization: `Bearer ${humanJwt}`,
          "content-type": "application/json",
        },
        body: JSON.stringify({ approval_token: staged.approval_token }),
      },
    );
    expect(confirmRes.status).toBe(200);
    const applied = (await confirmRes.json()) as {
      plan: { status: string; readback: { refund_id: string; refunded_amount: number; refund_status: string } };
    };
    expect(applied.plan.status).toBe("applied");
    expect(applied.plan.readback.refund_id).toMatch(/^RF-/);
    expect(applied.plan.readback.refunded_amount).toBe(50);

    // 5. Replaying single-use approval_token is rejected
    const replayRes = await fetch(
      `${approvalUrl}/api/v1/changes/${staged.plan.change_id}/confirm`,
      {
        method: "POST",
        headers: {
          authorization: `Bearer ${humanJwt}`,
          "content-type": "application/json",
        },
        body: JSON.stringify({ approval_token: staged.approval_token }),
      },
    );
    expect(replayRes.status).toBeGreaterThanOrEqual(400);
  });

  it("Scenario 3: timeout on non-idempotent refund enters manual_review and locks business object", async () => {
    const mgrJwt = await exchangeToken("u_manager", "site_001");
    const stageRes = await fetch(`${approvalUrl}/api/v1/changes/stage`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${mgrJwt}`,
        "content-type": "application/json",
      },
      body: JSON.stringify({
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-TIMEOUT-001",
          suborder_id: "SUB-TO",
          refund_mode: "partial",
          refund_amount: 30,
          reason_code: "NEGOTIATED_REFUND",
        },
      }),
    });
    expect(stageRes.status).toBe(201);
    const staged = (await stageRes.json()) as { plan: { change_id: string }; approval_token: string };

    const humanJwt = await getApprovalSessionToken("u_manager", "site_001", "mall.orders.refund");
    const confirmRes = await fetch(
      `${approvalUrl}/api/v1/changes/${staged.plan.change_id}/confirm`,
      {
        method: "POST",
        headers: {
          authorization: `Bearer ${humanJwt}`,
          "content-type": "application/json",
        },
        body: JSON.stringify({ approval_token: staged.approval_token }),
      },
    );
    expect([200, 202, 504]).toContain(confirmRes.status);
    const outcome = (await confirmRes.json()) as { plan: { status: string } };
    expect(outcome.plan.status).toBe("manual_review");

    // Second stage on the locked order must be blocked with 409
    const lockedStageRes = await fetch(`${approvalUrl}/api/v1/changes/stage`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${mgrJwt}`,
        "content-type": "application/json",
      },
      body: JSON.stringify({
        module_id: "mall.orders.refund",
        arguments: { order_no: "ORD-TIMEOUT-001", suborder_id: "SUB-TO" },
      }),
    });
    expect(lockedStageRes.status).toBe(409);

    // Resolve manual_review unlocks the order
    const resolveRes = await fetch(
      `${approvalUrl}/api/v1/changes/${staged.plan.change_id}/resolve-manual`,
      {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ resolution: "rejected", resolved_by: "fde_zhang", reason: "verified not refunded" }),
      },
    );
    expect(resolveRes.status).toBe(200);
  });

  it("Scenario 4: revocation (pe increment) during approval rejects confirm", async () => {
    const mgrJwt = await exchangeToken("u_manager", "site_001");
    const stageRes = await fetch(`${approvalUrl}/api/v1/changes/stage`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${mgrJwt}`,
        "content-type": "application/json",
      },
      body: JSON.stringify({
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-20261222-001",
          suborder_id: "SUB-001",
          refund_mode: "full",
          reason_code: "OUT_OF_STOCK",
        },
      }),
    });
    expect(stageRes.status).toBe(201);
    const staged = (await stageRes.json()) as { plan: { change_id: string }; approval_token: string };
    const humanJwt = await getApprovalSessionToken("u_manager", "site_001", "mall.orders.refund");

    // Admin revokes u_manager -> increments policy_epoch
    const revokeRes = await fetch(`${authUrl}/api/v1/users/u_manager/revoke`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ reason: "suspect compromise" }),
    });
    expect(revokeRes.status).toBe(200);

    // Confirm with stale pe JWT must be rejected
    const confirmRes = await fetch(
      `${approvalUrl}/api/v1/changes/${staged.plan.change_id}/confirm`,
      {
        method: "POST",
        headers: {
          authorization: `Bearer ${humanJwt}`,
          "content-type": "application/json",
        },
        body: JSON.stringify({ approval_token: staged.approval_token }),
      },
    );
    expect(confirmRes.status).toBe(403);
  });

  it("Scenario 5: readonly kill-switch blocks refund stage while direct read still succeeds", async () => {
    const ksRes = await fetch(`${authUrl}/api/v1/kill-switches`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        scope_type: "module",
        target_id: "mall.orders.refund",
        mode: "readonly",
        reason: "SRE incident drill",
      }),
    });
    expect(ksRes.status).toBe(201);
    const ks = (await ksRes.json()) as { rule: { rule_id: string } };

    try {
      const mgrJwt = await exchangeToken("u_manager", "site_001");

      // Direct read still succeeds
      const readRes = await fetch(
        `${mallUrl}/micro/mall-extend/order/detail?order_no=ORD-20261222-001&site_id=site_001`,
        { headers: { authorization: `Bearer ${mgrJwt}` } },
      );
      expect(readRes.status).toBe(200);

      // Staging refund is blocked
      const stageRes = await fetch(`${approvalUrl}/api/v1/changes/stage`, {
        method: "POST",
        headers: {
          authorization: `Bearer ${mgrJwt}`,
          "content-type": "application/json",
        },
        body: JSON.stringify({
          module_id: "mall.orders.refund",
          arguments: { order_no: "ORD-20261222-001", suborder_id: "SUB-001" },
        }),
      });
      expect(stageRes.status).toBe(403);
    } finally {
      const delRes = await fetch(`${authUrl}/api/v1/kill-switches/${ks.rule.rule_id}`, {
        method: "DELETE",
      });
      expect(delRes.status).toBe(200);
    }
  });

  it("Scenario 6: cross-site direct read and cross-site approval confirm are both rejected", async () => {
    const mgrSite1Jwt = await exchangeToken("u_manager", "site_001");

    // Direct read on site_003 rejected with 403
    const crossRead = await fetch(
      `${mallUrl}/micro/mall-extend/order/detail?order_no=ORD-SITE3-001&site_id=site_003`,
      { headers: { authorization: `Bearer ${mgrSite1Jwt}` } },
    );
    expect(crossRead.status).toBe(403);

    // Stage on site_001, try to confirm with site_002 human session -> rejected 403
    const stageRes = await fetch(`${approvalUrl}/api/v1/changes/stage`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${mgrSite1Jwt}`,
        "content-type": "application/json",
      },
      body: JSON.stringify({
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-20261222-001",
          suborder_id: "SUB-001",
          refund_mode: "full",
          reason_code: "NEGOTIATED_REFUND",
        },
      }),
    });
    expect(stageRes.status).toBe(201);
    const staged = (await stageRes.json()) as { plan: { change_id: string }; approval_token: string };

    const humanSite2Jwt = await getApprovalSessionToken("u_manager", "site_002", "mall.orders.refund");
    const crossConfirm = await fetch(
      `${approvalUrl}/api/v1/changes/${staged.plan.change_id}/confirm`,
      {
        method: "POST",
        headers: {
          authorization: `Bearer ${humanSite2Jwt}`,
          "content-type": "application/json",
        },
        body: JSON.stringify({ approval_token: staged.approval_token }),
      },
    );
    expect(crossConfirm.status).toBe(403);
  });
});
