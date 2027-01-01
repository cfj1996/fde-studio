import React, { useMemo, useState } from 'react';
import type { ApprovalStatus, ProtocolDiffRow } from '../types/protocol';
import { ConfirmDiffTable } from './ConfirmDiffTable';

export type ConfirmDiffCardMode = 'confirm' | 'approval' | 'initiator_pending';
export type ConfirmDiffCardStatus = ApprovalStatus | 'pending' | 'superseded';

export interface ConfirmDiffCardProps {
  title: string;
  subtitle?: string;
  rows: ProtocolDiffRow[];
  hasHighRisk?: boolean;
  mode?: ConfirmDiffCardMode;
  status?: ConfirmDiffCardStatus;
  superseded?: boolean;
  executed?: boolean;
  busy?: boolean;
  confirmToken?: string;
  editableFields?: string[];
  showReasonInput?: boolean;
  decisionReason?: string;
  onConfirm?: (confirmToken?: string, comment?: string) => void | Promise<void>;
  onApprove?: (comment?: string) => void | Promise<void>;
  onReject?: (reason: string) => void | Promise<void>;
  onRevise?: (fields: Record<string, unknown>, comment?: string) => void | Promise<void>;
  onReturnToEdit?: () => void | Promise<void>;
  onAbandon?: () => void | Promise<void>;
  onWithdraw?: () => void | Promise<void>;
  onResumeOAuth?: () => void | Promise<void>;
}

const STATUS_META: Record<string, { label: string; tone: string }> = {
  pending: { label: '待确认', tone: 'primary' },
  pending_approval: { label: '待主管审批', tone: 'warn' },
  dispatching: { label: '执行中…', tone: 'primary' },
  executed: { label: '已确认执行', tone: 'success' },
  rejected: { label: '已驳回', tone: 'danger' },
  manual_review: { label: '需人工复核', tone: 'warn' },
  expired_by_upgrade: { label: '包已升级失效', tone: 'muted' },
  withdrawn: { label: '已撤回', tone: 'muted' },
  oauth_pending: { label: '待业务授权续跑', tone: 'warn' },
  superseded: { label: '已失效（草稿已更新）', tone: 'muted' },
};

const TERMINAL_STATUSES = new Set([
  'executed',
  'superseded',
  'rejected',
  'withdrawn',
  'expired_by_upgrade',
  'dispatching',
]);

function resolveEffectiveStatus(
  status: ConfirmDiffCardStatus | undefined,
  executed: boolean,
  superseded: boolean,
  mode: ConfirmDiffCardMode,
): ConfirmDiffCardStatus {
  if (superseded) return 'superseded';
  if (executed) return 'executed';
  if (status) return status;
  return mode === 'confirm' ? 'pending' : 'pending_approval';
}

export const ConfirmDiffCard: React.FC<ConfirmDiffCardProps> = ({
  title,
  subtitle,
  rows,
  hasHighRisk = false,
  mode = 'confirm',
  status,
  superseded = false,
  executed = false,
  busy = false,
  confirmToken,
  editableFields = [],
  showReasonInput,
  decisionReason,
  onConfirm,
  onApprove,
  onReject,
  onRevise,
  onReturnToEdit,
  onAbandon,
  onWithdraw,
  onResumeOAuth,
}) => {
  const effectiveStatus = resolveEffectiveStatus(status, executed, superseded, mode);
  const statusMeta = STATUS_META[effectiveStatus] ?? STATUS_META.pending;
  const terminal = TERMINAL_STATUSES.has(effectiveStatus);
  const disabled = terminal || busy;
  const editableSet = useMemo(() => new Set(editableFields), [editableFields]);
  const [comment, setComment] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [revising, setRevising] = useState(false);
  const [draftFields, setDraftFields] = useState<Record<string, string>>({});

  const needReasonBox = showReasonInput ?? (mode === 'approval' && !terminal);
  const canRevise = mode === 'approval' && Boolean(onRevise) && editableFields.length > 0 && !disabled;
  const withdrawHandler = onWithdraw ?? onAbandon;

  const startRevise = () => {
    const init: Record<string, string> = {};
    for (const r of rows) {
      if (editableSet.has(r.field)) init[r.field] = r.after;
    }
    setDraftFields(init);
    setRevising(true);
    setError(null);
  };

  const handleReject = () => {
    const reason = comment.trim();
    if (!reason) {
      setError('驳回操作必须填写驳回理由。');
      return;
    }
    setError(null);
    void onReject?.(reason);
  };

  const handleSubmitRevise = () => {
    setError(null);
    void onRevise?.({ ...draftFields }, comment.trim() || undefined);
    setRevising(false);
  };

  return (
    <section
      className={`a2ui-protocol-card a2ui-confirm-card is-status-${effectiveStatus}`}
      data-testid="confirm-diff-card"
      aria-label={title}
    >
      <header className="a2ui-protocol-head">
        <div>
          <h4 className="a2ui-protocol-title">{title}</h4>
          {subtitle && <div className="a2ui-protocol-sub">{subtitle}</div>}
        </div>
        <div className="a2ui-protocol-badges">
          {hasHighRisk && <span className="a2ui-pill is-danger">⚠ 含高风险变更</span>}
          <span className={`a2ui-pill is-${statusMeta.tone}`}>{statusMeta.label}</span>
        </div>
      </header>

      <ConfirmDiffTable
        rows={rows}
        revising={revising}
        editableSet={editableSet}
        draftFields={draftFields}
        onFieldChange={(f, v) => setDraftFields((prev) => ({ ...prev, [f]: v }))}
      />

      {decisionReason && (
        <div className="a2ui-banner" data-testid="confirm-decision-reason">
          审批/处理意见：{decisionReason}
        </div>
      )}

      {needReasonBox && (
        <div className="a2ui-field">
          <label className="a2ui-field-label" htmlFor="a2ui-confirm-reason">
            审批/变更说明
          </label>
          <textarea
            id="a2ui-confirm-reason"
            aria-label="审批/变更说明"
            className="a2ui-textarea"
            rows={2}
            disabled={disabled}
            placeholder={mode === 'approval' ? '可填写审批意见；驳回时必填理由…' : '可选填写变更说明…'}
            value={comment}
            onChange={(e) => {
              setComment(e.target.value);
              if (error) setError(null);
            }}
          />
        </div>
      )}

      {error && (
        <div className="a2ui-inline-error" role="alert">
          {error}
        </div>
      )}

      <footer className="a2ui-protocol-footer">
        <div className="a2ui-protocol-actions-left">
          {mode === 'confirm' && onReturnToEdit && !terminal && (
            <button type="button" className="a2ui-btn-secondary" disabled={disabled} onClick={() => void onReturnToEdit()}>
              退回修改
            </button>
          )}
          {mode === 'confirm' && onAbandon && !terminal && (
            <button type="button" className="a2ui-btn-secondary a2ui-btn-danger" disabled={disabled} onClick={() => void onAbandon()}>
              放弃
            </button>
          )}
          {mode === 'initiator_pending' && effectiveStatus === 'pending_approval' && withdrawHandler && (
            <button type="button" className="a2ui-btn-secondary a2ui-btn-danger" disabled={busy} onClick={() => void withdrawHandler()}>
              撤回申请
            </button>
          )}
          {canRevise && !revising && (
            <button type="button" className="a2ui-btn-secondary" disabled={disabled} onClick={startRevise}>
              修订字段
            </button>
          )}
          {revising && (
            <>
              <button type="button" className="a2ui-btn-primary" disabled={disabled} onClick={handleSubmitRevise}>
                提交修订
              </button>
              <button type="button" className="a2ui-btn-secondary" onClick={() => setRevising(false)}>
                取消修订
              </button>
            </>
          )}
        </div>

        <div className="a2ui-protocol-actions-right">
          {effectiveStatus === 'oauth_pending' && onResumeOAuth && (
            <button type="button" className="a2ui-btn-primary" disabled={busy} onClick={() => void onResumeOAuth()}>
              重新授权并继续执行
            </button>
          )}
          {mode === 'approval' && !terminal && effectiveStatus !== 'oauth_pending' && (
            <>
              {onReject && (
                <button type="button" className="a2ui-btn-secondary a2ui-btn-danger" disabled={disabled} onClick={handleReject}>
                  驳回
                </button>
              )}
              {onApprove && (
                <button type="button" className="a2ui-btn-primary" disabled={disabled} onClick={() => void onApprove(comment.trim() || undefined)}>
                  {busy ? '正在执行…' : '批准执行'}
                </button>
              )}
            </>
          )}
          {mode === 'confirm' && onConfirm && (
            <button type="button" className="a2ui-btn-primary" disabled={disabled} onClick={() => void onConfirm(confirmToken, comment.trim() || undefined)}>
              {busy ? '正在提交保存…' : terminal ? statusMeta.label : '确认保存'}
            </button>
          )}
        </div>
      </footer>
    </section>
  );
};
