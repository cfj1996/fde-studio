import React, { useState } from 'react';
import type {
  EnrollmentProposalEnvelope,
  FieldVisibility,
  ProposalCapabilityDraft,
} from '../../types/workbench/enrollment';
import { ProposalCapabilityBody } from './ProposalCapabilityBody';
import {
  ProposalCapabilityChecklist,
  type IncludeDecision,
} from './ProposalCapabilityChecklist';

export interface EnrollmentProposalCardProps {
  envelope: EnrollmentProposalEnvelope | null;
  busy?: boolean;
  accepting?: boolean;
  onUndo: () => Promise<void> | void;
  onToggleSplit: (suggestedModuleId: string, accepted: boolean) => Promise<void> | void;
  onToggleInclude: (decisions: IncludeDecision[]) => Promise<void> | void;
  onToggleLock: (capabilityId: string, fieldPath: string, locked: boolean) => Promise<void> | void;
  onChangeVisibility: (capabilityId: string, field: string, visibility: FieldVisibility) => void;
  onConfirmPostReadOnly: (capabilityId: string, confirmed: boolean) => Promise<void> | void;
  onAcceptProposal: () => Promise<void> | void;
}

function formatSourceKind(kind: string): string {
  if (kind === 'code_repo') return '✅前端源码';
  if (kind === 'openapi') return '✅OpenAPI';
  if (kind === 'traffic' || kind === 'har') return '✅流量';
  return `✅${kind}`;
}

function getBlockingReasons(caps: ProposalCapabilityDraft[]): string[] {
  const included = caps.filter((c) => !c.alreadyEnrolled && c.included !== false);
  if (included.length === 0) {
    return ['请至少勾选 1 项要收录的能力'];
  }
  const reasons: string[] = [];
  for (const cap of included) {
    if (cap.writeBlockers.length > 0) reasons.push(`${cap.name}: ${cap.writeBlockers[0]}`);
    if (cap.actionKind === 'mutation' && cap.outputMappings.some((m) => !m.reversible)) {
      reasons.push(`${cap.name}: 存在不可逆写映射`);
    }
    if (cap.requiresPostReadOnlyConfirm && !cap.postReadOnlyConfirmed) {
      reasons.push(`${cap.name}: 待人工确认 POST 只读语义`);
    }
  }
  return reasons;
}

/**
 * Center Panel of Dual-Track Enrollment Drawer (Spec 008):
 * Structured Live Proposal Card (`Draft v1->v2->v3` + Undo), collapsible slug, source fusion,
 * split-out chips, compact scrollable capability checklist, capability body, and Accept CTA.
 */
export const EnrollmentProposalCard: React.FC<EnrollmentProposalCardProps> = ({
  envelope,
  busy = false,
  accepting = false,
  onUndo,
  onToggleSplit,
  onToggleInclude,
  onToggleLock,
  onChangeVisibility,
  onConfirmPostReadOnly,
  onAcceptProposal,
}) => {
  const [slugOpen, setSlugOpen] = useState(false);
  const [selectedCapId, setSelectedCapId] = useState<string>('');

  if (!envelope) {
    return (
      <main
        data-testid="enrollment-proposal-empty"
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          padding: 24,
          color: '#64748b',
          fontSize: 13,
          background: '#ffffff',
        }}
      >
        请在左侧冷底账选择候选业务模块，AI 将在只读沙箱中为您生成结构化收录提案。
      </main>
    );
  }

  const { proposal } = envelope;
  const caps = proposal.capabilities;
  const activeCap =
    caps.find((c) => c.capabilityId === selectedCapId) ??
    caps.find((c) => !c.alreadyEnrolled && c.included !== false) ??
    caps.find((c) => !c.alreadyEnrolled) ??
    caps[0];
  const includedCount = caps.filter((c) => !c.alreadyEnrolled && c.included !== false).length;
  const blockers = getBlockingReasons(caps);
  const canAccept = !busy && !accepting && blockers.length === 0 && includedCount > 0;

  return (
    <main
      aria-label="结构化收录提案"
      data-testid="enrollment-proposal-card"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
        padding: 14,
        overflowY: 'auto',
        background: '#ffffff',
        color: '#0f172a',
        minHeight: 0,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 8 }}>
        <div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <h3 style={{ margin: 0, fontSize: 16 }} data-testid="proposal-module-title">
              {proposal.moduleTitle}
            </h3>
            <span
              data-testid="proposal-revision-badge"
              style={{
                fontSize: 11,
                fontWeight: 700,
                background: '#eff6ff',
                color: '#1d4ed8',
                border: '1px solid #bfdbfe',
                borderRadius: 999,
                padding: '2px 8px',
              }}
            >
              Draft v{envelope.revision}
            </span>
            <span data-testid="proposal-source-fusion" style={{ fontSize: 11.5, color: '#15803d' }}>
              {proposal.sourceKinds.map(formatSourceKind).join(' + ')}
            </span>
          </div>

          <div style={{ marginTop: 4, display: 'flex', alignItems: 'center', gap: 8 }}>
            <button
              type="button"
              data-testid="toggle-slug-btn"
              onClick={() => setSlugOpen((v) => !v)}
              style={{
                background: 'none',
                border: 'none',
                padding: 0,
                fontSize: 11,
                color: '#64748b',
                cursor: 'pointer',
                textDecoration: 'underline',
              }}
            >
              {slugOpen ? '收起技术标识' : '查看技术标识 (slug / objectId)'}
            </button>
            {slugOpen && (
              <span data-testid="proposal-slug-details" className="mono" style={{ fontSize: 11, color: '#475569' }}>
                slug: {proposal.moduleSlug} · object: {proposal.objectId} · pk: {proposal.primaryKey}
              </span>
            )}
          </div>
        </div>

        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="proposal-undo-btn"
          disabled={busy || !envelope.canUndo}
          onClick={() => void onUndo()}
        >
          ↩ 撤销
        </button>
      </div>

      {proposal.splitSuggestions.length > 0 && (
        <div data-testid="proposal-split-chips" style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
          {proposal.splitSuggestions.map((sp) => (
            <button
              key={sp.suggestedModuleId}
              type="button"
              data-testid={`split-chip-${sp.suggestedModuleId}`}
              onClick={() => void onToggleSplit(sp.suggestedModuleId, !sp.accepted)}
              title={sp.reason}
              style={{
                fontSize: 11.5,
                padding: '3px 9px',
                borderRadius: 999,
                border: sp.accepted ? '1px solid #0284c7' : '1px dashed #94a3b8',
                background: sp.accepted ? '#f0f9ff' : '#f8fafc',
                color: sp.accepted ? '#0369a1' : '#475569',
                cursor: 'pointer',
              }}
            >
              ✂ {sp.accepted ? '已拆出' : '建议拆出'}: {sp.title} ({sp.opIds.length})
            </button>
          ))}
        </div>
      )}

      <ProposalCapabilityChecklist
        capabilities={caps}
        selectedCapId={activeCap?.capabilityId ?? ''}
        busy={busy}
        onSelectCap={setSelectedCapId}
        onToggleInclude={onToggleInclude}
      />

      {activeCap && (
        <ProposalCapabilityBody
          cap={activeCap}
          busy={busy}
          onToggleLock={onToggleLock}
          onChangeVisibility={onChangeVisibility}
          onConfirmPostReadOnly={onConfirmPostReadOnly}
        />
      )}

      {(proposal.sharedDependencies.length > 0 || proposal.externalDependencies.length > 0) && (
        <details
          data-testid="proposal-deps-summary"
          style={{ border: '1px solid #e2e8f0', borderRadius: 6, padding: '6px 10px', fontSize: 12, background: '#f8fafc' }}
        >
          <summary style={{ cursor: 'pointer', fontWeight: 600 }}>
            共享与跨模块依赖摘要（shared_ref: {proposal.sharedDependencies.length} · external_dep:{' '}
            {proposal.externalDependencies.length}）
          </summary>
          <div style={{ marginTop: 6, display: 'flex', flexDirection: 'column', gap: 4 }}>
            {proposal.sharedDependencies.map((d) => (
              <div key={d.opId} className="mono" style={{ fontSize: 11 }}>
                [shared_ref → {d.targetModuleId}] {d.method} {d.normPath}
              </div>
            ))}
            {proposal.externalDependencies.map((d) => (
              <div key={d.opId} className="mono" style={{ fontSize: 11 }}>
                [external_dep → {d.targetModuleId}] {d.method} {d.normPath}
              </div>
            ))}
          </div>
        </details>
      )}

      <div
        style={{
          marginTop: 'auto',
          paddingTop: 10,
          borderTop: '1px solid #e2e8f0',
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          gap: 10,
          flexWrap: 'wrap',
        }}
      >
        <div className="small" style={{ color: blockers.length > 0 ? '#b91c1c' : '#64748b' }}>
          {blockers.length > 0
            ? `阻断项：${blockers[0]}`
            : '确认后将确定性写入 Git SSOT（modules/*.yaml & capabilities/*.yaml）。'}
        </div>
        <button
          type="button"
          className="btn-sm"
          data-testid="accept-enrollment-btn"
          disabled={!canAccept}
          onClick={() => void onAcceptProposal()}
        >
          {accepting ? '写入 Git SSOT 中...' : `⚡ 确认收录 ${includedCount} 项并进入工作台`}
        </button>
      </div>
    </main>
  );
};
