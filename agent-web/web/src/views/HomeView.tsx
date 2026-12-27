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

const QUICK_PROMPTS = [
  '汇总今日待审批与临期异常',
  '把 2 天内临期乳品按 85% 试算调价',
  '核对春季大促首页坑位毛利红线',
];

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
  const [commandInput, setCommandInput] = useState('');
  const [attachedAssets, setAttachedAssets] = useState<AssetRef[]>([]);
  const [commandStatus, setCommandStatus] = useState<string | null>(null);
  const [commandError, setCommandError] = useState<string | null>(null);
  const [isSending, setIsSending] = useState(false);
  const photoInputRef = useRef<HTMLInputElement | null>(null);

  const pendingOnly = pendingApprovals.filter((a) => a.status === 'pending');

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
      setCommandStatus('已路由至全局专属助理（滑动窗口 + 长期记忆），Token 封顶 read/stage');
    } catch (err) {
      setCommandError(err instanceof Error ? err.message : '指令发送失败');
    } finally {
      setIsSending(false);
    }
  }

  async function handleVoiceClick() {
    setCommandError(null);
    const text = await onVoiceAsr();
    setCommandInput(text);
    setCommandStatus('语音 ASR 已转写为结构化业务指令（端侧前置多模态，Hub 零推理）');
  }

  async function handlePhotoChange(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    setCommandError(null);
    try {
      const result = await onPhotoOcr(file);
      setAttachedAssets((prev) => [result.assetRef, ...prev]);
      setCommandInput((prev) => (prev ? `${prev} ${result.extractedText}` : result.extractedText));
      setCommandStatus(`拍照 OCR / 条码识别完成，已通过 R2 暂存生成 AssetRef（${result.assetRef.assetId}）`);
    } catch (err) {
      setCommandError(err instanceof Error ? err.message : '图片识别上传失败');
    } finally {
      e.target.value = '';
    }
  }

  const latestAssistantMessages = globalMessages.slice(-2);

  return (
    <div className="wb-stack" data-testid="home-view">
      {/* Top Global Assistant Command Bar (Rolling single assistant, NOT a blank chat screen) */}
      <section className="wb-command-bar" aria-label="专属业务助理全局指令栏">
        <div className="wb-row-between">
          <div className="wb-row">
            <Sparkles size={17} color="#1d4ed8" />
            <strong>专属业务助理 · 全局指令栏</strong>
            <span className="wb-badge wb-badge-info">
              全局滑动窗口 · 近 {windowTurns} 轮 + {memoryCount} 条业务记忆
            </span>
          </div>
          <div className="wb-row">
            <span className="wb-badge wb-badge-success">
              <ShieldCheck size={12} />
              MCP Token 封顶 read/stage
            </span>
            {globalSseState !== 'idle' && (
              <span className="wb-badge wb-badge-neutral" data-testid="global-sse-status">
                SSE: {globalSseState}
                {globalLastEventId ? ` · #${globalLastEventId}` : ''}
              </span>
            )}
          </div>
        </div>

        <form className="wb-command-form" onSubmit={handleSubmit}>
          <input
            id="global-command-input"
            aria-label="全局业务指令输入框"
            className="wb-command-input"
            placeholder="输入业务指令、语音口述或拍照识别条码/单据，例如：查华东店临期牛奶并生成调价草稿..."
            value={commandInput}
            onChange={(e) => setCommandInput(e.target.value)}
          />
          <div className="wb-row">
            <button
              type="button"
              className="wb-btn"
              onClick={handleVoiceClick}
              aria-label="语音 ASR 输入"
            >
              <Mic size={15} />
              语音 ASR
            </button>
            <button
              type="button"
              className="wb-btn"
              onClick={() => photoInputRef.current?.click()}
              aria-label="拍照 OCR / 扫码上传"
            >
              <Camera size={15} />
              拍照 OCR / 扫码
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
              {isSending ? '流式处理中...' : '发给专属助理'}
            </button>
          </div>
        </form>

        <div className="wb-row">
          <span className="wb-muted">快捷指令：</span>
          {QUICK_PROMPTS.map((prompt) => (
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
                AssetRef ({ref.mode}): {ref.fileName ?? ref.assetId}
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
                    {msg.role === 'user' ? '我' : '专属业务助理（全局线程）'}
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
        <section className="wb-card" aria-label="待办收件箱" data-testid="card-pending-inbox">
          <div className="wb-card-header">
            <h2 className="wb-card-title">
              <ClipboardCheck size={17} color="#1d4ed8" />
              待办收件箱
            </h2>
            <span className="wb-badge wb-badge-warning">
              {pendingOnly.length} 审批 · {briefings.length} 巡检简报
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
                      ? '待真人审批'
                      : appr.status === 'approved'
                        ? '已批准'
                        : '已驳回'}
                  </span>
                </div>
                <div className="wb-muted">
                  发起人：{appr.requester} · {appr.createdAt} · 变更 {appr.diffCount} 项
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
                        批准落库
                      </button>
                      <button
                        type="button"
                        className="wb-btn wb-btn-sm"
                        onClick={() => onDecideApproval(appr.changeId, 'rejected')}
                      >
                        驳回
                      </button>
                    </>
                  ) : null}
                  <button
                    type="button"
                    className="wb-btn wb-btn-ghost wb-btn-sm"
                    onClick={() => onOpenWorkspace(appr.workspaceId)}
                  >
                    查看工作区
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
                    {brief.source === 'automation' ? '云端巡检' : '主动告警'}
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
        <section className="wb-card" aria-label="进行中草稿" data-testid="card-active-drafts">
          <div className="wb-card-header">
            <h2 className="wb-card-title">
              <FileEdit size={17} color="#047857" />
              进行中草稿
            </h2>
            <span className="wb-badge wb-badge-success">{workspaces.length} 个工作区</span>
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
                        ? 'CEL 护栏阻断'
                        : ws.status === 'pending_approval'
                          ? '待审批'
                          : '草稿中'}
                    </span>
                  </div>
                  <div className="wb-mono wb-muted">
                    {ws.workspaceId} · {ws.namespace} · v{ws.version}
                  </div>
                  <div style={{ fontSize: 12.5, color: 'var(--text-secondary)' }}>{ws.summary}</div>
                  <div className="wb-row-between">
                    <span className="wb-muted">
                      已改 {dirtyCount} 项 · 更新于 {ws.updatedAt}
                    </span>
                    <button
                      type="button"
                      className="wb-btn wb-btn-primary wb-btn-sm"
                      onClick={() => onOpenWorkspace(ws.workspaceId)}
                    >
                      进入 70/30 工作区
                      <ArrowRight size={13} />
                    </button>
                  </div>
                </article>
              );
            })}
          </div>
        </section>

        {/* Card 3: High-Frequency Business Capabilities */}
        <section className="wb-card" aria-label="高频业务能力" data-testid="card-capabilities">
          <div className="wb-card-header">
            <h2 className="wb-card-title">
              <Zap size={17} color="#b45309" />
              高频业务能力
            </h2>
            <span className="wb-badge wb-badge-neutral">按权限 Key 过滤</span>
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
                    一键启动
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
