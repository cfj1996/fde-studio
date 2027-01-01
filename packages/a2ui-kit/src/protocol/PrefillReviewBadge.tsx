import React from 'react';

export interface PrefillReviewBadgeProps {
  label?: string;
  confidence?: number;
  onConfirmReviewed?: () => void;
}

export const PrefillReviewBadge: React.FC<PrefillReviewBadgeProps> = ({
  label = 'AI 预填待核对',
  confidence,
  onConfirmReviewed,
}) => {
  const pct =
    typeof confidence === 'number' && Number.isFinite(confidence)
      ? Math.round(confidence * 100)
      : undefined;

  return (
    <span className="a2ui-prefill-badge" data-testid="prefill-review-badge">
      <span>
        ✦ {label}
        {pct !== undefined ? ` (${pct}%)` : ''}
      </span>
      {onConfirmReviewed && (
        <button
          type="button"
          className="a2ui-prefill-confirm-btn"
          aria-label="已核对"
          onClick={onConfirmReviewed}
        >
          已核对
        </button>
      )}
    </span>
  );
};
