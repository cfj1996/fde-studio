/**
 * Unified non-secret metadata persistence bridge for FDE Studio.
 * - In Tauri desktop runtime: persists atomically to OS AppData JSON via `studio_load_app_state` / `studio_save_app_state`.
 * - In browser/Vitest fallback: falls back cleanly to localStorage.
 */

import type {
  BizPackProjectSummary,
  McpServerConfig,
  ProjectEnvironmentProfile,
} from '../bizPackStudioTypes';

export type StudioInvokeFn = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

export interface PersistedEnvEntry {
  environments: ProjectEnvironmentProfile[];
  activeEnvId: string;
}

export interface StudioAppStateSnapshot {
  projects: BizPackProjectSummary[];
  environments: Record<string, PersistedEnvEntry>;
  mcpServers: Record<string, McpServerConfig[]>;
}

const PROJECTS_KEY = 'fde_studio_bizpack_projects_v1';
const ENVS_KEY = 'fde_studio_bizpack_envs_v1';
const MCP_KEY = 'fde_studio_mcp_servers_v1';

let cachedState: StudioAppStateSnapshot = {
  projects: [],
  environments: {},
  mcpServers: {},
};
let boundTauriInvoke: StudioInvokeFn | null = null;
let hydratedFromTauri = false;

export function isTauriDesktopRuntime(): boolean {
  return typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window;
}

export function bindStudioAppStateInvoke(invokeFn: StudioInvokeFn | null): void {
  boundTauriInvoke = invokeFn;
  if (!invokeFn) {
    hydratedFromTauri = false;
  }
}

export async function hydrateStudioAppState(invokeFn?: StudioInvokeFn | null): Promise<StudioAppStateSnapshot> {
  const runner = invokeFn ?? boundTauriInvoke;
  if (runner) {
    boundTauriInvoke = runner;
    try {
      const loaded = await runner<Partial<StudioAppStateSnapshot>>('studio_load_app_state');
      cachedState = {
        projects: Array.isArray(loaded?.projects) ? loaded.projects : [],
        environments: loaded?.environments && typeof loaded.environments === 'object' ? loaded.environments : {},
        mcpServers: loaded?.mcpServers && typeof loaded.mcpServers === 'object' ? loaded.mcpServers : {},
      };
      hydratedFromTauri = true;
      return structuredClone(cachedState);
    } catch {
      // Fall back to localStorage only if Tauri command fails unexpectedly
    }
  }
  return readLocalStorageSnapshot();
}

function readLocalStorageSnapshot(): StudioAppStateSnapshot {
  if (typeof window === 'undefined' || !window.localStorage) {
    return { projects: [], environments: {}, mcpServers: {} };
  }
  const parse = <T>(key: string, fallback: T): T => {
    try {
      const raw = window.localStorage.getItem(key);
      return raw ? (JSON.parse(raw) as T) : fallback;
    } catch {
      return fallback;
    }
  };
  return {
    projects: parse<BizPackProjectSummary[]>(PROJECTS_KEY, []),
    environments: parse<Record<string, PersistedEnvEntry>>(ENVS_KEY, {}),
    mcpServers: parse<Record<string, McpServerConfig[]>>(MCP_KEY, {}),
  };
}

function flushToTauri(): void {
  if (!boundTauriInvoke) return;
  void boundTauriInvoke('studio_save_app_state', { state: cachedState }).catch(() => {
    // Non-fatal; caller retains in-memory state
  });
}

export function loadAppProjects(): BizPackProjectSummary[] {
  if (hydratedFromTauri) return structuredClone(cachedState.projects);
  return readLocalStorageSnapshot().projects;
}

export function saveAppProjects(projects: BizPackProjectSummary[]): void {
  cachedState = { ...cachedState, projects: structuredClone(projects) };
  if (boundTauriInvoke) {
    flushToTauri();
    return;
  }
  if (typeof window !== 'undefined' && window.localStorage) {
    try { window.localStorage.setItem(PROJECTS_KEY, JSON.stringify(projects)); } catch { /* ignore */ }
  }
}

export function loadAppEnvironments(): Record<string, PersistedEnvEntry> {
  if (hydratedFromTauri) return structuredClone(cachedState.environments);
  return readLocalStorageSnapshot().environments;
}

export function saveAppEnvironments(environments: Record<string, PersistedEnvEntry>): void {
  cachedState = { ...cachedState, environments: structuredClone(environments) };
  if (boundTauriInvoke) {
    flushToTauri();
    return;
  }
  if (typeof window !== 'undefined' && window.localStorage) {
    try { window.localStorage.setItem(ENVS_KEY, JSON.stringify(environments)); } catch { /* ignore */ }
  }
}

export function loadAppMcpServers(packDir: string): McpServerConfig[] {
  const map = hydratedFromTauri ? cachedState.mcpServers : readLocalStorageSnapshot().mcpServers;
  return Array.isArray(map?.[packDir]) ? structuredClone(map[packDir]) : [];
}

export function saveAppMcpServers(packDir: string, servers: McpServerConfig[]): void {
  const base = hydratedFromTauri ? { ...cachedState.mcpServers } : { ...readLocalStorageSnapshot().mcpServers };
  base[packDir] = structuredClone(servers);
  cachedState = { ...cachedState, mcpServers: base };
  if (boundTauriInvoke) {
    flushToTauri();
    return;
  }
  if (typeof window !== 'undefined' && window.localStorage) {
    try { window.localStorage.setItem(MCP_KEY, JSON.stringify(base)); } catch { /* ignore */ }
  }
}
