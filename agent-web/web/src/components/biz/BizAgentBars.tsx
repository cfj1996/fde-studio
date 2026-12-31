import type { FormEvent, ReactNode } from 'react';
import { CheckCircle2, KeyRound, Layers, Send, ShieldCheck } from 'lucide-react';
import type { AvailablePack, BizSessionState, OAuthStatus, PackCapabilities } from '../../api/bizSessionTypes';
import '../../styles/agentAuth.css';

export const DEFAULT_QUICK_PROMPTS: readonly string[] = [
  '查询数据',
  '发起业务操作',
  '查看待审批任务',
];

export function deriveQuickPrompts(capabilities: PackCapabilities | null): string[] {
  if (!capabilities?.operations?.length) {
    return [...DEFAULT_QUICK_PROMPTS];
  }
  const seen = new Set<string>();
  const prompts: string[] = [];
  for (const op of capabilities.operations) {
    const title = op.title?.trim();
    if (!title || seen.has(title)) continue;
    seen.add(title);
    prompts.push(title);
    if (prompts.length >= 3) break;
  }
  return prompts.length > 0 ? prompts : [...DEFAULT_QUICK_PROMPTS];
}

export interface BizAgentTopBarProps {
  session: BizSessionState | null;
  oauthStatus: OAuthStatus | null;
  packId: string;
  availablePacks: AvailablePack[];
  mobile: boolean;
  utilitySlot?: ReactNode;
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
  utilitySlot,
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
    <header className="biz-topbar" data-testid="biz-agent-topbar">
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
            平台已授权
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
        {utilitySlot && (
          <>
            <span className="biz-topbar-divider" aria-hidden="true" />
            {utilitySlot}
          </>
        )}
      </div>
    </header>
  );
}

export interface ComposerBarProps {
  draftInput: string;
  busy: boolean;
  showDegradedFinish: boolean;
  quickPrompts?: readonly string[];
  onChange: (val: string) => void;
  onSubmit: (e: FormEvent) => void;
  onQuickPrompt: (text: string) => void;
  onFinishDraft: () => void;
}

export function ComposerBar({
  draftInput,
  busy,
  showDegradedFinish,
  quickPrompts = DEFAULT_QUICK_PROMPTS,
  onChange,
  onSubmit,
  onQuickPrompt,
  onFinishDraft,
}: ComposerBarProps) {
  const prompts = quickPrompts.length > 0 ? quickPrompts : DEFAULT_QUICK_PROMPTS;
  return (
    <div className="biz-composer-wrap">
      <div className="biz-quick-starters" data-testid="biz-quick-prompts">
        {prompts.map((prompt) => (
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
          placeholder="输入业务指令，例如查询数据或发起业务操作..."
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
