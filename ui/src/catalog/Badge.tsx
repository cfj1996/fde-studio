import React from 'react';
import { X } from 'lucide-react';
import { useI18n } from '../i18n';

export type BadgeTone = 'neutral' | 'info' | 'success' | 'warning' | 'danger' | 'purple';

export interface BadgeProps {
  children: React.ReactNode;
  tone?: BadgeTone;
  className?: string;
  title?: string;
}

export function Badge({ children, tone = 'neutral', className = '', title }: BadgeProps) {
  return (
    <span className={`fde-badge fde-badge-${tone} ${className}`.trim()} title={title}>
      {children}
    </span>
  );
}

export interface TagProps extends BadgeProps {
  onRemove?: () => void;
  removeLabel?: string;
}

export function Tag({ children, tone = 'neutral', className = '', onRemove, removeLabel }: TagProps) {
  const { t } = useI18n();
  return (
    <span className={`fde-badge fde-badge-${tone} ${className}`.trim()}>
      <span>{children}</span>
      {onRemove && (
        <button
          type="button"
          onClick={onRemove}
          aria-label={removeLabel ?? t('common.remove')}
          style={{
            border: 'none',
            background: 'transparent',
            padding: 0,
            marginLeft: 2,
            cursor: 'pointer',
            color: 'inherit',
            display: 'inline-flex',
            alignItems: 'center',
          }}
        >
          <X size={11} />
        </button>
      )}
    </span>
  );
}
