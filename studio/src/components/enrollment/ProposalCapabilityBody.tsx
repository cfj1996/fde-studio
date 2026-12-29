import React from 'react';
import type {
  FieldVisibility,
  ProposalCapabilityDraft,
} from '../../types/workbench/enrollment';
import { PipelineStrip } from './PipelineStrip';
import { SemanticMappingTable } from './SemanticMappingTable';

export interface ProposalCapabilityBodyProps {
  cap: ProposalCapabilityDraft;
  busy: boolean;
  onToggleLock: (capabilityId: string, fieldPath: string, locked: boolean) => Promise<void> | void;
  onChangeVisibility: (capabilityId: string, field: string, visibility: FieldVisibility) => void;
  onConfirmPostReadOnly: (capabilityId: string, confirmed: boolean) => Promise<void> | void;
}

/**
 * Capability body inside EnrollmentProposalCard (Spec 008):
 * Already-enrolled lock banner, auto-escalation warning, PipelineStrip,
 * SemanticMappingTable, and 3-state POST read-only human confirmation checkbox.
 */
export const ProposalCapabilityBody: React.FC<ProposalCapabilityBodyProps> = ({
  cap,
  busy,
  onToggleLock,
  onChangeVisibility,
  onConfirmPostReadOnly,
}) => {
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      {cap.alreadyEnrolled && (
        <div
          data-testid="already-enrolled-lock-banner"
          style={{
            background: '#f1f5f9',
            border: '1px solid #cbd5e1',
            borderRadius: 6,
            padding: '6px 10px',
            fontSize: 12,
            color: '#475569',
          }}
        >
          🔒 该动作已在当前模块收编，增量补录模式下已置灰锁定以防止重复覆盖。
        </div>
      )}

      {cap.escalationReasons.length > 0 && (
        <div
          data-testid="auto-escalation-banner"
          style={{
            background: '#fffbeb',
            border: '1px solid #f59e0b',
            borderRadius: 6,
            padding: '8px 10px',
            fontSize: 12,
            color: '#92400e',
          }}
        >
          <strong>⚠ 已触发受管代码逃生舱自动升级 ({cap.executionMode})：</strong>
          {cap.escalationReasons.map((r) => `${r.code}: ${r.message}`).join('；')}
        </div>
      )}

      <PipelineStrip steps={cap.pipelineSteps} permissionUnion={cap.permissionUnion} />

      <SemanticMappingTable
        capabilityId={cap.capabilityId}
        actionKind={cap.actionKind}
        inputMappings={cap.inputMappings}
        outputMappings={cap.outputMappings}
        prunedFieldCount={cap.prunedFieldCount}
        writeBlockers={cap.writeBlockers}
        disabled={cap.alreadyEnrolled || busy}
        onToggleLock={(fieldPath, nextLocked) =>
          void onToggleLock(cap.capabilityId, fieldPath, nextLocked)
        }
        onChangeVisibility={(field, visibility) =>
          onChangeVisibility(cap.capabilityId, field, visibility)
        }
      />

      {cap.requiresPostReadOnlyConfirm && !cap.alreadyEnrolled && (
        <label
          data-testid={`post-readonly-confirm-box-${cap.capabilityId}`}
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '8px 10px',
            borderRadius: 6,
            border: cap.postReadOnlyConfirmed ? '1px solid #86efac' : '1px solid #f59e0b',
            background: cap.postReadOnlyConfirmed ? '#f0fdf4' : '#fffbeb',
            fontSize: 12,
          }}
        >
          <input
            type="checkbox"
            data-testid={`post-readonly-checkbox-${cap.capabilityId}`}
            checked={cap.postReadOnlyConfirmed}
            disabled={busy}
            onChange={(e) => void onConfirmPostReadOnly(cap.capabilityId, e.target.checked)}
          />
          <span>
            <strong>③ 三态 POST 只读人工签字：</strong>
            我已核实该 POST 接口仅执行只读查询且无任何业务写入副作用，允许解锁只读探针与收录。
          </span>
        </label>
      )}
    </div>
  );
};
