import { useState, type FormEvent } from 'react';
import { CheckCircle2, KeyRound, ListChecks, Lock, Sparkles } from 'lucide-react';
import type {
  EmployeeLoginPayload,
  HostedDisambiguateCandidate,
  HostedExecutionReport,
} from './hostedTypes';

export interface HostedLoginCardProps {
  busy: boolean;
  error?: string | null;
  onSubmit: (payload: EmployeeLoginPayload) => Promise<void> | void;
}

export function HostedLoginCard({ busy, error, onSubmit }: HostedLoginCardProps) {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [tenantId, setTenantId] = useState('');

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    const trimmedUser = username.trim();
    if (!trimmedUser) return;
    const payload: EmployeeLoginPayload = {
      username: trimmedUser,
      user_id: trimmedUser,
      ...(password ? { password } : {}),
      ...(tenantId.trim() ? { tenant_id: tenantId.trim() } : {}),
    };
    void onSubmit(payload);
  };

  return (
    <section className="h5-card h5-login-card" data-testid="hosted-login-card" aria-label="员工登录">
      <div className="h5-card-head">
        <Lock size={16} aria-hidden="true" />
        <h2 className="h5-card-title">请先完成员工身份登录</h2>
      </div>
      <p className="h5-card-desc">登录会话采用服务端 HttpOnly Cookie 保护，浏览器不保存任何令牌。</p>
      {error && (
        <div className="h5-alert is-danger" role="alert">
          {error}
        </div>
      )}
      <form className="h5-login-form" onSubmit={handleSubmit}>
        <label className="h5-field">
          <span>员工账号</span>
          <input
            type="text"
            autoComplete="username"
            placeholder="请输入员工账号或邮箱"
            value={username}
            disabled={busy}
            onChange={(e) => setUsername(e.target.value)}
          />
        </label>
        <label className="h5-field">
          <span>密码</span>
          <input
            type="password"
            autoComplete="current-password"
            placeholder="请输入登录密码"
            value={password}
            disabled={busy}
            onChange={(e) => setPassword(e.target.value)}
          />
        </label>
        <label className="h5-field">
          <span>租户标识（可选）</span>
          <input
            type="text"
            placeholder="默认使用当前租户"
            value={tenantId}
            disabled={busy}
            onChange={(e) => setTenantId(e.target.value)}
          />
        </label>
        <button
          type="submit"
          className="h5-btn-primary h5-btn-full"
          disabled={busy || !username.trim()}
        >
          {busy ? '正在登录…' : '登录并继续'}
        </button>
      </form>
    </section>
  );
}

export function HostedOAuthPrompt({
  busy,
  onAuthorize,
}: {
  busy: boolean;
  onAuthorize: () => void;
}) {
  return (
    <section className="h5-card h5-oauth-card" data-testid="hosted-oauth-card">
      <div className="h5-card-head">
        <KeyRound size={16} aria-hidden="true" />
        <h3 className="h5-card-title">需要业务平台 OAuth 授权</h3>
      </div>
      <p className="h5-card-desc">请先完成个人身份 OAuth 授权（凭证仅存服务端），授权完成后自动返回当前页面。</p>
      <button type="button" className="h5-btn-primary h5-btn-full" disabled={busy} onClick={onAuthorize}>
        去授权
      </button>
    </section>
  );
}

export function HostedExecutionBanner({
  report,
  busy,
  onTriggerRecommendation,
}: {
  report: HostedExecutionReport;
  busy: boolean;
  onTriggerRecommendation: (opId: string, title: string) => void;
}) {
  return (
    <section className="h5-card h5-report-card" data-testid="hosted-execution-report">
      <div className="h5-report-head">
        <div className="h5-card-head">
          <CheckCircle2 size={16} aria-hidden="true" />
          <h3 className="h5-card-title">执行结果：{report.status}</h3>
        </div>
        <span className={`h5-pill ${report.readback_verified ? 'is-success' : 'is-warn'}`}>
          {report.readback_verified ? '回读已核实' : '回读待确认'}
        </span>
      </div>
      {report.steps.length > 0 && (
        <ul className="h5-step-list">
          {report.steps.map((step) => (
            <li key={`${step.aspect}-${step.op_id}`} className="h5-step-row">
              <span>{step.op_id}</span>
              <span className="h5-meta-tag">{step.status}</span>
            </li>
          ))}
        </ul>
      )}
      {report.recommendations && report.recommendations.length > 0 && (
        <div className="h5-rec-box">
          <div className="h5-rec-title">
            <Sparkles size={13} aria-hidden="true" />
            <span>推荐下一步</span>
          </div>
          <div className="h5-chip-row">
            {report.recommendations.map((rec) => {
              const label = rec.title || rec.reason || rec.op_id;
              return (
                <button
                  key={rec.id}
                  type="button"
                  className="h5-chip-btn"
                  disabled={busy}
                  onClick={() => onTriggerRecommendation(rec.op_id, label)}
                >
                  {label}
                </button>
              );
            })}
          </div>
        </div>
      )}
    </section>
  );
}

export function HostedDisambiguateCard({
  candidates,
  busy,
  onSelect,
}: {
  candidates: HostedDisambiguateCandidate[];
  busy: boolean;
  onSelect: (id: string, label: string) => void;
}) {
  return (
    <section className="h5-card" data-testid="hosted-disambiguate-card">
      <div className="h5-card-head">
        <ListChecks size={16} aria-hidden="true" />
        <h3 className="h5-card-title">请选择目标对象</h3>
      </div>
      <div className="h5-cand-list">
        {candidates.map((cand) => (
          <button
            key={cand.id}
            type="button"
            className="h5-cand-btn"
            disabled={busy}
            onClick={() => onSelect(cand.id, cand.label)}
          >
            <div className="h5-cand-label">{cand.label}</div>
            <div className="h5-chip-row">
              {Object.entries(cand.fields ?? {}).map(([k, v]) => (
                <span key={k} className="h5-meta-tag">
                  {k}: {v}
                </span>
              ))}
            </div>
          </button>
        ))}
      </div>
    </section>
  );
}
