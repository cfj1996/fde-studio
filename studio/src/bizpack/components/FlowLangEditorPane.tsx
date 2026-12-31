import { useState } from 'react';
import {
  compileFlowLangSpec,
  DEFAULT_FLOWLANG_API_SRC,
  DEFAULT_FLOWLANG_FLOW_SRC,
  evalFlowLangExpression,
  type FlowLangCompileResponse,
  type FlowLangEvalResponse,
} from '../flowLangClient';

export interface FlowLangEditorPaneProps {
  packTitle: string;
  envKeys?: string[];
}

export function FlowLangEditorPane({ packTitle, envKeys = [] }: FlowLangEditorPaneProps) {
  const [apiSrc, setApiSrc] = useState(DEFAULT_FLOWLANG_API_SRC);
  const [flowSrc, setFlowSrc] = useState(DEFAULT_FLOWLANG_FLOW_SRC);
  const [compileRes, setCompileRes] = useState<FlowLangCompileResponse | null>(null);
  const [compiling, setCompiling] = useState(false);

  const [exprSrc, setExprSrc] = useState(`decimal('99.00') <= decimal(price)`);
  const [varsJson, setVarsJson] = useState(`{"price": "199.00"}`);
  const [evalRes, setEvalRes] = useState<FlowLangEvalResponse | null>(null);

  async function handleCompile() {
    setCompiling(true);
    try {
      const res = await compileFlowLangSpec('mall.api', apiSrc, 'orders_with_store.flow', flowSrc);
      setCompileRes(res);
    } finally {
      setCompiling(false);
    }
  }

  async function handleEvalExpr() {
    setEvalRes(await evalFlowLangExpression(exprSrc, varsJson));
  }

  return (
    <section
      data-testid="flowlang-editor-pane"
      style={{
        display: 'grid',
        gridTemplateColumns: 'minmax(0, 1fr) minmax(0, 1fr) 320px',
        gap: 16,
        minHeight: '100%',
      }}
    >
      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <strong>接口契约（apis/mall.api）</strong>
          <span className="pill pill-info">{packTitle}</span>
        </div>
        <textarea
          aria-label="FlowLang API 契约源码"
          className="mono"
          value={apiSrc}
          onChange={(e) => setApiSrc(e.target.value)}
          spellCheck={false}
          style={{ flex: 1, minHeight: 380, lineHeight: 1.55 }}
        />
      </div>

      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <strong>声明式编排（flows/orders_with_store.flow）</strong>
          <button
            type="button"
            className="btn-sm"
            onClick={() => void handleCompile()}
            disabled={compiling}
          >
            {compiling ? '校验中...' : '静态校验与执行计划'}
          </button>
        </div>
        {envKeys.length > 0 && (
          <div className="bp-chip-row">
            <span className="muted small">一键插入环境变量：</span>
            {envKeys.map((k) => (
              <button key={k} type="button" className="bp-env-chip mono" onClick={() => setFlowSrc((prev) => `${prev}\n// 使用环境变量: env.${k}`)}>
                env.{k}
              </button>
            ))}
          </div>
        )}
        <textarea
          aria-label="FlowLang 编排源码"
          className="mono"
          value={flowSrc}
          onChange={(e) => setFlowSrc(e.target.value)}
          spellCheck={false}
          style={{ flex: 1, minHeight: 380, lineHeight: 1.55 }}
        />
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
        <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <strong>诊断与 ExecutionPlan</strong>
          {!compileRes ? (
            <div className="muted small">
              点击「静态校验与执行计划」执行 FlowLang 语法、类型、污点脱敏与预算静态检查。
            </div>
          ) : (
            <div data-testid="flowlang-compile-result" className="small" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              <div className="button-strip">
                <span className={`pill ${compileRes.ok ? 'pill-ok' : 'pill-danger'}`}>
                  {compileRes.ok ? '编译通过' : '存在静态阻断'}
                </span>
                <span className="pill pill-info">{compileRes.mode}</span>
              </div>
              {compileRes.plan && (
                <div className="sub-card" style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <div><strong>Flow:</strong> {compileRes.plan.flow_name}</div>
                  <div><strong>最坏读调用:</strong> {compileRes.plan.worst_case_read_calls} 次</div>
                  <div><strong>最坏写调用:</strong> {compileRes.plan.worst_case_write_calls} 次</div>
                  <div><strong>DAG 阶段:</strong> {compileRes.plan.stages.map((s) => `S${s.stage}[${s.fetches.join(', ')}]`).join(' → ')}</div>
                  {compileRes.digest && (
                    <div style={{ wordBreak: 'break-all', marginTop: 4 }}>
                      <strong>Closure Digest:</strong> <code className="mono">{compileRes.digest}</code>
                    </div>
                  )}
                </div>
              )}
              {compileRes.diagnostics.length > 0 && (
                <ul className="issue-list">
                  {compileRes.diagnostics.map((d, idx) => (
                    <li key={`${d.code}-${idx}`} style={{ color: d.severity === 'error' ? 'var(--danger)' : 'var(--warn)' }}>
                      <strong>[{d.code}]</strong> {d.message}
                      {d.help ? `（建议：${d.help}）` : ''}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </div>

        <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <strong>FlowLang 纯表达式沙箱</strong>
          <input
            aria-label="FlowLang 表达式"
            value={exprSrc}
            onChange={(e) => setExprSrc(e.target.value)}
            style={{ fontFamily: 'monospace', fontSize: 12, padding: 6 }}
          />
          <textarea
            aria-label="沙箱变量 JSON"
            value={varsJson}
            onChange={(e) => setVarsJson(e.target.value)}
            rows={3}
            style={{ fontFamily: 'monospace', fontSize: 12, padding: 6 }}
          />
          <button type="button" className="btn-secondary btn-sm" onClick={() => void handleEvalExpr()}>
            运行表达式
          </button>
          {evalRes && (
            <div data-testid="flowlang-eval-result" style={{ fontSize: 12, background: '#f8fafc', padding: 8, borderRadius: 6 }}>
              {evalRes.error ? (
                <span style={{ color: '#b91c1c' }}>{evalRes.error}</span>
              ) : (
                <code>{JSON.stringify(evalRes.value)}</code>
              )}
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
