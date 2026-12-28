import React, { useState } from 'react';
import type {
  IngestionProgressEvent,
  McpProbeInput,
  McpProbeResult,
  McpTransport,
  SourceKind,
  SourceRecord,
  SourceRole,
} from '../../../types/workbench';
import {
  SLOW_RUNNER_BINS,
  deriveNameFromUrl,
  normalizeUnicodeDashArg,
  parseEnvLines,
  parseHeaderLines,
  tokenizeShellArgs,
} from './sourceCommandUtils';
import { SourceRecordCard } from './SourceRecordCard';

export interface McpConfigTabProps {
  sources: SourceRecord[];
  activeJobs: Record<string, IngestionProgressEvent>;
  busy?: boolean;
  onAddSource: (input: {
    kind: SourceKind;
    name: string;
    locator: string;
    options?: Record<string, unknown>;
  }) => Promise<void> | void;
  onRemoveSource?: (sourceId: string) => Promise<void> | void;
  onSetSourceRole?: (sourceId: string, role: SourceRole) => Promise<void> | void;
  onProbeMcp?: (input: McpProbeInput) => Promise<McpProbeResult>;
  onControlJob: (jobId: string, action: 'pause' | 'resume' | 'cancel') => Promise<void> | void;
}

export const McpConfigTab: React.FC<McpConfigTabProps> = ({
  sources,
  activeJobs,
  busy = false,
  onAddSource,
  onRemoveSource,
  onSetSourceRole,
  onProbeMcp,
  onControlJob,
}) => {
  const [mcpName, setMcpName] = useState('');
  const [mcpTransport, setMcpTransport] = useState<McpTransport>('http');
  const [mcpEndpoint, setMcpEndpoint] = useState('http://127.0.0.1:8787/mcp');
  const [mcpCommand, setMcpCommand] = useState('npx');
  const [mcpArgsText, setMcpArgsText] = useState('-y @modelcontextprotocol/server-filesystem .');
  const [mcpEnvText, setMcpEnvText] = useState('');
  const [mcpBearer, setMcpBearer] = useState('');
  const [mcpHeadersText, setMcpHeadersText] = useState('');
  const [mcpProbing, setMcpProbing] = useState(false);
  const [mcpProbeResult, setMcpProbeResult] = useState<McpProbeResult | null>(null);
  const [mcpError, setMcpError] = useState<string | null>(null);

  const buildPayload = (): McpProbeInput => {
    const headers = parseHeaderLines(mcpHeadersText);
    if (mcpTransport === 'http') {
      return {
        transport: 'http',
        endpoint: mcpEndpoint.trim(),
        headers: Object.keys(headers).length > 0 ? headers : undefined,
        bearerToken: mcpBearer.trim() || undefined,
      };
    }
    const cmdTokens = tokenizeShellArgs(mcpCommand.trim());
    const explicitArgs = tokenizeShellArgs(mcpArgsText.trim());
    const resolvedBin = cmdTokens[0] ?? '';
    const mergedArgs = [...cmdTokens.slice(1), ...explicitArgs].map(normalizeUnicodeDashArg);
    const env = parseEnvLines(mcpEnvText);
    return {
      transport: 'stdio',
      command: resolvedBin,
      args: mergedArgs,
      env: Object.keys(env).length > 0 ? env : undefined,
    };
  };

  const resolvedBin = tokenizeShellArgs(mcpCommand.trim())[0]?.toLowerCase() ?? '';
  const isSlowPackageRunner = mcpTransport === 'stdio' && SLOW_RUNNER_BINS.has(resolvedBin);

  const handleProbe = async () => {
    setMcpError(null);
    setMcpProbeResult(null);
    const payload = buildPayload();
    if (payload.transport === 'http' && !payload.endpoint) {
      setMcpError('请填写 MCP HTTP Endpoint URL');
      return;
    }
    if (payload.transport === 'stdio' && !payload.command) {
      setMcpError('请填写 MCP Stdio 启动命令');
      return;
    }
    if (!onProbeMcp) {
      setMcpProbeResult({
        ok: true,
        serverName: payload.endpoint || payload.command,
        toolsCount: 0,
        resourcesCount: 0,
        tools: [],
      });
      return;
    }
    setMcpProbing(true);
    try {
      setMcpProbeResult(await onProbeMcp(payload));
    } catch (err) {
      setMcpProbeResult({
        ok: false,
        toolsCount: 0,
        resourcesCount: 0,
        tools: [],
        error: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setMcpProbing(false);
    }
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    const payload = buildPayload();
    if (payload.transport === 'http' && !payload.endpoint) {
      setMcpError('请填写 MCP HTTP Endpoint URL');
      return;
    }
    if (payload.transport === 'stdio' && !payload.command) {
      setMcpError('请填写 MCP Stdio 启动命令');
      return;
    }
    setMcpError(null);
    const locator =
      payload.transport === 'http'
        ? payload.endpoint!
        : `stdio://${payload.command}${(payload.args?.length ?? 0) > 0 ? ` ${payload.args!.join(' ')}` : ''}`;
    const displayName =
      mcpName.trim() ||
      mcpProbeResult?.serverName ||
      (payload.transport === 'http' ? deriveNameFromUrl(payload.endpoint!) : payload.command!);

    await onAddSource({
      kind: 'mcp_dev',
      name: displayName,
      locator,
      options: {
        transport: payload.transport,
        endpoint: payload.endpoint,
        command: payload.command,
        args: payload.args,
        headers: payload.headers,
        bearerToken: payload.bearerToken,
        env: payload.env,
        timeoutSecs: payload.timeoutSecs,
      },
    });
    setMcpName('');
    setMcpBearer('');
  };

  return (
    <div data-testid="sources-panel-mcp" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <form
        className="sub-card"
        data-testid="mcp-config-form"
        onSubmit={(e) => void handleSave(e)}
        style={{ display: 'flex', flexDirection: 'column', gap: 10 }}
      >
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <strong>独立 MCP 服务配置</strong>
          <div className="button-strip">
            <button
              type="button"
              data-testid="mcp-transport-http"
              className={mcpTransport === 'http' ? 'btn-sm' : 'btn-secondary btn-sm'}
              onClick={() => {
                setMcpTransport('http');
                setMcpProbeResult(null);
              }}
            >
              HTTP / SSE
            </button>
            <button
              type="button"
              data-testid="mcp-transport-stdio"
              className={mcpTransport === 'stdio' ? 'btn-sm' : 'btn-secondary btn-sm'}
              onClick={() => {
                setMcpTransport('stdio');
                setMcpProbeResult(null);
              }}
            >
              Stdio 本地命令
            </button>
          </div>
        </div>

        <label>
          <span>MCP 服务名称</span>
          <input
            type="text"
            data-testid="mcp-name-input"
            placeholder="例如：订单中心 Dev MCP"
            value={mcpName}
            onChange={(e) => setMcpName(e.target.value)}
          />
        </label>

        {mcpTransport === 'http' ? (
          <>
            <label>
              <span>MCP Endpoint URL *</span>
              <input
                type="text"
                className="mono"
                data-testid="mcp-endpoint-input"
                placeholder="http://127.0.0.1:8787/mcp"
                value={mcpEndpoint}
                onChange={(e) => setMcpEndpoint(e.target.value)}
              />
            </label>
            <div className="form-grid-2">
              <label>
                <span>Bearer Token（可选，不落 Git）</span>
                <input
                  type="password"
                  data-testid="mcp-bearer-input"
                  placeholder="留空则不发送 Authorization"
                  value={mcpBearer}
                  onChange={(e) => setMcpBearer(e.target.value)}
                />
              </label>
              <label>
                <span>自定义 Headers（每行 Key: Value）</span>
                <textarea
                  rows={2}
                  className="mono"
                  data-testid="mcp-headers-input"
                  placeholder="X-Tenant-Id: acme"
                  value={mcpHeadersText}
                  onChange={(e) => setMcpHeadersText(e.target.value)}
                />
              </label>
            </div>
          </>
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            <div className="form-grid-2">
              <label>
                <span>启动命令 / 完整命令行 (Command) *</span>
                <input
                  type="text"
                  className="mono"
                  data-testid="mcp-command-input"
                  placeholder="npx / uvx 或直接粘贴完整命令行"
                  value={mcpCommand}
                  onChange={(e) => setMcpCommand(e.target.value)}
                />
              </label>
              <label>
                <span>参数列表 (Args，可留空直接写在左侧命令中)</span>
                <input
                  type="text"
                  className="mono"
                  data-testid="mcp-args-input"
                  placeholder="-y @modelcontextprotocol/server-filesystem ."
                  value={mcpArgsText}
                  onChange={(e) => setMcpArgsText(e.target.value)}
                />
              </label>
            </div>
            <label>
              <span>环境变量（KEY=VALUE，每行一项，仅本地运行不入 Git）</span>
              <textarea
                rows={2}
                className="mono"
                data-testid="mcp-env-input"
                placeholder={'YAPI_TOKEN=your_token\nNODE_TLS_REJECT_UNAUTHORIZED=0'}
                value={mcpEnvText}
                onChange={(e) => setMcpEnvText(e.target.value)}
              />
            </label>
          </div>
        )}

        {mcpError && (
          <div className="inline-error" role="alert">
            {mcpError}
          </div>
        )}

        <div className="button-strip">
          <button
            type="button"
            className="btn-secondary"
            data-testid="mcp-probe-btn"
            disabled={mcpProbing || busy}
            onClick={() => void handleProbe()}
          >
            {mcpProbing ? '探测连接中...' : '🔍 测试连接并探测工具'}
          </button>
          <button type="submit" data-testid="mcp-save-btn" disabled={busy}>
            保存并接入 MCP
          </button>
        </div>

        {mcpProbing && isSlowPackageRunner && (
          <div className="notice-warn" role="status" data-testid="mcp-probing-hint">
            正在探测 MCP 服务（首次通过 npx/uvx 拉包可能需要 15~45 秒）...
          </div>
        )}

        {mcpProbeResult && (
          <div
            className={mcpProbeResult.ok ? 'notice-ok' : 'notice-danger'}
            data-testid="mcp-probe-result"
          >
            {mcpProbeResult.ok ? (
              <>
                <strong>
                  ✅ 连接成功：{mcpProbeResult.serverName || 'MCP Server'}（发现{' '}
                  {mcpProbeResult.toolsCount} 个工具 · {mcpProbeResult.resourcesCount} 个资源）
                </strong>
                {mcpProbeResult.tools.length > 0 && (
                  <ul className="small" style={{ margin: '6px 0 0 18px', padding: 0 }}>
                    {mcpProbeResult.tools.slice(0, 8).map((tool) => (
                      <li key={tool.name}>
                        <span className="mono">{tool.name}</span>
                        {tool.description ? ` — ${tool.description}` : ''}
                      </li>
                    ))}
                  </ul>
                )}
              </>
            ) : (
              <>
                <strong>❌ 连接探测失败：</strong>
                <pre
                  className="mono small"
                  data-testid="mcp-probe-error-detail"
                  style={{
                    margin: '6px 0 0 0',
                    whiteSpace: 'pre-wrap',
                    wordBreak: 'break-word',
                    maxHeight: 160,
                    overflowY: 'auto',
                    background: 'rgba(0, 0, 0, 0.25)',
                    padding: 8,
                    borderRadius: 6,
                  }}
                >
                  {mcpProbeResult.error || '无法连接 MCP 服务'}
                </pre>
              </>
            )}
          </div>
        )}
      </form>

      <section style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <strong>已配置 MCP 服务（{sources.length}）</strong>
        {sources.length === 0 ? (
          <div className="small muted">暂未配置独立 MCP 工具服务。</div>
        ) : (
          sources.map((src) => (
            <SourceRecordCard
              key={src.sourceId}
              source={src}
              job={src.activeJobId ? activeJobs[src.activeJobId] : undefined}
              busy={busy}
              onRemove={onRemoveSource ? (id) => void onRemoveSource(id) : undefined}
              onSetRole={onSetSourceRole}
              onControlJob={(jobId, act) => void onControlJob(jobId, act)}
            />
          ))
        )}
      </section>
    </div>
  );
};
