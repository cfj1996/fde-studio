import React from 'react';
import type {
  ExecutionReceipt,
  ExecutionStepOutcome,
  ReadbackComparisonRow,
} from '../types/protocol';

export interface ExecutionReceiptCardProps {
  receipt: ExecutionReceipt;
  title?: string;
  reconciling?: boolean;
  onReconcile?: () => void | Promise<void>;
  onRecommendationClick?: (opId: string) => void;
}

const STEP_LABELS: Record<string, { text: string; tone: string }> = {
  succeeded: { text: '成功', tone: 'success' },
  failed_definite: { text: '失败', tone: 'danger' },
  unknown_outcome: { text: '结果不确定', tone: 'warn' },
  skipped: { text: '已跳过', tone: 'muted' },
  running: { text: '执行中', tone: 'primary' },
  pending: { text: '等待中', tone: 'muted' },
};

function formatDisplayValue(val: unknown): string {
  if (val === null || val === undefined || val === '') return '—';
  if (typeof val === 'object') return JSON.stringify(val);
  return String(val);
}

function resolveReceiptMeta(receipt: ExecutionReceipt): { label: string; tone: string; needsReconcile: boolean } {
  const hasUncertainStep = receipt.steps.some((s) => s.status === 'unknown_outcome');
  const needsReconcile =
    receipt.status === 'manual_review' ||
    receipt.status === 'unknown_outcome' ||
    hasUncertainStep;

  if (needsReconcile) return { label: '需人工复核', tone: 'warn', needsReconcile: true };
  if (receipt.status === 'oauth_pending') return { label: '待业务授权续跑', tone: 'warn', needsReconcile: false };
  if (receipt.status === 'failed' || receipt.status === 'failed_definite') {
    return { label: '执行失败', tone: 'danger', needsReconcile: false };
  }
  if (receipt.readback_verified) return { label: '已权威回读校验', tone: 'success', needsReconcile: false };
  return { label: '执行完成', tone: 'success', needsReconcile: false };
}

const StepRow: React.FC<{ step: ExecutionStepOutcome }> = ({ step }) => {
  const meta = STEP_LABELS[step.status] ?? { text: step.status, tone: 'muted' };
  return (
    <li className="a2ui-receipt-step">
      <div className="a2ui-receipt-step-main">
        <span className={`a2ui-pill is-${meta.tone}`}>{meta.text}</span>
        <span className="a2ui-receipt-step-title">{step.title || step.op_id}</span>
        {step.readback_verified && <span className="a2ui-badge">回读一致</span>}
      </div>
      {step.error && <div className="a2ui-inline-error">{step.error}</div>}
    </li>
  );
};

const ReadbackTable: React.FC<{ rows: ReadbackComparisonRow[] }> = ({ rows }) => (
  <div className="a2ui-table-scroll">
    <table className="a2ui-table">
      <thead>
        <tr>
          <th>核对字段</th>
          <th>预期值</th>
          <th>权威回读值</th>
          <th>比对结果</th>
        </tr>
      </thead>
      <tbody>
        {rows.map((r) => (
          <tr key={r.field}>
            <td>{r.label || r.field}</td>
            <td>{formatDisplayValue(r.expected)}</td>
            <td>{formatDisplayValue(r.actual)}</td>
            <td>
              <span className={`a2ui-pill is-${r.matched ? 'success' : 'danger'}`}>
                {r.matched ? '一致' : '不一致'}
              </span>
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  </div>
);

export const ExecutionReceiptCard: React.FC<ExecutionReceiptCardProps> = ({
  receipt,
  title = '执行与权威回读回执',
  reconciling = false,
  onReconcile,
  onRecommendationClick,
}) => {
  const meta = resolveReceiptMeta(receipt);
  const readbackRows = receipt.readback_rows ?? [];
  const recommendations = receipt.recommendations ?? [];

  return (
    <section
      className={`a2ui-protocol-card a2ui-receipt-card is-tone-${meta.tone}`}
      data-testid="execution-receipt-card"
      aria-label={title}
    >
      <header className="a2ui-protocol-head">
        <div>
          <h4 className="a2ui-protocol-title">{title}</h4>
          {receipt.approval_id && (
            <div className="a2ui-protocol-sub">审批单 {receipt.approval_id}</div>
          )}
        </div>
        <span className={`a2ui-pill is-${meta.tone}`}>{meta.label}</span>
      </header>

      {receipt.steps.length > 0 && (
        <ul className="a2ui-receipt-steps">
          {receipt.steps.map((step, idx) => (
            <StepRow key={`${step.op_id}-${idx}`} step={step} />
          ))}
        </ul>
      )}

      {readbackRows.length > 0 && (
        <div className="a2ui-receipt-readback">
          <div className="a2ui-layout-title">权威回读对比</div>
          <ReadbackTable rows={readbackRows} />
        </div>
      )}

      {meta.needsReconcile && (
        <div className="a2ui-banner a2ui-banner-warning">
          <span>写入结果不确定，系统已禁止自动重试写请求。请点击只读对账核实上游真实状态。</span>
          {onReconcile && (
            <button
              type="button"
              className="a2ui-btn-secondary"
              disabled={reconciling}
              onClick={() => void onReconcile()}
            >
              {reconciling ? '正在只读对账…' : '只读对账'}
            </button>
          )}
        </div>
      )}

      {recommendations.length > 0 && (
        <div className="a2ui-receipt-recs">
          {recommendations.map((rec) => (
            <button
              key={rec.id}
              type="button"
              className="a2ui-btn-secondary"
              onClick={() => onRecommendationClick?.(rec.op_id)}
            >
              {rec.title || rec.reason}
            </button>
          ))}
        </div>
      )}

      <footer className="a2ui-provenance-footer">
        {receipt.audit_id && (
          <span className="a2ui-provenance-chip">
            审计编号：<strong>{receipt.audit_id}</strong>
          </span>
        )}
        {receipt.data_source && (
          <span className="a2ui-provenance-chip">数据来源：{receipt.data_source}</span>
        )}
        {(receipt.verified_at || receipt.executed_at) && (
          <span className="a2ui-provenance-chip">
            时间：{receipt.verified_at || receipt.executed_at}
          </span>
        )}
      </footer>
    </section>
  );
};
