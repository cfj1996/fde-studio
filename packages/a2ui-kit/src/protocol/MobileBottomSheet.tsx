import React, { useEffect, useRef } from 'react';

export interface MobileBottomSheetProps {
  open: boolean;
  title?: string;
  subtitle?: string;
  maxHeight?: string;
  closeOnBackdrop?: boolean;
  footer?: React.ReactNode;
  onClose: () => void;
  children: React.ReactNode;
}

const DRAG_DISMISS_THRESHOLD_PX = 64;

export const MobileBottomSheet: React.FC<MobileBottomSheetProps> = ({
  open,
  title,
  subtitle,
  maxHeight = '88dvh',
  closeOnBackdrop = true,
  footer,
  onClose,
  children,
}) => {
  const touchStartY = useRef<number | null>(null);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  if (!open) return null;

  const handleTouchStart = (e: React.TouchEvent) => {
    touchStartY.current = e.touches[0]?.clientY ?? null;
  };

  const handleTouchEnd = (e: React.TouchEvent) => {
    if (touchStartY.current === null) return;
    const endY = e.changedTouches[0]?.clientY ?? touchStartY.current;
    const delta = endY - touchStartY.current;
    touchStartY.current = null;
    if (delta >= DRAG_DISMISS_THRESHOLD_PX) {
      onClose();
    }
  };

  return (
    <div
      className="a2ui-sheet-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={title || '底部抽屉'}
      data-testid="mobile-bottom-sheet"
      onClick={(e) => {
        if (closeOnBackdrop && e.target === e.currentTarget) {
          onClose();
        }
      }}
    >
      <div className="a2ui-sheet-panel" style={{ maxHeight }}>
        <div
          className="a2ui-sheet-handle-bar"
          onTouchStart={handleTouchStart}
          onTouchEnd={handleTouchEnd}
        >
          <span className="a2ui-sheet-handle" aria-hidden="true" />
        </div>

        {(title || subtitle) && (
          <header className="a2ui-sheet-header">
            <div>
              {title && <h4 className="a2ui-protocol-title">{title}</h4>}
              {subtitle && <div className="a2ui-protocol-sub">{subtitle}</div>}
            </div>
            <button
              type="button"
              className="a2ui-btn-mini"
              aria-label="关闭"
              onClick={onClose}
            >
              ×
            </button>
          </header>
        )}

        <div className="a2ui-sheet-body">{children}</div>

        {footer && <footer className="a2ui-sheet-footer">{footer}</footer>}
      </div>
    </div>
  );
};
