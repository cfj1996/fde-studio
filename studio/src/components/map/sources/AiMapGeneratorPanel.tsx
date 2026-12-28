import React, { useMemo, useState } from 'react';
import type {
  ApplyPlanResult,
  LlmConnectionMode,
  MapPlanPreview,
  MapPlanRequest,
  PlannedCapabilityDraft,
  SourceRecord,
  ThinkingLevel,
} from '../../../types/workbench';

export interface AiMapGeneratorPanelProps {
  packDir: string;
  sources: SourceRecord[];
  hubUrl?: string;
  accessToken?: string;
  busy?: boolean;
  onPlanMapWithAi: (request: MapPlanRequest) => Promise<MapPlanPreview>;
  onApplyPlanPreview: (preview: MapPlanPreview) => Promise<ApplyPlanResult>;
}

const THINKING_OPTIONS: Array<{ value: ThinkingLevel; label: string; hint: string }> = [
  { value: 'low', label: '⚡ 快速 (low)', hint: '轻量聚合，适合大批量接口初筛' },
  { value: 'medium', label: '⚖️ 均衡 · 默认 (medium)', hint: '日常建图与读写链路归并推荐' },
  { value: 'high', label: '🧠 深度分析 (high)', hint: '复杂跨模块业务域梳理与护栏推理' },
];

const PIPELINE_STEPS = [
  '① 读取源码注释与资料事实',
  '② 源码路由与 API/MCP 中文对齐',
  '③ 按业务域与模块中文归类',
  '④ 生成可视化模块与功能树',
];

function groupCapabilitiesByHierarchy(caps: PlannedCapabilityDraft[]) {
  const byDom = new Map<
    string,
    { domainTitle: string; modules: Map<string, { moduleTitle: string; items: PlannedCapabilityDraft[] }> }
  >();
  for (const c of caps) {
    const domTitle = c.domainTitle || c.domainId.replace(/^dom\./, '');
    const modTitle = c.moduleTitle || c.moduleId.split('.').pop() || '核心模块';
    let dEntry = byDom.get(c.domainId);
    if (!dEntry) {
      dEntry = { domainTitle: domTitle, modules: new Map() };
      byDom.set(c.domainId, dEntry);
    }
    let mEntry = dEntry.modules.get(c.moduleId);
    if (!mEntry) {
      mEntry = { moduleTitle: modTitle, items: [] };
      dEntry.modules.set(c.moduleId, mEntry);
    }
    mEntry.items.push(c);
  }
  return Array.from(byDom.entries());
}

export const AiMapGeneratorPanel: React.FC<AiMapGeneratorPanelProps> = ({
  packDir,
  sources,
  hubUrl,
  accessToken,
  busy = false,
  onPlanMapWithAi,
  onApplyPlanPreview,
}) => {
  const hasHubAuth = Boolean(hubUrl && accessToken);
  const [userIntent, setUserIntent] = useState('');
  const [thinkingLevel, setThinkingLevel] = useState<ThinkingLevel>('medium');
  const [mode, setMode] = useState<LlmConnectionMode>(
    hasHubAuth ? 'hub_gateway' : 'deterministic_only',
  );
  const [ollamaUrl, setOllamaUrl] = useState('http://127.0.0.1:11434');
  const [ollamaModel, setOllamaModel] = useState('qwen2.5-coder:7b');
  const [verifyEdges, setVerifyEdges] = useState(true);
  const [planning, setPlanning] = useState(false);
  const [applying, setApplying] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [preview, setPreview] = useState<MapPlanPreview | null>(null);

  const summary = useMemo(() => {
    const codeRepos = sources.filter((s) => s.kind === 'code_repo').length;
    const apiDocs = sources.filter((s) => s.kind === 'openapi').length;
    const mcps = sources.filter((s) => s.kind === 'mcp_dev').length;
    const docs = sources.filter((s) => !['code_repo', 'openapi', 'mcp_dev'].includes(s.kind)).length;
    const totalFacts = sources.reduce((acc, s) => acc + (s.factCount || 0), 0);
    return { codeRepos, apiDocs, mcps, docs, totalFacts };
  }, [sources]);

  const groupedPreview = useMemo(
    () => (preview ? groupCapabilitiesByHierarchy(preview.capabilities) : []),
    [preview],
  );

  const handlePlan = async () => {
    setError(null);
    setPlanning(true);
    try {
      const req: MapPlanRequest = {
        packDir,
        userIntent: userIntent.trim(),
        verifyLowConfidenceEdges: verifyEdges && mode !== 'deterministic_only',
        llm: {
          mode,
          hubUrl: mode === 'hub_gateway' ? hubUrl : undefined,
          accessToken: mode === 'hub_gateway' ? accessToken : undefined,
          ollamaUrl: mode === 'ollama_local' ? ollamaUrl.trim() : undefined,
          ollamaModel: mode === 'ollama_local' ? ollamaModel.trim() : undefined,
          thinkingLevel,
        },
      };
      setPreview(await onPlanMapWithAi(req));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setPlanning(false);
    }
  };

  const handleApply = async () => {
    if (!preview) return;
    setError(null);
    setApplying(true);
    try {
      await onApplyPlanPreview(preview);
      setPreview(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setApplying(false);
    }
  };

  const isWorking = busy || planning || applying;

  return (
    <div data-testid="ai-map-generator-panel" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <section className="sub-card" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <strong>已接入资料与源码图谱上下文</strong>
          <span className="pill pill-info">事实 {summary.totalFacts} 条</span>
        </div>
        <div className="button-strip">
          <span className="pill">源码仓库 {summary.codeRepos}</span>
          <span className="pill">API 文档 {summary.apiDocs}</span>
          <span className="pill">MCP 对齐 {summary.mcps}</span>
          <span className="pill">文档/图片 {summary.docs}</span>
        </div>
        {sources.length === 0 && (
          <div className="notice-warn small">
            尚未接入任何资料源，请先在「本地资源」「远程资源」或「MCP 配置」拖入代码目录或接口文档。
          </div>
        )}
      </section>

      <section className="sub-card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <label>
          <span>业务建图意图（描述各资料的作用、业务重点模块、需忽略的内部接口）</span>
          <textarea
            rows={3}
            data-testid="ai-plan-intent-input"
            placeholder="例如：order-service 是核心订单与退款源码；yapi MCP 提供中文接口名；按「订单中心 / 售后退款」模块梳理，忽略健康检查接口。"
            value={userIntent}
            onChange={(e) => setUserIntent(e.target.value)}
            disabled={isWorking}
          />
        </label>

        <div>
          <div className="small muted" style={{ marginBottom: 6 }}>
            AI 思考等级（由公司总控台统一路由模型，无需配置厂商与模型名）
          </div>
          <div className="button-strip" role="radiogroup" aria-label="AI 思考等级">
            {THINKING_OPTIONS.map((opt) => (
              <button
                key={opt.value}
                type="button"
                role="radio"
                aria-checked={thinkingLevel === opt.value}
                data-testid={`thinking-level-${opt.value}`}
                className={thinkingLevel === opt.value ? 'btn-sm' : 'btn-secondary btn-sm'}
                title={opt.hint}
                disabled={isWorking}
                onClick={() => setThinkingLevel(opt.value)}
              >
                {opt.label}
              </button>
            ))}
          </div>
        </div>

        <label>
          <span>推理通道</span>
          <select
            data-testid="ai-plan-engine-mode"
            value={mode}
            disabled={isWorking}
            onChange={(e) => setMode(e.target.value as LlmConnectionMode)}
          >
            <option value="hub_gateway">🏢 公司统一 LLM 网关（免配 Key · 深度中文归类）</option>
            <option value="ollama_local">💻 本机 Ollama 兜底（127.0.0.1 离线推理）</option>
            <option value="deterministic_only">⚙️ 离线中文词典归并（基于注释/YApi/词典零 LLM）</option>
          </select>
        </label>

        {mode === 'ollama_local' && (
          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
            <label>
              <span>Ollama 地址（仅限本机）</span>
              <input type="text" value={ollamaUrl} disabled={isWorking} onChange={(e) => setOllamaUrl(e.target.value)} />
            </label>
            <label>
              <span>本地模型名</span>
              <input type="text" value={ollamaModel} disabled={isWorking} onChange={(e) => setOllamaModel(e.target.value)} />
            </label>
          </div>
        )}

        {mode !== 'deterministic_only' && (
          <label style={{ flexDirection: 'row', alignItems: 'center', gap: 8 }}>
            <input
              type="checkbox"
              data-testid="ai-plan-verify-edges-checkbox"
              checked={verifyEdges}
              disabled={isWorking}
              onChange={(e) => setVerifyEdges(e.target.checked)}
              style={{ width: 'auto' }}
            />
            <span className="small">自动复核源码图谱中的低信度调用边（防止同名方法误连）</span>
          </label>
        )}

        <div className="button-strip">
          <button
            type="button"
            data-testid="ai-plan-start-btn"
            disabled={isWorking || sources.length === 0}
            onClick={() => void handlePlan()}
          >
            {planning ? '⏳ 正在分析源码并生成中文业务地图…' : '🚀 启动生成中文业务地图预览'}
          </button>
        </div>

        {planning && (
          <div className="bound-box" data-testid="ai-plan-stepper" style={{ padding: 10 }}>
            <div className="small" style={{ fontWeight: 600, marginBottom: 6 }}>
              实时建图流水线执行中…
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6 }}>
              {PIPELINE_STEPS.map((st) => (
                <div key={st} className="small muted">
                  ⏳ {st}
                </div>
              ))}
            </div>
          </div>
        )}

        {error && <div className="notice-danger small">{error}</div>}
      </section>

      {preview && (
        <section
          className="sub-card"
          data-testid="ai-plan-preview-card"
          style={{ display: 'flex', flexDirection: 'column', gap: 10, borderColor: '#10b981' }}
        >
          <div className="inline-header" style={{ marginBottom: 0 }}>
            <strong>中文业务地图预览（业务域 → 模块 → 功能）</strong>
            <span className="pill pill-ok">
              {preview.modeUsed} · {preview.thinkingLevel}
            </span>
          </div>

          <div className="button-strip">
            <span className="pill">命中事实 {preview.matchedFactsCount}</span>
            <span className="pill">源码符号 {preview.graphSymbolsCount}</span>
            <span className="pill pill-info">源码↔文档对齐 {preview.alignedRoutesCount}</span>
            <span className="pill pill-ok">规划功能 {preview.capabilities.length}</span>
            <span className="pill">流转连线 {preview.edges.length}</span>
            {(preview.verifiedEdgesCount > 0 || preview.rejectedEdgesCount > 0) && (
              <span className="pill pill-warn">
                边复核 ✓{preview.verifiedEdgesCount} / ✕{preview.rejectedEdgesCount}
              </span>
            )}
          </div>

          {preview.warnings.map((w, i) => (
            <div key={i} className="notice-warn small">
              {w}
            </div>
          ))}

          <div style={{ maxHeight: 240, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: 8 }}>
            {groupedPreview.map(([domId, dom]) => (
              <div key={domId} className="bound-box" style={{ padding: 8 }}>
                <div className="small" style={{ fontWeight: 700, marginBottom: 6 }}>
                  🗂️ {dom.domainTitle}
                </div>
                {Array.from(dom.modules.entries()).map(([modId, mod]) => (
                  <div key={modId} style={{ marginLeft: 10, marginBottom: 6 }}>
                    <div className="small muted" style={{ fontWeight: 600, marginBottom: 4 }}>
                      📦 {mod.moduleTitle}（{mod.items.length} 项功能）
                    </div>
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 4, marginLeft: 10 }}>
                      {mod.items.map((cap) => (
                        <div key={cap.nodeId} className="small" style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
                          <span>
                            {cap.role === 'save' ? '✏️' : cap.role === 'rule' ? '📜' : '🔍'}{' '}
                            <strong>{cap.title}</strong>
                            {cap.subtitle && <span className="muted"> — {cap.subtitle}</span>}
                          </span>
                          <span className="pill">{cap.factIds.length} 资料</span>
                        </div>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            ))}
          </div>

          <div className="button-strip">
            <button
              type="button"
              data-testid="ai-plan-apply-btn"
              disabled={isWorking || preview.capabilities.length === 0}
              onClick={() => void handleApply()}
            >
              {applying
                ? '正在落盘布局并居中展示…'
                : preview.isExistingMap
                  ? '✅ 合并到当前地图（保护已锁定节点）'
                  : '✅ 确认应用并展开地图'}
            </button>
            <button
              type="button"
              className="btn-secondary"
              disabled={isWorking}
              onClick={() => setPreview(null)}
            >
              取消预览
            </button>
          </div>
        </section>
      )}
    </div>
  );
};
