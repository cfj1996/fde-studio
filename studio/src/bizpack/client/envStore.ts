/**
 * Per-project multi-environment store (non-secret metadata only; tokens NEVER stored in localStorage).
 * Enforces:
 * 1) Every project has a local environment (`kind === 'local'`) for local testing/simulation.
 * 2) Additional non-local environments (`test` / `staging` / `prod`) can be added/managed freely.
 * 3) Publishing to a `local` environment is hard-blocked.
 */

import type { LocalEnvView, ProjectEnvironmentProfile } from '../bizPackStudioTypes';

const ENVS_STORAGE_KEY = 'fde_studio_bizpack_envs_v1';

interface PersistedEnvEntry {
  environments: ProjectEnvironmentProfile[];
  activeEnvId: string;
}

export function createDefaultLocalEnv(baseUrl = '', name = '本地环境', hasToken = false): ProjectEnvironmentProfile {
  return {
    id: 'env_local',
    name: name.trim() || '本地环境',
    kind: 'local',
    baseUrl: baseUrl.trim(),
    contextDefaults: {},
    hasToken,
    updatedAt: new Date().toISOString(),
  };
}

export function ensureEnvironmentsList(
  raw: ProjectEnvironmentProfile[] | undefined,
  localFallback?: LocalEnvView,
): ProjectEnvironmentProfile[] {
  const list = (raw ?? []).map((e) => ({
    ...e,
    contextDefaults: { ...(e.contextDefaults ?? {}) },
  }));
  const hasLocal = list.some((e) => e.kind === 'local');
  if (!hasLocal) {
    list.unshift({
      id: 'env_local',
      name: '本地环境',
      kind: 'local',
      baseUrl: localFallback?.baseUrl ?? '',
      contextDefaults: { ...(localFallback?.contextDefaults ?? {}) },
      hasToken: Boolean(localFallback?.hasToken),
      updatedAt: localFallback?.updatedAt,
    });
  }
  return list;
}

export function getPublishableEnvironments(environments: ProjectEnvironmentProfile[]): ProjectEnvironmentProfile[] {
  return environments.filter((env) => env.kind !== 'local');
}

export function assertPublishableEnvironment(targetEnv?: ProjectEnvironmentProfile): void {
  if (targetEnv && targetEnv.kind === 'local') {
    throw new Error('本地环境禁止发布，请选择测试/预发/生产等非本地环境');
  }
}

export function loadPersistedEnvMap(): Record<string, PersistedEnvEntry> {
  if (typeof window === 'undefined' || !window.localStorage) return {};
  try {
    const raw = window.localStorage.getItem(ENVS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === 'object' ? (parsed as Record<string, PersistedEnvEntry>) : {};
  } catch {
    return {};
  }
}

export function savePersistedEnvMap(map: Record<string, PersistedEnvEntry>): void {
  if (typeof window === 'undefined' || !window.localStorage) return;
  try {
    // Strip any accidental secret fields before saving non-secret metadata
    const sanitized: Record<string, PersistedEnvEntry> = {};
    for (const [packDir, entry] of Object.entries(map)) {
      sanitized[packDir] = {
        activeEnvId: entry.activeEnvId,
        environments: entry.environments.map((env) => ({
          id: env.id,
          name: env.name,
          kind: env.kind,
          baseUrl: env.baseUrl,
          hubUrl: env.hubUrl,
          authBinding: env.authBinding ? { ...env.authBinding } : undefined,
          contextDefaults: { ...(env.contextDefaults ?? {}) },
          hasToken: Boolean(env.hasToken),
          updatedAt: env.updatedAt,
        })),
      };
    }
    window.localStorage.setItem(ENVS_STORAGE_KEY, JSON.stringify(sanitized));
  } catch { /* ignore storage quota errors */ }
}
