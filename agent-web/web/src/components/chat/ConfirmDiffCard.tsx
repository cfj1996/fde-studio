import { AlertTriangle, CheckCircle2, ShieldAlert, ShieldCheck, XCircle } from 'lucide-react';
import { UNKNOWN_VALUE_LABEL, type ConfirmMessage, type DiffRow } from '../../api/bizSessionTypes';

export interface ConfirmDiffCardProps {
  confirm: ConfirmMessage;
  superseded?: boolean;
  executed?: boolean;
  confirming?: boolean;
  onConfirm: (confirmToken: string) => void | Promise<void>;
}

function renderCellValue(val: string) {
  const isUnknown = val === UNKNOWN_VALUE_LABEL || !val.trim();
  return (
    <span className={isUnknown ? 'biz-val-unknown' : 'biz-val-normal'}>
      {isUnknown ? UNKNOWN_VALUE_LABEL : val}
    </span>
  );
}

function DiffRowItem({ row }: { row: DiffRow }) {
  return (
    <tr className={row.high_risk ? 'biz-diff-row is-high-risk' : 'biz-diff-row'}>
      <td>
        <div className="biz-diff-field-label">{row.label}</div>
        <div className="biz-diff-field-sub">{row.section_aspect}.{row.field}</div>
      </td>
      <td>{renderCellValue(row.before)}</td>
      <td>
        <div className="biz-diff-after">
          {renderCellValue(row.after)}
          {row.high_risk && (
            <span className="biz-risk-chip">
              <AlertTriangle size={12} aria-hidden="true" />
              {row.risk_reason || '高风险变更'}
            </span>
          )}
        </div>
      </td>
    </tr>
  );
}

function ConfirmStatusPill({ executed, superseded }: { executed?: boolean; superseded?: boolean }) {
  if (executed) {
    return (
      <span className="biz-pill is-success">
        <CheckCircle2 size={13} aria-hidden="true" />
        已确认执行
      </span>
    );
  }
  if (superseded) {
    return (
      <span className="biz-pill is-muted">
        <XCircle size={13} aria-hidden="true" />
        已失效（草稿已更新）
      </span>
    );
  }
  return <span className="biz-pill is-primary">待确认</span>;
}

function getConfirmMeta(executed: boolean, superseded: boolean, confirming: boolean) {
  const buttonLabel = executed
    ? '已确认执行'
    : superseded
      ? '已失效（草稿已更新）'
      : confirming
        ? '正在提交保存...'
        : '确认保存';
  const hint = superseded
    ? '草稿已被修改，此确认卡已自动作废，请重新点击「完成填写」。'
    : executed
      ? '本次写入已使用单次 confirm_token 完成执行。'
      : '仅点击按钮触发写入，口头回复「确认」不执行任何写操作。';
  return { buttonLabel, hint };
}

export function ConfirmDiffCard({
  confirm,
  superseded = false,
  executed = false,
  confirming = false,
  onConfirm,
}: ConfirmDiffCardProps) {
  const disabled = superseded || executed || confirming;
  const { buttonLabel, hint } = getConfirmMeta(executed, superseded, confirming);

  return (
    <div
      className={`biz-confirm-card${superseded ? ' is-superseded' : ''}${executed ? ' is-executed' : ''}`}
      data-testid="confirm-diff-card"
    >
      <header className="biz-confirm-header">
        <div>
          <div className="biz-confirm-title">{confirm.summary_title}</div>
          <div className="biz-confirm-meta">草稿 {confirm.draft_id} · v{confirm.draft_revision}</div>
        </div>
        <div className="biz-confirm-badges">
          {confirm.has_high_risk && (
            <span className="biz-pill is-danger">
              <ShieldAlert size={13} aria-hidden="true" />
              含高风险变更
            </span>
          )}
          <ConfirmStatusPill executed={executed} superseded={superseded} />
        </div>
      </header>
      <div className="biz-diff-table-wrap">
        <table className="biz-diff-table">
          <thead>
            <tr><th>字段</th><th>改前</th><th>改后</th></tr>
          </thead>
          <tbody>
            {confirm.rows.length === 0 ? (
              <tr><td colSpan={3} className="biz-diff-empty">无字段变更项</td></tr>
            ) : (
              confirm.rows.map((row) => <DiffRowItem key={`${row.section_aspect}.${row.field}`} row={row} />)
            )}
          </tbody>
        </table>
      </div>
      <footer className="biz-confirm-footer">
        <span className="biz-confirm-hint">{hint}</span>
        <button type="button" className="biz-confirm-btn" disabled={disabled} onClick={() => void onConfirm(confirm.confirm_token)}>
          <ShieldCheck size={15} aria-hidden="true" />
          <span>{buttonLabel}</span>
        </button>
      </footer>
    </div>
  );
}
