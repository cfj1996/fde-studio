import { CheckCircle2, Lock, ShieldAlert, ShieldCheck, XCircle } from 'lucide-react';
import type { ApprovalItem } from '../types/a2ui';
import { AlertBanner } from './AlertBanner';
import { Badge } from './Badge';
import { DiffViewer } from './DiffViewer';

export interface ApprovalCardProps {
  approval: ApprovalItem;
  /** Approver views always render frozen snapshots in read-only mode (Spec §6.3). */
  frozenReadOnly?: boolean;
  onApprove?: (changeId: string) => void;
  onReject?: (changeId: string) => void;
}

export function ApprovalCard({
  approval,
  frozenReadOnly = true,
  onApprove,
  onReject,
}: ApprovalCardProps) {
  const hardBlocks = approval.guardrails.filter((g) => !g.passed && g.severity === 'hard_block');
  const isBlocked = hardBlocks.length > 0 || approval.status === 'guardrail_blocked';
  const isActionable = approval.status === 'pending' && !isBlocked;

  return (
    <div className="fde-card fde-stack" data-testid={`approval-card-${approval.changeId}`}>
      <div className="fde-row-between">
        <div>
          <div className="fde-row">
            <h4 className="fde-card-title">{approval.title}</h4>
            {frozenReadOnly && (
              <Badge tone="purple">
                <Lock size={11} />
                Frozen Read-Only Snapshot
              </Badge>
            )}
            <Badge tone="neutral" title="Pinned pack & surface version">
              {approval.namespace} · {approval.packVersion} / {approval.surfaceVersion}
            </Badge>
          </div>
          <div className="fde-muted" style={{ marginTop: 3 }}>
            Change ID: <span className="fde-mono">{approval.changeId}</span> · Requester: {approval.requester} · Route:{' '}
            <span className="fde-mono">{approval.approverRoute}</span>
          </div>
        </div>
        <Badge
          tone={
            approval.status === 'approved'
              ? 'success'
              : approval.status === 'rejected' || isBlocked
                ? 'danger'
                : 'warning'
          }
        >
          {isBlocked ? 'CEL Hard Guardrail Blocked' : approval.status}
        </Badge>
      </div>

      {approval.summary && <div style={{ fontSize: 13, color: 'var(--fde-text-secondary)' }}>{approval.summary}</div>}

      {/* Deterministic CEL Guardrail Evaluation Panel */}
      <div
        style={{
          border: '1px solid var(--fde-border)',
          borderRadius: 'var(--fde-radius-sm)',
          padding: 10,
          background: 'var(--fde-surface-subtle)',
        }}
        className="fde-stack"
      >
        <div className="fde-row-between">
          <div className="fde-row" style={{ fontWeight: 600, fontSize: 12 }}>
            {isBlocked ? (
              <ShieldAlert size={15} color="var(--fde-danger)" />
            ) : (
              <ShieldCheck size={15} color="var(--fde-success)" />
            )}
            <span>Deterministic CEL Guardrails ({approval.guardrails.length})</span>
          </div>
          {approval.requiresHumanConfirm && (
            <Badge tone="info">Detached Human Approval Required</Badge>
          )}
        </div>

        <div className="fde-stack" style={{ gap: 6 }}>
          {approval.guardrails.map((rule) => (
            <div
              key={rule.ruleId}
              className="fde-row-between"
              style={{
                padding: '6px 8px',
                borderRadius: 'var(--fde-radius-sm)',
                background: 'var(--fde-surface)',
                border: `1px solid ${rule.passed ? 'var(--fde-success-border)' : 'var(--fde-danger-border)'}`,
              }}
            >
              <div className="fde-row">
                {rule.passed ? (
                  <CheckCircle2 size={14} color="var(--fde-success)" />
                ) : (
                  <XCircle size={14} color="var(--fde-danger)" />
                )}
                <div>
                  <div style={{ fontWeight: 600, fontSize: 12 }}>{rule.name}</div>
                  <div className="fde-muted">{rule.message}</div>
                </div>
              </div>
              <Badge tone={rule.passed ? 'success' : rule.severity === 'hard_block' ? 'danger' : 'warning'}>
                {rule.passed ? 'PASS' : rule.severity === 'hard_block' ? 'HARD BLOCK' : 'WARNING'}
              </Badge>
            </div>
          ))}
        </div>
      </div>

      {isBlocked && (
        <AlertBanner
          tone="danger"
          title="Submission Blocked by CEL Hard Guardrail"
          description={hardBlocks.map((b) => b.message).join(' | ') || 'Hard business rule violation prevents approval.'}
        />
      )}

      {/* Visual Diff against frozen snapshot */}
      <DiffViewer
        title="Frozen Snapshot Diff (Baseline → Staged)"
        baseSnapshot={approval.baseSnapshot}
        draftState={approval.frozenSnapshot}
        compact
      />

      {(onApprove || onReject) && approval.status === 'pending' && (
        <div className="fde-row" style={{ justifyContent: 'flex-end' }}>
          {onReject && (
            <button
              type="button"
              className="fde-btn fde-btn-danger"
              onClick={() => onReject(approval.changeId)}
            >
              Reject Change
            </button>
          )}
          {onApprove && (
            <button
              type="button"
              className="fde-btn fde-btn-primary"
              disabled={!isActionable}
              onClick={() => onApprove(approval.changeId)}
            >
              Confirm &amp; Execute Write
            </button>
          )}
        </div>
      )}
    </div>
  );
}
