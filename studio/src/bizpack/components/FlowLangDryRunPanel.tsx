import { useState } from 'react';
import { dryRunFlowLang } from '../flowLangClient';
import type { FlowLangDryRunMock, FlowLangDryRunResponse, FlowLangModuleConfig } from '../flowLangTypes';

export interface FlowLangDryRunPanelProps {
  apiSources: Record<string, string>;
  fnSources?: Record<string, string>;
  flowSources?: Record<string, string>;
  moduleConfig?: FlowLangModuleConfig;
  flowName: string;
  flowSource: string;
  envKeys?: string[];
  onDryRun?: typeof dryRunFlowLang;
}

function buildDefaultMocksJson(apiSources: Record<string, string>): string {
  const mocks: Record<string, { status: number; body: unknown }> = {};
  for (const src of Object.values(apiSources)) {
    for (const m of src.matchAll(/endpoint\s+([a-zA-Z0-9_.]+)/g)) {
      const id = m[1];
      if (!mocks[id]) {
        mocks[id] = { status: 200, body: [] };
      }
    }
  }
  return JSON.stringify(mocks, null, 2);
}

export function FlowLangDryRunPanel({
  apiSources,
  fnSources,
  flowSources,
  moduleConfig,
  flowName,
  flowSource,
  envKeys = [],
  onDryRun = dryRunFlowLang,
}: FlowLangDryRunPanelProps) {
  const [inputsJson, setInputsJson] = useState('{\n  "status": "paid",\n  "page_size": 10\n}');
  const [mocksJson, setMocksJson] = useState(() => buildDefaultMocksJson(apiSources));
  const [running, setRunning] = useState(false);
  const [parseError, setParseError] = useState('');
  const [result, setResult] = useState<FlowLangDryRunResponse | null>(null);

  function handleSeedMocks() {
    setMocksJson(buildDefaultMocksJson(apiSources));
    setParseError('');
  }

  async function handleRun() {
    setParseError('');
    let inputs: Record<string, unknown> = {};
    let mocks: Record<string, FlowLangDryRunMock> = {};
    try {
      inputs = inputsJson.trim() ? (JSON.parse(inputsJson) as Record<string, unknown>) : {};
    } catch (err) {
      setParseError(`Inputs JSON 解析失败: ${(err as Error).message}`);
      return;
    }
    try {
      mocks = mocksJson.trim() ? (JSON.parse(mocksJson) as Record<string, FlowLangDryRunMock>) : {};
    } catch (err) {
      setParseError(`Mocks JSON 解析失败: ${(err as Error).message}`);
      return;
    }

    const env: Record<string, string> = {};
    for (const key of envKeys) env[key] = `<mock:${key}>`;

    setRunning(true);
    try {
      const res = await onDryRun({
        apiSources,
        ...(fnSources ? { fnSources } : {}),
        ...(flowSources ? { flowSources } : {}),
        ...(moduleConfig ? { moduleConfig } : {}),
        flowName,
        flowSource,
        inputs,
        env,
        mocks,
      });
      setResult(res);
    } finally {
      setRunning(false);
    }
  }

  return (
    <div data-testid="flowlang-dryrun-panel" className="small" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
        <strong>输入参数（inputs JSON）</strong>
        <textarea
          aria-label="Dry-Run Inputs JSON"
          className="mono"
          rows={3}
          value={inputsJson}
          onChange={(e) => setInputsJson(e.target.value)}
          spellCheck={false}
          style={{ fontSize: 12, padding: 6 }}
        />
      </label>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <strong>Mock HTTP 桩（endpoint_id → status / body）</strong>
          <button type="button" className="btn-ghost btn-sm" onClick={handleSeedMocks}>
            自动填充端点桩
          </button>
        </div>
        <textarea
          aria-label="Dry-Run Mocks JSON"
          className="mono"
          rows={5}
          value={mocksJson}
          onChange={(e) => setMocksJson(e.target.value)}
          spellCheck={false}
          style={{ fontSize: 12, padding: 6 }}
        />
      </div>

      <button type="button" className="btn-sm" disabled={running} onClick={() => void handleRun()}>
        {running ? '试跑执行中...' : '运行 Mock 试跑'}
      </button>

      {parseError && (
        <div className="notice-danger small" role="alert">
          {parseError}
        </div>
      )}

      {result && (
        <div data-testid="flowlang-dryrun-result" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <div className="button-strip">
            <span className={`pill ${result.ok ? 'pill-ok' : 'pill-danger'}`}>
              {result.ok ? '试跑成功' : '试跑失败'}
            </span>
            <span className="pill pill-info">{result.mode}</span>
            <span className="pill pill-info">调用步数: {result.steps.length}</span>
          </div>

          {result.error && (
            <div className="notice-danger small">{result.error}</div>
          )}

          {result.rule_violations && result.rule_violations.length > 0 && (
            <div className="notice-warn small">
              <strong>规则拦截：</strong>
              {result.rule_violations.map((rv, i) => (
                <div key={i}>{rv.id ? `[${rv.id}] ` : ''}{rv.message}</div>
              ))}
            </div>
          )}

          {result.steps.length > 0 && (
            <div className="sub-card" style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              <strong>调用轨迹（Steps Trace）</strong>
              {result.steps.map((st, idx) => (
                <div
                  key={`${st.call_id}-${idx}`}
                  data-testid={`dryrun-step-${idx}`}
                  style={{
                    padding: '6px 8px',
                    borderRadius: 6,
                    background: 'var(--surface)',
                    border: '1px solid var(--border)',
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 3,
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 4 }}>
                    <span className="mono">
                      <strong>S{st.stage}</strong> · {st.endpoint_id}
                    </span>
                    <div style={{ display: 'flex', gap: 4 }}>
                      <span className={`pill ${st.status >= 400 ? 'pill-danger' : 'pill-ok'}`}>
                        HTTP {st.status}
                      </span>
                      <span className="pill pill-info">{st.duration_ms}ms</span>
                      <span className={`pill ${st.mock_hit ? 'pill-ok' : 'pill-warn'}`}>
                        {st.mock_hit ? 'Mock 命中' : '默认桩'}
                      </span>
                    </div>
                  </div>
                  {st.output_preview && (
                    <code className="mono muted" style={{ fontSize: 11, wordBreak: 'break-all' }}>
                      {st.output_preview}
                    </code>
                  )}
                </div>
              ))}
            </div>
          )}

          {result.output !== undefined && (
            <div className="sub-card" style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <strong>最终输出（Output JSON）</strong>
              <pre
                data-testid="flowlang-dryrun-output"
                className="mono"
                style={{
                  margin: 0,
                  padding: 8,
                  maxHeight: 180,
                  overflow: 'auto',
                  background: 'var(--code-bg)',
                  borderRadius: 6,
                  fontSize: 11.5,
                }}
              >
                {JSON.stringify(result.output, null, 2)}
              </pre>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
