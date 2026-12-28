import { useI18n } from '../i18n';
import { Badge } from './Badge';

export interface FooterAction {
  id: string;
  label: string;
  variant?: 'primary' | 'secondary' | 'danger' | 'ghost';
  disabled?: boolean;
  onClick: () => void;
}

export interface ActionFooterProps {
  version?: number;
  dirtyCount?: number;
  statusNote?: string;
  blockedReason?: string;
  actions: FooterAction[];
}

export function ActionFooter({
  version,
  dirtyCount = 0,
  statusNote,
  blockedReason,
  actions,
}: ActionFooterProps) {
  const { t } = useI18n();
  return (
    <div
      className="fde-card"
      style={{
        position: 'sticky',
        bottom: 8,
        zIndex: 20,
        padding: '10px 14px',
        boxShadow: 'var(--fde-shadow-md)',
      }}
    >
      <div className="fde-row-between">
        <div className="fde-row">
          {typeof version === 'number' && <Badge tone="neutral">v{version}</Badge>}
          {dirtyCount > 0 ? (
            <Badge tone="warning">{t('actionFooter.unsavedChanges', { count: dirtyCount })}</Badge>
          ) : (
            <Badge tone="success">{t('actionFooter.inSync')}</Badge>
          )}
          {blockedReason && <Badge tone="danger">{blockedReason}</Badge>}
          {statusNote && <span className="fde-muted">{statusNote}</span>}
        </div>
        <div className="fde-row">
          {actions.map((act) => {
            const cls =
              act.variant === 'primary'
                ? 'fde-btn fde-btn-primary'
                : act.variant === 'danger'
                  ? 'fde-btn fde-btn-danger'
                  : act.variant === 'ghost'
                    ? 'fde-btn fde-btn-ghost'
                    : 'fde-btn';
            return (
              <button
                key={act.id}
                type="button"
                className={cls}
                disabled={act.disabled}
                onClick={act.onClick}
              >
                {act.label}
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}
