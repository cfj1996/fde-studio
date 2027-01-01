import { useMemo, useState } from 'react';
import type { StudioAuthSession } from '../../auth/studioAuth';
import {
  previewHubCapability,
  type fetchHubContractStub,
  type HubCapabilityPreviewEnv,
} from '../client/capabilityStubClient';
import {
  buildDefaultCapabilityMocks,
  extractReferencedCapabilities,
  resolveCapabilityPreviewInputs,
} from '../flowLangCapabilityHelpers';
import { dryRunFlowLang } from '../flowLangClient';
import type {
  CapabilityPackageStub,
  FlowLangDryRunMock,
  FlowLangDryRunResponse,
  FlowLangModuleConfig,
} from '../flowLangTypes';
import { CapabilityStubAttachBox } from './CapabilityStubAttachBox';

export type FlowLangDryRunPreviewMode = 'mock' | 'hub_proxy';

export interface FlowLangDryRunPanelProps {
  apiSources: Record<string, string>;
  fnSources?: Record<string, string>;
  flowSources?: Record<string, string>;
  moduleConfig?: FlowLangModuleConfig;
  flowName: string;
  flowSource: string;
  envKeys?: string[];
  packId?: string;
  hubSession?: StudioAuthSession | null;
  onDryRun?: typeof dryRunFlowLang;
  onPreviewCapability?: typeof previewHubCapability;
  onFetchContractStub?: typeof fetchHubContractStub;
  onAttachCapabilityStub?: (pkgKey: string, stub: CapabilityPackageStub) => void;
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
  packId,
  hubSession = null,
  onDryRun = dryRunFlowLang,
  onPreviewCapability,
  onFetchContractStub,
  onAttachCapabilityStub,
}: FlowLangDryRunPanelProps) {
  const [previewMode, setPreviewMode] = useState<FlowLangDryRunPreviewMode>('mock');
  const [proxyEnv, setProxyEnv] = useState<HubCapabilityPreviewEnv>('test');
  const [showStubBox, setShowStubBox] = useState(false);
  const [localCapabilities, setLocalCapabilities] = useState<Record<string, CapabilityPackageStub>>({});
  const [inputsJson, setInputsJson] = useState('{\n  "status": "paid",\n  "page_size": 10\n}');
  const [mocksJson, setMocksJson] = useState(() => buildDefaultMocksJson(apiSources));
  const [running, setRunning] = useState(false);
  const [parseError, setParseError] = useState('');
  const [result, setResult] = useState<FlowLangDryRunResponse | null>(null);

  const effectiveModuleConfig = useMemo<FlowLangModuleConfig | undefined>(() => {
    const mergedCaps = { ...(moduleConfig?.capabilities ?? {}), ...localCapabilities };
    const hasCaps = Object.keys(mergedCaps).length > 0;
    if (!moduleConfig && !hasCaps) return undefined;
    return { ...(moduleConfig ?? {}), ...(hasCaps ? { capabilities: mergedCaps } : {}) };
  }, [moduleConfig, localCapabilities]);

  const referencedCapabilities = useMemo(
    () => extractReferencedCapabilities(flowSource, effectiveModuleConfig),
    [flowSource, effectiveModuleConfig],
  );
  const attachedStubCount = Object.keys(effectiveModuleConfig?.capabilities ?? {}).length;

  function handleAttachStub(pkgKey: string, stub: CapabilityPackageStub) {
    setLocalCapabilities((prev) => ({ ...prev, [pkgKey]: stub }));
    onAttachCapabilityStub?.(pkgKey, stub);
  }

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
      const capabilityMocks = buildDefaultCapabilityMocks(effectiveModuleConfig);
      if (previewMode === 'hub_proxy' && referencedCapabilities.length > 0) {
        const hasSession = Boolean(hubSession?.hubUrl && hubSession?.accessToken);
        if (!hasSession && !onPreviewCapability) {
          setParseError('请先登录 Hub 后再启用非生产测试代理联调');
          return;
        }
        const previewFn = onPreviewCapability ?? previewHubCapability;
        for (const cap of referencedCapabilities) {
          const previewRes = await previewFn(hubSession?.hubUrl ?? '', hubSession?.accessToken ?? '', {
            consumer_pack_id: packId?.trim() || 'local-draft',
            provider_pack_id: cap.providerPackId,
            export_key: cap.exportKey,
            env_id: proxyEnv,
            inputs: resolveCapabilityPreviewInputs(cap, inputs),
          });
          capabilityMocks[cap.fullRef] = previewRes.output;
        }
      }

      const res = await onDryRun({
        apiSources,
        ...(fnSources ? { fnSources } : {}),
        ...(flowSources ? { flowSources } : {}),
        ...(effectiveModuleConfig ? { moduleConfig: effectiveModuleConfig } : {}),
        flowName,
        flowSource,
        inputs,
        env,
        mocks,
        ...(Object.keys(capabilityMocks).length > 0 ? { capability_mocks: capabilityMocks } : {}),
      });
      setResult(res);
    } catch (err) {
      setParseError(err instanceof Error ? err.message : String(err));
    } finally {
      setRunning(false);
    }
  }

  return (
    <div data-testid="flowlang-dryrun-panel" className="small" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div className="bp-segmented-tabs" role="tablist" aria-label="试跑预览模式">
        <button
          type="button" role="tab" aria-selected={previewMode === 'mock'}
          className={`bp-tab ${previewMode === 'mock' ? 'active' : ''}`}
          onClick={() => setPreviewMode('mock')}
        >
          本地 Mock（默认·离线）
        </button>
        <button
          type="button" role="tab" aria-selected={previewMode === 'hub_proxy'}
          className={`bp-tab ${previewMode === 'hub_proxy' ? 'active' : ''}`}
          onClick={() => setPreviewMode('hub_proxy')}
        >
          Hub 测试代理联调
        </button>
      </div>

      <div className="inline-header" style={{ marginBottom: 0 }}>
        <button type="button" className="btn-ghost btn-sm" onClick={() => setShowStubBox((v) => !v)}>
          + 拉取第三方契约存根
        </button>
        {attachedStubCount > 0 && <span className="pill pill-info">已挂载存根: {attachedStubCount}</span>}
      </div>

      {showStubBox && (
        <CapabilityStubAttachBox
          hubSession={hubSession} attachedCapabilities={effectiveModuleConfig?.capabilities}
          onFetchContractStub={onFetchContractStub} onAttach={handleAttachStub} onClose={() => setShowStubBox(false)}
        />
      )}

      {previewMode === 'hub_proxy' && (
        <div data-testid="hub-proxy-info-banner" className="sub-card small" style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6, flexWrap: 'wrap' }}>
            <span className="pill pill-info">仅限非生产只读代理 · 密钥与源码不出 Hub</span>
            <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <span>环境</span>
              <select
                aria-label="Hub 代理环境" value={proxyEnv}
                onChange={(e) => setProxyEnv(e.target.value as HubCapabilityPreviewEnv)}
                style={{ fontSize: 12, padding: '2px 6px' }}
              >
                <option value="test">test</option>
                <option value="staging">staging</option>
              </select>
            </label>
          </div>
          {referencedCapabilities.length > 0 ? (
            <span className="muted">
              待代理能力：<code className="mono">{referencedCapabilities.map((c) => c.fullRef).join(', ')}</code>
            </span>
          ) : (
            <span className="muted">当前编排未引用第三方 @org/pkg 能力，将直接执行本地引擎试跑。</span>
          )}
        </div>
      )}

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
        {running
          ? (previewMode === 'hub_proxy' ? '代理联调执行中...' : '试跑执行中...')
          : (previewMode === 'hub_proxy' ? '运行 Hub 代理联调' : '运行 Mock 试跑')}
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
          {result.error && <div className="notice-danger small">{result.error}</div>}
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
                    padding: '6px 8px', borderRadius: 6, background: 'var(--surface)',
                    border: '1px solid var(--border)', display: 'flex', flexDirection: 'column', gap: 3,
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 4 }}>
                    <span className="mono"><strong>S{st.stage}</strong> · {st.endpoint_id}</span>
                    <div style={{ display: 'flex', gap: 4 }}>
                      <span className={`pill ${st.status >= 400 ? 'pill-danger' : 'pill-ok'}`}>HTTP {st.status}</span>
                      <span className="pill pill-info">{st.duration_ms}ms</span>
                      <span className={`pill ${st.mock_hit ? 'pill-ok' : 'pill-warn'}`}>
                        {st.mock_hit ? 'Mock 命中' : '默认桩'}
                      </span>
                    </div>
                  </div>
                  {st.output_preview && (
                    <code className="mono muted" style={{ fontSize: 11, wordBreak: 'break-all' }}>{st.output_preview}</code>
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
                  margin: 0, padding: 8, maxHeight: 180, overflow: 'auto',
                  background: 'var(--code-bg)', borderRadius: 6, fontSize: 11.5,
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
