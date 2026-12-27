import type {
  AuditOutcome,
  CircuitBreakerState,
  DownstreamAuthMode,
  HubEnvironment,
  PermissionHealthStatus,
} from '../api/types';

export function EnvBadge({ env, labelPrefix }: { env: HubEnvironment; labelPrefix?: string }) {
  const cls =
    env === 'prod' ? 'badge-prod' : env === 'staging' ? 'badge-staging' : 'badge-dev';
  return (
    <span className={`badge ${cls}`} data-testid={`env-badge-${env}`}>
      {labelPrefix ? `${labelPrefix}: ` : ''}
      {env.toUpperCase()}
    </span>
  );
}

export function CircuitBreakerBadge({ state }: { state: CircuitBreakerState }) {
  if (state === 'closed') {
    return <span className="badge badge-ok">CB: CLOSED</span>;
  }
  if (state === 'half_open') {
    return <span className="badge badge-warn">CB: HALF-OPEN</span>;
  }
  return <span className="badge badge-danger">CB: OPEN (ISOLATED)</span>;
}

export function PermissionHealthBadge({ status }: { status: PermissionHealthStatus }) {
  if (status === 'healthy') {
    return <span className="badge badge-ok">Fail-Closed: Healthy</span>;
  }
  return <span className="badge badge-danger">Fail-Closed: Degraded (Denied)</span>;
}

export function AuthModeBadge({ mode }: { mode: DownstreamAuthMode }) {
  const labelMap: Record<DownstreamAuthMode, string> = {
    oauth_obo: 'Mode 1 · OAuth OBO',
    hub_signed_header: 'Mode 2 · X-Hub-Sig Header',
    service_account: 'Mode 3 · Service Account',
  };
  return <span className="badge badge-info">{labelMap[mode]}</span>;
}

export function OutcomeBadge({ outcome }: { outcome: AuditOutcome }) {
  switch (outcome) {
    case 'committed':
    case 'unlocked':
    case 'key_rotated':
    case 'submission_approved':
    case 'knowledge_hot_edited':
      return <span className="badge badge-ok">{outcome}</span>;
    case 'manual_review':
    case 'blocked_cel':
      return <span className="badge badge-warn">{outcome}</span>;
    case 'denied_permission':
    case 'kill_switched':
    case 'revoked':
    case 'submission_rejected':
      return <span className="badge badge-danger">{outcome}</span>;
  }
}
