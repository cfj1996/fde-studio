import React from 'react';
import type { EvidenceTier, RuntimeReceiptView } from '../../types/workbench/ir';

export interface EvidenceUpgradeCardProps {
  evidenceTier: EvidenceTier;
  upstreamStale?: boolean;
  receipt?: RuntimeReceiptView | null;
}

const TIER_META: Record<EvidenceTier, { label: string; color: string }> = {
  source_confirmed: { label: '源码/契约已确认 (source_confirmed)', color: '#64748b' },
  runtime_validated: { label: '真机已验真 (runtime_validated)', color: '#16a34a' },
  stale: { label: '上游变更待复核 (stale)', color: '#d97706' },
  blocked: { label: '安全阻断 (blocked)', color: '#dc2626' },
};

/**
 * Read-only objective evidence status card (Spec Kit 006 · T048 · FR-006).
 * Strictly provides NO manual-click promotion button — only RuntimeReceiptView promotes tier.
 */
export const EvidenceUpgradeCard: React.FC<EvidenceUpgradeCardProps> = ({
  evidenceTier,
  upstreamStale = false,
  receipt,
}) => {
  const meta = TIER_META[evidenceTier];
  return (
    <section
      aria-label="运行态证据等级"
      data-testid="evidence-upgrade-card"
      style={{
        border: `1px solid ${meta.color}`,
        borderRadius: 10,
        padding: 10,
        display: 'flex',
        flexDirection: 'column',
        gap: 6,
        fontSize: 12,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <strong style={{ color: meta.color }} data-testid="evidence-tier-badge">
          {meta.label}
        </strong>
        {upstreamStale && (
          <span data-testid="evidence-stale-badge" style={{ color: '#d97706', fontWeight: 600 }}>
            上游契约已漂移
          </span>
        )}
      </div>
      {receipt ? (
        <div data-testid="evidence-receipt-details" className="small muted">
          <div>回执 ID: {receipt.receiptId} · 环境: {receipt.env}</div>
          <div>
            回读匹配: {receipt.readbackMatched ? '通过' : '未通过'}
            {receipt.matchedFields.length > 0 ? ` (${receipt.matchedFields.join(', ')})` : ''}
          </div>
          <div>时间: {receipt.validatedAt}</div>
        </div>
      ) : (
        <div className="small muted">
          尚未生成真机验真回执。禁止手工点亮，请在下方通过白名单测试环境实跑签发回执。
        </div>
      )}
    </section>
  );
};
