import { AlertOctagon, CheckCircle2, Clock, ShieldAlert, XCircle } from 'lucide-react';
import type { TimelineStep } from '../types/a2ui';
import { useI18n } from '../i18n';
import { Badge, type BadgeTone } from './Badge';

export interface StatusTimelineProps {
  title?: string;
  steps: TimelineStep[];
}

function statusTone(status: TimelineStep['status']): BadgeTone {
  switch (status) {
    case 'completed':
      return 'success';
    case 'active':
      return 'info';
    case 'blocked':
      return 'danger';
    case 'manual_review':
      return 'warning';
    case 'failed':
      return 'danger';
    default:
      return 'neutral';
  }
}

export function StatusTimeline({ title, steps }: StatusTimelineProps) {
  const { t } = useI18n();
  const resolvedTitle = title !== undefined ? title : t('statusTimeline.defaultTitle');
  return (
    <div className="fde-card" data-testid="status-timeline">
      {resolvedTitle && (
        <div className="fde-card-header">
          <h4 className="fde-card-title">{resolvedTitle}</h4>
        </div>
      )}
      <ol
        style={{
          listStyle: 'none',
          margin: 0,
          padding: 0,
          display: 'flex',
          flexDirection: 'column',
          gap: 12,
        }}
      >
        {steps.map((step, index) => {
          const tone = statusTone(step.status);
          const labelKey =
            step.status === 'manual_review' ? 'status.manual_review_short' : `status.${step.status}`;
          const Icon =
            step.status === 'completed'
              ? CheckCircle2
              : step.status === 'manual_review'
                ? ShieldAlert
                : step.status === 'blocked'
                  ? AlertOctagon
                  : step.status === 'failed'
                    ? XCircle
                    : Clock;

          const iconColor =
            step.status === 'completed'
              ? 'var(--fde-success)'
              : step.status === 'active'
                ? 'var(--fde-primary)'
                : step.status === 'manual_review'
                  ? 'var(--fde-warning)'
                  : step.status === 'blocked' || step.status === 'failed'
                    ? 'var(--fde-danger)'
                    : 'var(--fde-text-muted)';

          return (
            <li
              key={step.id}
              style={{
                display: 'flex',
                gap: 12,
                position: 'relative',
                paddingBottom: index < steps.length - 1 ? 10 : 0,
                borderBottom: index < steps.length - 1 ? '1px dashed var(--fde-border)' : 'none',
              }}
            >
              <div style={{ color: iconColor, marginTop: 2, flexShrink: 0 }} aria-hidden="true">
                <Icon size={17} />
              </div>
              <div style={{ flex: 1, minWidth: 0 }}>
                <div className="fde-row-between">
                  <span style={{ fontWeight: 600, fontSize: 13 }}>{step.label}</span>
                  <Badge tone={tone}>{t(labelKey)}</Badge>
                </div>
                <div className="fde-row" style={{ marginTop: 2 }}>
                  {step.actor && <span className="fde-muted">{t('statusTimeline.actor', { actor: step.actor })}</span>}
                  {step.timestamp && <span className="fde-muted">· {step.timestamp}</span>}
                </div>
                {step.detail && (
                  <div style={{ fontSize: 12, color: 'var(--fde-text-secondary)', marginTop: 4 }}>
                    {step.detail}
                  </div>
                )}
              </div>
            </li>
          );
        })}
      </ol>
    </div>
  );
}
