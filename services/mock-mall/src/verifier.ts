import {
  AgentJwtClaimsSchema,
  type AgentJwtClaims,
  type KillSwitchRule,
  type ScopeAction,
  parseScope,
} from "@fde/protocol";
import { createLocalJWKSet, jwtVerify, type JSONWebKeySet } from "jose";

export interface AuthVerifierProvider {
  getJwks(): Promise<JSONWebKeySet>;
  getUserPolicyEpoch(userId: string): Promise<number>;
  getKillSwitches(): Promise<KillSwitchRule[]>;
}

export interface VerifyBusinessRequestInput {
  token: string | undefined;
  expectedAud: string;
  requiredModule: string | undefined;
  requiredAction: ScopeAction;
  requestSiteId: string | undefined;
}

export type VerifyBusinessRequestResult =
  | {
      ok: true;
      claims: AgentJwtClaims;
    }
  | {
      ok: false;
      status: number;
      code: string;
      message: string;
    };

export function extractBearerToken(authorizationHeader: string | undefined): string | undefined {
  if (!authorizationHeader) return undefined;
  const match = /^Bearer\s+(.+)$/i.exec(authorizationHeader.trim());
  return match?.[1]?.trim() || undefined;
}

export function evaluateKillSwitches(
  rules: readonly KillSwitchRule[],
  params: {
    systemId: string;
    moduleId: string;
    siteId: string;
    action: ScopeAction;
  },
): { blocked: false } | { blocked: true; mode: "readonly" | "disabled"; rule: KillSwitchRule } {
  const matching = rules.filter(
    (r) =>
      (r.scope_type === "system" && r.target_id === params.systemId) ||
      (r.scope_type === "module" && r.target_id === params.moduleId) ||
      (r.scope_type === "site" && r.target_id === params.siteId),
  );

  const disabledRule = matching.find((r) => r.mode === "disabled");
  if (disabledRule) {
    return { blocked: true, mode: "disabled", rule: disabledRule };
  }

  if (params.action !== "read") {
    const readonlyRule = matching.find((r) => r.mode === "readonly");
    if (readonlyRule) {
      return { blocked: true, mode: "readonly", rule: readonlyRule };
    }
  }

  return { blocked: false };
}

/**
 * 6-step standard auth protocol verifier (RFC §5.3):
 * 0. Default-deny: endpoint must bind module_id, token & site_id must be present
 * 1. Signature & expiration verification via JWKS + strict claims schema
 * 2. aud === expectedAud
 * 3. scope contains mod:<requiredModule>:<requiredAction>
 * 4. site === requestSiteId && data_scope.site_ids.includes(requestSiteId)
 * 5. pe >= live user policy epoch (revocation check)
 * 6. kill-switch check (disabled blocks all; readonly blocks stage/write)
 */
export async function verifyBusinessRequest(
  input: VerifyBusinessRequestInput,
  provider: AuthVerifierProvider,
): Promise<VerifyBusinessRequestResult> {
  // Step 0: Default-deny
  if (!input.requiredModule) {
    return {
      ok: false,
      status: 403,
      code: "UNBOUND_ENDPOINT",
      message: "Default-deny: endpoint is not bound to a module_id",
    };
  }
  if (!input.token) {
    return {
      ok: false,
      status: 401,
      code: "MISSING_TOKEN",
      message: "Missing platform authorization token",
    };
  }
  if (!input.requestSiteId) {
    return {
      ok: false,
      status: 403,
      code: "MISSING_SITE_ID",
      message: "Missing required site_id parameter",
    };
  }

  // Step 1: Signature verification via JWKS + claims validation
  let rawPayload: unknown;
  try {
    const jwks = await provider.getJwks();
    const keySet = createLocalJWKSet(jwks);
    const verified = await jwtVerify(input.token, keySet);
    rawPayload = verified.payload;
  } catch (err) {
    return {
      ok: false,
      status: 401,
      code: "INVALID_TOKEN",
      message: err instanceof Error ? `Token verification failed: ${err.message}` : "Token verification failed",
    };
  }

  const parsedClaims = AgentJwtClaimsSchema.safeParse(rawPayload);
  if (!parsedClaims.success) {
    return {
      ok: false,
      status: 403,
      code: "INVALID_CLAIMS",
      message: parsedClaims.error.issues.map((i) => i.message).join("; "),
    };
  }
  const claims = parsedClaims.data;

  // Step 2: aud === expectedAud
  if (claims.aud !== input.expectedAud) {
    return {
      ok: false,
      status: 403,
      code: "INVALID_AUDIENCE",
      message: `Token audience '${claims.aud}' does not match expected system '${input.expectedAud}'`,
    };
  }

  // Step 3: scope contains requiredModule & requiredAction
  let scopes;
  try {
    scopes = parseScope(claims.scope);
  } catch {
    return {
      ok: false,
      status: 403,
      code: "INVALID_SCOPE",
      message: "Malformed scope claim",
    };
  }

  const hasRequiredScope = scopes.some(
    (s) => s.moduleId === input.requiredModule && s.action === input.requiredAction,
  );
  if (!hasRequiredScope) {
    return {
      ok: false,
      status: 403,
      code: "INSUFFICIENT_SCOPE",
      message: `Missing required scope mod:${input.requiredModule}:${input.requiredAction}`,
    };
  }

  // Step 4: site === requestSiteId && data_scope.site_ids.includes(requestSiteId)
  if (
    claims.site !== input.requestSiteId ||
    !claims.data_scope.site_ids.includes(input.requestSiteId)
  ) {
    return {
      ok: false,
      status: 403,
      code: "SITE_SCOPE_VIOLATION",
      message: `Cross-site access denied: requested site '${input.requestSiteId}' does not match active site '${claims.site}' or data_scope`,
    };
  }

  // Step 5: pe freshness (revocation)
  let currentPe: number;
  try {
    currentPe = await provider.getUserPolicyEpoch(claims.sub);
  } catch (err) {
    return {
      ok: false,
      status: 503,
      code: "AUTH_PROVIDER_UNAVAILABLE",
      message: err instanceof Error ? err.message : "Failed to query policy epoch",
    };
  }
  if (claims.pe < currentPe) {
    return {
      ok: false,
      status: 403,
      code: "POLICY_EPOCH_REVOKED",
      message: `Token policy epoch (${claims.pe}) has been revoked (current: ${currentPe})`,
    };
  }

  // Step 6: kill-switch
  let killSwitches: KillSwitchRule[];
  try {
    killSwitches = await provider.getKillSwitches();
  } catch (err) {
    return {
      ok: false,
      status: 503,
      code: "AUTH_PROVIDER_UNAVAILABLE",
      message: err instanceof Error ? err.message : "Failed to query kill switches",
    };
  }
  const ksResult = evaluateKillSwitches(killSwitches, {
    systemId: input.expectedAud,
    moduleId: input.requiredModule,
    siteId: input.requestSiteId,
    action: input.requiredAction,
  });
  if (ksResult.blocked) {
    return {
      ok: false,
      status: 403,
      code: ksResult.mode === "disabled" ? "KILL_SWITCH_DISABLED" : "KILL_SWITCH_READONLY",
      message: `Blocked by ${ksResult.mode} kill-switch on ${ksResult.rule.scope_type}:${ksResult.rule.target_id} (${ksResult.rule.reason})`,
    };
  }

  return { ok: true, claims };
}

export function createHttpAuthVerifierProvider(
  authCenterUrl: string,
  fetchImpl: typeof fetch = fetch,
): AuthVerifierProvider {
  const baseUrl = authCenterUrl.replace(/\/+$/, "");

  return {
    async getJwks(): Promise<JSONWebKeySet> {
      const res = await fetchImpl(`${baseUrl}/.well-known/jwks.json`);
      if (!res.ok) {
        throw new Error(`Failed to fetch JWKS: HTTP ${res.status}`);
      }
      return (await res.json()) as JSONWebKeySet;
    },

    async getUserPolicyEpoch(userId: string): Promise<number> {
      const res = await fetchImpl(
        `${baseUrl}/api/v1/users/${encodeURIComponent(userId)}/policy-epoch`,
      );
      if (!res.ok) {
        throw new Error(`Failed to fetch policy epoch for ${userId}: HTTP ${res.status}`);
      }
      const data = (await res.json()) as Record<string, unknown>;
      const pe = data.pe ?? data.policy_epoch;
      if (typeof pe !== "number") {
        throw new Error(`Invalid policy epoch response for ${userId}`);
      }
      return pe;
    },

    async getKillSwitches(): Promise<KillSwitchRule[]> {
      const res = await fetchImpl(`${baseUrl}/api/v1/kill-switches`);
      if (!res.ok) {
        throw new Error(`Failed to fetch kill switches: HTTP ${res.status}`);
      }
      const data = (await res.json()) as unknown;
      if (Array.isArray(data)) {
        return data as KillSwitchRule[];
      }
      if (data && typeof data === "object") {
        const obj = data as Record<string, unknown>;
        if (Array.isArray(obj.rules)) return obj.rules as KillSwitchRule[];
        if (Array.isArray(obj.kill_switches)) return obj.kill_switches as KillSwitchRule[];
        if (Array.isArray(obj.items)) return obj.items as KillSwitchRule[];
      }
      return [];
    },
  };
}
