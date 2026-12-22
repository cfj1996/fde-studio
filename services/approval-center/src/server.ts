import { createHash, randomBytes, randomUUID } from "node:crypto";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import cors from "@fastify/cors";
import { loadPack } from "@fde/pack-tools";
import {
  AgentJwtClaimsSchema,
  AuditRecordSchema,
  ChangePlanSchema,
  ModuleMetaSchema,
  UiSpecSchema,
  canTransition,
  computeContractDigest,
  parseScope,
  type AuditRecord,
  type ChangePlan,
  type ChangePlanStatus,
  type KillSwitchRule,
  type ModuleMeta,
  type UiSpec,
} from "@fde/protocol";
import Fastify, { type FastifyInstance } from "fastify";
import { createLocalJWKSet, jwtVerify } from "jose";
import { z } from "zod";
import {
  type AuthClient,
  type BackendClient,
  DEFAULT_APPROVAL_EXECUTION_SECRET,
  createHttpAuthClient,
  createHttpBackendClient,
} from "./clients.js";

const DEFAULT_PACK_DIR = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../../../packs/mall-agent-pack",
);

export interface LoadedModuleInfo {
  meta: ModuleMeta;
  contractDigest: string;
  uiSpec: UiSpec | null;
}

export interface ApprovalCenterServerOptions {
  authCenterUrl?: string;
  mallApiUrl?: string;
  authClient?: AuthClient;
  backendClient?: BackendClient;
  approvalExecutionSecret?: string;
  packDir?: string;
  approvalUiBaseUrl?: string;
  planTtlMs?: number;
  logger?: boolean;
}

interface StoredChange {
  plan: ChangePlan;
  approvalToken: string;
  tokenConsumed: boolean;
  dispatched: boolean;
}

const ApprovalSessionJwtClaimsSchema = z.object({
  iss: z.string().min(1).optional(),
  sub: z.string().min(1),
  aud: z.string().min(1),
  act: z
    .object({
      client_id: z.string().min(1),
    })
    .optional(),
  site: z.string().min(1),
  data_scope: z
    .object({
      site_ids: z.array(z.string().min(1)).min(1),
    })
    .optional(),
  scope: z.string().min(1),
  pe: z.number().int().nonnegative(),
  exp: z.number().int().positive(),
  jti: z.string().min(1).optional(),
});

const StageBodySchema = z.object({
  module_id: z.string().min(1),
  site_id: z.string().min(1).optional(),
  arguments: z.record(z.unknown()),
});

const ConfirmBodySchema = z.object({
  approval_token: z.string().min(1),
});

const RejectBodySchema = z.object({
  approval_token: z.string().min(1).optional(),
  reason: z.string().min(1).optional(),
  decided_by: z.string().min(1).optional(),
});

const ResolveManualBodySchema = z.object({
  resolution: z.enum(["applied", "rejected"]),
  resolved_by: z.string().min(1).optional(),
  reason: z.string().min(1).optional(),
  readback: z.record(z.unknown()).optional(),
});

function extractBearerToken(authorizationHeader: string | undefined): string | undefined {
  if (!authorizationHeader) return undefined;
  const match = /^Bearer\s+(.+)$/i.exec(authorizationHeader.trim());
  return match?.[1]?.trim() || undefined;
}

function sortKeysDeep(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map(sortKeysDeep);
  }
  if (value !== null && typeof value === "object") {
    const record = value as Record<string, unknown>;
    const sorted: Record<string, unknown> = {};
    for (const key of Object.keys(record).sort()) {
      sorted[key] = sortKeysDeep(record[key]);
    }
    return sorted;
  }
  return value;
}

function computeSnapshotHash(upstreamContext: Record<string, unknown>): string {
  const canonical = JSON.stringify(sortKeysDeep(upstreamContext));
  const hash = createHash("sha256").update(canonical, "utf8").digest("hex").slice(0, 16);
  return `sha256:${hash}`;
}

function isWriteBlockedByKillSwitch(
  rules: readonly KillSwitchRule[],
  params: { systemId: string; moduleId: string; siteId: string },
): { blocked: false } | { blocked: true; rule: KillSwitchRule } {
  const matching = rules.filter(
    (r) =>
      (r.scope_type === "system" && r.target_id === params.systemId) ||
      (r.scope_type === "module" && r.target_id === params.moduleId) ||
      (r.scope_type === "site" && r.target_id === params.siteId),
  );
  const blocker = matching.find((r) => r.mode === "disabled" || r.mode === "readonly");
  if (blocker) {
    return { blocked: true, rule: blocker };
  }
  return { blocked: false };
}

function loadPackModules(packDir: string): Map<string, LoadedModuleInfo> {
  const loaded = loadPack(packDir);
  const map = new Map<string, LoadedModuleInfo>();
  for (const mod of loaded.modules) {
    const meta = ModuleMetaSchema.parse(mod.rawMeta);
    const contractDigest = mod.contractYaml
      ? computeContractDigest(mod.contractYaml)
      : "sha256:0000000000000000";
    const uiSpec = mod.rawUiSpec ? UiSpecSchema.parse(mod.rawUiSpec) : null;
    map.set(meta.module_id, { meta, contractDigest, uiSpec });
  }
  return map;
}

interface RefundValidationResult {
  complete: boolean;
  error?: { status: number; code: string; message: string };
  normalizedArgs: Record<string, unknown>;
}

function validateRefundArguments(
  rawArgs: Record<string, unknown>,
  refundOptions: Record<string, unknown>,
): RefundValidationResult {
  const maxAmount = refundOptions.max_amount;
  if (maxAmount === null || maxAmount === undefined) {
    return {
      complete: false,
      error: {
        status: 422,
        code: "NULL_CAP_UNVERIFIED",
        message: "Upstream max_amount is null (unverified); refund is blocked",
      },
      normalizedArgs: rawArgs,
    };
  }
  if (typeof maxAmount !== "number" || Number.isNaN(maxAmount)) {
    return {
      complete: false,
      error: {
        status: 422,
        code: "INVALID_UPSTREAM_CAP",
        message: "Upstream max_amount is not a valid number",
      },
      normalizedArgs: rawArgs,
    };
  }

  const normalizedArgs: Record<string, unknown> = { ...rawArgs };
  const refundMode = normalizedArgs.refund_mode;
  const reasonCode = normalizedArgs.reason_code;

  if (
    refundMode === undefined ||
    refundMode === null ||
    refundMode === "" ||
    reasonCode === undefined ||
    reasonCode === null ||
    reasonCode === ""
  ) {
    return { complete: false, normalizedArgs };
  }

  if (refundMode !== "full" && refundMode !== "partial") {
    return {
      complete: false,
      error: {
        status: 422,
        code: "INVALID_REFUND_MODE",
        message: "refund_mode must be 'full' or 'partial'",
      },
      normalizedArgs,
    };
  }

  if (typeof reasonCode !== "string" || reasonCode.trim().length === 0) {
    return {
      complete: false,
      error: {
        status: 422,
        code: "INVALID_REASON_CODE",
        message: "reason_code must be a non-empty string",
      },
      normalizedArgs,
    };
  }

  const reasons = refundOptions.reasons;
  if (Array.isArray(reasons) && reasons.length > 0) {
    const validValues = new Set(
      reasons
        .filter((r): r is { value: unknown } => typeof r === "object" && r !== null && "value" in r)
        .map((r) => String(r.value)),
    );
    if (validValues.size > 0 && !validValues.has(reasonCode)) {
      return {
        complete: false,
        error: {
          status: 422,
          code: "INVALID_REASON_CODE",
          message: `reason_code '${reasonCode}' is not in upstream allowed reasons`,
        },
        normalizedArgs,
      };
    }
  }

  if (refundMode === "full") {
    normalizedArgs.refund_amount = maxAmount;
    return { complete: true, normalizedArgs };
  }

  // refundMode === "partial"
  const refundAmount = normalizedArgs.refund_amount;
  if (refundAmount === undefined || refundAmount === null || refundAmount === "") {
    return { complete: false, normalizedArgs };
  }

  if (typeof refundAmount !== "number" || Number.isNaN(refundAmount)) {
    return {
      complete: false,
      error: {
        status: 422,
        code: "INVALID_REFUND_AMOUNT",
        message: "refund_amount must be a number",
      },
      normalizedArgs,
    };
  }

  if (refundAmount < 0.01 || refundAmount > maxAmount) {
    return {
      complete: false,
      error: {
        status: 422,
        code: "INVALID_REFUND_AMOUNT",
        message: `refund_amount (${refundAmount}) must be between 0.01 and ${maxAmount}`,
      },
      normalizedArgs,
    };
  }

  return { complete: true, normalizedArgs };
}

export function createApprovalCenterServer(
  options: ApprovalCenterServerOptions = {},
): FastifyInstance {
  const app = Fastify({ logger: options.logger ?? false });
  app.register(cors, { origin: true });

  const authClient =
    options.authClient ??
    createHttpAuthClient(
      options.authCenterUrl ?? process.env.AUTH_CENTER_URL ?? "http://127.0.0.1:4001",
    );
  const backendClient =
    options.backendClient ??
    createHttpBackendClient(
      options.mallApiUrl ?? process.env.MALL_API_URL ?? "http://127.0.0.1:4002",
      {
        approvalExecutionSecret:
          options.approvalExecutionSecret ??
          process.env.APPROVAL_EXECUTION_SECRET ??
          DEFAULT_APPROVAL_EXECUTION_SECRET,
      },
    );

  const packDir = options.packDir ?? process.env.PACK_DIR ?? DEFAULT_PACK_DIR;
  const loadedModules = loadPackModules(packDir);
  const approvalUiBaseUrl = (
    options.approvalUiBaseUrl ??
    process.env.APPROVAL_UI_BASE_URL ??
    "http://localhost:5173"
  ).replace(/\/+$/, "");
  const planTtlMs = options.planTtlMs ?? 10 * 60 * 1000;

  const changes = new Map<string, StoredChange>();
  const lockedObjects = new Map<string, string>(); // business_object_key -> change_id
  const auditRecords: AuditRecord[] = [];

  function appendAudit(record: Omit<AuditRecord, "audit_id" | "timestamp">): AuditRecord {
    const full = AuditRecordSchema.parse({
      audit_id: `aud_${randomUUID().slice(0, 12)}`,
      timestamp: new Date().toISOString(),
      ...record,
    });
    auditRecords.push(full);
    return full;
  }

  function transitionStatus(plan: ChangePlan, to: ChangePlanStatus): void {
    if (!canTransition(plan.status, to)) {
      throw new Error(`Illegal ChangePlan transition: ${plan.status} -> ${to}`);
    }
    plan.status = to;
  }

  function checkAndExpire(stored: StoredChange): boolean {
    if (
      (stored.plan.status === "awaiting_input" || stored.plan.status === "awaiting_approval") &&
      Date.now() > Date.parse(stored.plan.expires_at)
    ) {
      transitionStatus(stored.plan, "expired");
      return true;
    }
    return false;
  }

  app.get("/health", async () => {
    return { status: "ok", service: "approval-center" };
  });

  app.post("/api/v1/changes/stage", async (request, reply) => {
    const parsedBody = StageBodySchema.safeParse(request.body);
    if (!parsedBody.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST_BODY",
        message: parsedBody.error.issues.map((i) => `${i.path.join(".")}: ${i.message}`).join("; "),
      });
    }
    const { module_id: moduleId, site_id: requestedSiteId, arguments: rawArgs } = parsedBody.data;

    const modInfo = loadedModules.get(moduleId);
    if (!modInfo) {
      return reply.code(404).send({
        error: "MODULE_NOT_FOUND",
        message: `Module '${moduleId}' not found in loaded pack`,
      });
    }

    const token = extractBearerToken(request.headers.authorization);
    if (!token) {
      return reply.code(401).send({
        error: "MISSING_TOKEN",
        message: "Missing agent Bearer token",
      });
    }

    let rawPayload: unknown;
    try {
      const jwks = await authClient.getJwks();
      const keySet = createLocalJWKSet(jwks);
      const verified = await jwtVerify(token, keySet);
      rawPayload = verified.payload;
    } catch (err) {
      return reply.code(401).send({
        error: "INVALID_TOKEN",
        message: err instanceof Error ? err.message : "Token verification failed",
      });
    }

    const parsedClaims = AgentJwtClaimsSchema.safeParse(rawPayload);
    if (!parsedClaims.success) {
      return reply.code(403).send({
        error: "INVALID_CLAIMS",
        message: parsedClaims.error.issues.map((i) => i.message).join("; "),
      });
    }
    const claims = parsedClaims.data;

    const systemId = moduleId.split(".")[0];
    if (claims.aud !== systemId) {
      return reply.code(403).send({
        error: "INVALID_AUDIENCE",
        message: `Token aud '${claims.aud}' does not match module system '${systemId}'`,
      });
    }

    const scopes = parseScope(claims.scope);
    const hasStageScope = scopes.some((s) => s.moduleId === moduleId && s.action === "stage");
    if (!hasStageScope) {
      return reply.code(403).send({
        error: "INSUFFICIENT_SCOPE",
        message: `Missing required scope mod:${moduleId}:stage`,
      });
    }

    const siteId = requestedSiteId ?? claims.site;
    if (claims.site !== siteId || !claims.data_scope.site_ids.includes(siteId)) {
      return reply.code(403).send({
        error: "SITE_SCOPE_VIOLATION",
        message: `Cross-site stage denied for site '${siteId}'`,
      });
    }

    const currentPe = await authClient.getUserPolicyEpoch(claims.sub);
    if (claims.pe < currentPe) {
      return reply.code(403).send({
        error: "POLICY_EPOCH_REVOKED",
        message: `Token pe (${claims.pe}) has been revoked (current: ${currentPe})`,
      });
    }

    const killSwitches = await authClient.getKillSwitches();
    const ks = isWriteBlockedByKillSwitch(killSwitches, { systemId, moduleId, siteId });
    if (ks.blocked) {
      return reply.code(403).send({
        error: ks.rule.mode === "disabled" ? "KILL_SWITCH_DISABLED" : "KILL_SWITCH_READONLY",
        message: `Staging blocked by ${ks.rule.mode} kill-switch on ${ks.rule.scope_type}:${ks.rule.target_id}`,
      });
    }

    const orderNo = typeof rawArgs.order_no === "string" ? rawArgs.order_no.trim() : "";
    if (!orderNo) {
      return reply.code(400).send({
        error: "MISSING_BUSINESS_OBJECT_KEY",
        message: "arguments.order_no is required",
      });
    }

    // Check business object lock (e.g. pending manual_review)
    const lockingChangeId = lockedObjects.get(orderNo);
    if (lockingChangeId) {
      return reply.code(409).send({
        error: "BUSINESS_OBJECT_LOCKED",
        message: `Order '${orderNo}' is locked pending manual review of change '${lockingChangeId}'`,
        business_object_key: orderNo,
        locking_change_id: lockingChangeId,
      });
    }

    // Fetch authoritative upstream context
    let orderDetail: Record<string, unknown>;
    let refundOptions: Record<string, unknown>;
    try {
      orderDetail = await backendClient.getOrderDetail({
        order_no: orderNo,
        site_id: siteId,
        authHeader: request.headers.authorization,
      });
      const suborderId =
        typeof rawArgs.suborder_id === "string" && rawArgs.suborder_id.trim()
          ? rawArgs.suborder_id.trim()
          : String(orderDetail.suborder_id ?? "");
      refundOptions = await backendClient.getRefundOptions({
        order_no: orderNo,
        suborder_id: suborderId,
        site_id: siteId,
        authHeader: request.headers.authorization,
      });
    } catch (err) {
      return reply.code(502).send({
        error: "UPSTREAM_READ_FAILED",
        message: err instanceof Error ? err.message : "Failed to read upstream context",
      });
    }

    // Block immediately if max_amount is null (unverified)
    if (refundOptions.max_amount === null || refundOptions.max_amount === undefined) {
      return reply.code(422).send({
        error: "NULL_CAP_UNVERIFIED",
        message: "Upstream max_amount is null (unverified); cannot stage refund",
      });
    }

    const argsWithSuborder: Record<string, unknown> = {
      ...rawArgs,
      order_no: orderNo,
      suborder_id:
        typeof rawArgs.suborder_id === "string" && rawArgs.suborder_id.trim()
          ? rawArgs.suborder_id.trim()
          : orderDetail.suborder_id,
    };

    const validation = validateRefundArguments(argsWithSuborder, refundOptions);
    if (validation.error) {
      return reply.code(validation.error.status).send({
        error: validation.error.code,
        message: validation.error.message,
      });
    }

    const upstreamContext: Record<string, unknown> = {
      order_detail: orderDetail,
      refund_options: refundOptions,
    };
    const snapshotHash = computeSnapshotHash(upstreamContext);

    const changeId = `chg_${randomUUID().slice(0, 12)}`;
    const approvalToken = randomBytes(24).toString("hex");
    const expiresAt = new Date(Date.now() + planTtlMs).toISOString();
    const approvalUrl = `${approvalUiBaseUrl}/changes/${changeId}?token=${approvalToken}`;
    const status: ChangePlanStatus = validation.complete ? "awaiting_approval" : "awaiting_input";

    const plan = ChangePlanSchema.parse({
      change_id: changeId,
      module_id: modInfo.meta.module_id,
      module_version: modInfo.meta.version,
      contract_digest: modInfo.contractDigest,
      actor_id: claims.sub,
      client_id: claims.act.client_id,
      site_id: siteId,
      business_object_key: orderNo,
      status,
      arguments: validation.normalizedArgs,
      upstream_context: upstreamContext,
      snapshot_hash: snapshotHash,
      idempotent: modInfo.meta.idempotent,
      approval_url: approvalUrl,
      expires_at: expiresAt,
      readback: null,
    });

    changes.set(changeId, {
      plan,
      approvalToken,
      tokenConsumed: false,
      dispatched: false,
    });

    appendAudit({
      event_type: "change_staged",
      actor_id: claims.sub,
      client_id: claims.act.client_id,
      site_id: siteId,
      target_id: changeId,
      detail: {
        module_id: plan.module_id,
        module_version: plan.module_version,
        contract_digest: plan.contract_digest,
        business_object_key: plan.business_object_key,
        status: plan.status,
      },
    });

    return reply.code(201).send({
      change_id: changeId,
      status: plan.status,
      approval_token: approvalToken,
      approval_url: approvalUrl,
      plan,
      ui_spec: modInfo.uiSpec,
    });
  });

  app.get("/api/v1/changes/:changeId", async (request, reply) => {
    const { changeId } = request.params as { changeId: string };
    const stored = changes.get(changeId);
    if (!stored) {
      return reply.code(404).send({
        error: "CHANGE_NOT_FOUND",
        message: `Change plan '${changeId}' not found`,
      });
    }

    checkAndExpire(stored);
    const modInfo = loadedModules.get(stored.plan.module_id);
    return {
      plan: stored.plan,
      ui_spec: modInfo?.uiSpec ?? null,
      upstream_context: stored.plan.upstream_context,
    };
  });

  app.post("/api/v1/changes/:changeId/input", async (request, reply) => {
    const { changeId } = request.params as { changeId: string };
    const stored = changes.get(changeId);
    if (!stored) {
      return reply.code(404).send({
        error: "CHANGE_NOT_FOUND",
        message: `Change plan '${changeId}' not found`,
      });
    }

    if (checkAndExpire(stored)) {
      return reply.code(410).send({
        error: "CHANGE_EXPIRED",
        message: "Change plan has expired",
      });
    }

    if (!canTransition(stored.plan.status, "awaiting_approval")) {
      return reply.code(409).send({
        error: "INVALID_STATE",
        message: `Cannot submit input when status is '${stored.plan.status}'`,
      });
    }

    const rawBody = (request.body ?? {}) as Record<string, unknown>;
    const inputFields =
      rawBody.arguments && typeof rawBody.arguments === "object" && !Array.isArray(rawBody.arguments)
        ? (rawBody.arguments as Record<string, unknown>)
        : rawBody;

    // Refresh upstream snapshot
    let orderDetail: Record<string, unknown>;
    let refundOptions: Record<string, unknown>;
    try {
      orderDetail = await backendClient.getOrderDetail({
        order_no: stored.plan.business_object_key,
        site_id: stored.plan.site_id,
        authHeader: request.headers.authorization,
      });
      const suborderId = String(stored.plan.arguments.suborder_id ?? orderDetail.suborder_id ?? "");
      refundOptions = await backendClient.getRefundOptions({
        order_no: stored.plan.business_object_key,
        suborder_id: suborderId,
        site_id: stored.plan.site_id,
        authHeader: request.headers.authorization,
      });
    } catch (err) {
      return reply.code(502).send({
        error: "UPSTREAM_READ_FAILED",
        message: err instanceof Error ? err.message : "Failed to refresh upstream context",
      });
    }

    const mergedArgs: Record<string, unknown> = {
      ...stored.plan.arguments,
      ...inputFields,
      order_no: stored.plan.business_object_key,
    };

    const validation = validateRefundArguments(mergedArgs, refundOptions);
    if (validation.error) {
      return reply.code(validation.error.status).send({
        error: validation.error.code,
        message: validation.error.message,
      });
    }
    if (!validation.complete) {
      return reply.code(422).send({
        error: "INCOMPLETE_INPUT",
        message: "Required refund fields (refund_mode, reason_code, and refund_amount for partial) are missing",
      });
    }

    const upstreamContext: Record<string, unknown> = {
      order_detail: orderDetail,
      refund_options: refundOptions,
    };
    stored.plan.arguments = validation.normalizedArgs;
    stored.plan.upstream_context = upstreamContext;
    stored.plan.snapshot_hash = computeSnapshotHash(upstreamContext);
    transitionStatus(stored.plan, "awaiting_approval");

    const modInfo = loadedModules.get(stored.plan.module_id);
    return {
      plan: stored.plan,
      ui_spec: modInfo?.uiSpec ?? null,
      upstream_context: stored.plan.upstream_context,
    };
  });

  app.post("/api/v1/changes/:changeId/confirm", async (request, reply) => {
    const { changeId } = request.params as { changeId: string };
    const stored = changes.get(changeId);
    if (!stored) {
      return reply.code(404).send({
        error: "CHANGE_NOT_FOUND",
        message: `Change plan '${changeId}' not found`,
      });
    }

    if (checkAndExpire(stored)) {
      return reply.code(410).send({
        error: "CHANGE_EXPIRED",
        message: "Change plan has expired",
      });
    }

    const parsedBody = ConfirmBodySchema.safeParse(request.body);
    if (!parsedBody.success) {
      return reply.code(400).send({
        error: "MISSING_APPROVAL_TOKEN",
        message: "approval_token is required in request body",
      });
    }

    if (stored.tokenConsumed || stored.dispatched) {
      return reply.code(409).send({
        error: "APPROVAL_TOKEN_ALREADY_USED",
        message: "Single-use approval_token has already been consumed",
      });
    }

    if (parsedBody.data.approval_token !== stored.approvalToken) {
      return reply.code(403).send({
        error: "INVALID_APPROVAL_TOKEN",
        message: "Provided approval_token does not match this change plan",
      });
    }

    if (stored.plan.status !== "awaiting_approval") {
      return reply.code(409).send({
        error: "INVALID_STATE",
        message: `Cannot confirm change plan in status '${stored.plan.status}'`,
      });
    }

    // Verify human approval session JWT
    const bearer = extractBearerToken(request.headers.authorization);
    if (!bearer) {
      return reply.code(401).send({
        error: "MISSING_APPROVAL_JWT",
        message: "Human approval session Bearer JWT is required",
      });
    }

    let rawPayload: unknown;
    try {
      const jwks = await authClient.getJwks();
      const keySet = createLocalJWKSet(jwks);
      const verified = await jwtVerify(bearer, keySet);
      rawPayload = verified.payload;
    } catch (err) {
      return reply.code(401).send({
        error: "INVALID_APPROVAL_JWT",
        message: err instanceof Error ? err.message : "Approval JWT verification failed",
      });
    }

    const parsedClaims = ApprovalSessionJwtClaimsSchema.safeParse(rawPayload);
    if (!parsedClaims.success) {
      return reply.code(403).send({
        error: "INVALID_APPROVAL_CLAIMS",
        message: parsedClaims.error.issues.map((i) => i.message).join("; "),
      });
    }
    const claims = parsedClaims.data;

    let scopes;
    try {
      scopes = parseScope(claims.scope);
    } catch {
      return reply.code(403).send({
        error: "INVALID_SCOPE",
        message: "Malformed scope claim in approval JWT",
      });
    }

    const hasApproveScope = scopes.some(
      (s) => s.moduleId === stored.plan.module_id && s.action === "approve",
    );
    if (!hasApproveScope) {
      return reply.code(403).send({
        error: "MISSING_APPROVE_SCOPE",
        message: `Approval JWT must contain mod:${stored.plan.module_id}:approve`,
      });
    }

    if (claims.sub !== stored.plan.actor_id) {
      return reply.code(403).send({
        error: "ACTOR_MISMATCH",
        message: `Approver '${claims.sub}' does not match staged actor '${stored.plan.actor_id}'`,
      });
    }

    if (
      claims.site !== stored.plan.site_id ||
      (claims.data_scope && !claims.data_scope.site_ids.includes(stored.plan.site_id))
    ) {
      return reply.code(403).send({
        error: "SITE_MISMATCH",
        message: `Approver site '${claims.site}' does not match staged site '${stored.plan.site_id}'`,
      });
    }

    const rejectPlan = (reason: string) => {
      stored.tokenConsumed = true;
      stored.plan.rejection_reason = reason;
      stored.plan.decided_by = claims.sub;
      stored.plan.decided_at = new Date().toISOString();
      if (canTransition(stored.plan.status, "rejected")) {
        transitionStatus(stored.plan, "rejected");
      }
      appendAudit({
        event_type: "change_rejected",
        actor_id: claims.sub,
        client_id: stored.plan.client_id,
        site_id: stored.plan.site_id,
        target_id: stored.plan.change_id,
        detail: {
          reason,
          module_id: stored.plan.module_id,
          business_object_key: stored.plan.business_object_key,
        },
      });
    };

    // Re-verify real-time policy epoch (revocation)
    const currentPe = await authClient.getUserPolicyEpoch(claims.sub);
    if (claims.pe < currentPe) {
      rejectPlan("POLICY_EPOCH_REVOKED");
      return reply.code(403).send({
        error: "POLICY_EPOCH_REVOKED",
        message: `Approval rejected: user policy epoch revoked (token pe=${claims.pe}, current=${currentPe})`,
        plan: stored.plan,
      });
    }

    // Re-verify kill-switch
    const systemId = stored.plan.module_id.split(".")[0];
    const killSwitches = await authClient.getKillSwitches();
    const ks = isWriteBlockedByKillSwitch(killSwitches, {
      systemId,
      moduleId: stored.plan.module_id,
      siteId: stored.plan.site_id,
    });
    if (ks.blocked) {
      rejectPlan(ks.rule.mode === "disabled" ? "KILL_SWITCH_DISABLED" : "KILL_SWITCH_READONLY");
      return reply.code(403).send({
        error: ks.rule.mode === "disabled" ? "KILL_SWITCH_DISABLED" : "KILL_SWITCH_READONLY",
        message: `Approval rejected by ${ks.rule.mode} kill-switch`,
        plan: stored.plan,
      });
    }

    // Verify module_version and contract_digest lock
    const currentMod = loadedModules.get(stored.plan.module_id);
    if (
      !currentMod ||
      currentMod.meta.version !== stored.plan.module_version ||
      currentMod.contractDigest !== stored.plan.contract_digest
    ) {
      rejectPlan("CONTRACT_VERSION_MISMATCH");
      return reply.code(409).send({
        error: "CONTRACT_VERSION_MISMATCH",
        message: "Module version or contract_digest changed since staging; please re-stage",
        plan: stored.plan,
      });
    }

    // Re-read upstream snapshot and compare snapshot_hash
    let freshOrderDetail: Record<string, unknown>;
    let freshRefundOptions: Record<string, unknown>;
    try {
      freshOrderDetail = await backendClient.getOrderDetail({
        order_no: stored.plan.business_object_key,
        site_id: stored.plan.site_id,
      });
      const suborderId = String(
        stored.plan.arguments.suborder_id ?? freshOrderDetail.suborder_id ?? "",
      );
      freshRefundOptions = await backendClient.getRefundOptions({
        order_no: stored.plan.business_object_key,
        suborder_id: suborderId,
        site_id: stored.plan.site_id,
      });
    } catch (err) {
      return reply.code(502).send({
        error: "UPSTREAM_SNAPSHOT_FAILED",
        message: err instanceof Error ? err.message : "Failed to re-read upstream snapshot",
      });
    }

    const freshSnapshotHash = computeSnapshotHash({
      order_detail: freshOrderDetail,
      refund_options: freshRefundOptions,
    });
    if (freshSnapshotHash !== stored.plan.snapshot_hash) {
      rejectPlan("SNAPSHOT_CHANGED");
      return reply.code(409).send({
        error: "SNAPSHOT_CHANGED",
        message: "Upstream order state changed since staging; please re-stage",
        plan: stored.plan,
      });
    }

    // Consume single-use token and mark dispatched BEFORE executing write (at-most-once)
    stored.tokenConsumed = true;
    stored.dispatched = true;
    stored.plan.decided_by = claims.sub;
    stored.plan.decided_at = new Date().toISOString();

    const execResult = await backendClient.executeRefund({
      site_id: stored.plan.site_id,
      body: stored.plan.arguments,
      change_id: stored.plan.change_id,
      idempotent: stored.plan.idempotent,
    });

    // Timeout / 504 -> uncertain -> reconcile via readback
    if (execResult.timedOut || execResult.status === 504) {
      transitionStatus(stored.plan, "uncertain");

      let reconciledRecord: Record<string, unknown> | null = null;
      try {
        reconciledRecord = await backendClient.getAfterSaleDetail({
          order_no: stored.plan.business_object_key,
          site_id: stored.plan.site_id,
        });
      } catch {
        reconciledRecord = null;
      }

      const expectedAmount = Number(stored.plan.arguments.refund_amount);
      if (
        reconciledRecord &&
        Number(reconciledRecord.refunded_amount) === expectedAmount
      ) {
        stored.plan.readback = reconciledRecord;
        transitionStatus(stored.plan, "applied");
        appendAudit({
          event_type: "change_approved",
          actor_id: claims.sub,
          client_id: stored.plan.client_id,
          site_id: stored.plan.site_id,
          target_id: stored.plan.change_id,
          detail: {
            module_id: stored.plan.module_id,
            business_object_key: stored.plan.business_object_key,
            reconciled: true,
            readback: reconciledRecord,
          },
        });
        return {
          plan: stored.plan,
          readback: reconciledRecord,
          reconciled: true,
        };
      }

      // Cannot determine -> manual_review & lock business_object_key
      transitionStatus(stored.plan, "manual_review");
      lockedObjects.set(stored.plan.business_object_key, stored.plan.change_id);

      return reply.code(202).send({
        plan: stored.plan,
        status: "manual_review",
        locked: true,
        business_object_key: stored.plan.business_object_key,
        message: "Write timed out and reconciliation did not confirm effect; object locked for manual review",
      });
    }

    if (execResult.status < 200 || execResult.status >= 300) {
      stored.plan.rejection_reason = `UPSTREAM_WRITE_FAILED_${execResult.status}`;
      transitionStatus(stored.plan, "rejected");
      appendAudit({
        event_type: "change_rejected",
        actor_id: claims.sub,
        client_id: stored.plan.client_id,
        site_id: stored.plan.site_id,
        target_id: stored.plan.change_id,
        detail: {
          reason: stored.plan.rejection_reason,
          upstream_status: execResult.status,
          upstream_data: execResult.data ?? null,
        },
      });
      return reply.code(502).send({
        error: "UPSTREAM_WRITE_FAILED",
        message: `Upstream refund write returned HTTP ${execResult.status}`,
        plan: stored.plan,
      });
    }

    // 200 OK -> Readback
    const refundId =
      execResult.data && typeof execResult.data.refund_id === "string"
        ? execResult.data.refund_id
        : undefined;
    let readback: Record<string, unknown> | null = null;
    try {
      readback = await backendClient.getAfterSaleDetail({
        refund_id: refundId,
        order_no: stored.plan.business_object_key,
        site_id: stored.plan.site_id,
      });
    } catch {
      readback = execResult.data ?? null;
    }

    stored.plan.readback = readback;
    transitionStatus(stored.plan, "applied");

    appendAudit({
      event_type: "change_approved",
      actor_id: claims.sub,
      client_id: stored.plan.client_id,
      site_id: stored.plan.site_id,
      target_id: stored.plan.change_id,
      detail: {
        module_id: stored.plan.module_id,
        business_object_key: stored.plan.business_object_key,
        arguments: stored.plan.arguments,
        readback,
      },
    });

    return {
      plan: stored.plan,
      readback,
    };
  });

  app.post("/api/v1/changes/:changeId/reject", async (request, reply) => {
    const { changeId } = request.params as { changeId: string };
    const stored = changes.get(changeId);
    if (!stored) {
      return reply.code(404).send({
        error: "CHANGE_NOT_FOUND",
        message: `Change plan '${changeId}' not found`,
      });
    }

    const parsedBody = RejectBodySchema.safeParse(request.body ?? {});
    const body = parsedBody.success ? parsedBody.data : {};

    if (!canTransition(stored.plan.status, "rejected")) {
      return reply.code(409).send({
        error: "INVALID_STATE",
        message: `Cannot reject change plan in status '${stored.plan.status}'`,
      });
    }

    stored.tokenConsumed = true;
    stored.plan.rejection_reason = body.reason ?? "USER_REJECTED";
    stored.plan.decided_by = body.decided_by ?? stored.plan.actor_id;
    stored.plan.decided_at = new Date().toISOString();
    transitionStatus(stored.plan, "rejected");

    appendAudit({
      event_type: "change_rejected",
      actor_id: stored.plan.decided_by,
      client_id: stored.plan.client_id,
      site_id: stored.plan.site_id,
      target_id: stored.plan.change_id,
      detail: {
        reason: stored.plan.rejection_reason,
        module_id: stored.plan.module_id,
        business_object_key: stored.plan.business_object_key,
      },
    });

    return { plan: stored.plan };
  });

  app.post("/api/v1/changes/:changeId/resolve-manual", async (request, reply) => {
    const { changeId } = request.params as { changeId: string };
    const stored = changes.get(changeId);
    if (!stored) {
      return reply.code(404).send({
        error: "CHANGE_NOT_FOUND",
        message: `Change plan '${changeId}' not found`,
      });
    }

    if (stored.plan.status !== "manual_review") {
      return reply.code(409).send({
        error: "INVALID_STATE",
        message: `Change plan is in status '${stored.plan.status}', not 'manual_review'`,
      });
    }

    const parsedBody = ResolveManualBodySchema.safeParse(request.body);
    if (!parsedBody.success) {
      return reply.code(400).send({
        error: "INVALID_REQUEST_BODY",
        message: "resolution must be 'applied' or 'rejected'",
      });
    }
    const { resolution, resolved_by, reason, readback } = parsedBody.data;

    transitionStatus(stored.plan, resolution);
    stored.plan.decided_by = resolved_by ?? "fde_operator";
    stored.plan.decided_at = new Date().toISOString();
    if (resolution === "applied" && readback) {
      stored.plan.readback = readback;
    }
    if (resolution === "rejected") {
      stored.plan.rejection_reason = reason ?? "MANUAL_REVIEW_REJECTED";
    }

    // Unlock business object
    if (lockedObjects.get(stored.plan.business_object_key) === changeId) {
      lockedObjects.delete(stored.plan.business_object_key);
    }

    appendAudit({
      event_type: resolution === "applied" ? "change_approved" : "change_rejected",
      actor_id: stored.plan.decided_by,
      client_id: stored.plan.client_id,
      site_id: stored.plan.site_id,
      target_id: stored.plan.change_id,
      detail: {
        manual_resolution: resolution,
        reason: reason ?? null,
        business_object_key: stored.plan.business_object_key,
      },
    });

    return {
      plan: stored.plan,
      unlocked: true,
    };
  });

  app.get("/api/v1/audit", async () => {
    return { records: auditRecords };
  });

  return app;
}
