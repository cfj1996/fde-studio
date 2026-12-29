import React, { useState } from 'react';
import type {
  EnrollmentProposalEnvelope,
  ProposalCapabilityDraft,
} from '../../types/workbench/enrollment';
import {
  ProposalCapabilityChecklist,
  type IncludeDecision,
} from '../enrollment/ProposalCapabilityChecklist';
import { PipelineStrip } from '../enrollment/PipelineStrip';
import { SemanticMappingTable } from '../enrollment/SemanticMappingTable';

export interface AgentEnrollmentCardProps {
  envelope: EnrollmentProposalEnvelope;
  accepted?: boolean;
  busy?: boolean;
  onConfirmPostReadOnly: (proposalId: string, capabilityId: string, confirmed: boolean) => Promise<void> | void;
  onToggleInclude: (proposalId: string, decisions: IncludeDecision[]) => Promise<void> | void;
  onAcceptProposal: (envelope: EnrollmentProposalEnvelope) => Promise<void> | void;
  onOpenFullDrawer?: () => void;
}

function summarizeCapabilityTag(cap: ProposalCapabilityDraft): string {
  const isWrite = cap.actionKind === 'mutation' || cap.sideEffectClass === 'mutation';
  if (isWrite) {
    return cap.approvalRequired !== false ? '写 · 需审批+回读' : '写 · 自动回读';
  }
  const parts = ['读'];
  if (cap.pipelineSteps.length > 1) parts.push(`${cap.pipelineSteps.length}接口合并`);
  if (cap.requiresPostReadOnlyConfirm) {
    parts.push(cap.postReadOnlyConfirmed ? '已确认POST只读' : 'POST待确认只读');
  }
  return parts.join(' · ');
}

/**
 * Concise Inline Enrollment Action Card inside Agent Chat (Agent-First Studio):
 * Displays ONLY checked capabilities in a crisp numbered list, inline 1-click POST read-only
 * confirmation, 1-click Accept CTA, and collapsed-by-default technical details drawer.
 */
export const AgentEnrollmentCard: React.FC<AgentEnrollmentCardProps> = ({
  envelope,
  accepted = false,
  busy = false,
  onConfirmPostReadOnly,
  onToggleInclude,
  onAcceptProposal,
  onOpenFullDrawer,
}) => {
  const [showTech, setShowTech] = useState(false);
  const [selectedCapId, setSelectedCapId] = useState<string>('');

  const allCaps = envelope.proposal.capabilities;
  const includedCaps = allCaps.filter((c) => !c.alreadyEnrolled && c.included !== false);
  const pendingPostCaps = includedCaps.filter(
    (c) => c.requiresPostReadOnlyConfirm && !c.postReadOnlyConfirmed,
  );
  const writeBlockedCaps = includedCaps.filter(
    (c) =>
      c.writeBlockers.length > 0 ||
      (c.actionKind === 'mutation' && c.outputMappings.some((m) => !m.reversible)),
  );
  const canAccept =
    !accepted &&
    !busy &&
    includedCaps.length > 0 &&
    pendingPostCaps.length === 0 &&
    writeBlockedCaps.length === 0;

  const inspectCap =
    allCaps.find((c) => c.capabilityId === selectedCapId) ?? includedCaps[0] ?? allCaps[0];

  return (
    <section
      aria-label="模块收录确认卡"
      data-testid="agent-enrollment-card"
      style={{
        background: '#ffffff',
        color: '#0f172a',
        border: '1px solid #cbd5e1',
        borderRadius: 12,
        padding: 14,
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
        boxShadow: '0 2px 8px rgba(15, 23, 42, 0.04)',
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
        <div>
          <strong style={{ fontSize: 14 }} data-testid="agent-card-module-title">
            📦 {envelope.proposal.moduleTitle}
          </strong>
          <span style={{ fontSize: 12, color: '#475569', marginLeft: 8 }}>
            已选 {includedCaps.length} 项（共 {allCaps.length} 候选）
          </span>
        </div>
        {accepted && (
          <span
            data-testid="agent-enrollment-accepted-badge"
            style={{
              fontSize: 11.5,
              background: '#f0fdf4',
              color: '#15803d',
              border: '1px solid #86efac',
              borderRadius: 999,
              padding: '2px 9px',
              fontWeight: 600,
            }}
          >
            ✅ 已收录入库
          </span>
        )}
      </div>

      {includedCaps.length === 0 ? (
        <div className="small" style={{ color: '#64748b' }}>
          当前未勾选任何能力，可展开下方技术细节重新勾选，或在对话中告诉我需要的功能。
        </div>
      ) : (
        <ol
          data-testid="agent-card-included-list"
          style={{
            margin: 0,
            paddingLeft: 18,
            display: 'flex',
            flexDirection: 'column',
            gap: 6,
            fontSize: 13,
          }}
        >
          {includedCaps.map((cap, idx) => {
            const isWrite = cap.actionKind === 'mutation' || cap.sideEffectClass === 'mutation';
            return (
              <li
                key={`${cap.capabilityId}_${idx}`}
                data-testid={`agent-card-cap-${cap.capabilityId}`}
                style={{ lineHeight: 1.5 }}
              >
                <span style={{ fontWeight: 600, color: '#0f172a' }}>{cap.name}</span>{' '}
                <span
                  style={{
                    fontSize: 11,
                    padding: '1px 7px',
                    borderRadius: 999,
                    background: isWrite ? '#fef2f2' : '#eff6ff',
                    color: isWrite ? '#b91c1c' : '#1d4ed8',
                    border: `1px solid ${isWrite ? '#fecaca' : '#bfdbfe'}`,
                  }}
                >
                  {summarizeCapabilityTag(cap)}
                </span>
              </li>
            );
          })}
        </ol>
      )}

      {!accepted && pendingPostCaps.length > 0 && (
        <div
          data-testid="agent-card-post-confirms"
          style={{
            display: 'flex',
            flexDirection: 'column',
            gap: 6,
            background: '#fffbeb',
            border: '1px solid #f59e0b',
            borderRadius: 8,
            padding: '8px 10px',
          }}
        >
          {pendingPostCaps.map((cap) => (
            <label
              key={cap.capabilityId}
              style={{
                display: 'flex',
                flexDirection: 'row',
                alignItems: 'center',
                gap: 8,
                fontSize: 12.5,
                color: '#78350f',
                cursor: 'pointer',
              }}
            >
              <input
                type="checkbox"
                data-testid={`agent-post-confirm-${cap.capabilityId}`}
                checked={cap.postReadOnlyConfirmed}
                disabled={busy}
                onChange={(e) =>
                  void onConfirmPostReadOnly(envelope.proposalId, cap.capabilityId, e.target.checked)
                }
              />
              <span>我确认「{cap.name}」为只读查询（无写入副作用）</span>
            </label>
          ))}
        </div>
      )}

      {writeBlockedCaps.length > 0 && (
        <div
          role="alert"
          style={{
            background: '#fef2f2',
            border: '1px solid #fca5a5',
            color: '#b91c1c',
            borderRadius: 8,
            padding: '6px 10px',
            fontSize: 12,
          }}
        >
          ⛔ 存在写映射阻断：{writeBlockedCaps[0].name}（请展开技术细节核对）
        </div>
      )}

      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap', paddingTop: 4 }}>
        <button
          type="button"
          className="btn-sm"
          data-testid="agent-accept-enrollment-btn"
          disabled={!canAccept}
          onClick={() => void onAcceptProposal(envelope)}
        >
          {accepted
            ? '✅ 已收录'
            : busy
              ? '处理中...'
              : `👍 确认收录这 ${includedCaps.length} 项`}
        </button>

        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="agent-toggle-tech-details-btn"
          onClick={() => setShowTech((v) => !v)}
        >
          {showTech
            ? '收起技术细节'
            : `⚙️ 展开技术细节 (全部 ${allCaps.length} 候选 / 编排链 / 映射表)`}
        </button>

        {showTech && onOpenFullDrawer && (
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="agent-open-full-drawer-btn"
            onClick={onOpenFullDrawer}
          >
            在完整抽屉中编辑
          </button>
        )}
      </div>

      {showTech && (
        <div
          data-testid="agent-tech-details-panel"
          style={{
            borderTop: '1px solid #e2e8f0',
            paddingTop: 10,
            display: 'flex',
            flexDirection: 'column',
            gap: 10,
          }}
        >
          <ProposalCapabilityChecklist
            capabilities={allCaps}
            selectedCapId={inspectCap?.capabilityId ?? ''}
            busy={busy || accepted}
            onSelectCap={setSelectedCapId}
            onToggleInclude={(decisions) => onToggleInclude(envelope.proposalId, decisions)}
          />
          {inspectCap && (
            <>
              <PipelineStrip
                steps={inspectCap.pipelineSteps}
                permissionUnion={inspectCap.permissionUnion}
                compact
              />
              <SemanticMappingTable
                capabilityId={inspectCap.capabilityId}
                actionKind={inspectCap.actionKind}
                inputMappings={inspectCap.inputMappings}
                outputMappings={inspectCap.outputMappings}
                prunedFieldCount={inspectCap.prunedFieldCount}
                writeBlockers={inspectCap.writeBlockers}
                disabled={accepted || busy}
              />
            </>
          )}
        </div>
      )}
    </section>
  );
};
