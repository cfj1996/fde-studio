import type { AuditRecord, Grant, KillSwitchRule, ScopeAction } from "@fde/protocol";
import { Redis } from "ioredis";
import pg from "pg";
import type { AuthStore, GrantFilter, OrgNode, OrgNodeType } from "./store.js";

const { Pool } = pg;

export const POLICY_EPOCH_KEY_PREFIX = "fde:pe:";
export const KILL_SWITCHES_CACHE_KEY = "fde:kill_switches";
export const POLICY_EVENTS_CHANNEL = "fde:policy_events";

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
export interface RedisClientLike {
  get(key: string): Promise<string | null>;
  set(key: string, value: string): Promise<unknown>;
  set(key: string, value: string, secondsToken: "EX", seconds: number): Promise<unknown>;
  del(...keys: string[]): Promise<number>;
  incr(key: string): Promise<number>;
  publish(channel: string, message: string): Promise<number>;
  quit?: () => Promise<unknown>;
}

export interface PgRedisAuthStoreOptions {
  db: SqlQueryExecutor;
  redis: RedisClientLike;
  /** Optional TTL (in seconds) for cached kill-switch list in Redis. */
  killSwitchCacheTtlSeconds?: number;
}

export type PolicyEvent =
  | {
      type: "policy_epoch_incremented";
      user_id: string;
      policy_epoch: number;
      timestamp: string;
    }
  | {
      type: "kill_switch_added" | "kill_switch_deleted";
      rule_id: string;
      scope_type: KillSwitchRule["scope_type"];
      target_id: string;
      mode: KillSwitchRule["mode"];
      timestamp: string;
    };

interface OrgNodeRow extends Record<string, unknown> {
  id: string;
  name: string;
  type: OrgNodeType;
  parent_id: string | null;
  legacy_roles: string[] | string | null;
}

interface GrantRow extends Record<string, unknown> {
  grant_id: string;
  org_node_id: string;
  module_id: string;
  actions: ScopeAction[] | string;
  site_ids: string[] | string;
  granted_by: string;
  granted_at: Date | string;
}

interface PolicyEpochRow extends Record<string, unknown> {
  policy_epoch: number | string;
}

interface KillSwitchRow extends Record<string, unknown> {
  rule_id: string;
  scope_type: KillSwitchRule["scope_type"];
  target_id: string;
  mode: KillSwitchRule["mode"];
  reason: string;
  created_by: string;
  created_at: Date | string;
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

function mapOrgNodeRow(row: OrgNodeRow): OrgNode {
  const legacyRoles =
    row.legacy_roles === null || row.legacy_roles === undefined
      ? undefined
      : parseJsonField<string[]>(row.legacy_roles);
  return {
    id: row.id,
    name: row.name,
    type: row.type,
    parent_id: row.parent_id,
    ...(legacyRoles ? { legacy_roles: [...legacyRoles] } : {}),
  };
}

function mapGrantRow(row: GrantRow): Grant {
  return {
    grant_id: row.grant_id,
    org_node_id: row.org_node_id,
    module_id: row.module_id,
    actions: [...parseJsonField<ScopeAction[]>(row.actions)],
    site_ids: [...parseJsonField<string[]>(row.site_ids)],
    granted_by: row.granted_by,
    granted_at: toIsoString(row.granted_at),
  };
}

function mapKillSwitchRow(row: KillSwitchRow): KillSwitchRule {
  return {
    rule_id: row.rule_id,
    scope_type: row.scope_type,
    target_id: row.target_id,
    mode: row.mode,
    reason: row.reason,
    created_by: row.created_by,
    created_at: toIsoString(row.created_at),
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

export class PgRedisAuthStore implements AuthStore {
  private readonly db: SqlQueryExecutor;
  private readonly redis: RedisClientLike;
  private readonly killSwitchCacheTtlSeconds?: number;

  constructor(options: PgRedisAuthStoreOptions) {
    this.db = options.db;
    this.redis = options.redis;
    this.killSwitchCacheTtlSeconds = options.killSwitchCacheTtlSeconds;
  }

  async getOrgNode(id: string): Promise<OrgNode | undefined> {
    const res = await this.db.query<OrgNodeRow>(
      `SELECT id, name, type, parent_id, legacy_roles
       FROM org_nodes
       WHERE id = $1`,
      [id],
    );
    return res.rows[0] ? mapOrgNodeRow(res.rows[0]) : undefined;
  }

  async listOrgNodes(): Promise<OrgNode[]> {
    const res = await this.db.query<OrgNodeRow>(
      `SELECT id, name, type, parent_id, legacy_roles
       FROM org_nodes
       ORDER BY id ASC`,
    );
    return res.rows.map(mapOrgNodeRow);
  }

  async upsertOrgNode(node: OrgNode): Promise<OrgNode> {
    const legacyRolesJson = node.legacy_roles ? JSON.stringify(node.legacy_roles) : null;
    const res = await this.db.query<OrgNodeRow>(
      `INSERT INTO org_nodes (id, name, type, parent_id, legacy_roles, updated_at)
       VALUES ($1, $2, $3, $4, $5::jsonb, NOW())
       ON CONFLICT (id) DO UPDATE SET
         name = EXCLUDED.name,
         type = EXCLUDED.type,
         parent_id = EXCLUDED.parent_id,
         legacy_roles = EXCLUDED.legacy_roles,
         updated_at = NOW()
       RETURNING id, name, type, parent_id, legacy_roles`,
      [node.id, node.name, node.type, node.parent_id, legacyRolesJson],
    );
    return res.rows[0] ? mapOrgNodeRow(res.rows[0]) : { ...node };
  }

  async getLineage(nodeId: string): Promise<OrgNode[]> {
    const lineage: OrgNode[] = [];
    const visited = new Set<string>();
    let currentId: string | null = nodeId;

    while (currentId !== null) {
      if (visited.has(currentId)) {
        throw new Error(`Cycle detected in org tree at node: ${currentId}`);
      }
      visited.add(currentId);
      const node = await this.getOrgNode(currentId);
      if (!node) {
        break;
      }
      lineage.push(node);
      currentId = node.parent_id;
    }

    return lineage.reverse();
  }

  async listGrants(filter?: GrantFilter): Promise<Grant[]> {
    const conditions: string[] = [];
    const values: unknown[] = [];

    if (filter?.org_node_id) {
      values.push(filter.org_node_id);
      conditions.push(`org_node_id = $${values.length}`);
    }
    if (filter?.module_id) {
      values.push(filter.module_id);
      conditions.push(`module_id = $${values.length}`);
    }

    const whereClause = conditions.length > 0 ? `WHERE ${conditions.join(" AND ")}` : "";
    const res = await this.db.query<GrantRow>(
      `SELECT grant_id, org_node_id, module_id, actions, site_ids, granted_by, granted_at
       FROM org_grants
       ${whereClause}
       ORDER BY granted_at ASC, grant_id ASC`,
      values,
    );
    return res.rows.map(mapGrantRow);
  }

  async getGrant(grantId: string): Promise<Grant | undefined> {
    const res = await this.db.query<GrantRow>(
      `SELECT grant_id, org_node_id, module_id, actions, site_ids, granted_by, granted_at
       FROM org_grants
       WHERE grant_id = $1`,
      [grantId],
    );
    return res.rows[0] ? mapGrantRow(res.rows[0]) : undefined;
  }

  async addGrant(grant: Grant): Promise<Grant> {
    const res = await this.db.query<GrantRow>(
      `INSERT INTO org_grants (grant_id, org_node_id, module_id, actions, site_ids, granted_by, granted_at)
       VALUES ($1, $2, $3, $4::jsonb, $5::jsonb, $6, $7)
       ON CONFLICT (grant_id) DO UPDATE SET
         org_node_id = EXCLUDED.org_node_id,
         module_id = EXCLUDED.module_id,
         actions = EXCLUDED.actions,
         site_ids = EXCLUDED.site_ids,
         granted_by = EXCLUDED.granted_by,
         granted_at = EXCLUDED.granted_at
       RETURNING grant_id, org_node_id, module_id, actions, site_ids, granted_by, granted_at`,
      [
        grant.grant_id,
        grant.org_node_id,
        grant.module_id,
        JSON.stringify(grant.actions),
        JSON.stringify(grant.site_ids),
        grant.granted_by,
        grant.granted_at,
      ],
    );
    return res.rows[0] ? mapGrantRow(res.rows[0]) : { ...grant };
  }

  async deleteGrant(grantId: string): Promise<Grant | undefined> {
    const res = await this.db.query<GrantRow>(
      `DELETE FROM org_grants
       WHERE grant_id = $1
       RETURNING grant_id, org_node_id, module_id, actions, site_ids, granted_by, granted_at`,
      [grantId],
    );
    return res.rows[0] ? mapGrantRow(res.rows[0]) : undefined;
  }

  async getPolicyEpoch(userId: string): Promise<number> {
    const redisKey = `${POLICY_EPOCH_KEY_PREFIX}${userId}`;
    const cached = await this.redis.get(redisKey);
    if (cached !== null) {
      const parsed = Number.parseInt(cached, 10);
      if (Number.isInteger(parsed) && parsed >= 0) {
        return parsed;
      }
    }

    const res = await this.db.query<PolicyEpochRow>(
      `SELECT policy_epoch
       FROM user_policy_epochs
       WHERE user_id = $1`,
      [userId],
    );
    const epoch = res.rows[0] ? Number(res.rows[0].policy_epoch) : 0;
    await this.redis.set(redisKey, String(epoch));
    return epoch;
  }

  async incrementPolicyEpoch(userId: string): Promise<number> {
    const res = await this.db.query<PolicyEpochRow>(
      `INSERT INTO user_policy_epochs (user_id, policy_epoch, updated_at)
       VALUES ($1, 1, NOW())
       ON CONFLICT (user_id) DO UPDATE SET
         policy_epoch = user_policy_epochs.policy_epoch + 1,
         updated_at = NOW()
       RETURNING policy_epoch`,
      [userId],
    );
    const nextEpoch = Number(res.rows[0]?.policy_epoch ?? 1);

    const redisKey = `${POLICY_EPOCH_KEY_PREFIX}${userId}`;
    const incremented = await this.redis.incr(redisKey);
    if (incremented !== nextEpoch) {
      await this.redis.set(redisKey, String(nextEpoch));
    }

    const event: PolicyEvent = {
      type: "policy_epoch_incremented",
      user_id: userId,
      policy_epoch: nextEpoch,
      timestamp: new Date().toISOString(),
    };
    await this.redis.publish(POLICY_EVENTS_CHANNEL, JSON.stringify(event));

    return nextEpoch;
  }

  async listKillSwitches(): Promise<KillSwitchRule[]> {
    const cached = await this.redis.get(KILL_SWITCHES_CACHE_KEY);
    if (cached !== null) {
      try {
        const parsed = JSON.parse(cached) as KillSwitchRule[];
        if (Array.isArray(parsed)) {
          return parsed.map((rule) => ({ ...rule }));
        }
      } catch {
        // Fall through to PostgreSQL source of truth on malformed cache entry
      }
    }

    const res = await this.db.query<KillSwitchRow>(
      `SELECT rule_id, scope_type, target_id, mode, reason, created_by, created_at
       FROM kill_switches
       ORDER BY created_at ASC, rule_id ASC`,
    );
    const rules = res.rows.map(mapKillSwitchRow);
    const serialized = JSON.stringify(rules);
    if (this.killSwitchCacheTtlSeconds && this.killSwitchCacheTtlSeconds > 0) {
      await this.redis.set(
        KILL_SWITCHES_CACHE_KEY,
        serialized,
        "EX",
        this.killSwitchCacheTtlSeconds,
      );
    } else {
      await this.redis.set(KILL_SWITCHES_CACHE_KEY, serialized);
    }
    return rules;
  }

  async getKillSwitch(ruleId: string): Promise<KillSwitchRule | undefined> {
    const res = await this.db.query<KillSwitchRow>(
      `SELECT rule_id, scope_type, target_id, mode, reason, created_by, created_at
       FROM kill_switches
       WHERE rule_id = $1`,
      [ruleId],
    );
    return res.rows[0] ? mapKillSwitchRow(res.rows[0]) : undefined;
  }

  async addKillSwitch(rule: KillSwitchRule): Promise<KillSwitchRule> {
    const res = await this.db.query<KillSwitchRow>(
      `INSERT INTO kill_switches (rule_id, scope_type, target_id, mode, reason, created_by, created_at)
       VALUES ($1, $2, $3, $4, $5, $6, $7)
       ON CONFLICT (rule_id) DO UPDATE SET
         scope_type = EXCLUDED.scope_type,
         target_id = EXCLUDED.target_id,
         mode = EXCLUDED.mode,
         reason = EXCLUDED.reason,
         created_by = EXCLUDED.created_by,
         created_at = EXCLUDED.created_at
       RETURNING rule_id, scope_type, target_id, mode, reason, created_by, created_at`,
      [
        rule.rule_id,
        rule.scope_type,
        rule.target_id,
        rule.mode,
        rule.reason,
        rule.created_by,
        rule.created_at,
      ],
    );
    const saved = res.rows[0] ? mapKillSwitchRow(res.rows[0]) : { ...rule };

    await this.redis.del(KILL_SWITCHES_CACHE_KEY);
    const event: PolicyEvent = {
      type: "kill_switch_added",
      rule_id: saved.rule_id,
      scope_type: saved.scope_type,
      target_id: saved.target_id,
      mode: saved.mode,
      timestamp: new Date().toISOString(),
    };
    await this.redis.publish(POLICY_EVENTS_CHANNEL, JSON.stringify(event));

    return saved;
  }

  async deleteKillSwitch(ruleId: string): Promise<KillSwitchRule | undefined> {
    const res = await this.db.query<KillSwitchRow>(
      `DELETE FROM kill_switches
       WHERE rule_id = $1
       RETURNING rule_id, scope_type, target_id, mode, reason, created_by, created_at`,
      [ruleId],
    );
    const deleted = res.rows[0] ? mapKillSwitchRow(res.rows[0]) : undefined;
    if (!deleted) {
      return undefined;
    }

    await this.redis.del(KILL_SWITCHES_CACHE_KEY);
    const event: PolicyEvent = {
      type: "kill_switch_deleted",
      rule_id: deleted.rule_id,
      scope_type: deleted.scope_type,
      target_id: deleted.target_id,
      mode: deleted.mode,
      timestamp: new Date().toISOString(),
    };
    await this.redis.publish(POLICY_EVENTS_CHANNEL, JSON.stringify(event));

    return deleted;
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

export function createPgRedisAuthStoreFromEnv(
  databaseUrl: string,
  redisUrl: string,
): PgRedisAuthStore {
  const pool = new Pool({ connectionString: databaseUrl });
  const redis = new Redis(redisUrl);
  const db: SqlQueryExecutor = {
    query: (text, values) => pool.query(text, values),
    end: () => pool.end(),
  };
  return new PgRedisAuthStore({ db, redis });
}
