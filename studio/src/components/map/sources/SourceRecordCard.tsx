import React from 'react';
import type {
  IngestionProgressEvent,
  SourceKind,
  SourceRecord,
  SourceRole,
} from '../../../types/workbench';
import { KIND_BADGE_LABEL } from './sourceCommandUtils';
import { McpRoleSelect } from './McpRoleSelect';

export interface SourceRecordCardProps {
  source: SourceRecord;
  job?: IngestionProgressEvent;
  busy?: boolean;
  allowRefresh?: boolean;
  onRefresh?: (input: { kind: SourceKind; name: string; locator: string }) => void;
  onRemove?: (sourceId: string) => void;
  onSetRole?: (sourceId: string, role: SourceRole) => Promise<void> | void;
  onControlJob: (jobId: string, action: 'pause' | 'resume' | 'cancel') => void;
}

export const SourceRecordCard: React.FC<SourceRecordCardProps> = ({
  source,
  job,
  busy = false,
  allowRefresh = false,
  onRefresh,
  onRemove,
  onSetRole,
  onControlJob,
}) => {
  const pct =
    job && job.total > 0 ? Math.min(100, Math.round((job.processed / job.total) * 100)) : 100;

  return (
    <div className="sub-card" data-testid={`source-row-${source.sourceId}`}>
      <div className="inline-header" style={{ marginBottom: 4 }}>
        <div className="button-strip">
          <strong>{source.name}</strong>
          <span className="pill pill-info">{KIND_BADGE_LABEL[source.kind] ?? source.kind}</span>
        </div>
        <div className="button-strip">
          <span
            className={`pill ${
              source.status === 'error'
                ? 'pill-danger'
                : source.status === 'indexing'
                  ? 'pill-info'
                  : source.status === 'paused'
                    ? 'pill-warn'
                    : 'pill-ok'
            }`}
          >
            {source.status}
          </span>
          {allowRefresh && onRefresh && (
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid={`remote-refresh-${source.sourceId}`}
              disabled={busy}
              onClick={() =>
                onRefresh({ kind: source.kind, name: source.name, locator: source.locator })
              }
            >
              重新拉取
            </button>
          )}
          {onRemove && (
            <button
              type="button"
              className="btn-danger-ghost btn-sm"
              data-testid={`source-remove-${source.sourceId}`}
              disabled={busy}
              onClick={() => onRemove(source.sourceId)}
            >
              移除
            </button>
          )}
        </div>
      </div>

      <div className="small muted mono">{source.locator}</div>
      <div className="small muted" style={{ marginTop: 4 }}>
        {source.kind === 'mcp_dev'
          ? `已探测工具/资源：${source.factCount} 项`
          : `抽取事实：${source.factCount} 条`}{' '}
        · 指纹：{source.digest.slice(0, 18)}
      </div>

      {onSetRole && (
        <div style={{ marginTop: 4 }}>
          <McpRoleSelect
            sourceId={source.sourceId}
            kind={source.kind}
            role={source.role}
            effectiveRole={source.effectiveRole}
            disabled={busy}
            onChangeRole={onSetRole}
          />
        </div>
      )}

      {source.errorMessage && (
        <div className="notice-danger top-gap" role="alert">
          {source.errorMessage}
        </div>
      )}

      {job && (job.status === 'running' || job.status === 'paused' || job.status === 'queued') && (
        <div className="top-gap" data-testid={`job-progress-${job.jobId}`}>
          <div className="small" style={{ display: 'flex', justifyContent: 'space-between' }}>
            <span>
              任务状态：{job.status}（{job.processed}/{job.total}）
            </span>
            <span>{pct}%</span>
          </div>
          <div className="payload-gauge-track">
            <div className="payload-gauge-fill" style={{ width: `${pct}%` }} />
          </div>
          <div className="button-strip">
            {job.status === 'running' ? (
              <button
                type="button"
                className="btn-secondary btn-sm"
                data-testid={`job-pause-${job.jobId}`}
                onClick={() => onControlJob(job.jobId, 'pause')}
              >
                暂停
              </button>
            ) : (
              <button
                type="button"
                className="btn-secondary btn-sm"
                data-testid={`job-resume-${job.jobId}`}
                onClick={() => onControlJob(job.jobId, 'resume')}
              >
                继续
              </button>
            )}
            <button
              type="button"
              className="btn-danger-ghost btn-sm"
              data-testid={`job-cancel-${job.jobId}`}
              onClick={() => onControlJob(job.jobId, 'cancel')}
            >
              取消任务
            </button>
          </div>
        </div>
      )}
    </div>
  );
};
