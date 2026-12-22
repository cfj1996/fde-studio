import type { KillSwitchRule } from "@fde/protocol";
import { exportJWK, generateKeyPair, SignJWT, type JSONWebKeySet, type KeyLike } from "jose";
import { beforeAll, describe, expect, it } from "vitest";
import {
  createApprovalCenterServer,
  type AuthClient,
  type BackendClient,
} from "../src/index.js";

describe("approval-center", () => {
  let privateKey: KeyLike;
  let jwks: JSONWebKeySet;

  beforeAll(async () => {
    const pair = await generateKeyPair("ES256");
    privateKey = pair.privateKey;
    const publicJwk = await exportJWK(pair.publicKey);
    publicJwk.kid = "approval-test-key";
    publicJwk.alg = "ES256";
    publicJwk.use = "sig";
    jwks = { keys: [publicJwk] };
  });

  async function signAgentJwt(overrides: Record<string, unknown> = {}): Promise<string> {
    return new SignJWT({
      iss: "https://auth.company.internal",
      sub: "u_manager_1",
      aud: "mall",
      act: { client_id: "codex" },
      site: "site_001",
      data_scope: { site_ids: ["site_001", "site_002"] },
      scope:
        "mod:mall.orders.detail:read mod:mall.orders.refund-options:read mod:mall.orders.refund:stage",
      pe: 3,
      jti: "agent_jti_1",
      ...overrides,
    })
      .setProtectedHeader({ alg: "ES256", kid: "approval-test-key" })
      .setExpirationTime("10m")
      .sign(privateKey);
  }

  async function signHumanApproveJwt(overrides: Record<string, unknown> = {}): Promise<string> {
    return new SignJWT({
      iss: "https://auth.company.internal",
      sub: "u_manager_1",
      aud: "mall",
      site: "site_001",
      data_scope: { site_ids: ["site_001", "site_002"] },
      scope: "mod:mall.orders.refund:approve",
      pe: 3,
      jti: "approve_jti_1",
      ...overrides,
    })
      .setProtectedHeader({ alg: "ES256", kid: "approval-test-key" })
      .setExpirationTime("10m")
      .sign(privateKey);
  }

  function createMockAuthClient(state: {
    pe: number;
    killSwitches: KillSwitchRule[];
  }): AuthClient {
    return {
      async getJwks() {
        return jwks;
      },
      async getUserPolicyEpoch() {
        return state.pe;
      },
      async getKillSwitches() {
        return state.killSwitches;
      },
    };
  }

  function createMockBackend(opts?: {
    maxAmount?: number | null;
    timeout?: boolean;
    appliedSilently?: boolean;
  }): { client: BackendClient; getExecCount: () => number } {
    let execCount = 0;
    const refunds = new Map<string, Record<string, unknown>>();
    const maxAmount = opts && "maxAmount" in opts ? opts.maxAmount : 100;

    const client: BackendClient = {
      async getOrderDetail({ order_no }) {
        return {
          order_no,
          suborder_id: "SUB-001",
          paid_amount: 120,
          freight_amount: 10,
          buyer_phone: "138****8000",
          receiver_address: "浙江省杭州市****",
          order_status: "PAID",
        };
      },
      async getRefundOptions() {
        return {
          max_amount: maxAmount,
          reasons: [
            { label: "协商一致退款", value: "NEGOTIATED_REFUND" },
            { label: "商品质量问题", value: "QUALITY_ISSUE" },
          ],
          supports_freight_refund: true,
        };
      },
      async executeRefund({ body }) {
        execCount += 1;
        const orderNo = String(body.order_no);
        const amount = Number(body.refund_amount);
        const record = {
          refund_id: `RF-TEST-${execCount}`,
          order_no: orderNo,
          refund_status: "REFUNDED",
          refunded_amount: amount,
          buyer_phone: "138****8000",
          created_at: new Date().toISOString(),
        };

        if (opts?.timeout) {
          if (opts.appliedSilently) {
            refunds.set(orderNo, record);
          }
          return { status: 504, timedOut: true };
        }

        refunds.set(orderNo, record);
        return {
          status: 200,
          data: {
            refund_id: record.refund_id,
            refund_status: record.refund_status,
            refunded_amount: record.refunded_amount,
          },
        };
      },
      async getAfterSaleDetail({ refund_id, order_no }) {
        if (order_no && refunds.has(order_no)) {
          return refunds.get(order_no)!;
        }
        if (refund_id) {
          for (const rec of refunds.values()) {
            if (rec.refund_id === refund_id) return rec;
          }
        }
        return null;
      },
    };

    return { client, getExecCount: () => execCount };
  }

  it("runs stage -> input -> confirm -> readback and loads pack metadata & ui-spec", async () => {
    const authState = { pe: 3, killSwitches: [] as KillSwitchRule[] };
    const backend = createMockBackend({ maxAmount: 100 });
    const app = createApprovalCenterServer({
      authClient: createMockAuthClient(authState),
      backendClient: backend.client,
    });

    const health = await app.inject({ method: "GET", url: "/health" });
    expect(health.statusCode).toBe(200);

    const agentJwt = await signAgentJwt();
    // Stage with incomplete form fields -> awaiting_input
    const stageRes = await app.inject({
      method: "POST",
      url: "/api/v1/changes/stage",
      headers: { authorization: `Bearer ${agentJwt}` },
      payload: {
        module_id: "mall.orders.refund",
        arguments: { order_no: "ORD-20261222-001" },
      },
    });
    expect(stageRes.statusCode).toBe(201);
    const staged = stageRes.json();
    expect(staged.status).toBe("awaiting_input");
    expect(staged.plan.module_version).toBe("1.0.0");
    expect(staged.plan.contract_digest).toMatch(/^sha256:[0-9a-f]{16}$/);
    expect(staged.plan.idempotent).toBe(false);
    expect(staged.ui_spec.module_id).toBe("mall.orders.refund");
    expect(staged.approval_token).toBeTruthy();
    expect(staged.approval_url).toContain(staged.change_id);

    // Fetch change plan
    const getRes = await app.inject({
      method: "GET",
      url: `/api/v1/changes/${staged.change_id}`,
    });
    expect(getRes.statusCode).toBe(200);
    expect(getRes.json().upstream_context.refund_options.max_amount).toBe(100);

    // Reject out-of-range partial amount (> max_amount)
    const badInput = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${staged.change_id}/input`,
      payload: {
        refund_mode: "partial",
        refund_amount: 150,
        reason_code: "NEGOTIATED_REFUND",
      },
    });
    expect(badInput.statusCode).toBe(422);
    expect(badInput.json().error).toBe("INVALID_REFUND_AMOUNT");

    // Submit valid partial refund input -> awaiting_approval
    const inputRes = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${staged.change_id}/input`,
      payload: {
        refund_mode: "partial",
        refund_amount: 45,
        reason_code: "NEGOTIATED_REFUND",
      },
    });
    expect(inputRes.statusCode).toBe(200);
    expect(inputRes.json().plan.status).toBe("awaiting_approval");

    // Confirm with human approve JWT + single-use approval_token
    const approveJwt = await signHumanApproveJwt();
    const confirmRes = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${staged.change_id}/confirm`,
      headers: { authorization: `Bearer ${approveJwt}` },
      payload: { approval_token: staged.approval_token },
    });
    expect(confirmRes.statusCode).toBe(200);
    const confirmed = confirmRes.json();
    expect(confirmed.plan.status).toBe("applied");
    expect(confirmed.readback.refunded_amount).toBe(45);
    expect(confirmed.plan.readback.refund_id).toBe("RF-TEST-1");
    expect(backend.getExecCount()).toBe(1);

    // Replay with the same approval_token MUST be rejected (zero replay)
    const replayRes = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${staged.change_id}/confirm`,
      headers: { authorization: `Bearer ${approveJwt}` },
      payload: { approval_token: staged.approval_token },
    });
    expect(replayRes.statusCode).toBe(409);
    expect(replayRes.json().error).toBe("APPROVAL_TOKEN_ALREADY_USED");
    expect(backend.getExecCount()).toBe(1);

    // Audit records should include change_staged and change_approved
    const auditRes = await app.inject({ method: "GET", url: "/api/v1/audit" });
    expect(auditRes.statusCode).toBe(200);
    const events = auditRes.json().records.map((r: { event_type: string }) => r.event_type);
    expect(events).toEqual(["change_staged", "change_approved"]);

    await app.close();
  });

  it("blocks staging with 422 NULL_CAP_UNVERIFIED when upstream max_amount is null", async () => {
    const authState = { pe: 3, killSwitches: [] as KillSwitchRule[] };
    const backend = createMockBackend({ maxAmount: null });
    const app = createApprovalCenterServer({
      authClient: createMockAuthClient(authState),
      backendClient: backend.client,
    });

    const agentJwt = await signAgentJwt();
    const res = await app.inject({
      method: "POST",
      url: "/api/v1/changes/stage",
      headers: { authorization: `Bearer ${agentJwt}` },
      payload: {
        module_id: "mall.orders.refund",
        arguments: { order_no: "ORD-NULL-001" },
      },
    });
    expect(res.statusCode).toBe(422);
    expect(res.json().error).toBe("NULL_CAP_UNVERIFIED");

    await app.close();
  });

  it("auto-sets refund_amount = max_amount for full refund and rejects if pe is revoked before confirm", async () => {
    const authState = { pe: 3, killSwitches: [] as KillSwitchRule[] };
    const backend = createMockBackend({ maxAmount: 100 });
    const app = createApprovalCenterServer({
      authClient: createMockAuthClient(authState),
      backendClient: backend.client,
    });

    const agentJwt = await signAgentJwt();
    const stageRes = await app.inject({
      method: "POST",
      url: "/api/v1/changes/stage",
      headers: { authorization: `Bearer ${agentJwt}` },
      payload: {
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-20261222-001",
          refund_mode: "full",
          reason_code: "QUALITY_ISSUE",
        },
      },
    });
    expect(stageRes.statusCode).toBe(201);
    const staged = stageRes.json();
    expect(staged.status).toBe("awaiting_approval");
    expect(staged.plan.arguments.refund_amount).toBe(100);

    // Revoke user policy epoch before human confirms
    authState.pe = 4;

    const approveJwt = await signHumanApproveJwt({ pe: 3 });
    const confirmRes = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${staged.change_id}/confirm`,
      headers: { authorization: `Bearer ${approveJwt}` },
      payload: { approval_token: staged.approval_token },
    });
    expect(confirmRes.statusCode).toBe(403);
    expect(confirmRes.json().error).toBe("POLICY_EPOCH_REVOKED");
    expect(confirmRes.json().plan.status).toBe("rejected");
    expect(backend.getExecCount()).toBe(0);

    await app.close();
  });

  it("handles timeout -> uncertain -> reconciliation -> applied when backend applied silently", async () => {
    const authState = { pe: 3, killSwitches: [] as KillSwitchRule[] };
    const backend = createMockBackend({
      maxAmount: 80,
      timeout: true,
      appliedSilently: true,
    });
    const app = createApprovalCenterServer({
      authClient: createMockAuthClient(authState),
      backendClient: backend.client,
    });

    const agentJwt = await signAgentJwt();
    const stageRes = await app.inject({
      method: "POST",
      url: "/api/v1/changes/stage",
      headers: { authorization: `Bearer ${agentJwt}` },
      payload: {
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-TIMEOUT-001",
          refund_mode: "partial",
          refund_amount: 40,
          reason_code: "QUALITY_ISSUE",
        },
      },
    });
    expect(stageRes.statusCode).toBe(201);
    const staged = stageRes.json();

    const approveJwt = await signHumanApproveJwt();
    const confirmRes = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${staged.change_id}/confirm`,
      headers: { authorization: `Bearer ${approveJwt}` },
      payload: { approval_token: staged.approval_token },
    });
    expect(confirmRes.statusCode).toBe(200);
    const confirmed = confirmRes.json();
    expect(confirmed.reconciled).toBe(true);
    expect(confirmed.plan.status).toBe("applied");
    expect(confirmed.readback.refunded_amount).toBe(40);
    expect(backend.getExecCount()).toBe(1);

    await app.close();
  });

  it("handles timeout -> uncertain -> manual_review + business object lock -> resolve-manual unlock", async () => {
    const authState = { pe: 3, killSwitches: [] as KillSwitchRule[] };
    const backend = createMockBackend({
      maxAmount: 80,
      timeout: true,
      appliedSilently: false,
    });
    const app = createApprovalCenterServer({
      authClient: createMockAuthClient(authState),
      backendClient: backend.client,
    });

    const agentJwt = await signAgentJwt();
    const stageRes = await app.inject({
      method: "POST",
      url: "/api/v1/changes/stage",
      headers: { authorization: `Bearer ${agentJwt}` },
      payload: {
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-TIMEOUT-001",
          refund_mode: "partial",
          refund_amount: 40,
          reason_code: "QUALITY_ISSUE",
        },
      },
    });
    const staged = stageRes.json();

    const approveJwt = await signHumanApproveJwt();
    const confirmRes = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${staged.change_id}/confirm`,
      headers: { authorization: `Bearer ${approveJwt}` },
      payload: { approval_token: staged.approval_token },
    });
    expect(confirmRes.statusCode).toBe(202);
    expect(confirmRes.json().plan.status).toBe("manual_review");
    expect(confirmRes.json().locked).toBe(true);

    // New stage on the same order MUST fail with 409 Conflict while locked
    const blockedStage = await app.inject({
      method: "POST",
      url: "/api/v1/changes/stage",
      headers: { authorization: `Bearer ${agentJwt}` },
      payload: {
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-TIMEOUT-001",
          refund_mode: "partial",
          refund_amount: 40,
          reason_code: "QUALITY_ISSUE",
        },
      },
    });
    expect(blockedStage.statusCode).toBe(409);
    expect(blockedStage.json().error).toBe("BUSINESS_OBJECT_LOCKED");

    // Resolve manual review -> unlocks order
    const resolveRes = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${staged.change_id}/resolve-manual`,
      payload: {
        resolution: "rejected",
        resolved_by: "fde_zhang",
        reason: "Verified not applied in mall DB",
      },
    });
    expect(resolveRes.statusCode).toBe(200);
    expect(resolveRes.json().plan.status).toBe("rejected");
    expect(resolveRes.json().unlocked).toBe(true);

    // Now staging on the same order is allowed again
    const retryStage = await app.inject({
      method: "POST",
      url: "/api/v1/changes/stage",
      headers: { authorization: `Bearer ${agentJwt}` },
      payload: {
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-TIMEOUT-001",
          refund_mode: "partial",
          refund_amount: 40,
          reason_code: "QUALITY_ISSUE",
        },
      },
    });
    expect(retryStage.statusCode).toBe(201);

    await app.close();
  });

  it("supports explicit rejection and blocks confirm when readonly kill-switch activates", async () => {
    const authState = { pe: 3, killSwitches: [] as KillSwitchRule[] };
    const backend = createMockBackend({ maxAmount: 100 });
    const app = createApprovalCenterServer({
      authClient: createMockAuthClient(authState),
      backendClient: backend.client,
    });

    const agentJwt = await signAgentJwt();
    const stage1 = await app.inject({
      method: "POST",
      url: "/api/v1/changes/stage",
      headers: { authorization: `Bearer ${agentJwt}` },
      payload: {
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-20261222-001",
          refund_mode: "full",
          reason_code: "NEGOTIATED_REFUND",
        },
      },
    });
    const c1 = stage1.json();

    const rejectRes = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${c1.change_id}/reject`,
      payload: { reason: "Customer cancelled request" },
    });
    expect(rejectRes.statusCode).toBe(200);
    expect(rejectRes.json().plan.status).toBe("rejected");

    // Stage second plan, then activate readonly kill-switch before confirm
    const stage2 = await app.inject({
      method: "POST",
      url: "/api/v1/changes/stage",
      headers: { authorization: `Bearer ${agentJwt}` },
      payload: {
        module_id: "mall.orders.refund",
        arguments: {
          order_no: "ORD-20261222-001",
          refund_mode: "full",
          reason_code: "NEGOTIATED_REFUND",
        },
      },
    });
    const c2 = stage2.json();

    authState.killSwitches = [
      {
        rule_id: "ks_ro",
        scope_type: "module",
        target_id: "mall.orders.refund",
        mode: "readonly",
        reason: "Emergency freeze",
        created_by: "ops_1",
        created_at: new Date().toISOString(),
      },
    ];

    const approveJwt = await signHumanApproveJwt();
    const confirmBlocked = await app.inject({
      method: "POST",
      url: `/api/v1/changes/${c2.change_id}/confirm`,
      headers: { authorization: `Bearer ${approveJwt}` },
      payload: { approval_token: c2.approval_token },
    });
    expect(confirmBlocked.statusCode).toBe(403);
    expect(confirmBlocked.json().error).toBe("KILL_SWITCH_READONLY");
    expect(confirmBlocked.json().plan.status).toBe("rejected");

    await app.close();
  });
});
