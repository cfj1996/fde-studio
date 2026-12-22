import type { AuditRecord, ChangePlan } from "@fde/protocol";
import { Redis } from "ioredis";
import pg from "pg";
import type { ApprovalStore, ObjectLockResult, StoredChange } from "./store.js";

const { Pool } = pg;

export const OBJECT_LOCK_KEY_PREFIX = "fde:lock:";
export const DEFAULT_LOCK_TTL_SECONDS = 3600;

/**
 * Atomic Lua script: delete KEYS[1] only if its value matches ARGV[1].
 * Returns 1 if released, 0 if missing or held by another change.
 */
export const RELEASE_OBJECT_LOCK_LUA = `
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
else
  return 0
end
`.trim();

export interface SqlQueryResult<Row = Record<string, unknown>> {
  rows: Row[];
  rowCount?: number | null;
}

/**
 * Minimal PostgreSQL query executor interface compatible with `pg.Pool`
 * and lightweight test doubles.
 */
export interface SqlQueryExecutor {
  query<Row extends Record<string, unknown> = Record<string, unknown>>(
    text: string,
    values?: unknown[],
  ): Promise<SqlQueryResult<Row>>;
  end?: () => Promise<void>;
}

/**
 * Minimal Redis client interface compatible with `ioredis.Redis`
 * and lightweight test doubles.
 */
export interface ApprovalRedisClientLike {
  get(key: string): Promise<string | null>;
  set(
    key: string,
    value: string,
    secondsToken: "EX",
    seconds: number,
    nxToken: "NX",
  ): Promise<unknown>;
  eval(script: string, numkeys: number, ...args: Array<string | number>): Promise<unknown>;
  quit?: () => Promise<unknown>;
}

export interface PgRedisApprovalStoreOptions {
  db: SqlQueryExecutor;
  redis: ApprovalRedisClientLike;
  defaultLockTtlSeconds?: number;
}

interface ChangePlanRow extends Record<string, unknown> {
  change_id: string;
  module_id: string;
  module_version: string;
  contract_digest: string;
  actor_id: string;
  client_id: string;
  site_id: string;
  business_object_key: string;
  status: ChangePlan["status"];
  arguments: Record<string, unknown> | string;
  upstream_context: Record<string, unknown> | string;
  snapshot_hash: string;
  idempotent: boolean;
  approval_url: string | null;
  expires_at: Date | string;
  readback: Record<string, unknown> | string | null;
  decided_by: string | null;
  decided_at: Date | string | null;
  rejection_reason: string | null;
  approval_token: string;
  token_consumed: boolean;
  dispatched: boolean;
}

interface AuditRow extends Record<string, unknown> {
  audit_id: string;
  event_type: AuditRecord["event_type"];
  actor_id: string;
  client_id: string | null;
  site_id: string | null;
  target_id: string;
  timestamp: Date | string;
  detail: Record<string, unknown> | string;
}

function parseJsonField<T>(value: T | string): T {
  return typeof value === "string" ? (JSON.parse(value) as T) : value;
}

function toIsoString(value: Date | string): string {
  return value instanceof Date ? value.toISOString() : value;
}

function mapChangePlanRow(row: ChangePlanRow): StoredChange {
  const plan: ChangePlan = {
    change_id: row.change_id,
    module_id: row.module_id,
    module_version: row.module_version,
    contract_digest: row.contract_digest,
    actor_id: row.actor_id,
    client_id: row.client_id,
    site_id: row.site_id,
    business_object_key: row.business_object_key,
    status: row.status,
    arguments: parseJsonField<Record<string, unknown>>(row.arguments),
    upstream_context: parseJsonField<Record<string, unknown>>(row.upstream_context),
    snapshot_hash: row.snapshot_hash,
    idempotent: Boolean(row.idempotent),
    ...(row.approval_url ? { approval_url: row.approval_url } : {}),
    expires_at: toIsoString(row.expires_at),
    readback:
      row.readback === null || row.readback === undefined
        ? null
        : parseJsonField<Record<string, unknown>>(row.readback),
    ...(row.decided_by ? { decided_by: row.decided_by } : {}),
    ...(row.decided_at ? { decided_at: toIsoString(row.decided_at) } : {}),
    ...(row.rejection_reason ? { rejection_reason: row.rejection_reason } : {}),
  };

  return {
    plan,
    approvalToken: row.approval_token,
    tokenConsumed: Boolean(row.token_consumed),
    dispatched: Boolean(row.dispatched),
  };
}

function mapAuditRow(row: AuditRow): AuditRecord {
  return {
    audit_id: row.audit_id,
    event_type: row.event_type,
    actor_id: row.actor_id,
    ...(row.client_id ? { client_id: row.client_id } : {}),
    ...(row.site_id ? { site_id: row.site_id } : {}),
    target_id: row.target_id,
    timestamp: toIsoString(row.timestamp),
    detail: { ...parseJsonField<Record<string, unknown>>(row.detail) },
  };
}

export class PgRedisApprovalStore implements ApprovalStore {
  private readonly db: SqlQueryExecutor;
  private readonly redis: ApprovalRedisClientLike;
  private readonly defaultLockTtlSeconds: number;

  constructor(options: PgRedisApprovalStoreOptions) {
    this.db = options.db;
    this.redis = options.redis;
    this.defaultLockTtlSeconds = options.defaultLockTtlSeconds ?? DEFAULT_LOCK_TTL_SECONDS;
  }

  async getChange(changeId: string): Promise<StoredChange | undefined> {
    const res = await this.db.query<ChangePlanRow>(
      `SELECT change_id, module_id, module_version, contract_digest, actor_id, client_id,
              site_id, business_object_key, status, arguments, upstream_context, snapshot_hash,
              idempotent, approval_url, expires_at, readback, decided_by, decided_at,
              rejection_reason, approval_token, token_consumed, dispatched
       FROM change_plans
       WHERE change_id = $1`,
      [changeId],
    );
    return res.rows[0] ? mapChangePlanRow(res.rows[0]) : undefined;
  }

  async saveChange(change: StoredChange): Promise<StoredChange> {
    const { plan } = change;
    const res = await this.db.query<ChangePlanRow>(
      `INSERT INTO change_plans (
         change_id, module_id, module_version, contract_digest, actor_id, client_id,
         site_id, business_object_key, status, arguments, upstream_context, snapshot_hash,
         idempotent, approval_url, expires_at, readback, decided_by, decided_at,
         rejection_reason, approval_token, token_consumed, dispatched, updated_at
       )
       VALUES (
         $1, $2, $3, $4, $5, $6,
         $7, $8, $9, $10::jsonb, $11::jsonb, $12,
         $13, $14, $15, $16::jsonb, $17, $18,
         $19, $20, $21, $22, NOW()
       )
       ON CONFLICT (change_id) DO UPDATE SET
         module_id = EXCLUDED.module_id,
         module_version = EXCLUDED.module_version,
         contract_digest = EXCLUDED.contract_digest,
         actor_id = EXCLUDED.actor_id,
         client_id = EXCLUDED.client_id,
         site_id = EXCLUDED.site_id,
         business_object_key = EXCLUDED.business_object_key,
         status = EXCLUDED.status,
         arguments = EXCLUDED.arguments,
         upstream_context = EXCLUDED.upstream_context,
         snapshot_hash = EXCLUDED.snapshot_hash,
         idempotent = EXCLUDED.idempotent,
         approval_url = EXCLUDED.approval_url,
         expires_at = EXCLUDED.expires_at,
         readback = EXCLUDED.readback,
         decided_by = EXCLUDED.decided_by,
         decided_at = EXCLUDED.decided_at,
         rejection_reason = EXCLUDED.rejection_reason,
         approval_token = EXCLUDED.approval_token,
         token_consumed = EXCLUDED.token_consumed,
         dispatched = EXCLUDED.dispatched,
         updated_at = NOW()
       RETURNING change_id, module_id, module_version, contract_digest, actor_id, client_id,
                 site_id, business_object_key, status, arguments, upstream_context, snapshot_hash,
                 idempotent, approval_url, expires_at, readback, decided_by, decided_at,
                 rejection_reason, approval_token, token_consumed, dispatched`,
      [
        plan.change_id,
        plan.module_id,
        plan.module_version,
        plan.contract_digest,
        plan.actor_id,
        plan.client_id,
        plan.site_id,
        plan.business_object_key,
        plan.status,
        JSON.stringify(plan.arguments),
        JSON.stringify(plan.upstream_context),
        plan.snapshot_hash,
        plan.idempotent,
        plan.approval_url ?? null,
        plan.expires_at,
        plan.readback ? JSON.stringify(plan.readback) : null,
        plan.decided_by ?? null,
        plan.decided_at ?? null,
        plan.rejection_reason ?? null,
        change.approvalToken,
        change.tokenConsumed,
        change.dispatched,
      ],
    );
    return res.rows[0] ? mapChangePlanRow(res.rows[0]) : change;
  }

  async acquireObjectLock(
    businessObjectKey: string,
    changeId: string,
    ttlSeconds: number = this.defaultLockTtlSeconds,
  ): Promise<ObjectLockResult> {
    const lockKey = `${OBJECT_LOCK_KEY_PREFIX}${businessObjectKey}`;
    const result = await this.redis.set(lockKey, changeId, "EX", ttlSeconds, "NX");
    if (result === "OK") {
      const expiresAt = new Date(Date.now() + ttlSeconds * 1000).toISOString();
      await this.db.query(
        `INSERT INTO business_object_locks (business_object_key, change_id, locked_at, expires_at)
         VALUES ($1, $2, NOW(), $3)
         ON CONFLICT (business_object_key) DO UPDATE SET
           change_id = EXCLUDED.change_id,
           locked_at = NOW(),
           expires_at = EXCLUDED.expires_at`,
        [businessObjectKey, changeId, expiresAt],
      );
      return {
        acquired: true,
        holderChangeId: changeId,
      };
    }

    const holder = await this.redis.get(lockKey);
    return {
      acquired: false,
      ...(holder ? { holderChangeId: holder } : {}),
    };
  }

  async releaseObjectLock(businessObjectKey: string, changeId: string): Promise<boolean> {
    const lockKey = `${OBJECT_LOCK_KEY_PREFIX}${businessObjectKey}`;
    const released = await this.redis.eval(RELEASE_OBJECT_LOCK_LUA, 1, lockKey, changeId);
    if (Number(released) === 1) {
      await this.db.query(
        `DELETE FROM business_object_locks
         WHERE business_object_key = $1 AND change_id = $2`,
        [businessObjectKey, changeId],
      );
      return true;
    }
    return false;
  }

  async getObjectLock(businessObjectKey: string): Promise<string | undefined> {
    const lockKey = `${OBJECT_LOCK_KEY_PREFIX}${businessObjectKey}`;
    const holder = await this.redis.get(lockKey);
    return holder ?? undefined;
  }

  async appendAudit(record: AuditRecord): Promise<AuditRecord> {
    const businessObjectKey =
      typeof record.detail.business_object_key === "string"
        ? record.detail.business_object_key
        : null;
    const moduleId =
      typeof record.detail.module_id === "string" ? record.detail.module_id : null;

    const res = await this.db.query<AuditRow>(
      `INSERT INTO audit_records (
         audit_id, event_type, actor_id, client_id, site_id,
         target_id, business_object_key, module_id, timestamp, detail
       )
       VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb)
       RETURNING audit_id, event_type, actor_id, client_id, site_id, target_id, timestamp, detail`,
      [
        record.audit_id,
        record.event_type,
        record.actor_id,
        record.client_id ?? null,
        record.site_id ?? null,
        record.target_id,
        businessObjectKey,
        moduleId,
        record.timestamp,
        JSON.stringify(record.detail),
      ],
    );
    return res.rows[0] ? mapAuditRow(res.rows[0]) : { ...record, detail: { ...record.detail } };
  }

  async listAudits(limit?: number): Promise<AuditRecord[]> {
    if (typeof limit === "number" && limit >= 0) {
      const res = await this.db.query<AuditRow>(
        `SELECT audit_id, event_type, actor_id, client_id, site_id, target_id, timestamp, detail
         FROM (
           SELECT audit_id, event_type, actor_id, client_id, site_id, target_id, timestamp, detail
           FROM audit_records
           ORDER BY timestamp DESC, audit_id DESC
           LIMIT $1
         ) AS recent
         ORDER BY timestamp ASC, audit_id ASC`,
        [limit],
      );
      return res.rows.map(mapAuditRow);
    }

    const res = await this.db.query<AuditRow>(
      `SELECT audit_id, event_type, actor_id, client_id, site_id, target_id, timestamp, detail
       FROM audit_records
       ORDER BY timestamp ASC, audit_id ASC`,
    );
    return res.rows.map(mapAuditRow);
  }

  async close(): Promise<void> {
    await Promise.all([this.db.end?.(), this.redis.quit?.()]);
  }
}

export function createPgRedisApprovalStoreFromEnv(
  databaseUrl: string,
  redisUrl: string,
): PgRedisApprovalStore {
  const pool = new Pool({ connectionString: databaseUrl });
  const redis = new Redis(redisUrl);
  const db: SqlQueryExecutor = {
    query: (text, values) => pool.query(text, values),
    end: () => pool.end(),
  };
  return new PgRedisApprovalStore({ db, redis });
}
