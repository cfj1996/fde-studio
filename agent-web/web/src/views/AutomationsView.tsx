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

const CRON_PRESETS = [
  { label: '工作日 08:30', expr: '30 8 * * 1-5' },
  { label: '每日 22:00', expr: '0 22 * * *' },
  { label: '每周一 09:00', expr: '0 9 * * 1' },
];

export function AutomationsView({
  automations,
  onCreateAutomation,
  onToggleStatus,
  onRunNow,
  onOpenWorkspace,
}: AutomationsViewProps) {
  const [name, setName] = useState('');
  const [cronExpression, setCronExpression] = useState('30 8 * * 1-5');
  const [namespace, setNamespace] = useState('store-replenish');
  const [capabilityScope, setCapabilityScope] = useState<AutomationScopeCap>('stage');
  const [notifyImChannel, setNotifyImChannel] = useState<IMChannelType>('wecom_ws');
  const [prompt, setPrompt] = useState('');
  const [feedback, setFeedback] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [runningId, setRunningId] = useState<string | null>(null);

  async function handleCreate(e: React.FormEvent) {
    e.preventDefault();
    if (!name.trim() || !prompt.trim()) return;
    setErrorMsg(null);
    setFeedback(null);
    try {
      await onCreateAutomation({
        name: name.trim(),
        description: '服务端 Cron 云端定时巡检（合盖关机持续运行，权限封顶 read/stage）',
        cronExpression: cronExpression.trim(),
        prompt: prompt.trim(),
        namespace,
        capabilityScope,
        notifyImChannel,
      });
      setName('');
      setPrompt('');
      setFeedback('云端定时任务已创建并在服务端调度器注册（合盖关机不中断，严禁夜间自动写库）。');
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '创建定时任务失败');
    }
  }

  async function handleRun(id: string) {
    setErrorMsg(null);
    setFeedback(null);
    setRunningId(id);
    try {
      await onRunNow(id);
      setFeedback('已触发云端立即巡检，异常发现已自动写入首页「待办收件箱」。');
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '触发失败');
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
      setFeedback(`任务「${job.name}」已${next === 'paused' ? '暂停' : '恢复运行'}。`);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '状态切换失败');
    }
  }

  return (
    <div className="wb-stack" data-testid="automations-view">
      {/* Safety & Cloud Execution Banner */}
      <div className="wb-banner wb-banner-info">
        <div>
          <div className="wb-row">
            <Server size={16} />
            <strong>云端服务端定时巡检（合盖/关机不中断）</strong>
            <span className="wb-badge wb-badge-success" data-testid="automation-safety-badge">
              <ShieldCheck size={12} />
              仅限只读/生成草稿（禁止夜间自动写库）
            </span>
          </div>
          <div style={{ marginTop: 4, fontSize: 12.5 }}>
            由服务端分布式锁 Cron 引擎执行，每次运行前实时校验创建人 `pe`
            未撤权；发现异常写入待办收件箱，无异常静默归档不打扰。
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
      <section className="wb-card" aria-label="新建云端定时任务">
        <div className="wb-card-header">
          <h2 className="wb-card-title">
            <Plus size={16} color="#1d4ed8" />
            新建云端 Cron 定时任务
          </h2>
          <span className="wb-badge wb-badge-neutral">仅允许 read / stage</span>
        </div>

        <form className="wb-stack" onSubmit={handleCreate} data-testid="create-automation-form">
          <div className="wb-grid-2">
            <div>
              <label htmlFor="auto-name" className="wb-muted">
                任务名称
              </label>
              <input
                id="auto-name"
                className="wb-input"
                placeholder="例如：每日 08:00 华东门店缺货草稿巡检"
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
              />
            </div>

            <div>
              <label htmlFor="auto-cron" className="wb-muted">
                Cron 表达式（5 段标准格式）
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
                {CRON_PRESETS.map((preset) => (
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
                业务能力域 Namespace
              </label>
              <select
                id="auto-ns"
                className="wb-select"
                value={namespace}
                onChange={(e) => setNamespace(e.target.value)}
              >
                <option value="store-replenish">store-replenish（门店补货与效期调价）</option>
                <option value="mall-listing">mall-listing（商城选品与活动价）</option>
                <option value="finance-voucher">finance-voucher（财务损耗凭证）</option>
              </select>
            </div>

            <div>
              <label htmlFor="auto-scope" className="wb-muted">
                权限封顶（严禁夜间写库/审批）
              </label>
              <select
                id="auto-scope"
                className="wb-select"
                value={capabilityScope}
                onChange={(e) => setCapabilityScope(e.target.value as AutomationScopeCap)}
              >
                <option value="read">read · 仅只读巡检与异常简报</option>
                <option value="stage">stage · 允许生成草稿等待人工核验</option>
              </select>
            </div>

            <div>
              <label htmlFor="auto-im" className="wb-muted">
                异常简报联动 IM 长连接通道
              </label>
              <select
                id="auto-im"
                className="wb-select"
                value={notifyImChannel}
                onChange={(e) => setNotifyImChannel(e.target.value as IMChannelType)}
              >
                <option value="wecom_ws">企业微信智能机器人长连接 (wecom_ws)</option>
                <option value="dingtalk_stream">钉钉 Stream 长连接 (dingtalk_stream)</option>
                <option value="feishu_ws">飞书官方长连接 (feishu_ws)</option>
              </select>
            </div>
          </div>

          <div>
            <label htmlFor="auto-prompt" className="wb-muted">
              巡检业务指令
            </label>
            <textarea
              id="auto-prompt"
              rows={2}
              className="wb-textarea"
              placeholder="描述需要定时检查的指标、异常阈值与草稿生成规则..."
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              required
            />
          </div>

          <div className="wb-row-between">
            <span className="wb-muted">
              安全约束：服务端强制校验 `capabilityScope ∈ {'{read, stage}'}`，绝不放行 `approve`。
            </span>
            <button type="submit" className="wb-btn wb-btn-primary">
              <Plus size={14} />
              创建云端定时任务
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
                        ? '运行中（云端）'
                        : isRevoked
                          ? '已因撤权自动暂停'
                          : '已暂停'}
                    </span>
                    <span className="wb-badge wb-badge-info">
                      仅限只读/生成草稿 · {job.capabilityScope}
                    </span>
                  </div>
                  <div className="wb-muted" style={{ marginTop: 4 }}>
                    <Clock size={12} style={{ verticalAlign: 'middle', marginRight: 4 }} />
                    <span className="wb-mono">{job.cronExpression}</span> · {job.cronHuman} ·
                    下次执行：{job.nextRunAt}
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
                        暂停
                      </>
                    ) : (
                      <>
                        <Play size={13} />
                        恢复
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
                    {runningId === job.id ? '执行中...' : '立即执行'}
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
                    <span>
                      {job.pauseReason ??
                        '创建人权限已撤权（pe revoked），服务端已自动暂停此定时任务。'}
                    </span>
                  </div>
                  <span className="wb-badge wb-badge-danger">AUTO PAUSED</span>
                </div>
              )}

              <div style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
                <strong>指令：</strong>
                {job.prompt}
              </div>

              {/* Run History & Triage Inbox Results */}
              <div>
                <div className="wb-muted" style={{ marginBottom: 6, fontWeight: 600 }}>
                  最近执行记录与 Triage Inbox 产出（{job.runs.length}）
                </div>
                {job.runs.length === 0 ? (
                  <div className="wb-muted">尚未执行过，可点击「立即执行」试跑。</div>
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
                              ? '写入待办收件箱'
                              : run.status === 'blocked_revoked'
                                ? '撤权拦截'
                                : '无异常静默归档'}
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
                              打开产出草稿 ({run.draftWorkspaceId})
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
