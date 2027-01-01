import { X } from 'lucide-react';
import { InboxPanel, type InboxPanelProps } from './InboxPanel';

export interface InboxDrawerProps extends InboxPanelProps {
  open: boolean;
  onClose: () => void;
}

export function InboxDrawer({ open, onClose, ...panelProps }: InboxDrawerProps) {
  if (!open) return null;
  return (
    <div
      className="biz-inbox-overlay"
      role="dialog"
      aria-modal="true"
      aria-label="待办审批抽屉"
      data-testid="inbox-drawer"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="biz-inbox-drawer">
        <div className="biz-inbox-header">
          <strong>待办审批与草稿收件箱</strong>
          <button
            type="button"
            className="biz-btn-secondary"
            onClick={onClose}
            aria-label="关闭待办抽屉"
            data-testid="inbox-drawer-close"
          >
            <X size={14} aria-hidden="true" />
            <span>关闭</span>
          </button>
        </div>
        <InboxPanel {...panelProps} />
      </div>
    </div>
  );
}
