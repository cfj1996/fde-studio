import { useState } from 'react';
import type {
  DiffProposal,
  McpServerConfig,
  ReferenceMaterial,
  StudioAiActionCard,
  StudioAiChatEntry,
} from '../bizPackStudioTypes';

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

function MaterialsAndMcpBar({
  materials, mcpServers, isHubAuthenticated, thinkingLevel,
  onThinkingLevelChange, onOpenAuth, onToggle, onInsertMention, onAddMaterial,
}: {
  materials: ReferenceMaterial[];
  mcpServers: McpServerConfig[];
  isHubAuthenticated: boolean;
  thinkingLevel: 'low' | 'medium' | 'high';
  onThinkingLevelChange: (lv: 'low' | 'medium' | 'high') => void;
  onOpenAuth?: () => void;
  onToggle: (id: string) => void;
  onInsertMention: (label: string) => void;
  onAddMaterial: (kind: ReferenceMaterial['kind'], label: string, locator: string) => void;
}) {
  const [showAdd, setShowAdd] = useState(false);
  const [kind, setKind] = useState<ReferenceMaterial['kind']>('folder');
  const [label, setLabel] = useState('');
  const [locator, setLocator] = useState('');

  function submit() {
    if (!label.trim() || !locator.trim()) return;
    onAddMaterial(kind, label.trim(), locator.trim());
    setLabel(''); setLocator(''); setShowAdd(false);
  }

  return (
    <div className="bp-ai-materials">
      <div className="inline-header" style={{ marginBottom: 6 }}>
        <div className="button-strip">
          <strong className="small">✨ Studio 全能 Agent</strong>
          {isHubAuthenticated ? (
            <span className="pill pill-ok" data-testid="ai-gateway-badge">统一网关已连</span>
          ) : (
            <button type="button" className="btn-secondary btn-sm" data-testid="ai-gateway-badge" onClick={onOpenAuth}>
              未连 Hub 网关
            </button>
          )}
        </div>
        <div className="button-strip">
          <select aria-label="思考档位" value={thinkingLevel} onChange={(e) => onThinkingLevelChange(e.target.value as 'low' | 'medium' | 'high')} style={{ width: 'auto', fontSize: 11.5, padding: '2px 6px' }}>
            <option value="low">快速</option>
            <option value="medium">均衡</option>
            <option value="high">深度</option>
          </select>
          <button type="button" className="btn-secondary btn-sm" onClick={() => setShowAdd((v) => !v)}>+ 挂资料</button>
        </div>
      </div>

      <div className="tag-list">
        {materials.map((m) => (
          <span key={m.id} className="tag">
            <button type="button" className="tag-remove" title="启用/停用此资料" onClick={() => onToggle(m.id)}>{m.attached ? '✓' : '+'}</button>
            <span>{m.label}</span>
            <button type="button" className="tag-remove mono" onClick={() => onInsertMention(m.label)}>@{m.label}</button>
          </span>
        ))}
        {mcpServers.map((m) => (
          <span key={m.id} className="pill pill-info mono" title={m.endpoint}>MCP:{m.name}</span>
        ))}
        {materials.length === 0 && mcpServers.length === 0 && (
          <span className="muted small">可直接对话添加环境、配置 MCP、挂载资料或梳理业务网</span>
        )}
      </div>

      {showAdd && (
        <div className="step-panel top-gap">
          <div className="form-grid-2">
            <select aria-label="资料类型" value={kind} onChange={(e) => setKind(e.target.value as ReferenceMaterial['kind'])}>
              <option value="folder">代码目录</option><option value="doc">文档</option><option value="mcp">MCP</option><option value="openapi">OpenAPI</option>
            </select>
            <input type="text" placeholder="资料简称（如 kp-backend）" value={label} onChange={(e) => setLabel(e.target.value)} />
          </div>
          <div className="input-row">
            <input type="text" placeholder="本地路径或文档 URI" value={locator} onChange={(e) => setLocator(e.target.value)} />
            <button type="button" className="btn-sm" onClick={submit}>添加</button>
          </div>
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
    <aside className="bp-left-ai" aria-label="AI 接入会话主面板">
      <MaterialsAndMcpBar
        materials={materials} mcpServers={mcpServers} isHubAuthenticated={isHubAuthenticated}
        thinkingLevel={thinkingLevel} onThinkingLevelChange={onThinkingLevelChange}
        onOpenAuth={onOpenAuth} onToggle={onToggleMaterial}
        onInsertMention={(lbl) => insertText(`@${lbl}`)} onAddMaterial={onAddMaterial}
      />

      <div className="bp-ai-stream">
        {unresolvedConflicts > 0 && (
          <div className="notice-warn small inline-header" style={{ marginBottom: 0 }}>
            <span>存在 {unresolvedConflicts} 条代码-文档冲突阻断发布</span>
            <button type="button" className="btn-secondary btn-sm" onClick={onJumpToConflicts}>右侧裁决 →</button>
          </div>
        )}

        {isEmptyWorkspace && proposals.length === 0 && chatEntries.length === 0 && (
          <div className="sub-card step-panel" data-testid="ai-empty-guide">
            <strong className="small">欢迎使用「{packTitle}」全能研发 Agent</strong>
            <p className="muted small">通过平台统一模型网关驱动：你可以直接对话添加多环境与环境变量、配置 MCP、导入接口资料、或梳理业务对象与规则（写配置均出确认卡）。</p>
            <div className="button-strip">
              <button type="button" className="btn-secondary btn-sm" onClick={() => insertText('新增预发环境 https://staging-api.example.com 鉴权头 x-c3-token')}>+ 添加预发环境</button>
              <button type="button" className="btn-secondary btn-sm" onClick={() => insertText('配置环境变量 shop_id=S001 tenant_code=kp_dev')}>+ 配环境变量</button>
              <button type="button" className="btn-secondary btn-sm" onClick={() => insertText('配置 MCP kp-docs http://127.0.0.1:8090/mcp')}>+ 配 MCP</button>
              <button type="button" className="btn-secondary btn-sm" onClick={onOpenImportModal}>导入 OpenAPI / curl</button>
            </div>
          </div>
        )}

        {chatEntries.map((entry) => (
          <div key={entry.id} className={`sub-card step-panel small ${entry.role === 'user' ? 'bound-box' : ''}`} data-testid={`chat-entry-${entry.role}`}>
            <div className="inline-header" style={{ marginBottom: 2 }}>
              <strong>{entry.role === 'user' ? '我' : 'Studio Agent'}</strong>
              {entry.mode && <span className="pill">{entry.mode === 'gateway' ? '统一网关' : '本地意图'}</span>}
            </div>
            <div>{entry.content}</div>
            {entry.actions?.map((act) => (
              <div key={act.id} className="sub-card step-panel" data-testid={`ai-action-${act.kind}`}>
                <div className="inline-header" style={{ marginBottom: 2 }}>
                  <strong>{act.title}</strong>
                  <span className={`pill ${act.status === 'applied' ? 'pill-ok' : act.status === 'rejected' ? 'pill-danger' : 'pill-warn'}`}>
                    {act.status === 'applied' ? '已执行 ✓' : act.status === 'rejected' ? '已忽略' : '待确认'}
                  </span>
                </div>
                <div className="muted">{act.summary}</div>
                {act.resultMessage && <div className="notice-ok small">{act.resultMessage}</div>}
                {act.status === 'pending' && (
                  <div className="button-strip">
                    <button type="button" className="btn-sm" onClick={() => onExecuteAction(entry.id, act)}>确认执行</button>
                    <button type="button" className="btn-secondary btn-sm" onClick={() => onRejectAction(entry.id, act.id)}>忽略</button>
                  </div>
                )}
              </div>
            ))}
          </div>
        ))}

        <div className="action-list" aria-label="AI Diff 提案列表">
          {proposals.map((p) => (
            <div key={p.id} className="sub-card step-panel" data-testid={`proposal-${p.id}`}>
              <div className="inline-header">
                <strong className="small">{p.title}</strong>
                <span className={`pill ${p.status === 'accepted' ? 'pill-ok' : p.status === 'rejected' ? 'pill-danger' : 'pill-warn'}`}>
                  {p.status === 'accepted' ? '已接受' : p.status === 'rejected' ? '已驳回' : '待审阅'}
                </span>
              </div>
              <div className="muted small">{p.summary}</div>
              <pre className="preview-code mono">- {p.beforeSnippet}{'\n'}+ {p.afterSnippet}</pre>
              {p.status === 'pending' && (
                <div className="button-strip">
                  <button type="button" className="btn-sm" onClick={() => onAcceptProposal(p.id)}>接受</button>
                  <button type="button" className="btn-secondary btn-sm" onClick={() => onRejectProposal(p.id)}>驳回</button>
                </div>
              )}
            </div>
          ))}
        </div>
      </div>

      <div className="bp-ai-composer">
        {envKeys.length > 0 && (
          <div className="tag-list" aria-label="可插入环境变量">
            <span className="muted small">插入变量：</span>
            {envKeys.map((k) => (
              <button key={k} type="button" className="bp-env-chip mono" onClick={() => insertText(`env.${k}`)}>env.{k}</button>
            ))}
          </div>
        )}
        <textarea
          rows={3}
          aria-label="向 AI 接入助手输入指令"
          placeholder="例如：参考 @kp-backend 检查规则 / 新增预发环境 / 配置环境变量 shop_id=S02 / 配置 MCP..."
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
        />
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <span className="muted small">走 Hub 统一模型网关 · 写配置先出确认卡</span>
          <button type="button" className="btn-sm" disabled={busy || !prompt.trim()} onClick={handleSend}>
            {busy ? '思考中...' : '生成建议 Diff'}
          </button>
        </div>
      </div>
    </aside>
  );
}
