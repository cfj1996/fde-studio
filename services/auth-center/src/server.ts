import { randomUUID } from "node:crypto";
import cors from "@fastify/cors";
import Fastify, { type FastifyInstance } from "fastify";
import { z } from "zod";
import {
  AuditRecordSchema,
  GrantSchema,
  KillSwitchRuleSchema,
  MODULE_ID_REGEX,
  ModuleMetaSchema,
  ScopeActionSchema,
  type AuditRecord,
} from "@fde/protocol";
import { discoverModules } from "./discovery.js";
import { createKeyManager, DEFAULT_ISSUER, type KeyManager } from "./jwt.js";
import {
  getEffectiveScopesForSite,
  hasEffectivePermission,
  validateDelegationBound,
} from "./org-tree.js";
import { InMemoryAuthStore, type AuthStore } from "./store.js";

export interface AuthCenterServerOptions {
  store?: AuthStore;
  keyManager?: KeyManager;
  issuer?: string;
  logger?: boolean;
}

const TokenExchangeBodySchema = z.object({
  userId: z.string().min(1),
  clientId: z.string().min(1),
  aud: z.string().regex(/^[a-z0-9-]+$/),
  siteId: z.string().min(1),
  ttlSeconds: z.number().int().min(300).max(600).optional(),
});

const ApprovalSessionBodySchema = z.object({
  userId: z.string().min(1),
  siteId: z.string().min(1),
  moduleId: z.string().regex(MODULE_ID_REGEX),
  ttlSeconds: z.number().int().min(1).max(600).optional(),
});

const RevokeUserBodySchema = z
  .object({
    actorId: z.string().min(1).default("platform_admin"),
    reason: z.string().min(1).default("manual_revocation"),
  })
  .optional();

const CreateGrantBodySchema = z.object({
  grant_id: z.string().min(1).optional(),
  org_node_id: z.string().min(1),
  module_id: z.string().regex(MODULE_ID_REGEX),
  actions: z.array(ScopeActionSchema).min(1),
  site_ids: z.array(z.string().min(1)).min(1),
  granted_by: z.string().min(1).default("platform_admin"),
  granted_at: z.string().min(1).optional(),
});

const CreateKillSwitchBodySchema = z.object({
  rule_id: z.string().min(1).optional(),
  scope_type: z.enum(["system", "module", "site"]),
  target_id: z.string().min(1),
  mode: z.enum(["readonly", "disabled"]),
  reason: z.string().min(1),
  created_by: z.string().min(1).default("platform_admin"),
  created_at: z.string().min(1).optional(),
});

const DiscoveryBodySchema = z.object({
  userId: z.string().min(1),
  siteId: z.string().min(1),
  query: z.string().optional(),
  modules: z.array(ModuleMetaSchema),
});

async function recordAudit(
  store: AuthStore,
  input: Omit<AuditRecord, "audit_id" | "timestamp">,
): Promise<AuditRecord> {
  const record = AuditRecordSchema.parse({
    ...input,
    audit_id: `aud_${randomUUID().slice(0, 12)}`,
    timestamp: new Date().toISOString(),
  });
  return store.appendAudit(record);
}

export async function createAuthCenterServer(
  options: AuthCenterServerOptions = {},
): Promise<FastifyInstance> {
  const store = options.store ?? new InMemoryAuthStore();
  const keyManager =
    options.keyManager ?? (await createKeyManager({ issuer: options.issuer ?? DEFAULT_ISSUER }));

  const app = Fastify({
    logger: options.logger ?? false,
  });

  await app.register(cors, { origin: true });

  app.get("/health", async () => {
    return { status: "ok", service: "auth-center" };
  });

  app.get("/.well-known/jwks.json", async () => {
    return keyManager.getJwks();
  });

  app.post("/api/v1/tokens/exchange", async (request, reply) => {
    const parsed = TokenExchangeBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.status(400).send({
        error: "invalid_request",
        details: parsed.error.flatten(),
      });
    }

    const { userId, clientId, aud, siteId, ttlSeconds } = parsed.data;
    const userNode = await store.getOrgNode(userId);
    if (!userNode || userNode.type !== "user") {
      return reply.status(404).send({
        error: "user_not_found",
        message: `User '${userId}' not found`,
      });
    }

    const { scopes, siteIds, blockedByKillSwitch } = await getEffectiveScopesForSite(
      store,
      userId,
      aud,
      siteId,
    );

    if (!siteIds.includes(siteId) || scopes.length === 0) {
      const hasKillSwitch = blockedByKillSwitch.length > 0;
      return reply.status(403).send({
        error: hasKillSwitch ? "kill_switch_active" : "site_or_scope_denied",
        message: hasKillSwitch
          ? `All requested scopes on site '${siteId}' for system '${aud}' are blocked by kill-switch`
          : `User '${userId}' has no effective scopes for system '${aud}' on site '${siteId}'`,
        allowed_site_ids: siteIds,
        ...(hasKillSwitch ? { kill_switches: blockedByKillSwitch } : {}),
      });
    }

    const pe = await store.getPolicyEpoch(userId);
    const result = await keyManager.signAgentToken({
      userId,
      clientId,
      aud,
      siteId,
      siteIds,
      scopes,
      pe,
      ttlSeconds,
    });

    return reply.status(200).send(result);
  });

  app.post("/api/v1/tokens/approval-session", async (request, reply) => {
    const parsed = ApprovalSessionBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.status(400).send({
        error: "invalid_request",
        details: parsed.error.flatten(),
      });
    }

    const { userId, siteId, moduleId, ttlSeconds } = parsed.data;
    const userNode = await store.getOrgNode(userId);
    if (!userNode || userNode.type !== "user") {
      return reply.status(404).send({
        error: "user_not_found",
        message: `User '${userId}' not found`,
      });
    }

    const canStage = await hasEffectivePermission(store, userId, moduleId, "stage", siteId, {
      applyKillSwitches: true,
    });
    if (!canStage) {
      return reply.status(403).send({
        error: "approval_permission_denied",
        message: `User '${userId}' lacks effective stage permission for '${moduleId}' on site '${siteId}'`,
      });
    }

    const pe = await store.getPolicyEpoch(userId);
    const result = await keyManager.signApprovalSessionToken({
      userId,
      siteId,
      moduleId,
      pe,
      ttlSeconds,
    });

    return reply.status(200).send(result);
  });

  app.get<{ Params: { userId: string } }>(
    "/api/v1/users/:userId/policy-epoch",
    async (request, reply) => {
      const { userId } = request.params;
      const pe = await store.getPolicyEpoch(userId);
      return reply.status(200).send({ userId, pe });
    },
  );

  app.post<{ Params: { userId: string } }>(
    "/api/v1/users/:userId/revoke",
    async (request, reply) => {
      const { userId } = request.params;
      const parsedBody = RevokeUserBodySchema.safeParse(request.body);
      if (!parsedBody.success) {
        return reply.status(400).send({
          error: "invalid_request",
          details: parsedBody.error.flatten(),
        });
      }

      const actorId = parsedBody.data?.actorId ?? "platform_admin";
      const reason = parsedBody.data?.reason ?? "manual_revocation";
      const pe = await store.incrementPolicyEpoch(userId);

      await recordAudit(store, {
        event_type: "grant_changed",
        actor_id: actorId,
        target_id: userId,
        detail: {
          action: "user_revoked",
          policy_epoch: pe,
          reason,
        },
      });

      return reply.status(200).send({ userId, pe });
    },
  );

  app.get<{ Querystring: { org_node_id?: string; module_id?: string } }>(
    "/api/v1/grants",
    async (request) => {
      const grants = await store.listGrants({
        org_node_id: request.query.org_node_id,
        module_id: request.query.module_id,
      });
      return { grants };
    },
  );

  app.post("/api/v1/grants", async (request, reply) => {
    const parsed = CreateGrantBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.status(400).send({
        error: "invalid_request",
        details: parsed.error.flatten(),
      });
    }

    const candidate = GrantSchema.parse({
      grant_id: parsed.data.grant_id ?? `grant_${randomUUID().slice(0, 12)}`,
      org_node_id: parsed.data.org_node_id,
      module_id: parsed.data.module_id,
      actions: parsed.data.actions,
      site_ids: parsed.data.site_ids,
      granted_by: parsed.data.granted_by,
      granted_at: parsed.data.granted_at ?? new Date().toISOString(),
    });

    const validation = await validateDelegationBound(store, candidate);
    if (!validation.allowed) {
      return reply.status(403).send({
        error: "delegation_bound_exceeded",
        message: validation.reason,
      });
    }

    const grant = await store.addGrant(candidate);
    await recordAudit(store, {
      event_type: "grant_changed",
      actor_id: grant.granted_by,
      target_id: grant.org_node_id,
      detail: {
        action: "grant_added",
        grant_id: grant.grant_id,
        module_id: grant.module_id,
        actions: grant.actions,
        site_ids: grant.site_ids,
      },
    });

    return reply.status(201).send({ grant });
  });

  app.delete<{ Params: { grantId: string } }>(
    "/api/v1/grants/:grantId",
    async (request, reply) => {
      const { grantId } = request.params;
      const deleted = await store.deleteGrant(grantId);
      if (!deleted) {
        return reply.status(404).send({
          error: "grant_not_found",
          message: `Grant '${grantId}' not found`,
        });
      }

      await recordAudit(store, {
        event_type: "grant_changed",
        actor_id: "platform_admin",
        target_id: deleted.org_node_id,
        detail: {
          action: "grant_deleted",
          grant_id: deleted.grant_id,
          module_id: deleted.module_id,
          actions: deleted.actions,
          site_ids: deleted.site_ids,
        },
      });

      return reply.status(200).send({ deleted });
    },
  );

  app.get("/api/v1/kill-switches", async () => {
    const kill_switches = await store.listKillSwitches();
    return { kill_switches };
  });

  app.post("/api/v1/kill-switches", async (request, reply) => {
    const parsed = CreateKillSwitchBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.status(400).send({
        error: "invalid_request",
        details: parsed.error.flatten(),
      });
    }

    const rule = KillSwitchRuleSchema.parse({
      rule_id: parsed.data.rule_id ?? `ks_${randomUUID().slice(0, 12)}`,
      scope_type: parsed.data.scope_type,
      target_id: parsed.data.target_id,
      mode: parsed.data.mode,
      reason: parsed.data.reason,
      created_by: parsed.data.created_by,
      created_at: parsed.data.created_at ?? new Date().toISOString(),
    });

    const saved = await store.addKillSwitch(rule);
    await recordAudit(store, {
      event_type: "kill_switch_changed",
      actor_id: saved.created_by,
      target_id: saved.target_id,
      detail: {
        action: "kill_switch_added",
        rule_id: saved.rule_id,
        scope_type: saved.scope_type,
        mode: saved.mode,
        reason: saved.reason,
      },
    });

    return reply.status(201).send({ rule: saved });
  });

  app.delete<{ Params: { ruleId: string } }>(
    "/api/v1/kill-switches/:ruleId",
    async (request, reply) => {
      const { ruleId } = request.params;
      const deleted = await store.deleteKillSwitch(ruleId);
      if (!deleted) {
        return reply.status(404).send({
          error: "kill_switch_not_found",
          message: `Kill-switch rule '${ruleId}' not found`,
        });
      }

      await recordAudit(store, {
        event_type: "kill_switch_changed",
        actor_id: "platform_admin",
        target_id: deleted.target_id,
        detail: {
          action: "kill_switch_deleted",
          rule_id: deleted.rule_id,
          scope_type: deleted.scope_type,
          mode: deleted.mode,
        },
      });

      return reply.status(200).send({ deleted });
    },
  );

  app.post("/api/v1/discovery/modules", async (request, reply) => {
    const parsed = DiscoveryBodySchema.safeParse(request.body);
    if (!parsed.success) {
      return reply.status(400).send({
        error: "invalid_request",
        details: parsed.error.flatten(),
      });
    }

    const result = await discoverModules(store, parsed.data);
    return reply.status(200).send(result);
  });

  app.get<{ Querystring: { limit?: string } }>("/api/v1/audit", async (request) => {
    const rawLimit = request.query.limit;
    const limit = rawLimit !== undefined ? Number.parseInt(rawLimit, 10) : undefined;
    const records = await store.listAudits(Number.isFinite(limit) ? limit : undefined);
    return { records };
  });

  return app;
}
