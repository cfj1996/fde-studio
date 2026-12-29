import React from 'react';
import { CapabilityWorkbench, type CapabilityWorkbenchProps } from './CapabilityWorkbench';

export interface CapabilityDetailDrawerProps extends CapabilityWorkbenchProps {
  open: boolean;
  onClose: () => void;
}

/**
 * Light-themed Slide-Over Technical Detail Drawer (Agent-First Studio):
 * Opens when clicking any enrolled capability in the Left Sidebar without hijacking center Agent chat.
 */
export const CapabilityDetailDrawer: React.FC<CapabilityDetailDrawerProps> = ({
  open,
  onClose,
  ...workbenchProps
}) => {
  if (!open) return null;

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={`技术细节抽屉 · ${workbenchProps.title}`}
      data-testid="capability-detail-drawer"
      className="studio-light-surface"
      style={{
        position: 'fixed',
        inset: 0,
        zIndex: 55,
        background: 'rgba(15, 23, 42, 0.35)',
        display: 'flex',
        justifyContent: 'flex-end',
      }}
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: 'min(820px, 92vw)',
          height: '100vh',
          background: '#ffffff',
          color: '#0f172a',
          display: 'flex',
          flexDirection: 'column',
          boxShadow: '-12px 0 36px rgba(15, 23, 42, 0.18)',
        }}
      >
        <header
          style={{
            padding: '10px 16px',
            borderBottom: '1px solid #e2e8f0',
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            background: '#f8fafc',
          }}
        >
          <strong style={{ fontSize: 14, color: '#0f172a' }}>
            ⚙️ 能力技术细节 · {workbenchProps.title}
          </strong>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="close-capability-detail-drawer-btn"
            onClick={onClose}
          >
            关闭
          </button>
        </header>
        <div style={{ flex: 1, overflowY: 'auto', background: '#ffffff' }}>
          <CapabilityWorkbench {...workbenchProps} />
        </div>
      </div>
    </div>
  );
};
