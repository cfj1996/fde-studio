import { useEffect, useMemo, useState } from 'react';
import type { StudioAuthSession } from '../../auth/studioAuth';
import type { fetchHubContractStub, previewHubCapability } from '../client/capabilityStubClient';
import {
  compileFlowLangSpec,
  completeFlowLang,
  DEFAULT_FLOWLANG_API_SRC,
  DEFAULT_FLOWLANG_FLOW_SRC,
  DEFAULT_FLOWLANG_FN_SRC,
  formatFlowLangSource,
  importFlowLangAPI,
  listFlowLangFiles,
  resolveNewFlowLangPath,
  saveFlowLangFile,
  type CapabilityPackageStub,
  type FlowLangCompileResponse,
  type FlowLangFileEntry,
  type FlowLangFileKind,
  type FlowLangModuleConfig,
} from '../flowLangClient';
import { buildFlowLangStarterTemplate, toFlowLangSourceMap } from '../flowLangPaths';
import { FlowLangCodeEditor } from './FlowLangCodeEditor';
import { FlowLangFileTree } from './FlowLangFileTree';
import { FlowLangImportApiBox } from './FlowLangImportApiBox';
import { FlowLangInspectorPanel, type FlowLangInspectorTab } from './FlowLangInspectorPanel';

export interface FlowLangEditorPaneProps {
  packDir?: string;
  packId?: string;
  packTitle: string;
  envKeys?: string[];
  reloadToken?: number;
  hubSession?: StudioAuthSession | null;
  onFetchContractStub?: typeof fetchHubContractStub;
  onPreviewCapability?: typeof previewHubCapability;
}

const defaultApis = (): FlowLangFileEntry[] => [{ path: 'apis/mall.api', content: DEFAULT_FLOWLANG_API_SRC }];
const defaultFns = (): FlowLangFileEntry[] => [{ path: 'fns/common.fn', content: DEFAULT_FLOWLANG_FN_SRC }];
const defaultFlows = (): FlowLangFileEntry[] => [{ path: 'flows/orders_with_store.flow', content: DEFAULT_FLOWLANG_FLOW_SRC }];

export function FlowLangEditorPane({
  packDir = '',
  packId,
  packTitle,
  envKeys = [],
  reloadToken = 0,
  hubSession = null,
  onFetchContractStub,
  onPreviewCapability,
}: FlowLangEditorPaneProps) {
  const [apiFiles, setApiFiles] = useState<FlowLangFileEntry[]>(defaultApis);
  const [fnFiles, setFnFiles] = useState<FlowLangFileEntry[]>(defaultFns);
  const [flowFiles, setFlowFiles] = useState<FlowLangFileEntry[]>(defaultFlows);
  const [moduleConfig, setModuleConfig] = useState<FlowLangModuleConfig | undefined>(undefined);

  const [activeModuleKind, setActiveModuleKind] = useState<'api' | 'fn'>('api');
  const [activeApiPath, setActiveApiPath] = useState('apis/mall.api');
  const [activeFnPath, setActiveFnPath] = useState('fns/common.fn');
  const [activeFlowPath, setActiveFlowPath] = useState('flows/orders_with_store.flow');
  const [dirtyPaths, setDirtyPaths] = useState<Record<string, boolean>>({});
  const [fileSourceLabel, setFileSourceLabel] = useState<'tauri' | 'http' | 'demo'>('demo');

  const [creatingFlowInline, setCreatingFlowInline] = useState(false);
  const [newFlowStem, setNewFlowStem] = useState('');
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
        const nextApis = snap.apis.length > 0 ? snap.apis : defaultApis();
        const nextFns = snap.fns ?? [];
        const nextFlows = snap.flows.length > 0 ? snap.flows : defaultFlows();
        setApiFiles(nextApis);
        setFnFiles(nextFns);
        setFlowFiles(nextFlows);
        setModuleConfig(snap.module_config);
        setActiveApiPath((prev) => (nextApis.some((f) => f.path === prev) ? prev : nextApis[0].path));
        setActiveFnPath((prev) => (nextFns.some((f) => f.path === prev) ? prev : (nextFns[0]?.path ?? '')));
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
  const activeFn = fnFiles.find((f) => f.path === activeFnPath) ?? fnFiles[0];
  const activeFlow = flowFiles.find((f) => f.path === activeFlowPath) ?? flowFiles[0];
  const effectiveModuleKind: 'api' | 'fn' = activeModuleKind === 'fn' && activeFn ? 'fn' : 'api';
  const activeModuleFile = effectiveModuleKind === 'fn' ? activeFn : activeApi;

  const apiSourcesMap = useMemo(() => toFlowLangSourceMap(apiFiles), [apiFiles]);
  const fnSourcesMap = useMemo(() => toFlowLangSourceMap(fnFiles), [fnFiles]);
  const flowSourcesMap = useMemo(() => toFlowLangSourceMap(flowFiles), [flowFiles]);

  function updateFileContent(kind: FlowLangFileKind, path: string, nextContent: string) {
    const updater = (prev: FlowLangFileEntry[]) => prev.map((f) => (f.path === path ? { ...f, content: nextContent } : f));
    if (kind === 'api') setApiFiles(updater);
    else if (kind === 'fn') setFnFiles(updater);
    else setFlowFiles(updater);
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

  async function handleFormatFile(kind: FlowLangFileKind, entry: FlowLangFileEntry) {
    setStatusError('');
    const res = await formatFlowLangSource(entry.content);
    if (!res.ok) {
      setStatusError(res.error || '格式化失败');
      return;
    }
    updateFileContent(kind, entry.path, res.formatted);
    setStatusMsg(`已格式化 ${entry.path}`);
  }

  function handleSelectTreeFile(kind: FlowLangFileKind, path: string) {
    if (kind === 'flow') {
      setActiveFlowPath(path);
      return;
    }
    setActiveModuleKind(kind);
    if (kind === 'api') setActiveApiPath(path);
    else setActiveFnPath(path);
  }

  function handleCreateFile(kind: FlowLangFileKind, rawPath: string): string | null {
    let targetPath: string;
    try {
      targetPath = resolveNewFlowLangPath(kind, rawPath);
    } catch (err) {
      return err instanceof Error ? err.message : String(err);
    }
    const starter = buildFlowLangStarterTemplate(kind, targetPath, activeApi?.path ?? 'apis/mall.api');
    const appendIfMissing = (prev: FlowLangFileEntry[]) =>
      (prev.some((f) => f.path === targetPath) ? prev : [...prev, { path: targetPath, content: starter }]);
    if (kind === 'api') {
      setApiFiles(appendIfMissing);
      setActiveModuleKind('api');
      setActiveApiPath(targetPath);
    } else if (kind === 'fn') {
      setFnFiles(appendIfMissing);
      setActiveModuleKind('fn');
      setActiveFnPath(targetPath);
    } else {
      setFlowFiles(appendIfMissing);
      setActiveFlowPath(targetPath);
    }
    setDirtyPaths((prev) => ({ ...prev, [targetPath]: true }));
    setStatusError('');
    setStatusMsg(`已创建 ${targetPath}（请按 ⌘S 保存）`);
    return null;
  }

  function handleQuickCreateFlow() {
    const err = handleCreateFile('flow', newFlowStem || 'new_flow');
    if (err) {
      setStatusError(err);
      return;
    }
    setCreatingFlowInline(false);
    setNewFlowStem('');
  }

  async function handleCompile() {
    if (!activeApi || !activeFlow) return;
    setCompiling(true);
    setStatusError('');
    try {
      const res = await compileFlowLangSpec(activeApi.path, activeApi.content, activeFlow.path, activeFlow.content, apiSourcesMap, {
        apiSources: apiSourcesMap, fnSources: fnSourcesMap, flowSources: flowSourcesMap, moduleConfig,
      });
      setCompileRes(res);
      setInspectorTab('plan');
    } finally {
      setCompiling(false);
    }
  }

  function handleAttachCapabilityStub(pkgKey: string, stub: CapabilityPackageStub) {
    setModuleConfig((prev) => ({
      ...(prev ?? {}),
      capabilities: { ...(prev?.capabilities ?? {}), [pkgKey]: stub },
    }));
    setStatusError('');
    setStatusMsg(`已挂载第三方契约存根 ${pkgKey}（零源码 · 只读）`);
  }

  const requestCompletions = (fileKind: FlowLangFileKind, source: string) => (prefix: string, line: number, col: number) =>
    completeFlowLang({
      fileKind, apiSources: apiSourcesMap, fnSources: fnSourcesMap, flowSources: flowSourcesMap,
      moduleConfig, flowSource: source, envKeys, prefix, line, col,
    }).then((r) => r.items);

  const moduleDiagnostics = (compileRes?.diagnostics ?? []).filter((d) =>
    !d.span?.file || d.span.file.endsWith(effectiveModuleKind === 'fn' ? '.fn' : '.api'),
  );
  const flowDiagnostics = (compileRes?.diagnostics ?? []).filter((d) => !d.span?.file || d.span.file.endsWith('.flow'));

  return (
    <section
      data-testid="flowlang-editor-pane"
      style={{ display: 'grid', gridTemplateColumns: '220px minmax(0, 1fr) minmax(0, 1fr) 340px', gap: 12, minHeight: '100%' }}
    >
      <FlowLangFileTree
        apis={apiFiles} fns={fnFiles} flows={flowFiles}
        activeModulePath={activeModuleFile?.path} activeFlowPath={activeFlow?.path}
        dirtyPaths={dirtyPaths} onSelectFile={handleSelectTreeFile} onCreateFile={handleCreateFile}
      />

      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 8, minWidth: 0 }}>
        <div className="inline-header" style={{ marginBottom: 0, flexWrap: 'wrap', gap: 6 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
            <strong>{effectiveModuleKind === 'fn' ? '函数库' : '接口契约'}</strong>
            <code className="mono" data-testid="flowlang-active-module-path" style={{ fontSize: 12 }}>
              {activeModuleFile?.path ?? ''}{activeModuleFile && dirtyPaths[activeModuleFile.path] ? ' ●' : ''}
            </code>
            <span className="pill pill-info">{packTitle}</span>
          </div>
          <div className="button-strip">
            <button type="button" className="btn-ghost btn-sm" onClick={() => setShowImportBox((v) => !v)}>
              导入 OpenAPI / HAR / curl → .api
            </button>
            {activeModuleFile && (
              <>
                <button type="button" className="btn-ghost btn-sm" onClick={() => void handleFormatFile(effectiveModuleKind, activeModuleFile)}>
                  格式化
                </button>
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  aria-label={effectiveModuleKind === 'fn' ? '保存 Fn 文件' : '保存 API 文件'}
                  onClick={() => void handleSaveFile(activeModuleFile.path, activeModuleFile.content)}
                >
                  保存 (⌘S){dirtyPaths[activeModuleFile.path] ? ' ●' : ''}
                </button>
              </>
            )}
          </div>
        </div>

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
              setActiveModuleKind('api');
              setActiveApiPath(targetPath);
              setDirtyPaths((prev) => ({ ...prev, [targetPath]: true }));
              setShowImportBox(false);
              setStatusMsg(`已生成 ${targetPath}（含 ${res.endpoint_count} 个端点，请按 ⌘S 保存）`);
            }}
          />
        )}

        {activeModuleFile && (
          <FlowLangCodeEditor
            kind={effectiveModuleKind}
            value={activeModuleFile.content}
            onChange={(next) => updateFileContent(effectiveModuleKind, activeModuleFile.path, next)}
            ariaLabel={effectiveModuleKind === 'fn' ? 'FlowLang 函数库源码' : 'FlowLang API 契约源码'}
            testId={effectiveModuleKind === 'fn' ? 'flowlang-fn-editor' : 'flowlang-api-editor'}
            diagnostics={moduleDiagnostics}
            onSave={() => void handleSaveFile(activeModuleFile.path, activeModuleFile.content)}
            onRequestCompletions={requestCompletions(effectiveModuleKind, activeModuleFile.content)}
          />
        )}
      </div>

      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 8, minWidth: 0 }}>
        <div className="inline-header" style={{ marginBottom: 0, flexWrap: 'wrap', gap: 6 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
            <strong>声明式编排</strong>
            <code className="mono" data-testid="flowlang-active-flow-path" style={{ fontSize: 12 }}>
              {activeFlow?.path ?? ''}{activeFlow && dirtyPaths[activeFlow.path] ? ' ●' : ''}
            </code>
          </div>
          <div className="button-strip">
            <button type="button" className="btn-ghost btn-sm" onClick={() => setCreatingFlowInline((v) => !v)}>+ 新建 .flow</button>
            {activeFlow && (
              <>
                <button type="button" className="btn-ghost btn-sm" aria-label="格式化 Flow" onClick={() => void handleFormatFile('flow', activeFlow)}>
                  格式化
                </button>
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

        {creatingFlowInline && (
          <div className="input-row">
            <input
              type="text"
              aria-label="新建 Flow 文件名"
              placeholder="输入编排路径（如 sub/refund_check）"
              value={newFlowStem}
              onChange={(e) => setNewFlowStem(e.target.value)}
              className="mono"
            />
            <button type="button" className="btn-sm" onClick={handleQuickCreateFlow}>创建</button>
            <button type="button" className="btn-ghost btn-sm" onClick={() => setCreatingFlowInline(false)}>取消</button>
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
            kind="flow"
            value={activeFlow.content}
            onChange={(next) => updateFileContent('flow', activeFlow.path, next)}
            ariaLabel="FlowLang 编排源码"
            testId="flowlang-flow-editor"
            diagnostics={flowDiagnostics}
            onSave={() => void handleSaveFile(activeFlow.path, activeFlow.content)}
            onRequestCompletions={requestCompletions('flow', activeFlow.content)}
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
        activeTab={inspectorTab} onTabChange={setInspectorTab} compileRes={compileRes}
        apiSourcesMap={apiSourcesMap} fnSourcesMap={fnSourcesMap} flowSourcesMap={flowSourcesMap}
        moduleConfig={moduleConfig} flowPath={activeFlow?.path} flowContent={activeFlow?.content} envKeys={envKeys}
        packId={packId} hubSession={hubSession} onAttachCapabilityStub={handleAttachCapabilityStub}
        onFetchContractStub={onFetchContractStub} onPreviewCapability={onPreviewCapability}
      />
    </section>
  );
}
