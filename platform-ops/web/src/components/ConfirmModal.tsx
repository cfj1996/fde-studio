import { AlertTriangle } from 'lucide-react';
import { useI18n } from '../i18n';

interface ConfirmModalProps {
  open: boolean;
  title: string;
  description: string;
  confirmLabel: string;
  cancelLabel?: string;
  tone?: 'danger' | 'warning' | 'primary';
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

export function ConfirmModal({
  open,
  title,
  description,
  confirmLabel,
  cancelLabel,
  tone = 'danger',
  busy = false,
  onConfirm,
  onCancel,
}: ConfirmModalProps) {
  const { t } = useI18n();
  if (!open) return null;

  const btnClass =
    tone === 'danger'
      ? 'btn-danger'
      : tone === 'warning'
        ? 'btn-warning'
        : 'btn-primary';

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-labelledby="confirm-modal-title">
      <div className="modal-panel">
        <div className="modal-header">
          <h3 id="confirm-modal-title" className="card-title">
            <AlertTriangle size={18} color={tone === 'danger' ? '#dc2626' : '#d97706'} />
            <span>{title}</span>
          </h3>
        </div>
        <div className="modal-body">{description}</div>
        <div className="modal-footer">
          <button type="button" className="btn btn-secondary" onClick={onCancel} disabled={busy}>
            {cancelLabel ?? t('common.cancel')}
          </button>
          <button
            type="button"
            className={`btn ${btnClass}`}
            onClick={onConfirm}
            disabled={busy}
          >
            {busy ? t('common.executing') : confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}
