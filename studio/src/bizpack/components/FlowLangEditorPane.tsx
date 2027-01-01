import { useEffect, useMemo, useState } from 'react';
import {
  compileFlowLangSpec,
  completeFlowLang,
  DEFAULT_FLOWLANG_API_SRC,
  DEFAULT_FLOWLANG_FLOW_SRC,
  formatFlowLangSource,
  importFlowLangAPI,
  listFlowLangFiles,
  saveFlowLangFile,
  type FlowLangCompileResponse,
  type FlowLangFileEntry,
} from '../flowLangClient';
import { FlowLangCodeEditor } from './FlowLangCodeEditor';
import { FlowLangImportApiBox } from './FlowLangImportApiBox';
import { FlowLangInspectorPanel, type FlowLangInspectorTab } from './FlowLangInspectorPanel';

export interface FlowLangEditorPaneProps {
  packDir?: string;
  packTitle: string;
  envKeys?: string[];
  reloadToken?: number;
}

function defaultApiEntries(): FlowLangFileEntry[] {
  return [{ path: 'apis/mall.api', content: DEFAULT_FLOWLANG_API_SRC }];
}

function defaultFlowEntries(): FlowLangFileEntry[] {
  return [{ path: 'flows/orders_with_store.flow', content: DEFAULT_FLOWLANG_FLOW_SRC }];
}

function sanitizeStem(raw: string, fallback: string): string {
  return raw.trim().replace(/[^a-zA-Z0-9_-]/g, '_') || fallback;
}

function buildStarterTemplate(kind: 'api' | 'flow', stem: string, firstApiPath: string): string {
  if (kind === 'api') {
    return `connector ${stem}_svc {\n  protocol: http\n}\n\nendpoint ${stem}.list {\n  connector: ${stem}_svc\n  effect: read\n  method: GET\n  path: "/api/${stem}"\n  output: any\n}\n`;
  }
  const apiBase = firstApiPath.split('/').pop() || 'mall.api';
  return `import api from "./${apiBase}"\n\nflow ${stem} {\n  inputs {\n    keyword?: string\n  }\n\n  return { ok: true, keyword: input.keyword }\n}\n`;
}

export function FlowLangEditorPane({
  packDir = '',
  packTitle,
  envKeys = [],
  reloadToken = 0,
}: FlowLangEditorPaneProps) {
  const [apiFiles, setApiFiles] = useState<FlowLangFileEntry[]>(defaultApiEntries);
  const [flowFiles, setFlowFiles] = useState<FlowLangFileEntry[]>(defaultFlowEntries);
  const [activeApiPath, setActiveApiPath] = useState('apis/mall.api');
  const [activeFlowPath, setActiveFlowPath] = useState('flows/orders_with_store.flow');
  const [dirtyPaths, setDirtyPaths] = useState<Record<string, boolean>>({});
  const [fileSourceLabel, setFileSourceLabel] = useState<'tauri' | 'http' | 'demo'>('demo');

  const [creatingKind, setCreatingKind] = useState<'api' | 'flow' | null>(null);
  const [newFileStem, setNewFileStem] = useState('');
  const [showImportBox, setShowImportBox] = useState(false);

  const [compileRes, setCompileRes] = useState<FlowLangCompileResponse | null>(null);
  const [compiling, setCompiling] = useState(false);
  const [statusMsg, setStatusMsg] = useState('');
  const [statusError, setStatusError] = useState('');
  const [inspectorTab, setInspectorTab] = useState<FlowLangInspectorTab>('plan');

  useEffect(() => {
    let cancelled = false;
    void listFlowLangFiles(packDir)
      .then((snap) => {
        if (cancelled) return;
        const nextApis = snap.apis.length > 0 ? snap.apis : defaultApiEntries();
        const nextFlows = snap.flows.length > 0 ? snap.flows : defaultFlowEntries();
        setApiFiles(nextApis);
        setFlowFiles(nextFlows);
        setActiveApiPath((prev) => (nextApis.some((f) => f.path === prev) ? prev : nextApis[0].path));
        setActiveFlowPath((prev) => (nextFlows.some((f) => f.path === prev) ? prev : nextFlows[0].path));
        setDirtyPaths({});
        setFileSourceLabel(snap.source ?? 'demo');
      })
      .catch((err) => {
        if (!cancelled) setStatusError(err instanceof Error ? err.message : String(err));
      });
    return () => { cancelled = true; };
  }, [packDir, reloadToken]);

  const activeApi = apiFiles.find((f) => f.path === activeApiPath) ?? apiFiles[0];
  const activeFlow = flowFiles.find((f) => f.path === activeFlowPath) ?? flowFiles[0];

  const apiSourcesMap = useMemo(() => {
    const map: Record<string, string> = {};
    for (const f of apiFiles) map[f.path] = f.content;
    return map;
  }, [apiFiles]);

  function updateFileContent(kind: 'api' | 'flow', path: string, nextContent: string) {
    if (kind === 'api') {
      setApiFiles((prev) => prev.map((f) => (f.path === path ? { ...f, content: nextContent } : f)));
    } else {
      setFlowFiles((prev) => prev.map((f) => (f.path === path ? { ...f, content: nextContent } : f)));
    }
    setDirtyPaths((prev) => ({ ...prev, [path]: true }));
  }

  async function handleSaveFile(path: string, content: string) {
    setStatusError('');
    setStatusMsg('');
    try {
      const res = await saveFlowLangFile(packDir, path, content);
      setDirtyPaths((prev) => ({ ...prev, [path]: false }));
      setStatusMsg(`已保存 ${res.path} (${res.bytes} B)`);
    } catch (err) {
      setStatusError(err instanceof Error ? err.message : String(err));
    }
  }

  async function handleFormatFile(kind: 'api' | 'flow', entry: FlowLangFileEntry) {
    setStatusError('');
    const res = await formatFlowLangSource(entry.content);
    if (!res.ok) {
      setStatusError(res.error || '格式化失败');
      return;
    }
    updateFileContent(kind, entry.path, res.formatted);
    setStatusMsg(`已格式化 ${entry.path}`);
  }

  function handleCreateFile() {
    if (!creatingKind) return;
    const stem = sanitizeStem(newFileStem, creatingKind === 'api' ? 'service' : 'new_flow');
    const targetPath = creatingKind === 'api' ? `apis/${stem}.api` : `flows/${stem}.flow`;
    const starter = buildStarterTemplate(creatingKind, stem, activeApi?.path ?? 'apis/mall.api');
    if (creatingKind === 'api') {
      if (!apiFiles.some((f) => f.path === targetPath)) {
        setApiFiles((prev) => [...prev, { path: targetPath, content: starter }]);
      }
      setActiveApiPath(targetPath);
    } else {
      if (!flowFiles.some((f) => f.path === targetPath)) {
        setFlowFiles((prev) => [...prev, { path: targetPath, content: starter }]);
      }
      setActiveFlowPath(targetPath);
    }
    setDirtyPaths((prev) => ({ ...prev, [targetPath]: true }));
    setCreatingKind(null);
    setNewFileStem('');
  }

  async function handleCompile() {
    if (!activeApi || !activeFlow) return;
    setCompiling(true);
    setStatusError('');
    try {
      const res = await compileFlowLangSpec(activeApi.path, activeApi.content, activeFlow.path, activeFlow.content, apiSourcesMap);
      setCompileRes(res);
      setInspectorTab('plan');
    } finally {
      setCompiling(false);
    }
  }

  const apiDiagnostics = (compileRes?.diagnostics ?? []).filter((d) => !d.span?.file || d.span.file.endsWith('.api'));
  const flowDiagnostics = (compileRes?.diagnostics ?? []).filter((d) => !d.span?.file || d.span.file.endsWith('.flow'));

  return (
    <section
      data-testid="flowlang-editor-pane"
      style={{ display: 'grid', gridTemplateColumns: 'minmax(0, 1fr) minmax(0, 1fr) 360px', gap: 14, minHeight: '100%' }}
    >
      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 8, minWidth: 0 }}>
        <div className="inline-header" style={{ marginBottom: 0, flexWrap: 'wrap', gap: 6 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <strong>接口契约</strong>
            <select
              aria-label="选择 API 契约文件"
              value={activeApi?.path ?? ''}
              onChange={(e) => setActiveApiPath(e.target.value)}
              className="mono"
              style={{ fontSize: 12, padding: '2px 6px' }}
            >
              {apiFiles.map((f) => (
                <option key={f.path} value={f.path}>{f.path}{dirtyPaths[f.path] ? ' ●' : ''}</option>
              ))}
            </select>
            <span className="pill pill-info">{packTitle}</span>
          </div>
          <div className="button-strip">
            <button type="button" className="btn-ghost btn-sm" onClick={() => setCreatingKind('api')}>+ 新建 .api</button>
            <button type="button" className="btn-ghost btn-sm" onClick={() => setShowImportBox((v) => !v)}>
              导入 OpenAPI / HAR / curl → .api
            </button>
            {activeApi && (
              <>
                <button type="button" className="btn-ghost btn-sm" onClick={() => void handleFormatFile('api', activeApi)}>格式化</button>
                <button type="button" className="btn-secondary btn-sm" aria-label="保存 API 文件" onClick={() => void handleSaveFile(activeApi.path, activeApi.content)}>
                  保存 (⌘S){dirtyPaths[activeApi.path] ? ' ●' : ''}
                </button>
              </>
            )}
          </div>
        </div>

        {creatingKind === 'api' && (
          <div className="input-row">
            <input type="text" aria-label="新建 API 文件名" placeholder="输入模块名（如 payment）" value={newFileStem} onChange={(e) => setNewFileStem(e.target.value)} className="mono" />
            <button type="button" className="btn-sm" onClick={handleCreateFile}>创建</button>
            <button type="button" className="btn-ghost btn-sm" onClick={() => setCreatingKind(null)}>取消</button>
          </div>
        )}

        {showImportBox && (
          <FlowLangImportApiBox
            onImportApi={importFlowLangAPI}
            onCancel={() => setShowImportBox(false)}
            onImported={(moduleName, apiSource, res) => {
              const targetPath = `apis/${moduleName}.api`;
              setApiFiles((prev) =>
                prev.some((f) => f.path === targetPath)
                  ? prev.map((f) => (f.path === targetPath ? { ...f, content: apiSource } : f))
                  : [...prev, { path: targetPath, content: apiSource }],
              );
              setActiveApiPath(targetPath);
              setDirtyPaths((prev) => ({ ...prev, [targetPath]: true }));
              setShowImportBox(false);
              setStatusMsg(`已生成 ${targetPath}（含 ${res.endpoint_count} 个端点，请按 ⌘S 保存）`);
            }}
          />
        )}

        {activeApi && (
          <FlowLangCodeEditor
            value={activeApi.content}
            onChange={(next) => updateFileContent('api', activeApi.path, next)}
            ariaLabel="FlowLang API 契约源码"
            testId="flowlang-api-editor"
            diagnostics={apiDiagnostics}
            onSave={() => void handleSaveFile(activeApi.path, activeApi.content)}
            onRequestCompletions={(prefix, line, col) =>
              completeFlowLang({ fileKind: 'api', apiSources: apiSourcesMap, envKeys, prefix, line, col }).then((r) => r.items)
            }
          />
        )}
      </div>

      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 8, minWidth: 0 }}>
        <div className="inline-header" style={{ marginBottom: 0, flexWrap: 'wrap', gap: 6 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <strong>声明式编排</strong>
            <select
              aria-label="选择 Flow 编排文件"
              value={activeFlow?.path ?? ''}
              onChange={(e) => setActiveFlowPath(e.target.value)}
              className="mono"
              style={{ fontSize: 12, padding: '2px 6px' }}
            >
              {flowFiles.map((f) => (
                <option key={f.path} value={f.path}>{f.path}{dirtyPaths[f.path] ? ' ●' : ''}</option>
              ))}
            </select>
          </div>
          <div className="button-strip">
            <button type="button" className="btn-ghost btn-sm" onClick={() => setCreatingKind('flow')}>+ 新建 .flow</button>
            {activeFlow && (
              <>
                <button type="button" className="btn-ghost btn-sm" aria-label="格式化 Flow" onClick={() => void handleFormatFile('flow', activeFlow)}>格式化</button>
                <button type="button" className="btn-secondary btn-sm" aria-label="保存 Flow 文件" onClick={() => void handleSaveFile(activeFlow.path, activeFlow.content)}>
                  保存 (⌘S){dirtyPaths[activeFlow.path] ? ' ●' : ''}
                </button>
              </>
            )}
            <button type="button" className="btn-sm" onClick={() => void handleCompile()} disabled={compiling}>
              {compiling ? '校验中...' : '静态校验与执行计划'}
            </button>
          </div>
        </div>

        {creatingKind === 'flow' && (
          <div className="input-row">
            <input type="text" aria-label="新建 Flow 文件名" placeholder="输入编排名（如 refund_check）" value={newFileStem} onChange={(e) => setNewFileStem(e.target.value)} className="mono" />
            <button type="button" className="btn-sm" onClick={handleCreateFile}>创建</button>
            <button type="button" className="btn-ghost btn-sm" onClick={() => setCreatingKind(null)}>取消</button>
          </div>
        )}

        {envKeys.length > 0 && activeFlow && (
          <div className="bp-chip-row">
            <span className="muted small">一键插入环境变量：</span>
            {envKeys.map((k) => (
              <button
                key={k}
                type="button"
                className="bp-env-chip mono"
                onClick={() => updateFileContent('flow', activeFlow.path, `${activeFlow.content}\n// 使用环境变量: env.${k}`)}
              >
                env.{k}
              </button>
            ))}
          </div>
        )}

        {activeFlow && (
          <FlowLangCodeEditor
            value={activeFlow.content}
            onChange={(next) => updateFileContent('flow', activeFlow.path, next)}
            ariaLabel="FlowLang 编排源码"
            testId="flowlang-flow-editor"
            diagnostics={flowDiagnostics}
            onSave={() => void handleSaveFile(activeFlow.path, activeFlow.content)}
            onRequestCompletions={(prefix, line, col) =>
              completeFlowLang({
                fileKind: 'flow',
                apiSources: apiSourcesMap,
                flowSource: activeFlow.content,
                envKeys,
                prefix,
                line,
                col,
              }).then((r) => r.items)
            }
          />
        )}

        {(statusMsg || statusError) && (
          <div
            data-testid="flowlang-status-banner"
            className={`small ${statusError ? 'notice-danger' : 'notice-ok'}`}
            role={statusError ? 'alert' : 'status'}
          >
            {statusError || statusMsg}
            <span className="muted" style={{ marginLeft: 8 }}>[{fileSourceLabel}]</span>
          </div>
        )}
      </div>

      <FlowLangInspectorPanel
        activeTab={inspectorTab}
        onTabChange={setInspectorTab}
        compileRes={compileRes}
        apiSourcesMap={apiSourcesMap}
        flowPath={activeFlow?.path}
        flowContent={activeFlow?.content}
        envKeys={envKeys}
      />
    </section>
  );
}
