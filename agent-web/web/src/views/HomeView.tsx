import React, { useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowRight,
  Camera,
  CheckCircle2,
  ClipboardCheck,
  FileEdit,
  Mic,
  Send,
  ShieldCheck,
  Sparkles,
  Zap,
} from 'lucide-react';
import { countWorkspaceDirtyFields } from '../data/demoData';
import { useI18n } from '../i18n';
import type {
  AssetRef,
  AssistantMessage,
  BusinessCapability,
  InboxBriefing,
  PendingApprovalCard,
  SseConnectionState,
  WorkspaceTab,
} from '../types/workbench';

export interface HomeViewProps {
  globalMessages: AssistantMessage[];
  windowTurns: number;
  memoryCount: number;
  globalSseState: SseConnectionState;
  globalLastEventId: string;
  pendingApprovals: PendingApprovalCard[];
  briefings: InboxBriefing[];
  workspaces: WorkspaceTab[];
  capabilities: BusinessCapability[];
  onSendGlobalCommand: (content: string, assetRefs?: AssetRef[]) => Promise<void>;
  onVoiceAsr: () => Promise<string>;
  onPhotoOcr: (file: File) => Promise<{ extractedText: string; assetRef: AssetRef }>;
  onOpenWorkspace: (workspaceId: string) => void;
  onDecideApproval: (changeId: string, decision: 'approved' | 'rejected') => Promise<void>;
  onLaunchCapability: (cap: BusinessCapability) => void;
}

export function HomeView({
  globalMessages,
  windowTurns,
  memoryCount,
  globalSseState,
  globalLastEventId,
  pendingApprovals,
  briefings,
  workspaces,
  capabilities,
  onSendGlobalCommand,
  onVoiceAsr,
  onPhotoOcr,
  onOpenWorkspace,
  onDecideApproval,
  onLaunchCapability,
}: HomeViewProps) {
  const { t } = useI18n();
  const [commandInput, setCommandInput] = useState('');
  const [attachedAssets, setAttachedAssets] = useState<AssetRef[]>([]);
  const [commandStatus, setCommandStatus] = useState<string | null>(null);
  const [commandError, setCommandError] = useState<string | null>(null);
  const [isSending, setIsSending] = useState(false);
  const photoInputRef = useRef<HTMLInputElement | null>(null);

  const pendingOnly = pendingApprovals.filter((a) => a.status === 'pending');
  const quickPrompts = [
    t('home.quickPrompt1'),
    t('home.quickPrompt2'),
    t('home.quickPrompt3'),
  ];

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const trimmed = commandInput.trim();
    if (!trimmed || isSending) return;
    setCommandError(null);
    setIsSending(true);
    try {
      await onSendGlobalCommand(trimmed, attachedAssets.length > 0 ? attachedAssets : undefined);
      setCommandInput('');
      setAttachedAssets([]);
      setCommandStatus(t('home.statusRouted'));
    } catch (err) {
      setCommandError(err instanceof Error ? err.message : t('home.statusSendError'));
    } finally {
      setIsSending(false);
    }
  }

  async function handleVoiceClick() {
    setCommandError(null);
    const text = await onVoiceAsr();
    setCommandInput(text);
    setCommandStatus(t('home.statusVoiceDone'));
  }

  async function handlePhotoChange(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    setCommandError(null);
    try {
      const result = await onPhotoOcr(file);
      setAttachedAssets((prev) => [result.assetRef, ...prev]);
      setCommandInput((prev) => (prev ? `${prev} ${result.extractedText}` : result.extractedText));
      setCommandStatus(t('home.statusPhotoDone', { assetId: result.assetRef.assetId }));
    } catch (err) {
      setCommandError(err instanceof Error ? err.message : t('home.statusPhotoError'));
    } finally {
      e.target.value = '';
    }
  }

  const latestAssistantMessages = globalMessages.slice(-2);

  return (
    <div className="wb-stack" data-testid="home-view">
      {/* Top Global Assistant Command Bar (Rolling single assistant, NOT a blank chat screen) */}
      <section className="wb-command-bar" aria-label={t('home.commandBarAria')}>
        <div className="wb-row-between">
          <div className="wb-row">
            <Sparkles size={17} color="#1d4ed8" />
            <strong>{t('home.commandBarTitle')}</strong>
            <span className="wb-badge wb-badge-info">
              {t('home.windowBadge', { turns: windowTurns, memories: memoryCount })}
            </span>
          </div>
          <div className="wb-row">
            <span className="wb-badge wb-badge-success">
              <ShieldCheck size={12} />
              {t('home.tokenCapBadge')}
            </span>
            {globalSseState !== 'idle' && (
              <span className="wb-badge wb-badge-neutral" data-testid="global-sse-status">
                {t('home.sseStatus', { state: globalSseState })}
                {globalLastEventId ? ` · #${globalLastEventId}` : ''}
              </span>
            )}
          </div>
        </div>

        <form className="wb-command-form" onSubmit={handleSubmit}>
          <input
            id="global-command-input"
            aria-label={t('home.inputAria')}
            className="wb-command-input"
            placeholder={t('home.inputPlaceholder')}
            value={commandInput}
            onChange={(e) => setCommandInput(e.target.value)}
          />
          <div className="wb-row">
            <button
              type="button"
              className="wb-btn"
              onClick={handleVoiceClick}
              aria-label={t('home.voiceBtnAria')}
            >
              <Mic size={15} />
              {t('home.voiceBtn')}
            </button>
            <button
              type="button"
              className="wb-btn"
              onClick={() => photoInputRef.current?.click()}
              aria-label={t('home.photoBtnAria')}
            >
              <Camera size={15} />
              {t('home.photoBtn')}
            </button>
            <input
              ref={photoInputRef}
              type="file"
              accept="image/*"
              style={{ display: 'none' }}
              data-testid="home-photo-ocr-input"
              onChange={handlePhotoChange}
            />
            <button
              type="submit"
              className="wb-btn wb-btn-primary"
              disabled={isSending || !commandInput.trim()}
            >
              <Send size={15} />
              {isSending ? t('home.sendingBtn') : t('home.sendBtn')}
            </button>
          </div>
        </form>

        <div className="wb-row">
          <span className="wb-muted">{t('home.quickPromptsLabel')}</span>
          {quickPrompts.map((prompt) => (
            <button
              key={prompt}
              type="button"
              className="wb-chip"
              onClick={() => setCommandInput(prompt)}
            >
              {prompt}
            </button>
          ))}
        </div>

        {attachedAssets.length > 0 && (
          <div className="wb-row" data-testid="home-attached-assets">
            {attachedAssets.map((ref) => (
              <span key={ref.assetId} className="wb-badge wb-badge-info">
                {t('home.assetRefBadge', { mode: ref.mode, name: ref.fileName ?? ref.assetId })}
              </span>
            ))}
          </div>
        )}

        {commandStatus && <div className="wb-banner wb-banner-info">{commandStatus}</div>}
        {commandError && (
          <div className="wb-banner wb-banner-danger" role="alert">
            {commandError}
          </div>
        )}

        {/* Compact Global Assistant Reply Strip */}
        {latestAssistantMessages.length > 0 && (
          <div className="wb-stack" style={{ gap: 8 }} data-testid="global-assistant-feed">
            {latestAssistantMessages.map((msg) => (
              <div
                key={msg.id}
                className={`wb-msg ${msg.role === 'user' ? 'wb-msg-user' : 'wb-msg-assistant'}`}
              >
                <div className="wb-row-between" style={{ marginBottom: 4 }}>
                  <strong style={{ fontSize: 12 }}>
                    {msg.role === 'user' ? t('common.me') : t('home.assistantGlobalSender')}
                  </strong>
                  <span className="wb-muted">{msg.createdAt}</span>
                </div>
                <div>{msg.content}</div>
              </div>
            ))}
          </div>
        )}
      </section>

      {/* 3 Structured Zero-Typing Workbench Cards */}
      <div className="wb-home-grid">
        {/* Card 1: Pending Action Inbox (Approvals + Cloud Automation / Patrol Briefings) */}
        <section className="wb-card" aria-label={t('home.inbox.aria')} data-testid="card-pending-inbox">
          <div className="wb-card-header">
            <h2 className="wb-card-title">
              <ClipboardCheck size={17} color="#1d4ed8" />
              {t('home.inbox.title')}
            </h2>
            <span className="wb-badge wb-badge-warning">
              {t('home.inbox.badge', { approvals: pendingOnly.length, briefings: briefings.length })}
            </span>
          </div>

          <div className="wb-item-list">
            {pendingApprovals.map((appr) => (
              <article key={appr.changeId} className="wb-list-tile" data-testid={`approval-${appr.changeId}`}>
                <div className="wb-row-between">
                  <strong style={{ fontSize: 13.5 }}>{appr.title}</strong>
                  <span
                    className={`wb-badge ${
                      appr.status === 'pending'
                        ? 'wb-badge-warning'
                        : appr.status === 'approved'
                          ? 'wb-badge-success'
                          : 'wb-badge-danger'
                    }`}
                  >
                    {appr.status === 'pending'
                      ? t('home.inbox.statusPending')
                      : appr.status === 'approved'
                        ? t('home.inbox.statusApproved')
                        : t('home.inbox.statusRejected')}
                  </span>
                </div>
                <div className="wb-muted">
                  {t('home.inbox.meta', {
                    requester: appr.requester,
                    createdAt: appr.createdAt,
                    diffCount: appr.diffCount,
                  })}
                </div>
                <div style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>{appr.summary}</div>
                <div className="wb-row">
                  {appr.status === 'pending' ? (
                    <>
                      <button
                        type="button"
                        className="wb-btn wb-btn-primary wb-btn-sm"
                        onClick={() => onDecideApproval(appr.changeId, 'approved')}
                      >
                        <CheckCircle2 size={13} />
                        {t('home.inbox.approveBtn')}
                      </button>
                      <button
                        type="button"
                        className="wb-btn wb-btn-sm"
                        onClick={() => onDecideApproval(appr.changeId, 'rejected')}
                      >
                        {t('home.inbox.rejectBtn')}
                      </button>
                    </>
                  ) : null}
                  <button
                    type="button"
                    className="wb-btn wb-btn-ghost wb-btn-sm"
                    onClick={() => onOpenWorkspace(appr.workspaceId)}
                  >
                    {t('home.inbox.viewWorkspaceBtn')}
                    <ArrowRight size={13} />
                  </button>
                </div>
              </article>
            ))}

            {briefings.map((brief) => (
              <article key={brief.id} className="wb-list-tile" data-testid={`briefing-${brief.id}`}>
                <div className="wb-row-between">
                  <strong style={{ fontSize: 13 }}>{brief.title}</strong>
                  <span
                    className={`wb-badge ${
                      brief.severity === 'critical' ? 'wb-badge-danger' : 'wb-badge-warning'
                    }`}
                  >
                    <AlertTriangle size={11} />
                    {brief.source === 'automation'
                      ? t('home.inbox.sourceAutomation')
                      : t('home.inbox.sourcePatrol')}
                  </span>
                </div>
                <div style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>{brief.summary}</div>
                {brief.workspaceId && (
                  <div className="wb-row-between">
                    <span className="wb-muted">{brief.createdAt}</span>
                    <button
                      type="button"
                      className="wb-btn wb-btn-sm"
                      onClick={() => onOpenWorkspace(brief.workspaceId!)}
                    >
                      {brief.suggestedAction}
                      <ArrowRight size={13} />
                    </button>
                  </div>
                )}
              </article>
            ))}
          </div>
        </section>

        {/* Card 2: Active Drafts (1-click resume into 70/30 Workspace) */}
        <section className="wb-card" aria-label={t('home.drafts.aria')} data-testid="card-active-drafts">
          <div className="wb-card-header">
            <h2 className="wb-card-title">
              <FileEdit size={17} color="#047857" />
              {t('home.drafts.title')}
            </h2>
            <span className="wb-badge wb-badge-success">
              {t('home.drafts.badge', { count: workspaces.length })}
            </span>
          </div>

          <div className="wb-item-list">
            {workspaces.map((ws) => {
              const dirtyCount = countWorkspaceDirtyFields(ws);
              const blocked = ws.guardrails.some((g) => g.severity === 'hard_block' && !g.passed);
              return (
                <article key={ws.workspaceId} className="wb-list-tile" data-testid={`draft-${ws.workspaceId}`}>
                  <div className="wb-row-between">
                    <strong style={{ fontSize: 13.5 }}>{ws.title}</strong>
                    <span
                      className={`wb-badge ${
                        blocked
                          ? 'wb-badge-danger'
                          : ws.status === 'pending_approval'
                            ? 'wb-badge-warning'
                            : 'wb-badge-info'
                      }`}
                    >
                      {blocked
                        ? t('home.drafts.statusBlocked')
                        : ws.status === 'pending_approval'
                          ? t('home.drafts.statusPending')
                          : t('home.drafts.statusDraft')}
                    </span>
                  </div>
                  <div className="wb-mono wb-muted">
                    {ws.workspaceId} · {ws.namespace} · v{ws.version}
                  </div>
                  <div style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>{ws.summary}</div>
                  <div className="wb-row-between">
                    <span className="wb-muted">
                      {t('home.drafts.meta', { dirtyCount, updatedAt: ws.updatedAt })}
                    </span>
                    <button
                      type="button"
                      className="wb-btn wb-btn-primary wb-btn-sm"
                      onClick={() => onOpenWorkspace(ws.workspaceId)}
                    >
                      {t('home.drafts.enterBtn')}
                      <ArrowRight size={13} />
                    </button>
                  </div>
                </article>
              );
            })}
          </div>
        </section>

        {/* Card 3: High-Frequency Business Capabilities */}
        <section className="wb-card" aria-label={t('home.capabilities.aria')} data-testid="card-capabilities">
          <div className="wb-card-header">
            <h2 className="wb-card-title">
              <Zap size={17} color="#b45309" />
              {t('home.capabilities.title')}
            </h2>
            <span className="wb-badge wb-badge-neutral">{t('home.capabilities.badge')}</span>
          </div>

          <div className="wb-item-list">
            {capabilities.map((cap) => (
              <article key={cap.id} className="wb-list-tile" data-testid={`capability-${cap.id}`}>
                <div className="wb-row-between">
                  <strong style={{ fontSize: 13.5 }}>{cap.title}</strong>
                  <span className="wb-badge wb-badge-neutral">{cap.domainTag}</span>
                </div>
                <div style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>
                  {cap.description}
                </div>
                <div className="wb-row-between">
                  <span className="wb-mono wb-muted">
                    {cap.namespace} · {cap.scopeCap}
                  </span>
                  <button
                    type="button"
                    className="wb-btn wb-btn-sm"
                    onClick={() => onLaunchCapability(cap)}
                  >
                    {t('home.capabilities.launchBtn')}
                    <ArrowRight size={13} />
                  </button>
                </div>
              </article>
            ))}
          </div>
        </section>
      </div>
    </div>
  );
}
