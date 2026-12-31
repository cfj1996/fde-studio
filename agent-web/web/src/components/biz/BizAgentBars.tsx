import type { FormEvent } from 'react';
import { CheckCircle2, KeyRound, Layers, Send, ShieldCheck } from 'lucide-react';
import type { AvailablePack, BizSessionState, OAuthStatus } from '../../api/bizSessionTypes';
import '../../styles/agentAuth.css';

export interface BizAgentTopBarProps {
  session: BizSessionState | null;
  oauthStatus: OAuthStatus | null;
  packId: string;
  availablePacks: AvailablePack[];
  mobile: boolean;
  onSelectPack: (packId: string) => void;
  onToggleDegraded: (nextDegraded: boolean) => void;
  onStartOAuth: () => void;
  onOpenSheet: () => void;
}

export function BizAgentTopBar({
  session,
  oauthStatus,
  packId,
  availablePacks,
  mobile,
  onSelectPack,
  onToggleDegraded,
  onStartOAuth,
  onOpenSheet,
}: BizAgentTopBarProps) {
  const activePackId = session?.pack_id ?? packId;
  const activePackMeta = availablePacks.find((p) => p.pack_id === activePackId);
  const effectiveSlot = session?.slot || activePackMeta?.slot || 'candidate';
  const slotLabel = effectiveSlot === 'prod' ? '正式版' : '候选验收版';
  const effectiveVersion = session?.pack_version || activePackMeta?.version || '0.2.1';
  const needsAuth = Boolean(session?.oauth_required || (oauthStatus && !oauthStatus.connected));

  const packOptions =
    activePackId && !availablePacks.some((p) => p.pack_id === activePackId)
      ? [{ pack_id: activePackId, title: activePackId, version: effectiveVersion, slot: effectiveSlot }, ...availablePacks]
      : availablePacks;

  return (
    <header className="biz-topbar">
      <div className="biz-topbar-left">
        {packOptions.length > 0 ? (
          <select
            className="biz-pack-select"
            aria-label="切换业务能力包"
            data-testid="pack-switcher"
            value={activePackId}
            onChange={(e) => onSelectPack(e.target.value)}
          >
            {packOptions.map((pack) => (
              <option key={pack.pack_id} value={pack.pack_id}>
                {pack.title && pack.title !== pack.pack_id
                  ? `${pack.title} (${pack.pack_id})`
                  : pack.pack_id}
              </option>
            ))}
          </select>
        ) : (
          <span className="biz-pack-name">{activePackId}</span>
        )}
        <span className="biz-meta-tag">v{effectiveVersion}</span>
        <span
          className={`biz-pill ${effectiveSlot === 'prod' ? 'is-success' : 'is-warn'}`}
          data-testid="pack-slot-badge"
        >
          {slotLabel}
        </span>
        {needsAuth ? (
          <button type="button" className="biz-btn-warn" onClick={onStartOAuth}>
            <KeyRound size={13} aria-hidden="true" />
            <span>重新授权</span>
          </button>
        ) : (
          <span className="biz-pill is-success">
            <ShieldCheck size={13} aria-hidden="true" />
            OAuth 已连接
          </span>
        )}
      </div>
      <div className="biz-topbar-right">
        <div className="biz-mode-switch" role="group" aria-label="交互模式切换">
          <button
            type="button"
            className={!session?.degraded ? 'is-active' : ''}
            onClick={() => onToggleDegraded(false)}
          >
            标准表单
          </button>
          <button
            type="button"
            className={session?.degraded ? 'is-active' : ''}
            onClick={() => onToggleDegraded(true)}
          >
            纯对话降级
          </button>
        </div>
        {mobile && session && !session.degraded && session.a2ui_form && (
          <button type="button" className="biz-btn-secondary" onClick={onOpenSheet}>
            <Layers size={14} aria-hidden="true" />
            打开草稿表单
          </button>
        )}
      </div>
    </header>
  );
}

export interface ComposerBarProps {
  draftInput: string;
  busy: boolean;
  showDegradedFinish: boolean;
  onChange: (val: string) => void;
  onSubmit: (e: FormEvent) => void;
  onQuickPrompt: (text: string) => void;
  onFinishDraft: () => void;
}

export function ComposerBar({
  draftInput,
  busy,
  showDegradedFinish,
  onChange,
  onSubmit,
  onQuickPrompt,
  onFinishDraft,
}: ComposerBarProps) {
  return (
    <div className="biz-composer-wrap">
      <div className="biz-quick-starters">
        {['创建商品并带等级价格', '配置等级价格', '春季外套同名消歧'].map((prompt) => (
          <button
            key={prompt}
            type="button"
            className="biz-chip-btn"
            disabled={busy}
            onClick={() => onQuickPrompt(prompt)}
          >
            {prompt}
          </button>
        ))}
        {showDegradedFinish && (
          <button type="button" className="biz-btn-primary" disabled={busy} onClick={onFinishDraft}>
            <CheckCircle2 size={14} aria-hidden="true" />
            完成填写
          </button>
        )}
      </div>
      <form className="biz-composer" onSubmit={onSubmit}>
        <input
          type="text"
          value={draftInput}
          disabled={busy}
          placeholder="输入业务指令（如：创建商品并带等级价格 / 把黑卡价改成 158）..."
          onChange={(e) => onChange(e.target.value)}
        />
        <button type="submit" className="biz-btn-primary" disabled={busy || !draftInput.trim()}>
          <Send size={14} aria-hidden="true" />
          <span>发送</span>
        </button>
      </form>
    </div>
  );
}
