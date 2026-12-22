import type { AuditRecord } from "@fde/protocol";
import { describe, expect, it } from "vitest";
import {
  OBJECT_LOCK_KEY_PREFIX,
  PgRedisApprovalStore,
  RELEASE_OBJECT_LOCK_LUA,
  type ApprovalRedisClientLike,
  type SqlQueryExecutor,
  type SqlQueryResult,
} from "../src/pg-redis-store.js";
import { InMemoryApprovalStore, type StoredChange } from "../src/store.js";

class FakeApprovalPgExecutor implements SqlQueryExecutor {
  readonly changes = new Map<string, Record<string, unknown>>();
  readonly locks = new Map<string, { change_id: string; expires_at: string }>();
  readonly audits: Array<AuditRecord & { business_object_key: string | null; module_id: string | null }> = [];
  ended = false;

  async query<Row extends Record<string, unknown> = Record<string, unknown>>(
    text: string,
    values: unknown[] = [],
  ): Promise<SqlQueryResult<Row>> {
    const sql = text.replace(/\s+/g, " ").trim();

    if (sql.startsWith("SELECT change_id") && sql.includes("FROM change_plans WHERE change_id = $1")) {
      const row = this.changes.get(String(values[0]));
      return { rows: row ? ([row] as unknown as Row[]) : [] };
    }

    if (sql.startsWith("INSERT INTO change_plans")) {
      const row: Record<string, unknown> = {
        change_id: String(values[0]),
        module_id: String(values[1]),
        module_version: String(values[2]),
        contract_digest: String(values[3]),
        actor_id: String(values[4]),
        client_id: String(values[5]),
        site_id: String(values[6]),
        business_object_key: String(values[7]),
        status: String(values[8]),
        arguments: JSON.parse(String(values[9])),
        upstream_context: JSON.parse(String(values[10])),
        snapshot_hash: String(values[11]),
        idempotent: Boolean(values[12]),
        approval_url: values[13] === null ? null : String(values[13]),
        expires_at: String(values[14]),
        readback: values[15] === null ? null : JSON.parse(String(values[15])),
        decided_by: values[16] === null ? null : String(values[16]),
        decided_at: values[17] === null ? null : String(values[17]),
        rejection_reason: values[18] === null ? null : String(values[18]),
        approval_token: String(values[19]),
        token_consumed: Boolean(values[20]),
        dispatched: Boolean(values[21]),
      };
      this.changes.set(String(values[0]), row);
      return { rows: [row as unknown as Row] };
    }

    if (sql.startsWith("INSERT INTO business_object_locks")) {
      this.locks.set(String(values[0]), {
        change_id: String(values[1]),
        expires_at: String(values[2]),
      });
      return { rows: [] };
    }

    if (sql.startsWith("DELETE FROM business_object_locks")) {
      const key = String(values[0]);
      const changeId = String(values[1]);
      if (this.locks.get(key)?.change_id === changeId) {
        this.locks.delete(key);
      }
      return { rows: [] };
    }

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

    throw new Error(`Unhandled SQL in FakeApprovalPgExecutor: ${sql}`);
  }

  async end(): Promise<void> {
    this.ended = true;
  }
}

class FakeLockRedisClient implements ApprovalRedisClientLike {
  readonly kv = new Map<string, { value: string; ttlSeconds?: number }>();
  readonly setCalls: Array<{ key: string; value: string; args: Array<string | number> }> = [];
  readonly evalCalls: Array<{ script: string; numkeys: number; args: Array<string | number> }> = [];
  quitCalled = false;

  async get(key: string): Promise<string | null> {
    return this.kv.get(key)?.value ?? null;
  }

  async set(key: string, value: string, ...args: Array<string | number>): Promise<string | null> {
    this.setCalls.push({ key, value, args });
    const hasNx = args.includes("NX");
    if (hasNx && this.kv.has(key)) {
      return null;
    }
    const exIdx = args.indexOf("EX");
    const ttlSeconds = exIdx >= 0 ? Number(args[exIdx + 1]) : undefined;
    this.kv.set(key, { value, ttlSeconds });
    return "OK";
  }

  async eval(script: string, numkeys: number, ...args: Array<string | number>): Promise<number> {
    this.evalCalls.push({ script, numkeys, args });
    if (script === RELEASE_OBJECT_LOCK_LUA && numkeys === 1) {
      const key = String(args[0]);
      const expected = String(args[1]);
      if (this.kv.get(key)?.value === expected) {
        this.kv.delete(key);
        return 1;
      }
      return 0;
    }
    throw new Error(`Unexpected Lua script in FakeLockRedisClient`);
  }

  async quit(): Promise<string> {
    this.quitCalled = true;
    return "OK";
  }
}

function makeSampleStoredChange(overrides?: Partial<StoredChange>): StoredChange {
  return {
    plan: {
      change_id: "chg_test_001",
      module_id: "mall.orders.refund",
      module_version: "1.0.0",
      contract_digest: "sha256:0123456789abcdef",
      actor_id: "u_manager",
      client_id: "studio_desktop",
      site_id: "site_001",
      business_object_key: "ORD-2026-0001",
      status: "awaiting_approval",
      arguments: { order_no: "ORD-2026-0001", refund_mode: "full", refund_amount: 99 },
      upstream_context: { order_detail: { order_no: "ORD-2026-0001" } },
      snapshot_hash: "sha256:fedcba9876543210",
      idempotent: true,
      approval_url: "http://localhost:5173/changes/chg_test_001?token=tok_123",
      expires_at: "2026-12-22T12:00:00.000Z",
      readback: null,
    },
    approvalToken: "tok_123",
    tokenConsumed: false,
    dispatched: false,
    ...overrides,
  };
}

describe("PgRedisApprovalStore", () => {
  it("persists and updates change plans in PostgreSQL", async () => {
    const db = new FakeApprovalPgExecutor();
    const redis = new FakeLockRedisClient();
    const store = new PgRedisApprovalStore({ db, redis });

    const initial = makeSampleStoredChange();
    const saved = await store.saveChange(initial);
    expect(saved).toEqual(initial);
    expect(await store.getChange("chg_test_001")).toEqual(initial);

    const updated: StoredChange = {
      ...initial,
      tokenConsumed: true,
      dispatched: true,
      plan: {
        ...initial.plan,
        status: "applied",
        decided_by: "u_manager",
        decided_at: "2026-12-22T11:55:00.000Z",
        readback: { refund_id: "rf_001", refunded_amount: 99 },
      },
    };
    await store.saveChange(updated);
    expect(await store.getChange("chg_test_001")).toEqual(updated);
    expect(await store.getChange("chg_missing")).toBeUndefined();
  });

  it("enforces Redis NX object lock contention and atomic Lua owner-checked release", async () => {
    const db = new FakeApprovalPgExecutor();
    const redis = new FakeLockRedisClient();
    const store = new PgRedisApprovalStore({ db, redis });

    // First acquisition succeeds with EX + NX
    const first = await store.acquireObjectLock("ORD-2026-0001", "chg_001", 600);
    expect(first).toEqual({ acquired: true, holderChangeId: "chg_001" });
    expect(redis.setCalls[0]).toEqual({
      key: `${OBJECT_LOCK_KEY_PREFIX}ORD-2026-0001`,
      value: "chg_001",
      args: ["EX", 600, "NX"],
    });
    expect(await store.getObjectLock("ORD-2026-0001")).toBe("chg_001");
    expect(db.locks.get("ORD-2026-0001")?.change_id).toBe("chg_001");

    // Second concurrent acquisition is rejected with current holder
    const contested = await store.acquireObjectLock("ORD-2026-0001", "chg_002", 600);
    expect(contested).toEqual({ acquired: false, holderChangeId: "chg_001" });

    // Non-owner cannot release lock via Lua script
    expect(await store.releaseObjectLock("ORD-2026-0001", "chg_002")).toBe(false);
    expect(await store.getObjectLock("ORD-2026-0001")).toBe("chg_001");
    expect(db.locks.has("ORD-2026-0001")).toBe(true);

    // Owner releases lock atomically in Redis and cleans PG table
    expect(await store.releaseObjectLock("ORD-2026-0001", "chg_001")).toBe(true);
    expect(await store.getObjectLock("ORD-2026-0001")).toBeUndefined();
    expect(db.locks.has("ORD-2026-0001")).toBe(false);
    expect(redis.evalCalls).toHaveLength(2);

    // New change can now acquire lock
    const reacquired = await store.acquireObjectLock("ORD-2026-0001", "chg_002", 300);
    expect(reacquired).toEqual({ acquired: true, holderChangeId: "chg_002" });
  });

  it("persists audit records with indexed columns and supports limited listing", async () => {
    const db = new FakeApprovalPgExecutor();
    const redis = new FakeLockRedisClient();
    const store = new PgRedisApprovalStore({ db, redis });

    const a1: AuditRecord = {
      audit_id: "aud_101",
      event_type: "change_staged",
      actor_id: "u_manager",
      client_id: "studio_desktop",
      site_id: "site_001",
      target_id: "chg_test_001",
      timestamp: "2026-12-22T11:50:00.000Z",
      detail: { module_id: "mall.orders.refund", business_object_key: "ORD-2026-0001" },
    };
    const a2: AuditRecord = {
      audit_id: "aud_102",
      event_type: "change_approved",
      actor_id: "u_manager",
      client_id: "studio_desktop",
      site_id: "site_001",
      target_id: "chg_test_001",
      timestamp: "2026-12-22T11:55:00.000Z",
      detail: { module_id: "mall.orders.refund", business_object_key: "ORD-2026-0001" },
    };

    await store.appendAudit(a1);
    await store.appendAudit(a2);

    expect(db.audits[0]?.business_object_key).toBe("ORD-2026-0001");
    expect(db.audits[0]?.module_id).toBe("mall.orders.refund");
    expect(await store.listAudits()).toEqual([a1, a2]);
    expect(await store.listAudits(1)).toEqual([a2]);

    await store.close();
    expect(db.ended).toBe(true);
    expect(redis.quitCalled).toBe(true);
  });
});

describe("InMemoryApprovalStore", () => {
  it("provides matching semantics for changes, locks, and audits", async () => {
    const store = new InMemoryApprovalStore();
    const sample = makeSampleStoredChange();

    await store.saveChange(sample);
    expect(await store.getChange("chg_test_001")).toEqual(sample);

    expect(await store.acquireObjectLock("ORD-1", "chg_1")).toEqual({
      acquired: true,
      holderChangeId: "chg_1",
    });
    expect(await store.acquireObjectLock("ORD-1", "chg_2")).toEqual({
      acquired: false,
      holderChangeId: "chg_1",
    });
    expect(await store.releaseObjectLock("ORD-1", "chg_2")).toBe(false);
    expect(await store.releaseObjectLock("ORD-1", "chg_1")).toBe(true);
    expect(await store.getObjectLock("ORD-1")).toBeUndefined();

    const audit: AuditRecord = {
      audit_id: "aud_mem_1",
      event_type: "change_staged",
      actor_id: "u_manager",
      target_id: "chg_test_001",
      timestamp: "2026-12-22T11:50:00.000Z",
      detail: { business_object_key: "ORD-1" },
    };
    await store.appendAudit(audit);
    expect(await store.listAudits()).toEqual([audit]);
    expect(await store.listAudits(0)).toEqual([]);
  });
});
