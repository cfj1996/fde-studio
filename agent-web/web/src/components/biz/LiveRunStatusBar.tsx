import { Loader2, Square, Wrench } from 'lucide-react';

export interface ToolProgressStep {
  step: string;
  label: string;
  packId?: string;
  opId?: string;
  status: string;
}

export interface LiveRunStatusBarProps {
  runId: string;
  thinkingText: string;
  toolSteps: ToolProgressStep[];
  canceling?: boolean;
  onCancel: () => void;
}

export function LiveRunStatusBar({
  runId,
  thinkingText,
  toolSteps,
  canceling = false,
  onCancel,
}: LiveRunStatusBarProps) {
  return (
    <div
      className="biz-live-run-bar"
      data-testid="live-run-status-bar"
      data-run-id={runId}
      role="status"
      aria-live="polite"
    >
      <div className="biz-live-run-head">
        <div className="biz-live-run-title">
          <Loader2 size={14} className="biz-spin" aria-hidden="true" />
          <span>{thinkingText || '正在思考并路由业务能力…'}</span>
        </div>
        <button
          type="button"
          className="biz-btn-stop"
          disabled={canceling}
          onClick={onCancel}
          data-testid="stop-run-btn"
        >
          <Square size={12} aria-hidden="true" />
          <span>{canceling ? '正在停止…' : '停止'}</span>
        </button>
      </div>

      {toolSteps.length > 0 && (
        <div className="biz-tool-steps" data-testid="tool-progress-steps">
          {toolSteps.map((st, idx) => (
            <span
              key={`${st.step}-${st.opId ?? idx}`}
              className={`biz-meta-tag biz-tool-step is-${st.status}`}
            >
              <Wrench size={11} aria-hidden="true" />
              <span>{st.label || st.opId || st.step}</span>
            </span>
          ))}
        </div>
      )}
    </div>
  );
}
