import type { AuditRecord, Grant, KillSwitchRule } from "@fde/protocol";
import { describe, expect, it } from "vitest";
import {
  KILL_SWITCHES_CACHE_KEY,
  POLICY_EPOCH_KEY_PREFIX,
  POLICY_EVENTS_CHANNEL,
  PgRedisAuthStore,
  type RedisClientLike,
  type SqlQueryExecutor,
  type SqlQueryResult,
} from "../src/pg-redis-store.js";
import type { OrgNode } from "../src/store.js";

interface RecordedQuery {
  text: string;
  values?: unknown[];
}

class FakePgExecutor implements SqlQueryExecutor {
  readonly queries: RecordedQuery[] = [];
  readonly orgNodes = new Map<string, OrgNode>();
  readonly grants = new Map<string, Grant>();
  readonly policyEpochs = new Map<string, number>();
  readonly killSwitches = new Map<string, KillSwitchRule>();
  readonly audits: Array<AuditRecord & { business_object_key: string | null; module_id: string | null }> = [];
  ended = false;

  async query<Row extends Record<string, unknown> = Record<string, unknown>>(
    text: string,
    values: unknown[] = [],
  ): Promise<SqlQueryResult<Row>> {
    this.queries.push({ text, values });
    const sql = text.replace(/\s+/g, " ").trim();

    // org_nodes
    if (sql.startsWith("SELECT id, name, type, parent_id, legacy_roles FROM org_nodes WHERE id = $1")) {
      const node = this.orgNodes.get(String(values[0]));
      return {
        rows: node
          ? [
              {
                ...node,
                legacy_roles: node.legacy_roles ?? null,
              } as unknown as Row,
            ]
          : [],
      };
    }

    if (sql.startsWith("SELECT id, name, type, parent_id, legacy_roles FROM org_nodes ORDER BY id ASC")) {
      const rows = Array.from(this.orgNodes.values())
        .sort((a, b) => a.id.localeCompare(b.id))
        .map((n) => ({ ...n, legacy_roles: n.legacy_roles ?? null }) as unknown as Row);
      return { rows };
    }

    if (sql.startsWith("INSERT INTO org_nodes")) {
      const legacyRoles =
        values[4] === null || values[4] === undefined
          ? undefined
          : (JSON.parse(String(values[4])) as string[]);
      const node: OrgNode = {
        id: String(values[0]),
        name: String(values[1]),
        type: values[2] as OrgNode["type"],
        parent_id: values[3] === null ? null : String(values[3]),
        ...(legacyRoles ? { legacy_roles: legacyRoles } : {}),
      };
      this.orgNodes.set(node.id, node);
      return {
        rows: [{ ...node, legacy_roles: node.legacy_roles ?? null } as unknown as Row],
      };
    }

    // org_grants
    if (sql.startsWith("SELECT grant_id, org_node_id, module_id, actions, site_ids, granted_by, granted_at FROM org_grants WHERE grant_id = $1")) {
      const grant = this.grants.get(String(values[0]));
      return { rows: grant ? ([grant] as unknown as Row[]) : [] };
    }

    if (sql.startsWith("SELECT grant_id, org_node_id, module_id, actions, site_ids, granted_by, granted_at FROM org_grants")) {
      let rows = Array.from(this.grants.values());
      if (sql.includes("org_node_id = $1") && sql.includes("module_id = $2")) {
        rows = rows.filter((g) => g.org_node_id === values[0] && g.module_id === values[1]);
      } else if (sql.includes("org_node_id = $1")) {
        rows = rows.filter((g) => g.org_node_id === values[0]);
      } else if (sql.includes("module_id = $1")) {
        rows = rows.filter((g) => g.module_id === values[0]);
      }
      return { rows: rows as unknown as Row[] };
    }

    if (sql.startsWith("INSERT INTO org_grants")) {
      const grant: Grant = {
        grant_id: String(values[0]),
        org_node_id: String(values[1]),
        module_id: String(values[2]),
        actions: JSON.parse(String(values[3])) as Grant["actions"],
        site_ids: JSON.parse(String(values[4])) as string[],
        granted_by: String(values[5]),
        granted_at: String(values[6]),
      };
      this.grants.set(grant.grant_id, grant);
      return { rows: [grant as unknown as Row] };
    }

    if (sql.startsWith("DELETE FROM org_grants WHERE grant_id = $1")) {
      const existing = this.grants.get(String(values[0]));
      if (!existing) return { rows: [] };
      this.grants.delete(existing.grant_id);
      return { rows: [existing as unknown as Row] };
    }

    // user_policy_epochs
    if (sql.startsWith("SELECT policy_epoch FROM user_policy_epochs WHERE user_id = $1")) {
      const userId = String(values[0]);
      if (!this.policyEpochs.has(userId)) {
        return { rows: [] };
      }
      return { rows: [{ policy_epoch: this.policyEpochs.get(userId)! } as unknown as Row] };
    }

    if (sql.startsWith("INSERT INTO user_policy_epochs")) {
      const userId = String(values[0]);
      const next = (this.policyEpochs.get(userId) ?? 0) + 1;
      this.policyEpochs.set(userId, next);
      return { rows: [{ policy_epoch: next } as unknown as Row] };
    }

    // kill_switches
    if (sql.startsWith("SELECT rule_id, scope_type, target_id, mode, reason, created_by, created_at FROM kill_switches WHERE rule_id = $1")) {
      const rule = this.killSwitches.get(String(values[0]));
      return { rows: rule ? ([rule] as unknown as Row[]) : [] };
    }

    if (sql.startsWith("SELECT rule_id, scope_type, target_id, mode, reason, created_by, created_at FROM kill_switches ORDER BY")) {
      return { rows: Array.from(this.killSwitches.values()) as unknown as Row[] };
    }

    if (sql.startsWith("INSERT INTO kill_switches")) {
      const rule: KillSwitchRule = {
        rule_id: String(values[0]),
        scope_type: values[1] as KillSwitchRule["scope_type"],
        target_id: String(values[2]),
        mode: values[3] as KillSwitchRule["mode"],
        reason: String(values[4]),
        created_by: String(values[5]),
        created_at: String(values[6]),
      };
      this.killSwitches.set(rule.rule_id, rule);
      return { rows: [rule as unknown as Row] };
    }

    if (sql.startsWith("DELETE FROM kill_switches WHERE rule_id = $1")) {
      const existing = this.killSwitches.get(String(values[0]));
      if (!existing) return { rows: [] };
      this.killSwitches.delete(existing.rule_id);
      return { rows: [existing as unknown as Row] };
    }

    // audit_records
    if (sql.startsWith("INSERT INTO audit_records")) {
      const record: AuditRecord = {
        audit_id: String(values[0]),
        event_type: values[1] as AuditRecord["event_type"],
        actor_id: String(values[2]),
        ...(values[3] ? { client_id: String(values[3]) } : {}),
        ...(values[4] ? { site_id: String(values[4]) } : {}),
        target_id: String(values[5]),
        timestamp: String(values[8]),
        detail: JSON.parse(String(values[9])) as Record<string, unknown>,
      };
      this.audits.push({
        ...record,
        business_object_key: values[6] === null ? null : String(values[6]),
        module_id: values[7] === null ? null : String(values[7]),
      });
      return {
        rows: [
          {
            audit_id: record.audit_id,
            event_type: record.event_type,
            actor_id: record.actor_id,
            client_id: record.client_id ?? null,
            site_id: record.site_id ?? null,
            target_id: record.target_id,
            timestamp: record.timestamp,
            detail: record.detail,
          } as unknown as Row,
        ],
      };
    }

    if (sql.includes("FROM audit_records") && sql.includes("LIMIT $1")) {
      const limit = Number(values[0]);
      const slice = limit === 0 ? [] : this.audits.slice(-limit);
      return {
        rows: slice.map(
          (r) =>
            ({
              audit_id: r.audit_id,
              event_type: r.event_type,
              actor_id: r.actor_id,
              client_id: r.client_id ?? null,
              site_id: r.site_id ?? null,
              target_id: r.target_id,
              timestamp: r.timestamp,
              detail: r.detail,
            }) as unknown as Row,
        ),
      };
    }

    if (sql.includes("FROM audit_records")) {
      return {
        rows: this.audits.map(
          (r) =>
            ({
              audit_id: r.audit_id,
              event_type: r.event_type,
              actor_id: r.actor_id,
              client_id: r.client_id ?? null,
              site_id: r.site_id ?? null,
              target_id: r.target_id,
              timestamp: r.timestamp,
              detail: r.detail,
            }) as unknown as Row,
        ),
      };
    }

    throw new Error(`Unhandled SQL in FakePgExecutor: ${sql}`);
  }

  async end(): Promise<void> {
    this.ended = true;
  }
}

class FakeRedisClient implements RedisClientLike {
  readonly kv = new Map<string, string>();
  readonly published: Array<{ channel: string; message: string }> = [];
  readonly incrCalls: string[] = [];
  readonly delCalls: string[][] = [];
  quitCalled = false;

  async get(key: string): Promise<string | null> {
    return this.kv.get(key) ?? null;
  }

  async set(key: string, value: string): Promise<string> {
    this.kv.set(key, value);
    return "OK";
  }

  async del(...keys: string[]): Promise<number> {
    this.delCalls.push(keys);
    let count = 0;
    for (const key of keys) {
      if (this.kv.delete(key)) count += 1;
    }
    return count;
  }

  async incr(key: string): Promise<number> {
    this.incrCalls.push(key);
    const current = Number.parseInt(this.kv.get(key) ?? "0", 10);
    const next = current + 1;
    this.kv.set(key, String(next));
    return next;
  }

  async publish(channel: string, message: string): Promise<number> {
    this.published.push({ channel, message });
    return 1;
  }

  async quit(): Promise<string> {
    this.quitCalled = true;
    return "OK";
  }
}

describe("PgRedisAuthStore", () => {
  it("persists org nodes, resolves lineage from root to leaf, and detects cycles", async () => {
    const db = new FakePgExecutor();
    const redis = new FakeRedisClient();
    const store = new PgRedisAuthStore({ db, redis });

    await store.upsertOrgNode({ id: "org_company", name: "Company", type: "company", parent_id: null });
    await store.upsertOrgNode({ id: "org_mall", name: "Mall", type: "platform", parent_id: "org_company" });
    await store.upsertOrgNode({
      id: "u_manager",
      name: "Manager",
      type: "user",
      parent_id: "org_mall",
      legacy_roles: ["mall_store_manager"],
    });

    const node = await store.getOrgNode("u_manager");
    expect(node?.legacy_roles).toEqual(["mall_store_manager"]);

    const allNodes = await store.listOrgNodes();
    expect(allNodes.map((n) => n.id)).toEqual(["org_company", "org_mall", "u_manager"]);

    const lineage = await store.getLineage("u_manager");
    expect(lineage.map((n) => n.id)).toEqual(["org_company", "org_mall", "u_manager"]);

    // Introduce a cycle and verify guard
    await store.upsertOrgNode({ id: "org_company", name: "Company", type: "company", parent_id: "u_manager" });
    await expect(store.getLineage("u_manager")).rejects.toThrow(/Cycle detected/);
  });

  it("supports grant CRUD and filtered SQL queries", async () => {
    const db = new FakePgExecutor();
    const redis = new FakeRedisClient();
    const store = new PgRedisAuthStore({ db, redis });

    const g1: Grant = {
      grant_id: "g_1",
      org_node_id: "u_manager",
      module_id: "mall.orders.detail",
      actions: ["read"],
      site_ids: ["site_001"],
      granted_by: "admin",
      granted_at: "2026-12-22T00:00:00.000Z",
    };
    const g2: Grant = {
      grant_id: "g_2",
      org_node_id: "u_manager",
      module_id: "mall.orders.refund",
      actions: ["stage"],
      site_ids: ["site_001", "site_002"],
      granted_by: "admin",
      granted_at: "2026-12-22T00:01:00.000Z",
    };

    await store.addGrant(g1);
    await store.addGrant(g2);

    expect(await store.getGrant("g_1")).toEqual(g1);
    expect(await store.listGrants({ org_node_id: "u_manager", module_id: "mall.orders.refund" })).toEqual([g2]);

    const deleted = await store.deleteGrant("g_1");
    expect(deleted).toEqual(g1);
    expect(await store.getGrant("g_1")).toBeUndefined();
  });

  it("reads policy epoch from Redis hot path, backfills from PG on miss, increments both, and publishes policy events", async () => {
    const db = new FakePgExecutor();
    const redis = new FakeRedisClient();
    const store = new PgRedisAuthStore({ db, redis });

    db.policyEpochs.set("u_manager", 3);

    // Cold Redis -> reads PG and backfills Redis
    const initialPe = await store.getPolicyEpoch("u_manager");
    expect(initialPe).toBe(3);
    expect(redis.kv.get(`${POLICY_EPOCH_KEY_PREFIX}u_manager`)).toBe("3");

    const queriesBeforeHit = db.queries.length;
    // Hot Redis hit -> should not hit PG
    expect(await store.getPolicyEpoch("u_manager")).toBe(3);
    expect(db.queries.length).toBe(queriesBeforeHit);

    // Increment updates PG source of truth, INCRs Redis, and publishes event
    const nextPe = await store.incrementPolicyEpoch("u_manager");
    expect(nextPe).toBe(4);
    expect(db.policyEpochs.get("u_manager")).toBe(4);
    expect(redis.kv.get(`${POLICY_EPOCH_KEY_PREFIX}u_manager`)).toBe("4");
    expect(redis.incrCalls).toContain(`${POLICY_EPOCH_KEY_PREFIX}u_manager`);

    expect(redis.published).toHaveLength(1);
    expect(redis.published[0]?.channel).toBe(POLICY_EVENTS_CHANNEL);
    expect(JSON.parse(redis.published[0]!.message)).toMatchObject({
      type: "policy_epoch_incremented",
      user_id: "u_manager",
      policy_epoch: 4,
    });

    // If Redis was cold/flushed while PG is at 4, increment reconciles Redis to 5
    redis.kv.clear();
    const reconciledPe = await store.incrementPolicyEpoch("u_manager");
    expect(reconciledPe).toBe(5);
    expect(redis.kv.get(`${POLICY_EPOCH_KEY_PREFIX}u_manager`)).toBe("5");
  });

  it("caches kill switches in Redis, invalidates on add/delete, and publishes policy events", async () => {
    const db = new FakePgExecutor();
    const redis = new FakeRedisClient();
    const store = new PgRedisAuthStore({ db, redis });

    const rule: KillSwitchRule = {
      rule_id: "ks_1",
      scope_type: "module",
      target_id: "mall.orders.refund",
      mode: "readonly",
      reason: "incident_123",
      created_by: "ops_admin",
      created_at: "2026-12-22T01:00:00.000Z",
    };

    // Prime empty cache
    expect(await store.listKillSwitches()).toEqual([]);
    expect(redis.kv.get(KILL_SWITCHES_CACHE_KEY)).toBe("[]");

    // Add invalidates cache and publishes event
    await store.addKillSwitch(rule);
    expect(redis.kv.has(KILL_SWITCHES_CACHE_KEY)).toBe(false);
    expect(redis.published).toHaveLength(1);
    expect(JSON.parse(redis.published[0]!.message)).toMatchObject({
      type: "kill_switch_added",
      rule_id: "ks_1",
      target_id: "mall.orders.refund",
      mode: "readonly",
    });

    // List populates cache from PG, second list hits cache
    expect(await store.listKillSwitches()).toEqual([rule]);
    const queriesAfterPopulate = db.queries.length;
    expect(await store.listKillSwitches()).toEqual([rule]);
    expect(db.queries.length).toBe(queriesAfterPopulate);

    // Delete invalidates cache and publishes event
    const deleted = await store.deleteKillSwitch("ks_1");
    expect(deleted).toEqual(rule);
    expect(redis.kv.has(KILL_SWITCHES_CACHE_KEY)).toBe(false);
    expect(redis.published).toHaveLength(2);
    expect(JSON.parse(redis.published[1]!.message)).toMatchObject({
      type: "kill_switch_deleted",
      rule_id: "ks_1",
    });
  });

  it("persists audit records with indexed columns and supports limited listing", async () => {
    const db = new FakePgExecutor();
    const redis = new FakeRedisClient();
    const store = new PgRedisAuthStore({ db, redis });

    const r1: AuditRecord = {
      audit_id: "aud_1",
      event_type: "grant_changed",
      actor_id: "admin",
      site_id: "site_001",
      target_id: "g_1",
      timestamp: "2026-12-22T00:00:01.000Z",
      detail: { module_id: "mall.orders.refund", business_object_key: "ORD-1001" },
    };
    const r2: AuditRecord = {
      audit_id: "aud_2",
      event_type: "kill_switch_changed",
      actor_id: "admin",
      target_id: "ks_1",
      timestamp: "2026-12-22T00:00:02.000Z",
      detail: { mode: "disabled" },
    };

    await store.appendAudit(r1);
    await store.appendAudit(r2);

    expect(db.audits[0]?.module_id).toBe("mall.orders.refund");
    expect(db.audits[0]?.business_object_key).toBe("ORD-1001");
    expect(await store.listAudits()).toEqual([r1, r2]);
    expect(await store.listAudits(1)).toEqual([r2]);

    await store.close();
    expect(db.ended).toBe(true);
    expect(redis.quitCalled).toBe(true);
  });
});
