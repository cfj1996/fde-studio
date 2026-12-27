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
