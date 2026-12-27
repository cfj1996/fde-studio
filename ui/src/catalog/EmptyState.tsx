import React from 'react';
import { Inbox } from 'lucide-react';

export interface EmptyStateProps {
  title: string;
  description?: string;
  icon?: React.ReactNode;
  actionLabel?: string;
  onAction?: () => void;
}

export function EmptyState({ title, description, icon, actionLabel, onAction }: EmptyStateProps) {
  return (
    <div
      className="fde-card"
      style={{
        textAlign: 'center',
        padding: '32px 20px',
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        gap: 8,
      }}
    >
      <div style={{ color: 'var(--fde-text-muted)' }} aria-hidden="true">
        {icon ?? <Inbox size={28} />}
      </div>
      <div style={{ fontWeight: 600, fontSize: 14 }}>{title}</div>
      {description && (
        <div className="fde-muted" style={{ maxWidth: 420 }}>
          {description}
        </div>
      )}
      {actionLabel && onAction && (
        <button type="button" className="fde-btn fde-btn-primary fde-btn-sm" onClick={onAction} style={{ marginTop: 6 }}>
          {actionLabel}
        </button>
      )}
    </div>
  );
}
