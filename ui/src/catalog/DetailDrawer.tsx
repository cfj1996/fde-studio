import React, { useEffect } from 'react';
import { X } from 'lucide-react';
import { useI18n } from '../i18n';

export interface DetailDrawerProps {
  open: boolean;
  title: string;
  subtitle?: string;
  onClose: () => void;
  footer?: React.ReactNode;
  children: React.ReactNode;
}

export function DetailDrawer({ open, title, subtitle, onClose, footer, children }: DetailDrawerProps) {
  const { t } = useI18n();
  useEffect(() => {
    if (!open) return;
    const handleKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', handleKey);
    return () => window.removeEventListener('keydown', handleKey);
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div
      className="fde-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={title}
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="fde-drawer">
        <div
          className="fde-row-between"
          style={{ padding: '14px 18px', borderBottom: '1px solid var(--fde-border)' }}
        >
          <div>
            <h3 style={{ margin: 0, fontSize: 16 }}>{title}</h3>
            {subtitle && <div className="fde-muted">{subtitle}</div>}
          </div>
          <button
            type="button"
            className="fde-btn fde-btn-ghost fde-btn-sm"
            aria-label={t('detailDrawer.closeAria')}
            onClick={onClose}
          >
            <X size={16} />
          </button>
        </div>
        <div style={{ flex: 1, overflowY: 'auto', padding: 18 }}>{children}</div>
        {footer && (
          <div style={{ padding: '12px 18px', borderTop: '1px solid var(--fde-border)' }}>
            {footer}
          </div>
        )}
      </div>
    </div>
  );
}
