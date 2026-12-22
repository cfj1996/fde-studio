import { createLocalJWKSet, jwtVerify, type JSONWebKeySet } from "jose";
import { describe, expect, it } from "vitest";
import { AgentJwtClaimsSchema, parseScope, type ScopeAction } from "@fde/protocol";
import { createAuthCenterServer } from "../src/server.js";
import { InMemoryAuthStore } from "../src/store.js";

const WMS_MODULES: ReadonlyArray<{ module_id: string; actions: ScopeAction[] }> = [
  { module_id: "wms.inventory.stock-detail", actions: ["read"] },
  { module_id: "wms.inventory.adjust", actions: ["stage"] },
  { module_id: "wms.inventory.adjust-log", actions: ["read"] },
];

async function seedWmsGrantsForUser(store: InMemoryAuthStore, siteIds: string[]): Promise<void> {
  const lineageNodes = ["org_company", "org_bu_retail", "org_mall", "team_ops", "u_manager"];
  for (const orgNodeId of lineageNodes) {
    for (const mod of WMS_MODULES) {
      await store.addGrant({
        grant_id: `seed_${orgNodeId}_${mod.module_id}`,
        org_node_id: orgNodeId,
        module_id: mod.module_id,
        actions: [...mod.actions],
        site_ids: [...siteIds],
        granted_by: "wms_seed",
        granted_at: "2026-12-22T00:00:00.000Z",
      });
    }
  }
}

describe("Auth Center multi-system isolation (mall + wms)", () => {
  it("mints audience-isolated JWTs so aud=wms only carries mod:wms.* and aud=mall only carries mod:mall.*", async () => {
    const store = new InMemoryAuthStore();
    // Grant u_manager wms permissions on both shared site_001 and dedicated warehouse wh_001
    await seedWmsGrantsForUser(store, ["site_001", "wh_001"]);

    const app = await createAuthCenterServer({ store });
    const jwksRes = await app.inject({ method: "GET", url: "/.well-known/jwks.json" });
    expect(jwksRes.statusCode).toBe(200);
    const jwkSet = createLocalJWKSet(jwksRes.json() as JSONWebKeySet);

    // 1. Mint aud="wms" JWT for u_manager
    const wmsTokenRes = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "wms",
        siteId: "wh_001",
      },
    });
    expect(wmsTokenRes.statusCode).toBe(200);
    const wmsVerified = await jwtVerify(wmsTokenRes.json().access_token, jwkSet, {
      algorithms: ["RS256"],
      audience: "wms",
    });
    const wmsClaims = AgentJwtClaimsSchema.parse(wmsVerified.payload);
    const wmsScopes = parseScope(wmsClaims.scope);

    expect(wmsClaims.aud).toBe("wms");
    expect(wmsScopes.length).toBe(3);
    expect(wmsScopes.every((s) => s.moduleId.startsWith("wms."))).toBe(true);
    expect(wmsScopes.some((s) => s.moduleId.startsWith("mall."))).toBe(false);
    expect(wmsClaims.scope).toContain("mod:wms.inventory.stock-detail:read");
    expect(wmsClaims.scope).toContain("mod:wms.inventory.adjust:stage");
    expect(wmsClaims.scope).toContain("mod:wms.inventory.adjust-log:read");

    // 2. Mint aud="mall" JWT for the same u_manager (even on shared site_001)
    const mallTokenRes = await app.inject({
      method: "POST",
      url: "/api/v1/tokens/exchange",
      payload: {
        userId: "u_manager",
        clientId: "codex",
        aud: "mall",
        siteId: "site_001",
      },
    });
    expect(mallTokenRes.statusCode).toBe(200);
    const mallVerified = await jwtVerify(mallTokenRes.json().access_token, jwkSet, {
      algorithms: ["RS256"],
      audience: "mall",
    });
    const mallClaims = AgentJwtClaimsSchema.parse(mallVerified.payload);
    const mallScopes = parseScope(mallClaims.scope);

    expect(mallClaims.aud).toBe("mall");
    expect(mallScopes.length).toBeGreaterThan(0);
    expect(mallScopes.every((s) => s.moduleId.startsWith("mall."))).toBe(true);
    expect(mallScopes.some((s) => s.moduleId.startsWith("wms."))).toBe(false);
    expect(mallClaims.scope).toContain("mod:mall.orders.detail:read");
    expect(mallClaims.scope).toContain("mod:mall.orders.refund:stage");

    await app.close();
  });

  it("rejects cross-system wms scopes under aud=mall via AgentJwtClaimsSchema", () => {
    const baseClaims = {
      iss: "https://auth.company.internal",
      sub: "u_manager",
      aud: "mall",
      act: { client_id: "codex" },
      site: "site_001",
      data_scope: { site_ids: ["site_001"] },
      pe: 0,
      exp: Math.floor(Date.now() / 1000) + 300,
      jti: "jti_cross_system_test",
    };

    const onlyWmsScope = AgentJwtClaimsSchema.safeParse({
      ...baseClaims,
      scope: "mod:wms.inventory.stock-detail:read",
    });
    expect(onlyWmsScope.success).toBe(false);

    const mixedMallAndWmsScope = AgentJwtClaimsSchema.safeParse({
      ...baseClaims,
      scope: "mod:mall.orders.detail:read mod:wms.inventory.adjust:stage",
    });
    expect(mixedMallAndWmsScope.success).toBe(false);
  });
});
