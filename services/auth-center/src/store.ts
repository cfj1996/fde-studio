import type { AuditRecord, Grant, KillSwitchRule, ScopeAction } from "@fde/protocol";

export type OrgNodeType = "company" | "bu" | "platform" | "team" | "user";

export interface OrgNode {
  id: string;
  name: string;
  type: OrgNodeType;
  parent_id: string | null;
  /** Legacy business system roles shown as reference only during grant review. */
  legacy_roles?: string[];
}

export interface GrantFilter {
  org_node_id?: string;
  module_id?: string;
}

/**
 * Persistent storage adapter interface (designed for PostgreSQL in production).
 */
export interface PersistentAuthStore {
  getOrgNode(id: string): Promise<OrgNode | undefined>;
  listOrgNodes(): Promise<OrgNode[]>;
  upsertOrgNode(node: OrgNode): Promise<OrgNode>;
  /** Returns lineage ordered from root down to the node itself: [root, ..., self]. */
  getLineage(nodeId: string): Promise<OrgNode[]>;

  listGrants(filter?: GrantFilter): Promise<Grant[]>;
  getGrant(grantId: string): Promise<Grant | undefined>;
  addGrant(grant: Grant): Promise<Grant>;
  deleteGrant(grantId: string): Promise<Grant | undefined>;

  appendAudit(record: AuditRecord): Promise<AuditRecord>;
  listAudits(limit?: number): Promise<AuditRecord[]>;
}

/**
 * Real-time control-plane store interface (designed for Redis in production).
 */
export interface RealtimePolicyStore {
  getPolicyEpoch(userId: string): Promise<number>;
  incrementPolicyEpoch(userId: string): Promise<number>;

  listKillSwitches(): Promise<KillSwitchRule[]>;
  getKillSwitch(ruleId: string): Promise<KillSwitchRule | undefined>;
  addKillSwitch(rule: KillSwitchRule): Promise<KillSwitchRule>;
  deleteKillSwitch(ruleId: string): Promise<KillSwitchRule | undefined>;
}

/**
 * Unified storage interface for Auth Center combining persistent (PostgreSQL)
 * and real-time control-plane (Redis) operations.
 */
export interface AuthStore extends PersistentAuthStore, RealtimePolicyStore {}

export interface InMemoryAuthStoreOptions {
  seed?: boolean;
}

const DEFAULT_SEED_TIME = "2026-12-22T00:00:00.000Z";

const DEFAULT_MALL_MODULES: ReadonlyArray<{ module_id: string; actions: ScopeAction[] }> = [
  { module_id: "mall.orders.detail", actions: ["read"] },
  { module_id: "mall.orders.refund-options", actions: ["read"] },
  { module_id: "mall.orders.refund", actions: ["stage"] },
  { module_id: "mall.orders.after-sale-detail", actions: ["read"] },
];

function cloneGrant(grant: Grant): Grant {
  return {
    ...grant,
    actions: [...grant.actions],
    site_ids: [...grant.site_ids],
  };
}

function cloneOrgNode(node: OrgNode): OrgNode {
  return {
    ...node,
    ...(node.legacy_roles ? { legacy_roles: [...node.legacy_roles] } : {}),
  };
}

export class InMemoryAuthStore implements AuthStore {
  private readonly orgNodes = new Map<string, OrgNode>();
  private readonly grants = new Map<string, Grant>();
  private readonly policyEpochs = new Map<string, number>();
  private readonly killSwitches = new Map<string, KillSwitchRule>();
  private readonly audits: AuditRecord[] = [];

  constructor(options: InMemoryAuthStoreOptions = {}) {
    if (options.seed !== false) {
      this.seedDefaultMallOrgTree();
    }
  }

  seedDefaultMallOrgTree(): void {
    const nodes: OrgNode[] = [
      { id: "org_company", name: "Company", type: "company", parent_id: null },
      { id: "org_bu_retail", name: "Retail BU", type: "bu", parent_id: "org_company" },
      { id: "org_mall", name: "Mall Platform", type: "platform", parent_id: "org_bu_retail" },
      { id: "team_ops", name: "Mall Operations Team", type: "team", parent_id: "org_mall" },
      {
        id: "u_manager",
        name: "Store Manager",
        type: "user",
        parent_id: "team_ops",
        legacy_roles: ["mall_store_manager", "mall_refund_operator"],
      },
      {
        id: "u_clerk",
        name: "Store Clerk",
        type: "user",
        parent_id: "team_ops",
        legacy_roles: ["mall_store_clerk"],
      },
    ];

    for (const node of nodes) {
      this.orgNodes.set(node.id, cloneOrgNode(node));
    }

    // Seed cascading grants from company -> bu -> platform -> team -> u_manager
    const fullMallNodes = ["org_company", "org_bu_retail", "org_mall", "team_ops", "u_manager"];
    const mallSites = ["site_001", "site_002"];

    for (const orgNodeId of fullMallNodes) {
      for (const mod of DEFAULT_MALL_MODULES) {
        const grantId = `seed_${orgNodeId}_${mod.module_id}`;
        this.grants.set(grantId, {
          grant_id: grantId,
          org_node_id: orgNodeId,
          module_id: mod.module_id,
          actions: [...mod.actions],
          site_ids: [...mallSites],
          granted_by: "system_seed",
          granted_at: DEFAULT_SEED_TIME,
        });
      }
    }

    // u_clerk has only mall.orders.detail:read on ["site_001"]
    this.grants.set("seed_u_clerk_mall.orders.detail", {
      grant_id: "seed_u_clerk_mall.orders.detail",
      org_node_id: "u_clerk",
      module_id: "mall.orders.detail",
      actions: ["read"],
      site_ids: ["site_001"],
      granted_by: "system_seed",
      granted_at: DEFAULT_SEED_TIME,
    });
  }

  async getOrgNode(id: string): Promise<OrgNode | undefined> {
    const node = this.orgNodes.get(id);
    return node ? cloneOrgNode(node) : undefined;
  }

  async listOrgNodes(): Promise<OrgNode[]> {
    return Array.from(this.orgNodes.values(), cloneOrgNode);
  }

  async upsertOrgNode(node: OrgNode): Promise<OrgNode> {
    const copy = cloneOrgNode(node);
    this.orgNodes.set(copy.id, copy);
    return cloneOrgNode(copy);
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
      const node = this.orgNodes.get(currentId);
      if (!node) {
        break;
      }
      lineage.push(cloneOrgNode(node));
      currentId = node.parent_id;
    }

    return lineage.reverse();
  }

  async listGrants(filter?: GrantFilter): Promise<Grant[]> {
    const result: Grant[] = [];
    for (const grant of this.grants.values()) {
      if (filter?.org_node_id && grant.org_node_id !== filter.org_node_id) {
        continue;
      }
      if (filter?.module_id && grant.module_id !== filter.module_id) {
        continue;
      }
      result.push(cloneGrant(grant));
    }
    return result;
  }

  async getGrant(grantId: string): Promise<Grant | undefined> {
    const grant = this.grants.get(grantId);
    return grant ? cloneGrant(grant) : undefined;
  }

  async addGrant(grant: Grant): Promise<Grant> {
    const copy = cloneGrant(grant);
    this.grants.set(copy.grant_id, copy);
    return cloneGrant(copy);
  }

  async deleteGrant(grantId: string): Promise<Grant | undefined> {
    const existing = this.grants.get(grantId);
    if (!existing) {
      return undefined;
    }
    this.grants.delete(grantId);
    return cloneGrant(existing);
  }

  async getPolicyEpoch(userId: string): Promise<number> {
    return this.policyEpochs.get(userId) ?? 0;
  }

  async incrementPolicyEpoch(userId: string): Promise<number> {
    const next = (this.policyEpochs.get(userId) ?? 0) + 1;
    this.policyEpochs.set(userId, next);
    return next;
  }

  async listKillSwitches(): Promise<KillSwitchRule[]> {
    return Array.from(this.killSwitches.values(), (rule) => ({ ...rule }));
  }

  async getKillSwitch(ruleId: string): Promise<KillSwitchRule | undefined> {
    const rule = this.killSwitches.get(ruleId);
    return rule ? { ...rule } : undefined;
  }

  async addKillSwitch(rule: KillSwitchRule): Promise<KillSwitchRule> {
    const copy = { ...rule };
    this.killSwitches.set(copy.rule_id, copy);
    return { ...copy };
  }

  async deleteKillSwitch(ruleId: string): Promise<KillSwitchRule | undefined> {
    const existing = this.killSwitches.get(ruleId);
    if (!existing) {
      return undefined;
    }
    this.killSwitches.delete(ruleId);
    return { ...existing };
  }

  async appendAudit(record: AuditRecord): Promise<AuditRecord> {
    const copy: AuditRecord = {
      ...record,
      detail: { ...record.detail },
    };
    this.audits.push(copy);
    return { ...copy, detail: { ...copy.detail } };
  }

  async listAudits(limit?: number): Promise<AuditRecord[]> {
    const slice = typeof limit === "number" && limit >= 0 ? this.audits.slice(-limit) : this.audits;
    return slice.map((r) => ({ ...r, detail: { ...r.detail } }));
  }
}
