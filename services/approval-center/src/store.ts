import type { AuditRecord, ChangePlan } from "@fde/protocol";

export interface StoredChange {
  plan: ChangePlan;
  approvalToken: string;
  tokenConsumed: boolean;
  dispatched: boolean;
}

export interface ObjectLockResult {
  acquired: boolean;
  holderChangeId?: string;
}

/**
 * Storage adapter interface for Approval Center combining persistent
 * change plans / audit records (PostgreSQL) and distributed object locks (Redis).
 */
export interface ApprovalStore {
  getChange(changeId: string): Promise<StoredChange | undefined>;
  saveChange(change: StoredChange): Promise<StoredChange>;

  acquireObjectLock(
    businessObjectKey: string,
    changeId: string,
    ttlSeconds?: number,
  ): Promise<ObjectLockResult>;
  releaseObjectLock(businessObjectKey: string, changeId: string): Promise<boolean>;
  getObjectLock(businessObjectKey: string): Promise<string | undefined>;

  appendAudit(record: AuditRecord): Promise<AuditRecord>;
  listAudits(limit?: number): Promise<AuditRecord[]>;
}

function cloneStoredChange(change: StoredChange): StoredChange {
  return {
    plan: {
      ...change.plan,
      arguments: structuredClone(change.plan.arguments),
      upstream_context: structuredClone(change.plan.upstream_context),
      readback: change.plan.readback ? structuredClone(change.plan.readback) : null,
    },
    approvalToken: change.approvalToken,
    tokenConsumed: change.tokenConsumed,
    dispatched: change.dispatched,
  };
}

function cloneAuditRecord(record: AuditRecord): AuditRecord {
  return {
    ...record,
    detail: structuredClone(record.detail),
  };
}

interface InMemoryLockEntry {
  changeId: string;
  expiresAtMs?: number;
}

export class InMemoryApprovalStore implements ApprovalStore {
  private readonly changes = new Map<string, StoredChange>();
  private readonly locks = new Map<string, InMemoryLockEntry>();
  private readonly audits: AuditRecord[] = [];

  async getChange(changeId: string): Promise<StoredChange | undefined> {
    const existing = this.changes.get(changeId);
    return existing ? cloneStoredChange(existing) : undefined;
  }

  async saveChange(change: StoredChange): Promise<StoredChange> {
    const copy = cloneStoredChange(change);
    this.changes.set(copy.plan.change_id, copy);
    return cloneStoredChange(copy);
  }

  private getActiveLock(businessObjectKey: string): InMemoryLockEntry | undefined {
    const entry = this.locks.get(businessObjectKey);
    if (!entry) return undefined;
    if (entry.expiresAtMs !== undefined && Date.now() >= entry.expiresAtMs) {
      this.locks.delete(businessObjectKey);
      return undefined;
    }
    return entry;
  }

  async acquireObjectLock(
    businessObjectKey: string,
    changeId: string,
    ttlSeconds?: number,
  ): Promise<ObjectLockResult> {
    const existing = this.getActiveLock(businessObjectKey);
    if (existing) {
      return {
        acquired: false,
        holderChangeId: existing.changeId,
      };
    }

    const expiresAtMs =
      typeof ttlSeconds === "number" && ttlSeconds > 0
        ? Date.now() + ttlSeconds * 1000
        : undefined;
    this.locks.set(businessObjectKey, { changeId, expiresAtMs });
    return {
      acquired: true,
      holderChangeId: changeId,
    };
  }

  async releaseObjectLock(businessObjectKey: string, changeId: string): Promise<boolean> {
    const existing = this.getActiveLock(businessObjectKey);
    if (!existing || existing.changeId !== changeId) {
      return false;
    }
    this.locks.delete(businessObjectKey);
    return true;
  }

  async getObjectLock(businessObjectKey: string): Promise<string | undefined> {
    return this.getActiveLock(businessObjectKey)?.changeId;
  }

  async appendAudit(record: AuditRecord): Promise<AuditRecord> {
    const copy = cloneAuditRecord(record);
    this.audits.push(copy);
    return cloneAuditRecord(copy);
  }

  async listAudits(limit?: number): Promise<AuditRecord[]> {
    const slice =
      typeof limit === "number" && limit >= 0
        ? limit === 0
          ? []
          : this.audits.slice(-limit)
        : this.audits;
    return slice.map(cloneAuditRecord);
  }
}
