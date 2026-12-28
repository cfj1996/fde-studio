import { useState } from 'react';
import { ArrowDown, ArrowUp, GripVertical, Lock } from 'lucide-react';
import type { FloorSlot } from '../types/a2ui';
import { useI18n } from '../i18n';
import { Badge } from './Badge';
import { EmptyState } from './EmptyState';

export interface FloorSlotBoardProps {
  title?: string;
  slots: FloorSlot[];
  /** Stable semantic slotId currently focused (never array index). */
  focusedSlotId?: string | null;
  readOnly?: boolean;
  onFocusSlot?: (slotId: string) => void;
  /** Emits stable source slotId and destination targetSlotId for domain atomic reorder. */
  onReorderSlot?: (slotId: string, targetSlotId: string) => void;
}

export function FloorSlotBoard({
  title,
  slots,
  focusedSlotId,
  readOnly = false,
  onFocusSlot,
  onReorderSlot,
}: FloorSlotBoardProps) {
  const { t } = useI18n();
  const [internalFocus, setInternalFocus] = useState<string | null>(slots[0]?.slotId ?? null);
  const [draggingSlotId, setDraggingSlotId] = useState<string | null>(null);

  const activeFocusId = focusedSlotId !== undefined ? focusedSlotId : internalFocus;

  if (slots.length === 0) {
    return (
      <EmptyState
        title={t('floorSlotBoard.emptyTitle')}
        description={t('floorSlotBoard.emptyDesc')}
      />
    );
  }

  const handleSelect = (slotId: string) => {
    setInternalFocus(slotId);
    onFocusSlot?.(slotId);
  };

  const moveByOffset = (slotId: string, delta: -1 | 1) => {
    const idx = slots.findIndex((s) => s.slotId === slotId);
    const targetIdx = idx + delta;
    if (idx === -1 || targetIdx < 0 || targetIdx >= slots.length) return;
    const targetSlot = slots[targetIdx];
    if (targetSlot) {
      onReorderSlot?.(slotId, targetSlot.slotId);
    }
  };

  return (
    <div className="fde-card" data-testid="floor-slot-board">
      <div className="fde-card-header">
        <div className="fde-row">
          <h4 className="fde-card-title">{title ?? t('floorSlotBoard.defaultTitle')}</h4>
          <Badge tone="neutral">{t('floorSlotBoard.slotsCount', { count: slots.length })}</Badge>
          {activeFocusId && <Badge tone="info">{t('floorSlotBoard.focus', { slotId: activeFocusId })}</Badge>}
        </div>
        {readOnly && <Badge tone="purple">{t('common.frozenReadOnly')}</Badge>}
      </div>

      <div className="fde-stack" style={{ gap: 8 }}>
        {slots.map((slot, index) => {
          const isFocused = activeFocusId === slot.slotId;
          const canMove = !readOnly && !slot.locked && Boolean(onReorderSlot);

          return (
            <div
              key={slot.slotId}
              data-slot-id={slot.slotId}
              data-focused={isFocused}
              draggable={canMove}
              onClick={() => handleSelect(slot.slotId)}
              onDragStart={(e) => {
                if (!canMove) return;
                setDraggingSlotId(slot.slotId);
                e.dataTransfer?.setData('text/plain', slot.slotId);
              }}
              onDragOver={(e) => {
                if (canMove) e.preventDefault();
              }}
              onDrop={(e) => {
                if (!canMove) return;
                e.preventDefault();
                const sourceId = draggingSlotId || e.dataTransfer?.getData('text/plain');
                setDraggingSlotId(null);
                if (sourceId && sourceId !== slot.slotId) {
                  onReorderSlot?.(sourceId, slot.slotId);
                }
              }}
              onDragEnd={() => setDraggingSlotId(null)}
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 12,
                padding: '10px 12px',
                borderRadius: 'var(--fde-radius-sm)',
                border: isFocused ? '2px solid var(--fde-primary)' : '1px solid var(--fde-border)',
                background: isFocused ? 'var(--fde-primary-soft)' : 'var(--fde-surface)',
                cursor: 'pointer',
              }}
            >
              <div className="fde-row" style={{ flex: 1 }}>
                <span style={{ color: 'var(--fde-text-muted)' }} aria-hidden="true">
                  {slot.locked ? <Lock size={14} /> : <GripVertical size={15} />}
                </span>
                <Badge tone="neutral">#{slot.position ?? index + 1}</Badge>
                <div>
                  <div className="fde-row" style={{ gap: 6 }}>
                    <span style={{ fontWeight: 600 }}>{slot.label}</span>
                    <span className="fde-mono fde-muted">{slot.slotId}</span>
                    {slot.badgeText && <Badge tone="purple">{slot.badgeText}</Badge>}
                  </div>
                  <div className="fde-muted">
                    {slot.skuId ? `SKU ${slot.skuId} · ${slot.skuName ?? ''}` : t('floorSlotBoard.unassigned')}
                  </div>
                </div>
              </div>

              {canMove && (
                <div className="fde-row" onClick={(e) => e.stopPropagation()}>
                  <button
                    type="button"
                    className="fde-btn fde-btn-sm"
                    aria-label={t('floorSlotBoard.moveUpAria', { slotId: slot.slotId })}
                    disabled={index === 0}
                    onClick={() => moveByOffset(slot.slotId, -1)}
                  >
                    <ArrowUp size={13} />
                  </button>
                  <button
                    type="button"
                    className="fde-btn fde-btn-sm"
                    aria-label={t('floorSlotBoard.moveDownAria', { slotId: slot.slotId })}
                    disabled={index === slots.length - 1}
                    onClick={() => moveByOffset(slot.slotId, 1)}
                  >
                    <ArrowDown size={13} />
                  </button>
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}
