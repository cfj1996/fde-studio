import { AlertTriangle, ArrowRight, CheckCircle2, ShieldAlert, ShieldCheck, XCircle } from 'lucide-react';
import { HOSTED_UNKNOWN_LABEL, type ConfirmMessage, type HostedDiffRow } from './hostedTypes';

export interface HostedConfirmCardProps {
  confirm: ConfirmMessage;
  superseded?: boolean;
  executed?: boolean;
  confirming?: boolean;
  onConfirm: (confirmToken: string) => void | Promise<void>;
}

function formatDiffValue(val: string): { text: string; unknown: boolean } {
  const unknown = val === HOSTED_UNKNOWN_LABEL || !val.trim();
  return { text: unknown ? HOSTED_UNKNOWN_LABEL : val, unknown };
}

function HostedDiffItem({ row }: { row: HostedDiffRow }) {
  const before = formatDiffValue(row.before);
  const after = formatDiffValue(row.after);
  return (
    <li className={`h5-diff-item${row.high_risk ? ' is-high-risk' : ''}`}>
      <div className="h5-diff-field">
        <span className="h5-diff-label">{row.label}</span>
        <span className="h5-diff-path">{row.section_aspect}.{row.field}</span>
      </div>
      <div className="h5-diff-values">
        <span className={`h5-diff-val${before.unknown ? ' is-unknown' : ''}`}>{before.text}</span>
        <ArrowRight size={14} className="h5-diff-arrow" aria-hidden="true" />
        <span className={`h5-diff-val is-after${after.unknown ? ' is-unknown' : ''}`}>{after.text}</span>
      </div>
      {row.high_risk && (
        <div className="h5-risk-note">
          <AlertTriangle size={12} aria-hidden="true" />
          <span>{row.risk_reason || '高风险变更'}</span>
        </div>
      )}
    </li>
  );
}

function ConfirmStatusBadge({ executed, superseded }: { executed: boolean; superseded: boolean }) {
  if (executed) {
    return (
      <span className="h5-pill is-success">
        <CheckCircle2 size={13} aria-hidden="true" />
        已确认执行
      </span>
    );
  }
  if (superseded) {
    return (
      <span className="h5-pill is-muted">
        <XCircle size={13} aria-hidden="true" />
        已失效（草稿已更新）
      </span>
    );
  }
  return <span className="h5-pill is-primary">待人工确认</span>;
}

function resolveButtonText(executed: boolean, superseded: boolean, confirming: boolean): string {
  if (executed) return '已确认执行';
  if (superseded) return '已失效（草稿已更新）';
  if (confirming) return '正在提交保存…';
  return '确认保存';
}

export function HostedConfirmCard({
  confirm,
  superseded = false,
  executed = false,
  confirming = false,
  onConfirm,
}: HostedConfirmCardProps) {
  const disabled = superseded || executed || confirming;
  const buttonText = resolveButtonText(executed, superseded, confirming);
  const hint = superseded
    ? '草稿已变更，此确认卡已自动作废，请重新点击「完成填写」。'
    : executed
      ? '本次变更已使用单次确认令牌完成写入。'
      : '仅点击下方按钮执行真实写入，不会自动提交。';

  return (
    <section
      className={`h5-card h5-confirm-card${superseded ? ' is-superseded' : ''}${executed ? ' is-executed' : ''}`}
      data-testid="hosted-confirm-card"
      aria-label="变更确认卡"
    >
      <header className="h5-confirm-head">
        <div>
          <h3 className="h5-card-title">{confirm.summary_title}</h3>
          <div className="h5-card-sub">
            草稿 {confirm.draft_id} · v{confirm.draft_revision}
          </div>
        </div>
        <div className="h5-badge-row">
          {confirm.has_high_risk && (
            <span className="h5-pill is-danger">
              <ShieldAlert size={13} aria-hidden="true" />
              含高风险变更
            </span>
          )}
          <ConfirmStatusBadge executed={executed} superseded={superseded} />
        </div>
      </header>

      {confirm.rows.length === 0 ? (
        <div className="h5-empty-note">暂无字段变更项</div>
      ) : (
        <ul className="h5-diff-list">
          {confirm.rows.map((row) => (
            <HostedDiffItem key={`${row.section_aspect}.${row.field}`} row={row} />
          ))}
        </ul>
      )}

      <footer className="h5-confirm-footer">
        <p className="h5-confirm-hint">{hint}</p>
        <button
          type="button"
          className="h5-btn-primary h5-btn-full"
          disabled={disabled}
          onClick={() => void onConfirm(confirm.confirm_token)}
        >
          <ShieldCheck size={16} aria-hidden="true" />
          <span>{buttonText}</span>
        </button>
      </footer>
    </section>
  );
}
