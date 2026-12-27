import type {
  EnvMatchCheckResult,
  EnvMismatchDetail,
  HubEnvironment,
  PendingPackReleaseDTO,
} from './types';

export class ControlApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ControlApiError';
    this.status = status;
    this.code = code;
  }
}

/**
 * Physical environment lock pre-check: every connector binding in a pack release
 * must match the target Enterprise Hub environment (`connector.env == hub.env`).
 */
export function evaluateEnvMatch(
  release: PendingPackReleaseDTO,
  hubEnv: HubEnvironment,
): EnvMatchCheckResult {
  const mismatches: EnvMismatchDetail[] = release.connectorBindings
    .filter((binding) => binding.requiredEnv !== hubEnv)
    .map((binding) => ({
      connectorId: binding.connectorId,
      connectorEnv: binding.requiredEnv,
      hubEnv,
    }));

  if (mismatches.length > 0) {
    return {
      matched: false,
      hubEnv,
      mismatches,
      errorCode: 'ErrEnvMismatch',
    };
  }

  return {
    matched: true,
    hubEnv,
    mismatches: [],
  };
}

const FORMAL_SEMVER_RE =
  /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/;

/**
 * Validates formal Semver versions assigned during Admin Console submission approval.
 * Explicitly rejects empty strings and the Studio draft sentinel (`0.0.0-draft`).
 */
export function isValidFormalSemver(version: string): boolean {
  const trimmed = version.trim();
  if (!trimmed || trimmed === '0.0.0-draft' || trimmed.startsWith('0.0.0-draft')) {
    return false;
  }
  return FORMAL_SEMVER_RE.test(trimmed);
}

