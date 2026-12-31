import { useState } from 'react';
import type {
  DiffProposal,
  McpServerConfig,
  ReferenceMaterial,
  StudioAiActionCard,
  StudioAiChatEntry,
} from '../bizPackStudioTypes';
import { IconAlert, IconPlus, IconSparkles } from './StudioIcons';

export interface LeftAiChatPaneProps {
  packTitle: string;
  isEmptyWorkspace: boolean;
  isHubAuthenticated: boolean;
  thinkingLevel: 'low' | 'medium' | 'high';
  busy: boolean;
  materials: ReferenceMaterial[];
  mcpServers: McpServerConfig[];
  chatEntries: StudioAiChatEntry[];
  proposals: DiffProposal[];
  unresolvedConflicts: number;
  envKeys: string[];
  onThinkingLevelChange: (level: 'low' | 'medium' | 'high') => void;
  onOpenAuth?: () => void;
  onToggleMaterial: (materialId: string) => void;
  onAddMaterial: (kind: ReferenceMaterial['kind'], label: string, locator: string) => void;
  onRequestProposal: (prompt: string, mentions: string[]) => void;
  onExecuteAction: (entryId: string, action: StudioAiActionCard) => void;
  onRejectAction: (entryId: string, actionId: string) => void;
  onAcceptProposal: (proposalId: string) => void;
  onRejectProposal: (proposalId: string) => void;
  onOpenImportModal: () => void;
  onJumpToConflicts: () => void;
}

function AddMaterialInline({
  onAddMaterial, onClose,
}: {
  onAddMaterial: (kind: ReferenceMaterial['kind'], label: string, locator: string) => void;
  onClose: () => void;
}) {
  const [kind, setKind] = useState<ReferenceMaterial['kind']>('folder');
  const [label, setLabel] = useState('');
  const [locator, setLocator] = useState('');

  function submit() {
    if (!label.trim() || !locator.trim()) return;
    onAddMaterial(kind, label.trim(), locator.trim());
    setLabel('');
    setLocator('');
    onClose();
  }

  return (
    <div className="bp-action-row-card" style={{ margin: '8px 14px 0' }}>
      <div className="form-grid-2">
        <select aria-label="资料类型" value={kind} onChange={(e) => setKind(e.target.value as ReferenceMaterial['kind'])}>
          <option value="folder">代码目录</option>
          <option value="doc">文档</option>
          <option value="mcp">MCP</option>
          <option value="openapi">OpenAPI</option>
        </select>
        <input type="text" placeholder="资料简称（如 kp-backend）" value={label} onChange={(e) => setLabel(e.target.value)} />
      </div>
      <div className="input-row">
        <input type="text" placeholder="本地路径或文档 URI" value={locator} onChange={(e) => setLocator(e.target.value)} />
        <button type="button" className="btn-sm" onClick={submit}>添加</button>
      </div>
    </div>
  );
}

function AiActionCardRow({
  action, onExecute, onReject,
}: {
  action: StudioAiActionCard;
  onExecute: () => void;
  onReject: () => void;
}) {
  const statusTone = action.status === 'applied' ? 'pill-ok' : action.status === 'rejected' ? 'pill-danger' : 'pill-warn';
  const statusLabel = action.status === 'applied' ? '已执行 ✓' : action.status === 'rejected' ? '已忽略' : '待确认';

  return (
    <div className="bp-action-row-card" data-testid={`ai-action-${action.kind}`}>
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <strong className="small">{action.title}</strong>
        <span className={`pill ${statusTone}`}>{statusLabel}</span>
      </div>
      <div className="muted small">{action.summary}</div>
      {action.resultMessage && <div className="notice-ok small">{action.resultMessage}</div>}
      {action.status === 'pending' && (
        <div className="button-strip">
          <button type="button" className="btn-sm" onClick={onExecute}>确认执行</button>
          <button type="button" className="btn-ghost btn-sm" onClick={onReject}>忽略</button>
        </div>
      )}
    </div>
  );
}

function DiffProposalCard({
  proposal, onAccept, onReject,
}: {
  proposal: DiffProposal;
  onAccept: () => void;
  onReject: () => void;
}) {
  const statusTone = proposal.status === 'accepted' ? 'pill-ok' : proposal.status === 'rejected' ? 'pill-danger' : 'pill-warn';
  const statusLabel = proposal.status === 'accepted' ? '已接受' : proposal.status === 'rejected' ? '已驳回' : '待审阅';

  return (
    <div className="bp-action-row-card" data-testid={`proposal-${proposal.id}`}>
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <strong className="small">{proposal.title}</strong>
        <span className={`pill ${statusTone}`}>{statusLabel}</span>
      </div>
      <div className="muted small">{proposal.summary}</div>
      <pre className="preview-code mono">- {proposal.beforeSnippet}{'\n'}+ {proposal.afterSnippet}</pre>
      {proposal.status === 'pending' && (
        <div className="button-strip">
          <button type="button" className="btn-sm" onClick={onAccept}>接受</button>
          <button type="button" className="btn-ghost btn-sm" onClick={onReject}>驳回</button>
        </div>
      )}
    </div>
  );
}

export function LeftAiChatPane({
  packTitle, isEmptyWorkspace, isHubAuthenticated, thinkingLevel, busy,
  materials, mcpServers, chatEntries, proposals, unresolvedConflicts, envKeys,
  onThinkingLevelChange, onOpenAuth, onToggleMaterial, onAddMaterial,
  onRequestProposal, onExecuteAction, onRejectAction, onAcceptProposal, onRejectProposal,
  onOpenImportModal, onJumpToConflicts,
}: LeftAiChatPaneProps) {
  const [prompt, setPrompt] = useState('');
  const [showAddMaterial, setShowAddMaterial] = useState(false);

  function insertText(snippet: string) {
    setPrompt((prev) => (prev.includes(snippet) ? prev : `${prev}${prev ? ' ' : ''}${snippet} `));
  }

  function handleSend() {
    if (!prompt.trim() || busy) return;
    const mentions = [...prompt.matchAll(/@([^\s]+)/g)].map((m) => `@${m[1]}`);
    onRequestProposal(prompt.trim(), mentions);
    setPrompt('');
  }

  return (
    <aside className="bp-left-ai-pane" aria-label="AI 接入会话主面板">
      <div className="bp-ai-header">
        <div className="bp-status-row">
          <IconSparkles size={15} />
          <strong className="small">Studio Agent</strong>
          {isHubAuthenticated ? (
            <span className="pill pill-ok" data-testid="ai-gateway-badge">统一网关已连</span>
          ) : (
            <button type="button" className="btn-ghost btn-sm" data-testid="ai-gateway-badge" onClick={onOpenAuth}>
              未连 Hub 网关
            </button>
          )}
        </div>
        <button type="button" className="btn-ghost btn-sm" onClick={() => setShowAddMaterial((v) => !v)}>
          <IconPlus size={13} />
          <span>挂资料</span>
        </button>
      </div>

      {showAddMaterial && (
        <AddMaterialInline onAddMaterial={onAddMaterial} onClose={() => setShowAddMaterial(false)} />
      )}

      <div className="bp-ai-stream">
        {unresolvedConflicts > 0 && (
          <div className="bp-action-row-card">
            <div className="inline-header" style={{ marginBottom: 0 }}>
              <span className="bp-status-row small" style={{ color: 'var(--warn)' }}>
                <IconAlert size={14} />
                <span>存在 {unresolvedConflicts} 条代码-文档冲突阻断发布</span>
              </span>
              <button type="button" className="btn-ghost btn-sm" onClick={onJumpToConflicts}>右侧裁决 →</button>
            </div>
          </div>
        )}

        {isEmptyWorkspace && proposals.length === 0 && chatEntries.length === 0 && (
          <div className="bp-ai-msg-assistant" data-testid="ai-empty-guide">
            <div className="bp-ai-msg-meta">
              <strong>{packTitle} · 研发助手</strong>
            </div>
            <p className="muted small" style={{ margin: '4px 0 10px' }}>
              可直接对话添加多环境与环境变量、配置 MCP、导入接口资料或梳理业务对象（所有写入变更均需确认）。
            </p>
            <div className="bp-chip-row">
              <button type="button" className="bp-at-chip" onClick={() => insertText('新增预发环境 https://staging-api.example.com 鉴权头 x-c3-token')}>+ 添加预发环境</button>
              <button type="button" className="bp-at-chip" onClick={() => insertText('配置环境变量 shop_id=S001 tenant_code=kp_dev')}>+ 配环境变量</button>
              <button type="button" className="bp-at-chip" onClick={() => insertText('配置 MCP kp-docs http://127.0.0.1:8090/mcp')}>+ 配 MCP</button>
              <button type="button" className="bp-at-chip" onClick={onOpenImportModal}>导入 OpenAPI / curl</button>
            </div>
          </div>
        )}

        {chatEntries.map((entry) => (
          entry.role === 'user' ? (
            <div key={entry.id} className="bp-ai-msg-user small" data-testid="chat-entry-user">
              {entry.content}
            </div>
          ) : (
            <div key={entry.id} className="bp-ai-msg-assistant small" data-testid="chat-entry-assistant">
              <div className="bp-ai-msg-meta">
                <strong>Studio Agent</strong>
                {entry.mode && (
                  <span className="bp-ai-thinking-note">{entry.mode === 'gateway' ? '统一网关' : '本地意图'}</span>
                )}
              </div>
              <div>{entry.content}</div>
              {entry.actions?.map((act) => (
                <AiActionCardRow
                  key={act.id}
                  action={act}
                  onExecute={() => onExecuteAction(entry.id, act)}
                  onReject={() => onRejectAction(entry.id, act.id)}
                />
              ))}
            </div>
          )
        ))}

        {proposals.length > 0 && (
          <div className="action-list" aria-label="AI Diff 提案列表">
            {proposals.map((p) => (
              <DiffProposalCard
                key={p.id}
                proposal={p}
                onAccept={() => onAcceptProposal(p.id)}
                onReject={() => onRejectProposal(p.id)}
              />
            ))}
          </div>
        )}
      </div>

      <div className="bp-ai-composer">
        {(materials.length > 0 || mcpServers.length > 0 || envKeys.length > 0) && (
          <div className="bp-chip-row" aria-label="可引用上下文">
            {materials.map((m) => (
              <span key={m.id} className="bp-status-row" style={{ gap: 2 }}>
                <button
                  type="button"
                  className="bp-at-chip mono"
                  onClick={() => onInsertMention(m.label, insertText)}
                  title={`${m.attached ? '已启用' : '已停用'} · ${m.locator}`}
                >
                  @{m.label}
                </button>
                <button
                  type="button"
                  className="tag-remove"
                  aria-label={`切换资料 ${m.label}`}
                  title="启用/停用此资料"
                  onClick={() => onToggleMaterial(m.id)}
                >
                  {m.attached ? '✓' : '+'}
                </button>
              </span>
            ))}
            {mcpServers.map((m) => (
              <span key={m.id} className="bp-at-chip mono" title={m.endpoint}>MCP:{m.name}</span>
            ))}
            {envKeys.map((k) => (
              <button key={k} type="button" className="bp-env-chip mono" onClick={() => insertText(`env.${k}`)}>
                env.{k}
              </button>
            ))}
          </div>
        )}

        <div className="bp-ai-composer-card">
          <textarea
            rows={3}
            aria-label="向 AI 接入助手输入指令"
            placeholder="例如：参考 @kp-backend 检查规则 / 新增预发环境 / 配置环境变量 shop_id=S02 / 配置 MCP..."
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                e.preventDefault();
                handleSend();
              }
            }}
          />
          <div className="bp-ai-composer-foot">
            <select
              aria-label="思考档位"
              value={thinkingLevel}
              onChange={(e) => onThinkingLevelChange(e.target.value as 'low' | 'medium' | 'high')}
              style={{ width: 'auto', fontSize: 12, padding: '3px 8px' }}
            >
              <option value="low">快速</option>
              <option value="medium">均衡</option>
              <option value="high">深度</option>
            </select>
            <button type="button" className="btn-sm" disabled={busy || !prompt.trim()} onClick={handleSend}>
              {busy ? '思考中...' : '生成建议 Diff'}
            </button>
          </div>
        </div>
      </div>
    </aside>
  );
}

function onInsertMention(label: string, insertText: (s: string) => void) {
  insertText(`@${label}`);
}
