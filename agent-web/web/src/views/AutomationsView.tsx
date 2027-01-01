import { useState } from 'react';
import {
  AlertOctagon,
  ArrowRight,
  Bell,
  Clock,
  Pause,
  Play,
  ShieldCheck,
} from 'lucide-react';
import { useI18n } from '../i18n';
import type { AutomationJob } from '../types/workbench';

export interface AutomationsViewProps {
  automations: AutomationJob[];
  onToggleStatus: (id: string, nextStatus: 'active' | 'paused') => Promise<void>;
  onRunNow: (id: string) => Promise<void>;
  onOpenWorkspace: (workspaceId: string) => void;
}

export function AutomationsView({
  automations,
  onToggleStatus,
  onRunNow,
  onOpenWorkspace,
}: AutomationsViewProps) {
  const { t } = useI18n();
  const [feedback, setFeedback] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [runningId, setRunningId] = useState<string | null>(null);

  async function handleRun(id: string) {
    setErrorMsg(null);
    setFeedback(null);
    setRunningId(id);
    try {
      await onRunNow(id);
      setFeedback(t('auto.feedbackRun'));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : t('auto.errorRun'));
    } finally {
      setRunningId(null);
    }
  }

  async function handleToggle(job: AutomationJob) {
    setErrorMsg(null);
    setFeedback(null);
    const next = job.status === 'active' ? 'paused' : 'active';
    try {
      await onToggleStatus(job.id, next);
      setFeedback(
        next === 'paused'
          ? t('auto.feedbackPaused', { name: job.name })
          : t('auto.feedbackResumed', { name: job.name }),
      );
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : t('auto.errorToggle'));
    }
  }

  return (
    <div className="wb-stack" data-testid="automations-view">
      <div className="wb-banner wb-banner-info">
        <div>
          <div className="wb-row">
            <Bell size={16} />
            <strong>{t('auto.bannerTitle')}</strong>
            <span className="wb-badge wb-badge-success" data-testid="automation-safety-badge">
              <ShieldCheck size={12} />
              {t('auto.safetyBadge')}
            </span>
          </div>
          <div style={{ marginTop: 4, fontSize: 12.5 }}>
            {t('auto.bannerDesc')}
          </div>
        </div>
      </div>

      {feedback && <div className="wb-banner wb-banner-success">{feedback}</div>}
      {errorMsg && (
        <div className="wb-banner wb-banner-danger" role="alert">
          {errorMsg}
        </div>
      )}

      <div className="wb-stack">
        {automations.length === 0 && (
          <div className="wb-card wb-muted">暂无可订阅的企业提醒规则，规则由企业管理员在 FDE 中台统一发布。</div>
        )}
        {automations.map((job) => {
          const isRevoked = job.status === 'auto_paused_revoked';
          return (
            <article
              key={job.id}
              className="wb-card wb-stack"
              data-testid={`automation-card-${job.id}`}
            >
              <div className="wb-row-between">
                <div>
                  <div className="wb-row">
                    <h3 className="wb-card-title">{job.name}</h3>
                    <span
                      className={`wb-badge ${
                        job.status === 'active'
                          ? 'wb-badge-success'
                          : isRevoked
                            ? 'wb-badge-danger'
                            : 'wb-badge-warning'
                      }`}
                    >
                      {job.status === 'active'
                        ? t('auto.card.statusActive')
                        : isRevoked
                          ? t('auto.card.statusRevoked')
                          : t('auto.card.statusPaused')}
                    </span>
                    <span className="wb-badge wb-badge-info">
                      {t('auto.card.scopeBadge', { scope: job.capabilityScope })}
                    </span>
                  </div>
                  <div className="wb-muted" style={{ marginTop: 4 }}>
                    <Clock size={12} style={{ verticalAlign: 'middle', marginRight: 4 }} />
                    {job.cronHuman} · {t('auto.card.nextRun', { time: job.nextRunAt })}
                  </div>
                </div>

                <div className="wb-row">
                  <button
                    type="button"
                    className="wb-btn wb-btn-sm"
                    disabled={isRevoked}
                    onClick={() => void handleToggle(job)}
                    data-testid={`toggle-automation-${job.id}`}
                  >
                    {job.status === 'active' ? (
                      <>
                        <Pause size={13} />
                        {t('auto.card.pauseBtn')}
                      </>
                    ) : (
                      <>
                        <Play size={13} />
                        {t('auto.card.resumeBtn')}
                      </>
                    )}
                  </button>
                  <button
                    type="button"
                    className="wb-btn wb-btn-primary wb-btn-sm"
                    disabled={runningId === job.id || isRevoked}
                    onClick={() => void handleRun(job.id)}
                    data-testid={`run-now-${job.id}`}
                  >
                    <Play size={13} />
                    {runningId === job.id ? t('auto.card.runningBtn') : t('auto.card.runNowBtn')}
                  </button>
                </div>
              </div>

              {isRevoked && (
                <div
                  className="wb-banner wb-banner-danger"
                  data-testid={`revoked-banner-${job.id}`}
                >
                  <div className="wb-row">
                    <AlertOctagon size={15} />
                    <span>{job.pauseReason ?? t('auto.card.revokedDefault')}</span>
                  </div>
                  <span className="wb-badge wb-badge-danger">{t('auto.card.revokedBadge')}</span>
                </div>
              )}

              <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
                {job.description || job.prompt}
              </div>

              <div>
                <div className="wb-muted" style={{ marginBottom: 6, fontWeight: 600 }}>
                  {t('auto.card.runsTitle', { count: job.runs.length })}
                </div>
                {job.runs.length === 0 ? (
                  <div className="wb-muted">{t('auto.card.runsEmpty')}</div>
                ) : (
                  <div className="wb-item-list">
                    {job.runs.map((run) => (
                      <div key={run.runId} className="wb-list-tile" style={{ padding: '8px 10px' }}>
                        <div className="wb-row-between">
                          <span className="wb-mono wb-muted">{run.startedAt}</span>
                          <span
                            className={`wb-badge ${
                              run.status === 'findings_triaged'
                                ? 'wb-badge-warning'
                                : run.status === 'blocked_revoked'
                                  ? 'wb-badge-danger'
                                  : 'wb-badge-neutral'
                            }`}
                          >
                            {run.status === 'findings_triaged'
                              ? t('auto.card.runTriaged')
                              : run.status === 'blocked_revoked'
                                ? t('auto.card.runBlocked')
                                : t('auto.card.runSilent')}
                          </span>
                        </div>
                        <div style={{ fontSize: 12.5 }}>{run.summary}</div>
                        {run.draftWorkspaceId && (
                          <div>
                            <button
                              type="button"
                              className="wb-btn wb-btn-sm"
                              onClick={() => onOpenWorkspace(run.draftWorkspaceId!)}
                            >
                              {t('auto.card.openDraft', { workspaceId: run.draftWorkspaceId })}
                              <ArrowRight size={13} />
                            </button>
                          </div>
                        )}
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </article>
          );
        })}
      </div>
    </div>
  );
}
