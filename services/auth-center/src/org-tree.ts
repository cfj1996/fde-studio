import { formatScope, type Grant, type KillSwitchRule, type ScopeAction } from "@fde/protocol";
import type { AuthStore } from "./store.js";

/**
 * Internal permission index:
 * module_id -> (action -> Set<site_id>)
 */
export type PermissionMatrix = Map<string, Map<ScopeAction, Set<string>>>;

export interface EffectiveModulePermission {
  module_id: string;
  actions: ScopeAction[];
  site_ids: string[];
}

export interface ComputeEffectiveOptions {
  /** Whether to subtract active kill-switch rules. Defaults to true. */
  applyKillSwitches?: boolean;
}

export interface DelegationValidationResult {
  allowed: boolean;
  reason?: string;
}

export interface EffectiveSiteScopesResult {
  scopes: string[];
  siteIds: string[];
  blockedByKillSwitch: KillSwitchRule[];
}

function addTriple(
  matrix: PermissionMatrix,
  moduleId: string,
  action: ScopeAction,
  siteId: string,
): void {
  let actionMap = matrix.get(moduleId);
  if (!actionMap) {
    actionMap = new Map();
    matrix.set(moduleId, actionMap);
  }
  let sites = actionMap.get(action);
  if (!sites) {
    sites = new Set();
    actionMap.set(action, sites);
  }
  sites.add(siteId);
}

function buildNodeGrantMatrix(grants: Grant[]): PermissionMatrix {
  const matrix: PermissionMatrix = new Map();
  for (const grant of grants) {
    for (const action of grant.actions) {
      for (const siteId of grant.site_ids) {
        addTriple(matrix, grant.module_id, action, siteId);
      }
    }
  }
  return matrix;
}

function intersectMatrices(a: PermissionMatrix, b: PermissionMatrix): PermissionMatrix {
  const result: PermissionMatrix = new Map();
  for (const [moduleId, aActions] of a.entries()) {
    const bActions = b.get(moduleId);
    if (!bActions) continue;
    for (const [action, aSites] of aActions.entries()) {
      const bSites = bActions.get(action);
      if (!bSites) continue;
      for (const siteId of aSites) {
        if (bSites.has(siteId)) {
          addTriple(result, moduleId, action, siteId);
        }
      }
    }
  }
  return result;
}

export function isKillSwitchMatching(
  rule: KillSwitchRule,
  moduleId: string,
  siteId: string,
): boolean {
  switch (rule.scope_type) {
    case "system":
      return moduleId.startsWith(`${rule.target_id}.`);
    case "module":
      return moduleId === rule.target_id;
    case "site":
      return siteId === rule.target_id;
  }
}

export function isActionBlockedByKillSwitch(
  rule: KillSwitchRule,
  moduleId: string,
  action: ScopeAction,
  siteId: string,
): boolean {
  if (!isKillSwitchMatching(rule, moduleId, siteId)) {
    return false;
  }
  if (rule.mode === "disabled") {
    return true;
  }
  // readonly blocks write actions (stage, approve) while allowing read
  return action !== "read";
}

export function findBlockingKillSwitch(
  rules: readonly KillSwitchRule[],
  moduleId: string,
  action: ScopeAction,
  siteId: string,
): KillSwitchRule | undefined {
  return rules.find((rule) => isActionBlockedByKillSwitch(rule, moduleId, action, siteId));
}

function applyKillSwitchesToMatrix(
  matrix: PermissionMatrix,
  rules: readonly KillSwitchRule[],
): PermissionMatrix {
  if (rules.length === 0) {
    return matrix;
  }
  const filtered: PermissionMatrix = new Map();
  for (const [moduleId, actions] of matrix.entries()) {
    for (const [action, sites] of actions.entries()) {
      for (const siteId of sites) {
        if (!findBlockingKillSwitch(rules, moduleId, action, siteId)) {
          addTriple(filtered, moduleId, action, siteId);
        }
      }
    }
  }
  return filtered;
}

/**
 * Computes cascading effective permissions for a node:
 * effective = self ∩ all_ancestors − revoked − kill_switches
 */
export async function computeEffectivePermissionMatrix(
  store: AuthStore,
  nodeId: string,
  options: ComputeEffectiveOptions = {},
): Promise<PermissionMatrix> {
  const lineage = await store.getLineage(nodeId);
  if (lineage.length === 0) {
    return new Map();
  }

  let effective: PermissionMatrix | null = null;
  for (const node of lineage) {
    const nodeGrants = await store.listGrants({ org_node_id: node.id });
    const nodeMatrix = buildNodeGrantMatrix(nodeGrants);
    effective = effective === null ? nodeMatrix : intersectMatrices(effective, nodeMatrix);
    if (effective.size === 0) {
      return effective;
    }
  }

  const result = effective ?? new Map();
  if (options.applyKillSwitches !== false) {
    const killSwitches = await store.listKillSwitches();
    return applyKillSwitchesToMatrix(result, killSwitches);
  }
  return result;
}

export function matrixHasPermission(
  matrix: PermissionMatrix,
  moduleId: string,
  action: ScopeAction,
  siteId: string,
): boolean {
  return matrix.get(moduleId)?.get(action)?.has(siteId) ?? false;
}

export async function hasEffectivePermission(
  store: AuthStore,
  nodeId: string,
  moduleId: string,
  action: ScopeAction,
  siteId: string,
  options: ComputeEffectiveOptions = {},
): Promise<boolean> {
  const matrix = await computeEffectivePermissionMatrix(store, nodeId, options);
  return matrixHasPermission(matrix, moduleId, action, siteId);
}

/**
 * Enforces cascading delegation bound:
 * A non-root node may only be granted (module_id, action, site_id) triples
 * that its parent holds in its structural effective permissions (self ∩ ancestors).
 */
export async function validateDelegationBound(
  store: AuthStore,
  grant: Pick<Grant, "org_node_id" | "module_id" | "actions" | "site_ids">,
): Promise<DelegationValidationResult> {
  const node = await store.getOrgNode(grant.org_node_id);
  if (!node) {
    return {
      allowed: false,
      reason: `Org node not found: ${grant.org_node_id}`,
    };
  }

  if (node.parent_id === null) {
    return { allowed: true };
  }

  const parentEffective = await computeEffectivePermissionMatrix(store, node.parent_id, {
    applyKillSwitches: false,
  });

  for (const action of grant.actions) {
    for (const siteId of grant.site_ids) {
      if (!matrixHasPermission(parentEffective, grant.module_id, action, siteId)) {
        return {
          allowed: false,
          reason: `Parent node '${node.parent_id}' does not hold '${grant.module_id}:${action}' on site '${siteId}'`,
        };
      }
    }
  }

  return { allowed: true };
}

/**
 * Computes agent-callable scopes (`read` and `stage` only, never `approve`)
 * for a user on a target system (`aud`) and active `siteId`.
 */
export async function getEffectiveScopesForSite(
  store: AuthStore,
  userId: string,
  systemId: string,
  siteId: string,
): Promise<EffectiveSiteScopesResult> {
  const structural = await computeEffectivePermissionMatrix(store, userId, {
    applyKillSwitches: false,
  });
  const killSwitches = await store.listKillSwitches();
  const effective = applyKillSwitchesToMatrix(structural, killSwitches);

  const siteIdSet = new Set<string>();
  const scopes: string[] = [];
  const blockedMap = new Map<string, KillSwitchRule>();

  for (const [moduleId, actions] of effective.entries()) {
    if (!moduleId.startsWith(`${systemId}.`)) continue;
    for (const [action, sites] of actions.entries()) {
      if (action === "approve") continue;
      for (const s of sites) {
        siteIdSet.add(s);
      }
      if (sites.has(siteId)) {
        scopes.push(formatScope(moduleId, action));
      }
    }
  }

  // Record any kill switches that blocked structural permissions on this system/site
  for (const [moduleId, actions] of structural.entries()) {
    if (!moduleId.startsWith(`${systemId}.`)) continue;
    for (const [action, sites] of actions.entries()) {
      if (action === "approve") continue;
      if (sites.has(siteId)) {
        const blocker = findBlockingKillSwitch(killSwitches, moduleId, action, siteId);
        if (blocker) {
          blockedMap.set(blocker.rule_id, blocker);
        }
      }
    }
  }

  scopes.sort();
  return {
    scopes,
    siteIds: Array.from(siteIdSet).sort(),
    blockedByKillSwitch: Array.from(blockedMap.values()),
  };
}
