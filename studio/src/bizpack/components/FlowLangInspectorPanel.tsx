import { useState } from 'react';
import type { StudioAuthSession } from '../../auth/studioAuth';
import type { fetchHubContractStub, previewHubCapability } from '../client/capabilityStubClient';
import { dryRunFlowLang, evalFlowLangExpression } from '../flowLangClient';
import type {
  CapabilityPackageStub,
  FlowLangCompileResponse,
  FlowLangEvalResponse,
  FlowLangModuleConfig,
} from '../flowLangTypes';
import { FlowLangDagView } from './FlowLangDagView';
import { FlowLangDryRunPanel } from './FlowLangDryRunPanel';

export type FlowLangInspectorTab = 'plan' | 'dryrun' | 'sandbox';

export interface FlowLangInspectorPanelProps {
  activeTab: FlowLangInspectorTab;
  onTabChange: (tab: FlowLangInspectorTab) => void;
  compileRes: FlowLangCompileResponse | null;
  apiSourcesMap: Record<string, string>;
  fnSourcesMap?: Record<string, string>;
  flowSourcesMap?: Record<string, string>;
  moduleConfig?: FlowLangModuleConfig;
  flowPath?: string;
  flowContent?: string;
  envKeys: string[];
  packId?: string;
  hubSession?: StudioAuthSession | null;
  onAttachCapabilityStub?: (pkgKey: string, stub: CapabilityPackageStub) => void;
  onFetchContractStub?: typeof fetchHubContractStub;
  onPreviewCapability?: typeof previewHubCapability;
}

export function FlowLangInspectorPanel({
  activeTab,
  onTabChange,
  compileRes,
  apiSourcesMap,
  fnSourcesMap,
  flowSourcesMap,
  moduleConfig,
  flowPath,
  flowContent,
  envKeys,
  packId,
  hubSession,
  onAttachCapabilityStub,
  onFetchContractStub,
  onPreviewCapability,
}: FlowLangInspectorPanelProps) {
  const [exprSrc, setExprSrc] = useState(`decimal('99.00') <= decimal(price)`);
  const [varsJson, setVarsJson] = useState(`{"price": "199.00"}`);
  const [evalRes, setEvalRes] = useState<FlowLangEvalResponse | null>(null);

  async function handleEvalExpr() {
    setEvalRes(await evalFlowLangExpression(exprSrc, varsJson));
  }

  return (
    <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 10, minWidth: 0 }}>
      <div className="bp-segmented-tabs" role="tablist" aria-label="FlowLang 检查器切换">
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'plan'}
          className={`bp-tab ${activeTab === 'plan' ? 'active' : ''}`}
          onClick={() => onTabChange('plan')}
        >
          执行计划 DAG
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'dryrun'}
          className={`bp-tab ${activeTab === 'dryrun' ? 'active' : ''}`}
          onClick={() => onTabChange('dryrun')}
        >
          Mock 试跑
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'sandbox'}
          className={`bp-tab ${activeTab === 'sandbox' ? 'active' : ''}`}
          onClick={() => onTabChange('sandbox')}
        >
          表达式沙箱
        </button>
      </div>

      {activeTab === 'plan' && (
        !compileRes ? (
          <div className="muted small">
            点击「静态校验与执行计划」执行 FlowLang 语法、类型、污点脱敏与预算静态检查，并渲染 SVG 执行计划 DAG。
          </div>
        ) : (
          <div data-testid="flowlang-compile-result" className="small" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <div className="button-strip">
              <span className={`pill ${compileRes.ok ? 'pill-ok' : 'pill-danger'}`}>
                {compileRes.ok ? '编译通过' : '存在静态阻断'}
              </span>
              <span className="pill pill-info">{compileRes.mode}</span>
            </div>
            {compileRes.error && <div className="notice-danger small" role="alert">{compileRes.error}</div>}
            {compileRes.plan && <FlowLangDagView plan={compileRes.plan} digest={compileRes.digest} />}
            {compileRes.diagnostics.length > 0 && (
              <ul className="issue-list">
                {compileRes.diagnostics.map((d, idx) => (
                  <li key={`${d.code}-${idx}`} style={{ color: d.severity === 'error' ? 'var(--danger)' : 'var(--warn)' }}>
                    <strong>[{d.code}]</strong> {d.span ? `(L${d.span.line}:${d.span.col}) ` : ''}{d.message}
                    {d.help ? `（建议：${d.help}）` : ''}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )
      )}

      {activeTab === 'dryrun' && flowPath && flowContent !== undefined && (
        <FlowLangDryRunPanel
          apiSources={apiSourcesMap}
          fnSources={fnSourcesMap}
          flowSources={flowSourcesMap}
          moduleConfig={moduleConfig}
          flowName={flowPath}
          flowSource={flowContent}
          envKeys={envKeys}
          packId={packId}
          hubSession={hubSession}
          onDryRun={dryRunFlowLang}
          onAttachCapabilityStub={onAttachCapabilityStub}
          onFetchContractStub={onFetchContractStub}
          onPreviewCapability={onPreviewCapability}
        />
      )}

      {activeTab === 'sandbox' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <strong>FlowLang 纯表达式沙箱</strong>
          <input
            aria-label="FlowLang 表达式"
            value={exprSrc}
            onChange={(e) => setExprSrc(e.target.value)}
            className="mono"
            style={{ fontSize: 12, padding: 6 }}
          />
          <textarea
            aria-label="沙箱变量 JSON"
            value={varsJson}
            onChange={(e) => setVarsJson(e.target.value)}
            rows={3}
            className="mono"
            style={{ fontSize: 12, padding: 6 }}
          />
          <button type="button" className="btn-secondary btn-sm" onClick={() => void handleEvalExpr()}>
            运行表达式
          </button>
          {evalRes && (
            <div data-testid="flowlang-eval-result" className="sub-card small">
              {evalRes.error ? (
                <span style={{ color: 'var(--danger)' }}>{evalRes.error}</span>
              ) : (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <code className="mono">{JSON.stringify(evalRes.value)}</code>
                  {evalRes.outputType && <span className="pill pill-info">type: {evalRes.outputType}</span>}
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
