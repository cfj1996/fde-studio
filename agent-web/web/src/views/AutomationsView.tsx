import React, { useState } from 'react';
import {
  AlertOctagon,
  ArrowRight,
  Clock,
  Pause,
  Play,
  Plus,
  Server,
  ShieldCheck,
} from 'lucide-react';
import { useI18n } from '../i18n';
import type {
  AutomationJob,
  AutomationScopeCap,
  CreateAutomationInput,
  IMChannelType,
} from '../types/workbench';

export interface AutomationsViewProps {
  automations: AutomationJob[];
  onCreateAutomation: (input: CreateAutomationInput) => Promise<void>;
  onToggleStatus: (id: string, nextStatus: 'active' | 'paused') => Promise<void>;
  onRunNow: (id: string) => Promise<void>;
  onOpenWorkspace: (workspaceId: string) => void;
}

export function AutomationsView({
  automations,
  onCreateAutomation,
  onToggleStatus,
  onRunNow,
  onOpenWorkspace,
}: AutomationsViewProps) {
  const { t } = useI18n();
  const [name, setName] = useState('');
  const [cronExpression, setCronExpression] = useState('30 8 * * 1-5');
  const [namespace, setNamespace] = useState('store-replenish');
  const [capabilityScope, setCapabilityScope] = useState<AutomationScopeCap>('stage');
  const [notifyImChannel, setNotifyImChannel] = useState<IMChannelType>('wecom_ws');
  const [prompt, setPrompt] = useState('');
  const [feedback, setFeedback] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [runningId, setRunningId] = useState<string | null>(null);

  const cronPresets = [
    { label: t('auto.create.presetWorkday'), expr: '30 8 * * 1-5' },
    { label: t('auto.create.presetDaily'), expr: '0 22 * * *' },
    { label: t('auto.create.presetWeekly'), expr: '0 9 * * 1' },
  ];

  async function handleCreate(e: React.FormEvent) {
    e.preventDefault();
    if (!name.trim() || !prompt.trim()) return;
    setErrorMsg(null);
    setFeedback(null);
    try {
      await onCreateAutomation({
        name: name.trim(),
        description: t('auto.create.defaultDesc'),
        cronExpression: cronExpression.trim(),
        prompt: prompt.trim(),
        namespace,
        capabilityScope,
        notifyImChannel,
      });
      setName('');
      setPrompt('');
      setFeedback(t('auto.feedbackCreated'));
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : t('auto.errorCreate'));
    }
  }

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
      {/* Safety & Cloud Execution Banner */}
      <div className="wb-banner wb-banner-info">
        <div>
          <div className="wb-row">
            <Server size={16} />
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

      {/* Create New Cloud Cron Automation */}
      <section className="wb-card" aria-label={t('auto.create.aria')}>
        <div className="wb-card-header">
          <h2 className="wb-card-title">
            <Plus size={16} color="#1d4ed8" />
            {t('auto.create.title')}
          </h2>
          <span className="wb-badge wb-badge-neutral">{t('auto.create.badge')}</span>
        </div>

        <form className="wb-stack" onSubmit={handleCreate} data-testid="create-automation-form">
          <div className="wb-grid-2">
            <div>
              <label htmlFor="auto-name" className="wb-muted">
                {t('auto.create.nameLabel')}
              </label>
              <input
                id="auto-name"
                className="wb-input"
                placeholder={t('auto.create.namePlaceholder')}
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
              />
            </div>

            <div>
              <label htmlFor="auto-cron" className="wb-muted">
                {t('auto.create.cronLabel')}
              </label>
              <div className="wb-row">
                <input
                  id="auto-cron"
                  className="wb-input wb-mono"
                  style={{ flex: 1 }}
                  value={cronExpression}
                  onChange={(e) => setCronExpression(e.target.value)}
                  required
                />
                {cronPresets.map((preset) => (
                  <button
                    key={preset.expr}
                    type="button"
                    className="wb-chip"
                    onClick={() => setCronExpression(preset.expr)}
                  >
                    {preset.label}
                  </button>
                ))}
              </div>
            </div>
          </div>

          <div className="wb-grid-3">
            <div>
              <label htmlFor="auto-ns" className="wb-muted">
                {t('auto.create.nsLabel')}
              </label>
              <select
                id="auto-ns"
                className="wb-select"
                value={namespace}
                onChange={(e) => setNamespace(e.target.value)}
              >
                <option value="store-replenish">{t('auto.create.nsReplenish')}</option>
                <option value="mall-listing">{t('auto.create.nsMall')}</option>
                <option value="finance-voucher">{t('auto.create.nsFinance')}</option>
              </select>
            </div>

            <div>
              <label htmlFor="auto-scope" className="wb-muted">
                {t('auto.create.scopeLabel')}
              </label>
              <select
                id="auto-scope"
                className="wb-select"
                value={capabilityScope}
                onChange={(e) => setCapabilityScope(e.target.value as AutomationScopeCap)}
              >
                <option value="read">{t('auto.create.scopeRead')}</option>
                <option value="stage">{t('auto.create.scopeStage')}</option>
              </select>
            </div>

            <div>
              <label htmlFor="auto-im" className="wb-muted">
                {t('auto.create.imLabel')}
              </label>
              <select
                id="auto-im"
                className="wb-select"
                value={notifyImChannel}
                onChange={(e) => setNotifyImChannel(e.target.value as IMChannelType)}
              >
                <option value="wecom_ws">{t('auto.create.imWecom')}</option>
                <option value="dingtalk_stream">{t('auto.create.imDingtalk')}</option>
                <option value="feishu_ws">{t('auto.create.imFeishu')}</option>
              </select>
            </div>
          </div>

          <div>
            <label htmlFor="auto-prompt" className="wb-muted">
              {t('auto.create.promptLabel')}
            </label>
            <textarea
              id="auto-prompt"
              rows={2}
              className="wb-textarea"
              placeholder={t('auto.create.promptPlaceholder')}
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              required
            />
          </div>

          <div className="wb-row-between">
            <span className="wb-muted">{t('auto.create.securityNote')}</span>
            <button type="submit" className="wb-btn wb-btn-primary">
              <Plus size={14} />
              {t('auto.create.submitBtn')}
            </button>
          </div>
        </form>
      </section>

      {/* Automations List + Run History & Triage Inbox Results */}
      <div className="wb-stack">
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
                    <span className="wb-mono">{job.cronExpression}</span> · {job.cronHuman} ·{' '}
                    {t('auto.card.nextRun', { time: job.nextRunAt })}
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
                    disabled={runningId === job.id}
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
                <strong>{t('auto.card.promptPrefix')}</strong>
                {job.prompt}
              </div>

              {/* Run History & Triage Inbox Results */}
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
                          <span className="wb-mono wb-muted">
                            {run.startedAt} · {run.runId}
                          </span>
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
