import type { ReactNode } from 'react';
import { BellRing, Layers, MessageSquarePlus, Pin } from 'lucide-react';

export interface TimelineTopBarProps {
  activeContextLabel?: string | null;
  pendingApprovalCount: number;
  activeDraftCount: number;
  hasActiveForm: boolean;
  mobile: boolean;
  busy?: boolean;
  utilitySlot?: ReactNode;
  onOpenInbox: () => void;
  onStartNewTopic: () => void;
  onOpenFormSheet: () => void;
}

export function TimelineTopBar({
  activeContextLabel,
  pendingApprovalCount,
  activeDraftCount,
  hasActiveForm,
  mobile,
  busy = false,
  utilitySlot,
  onOpenInbox,
  onStartNewTopic,
  onOpenFormSheet,
}: TimelineTopBarProps) {
  return (
    <header className="biz-topbar biz-topbar-sticky" data-testid="biz-agent-topbar">
      <div className="biz-topbar-left">
        <span className="biz-pack-name">FDE 业务助理</span>
        {activeContextLabel && (
          <span className="biz-meta-tag" data-testid="active-context-chip">
            {activeContextLabel}
          </span>
        )}
        <button
          type="button"
          className={`biz-inbox-capsule${pendingApprovalCount > 0 ? ' has-pending' : ''}`}
          onClick={onOpenInbox}
          data-testid="inbox-capsule-btn"
          aria-label="打开待办审批与草稿抽屉"
        >
          {pendingApprovalCount > 0 ? (
            <BellRing size={13} aria-hidden="true" />
          ) : (
            <Pin size={13} aria-hidden="true" />
          )}
          <span>
            📌 {pendingApprovalCount} 待审批 · {activeDraftCount} 草稿
          </span>
        </button>
      </div>

      <div className="biz-topbar-right">
        <button
          type="button"
          className="biz-btn-secondary"
          disabled={busy}
          onClick={onStartNewTopic}
          data-testid="new-topic-btn"
        >
          <MessageSquarePlus size={14} aria-hidden="true" />
          <span>开启新话题</span>
        </button>

        {mobile && hasActiveForm && (
          <button
            type="button"
            className="biz-btn-secondary"
            onClick={onOpenFormSheet}
            data-testid="open-mobile-form-btn"
          >
            <Layers size={14} aria-hidden="true" />
            <span>打开草稿表单</span>
          </button>
        )}

        {utilitySlot && (
          <>
            <span className="biz-topbar-divider" aria-hidden="true" />
            {utilitySlot}
          </>
        )}
      </div>
    </header>
  );
}
