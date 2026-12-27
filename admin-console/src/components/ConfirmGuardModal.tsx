import { useState, type ReactNode } from 'react';
import { AlertTriangle, X } from 'lucide-react';

export interface ConfirmGuardModalProps {
  open: boolean;
  title: string;
  description: string;
  severity?: 'danger' | 'warn';
  confirmLabel: string;
  requireReason?: boolean;
  reasonLabel?: string;
  reasonPlaceholder?: string;
  requireConfirmPhrase?: string;
  extraContent?: ReactNode;
  submitting?: boolean;
  onCancel: () => void;
  onConfirm: (reason: string) => void | Promise<void>;
}

export function ConfirmGuardModal({
  open,
  title,
  description,
  severity = 'danger',
  confirmLabel,
  requireReason = false,
  reasonLabel = 'Audit Reason (recorded in immutable log)',
  reasonPlaceholder = 'Enter incident ticket or operational justification...',
  requireConfirmPhrase,
  extraContent,
  submitting = false,
  onCancel,
  onConfirm,
}: ConfirmGuardModalProps) {
  const [reason, setReason] = useState('');
  const [phraseInput, setPhraseInput] = useState('');

  if (!open) return null;

  const reasonSatisfied = !requireReason || reason.trim().length >= 3;
  const phraseSatisfied =
    !requireConfirmPhrase || phraseInput.trim() === requireConfirmPhrase;
  const canConfirm = reasonSatisfied && phraseSatisfied && !submitting;

  const handleConfirm = async () => {
    if (!canConfirm) return;
    await onConfirm(reason.trim());
    setReason('');
    setPhraseInput('');
  };

  const handleClose = () => {
    setReason('');
    setPhraseInput('');
    onCancel();
  };

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label={title}>
      <div className="modal-panel">
        <div className="modal-header">
          <h2 style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <AlertTriangle
              size={18}
              color={severity === 'danger' ? '#dc2626' : '#d97706'}
            />
            {title}
          </h2>
          <button
            type="button"
            className="btn btn-sm"
            onClick={handleClose}
            aria-label="Close confirmation dialog"
          >
            <X size={14} />
          </button>
        </div>

        <div className="modal-body">
          <div className={`callout ${severity === 'danger' ? 'callout-danger' : 'callout-warn'}`}>
            <div>{description}</div>
          </div>

          {extraContent}

          {requireReason && (
            <div className="form-field">
              <label htmlFor="confirm-guard-reason">{reasonLabel}</label>
              <input
                id="confirm-guard-reason"
                className="input"
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                placeholder={reasonPlaceholder}
              />
            </div>
          )}

          {requireConfirmPhrase && (
            <div className="form-field">
              <label htmlFor="confirm-guard-phrase">
                Type <code className="mono">{requireConfirmPhrase}</code> to confirm
              </label>
              <input
                id="confirm-guard-phrase"
                className="input mono"
                value={phraseInput}
                onChange={(e) => setPhraseInput(e.target.value)}
                placeholder={requireConfirmPhrase}
              />
            </div>
          )}
        </div>

        <div className="modal-footer">
          <button type="button" className="btn" onClick={handleClose} disabled={submitting}>
            Cancel
          </button>
          <button
            type="button"
            className={`btn ${severity === 'danger' ? 'btn-danger' : 'btn-warn'}`}
            onClick={handleConfirm}
            disabled={!canConfirm}
          >
            {submitting ? 'Applying...' : confirmLabel}
          </button>
        </div>
      </div>
    </div>
  );
}
