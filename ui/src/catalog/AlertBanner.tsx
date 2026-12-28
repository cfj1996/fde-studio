import React from 'react';
import { AlertCircle, AlertTriangle, CheckCircle2, Info, X } from 'lucide-react';
import { useI18n } from '../i18n';

export type AlertBannerTone = 'info' | 'success' | 'warning' | 'danger';

export interface AlertBannerProps {
  tone?: AlertBannerTone;
  title: string;
  description?: string;
  actionLabel?: string;
  onAction?: () => void;
  onDismiss?: () => void;
  children?: React.ReactNode;
}

const ICONS: Record<AlertBannerTone, React.ComponentType<{ size?: number }>> = {
  info: Info,
  success: CheckCircle2,
  warning: AlertTriangle,
  danger: AlertCircle,
};

export function AlertBanner({
  tone = 'info',
  title,
  description,
  actionLabel,
  onAction,
  onDismiss,
  children,
}: AlertBannerProps) {
  const { t } = useI18n();
  const Icon = ICONS[tone];
  const role = tone === 'danger' || tone === 'warning' ? 'alert' : 'status';

  return (
    <div className={`fde-banner fde-banner-${tone}`} role={role}>
      <div style={{ display: 'flex', gap: 10, alignItems: 'flex-start', flex: 1 }}>
        <span style={{ marginTop: 2, flexShrink: 0 }} aria-hidden="true">
          <Icon size={16} />
        </span>
        <div style={{ flex: 1 }}>
          <div style={{ fontWeight: 600 }}>{title}</div>
          {description && <div style={{ fontSize: 12, marginTop: 2 }}>{description}</div>}
          {children && <div style={{ marginTop: 6 }}>{children}</div>}
        </div>
      </div>
      <div className="fde-row" style={{ flexShrink: 0 }}>
        {actionLabel && onAction && (
          <button type="button" className="fde-btn fde-btn-sm" onClick={onAction}>
            {actionLabel}
          </button>
        )}
        {onDismiss && (
          <button
            type="button"
            className="fde-btn fde-btn-ghost fde-btn-sm"
            onClick={onDismiss}
            aria-label={t('alertBanner.dismiss')}
          >
            <X size={14} />
          </button>
        )}
      </div>
    </div>
  );
}
