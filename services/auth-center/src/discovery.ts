import { formatScope, type AgentCallableAction, type ModuleMeta } from "@fde/protocol";
import {
  computeEffectivePermissionMatrix,
  findBlockingKillSwitch,
  matrixHasPermission,
  type PermissionMatrix,
} from "./org-tree.js";
import type { AuthStore } from "./store.js";

export interface ListAccessibleModulesInput {
  userId: string;
  siteId: string;
  modules: readonly ModuleMeta[];
}

export interface AccessibleModuleEntry {
  module: ModuleMeta;
  granted_actions: AgentCallableAction[];
}

export interface DiscoverModulesInput {
  userId: string;
  siteId: string;
  query?: string;
  modules: readonly ModuleMeta[];
}

export interface MatchedModuleEntry {
  module: ModuleMeta;
  granted_actions: AgentCallableAction[];
  authorized_upstreams: ModuleMeta[];
}

export interface DeniedExplainEntry {
  module_id: string;
  title: string;
  missing_scopes: string[];
  reason: string;
  blocked_by_kill_switch?: {
    rule_id: string;
    scope_type: "system" | "module" | "site";
    target_id: string;
    mode: "readonly" | "disabled";
    reason: string;
  };
}

export interface DiscoverModulesResult {
  accessible_modules: AccessibleModuleEntry[];
  matched: MatchedModuleEntry[];
  denied: DeniedExplainEntry[];
}

function getGrantedActionsForModule(
  matrix: PermissionMatrix,
  module: ModuleMeta,
  siteId: string,
): AgentCallableAction[] {
  return module.actions.filter((action) =>
    matrixHasPermission(matrix, module.module_id, action, siteId),
  );
}

function matchesQuery(module: ModuleMeta, rawQuery?: string): boolean {
  const query = rawQuery?.trim().toLowerCase();
  if (!query) {
    return true;
  }

  const moduleId = module.module_id.toLowerCase();
  const title = module.title.toLowerCase();
  if (
    moduleId.includes(query) ||
    query.includes(moduleId) ||
    title.includes(query) ||
    query.includes(title)
  ) {
    return true;
  }

  for (const keyword of module.keywords) {
    const kw = keyword.trim().toLowerCase();
    if (!kw) continue;
    if (query.includes(kw) || kw.includes(query)) {
      return true;
    }
  }

  return false;
}

function resolveAuthorizedUpstreams(
  rootModule: ModuleMeta,
  moduleIndex: Map<string, ModuleMeta>,
  effectiveMatrix: PermissionMatrix,
  siteId: string,
): ModuleMeta[] {
  const result: ModuleMeta[] = [];
  const visited = new Set<string>([rootModule.module_id]);
  const queue: string[] = [...rootModule.upstream];

  while (queue.length > 0) {
    const upstreamId = queue.shift();
    if (!upstreamId || visited.has(upstreamId)) {
      continue;
    }
    visited.add(upstreamId);

    const upstreamMod = moduleIndex.get(upstreamId);
    if (!upstreamMod) {
      continue;
    }

    if (matrixHasPermission(effectiveMatrix, upstreamMod.module_id, "read", siteId)) {
      result.push(upstreamMod);
      for (const nextId of upstreamMod.upstream) {
        if (!visited.has(nextId)) {
          queue.push(nextId);
        }
      }
    }
  }

  return result;
}

/**
 * Permission-first pruning: returns only modules that the user has at least one
 * effective callable action on for the given site.
 */
export async function listAccessibleModules(
  store: AuthStore,
  input: ListAccessibleModulesInput,
): Promise<AccessibleModuleEntry[]> {
  const effectiveMatrix = await computeEffectivePermissionMatrix(store, input.userId, {
    applyKillSwitches: true,
  });

  const accessible: AccessibleModuleEntry[] = [];
  for (const mod of input.modules) {
    const grantedActions = getGrantedActionsForModule(effectiveMatrix, mod, input.siteId);
    if (grantedActions.length > 0) {
      accessible.push({
        module: mod,
        granted_actions: grantedActions,
      });
    }
  }
  return accessible;
}

/**
 * Permission-first module discovery:
 * 1. Prunes catalog by effective permissions (org-tree + site + kill-switches).
 * 2. Matches query against module keywords, title, and module_id.
 * 3. For authorized matches, automatically resolves authorized upstream read modules.
 * 4. For unauthorized matches:
 *    - unauthorized_policy === "explain": returns structured denial reason & missing scopes.
 *    - unauthorized_policy === "hidden": completely omitted (never leaks existence).
 */
export async function discoverModules(
  store: AuthStore,
  input: DiscoverModulesInput,
): Promise<DiscoverModulesResult> {
  const structuralMatrix = await computeEffectivePermissionMatrix(store, input.userId, {
    applyKillSwitches: false,
  });
  const effectiveMatrix = await computeEffectivePermissionMatrix(store, input.userId, {
    applyKillSwitches: true,
  });
  const killSwitches = await store.listKillSwitches();

  const moduleIndex = new Map<string, ModuleMeta>();
  for (const mod of input.modules) {
    moduleIndex.set(mod.module_id, mod);
  }

  const accessible_modules: AccessibleModuleEntry[] = [];
  const matched: MatchedModuleEntry[] = [];
  const denied: DeniedExplainEntry[] = [];

  for (const mod of input.modules) {
    const grantedActions = getGrantedActionsForModule(effectiveMatrix, mod, input.siteId);
    const isAuthorized = grantedActions.length > 0;

    if (isAuthorized) {
      accessible_modules.push({
        module: mod,
        granted_actions: grantedActions,
      });
    }

    if (!matchesQuery(mod, input.query)) {
      continue;
    }

    if (isAuthorized) {
      const authorized_upstreams = resolveAuthorizedUpstreams(
        mod,
        moduleIndex,
        effectiveMatrix,
        input.siteId,
      );
      matched.push({
        module: mod,
        granted_actions: grantedActions,
        authorized_upstreams,
      });
    } else if (mod.unauthorized_policy === "explain") {
      const missingScopes = mod.actions.map((action) => formatScope(mod.module_id, action));

      // Check if the user structurally has permission but was blocked by a kill-switch
      const structurallyAuthorized =
        getGrantedActionsForModule(structuralMatrix, mod, input.siteId).length > 0;
      const blockingRule = structurallyAuthorized
        ? mod.actions
            .map((action) =>
              findBlockingKillSwitch(killSwitches, mod.module_id, action, input.siteId),
            )
            .find((rule) => rule !== undefined)
        : undefined;

      denied.push({
        module_id: mod.module_id,
        title: mod.title,
        missing_scopes: missingScopes,
        reason: blockingRule
          ? `Module '${mod.module_id}' is currently blocked by kill-switch '${blockingRule.rule_id}' (${blockingRule.mode}): ${blockingRule.reason}`
          : `Missing required permission(s) on site '${input.siteId}': ${missingScopes.join(", ")}`,
        ...(blockingRule
          ? {
              blocked_by_kill_switch: {
                rule_id: blockingRule.rule_id,
                scope_type: blockingRule.scope_type,
                target_id: blockingRule.target_id,
                mode: blockingRule.mode,
                reason: blockingRule.reason,
              },
            }
          : {}),
      });
    }
    // unauthorized_policy === "hidden": intentionally omitted
  }

  return {
    accessible_modules,
    matched,
    denied,
  };
}
