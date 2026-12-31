import { useState } from 'react';
import type {
  ConflictDecision,
  ConflictRecord,
  DiffProposal,
  EvidenceItem,
  ReferenceMaterial,
} from '../bizPackStudioTypes';

export interface DevAssistantAndEvidencePaneProps {
  activeTab: 'assistant' | 'evidence';
  onTabChange: (tab: 'assistant' | 'evidence') => void;
  materials: ReferenceMaterial[];
  proposals: DiffProposal[];
  conflicts: ConflictRecord[];
  evidence: EvidenceItem[];
  onToggleMaterial: (materialId: string) => void;
  onAddMaterial: (kind: ReferenceMaterial['kind'], label: string, locator: string) => void;
  onRequestProposal: (prompt: string, mentions: string[]) => void;
  onAcceptProposal: (proposalId: string) => void;
  onRejectProposal: (proposalId: string) => void;
  onResolveConflict: (conflictId: string, decision: ConflictDecision, note: string) => void;
}

interface AssistantTabProps {
  materials: ReferenceMaterial[];
  proposals: DiffProposal[];
  onToggleMaterial: (id: string) => void;
  onAddMaterial: (kind: ReferenceMaterial['kind'], label: string, locator: string) => void;
  onRequestProposal: (prompt: string, mentions: string[]) => void;
  onAcceptProposal: (id: string) => void;
  onRejectProposal: (id: string) => void;
}

interface ProposalReviewListProps {
  proposals: DiffProposal[];
  onAcceptProposal: (id: string) => void;
  onRejectProposal: (id: string) => void;
}

function ProposalReviewList({ proposals, onAcceptProposal, onRejectProposal }: ProposalReviewListProps) {
  return (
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
  );
}

function DevAssistantTab({
  materials, proposals, onToggleMaterial, onAddMaterial,
  onRequestProposal, onAcceptProposal, onRejectProposal,
}: AssistantTabProps) {
  const [prompt, setPrompt] = useState('');
  const [showAdd, setShowAdd] = useState(false);
  const [matLabel, setMatLabel] = useState('');
  const [matLocator, setMatLocator] = useState('');
  const [matKind, setMatKind] = useState<ReferenceMaterial['kind']>('folder');

  function insertMention(label: string) {
    setPrompt((prev) => (prev.includes(`@${label}`) ? prev : `${prev}${prev ? ' ' : ''}@${label} `));
  }

  function handleSend() {
    if (!prompt.trim()) return;
    const mentions = [...prompt.matchAll(/@([^\s]+)/g)].map((m) => `@${m[1]}`);
    onRequestProposal(prompt.trim(), mentions);
    setPrompt('');
  }

  function handleAddMat() {
    if (!matLabel.trim() || !matLocator.trim()) return;
    onAddMaterial(matKind, matLabel.trim(), matLocator.trim());
    setMatLabel(''); setMatLocator(''); setShowAdd(false);
  }

  return (
    <div className="step-panel">
      <div className="sub-card">
        <div className="inline-header">
          <strong className="small">按需参考资料（点击 @ 引用）</strong>
          <button type="button" className="btn-secondary btn-sm" onClick={() => setShowAdd((v) => !v)}>+ 挂载资料</button>
        </div>
        <div className="tag-list">
          {materials.map((m) => (
            <span key={m.id} className="tag">
              <button type="button" className="tag-remove" onClick={() => onToggleMaterial(m.id)}>{m.attached ? '✓' : '+'}</button>
              <span>{m.label}</span>
              <button type="button" className="tag-remove mono" onClick={() => insertMention(m.label)}>@{m.label}</button>
            </span>
          ))}
        </div>
        {showAdd && (
          <div className="form-grid-3 top-gap">
            <select aria-label="资料类型" value={matKind} onChange={(e) => setMatKind(e.target.value as ReferenceMaterial['kind'])}>
              <option value="folder">代码目录</option><option value="doc">文档</option><option value="mcp">MCP</option><option value="openapi">OpenAPI</option>
            </select>
            <input type="text" placeholder="资料简称" value={matLabel} onChange={(e) => setMatLabel(e.target.value)} />
            <div className="input-row">
              <input type="text" placeholder="路径或 URI" value={matLocator} onChange={(e) => setMatLocator(e.target.value)} />
              <button type="button" className="btn-sm" onClick={handleAddMat}>添加</button>
            </div>
          </div>
        )}
      </div>
      <div className="sub-card">
        <label className="small">
          向开发助手提问（支持 @资料名，仅输出 Diff 提案、绝不静默改写业务网）
          <textarea rows={2} placeholder="例如：参考 @kp-backend 检查等级价规则是否遗漏" value={prompt} onChange={(e) => setPrompt(e.target.value)} />
        </label>
        <div className="button-strip top-gap">
          <button type="button" className="btn-sm" disabled={!prompt.trim()} onClick={handleSend}>生成建议 Diff</button>
        </div>
      </div>
      <ProposalReviewList proposals={proposals} onAcceptProposal={onAcceptProposal} onRejectProposal={onRejectProposal} />
    </div>
  );
}

interface ConflictCardProps {
  conflict: ConflictRecord;
  onResolve: (conflictId: string, decision: ConflictDecision, note: string) => void;
}

function ConflictResolutionCard({ conflict, onResolve }: ConflictCardProps) {
  const [note, setNote] = useState(conflict.resolution?.note ?? '');

  return (
    <div className={`sub-card step-panel ${conflict.status === 'open' ? 'gate-fail' : 'gate-pass'}`} data-testid={`conflict-${conflict.id}`}>
      <div className="inline-header">
        <strong className="small mono">{conflict.id}</strong>
        <span className={`pill ${conflict.status === 'open' ? 'pill-danger' : 'pill-ok'}`}>
          {conflict.status === 'open' ? '待裁决（阻断发布）' : `已裁决：${conflict.resolution?.adopted}`}
        </span>
      </div>
      <div className="muted small mono">{conflict.subject}</div>
      <div className="dual-view-grid">
        <div className="bound-box small">
          <strong>代码主张</strong>
          <div>{conflict.codeSays.text}</div>
          <div className="muted mono">{conflict.codeSays.evidence}</div>
        </div>
        <div className="bound-box small">
          <strong>文档主张</strong>
          <div>{conflict.docSays.text}</div>
          <div className="muted mono">{conflict.docSays.evidence}</div>
        </div>
      </div>
      {conflict.status === 'open' ? (
        <div className="step-panel">
          <input type="text" placeholder="裁决说明（如：产品文档已过期，以代码为准）" value={note} onChange={(e) => setNote(e.target.value)} />
          <div className="button-strip">
            <button type="button" className="btn-sm" onClick={() => onResolve(conflict.id, 'code', note || '代码为准')}>代码为准</button>
            <button type="button" className="btn-secondary btn-sm" onClick={() => onResolve(conflict.id, 'doc', note || '文档为准')}>文档为准</button>
            <button type="button" className="btn-secondary btn-sm" onClick={() => onResolve(conflict.id, 'custom', note || '人工覆写')}>人工覆写</button>
          </div>
        </div>
      ) : (
        <div className="notice-ok small">
          裁决人：{conflict.resolution?.resolvedBy} · 备注：{conflict.resolution?.note}
        </div>
      )}
    </div>
  );
}

export function DevAssistantAndEvidencePane({
  activeTab, onTabChange, materials, proposals, conflicts, evidence,
  onToggleMaterial, onAddMaterial, onRequestProposal, onAcceptProposal, onRejectProposal, onResolveConflict,
}: DevAssistantAndEvidencePaneProps) {
  const openCount = conflicts.filter((c) => c.status === 'open').length;

  return (
    <aside className="card step-panel bp-right-pane" aria-label="开发助手与证据冲突面板">
      <div className="button-strip" role="tablist">
        <button type="button" role="tab" aria-selected={activeTab === 'assistant'} className={activeTab === 'assistant' ? '' : 'btn-secondary'} onClick={() => onTabChange('assistant')}>
          开发助手
        </button>
        <button type="button" role="tab" aria-selected={activeTab === 'evidence'} className={activeTab === 'evidence' ? '' : 'btn-secondary'} onClick={() => onTabChange('evidence')}>
          证据与冲突 {openCount > 0 ? `(${openCount})` : '✓'}
        </button>
      </div>

      {activeTab === 'assistant' ? (
        <DevAssistantTab
          materials={materials}
          proposals={proposals}
          onToggleMaterial={onToggleMaterial}
          onAddMaterial={onAddMaterial}
          onRequestProposal={onRequestProposal}
          onAcceptProposal={onAcceptProposal}
          onRejectProposal={onRejectProposal}
        />
      ) : (
        <div className="step-panel">
          <div className="action-list">
            {conflicts.map((c) => (
              <ConflictResolutionCard key={c.id} conflict={c} onResolve={onResolveConflict} />
            ))}
          </div>
          <div className="sub-card">
            <strong className="small">源码与文档证据（{evidence.length}）</strong>
            <div className="action-list top-gap">
              {evidence.map((ev) => (
                <div key={ev.id} className="catalog-item small">
                  <div>
                    <span className="op-badge">{ev.sourceType}</span>
                    <strong className="mono">{ev.symbol}</strong>
                    <div className="muted mono">{ev.file}:{ev.lines}</div>
                  </div>
                  <span className={`pill ${ev.status === 'ok' ? 'pill-ok' : ev.status === 'shifted' ? 'pill-info' : 'pill-danger'}`}>
                    {ev.status}
                  </span>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}
    </aside>
  );
}
