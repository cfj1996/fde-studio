import { useState, type FormEvent } from 'react';
import type {
  BizFieldDraft,
  BizObjectDraft,
  BizOperationDraft,
  BizRuleDraft,
  BizUISectionDraft,
  BizUIViewDraft,
} from '../bizPackStudioTypes';
import { UiDesignerPane } from './UiDesignerPane';

export interface ObjectWorkbenchPaneProps {
  object: BizObjectDraft | null;
  operations: BizOperationDraft[];
  uiSections?: BizUISectionDraft[];
  uiViews?: BizUIViewDraft[];
  showProtocol?: boolean;
  envKeys?: string[];
  onSaveObject: (updated: BizObjectDraft) => void;
  onSaveOperation: (updated: BizOperationDraft) => void;
  onSaveUISection?: (updated: BizUISectionDraft) => void | Promise<void>;
  onSaveUIView?: (updated: BizUIViewDraft) => void | Promise<void>;
  onOpenImportModal: () => void;
  onRequestAiProposal: () => void;
}

type WorkbenchTab = 'fields' | 'relations' | 'operations' | 'a2ui';

interface FieldsTabProps {
  object: BizObjectDraft;
  showProtocol: boolean;
  onAddField: (field: BizFieldDraft) => void;
}

function FieldsMappingTab({ object, showProtocol, onAddField }: FieldsTabProps) {
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState('');
  const [title, setTitle] = useState('');
  const [wire, setWire] = useState('');
  const [type, setType] = useState('string');

  function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!name.trim() || !title.trim()) return;
    onAddField({ name: name.trim(), title: title.trim(), type, wire: wire.trim() || name.trim() });
    setName('');
    setTitle('');
    setWire('');
    setAdding(false);
  }

  return (
    <div className="step-panel">
      <div className="inline-header">
        <span className="muted small">
          共 {object.fields.length} 个业务字段
          {showProtocol && <> · 协议映射：<code className="mono">{object.mappingId}</code></>}
        </span>
        <button type="button" className="btn-secondary btn-sm" onClick={() => setAdding((v) => !v)}>+ 手动新增字段</button>
      </div>

      {adding && (
        <form onSubmit={handleSubmit} className="bp-action-row-card form-grid-4">
          <input type="text" placeholder="字段名 (如 subtitle)" value={name} onChange={(e) => setName(e.target.value)} />
          <input type="text" placeholder="中文标题 (如 副标题)" value={title} onChange={(e) => setTitle(e.target.value)} />
          <input type="text" placeholder="Wire 字段 (如 sub_ttl)" value={wire} onChange={(e) => setWire(e.target.value)} />
          <div className="button-strip">
            <select aria-label="字段类型" value={type} onChange={(e) => setType(e.target.value)} style={{ width: 'auto' }}>
              <option value="string">string</option>
              <option value="Money">Money</option>
              <option value="integer">integer</option>
              <option value="boolean">boolean</option>
            </select>
            <button type="submit" className="btn-sm">保存字段</button>
          </div>
        </form>
      )}

      <div className="bp-field-table">
        {object.fields.map((f) => (
          <div key={f.name} className="bp-field-row small">
            <strong>{f.title}</strong>
            <code className="mono muted">{f.name}</code>
            <span className="muted mono">{f.ref || f.type}</span>
            <span className="muted mono">
              {showProtocol
                ? `wire: ${f.wire || f.name}${f.codec ? ` (${f.codec})` : ''}`
                : (f.wire && f.wire !== f.name ? f.wire : '—')}
            </span>
            <div className="bp-status-row" style={{ justifyContent: 'flex-end', gap: 4 }}>
              {f.required && <span className="pill pill-info">必填</span>}
              {f.sensitivity === 'confidential' && <span className="pill pill-warn">敏感</span>}
              {showProtocol && f.opaqueToLlm && <span className="pill">对 LLM 不可见</span>}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

interface OperationsTabProps {
  operations: BizOperationDraft[];
  showProtocol: boolean;
  envKeys: string[];
  onSaveOperation: (op: BizOperationDraft) => void;
  onOpenImportModal: () => void;
}

function OperationsRulesTab({ operations, showProtocol, envKeys, onSaveOperation, onOpenImportModal }: OperationsTabProps) {
  const [editingOpId, setEditingOpId] = useState<string | null>(null);
  const [ruleExpr, setRuleExpr] = useState('');
  const [ruleMsg, setRuleMsg] = useState('');

  function handleAddRule(op: BizOperationDraft) {
    if (!ruleExpr.trim() || !ruleMsg.trim()) return;
    const nextRule: BizRuleDraft = { id: `r_custom_${op.rules.length + 1}`, expr: ruleExpr.trim(), message: ruleMsg.trim(), evidence: [] };
    onSaveOperation({ ...op, rules: [...op.rules, nextRule] });
    setRuleExpr('');
    setRuleMsg('');
    setEditingOpId(null);
  }

  return (
    <div className="step-panel">
      <div className="inline-header">
        <span className="muted small">共 {operations.length} 个业务操作（均走 FlowLang 声明式校验）</span>
        <button type="button" className="btn-secondary btn-sm" onClick={onOpenImportModal}>+ 手动 / 导入操作</button>
      </div>
      {operations.map((op) => (
        <div key={op.id} className="bp-op-card" data-testid={`op-card-${op.id}`}>
          <div className="inline-header" style={{ marginBottom: 0 }}>
            <div className="bp-status-row" style={{ flexWrap: 'wrap' }}>
              <span className="op-badge">{op.role}</span>
              <strong>{op.title}</strong>
              <code className="mono muted small">{op.id}</code>
            </div>
            <div className="button-strip">
              {showProtocol && <span className="pill">{op.commitMode}</span>}
              {op.confirm === 'required' && <span className="pill pill-warn">强制真人确认</span>}
              <button type="button" className="btn-ghost btn-sm" onClick={() => setEditingOpId(editingOpId === op.id ? null : op.id)}>
                + 添加规则
              </button>
            </div>
          </div>

          <div className="muted small">
            {op.whenToUse} · 权限：<code className="mono">{op.permissionKeys.join(', ') || '无'}</code>
            {showProtocol && <> · 请求：<code className="mono">{op.commitCall}</code></>}
          </div>

          {op.rules.length > 0 && (
            <div className="action-list">
              {op.rules.map((r) => (
                <div key={r.id} className="bp-rule-item small">
                  <div><strong>{r.id}</strong>：{r.message}</div>
                  {showProtocol && <code className="mono muted">{r.expr}</code>}
                </div>
              ))}
            </div>
          )}

          {editingOpId === op.id && (
            <div className="step-panel">
              {envKeys.length > 0 && (
                <div className="bp-chip-row">
                  <span className="muted small">插入环境变量：</span>
                  {envKeys.map((k) => (
                    <button key={k} type="button" className="bp-env-chip mono" onClick={() => setRuleExpr((p) => `${p}${p ? ' ' : ''}env.${k}`)}>
                      env.{k}
                    </button>
                  ))}
                </div>
              )}
              <div className="form-grid-3">
                <input type="text" className="mono" placeholder="FlowLang 规则表达式（支持 env.变量名）" value={ruleExpr} onChange={(e) => setRuleExpr(e.target.value)} />
                <input type="text" placeholder="规则提示文案" value={ruleMsg} onChange={(e) => setRuleMsg(e.target.value)} />
                <button type="button" className="btn-sm" onClick={() => handleAddRule(op)}>保存规则</button>
              </div>
            </div>
          )}
        </div>
      ))}
    </div>
  );
}

export function ObjectWorkbenchPane({
  object, operations, uiSections = [], uiViews = [], showProtocol = false, envKeys = [],
  onSaveObject, onSaveOperation, onSaveUISection, onSaveUIView, onOpenImportModal,
}: ObjectWorkbenchPaneProps) {
  const [tab, setTab] = useState<WorkbenchTab>('fields');

  if (!object) return null;

  const objOps = operations.filter((o) => o.object === object.id);
  const { structureOk, evidenceOk, testedOk, issues } = object.validation;

  function handleAddField(field: BizFieldDraft) {
    if (!object) return;
    onSaveObject({ ...object, fields: [...object.fields, field] });
  }

  return (
    <section className="step-panel" aria-label="业务对象编辑工作台">
      <div className="bp-section-head">
        <div>
          <div className="bp-status-row">
            <h2 style={{ margin: 0 }}>{object.title}</h2>
            <span className="bp-version-tag mono">{object.id}</span>
          </div>
          <div className="bp-status-row small muted" style={{ marginTop: 6, gap: 14 }}>
            <span className="bp-status-row">
              <span className={`bp-status-dot ${structureOk ? 'ok' : 'danger'}`} aria-hidden="true" />
              {structureOk ? '结构已校验' : '结构待修'}
            </span>
            <span className="bp-status-row">
              <span className={`bp-status-dot ${evidenceOk ? 'ok' : 'warn'}`} aria-hidden="true" />
              {evidenceOk ? '证据完整' : '待补证据'}
            </span>
            <span className="bp-status-row">
              <span className={`bp-status-dot ${testedOk ? 'ok' : 'warn'}`} aria-hidden="true" />
              {testedOk ? '实测通过' : '待实测'}
            </span>
          </div>
        </div>
        <button type="button" className="btn-ghost btn-sm" onClick={onOpenImportModal}>补充接口</button>
      </div>

      {issues.length > 0 && <div className="notice-warn small">门禁提示：{issues.join('；')}</div>}

      <div className="bp-subtabs" role="tablist">
        <button type="button" role="tab" aria-selected={tab === 'fields'} className={`bp-tab ${tab === 'fields' ? 'active' : ''}`} onClick={() => setTab('fields')}>
          字段与映射
        </button>
        <button type="button" role="tab" aria-selected={tab === 'operations'} className={`bp-tab ${tab === 'operations' ? 'active' : ''}`} onClick={() => setTab('operations')}>
          操作与规则 ({objOps.length})
        </button>
        <button type="button" role="tab" aria-selected={tab === 'relations'} className={`bp-tab ${tab === 'relations' ? 'active' : ''}`} onClick={() => setTab('relations')}>
          关联关系 ({object.relations.length})
        </button>
        <button type="button" role="tab" aria-selected={tab === 'a2ui'} className={`bp-tab ${tab === 'a2ui' ? 'active' : ''}`} onClick={() => setTab('a2ui')}>
          A2UI 视图设计
        </button>
      </div>

      {tab === 'fields' && <FieldsMappingTab object={object} showProtocol={showProtocol} onAddField={handleAddField} />}
      {tab === 'relations' && (
        object.relations.length === 0 ? (
          <div className="bp-empty-state">
            <p className="muted small">当前对象暂未声明关联关系。</p>
          </div>
        ) : (
          <div className="bp-field-table">
            {object.relations.map((rel) => (
              <div key={rel.name} className="bp-field-row small" style={{ display: 'flex', justifyContent: 'space-between' }}>
                <div className="bp-status-row">
                  <strong>{rel.name}</strong>
                  <span className="muted">→</span>
                  <code className="mono">{rel.to}</code>
                  <span className="muted">({rel.cardinality})</span>
                  {rel.outOfScope && <span className="pill pill-warn">范围外</span>}
                </div>
                <div className="muted">{rel.outOfScope ? `${rel.fallbackHint} (${rel.legacyPagePath})` : `加载请求：${rel.loadRequest || '内联'}`}</div>
              </div>
            ))}
          </div>
        )
      )}
      {tab === 'operations' && (
        <OperationsRulesTab
          operations={objOps}
          showProtocol={showProtocol}
          envKeys={envKeys}
          onSaveOperation={onSaveOperation}
          onOpenImportModal={onOpenImportModal}
        />
      )}
      {tab === 'a2ui' && (
        <UiDesignerPane
          object={object}
          operations={objOps}
          uiSections={uiSections}
          uiViews={uiViews}
          onSaveUISection={onSaveUISection}
          onSaveUIView={onSaveUIView}
        />
      )}
    </section>
  );
}
