import { useState } from 'react';
import { AlertTriangle, X } from 'lucide-react';
import { useI18n } from '../i18n';

export interface ConfirmModalProps {
  open: boolean;
  title: string;
  message: string;
  confirmLabel?: string;
  cancelLabel?: string;
  tone?: 'primary' | 'danger';
  requireReason?: boolean;
  reasonPlaceholder?: string;
  onConfirm: (reason?: string) => void;
  onCancel: () => void;
}

export function ConfirmModal({
  open,
  title,
  message,
  confirmLabel,
  cancelLabel,
  tone = 'primary',
  requireReason = false,
  reasonPlaceholder,
  onConfirm,
  onCancel,
}: ConfirmModalProps) {
  const { t } = useI18n();
  const [reason, setReason] = useState('');

  if (!open) return null;

  const canConfirm = !requireReason || reason.trim().length > 0;
  const resolvedConfirmLabel = confirmLabel ?? t('common.confirm');
  const resolvedCancelLabel = cancelLabel ?? t('common.cancel');
  const resolvedPlaceholder = reasonPlaceholder ?? t('confirmModal.reasonPlaceholder');

  return (
    <div
      className="fde-modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={title}
      onClick={(e) => {
        if (e.target === e.currentTarget) onCancel();
      }}
    >
      <div className="fde-modal">
        <div
          className="fde-row-between"
          style={{ padding: '14px 16px', borderBottom: '1px solid var(--fde-border)' }}
        >
          <div className="fde-row">
            {tone === 'danger' && <AlertTriangle size={16} color="var(--fde-danger)" />}
            <h3 style={{ margin: 0, fontSize: 15 }}>{title}</h3>
          </div>
          <button
            type="button"
            className="fde-btn fde-btn-ghost fde-btn-sm"
            aria-label={t('confirmModal.closeAria')}
            onClick={onCancel}
          >
            <X size={15} />
          </button>
        </div>
        <div style={{ padding: 16 }} className="fde-stack">
          <p style={{ margin: 0, fontSize: 13, color: 'var(--fde-text-secondary)' }}>{message}</p>
          {requireReason && (
            <label className="fde-stack" style={{ gap: 4 }}>
              <span style={{ fontSize: 12, fontWeight: 600 }}>{t('confirmModal.reasonLabel')}</span>
              <textarea
                className="fde-textarea"
                rows={3}
                placeholder={resolvedPlaceholder}
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </label>
          )}
        </div>
        <div
          className="fde-row"
          style={{
            justifyContent: 'flex-end',
            padding: '12px 16px',
            borderTop: '1px solid var(--fde-border)',
            background: 'var(--fde-surface-subtle)',
          }}
        >
          <button type="button" className="fde-btn" onClick={onCancel}>
            {resolvedCancelLabel}
          </button>
          <button
            type="button"
            className={`fde-btn ${tone === 'danger' ? 'fde-btn-danger' : 'fde-btn-primary'}`}
            disabled={!canConfirm}
            onClick={() => {
              onConfirm(requireReason ? reason.trim() : undefined);
              setReason('');
            }}
          >
            {resolvedConfirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}
