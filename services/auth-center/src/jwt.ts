import { randomUUID } from "node:crypto";
import {
  createLocalJWKSet,
  exportJWK,
  generateKeyPair,
  jwtVerify,
  SignJWT,
  type JWK,
  type JSONWebKeySet,
  type JWTHeaderParameters,
  type JWTPayload,
  type KeyLike,
} from "jose";
import { z } from "zod";
import {
  AgentJwtClaimsSchema,
  formatScope,
  MODULE_ID_REGEX,
  type AgentJwtClaims,
} from "@fde/protocol";

export const DEFAULT_ISSUER = "https://auth.company.internal";
export const MIN_AGENT_TTL_SECONDS = 300; // 5 minutes
export const MAX_AGENT_TTL_SECONDS = 600; // 10 minutes
export const DEFAULT_AGENT_TTL_SECONDS = 300;
export const DEFAULT_APPROVAL_TTL_SECONDS = 600;

export const ApprovalSessionClaimsSchema = z.object({
  token_use: z.literal("approval_session"),
  iss: z.string().url(),
  sub: z.string().min(1),
  aud: z.string().regex(/^[a-z0-9-]+$/),
  site: z.string().min(1),
  module_id: z.string().regex(MODULE_ID_REGEX),
  scope: z.string().regex(/^mod:[a-z0-9-]+\.[a-z0-9-]+\.[a-z0-9-]+:approve$/),
  pe: z.number().int().nonnegative(),
  exp: z.number().int().positive(),
  jti: z.string().min(1),
});
export type ApprovalSessionClaims = z.infer<typeof ApprovalSessionClaimsSchema>;

export interface SignAgentTokenInput {
  userId: string;
  clientId: string;
  aud: string;
  siteId: string;
  siteIds: string[];
  scopes: string[];
  pe: number;
  ttlSeconds?: number;
}

export interface SignedAgentTokenResult {
  access_token: string;
  expires_in: number;
  token_type: "Bearer";
  claims: AgentJwtClaims;
}

export interface SignApprovalSessionInput {
  userId: string;
  siteId: string;
  moduleId: string;
  pe: number;
  ttlSeconds?: number;
}

export interface SignedApprovalSessionResult {
  approval_token: string;
  expires_in: number;
  token_type: "Bearer";
  claims: ApprovalSessionClaims;
}

export interface VerifyJwtOptions {
  audience?: string;
  issuer?: string;
}

export interface VerifiedJwtResult {
  payload: JWTPayload;
  protectedHeader: JWTHeaderParameters;
}

export interface KeyManagerOptions {
  issuer?: string;
  kid?: string;
}

export interface KeyManager {
  readonly issuer: string;
  readonly kid: string;
  getJwks(): JSONWebKeySet;
  signAgentToken(input: SignAgentTokenInput): Promise<SignedAgentTokenResult>;
  signApprovalSessionToken(input: SignApprovalSessionInput): Promise<SignedApprovalSessionResult>;
  verifyJwt(token: string, options?: VerifyJwtOptions): Promise<VerifiedJwtResult>;
}

export async function createKeyManager(options: KeyManagerOptions = {}): Promise<KeyManager> {
  const issuer = options.issuer ?? DEFAULT_ISSUER;
  const kid = options.kid ?? `fde-auth-${randomUUID().slice(0, 8)}`;

  const { publicKey, privateKey }: { publicKey: KeyLike; privateKey: KeyLike } =
    await generateKeyPair("RS256", { extractable: true });

  const exportedPublic = await exportJWK(publicKey);
  const publicJwk: JWK = {
    ...exportedPublic,
    kid,
    use: "sig",
    alg: "RS256",
  };
  const jwks: JSONWebKeySet = { keys: [publicJwk] };
  const localJwks = createLocalJWKSet(jwks);

  return {
    issuer,
    kid,

    getJwks(): JSONWebKeySet {
      return {
        keys: jwks.keys.map((k) => ({ ...k })),
      };
    },

    async signAgentToken(input: SignAgentTokenInput): Promise<SignedAgentTokenResult> {
      const ttl = input.ttlSeconds ?? DEFAULT_AGENT_TTL_SECONDS;
      if (ttl < MIN_AGENT_TTL_SECONDS || ttl > MAX_AGENT_TTL_SECONDS) {
        throw new Error(
          `Agent token TTL must be between ${MIN_AGENT_TTL_SECONDS} and ${MAX_AGENT_TTL_SECONDS} seconds`,
        );
      }

      // Defensive guard: never allow approve scope in agent tokens
      const filteredScopes = input.scopes.filter((s) => !s.endsWith(":approve"));
      if (filteredScopes.length !== input.scopes.length) {
        throw new Error("Agent tokens must never include 'approve' scope");
      }

      const now = Math.floor(Date.now() / 1000);
      const exp = now + ttl;
      const rawClaims: AgentJwtClaims = {
        iss: issuer,
        sub: input.userId,
        aud: input.aud,
        act: { client_id: input.clientId },
        site: input.siteId,
        data_scope: { site_ids: [...input.siteIds] },
        scope: filteredScopes.join(" "),
        pe: input.pe,
        exp,
        jti: randomUUID(),
      };

      const claims = AgentJwtClaimsSchema.parse(rawClaims);

      const access_token = await new SignJWT({
        act: claims.act,
        site: claims.site,
        data_scope: claims.data_scope,
        scope: claims.scope,
        pe: claims.pe,
      })
        .setProtectedHeader({ alg: "RS256", typ: "JWT", kid })
        .setIssuer(claims.iss)
        .setSubject(claims.sub)
        .setAudience(claims.aud)
        .setJti(claims.jti)
        .setIssuedAt(now)
        .setExpirationTime(claims.exp)
        .sign(privateKey);

      return {
        access_token,
        expires_in: ttl,
        token_type: "Bearer",
        claims,
      };
    },

    async signApprovalSessionToken(
      input: SignApprovalSessionInput,
    ): Promise<SignedApprovalSessionResult> {
      const ttl = input.ttlSeconds ?? DEFAULT_APPROVAL_TTL_SECONDS;
      if (ttl <= 0 || ttl > MAX_AGENT_TTL_SECONDS) {
        throw new Error(
          `Approval session TTL must be between 1 and ${MAX_AGENT_TTL_SECONDS} seconds`,
        );
      }

      const aud = input.moduleId.split(".")[0] ?? "";
      const now = Math.floor(Date.now() / 1000);
      const exp = now + ttl;

      const claims = ApprovalSessionClaimsSchema.parse({
        token_use: "approval_session",
        iss: issuer,
        sub: input.userId,
        aud,
        site: input.siteId,
        module_id: input.moduleId,
        scope: formatScope(input.moduleId, "approve"),
        pe: input.pe,
        exp,
        jti: randomUUID(),
      });

      const approval_token = await new SignJWT({
        token_use: claims.token_use,
        site: claims.site,
        module_id: claims.module_id,
        scope: claims.scope,
        pe: claims.pe,
      })
        .setProtectedHeader({ alg: "RS256", typ: "JWT", kid })
        .setIssuer(claims.iss)
        .setSubject(claims.sub)
        .setAudience(claims.aud)
        .setJti(claims.jti)
        .setIssuedAt(now)
        .setExpirationTime(claims.exp)
        .sign(privateKey);

      return {
        approval_token,
        expires_in: ttl,
        token_type: "Bearer",
        claims,
      };
    },

    async verifyJwt(token: string, verifyOptions: VerifyJwtOptions = {}): Promise<VerifiedJwtResult> {
      const { payload, protectedHeader } = await jwtVerify(token, localJwks, {
        algorithms: ["RS256"],
        issuer: verifyOptions.issuer ?? issuer,
        ...(verifyOptions.audience ? { audience: verifyOptions.audience } : {}),
      });
      return { payload, protectedHeader };
    },
  };
}
