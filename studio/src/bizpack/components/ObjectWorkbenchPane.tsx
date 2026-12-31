import { useState, type FormEvent } from 'react';
import type {
  BizA2uiPreviewSpec,
  BizFieldDraft,
  BizObjectDraft,
  BizOperationDraft,
  BizRuleDraft,
} from '../bizPackStudioTypes';

export interface ObjectWorkbenchPaneProps {
  object: BizObjectDraft | null;
  operations: BizOperationDraft[];
  showProtocol?: boolean;
  envKeys?: string[];
  onSaveObject: (updated: BizObjectDraft) => void;
  onSaveOperation: (updated: BizOperationDraft) => void;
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
    setName(''); setTitle(''); setWire(''); setAdding(false);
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
        <form onSubmit={handleSubmit} className="sub-card form-grid-4">
          <input type="text" placeholder="字段名 (如 subtitle)" value={name} onChange={(e) => setName(e.target.value)} />
          <input type="text" placeholder="中文标题 (如 副标题)" value={title} onChange={(e) => setTitle(e.target.value)} />
          <input type="text" placeholder="Wire 字段 (如 sub_ttl)" value={wire} onChange={(e) => setWire(e.target.value)} />
          <div className="button-strip">
            <select aria-label="字段类型" value={type} onChange={(e) => setType(e.target.value)} style={{ width: 'auto' }}>
              <option value="string">string</option><option value="Money">Money</option><option value="integer">integer</option><option value="boolean">boolean</option>
            </select>
            <button type="submit" className="btn-sm">保存字段</button>
          </div>
        </form>
      )}
      <div className="action-list">
        {object.fields.map((f) => (
          <div key={f.name} className="sub-card catalog-item small">
            <div>
              <strong>{f.title}</strong> <code className="mono muted">{f.name}</code>
              {f.required && <span className="pill pill-info" style={{ marginLeft: 6 }}>必填</span>}
              {f.sensitivity === 'confidential' && <span className="pill pill-warn" style={{ marginLeft: 6 }}>敏感</span>}
              {showProtocol && f.opaqueToLlm && <span className="pill" style={{ marginLeft: 6 }}>对 LLM 不可见</span>}
            </div>
            <div className="muted mono">
              {showProtocol
                ? `${f.ref || f.type} → wire: ${f.wire || f.name}${f.codec ? ` (${f.codec})` : ''}`
                : f.type}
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
    setRuleExpr(''); setRuleMsg(''); setEditingOpId(null);
  }

  return (
    <div className="step-panel">
      <div className="inline-header">
        <span className="muted small">共 {operations.length} 个业务操作（均走 FlowLang 声明式校验）</span>
        <button type="button" className="btn-secondary btn-sm" onClick={onOpenImportModal}>+ 手动 / 导入操作</button>
      </div>
      {operations.map((op) => (
        <div key={op.id} className="sub-card step-panel" data-testid={`op-card-${op.id}`}>
          <div className="inline-header">
            <div>
              <span className="op-badge">{op.role}</span>
              <strong>{op.title}</strong> <code className="mono muted small">{op.id}</code>
            </div>
            <div className="button-strip">
              {showProtocol && <span className="pill">{op.commitMode}</span>}
              {op.confirm === 'required' && <span className="pill pill-warn">强制真人确认</span>}
              <button type="button" className="btn-secondary btn-sm" onClick={() => setEditingOpId(editingOpId === op.id ? null : op.id)}>+ 添加规则</button>
            </div>
          </div>
          <div className="muted small">
            {op.whenToUse} · 权限：<code className="mono">{op.permissionKeys.join(', ') || '无'}</code>
            {showProtocol && <> · 请求：<code className="mono">{op.commitCall}</code></>}
          </div>
          {op.rules.map((r) => (
            <div key={r.id} className="cel-trace-box">
              <div><strong>{r.id}</strong>：{r.message}</div>
              {showProtocol && <code className="mono small">{r.expr}</code>}
            </div>
          ))}
          {editingOpId === op.id && (
            <div className="step-panel">
              {envKeys.length > 0 && (
                <div className="tag-list">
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

function A2uiPreviewTab({ spec }: { spec?: BizA2uiPreviewSpec }) {
  if (!spec) {
    return <div className="sub-card muted small">当前对象暂无自定义 A2UI 表单块，运行时将基于操作 Input Schema 自动生成表单。</div>;
  }
  return (
    <div className="step-panel" aria-label="A2UI 表单块预览">
      <div className="sub-card inline-header small">
        <span>组件：<strong className="mono">{spec.widget}</strong> · 关联操作：<code className="mono">{spec.forOperation}</code></span>
        <span className="pill pill-info">形态：{spec.preferredSurface} / 移动：{spec.mobileCompact || 'stack'}</span>
      </div>
      <div className="tag-list">
        {spec.batchFill.map((b) => <span key={b} className="tag">批量填充：{b}</span>)}
        {spec.disabledReason && <span className="tag tag-approval">禁编条件：{spec.disabledReason}</span>}
      </div>
      <div className="sub-card">
        <div className="action-list">
          {spec.sampleRows.map((row) => {
            const disabled = row.status !== 'on_sale';
            return (
              <div key={row.id} className="catalog-item small">
                <span>
                  <strong>{row.label}</strong>{' '}
                  <span className={`pill ${disabled ? 'pill-warn' : 'pill-ok'}`}>{disabled ? '已下架（禁调）' : '在售'}</span>
                </span>
                <div className="button-strip">
                  {spec.columns.map((col) => (
                    <span key={col} className="tag mono">{col}: {row.values[col] ?? '-'}</span>
                  ))}
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}

export function ObjectWorkbenchPane({
  object, operations, showProtocol = false, envKeys = [],
  onSaveObject, onSaveOperation, onOpenImportModal,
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
      <div className="inline-header">
        <div className="button-strip">
          <h2 style={{ margin: 0 }}>{object.title}</h2>
          <span className="muted small mono">{object.id}</span>
          <span className={`pill ${structureOk ? 'pill-ok' : 'pill-danger'}`}>{structureOk ? '结构 ✓' : '结构 ✕'}</span>
          <span className={`pill ${evidenceOk ? 'pill-ok' : 'pill-warn'}`}>{evidenceOk ? '证据 ✓' : '证据 !'}</span>
          <span className={`pill ${testedOk ? 'pill-ok' : 'pill-warn'}`}>{testedOk ? '实测 ✓' : '实测 待测'}</span>
        </div>
      </div>

      {issues.length > 0 && <div className="notice-warn small">门禁提示：{issues.join('；')}</div>}

      <div className="bp-tab-strip" role="tablist" style={{ borderBottom: '1px solid var(--border)' }}>
        <button type="button" role="tab" aria-selected={tab === 'fields'} className={`bp-tab-btn ${tab === 'fields' ? 'active' : ''}`} onClick={() => setTab('fields')}>字段与映射</button>
        <button type="button" role="tab" aria-selected={tab === 'operations'} className={`bp-tab-btn ${tab === 'operations' ? 'active' : ''}`} onClick={() => setTab('operations')}>操作与规则 ({objOps.length})</button>
        <button type="button" role="tab" aria-selected={tab === 'relations'} className={`bp-tab-btn ${tab === 'relations' ? 'active' : ''}`} onClick={() => setTab('relations')}>关联关系 ({object.relations.length})</button>
        <button type="button" role="tab" aria-selected={tab === 'a2ui'} className={`bp-tab-btn ${tab === 'a2ui' ? 'active' : ''}`} onClick={() => setTab('a2ui')}>A2UI 表单块预览</button>
      </div>

      {tab === 'fields' && <FieldsMappingTab object={object} showProtocol={showProtocol} onAddField={handleAddField} />}
      {tab === 'relations' && (
        <div className="action-list">
          {object.relations.map((rel) => (
            <div key={rel.name} className="sub-card catalog-item small">
              <div>
                <strong>{rel.name}</strong> → <code className="mono">{rel.to}</code> ({rel.cardinality})
                {rel.outOfScope && <span className="pill pill-warn" style={{ marginLeft: 8 }}>范围外</span>}
              </div>
              <div className="muted">{rel.outOfScope ? `${rel.fallbackHint} (${rel.legacyPagePath})` : `加载请求：${rel.loadRequest || '内联'}`}</div>
            </div>
          ))}
        </div>
      )}
      {tab === 'operations' && <OperationsRulesTab operations={objOps} showProtocol={showProtocol} envKeys={envKeys} onSaveOperation={onSaveOperation} onOpenImportModal={onOpenImportModal} />}
      {tab === 'a2ui' && <A2uiPreviewTab spec={object.a2uiPreview} />}
    </section>
  );
}
