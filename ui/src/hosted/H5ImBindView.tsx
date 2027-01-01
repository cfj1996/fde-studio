import { useState } from 'react';
import { CheckCircle2, ShieldAlert, ShieldCheck } from 'lucide-react';

export interface H5ImBindViewProps {
  bindCode: string;
  legacyBindRejected: boolean;
  onConfirmBind: (bindCode: string) => Promise<{ channel?: string; external_user_id?: string } | void>;
  onGoHome: () => void;
}

export function H5ImBindView({
  bindCode,
  legacyBindRejected,
  onConfirmBind,
  onGoHome,
}: H5ImBindViewProps) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [boundInfo, setBoundInfo] = useState<{ channel?: string; external_user_id?: string } | null>(null);

  if (legacyBindRejected) {
    return (
      <section className="h5-card" data-testid="h5-bind-legacy-rejected">
        <div className="h5-card-head">
          <ShieldAlert size={18} aria-hidden="true" />
          <h2 className="h5-card-title">绑定链接已拒绝（不安全参数）</h2>
        </div>
        <p className="h5-card-desc">
          明文 <code>bind_im_user</code> 绑定方式已永久禁用。请回到企微/钉钉/飞书机器人对话中重新获取 5 分钟一次性签名绑定链接。
        </p>
        <button type="button" className="h5-btn-secondary h5-btn-full" onClick={onGoHome}>
          返回首页
        </button>
      </section>
    );
  }

  if (!bindCode) {
    return (
      <section className="h5-card" data-testid="h5-bind-missing">
        <div className="h5-card-head">
          <ShieldAlert size={18} aria-hidden="true" />
          <h2 className="h5-card-title">缺少有效绑定码</h2>
        </div>
        <p className="h5-card-desc">请通过 IM 机器人发送的专属一次性绑定链接进入此页面。</p>
        <button type="button" className="h5-btn-secondary h5-btn-full" onClick={onGoHome}>
          返回首页
        </button>
      </section>
    );
  }

  const handleConfirm = async () => {
    setBusy(true);
    setError(null);
    try {
      const res = await onConfirmBind(bindCode);
      setBoundInfo(res ?? {});
    } catch (err) {
      setError(err instanceof Error ? err.message : '绑定失败，绑定码可能已过期或已被其他账号占用');
    } finally {
      setBusy(false);
    }
  };

  if (boundInfo) {
    return (
      <section className="h5-card" data-testid="h5-bind-success">
        <div className="h5-card-head">
          <CheckCircle2 size={18} aria-hidden="true" />
          <h2 className="h5-card-title">IM 账号绑定成功</h2>
        </div>
        <p className="h5-card-desc">
          您的企业身份已完成双向安全绑定，后续在企微/钉钉/飞书中的审批与对话将同步至您的唯一单会话时间线。
        </p>
        <button type="button" className="h5-btn-primary h5-btn-full" onClick={onGoHome}>
          查看待办与快捷办理
        </button>
      </section>
    );
  }

  return (
    <section className="h5-card" data-testid="h5-bind-view">
      <div className="h5-card-head">
        <ShieldCheck size={18} aria-hidden="true" />
        <h2 className="h5-card-title">确认绑定企业 IM 账号</h2>
      </div>
      <p className="h5-card-desc">
        一次性签名校验码有效期 5 分钟，核销后立即失效；若该 IM 账号已绑定其他员工，系统将自动拒绝以防劫持。
      </p>
      {error && (
        <div className="h5-alert is-danger" role="alert">
          {error}
        </div>
      )}
      <button
        type="button"
        className="h5-btn-primary h5-btn-full"
        disabled={busy}
        onClick={() => void handleConfirm()}
        data-testid="h5-bind-confirm-btn"
      >
        {busy ? '正在核验签名绑定码…' : '确认绑定当前登录账号'}
      </button>
    </section>
  );
}
