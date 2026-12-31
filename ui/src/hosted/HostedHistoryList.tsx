import { useState } from 'react';
import { ChevronDown, ChevronUp, History } from 'lucide-react';
import type { HostedSessionMessage } from './hostedTypes';

export interface HostedHistoryListProps {
  messages: HostedSessionMessage[];
  excludeIds: ReadonlySet<string>;
}

const HISTORY_KINDS = new Set<HostedSessionMessage['kind']>([
  'execution_report',
  'confirm_diff',
  'a2ui_view',
  'error',
  'text',
]);

function formatShortTime(iso: string): string {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(dt.getHours())}:${pad(dt.getMinutes())}:${pad(dt.getSeconds())}`;
}

function resolveBadge(msg: HostedSessionMessage): { label: string; tone: string } {
  if (msg.kind === 'execution_report' && msg.execution_report) {
    return msg.execution_report.readback_verified
      ? { label: '回读已核实', tone: 'is-success' }
      : { label: msg.execution_report.status || '已执行', tone: 'is-warn' };
  }
  if (msg.kind === 'confirm_diff') {
    if (msg.confirm_executed) return { label: '已确认执行', tone: 'is-success' };
    if (msg.confirm_superseded) return { label: '已失效', tone: 'is-muted' };
    return { label: '待确认', tone: 'is-primary' };
  }
  if (msg.kind === 'a2ui_view') return { label: '数据视图', tone: 'is-primary' };
  if (msg.kind === 'error') return { label: '异常', tone: 'is-danger' };
  return { label: '助理回复', tone: 'is-muted' };
}

function resolveSummary(msg: HostedSessionMessage): string {
  if (msg.kind === 'execution_report') {
    const ops = msg.execution_report?.steps.map((s) => s.op_id).filter(Boolean).join(' / ');
    const base = msg.content.trim() || `执行结果：${msg.execution_report?.status ?? ''}`;
    return ops ? `${base}（${ops}）` : base;
  }
  if (msg.kind === 'confirm_diff') {
    return msg.confirm?.summary_title || msg.content || '变更确认卡';
  }
  if (msg.kind === 'a2ui_view') {
    return msg.a2ui_view?.title || msg.content || '业务数据视图';
  }
  return msg.content.trim();
}

export function collectHistoryMessages(
  messages: HostedSessionMessage[],
  excludeIds: ReadonlySet<string>,
): HostedSessionMessage[] {
  return messages.filter((msg) => {
    if (excludeIds.has(msg.id) || !HISTORY_KINDS.has(msg.kind)) return false;
    if (msg.kind === 'text' && (msg.role !== 'assistant' || !msg.content.trim())) return false;
    return true;
  });
}

export function HostedHistoryList({ messages, excludeIds }: HostedHistoryListProps) {
  const [open, setOpen] = useState(false);
  const items = collectHistoryMessages(messages, excludeIds);
  if (items.length === 0) return null;

  const reversed = [...items].reverse();

  return (
    <section className="h5-card h5-history-card" data-testid="hosted-history-section">
      <button
        type="button"
        className="h5-history-toggle"
        data-testid="hosted-history-toggle"
        aria-expanded={open}
        onClick={() => setOpen((prev) => !prev)}
      >
        <span className="h5-card-head">
          <History size={15} aria-hidden="true" />
          <span className="h5-card-title">会话执行记录</span>
          <span className="h5-meta-tag">{items.length} 条</span>
        </span>
        <span className="h5-history-chevron" aria-hidden="true">
          {open ? <ChevronUp size={16} /> : <ChevronDown size={16} />}
        </span>
      </button>

      {open && (
        <ul className="h5-history-list" data-testid="hosted-history-list">
          {reversed.map((msg) => {
            const badge = resolveBadge(msg);
            return (
              <li key={msg.id} className="h5-history-item">
                <div className="h5-history-meta">
                  <span className={`h5-pill ${badge.tone}`}>{badge.label}</span>
                  {msg.created_at && (
                    <time className="h5-history-time" dateTime={msg.created_at}>
                      {formatShortTime(msg.created_at)}
                    </time>
                  )}
                </div>
                <p className="h5-history-summary">{resolveSummary(msg)}</p>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
