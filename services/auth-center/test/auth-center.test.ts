import { createLocalJWKSet, jwtVerify, type JSONWebKeySet } from "jose";
import { describe, expect, it } from "vitest";
import { AgentJwtClaimsSchema, type ModuleMeta } from "@fde/protocol";
import { createAuthCenterServer } from "../src/server.js";

const SAMPLE_MODULES: ModuleMeta[] = [
  {
    module_id: "mall.orders.detail",
    title: "订单详情查询",
    kind: "read",
    version: "1.0.0",
    status: "published",
    owner: { fde: "fde_zhang", business: "mall_li" },
    actions: ["read"],
    keywords: ["订单详情", "查订单", "order detail"],
    unauthorized_policy: "explain",
    data_scope_dimension: "site",
    pii_fields: ["buyer_phone"],
    idempotent: true,
    risk_level: "low",
    upstream: [],
    downstream: [],
    evidence_refs: ["fact_001"],
  },
  {
    module_id: "mall.orders.refund-options",
    title: "可退上限查询",
    kind: "read",
    version: "1.0.0",
    status: "published",
    owner: { fde: "fde_zhang", business: "mall_li" },
    actions: ["read"],
    keywords: ["可退金额", "退款上限", "refund options"],
    unauthorized_policy: "explain",
    data_scope_dimension: "site",
    pii_fields: [],
    idempotent: true,
    risk_level: "low",
    upstream: ["mall.orders.detail"],
    downstream: [],
    evidence_refs: ["fact_002"],
  },
  {
    module_id: "mall.orders.refund",
    title: "商家主动退款",
    kind: "mutation",
    version: "1.0.0",
    status: "published",
    owner: { fde: "fde_zhang", business: "mall_li" },
    actions: ["stage"],
    keywords: ["退款", "部分退款", "全额退款", "refund"],
    unauthorized_policy: "explain",
    data_scope_dimension: "site",
    pii_fields: ["buyer_phone"],
    idempotent: false,
    risk_level: "funds",
    upstream: ["mall.orders.detail", "mall.orders.refund-options"],
    downstream: ["mall.orders.after-sale-detail"],
    evidence_refs: ["fact_003"],
  },
  {
    module_id: "mall.orders.after-sale-detail",
    title: "售后单回读查询",
    kind: "read",
    version: "1.0.0",
    status: "published",
    owner: { fde: "fde_zhang", business: "mall_li" },
    actions: ["read"],
    keywords: ["售后单", "退款结果", "after-sale"],
    unauthorized_policy: "explain",
    data_scope_dimension: "site",
    pii_fields: [],
    idempotent: true,
    risk_level: "low",
    upstream: [],
    downstream: [],
    evidence_refs: ["fact_004"],
  },
  {
    module_id: "mall.admin.fde-permissions",
    title: "FDE 权限管理",
    kind: "mutation",
    version: "1.0.0",
    status: "published",
    owner: { fde: "fde_zhang", business: "platform_admin" },
    actions: ["stage"],
    keywords: ["权限管理", "授权配置", "fde-permissions"],
    unauthorized_policy: "hidden",
    data_scope_dimension: "site",
    pii_fields: [],
    idempotent: true,
    risk_level: "high",
    upstream: [],
    downstream: [],
    evidence_refs: ["fact_005"],
  },
];

describe("Auth Center", () => {
  it("exposes health and JWKS, mints RS256 agent JWT validated by AgentJwtClaimsSchema, and mints human approval session JWT", async () => {
    const app = await createAuthCenterServer();

    const healthRes = await app.inject({ method: "GET", url: "/health" });
    expect(healthRes.statusCode).toBe(200);
    expect(healthRes.json()).toEqual({ status: "ok", service: "auth-center" });

    const jwksRes = await app.inject({ method: "GET", url: "/.well-known/jwks.json" });
    expect(jwksRes.statusCode).toBe(200);
    const jwks = jwksRes.json() as JSONWebKeySet;
    expect(jwks.keys).toHaveLength(1);
    expect(jwks.keys[0]?.alg).toBe("RS256");
    expect(jwks.keys[0]?.use).toBe("sig");

    // Mint agent token for u_manager on site_001
    const exchangeRes = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "mall",
        siteId: "site_001",
      },
    });
    expect(exchangeRes.statusCode).toBe(200);
    const body = exchangeRes.json();
    expect(body.token_type).toBe("Bearer");
    expect(body.expires_in).toBeGreaterThanOrEqual(300);
    expect(body.expires_in).toBeLessThanOrEqual(600);

    // Verify JWT signature against published JWKS
    const jwkSet = createLocalJWKSet(jwks);
    const verified = await jwtVerify(body.access_token, jwkSet, {
      algorithms: ["RS256"],
      audience: "mall",
    });
    expect(verified.protectedHeader.alg).toBe("RS256");
    expect(verified.protectedHeader.kid).toBe(jwks.keys[0]?.kid);

    // Validate verified payload against @fde/protocol AgentJwtClaimsSchema
    const claims = AgentJwtClaimsSchema.parse(verified.payload);
    expect(claims.sub).toBe("u_manager");
    expect(claims.aud).toBe("mall");
    expect(claims.act.client_id).toBe("codex");
    expect(claims.site).toBe("site_001");
    expect(claims.data_scope.site_ids).toEqual(["site_001", "site_002"]);
    expect(claims.scope).toContain("mod:mall.orders.detail:read");
    expect(claims.scope).toContain("mod:mall.orders.refund:stage");
    expect(claims.scope).not.toContain(":approve");

    // Human approval session token succeeds for u_manager, denied for u_clerk
    const managerApprovalRes = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/approval-session",
      payload: {
        userId: "u_manager",
        siteId: "site_001",
        moduleId: "mall.orders.refund",
      },
    });
    expect(managerApprovalRes.statusCode).toBe(200);
    const approvalBody = managerApprovalRes.json();
    expect(approvalBody.claims.scope).toBe("mod:mall.orders.refund:approve");
    const verifiedApproval = await jwtVerify(approvalBody.approval_token, jwkSet, {
      algorithms: ["RS256"],
      audience: "mall",
    });
    expect(verifiedApproval.payload.scope).toBe("mod:mall.orders.refund:approve");

    const clerkApprovalRes = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/approval-session",
      payload: {
        userId: "u_clerk",
        siteId: "site_001",
        moduleId: "mall.orders.refund",
      },
    });
    expect(clerkApprovalRes.statusCode).toBe(403);

    await app.close();
  });

  it("rejects cross-site token exchange requests", async () => {
    const app = await createAuthCenterServer();

    // u_clerk is only authorized for site_001, not site_002
    const clerkCrossSite = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_clerk",
        clientId: "codex",
        aud: "mall",
        siteId: "site_002",
      },
    });
    expect(clerkCrossSite.statusCode).toBe(403);
    expect(clerkCrossSite.json().allowed_site_ids).toEqual(["site_001"]);

    // u_manager is authorized for site_001 & site_002, not site_003
    const managerCrossSite = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "mall",
        siteId: "site_003",
      },
    });
    expect(managerCrossSite.statusCode).toBe(403);
    expect(managerCrossSite.json().allowed_site_ids).toEqual(["site_001", "site_002"]);

    await app.close();
  });

  it("enforces cascading org-tree delegation bounds and ancestor grant revocation", async () => {
    const app = await createAuthCenterServer();

    // Reject grant exceeding parent delegation bound (site_003 not held by team_ops)
    const exceedSiteRes = await app.inject({
      method: "POST",
      url: "/api/v1/grants",
      payload: {
        org_node_id: "u_clerk",
        module_id: "mall.orders.detail",
        actions: ["read"],
        site_ids: ["site_003"],
      },
    });
    expect(exceedSiteRes.statusCode).toBe(403);
    expect(exceedSiteRes.json().error).toBe("delegation_bound_exceeded");

    // Allow grant within parent delegation bound
    const validGrantRes = await app.inject({
      method: "POST",
      url: "/api/v1/grants",
      payload: {
        org_node_id: "u_clerk",
        module_id: "mall.orders.refund-options",
        actions: ["read"],
        site_ids: ["site_001"],
      },
    });
    expect(validGrantRes.statusCode).toBe(201);

    // Revoke org_mall's grant for mall.orders.refund -> u_manager loses derived permission automatically
    const revokeAncestorRes = await app.inject({
      method: "DELETE",
      url: "/api/v1/grants/seed_org_mall_mall.orders.refund",
    });
    expect(revokeAncestorRes.statusCode).toBe(200);

    const managerTokenRes = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "mall",
        siteId: "site_001",
      },
    });
    expect(managerTokenRes.statusCode).toBe(200);
    const scopes: string = managerTokenRes.json().claims.scope;
    expect(scopes).not.toContain("mod:mall.orders.refund:stage");
    expect(scopes).toContain("mod:mall.orders.detail:read");

    // Approval session for refund is also denied now
    const approvalRes = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/approval-session",
      payload: {
        userId: "u_manager",
        siteId: "site_001",
        moduleId: "mall.orders.refund",
      },
    });
    expect(approvalRes.statusCode).toBe(403);

    await app.close();
  });

  it("increments policy epoch (pe) on user revocation and records an audit entry", async () => {
    const app = await createAuthCenterServer();

    const initialPeRes = await app.inject({
      method: "GET",
      url: "/api/v1/users/u_manager/policy-epoch",
    });
    expect(initialPeRes.statusCode).toBe(200);
    expect(initialPeRes.json()).toEqual({ userId: "u_manager", pe: 0 });

    const revokeRes = await app.inject({
      method: "POST",
      url: "/api/v1/users/u_manager/revoke",
      payload: {
        actorId: "sec_admin",
        reason: "compromised_session",
      },
    });
    expect(revokeRes.statusCode).toBe(200);
    expect(revokeRes.json()).toEqual({ userId: "u_manager", pe: 1 });

    const updatedPeRes = await app.inject({
      method: "GET",
      url: "/api/v1/users/u_manager/policy-epoch",
    });
    expect(updatedPeRes.json()).toEqual({ userId: "u_manager", pe: 1 });

    // New tokens carry updated pe = 1
    const tokenRes = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "mall",
        siteId: "site_001",
      },
    });
    expect(tokenRes.statusCode).toBe(200);
    expect(tokenRes.json().claims.pe).toBe(1);

    // Audit log records the revocation
    const auditRes = await app.inject({ method: "GET", url: "/api/v1/audit" });
    expect(auditRes.statusCode).toBe(200);
    const records = auditRes.json().records;
    expect(records.length).toBeGreaterThanOrEqual(1);
    const revokeAudit = records.find(
      (r: { target_id: string; detail: { action?: string } }) =>
        r.target_id === "u_manager" && r.detail.action === "user_revoked",
    );
    expect(revokeAudit).toBeDefined();
    expect(revokeAudit.event_type).toBe("grant_changed");
    expect(revokeAudit.actor_id).toBe("sec_admin");
    expect(revokeAudit.detail.policy_epoch).toBe(1);

    await app.close();
  });

  it("enforces kill-switches: readonly removes stage while keeping read, disabled removes both", async () => {
    const app = await createAuthCenterServer();

    // 1. readonly on mall.orders.refund removes stage, keeps read modules
    const readonlyRes = await app.inject({
      method: "POST",
      url: "/api/v1/kill-switches",
      payload: {
        rule_id: "ks_refund_ro",
        scope_type: "module",
        target_id: "mall.orders.refund",
        mode: "readonly",
        reason: "incident_mitigation",
      },
    });
    expect(readonlyRes.statusCode).toBe(201);

    const tokenAfterRo = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "mall",
        siteId: "site_001",
      },
    });
    expect(tokenAfterRo.statusCode).toBe(200);
    const roScope: string = tokenAfterRo.json().claims.scope;
    expect(roScope).not.toContain("mod:mall.orders.refund:stage");
    expect(roScope).toContain("mod:mall.orders.detail:read");
    expect(roScope).toContain("mod:mall.orders.refund-options:read");

    // 2. disabled on site_001 removes both read and stage on site_001
    const disabledRes = await app.inject({
      method: "POST",
      url: "/api/v1/kill-switches",
      payload: {
        rule_id: "ks_site_001_disabled",
        scope_type: "site",
        target_id: "site_001",
        mode: "disabled",
        reason: "store_audit_freeze",
      },
    });
    expect(disabledRes.statusCode).toBe(201);

    const tokenAfterDisabled = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "mall",
        siteId: "site_001",
      },
    });
    expect(tokenAfterDisabled.statusCode).toBe(403);
    expect(tokenAfterDisabled.json().error).toBe("kill_switch_active");

    // site_002 still works for read (only site_001 is disabled, refund is readonly)
    const site2Token = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "mall",
        siteId: "site_002",
      },
    });
    expect(site2Token.statusCode).toBe(200);
    expect(site2Token.json().claims.scope).toContain("mod:mall.orders.detail:read");

    // 3. Deleting kill-switches restores full permissions
    await app.inject({ method: "DELETE", url: "/api/v1/kill-switches/ks_refund_ro" });
    await app.inject({ method: "DELETE", url: "/api/v1/kill-switches/ks_site_001_disabled" });

    const restoredToken = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "mall",
        siteId: "site_001",
      },
    });
    expect(restoredToken.statusCode).toBe(200);
    expect(restoredToken.json().claims.scope).toContain("mod:mall.orders.refund:stage");

    await app.close();
  });

  it("applies explain vs hidden unauthorized_policy and resolves authorized upstreams in module discovery", async () => {
    const app = await createAuthCenterServer();

    // 1. u_clerk asking for refund -> explain policy reveals missing scope, not matched
    const clerkRefundRes = await app.inject({
      method: "POST",
      url: "/api/v1/discovery/modules",
      payload: {
        userId: "u_clerk",
        siteId: "site_001",
        query: "帮我给这个订单退款",
        modules: SAMPLE_MODULES,
      },
    });
    expect(clerkRefundRes.statusCode).toBe(200);
    const clerkRefundBody = clerkRefundRes.json();
    expect(clerkRefundBody.matched).toHaveLength(0);
    expect(clerkRefundBody.accessible_modules.map((m: { module: ModuleMeta }) => m.module.module_id)).toEqual([
      "mall.orders.detail",
    ]);
    expect(clerkRefundBody.denied).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          module_id: "mall.orders.refund",
          missing_scopes: ["mod:mall.orders.refund:stage"],
        }),
      ]),
    );

    // 2. u_clerk asking for mall.admin.fde-permissions -> hidden policy completely omits it
    const clerkHiddenRes = await app.inject({
      method: "POST",
      url: "/api/v1/discovery/modules",
      payload: {
        userId: "u_clerk",
        siteId: "site_001",
        query: "mall.admin.fde-permissions",
        modules: SAMPLE_MODULES,
      },
    });
    expect(clerkHiddenRes.statusCode).toBe(200);
    const clerkHiddenBody = clerkHiddenRes.json();
    expect(clerkHiddenBody.matched).toHaveLength(0);
    expect(clerkHiddenBody.denied).toHaveLength(0);
    expect(
      clerkHiddenBody.accessible_modules.some(
        (m: { module: ModuleMeta }) => m.module.module_id === "mall.admin.fde-permissions",
      ),
    ).toBe(false);

    // 3. u_manager asking for refund -> matched with automatically resolved authorized upstreams
    const managerRefundRes = await app.inject({
      method: "POST",
      url: "/api/v1/discovery/modules",
      payload: {
        userId: "u_manager",
        siteId: "site_001",
        query: "部分退款",
        modules: SAMPLE_MODULES,
      },
    });
    expect(managerRefundRes.statusCode).toBe(200);
    const managerRefundBody = managerRefundRes.json();
    expect(managerRefundBody.matched).toHaveLength(1);
    expect(managerRefundBody.matched[0].module.module_id).toBe("mall.orders.refund");
    expect(managerRefundBody.matched[0].granted_actions).toEqual(["stage"]);
    expect(
      managerRefundBody.matched[0].authorized_upstreams.map((m: ModuleMeta) => m.module_id),
    ).toEqual(["mall.orders.detail", "mall.orders.refund-options"]);

    await app.close();
  });
});
