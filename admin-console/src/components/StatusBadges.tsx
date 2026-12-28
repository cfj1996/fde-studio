import type {
  AuditOutcome,
  CircuitBreakerState,
  DownstreamAuthMode,
  HubEnvironment,
  PermissionHealthStatus,
} from '../api/types';
import { useI18n, type TranslationKey } from '../i18n';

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
  const { t } = useI18n();
  if (state === 'closed') {
    return <span className="badge badge-ok">{t('badge.cb.closed')}</span>;
  }
  if (state === 'half_open') {
    return <span className="badge badge-warn">{t('badge.cb.halfOpen')}</span>;
  }
  return <span className="badge badge-danger">{t('badge.cb.open')}</span>;
}

export function PermissionHealthBadge({ status }: { status: PermissionHealthStatus }) {
  const { t } = useI18n();
  if (status === 'healthy') {
    return <span className="badge badge-ok">{t('badge.perm.healthy')}</span>;
  }
  return <span className="badge badge-danger">{t('badge.perm.degraded')}</span>;
}

export function AuthModeBadge({ mode }: { mode: DownstreamAuthMode }) {
  const { t } = useI18n();
  const labelMap: Record<DownstreamAuthMode, string> = {
    oauth_obo: t('badge.auth.oauthObo'),
    hub_signed_header: t('badge.auth.signedHeader'),
    service_account: t('badge.auth.serviceAccount'),
  };
  return <span className="badge badge-info">{labelMap[mode]}</span>;
}

export function OutcomeBadge({ outcome }: { outcome: AuditOutcome }) {
  const { t } = useI18n();
  const key = `badge.outcome.${outcome}` as TranslationKey;
  switch (outcome) {
    case 'committed':
    case 'unlocked':
    case 'key_rotated':
    case 'submission_approved':
    case 'knowledge_hot_edited':
      return <span className="badge badge-ok">{t(key)}</span>;
    case 'manual_review':
    case 'blocked_cel':
      return <span className="badge badge-warn">{t(key)}</span>;
    case 'denied_permission':
    case 'kill_switched':
    case 'revoked':
    case 'submission_rejected':
      return <span className="badge badge-danger">{t(key)}</span>;
  }
}
