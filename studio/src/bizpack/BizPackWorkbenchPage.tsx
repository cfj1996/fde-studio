import { useEffect, useMemo, useState } from 'react';
import type { StudioAuthClient } from '../auth/studioAuth';
import { createBizPackStudioClient } from './bizPackStudioClient';
import { computeObjectValidation } from './bizPackStudioDemo';
import { ensureEnvironmentsList } from './client/envStore';
import { executeStudioAiAction } from './client/studioActionExecutor';
import { loadPersistedMcpServers, runStudioAgentTurn, savePersistedMcpServers } from './client/studioAgentClient';
import { saveFlowLangFile } from './flowLangClient';
import type {
  BizObjectDraft, BizOperationDraft, BizPackProjectSummary, BizPackStudioClient,
  BizPackWorkspaceSnapshot, ConflictDecision, CreateProjectLocalEnvInput, DiffProposal,
  ImportDraftBundle, McpServerConfig, ProjectEnvironmentProfile, ReferenceMaterial,
  ScopeItem, StudioAiActionCard, StudioAiChatEntry,
} from './bizPackStudioTypes';
import { BizPackProjectsView } from './components/BizPackProjectsView';
import { ImportSpecModal } from './components/ImportSpecModal';
import { LeftAiChatPane } from './components/LeftAiChatPane';
import { LocalEnvModal } from './components/LocalEnvModal';
import { PublishAndRescanModal } from './components/PublishAndRescanModal';
import { RightWorkbenchPane, type RightWorkbenchTab } from './components/RightWorkbenchPane';
import { IconArrowLeft, IconBook, IconMoon, IconPanelLeft, IconServer, IconSun, IconUser } from './components/StudioIcons';
import './bizPackWorkbench.css';

const THEME_STORAGE_KEY = 'fde_studio_theme';

export interface BizPackWorkbenchPageProps {
  client?: BizPackStudioClient;
  authClient?: StudioAuthClient | null;
  isHubAuthenticated?: boolean;
  authLabel?: string;
  onOpenAuth?: () => void;
  onOpenKnowledge?: () => void;
}

function readInitialTheme(): 'light' | 'dark' {
  try { return window.localStorage.getItem(THEME_STORAGE_KEY) === 'dark' ? 'dark' : 'light'; } catch { return 'light'; }
}

function applyProposalPatch(ws: BizPackWorkspaceSnapshot, proposalId: string) {
  const proposal = ws.proposals.find((p) => p.id === proposalId);
  if (!proposal || proposal.status !== 'pending') return { nextWs: ws };
  let { objects, operations } = ws;
  let updatedObject: BizObjectDraft | undefined;
  let updatedOperation: BizOperationDraft | undefined;
  if (proposal.rulePatch) {
    const { operationId, rule } = proposal.rulePatch;
    operations = operations.map((op) => {
      if (op.id === operationId && !op.rules.some((r) => r.id === rule.id)) {
        updatedOperation = { ...op, rules: [...op.rules, rule] };
        return updatedOperation;
      }
      return op;
    });
  }
  if (proposal.fieldPatch) {
    const { objectId, field } = proposal.fieldPatch;
    objects = objects.map((obj) => {
      if (obj.id === objectId && !obj.fields.some((f) => f.name === field.name)) {
        updatedObject = { ...obj, fields: [...obj.fields, field] };
        return updatedObject;
      }
      return obj;
    });
  }
  objects = objects.map((o) => ({ ...o, validation: computeObjectValidation(o, operations, ws.conflicts) }));
  return {
    nextWs: { ...ws, objects, operations, proposals: ws.proposals.map((p) => (p.id === proposalId ? { ...p, status: 'accepted' as const } : p)) },
    updatedObject,
    updatedOperation,
  };
}

interface WorkbenchTopBarProps {
  ws: BizPackWorkspaceSnapshot; envCount: number; unresolvedConflicts: number;
  authLabel?: string; aiCollapsed: boolean; theme: 'light' | 'dark';
  onToggleAi: () => void; onToggleTheme: () => void; onBackHome: () => void;
  onOpenLocalEnv: () => void; onOpenPublish: () => void; onOpenKnowledge?: () => void; onOpenAuth?: () => void;
}

function WorkbenchTopBar({
  ws, envCount, unresolvedConflicts, authLabel, aiCollapsed, theme,
  onToggleAi, onToggleTheme, onBackHome, onOpenLocalEnv, onOpenPublish, onOpenKnowledge, onOpenAuth,
}: WorkbenchTopBarProps) {
  const themeLabel = theme === 'dark' ? '切换浅色主题' : '切换深色主题';
  const aiLabel = aiCollapsed ? '展开 AI 助手' : '收起 AI 助手';
  return (
    <header className="bp-topbar">
      <div className="bp-topbar-left">
        <button type="button" className="btn-ghost btn-sm" aria-label="← 项目列表" onClick={onBackHome}>
          <IconArrowLeft size={14} /><span>项目列表</span>
        </button>
        <span className="bp-brand-divider" aria-hidden="true" />
        <span className="bp-topbar-title">{ws.manifest.title}</span>
        <span className="bp-version-tag">v{ws.manifest.version}</span>
      </div>
      <div className="bp-topbar-right">
        <button type="button" className={`bp-icon-btn ${aiCollapsed ? '' : 'active'}`} onClick={onToggleAi} aria-label={aiLabel} title={aiLabel}>
          <IconPanelLeft size={15} />
        </button>
        <button type="button" className="bp-env-status-btn" onClick={onOpenLocalEnv}>
          <span className={`bp-status-dot ${ws.localEnv.hasToken ? 'ok' : 'neutral'}`} aria-hidden="true" />
          <IconServer size={13} />
          <span>本地环境{ws.localEnv.hasToken ? '（钥匙串已托管）' : ''} · {envCount} 环境</span>
        </button>
        {onOpenKnowledge && (
          <button type="button" className="btn-ghost btn-sm" onClick={onOpenKnowledge}><IconBook size={14} /><span>公司知识库</span></button>
        )}
        {onOpenAuth && (
          <button type="button" className="btn-ghost btn-sm" onClick={onOpenAuth}><IconUser size={14} /><span>{authLabel || '登录 Hub'}</span></button>
        )}
        <button type="button" className="bp-theme-toggle bp-icon-btn" onClick={onToggleTheme} aria-label={themeLabel} title={themeLabel}>
          {theme === 'dark' ? <IconSun size={15} /> : <IconMoon size={15} />}
        </button>
        <button type="button" className="btn-sm" onClick={onOpenPublish}>
          校验与发布 {unresolvedConflicts > 0 ? `· ${unresolvedConflicts} 冲突` : '✓'}
        </button>
      </div>
    </header>
  );
}

export function BizPackWorkbenchPage({
  client: injectedClient, authClient, isHubAuthenticated = false, authLabel, onOpenAuth, onOpenKnowledge,
}: BizPackWorkbenchPageProps) {
  const client = useMemo(() => injectedClient ?? createBizPackStudioClient(), [injectedClient]);
  const [projects, setProjects] = useState<BizPackProjectSummary[]>([]);
  const [ws, setWs] = useState<BizPackWorkspaceSnapshot | null>(null);
  const [openError, setOpenError] = useState<string | null>(null);
  const [rightTab, setRightTab] = useState<RightWorkbenchTab>('blueprint');
  const [dirOpen, setDirOpen] = useState(false);
  const [aiCollapsed, setAiCollapsed] = useState(false);
  const [theme, setTheme] = useState<'light' | 'dark'>(readInitialTheme);
  const [selectedObjectId, setSelectedObjectId] = useState<string | null>(null);
  const [mcpServers, setMcpServers] = useState<McpServerConfig[]>([]);
  const [chatEntries, setChatEntries] = useState<StudioAiChatEntry[]>([]);
  const [thinkingLevel, setThinkingLevel] = useState<'low' | 'medium' | 'high'>('medium');
  const [aiBusy, setAiBusy] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [localEnvOpen, setLocalEnvOpen] = useState(false);
  const [publishOpen, setPublishOpen] = useState(false);
  const [flowLangReloadToken, setFlowLangReloadToken] = useState(0);

  const refreshProjects = async () => setProjects(await client.listProjects());
  useEffect(() => { void refreshProjects(); }, [client]);
  useEffect(() => { document.documentElement.dataset.theme = theme; }, [theme]);

  function handleToggleTheme() {
    setTheme((prev) => {
      const next = prev === 'dark' ? 'light' : 'dark';
      try { window.localStorage.setItem(THEME_STORAGE_KEY, next); } catch { /* noop */ }
      return next;
    });
  }

  async function openProject(packDir: string) {
    setOpenError(null);
    try {
      const loaded = await client.loadWorkspace(packDir);
      setWs(loaded);
      setMcpServers(loadPersistedMcpServers(packDir));
      setChatEntries([]);
      setRightTab('blueprint');
      setSelectedObjectId(loaded.objects[0]?.id ?? null);
      setDirOpen(loaded.objects.length > 0 && loaded.scopes.length > 0);
    } catch (err) {
      setOpenError(err instanceof Error ? err.message : String(err));
    }
  }

  async function createProject(name: string, packDir: string, localEnv: CreateProjectLocalEnvInput) {
    const created = await client.createProject(name, packDir, localEnv);
    await refreshProjects();
    await openProject(created.packDir);
  }

  async function deleteProject(packDir: string) {
    await client.deleteProject(packDir);
    if (ws?.packDir === packDir) setWs(null);
    await refreshProjects();
  }

  async function rescanProject(packDir: string) {
    await client.rescanEvidence(packDir);
    await refreshProjects();
  }

  async function handleSaveScopes(scopes: ScopeItem[]) {
    if (!ws) return;
    const saved = await client.saveScope(ws.packDir, scopes);
    setWs((prev) => (prev ? { ...prev, scopes: saved } : prev));
    await refreshProjects();
  }

  async function handleSaveObject(obj: BizObjectDraft) {
    if (!ws) return;
    const saved = await client.saveObject(ws.packDir, obj);
    setWs((prev) => (prev ? {
      ...prev,
      objects: prev.objects.some((o) => o.id === saved.id) ? prev.objects.map((o) => (o.id === saved.id ? saved : o)) : [...prev.objects, saved],
    } : prev));
  }

  async function handleSaveOperation(op: BizOperationDraft) {
    if (!ws) return;
    const saved = await client.saveOperation(ws.packDir, op);
    setWs((prev) => {
      if (!prev) return prev;
      const operations = prev.operations.some((o) => o.id === saved.id) ? prev.operations.map((o) => (o.id === saved.id ? saved : o)) : [...prev.operations, saved];
      return { ...prev, operations, objects: prev.objects.map((o) => ({ ...o, validation: computeObjectValidation(o, operations, prev.conflicts) })) };
    });
  }

  async function handleResolveConflict(conflictId: string, decision: ConflictDecision, note: string) {
    if (!ws) return;
    const resolved = await client.resolveConflict(ws.packDir, conflictId, decision, 'dev@studio', note);
    setWs((prev) => {
      if (!prev) return prev;
      const conflicts = prev.conflicts.map((c) => (c.id === resolved.id ? resolved : c));
      return { ...prev, conflicts, objects: prev.objects.map((o) => ({ ...o, validation: computeObjectValidation(o, prev.operations, conflicts) })) };
    });
    await refreshProjects();
  }

  async function handleAcceptProposal(proposalId: string) {
    if (!ws) return;
    const { nextWs, updatedObject, updatedOperation } = applyProposalPatch(ws, proposalId);
    setWs(nextWs);
    if (updatedObject) await client.saveObject(ws.packDir, updatedObject);
    if (updatedOperation) await client.saveOperation(ws.packDir, updatedOperation);
  }

  function handleAddMaterial(kind: ReferenceMaterial['kind'], label: string, locator: string) {
    setWs((prev) => (prev ? { ...prev, materials: [...prev.materials, { id: `mat_${Date.now().toString(36)}`, kind, label, locator, attached: true }] } : prev));
  }

  function handleSaveMcpServers(next: McpServerConfig[]) {
    if (!ws) return;
    setMcpServers(next);
    savePersistedMcpServers(ws.packDir, next);
  }

  async function handleSaveEnvironments(next: ProjectEnvironmentProfile[]) {
    if (!ws) return;
    const saved = await client.saveEnvironments(ws.packDir, next, ws.activeEnvId);
    const local = saved.find((e) => e.kind === 'local');
    setWs((prev) => (prev ? {
      ...prev,
      environments: saved,
      localEnv: local ? { ...prev.localEnv, baseUrl: local.baseUrl, contextDefaults: local.contextDefaults, hasToken: local.hasToken } : prev.localEnv,
    } : prev));
  }

  async function handleRequestProposal(prompt: string, mentions: string[]) {
    if (!ws) return;
    setAiBusy(true);
    setChatEntries((prev) => [...prev, { id: `u_${Date.now().toString(36)}`, role: 'user', content: prompt, createdAt: new Date().toISOString() }]);
    try {
      const turn = await runStudioAgentTurn({ prompt, mentions, thinkingLevel, workspace: ws, environments, mcpServers, authClient, isHubAuthenticated });
      const replyText = turn.gatewayWarning ? `${turn.reply}\n（${turn.gatewayWarning}）` : turn.reply;
      setChatEntries((prev) => [...prev, { id: `a_${Date.now().toString(36)}`, role: 'assistant', content: replyText, mode: turn.mode, actions: turn.actions, createdAt: new Date().toISOString() }]);
      if (turn.actions.length === 0) {
        const activeObj = ws.objects.find((o) => o.id === selectedObjectId) ?? ws.objects[0];
        const next: DiffProposal = {
          id: `prop_${Date.now().toString(36)}`, targetKind: 'rule', targetId: activeObj?.id ?? 'mall.product',
          title: `AI 建议：${prompt.slice(0, 28)}`, summary: `引用资料 ${mentions.join(' ') || '无'}，等待人工审阅（采纳后自动落盘）`,
          beforeSnippet: `object: ${activeObj?.id ?? 'mall.product'}`, afterSnippet: `+ 建议变更：${prompt}`, mentions, status: 'pending',
        };
        setWs((prev) => (prev ? { ...prev, proposals: [next, ...prev.proposals] } : prev));
      }
    } finally {
      setAiBusy(false);
    }
  }

  async function handleSaveUISection(section: NonNullable<BizPackWorkspaceSnapshot['uiSections']>[number]) {
    if (!ws || !client.saveUISection) return;
    const saved = await client.saveUISection(ws.packDir, section);
    setWs((prev) => (prev ? { ...prev, uiSections: (prev.uiSections ?? []).some((s) => s.id === saved.id) ? (prev.uiSections ?? []).map((s) => (s.id === saved.id ? saved : s)) : [...(prev.uiSections ?? []), saved] } : prev));
  }

  async function handleSaveUIView(view: NonNullable<BizPackWorkspaceSnapshot['uiViews']>[number]) {
    if (!ws || !client.saveUIView) return;
    const saved = await client.saveUIView(ws.packDir, view);
    setWs((prev) => (prev ? { ...prev, uiViews: (prev.uiViews ?? []).some((v) => v.id === saved.id) ? (prev.uiViews ?? []).map((v) => (v.id === saved.id ? saved : v)) : [...(prev.uiViews ?? []), saved] } : prev));
  }

  async function handleExecuteAction(entryId: string, action: StudioAiActionCard) {
    if (!ws) return;
    const msg = await executeStudioAiAction(action, {
      ws, environments, mcpServers,
      onSaveEnvironments: handleSaveEnvironments,
      onSaveLocalEnv: async (baseUrl, ctx) => { const next = await client.setLocalEnv(ws.packDir, baseUrl, ctx); setWs((p) => (p ? { ...p, localEnv: next } : p)); },
      onAddMaterial: handleAddMaterial, onSaveMcpServers: handleSaveMcpServers, onSaveScopes: handleSaveScopes,
      onSaveObject: handleSaveObject, onSaveOperation: handleSaveOperation, onSaveUISection: handleSaveUISection, onSaveUIView: handleSaveUIView,
      onSaveFlowLangFile: async (path, content) => { await saveFlowLangFile(ws.packDir, path, content); setFlowLangReloadToken((n) => n + 1); },
      onOpenImportModal: () => setImportOpen(true), onValidatePack: () => client.validatePack(ws.packDir),
    });
    setChatEntries((prev) => prev.map((e) => (e.id === entryId ? { ...e, actions: e.actions?.map((a) => (a.id === action.id ? { ...a, status: 'applied', resultMessage: msg } : a)) } : e)));
  }

  function handleRejectAction(entryId: string, actionId: string) {
    setChatEntries((prev) => prev.map((e) => (e.id === entryId ? { ...e, actions: e.actions?.map((a) => (a.id === actionId ? { ...a, status: 'rejected' } : a)) } : e)));
  }

  async function handleCommitImport(bundle: ImportDraftBundle) {
    if (!ws) return;
    for (const op of bundle.operations) await client.saveOperation(ws.packDir, op);
    setWs((prev) => {
      if (!prev) return prev;
      const operations = [...prev.operations, ...bundle.operations.filter((o) => !prev.operations.some((e) => e.id === o.id))];
      const requests = [...prev.requests, ...bundle.requests.filter((r) => !prev.requests.some((e) => e.id === r.id))];
      return { ...prev, requests, operations, objects: prev.objects.map((o) => ({ ...o, validation: computeObjectValidation(o, operations, prev.conflicts) })) };
    });
  }

  const environments = ws ? ensureEnvironmentsList(ws.environments, ws.localEnv) : [];
  const envKeys = useMemo(() => {
    const set = new Set<string>(Object.keys(ws?.localEnv.contextDefaults ?? {}));
    for (const env of environments) for (const k of Object.keys(env.contextDefaults ?? {})) set.add(k);
    return [...set];
  }, [ws?.localEnv.contextDefaults, environments]);
  const unresolvedConflicts = ws ? ws.conflicts.filter((c) => c.status === 'open').length : 0;

  if (!ws) {
    return (
      <div className="bp-shell-scroll" data-testid="bizpack-workbench-page">
        <BizPackProjectsView
          projects={projects} openError={openError} authLabel={authLabel} theme={theme}
          onToggleTheme={handleToggleTheme} onOpenKnowledge={onOpenKnowledge} onOpenAuth={onOpenAuth}
          onOpenProject={(dir) => void openProject(dir)} onCreateProject={createProject}
          onDeleteProject={deleteProject} onRescanProject={rescanProject}
        />
      </div>
    );
  }

  return (
    <div className="bp-shell" data-testid="bizpack-workbench-page">
      <WorkbenchTopBar
        ws={ws} envCount={environments.length} unresolvedConflicts={unresolvedConflicts}
        authLabel={authLabel} aiCollapsed={aiCollapsed} theme={theme}
        onToggleAi={() => setAiCollapsed((v) => !v)} onToggleTheme={handleToggleTheme}
        onBackHome={() => { setWs(null); void refreshProjects(); }}
        onOpenLocalEnv={() => setLocalEnvOpen(true)} onOpenPublish={() => setPublishOpen(true)}
        onOpenKnowledge={onOpenKnowledge} onOpenAuth={onOpenAuth}
      />
      <main className="bp-main">
        {openError && <div className="inline-error" role="alert" style={{ margin: '12px 20px 0' }}>打开工作台失败：{openError}</div>}
        <div className={`bp-workspace-split${aiCollapsed ? ' ai-collapsed' : ''}`} data-testid="studio-left-right-layout">
          {!aiCollapsed && (
            <LeftAiChatPane
              packTitle={ws.manifest.title} isEmptyWorkspace={ws.objects.length === 0}
              isHubAuthenticated={isHubAuthenticated} thinkingLevel={thinkingLevel} busy={aiBusy}
              materials={ws.materials} mcpServers={mcpServers} chatEntries={chatEntries}
              proposals={ws.proposals} unresolvedConflicts={unresolvedConflicts} envKeys={envKeys}
              onThinkingLevelChange={setThinkingLevel} onOpenAuth={onOpenAuth}
              onToggleMaterial={(id) => setWs((prev) => (prev ? { ...prev, materials: prev.materials.map((m) => (m.id === id ? { ...m, attached: !m.attached } : m)) } : prev))}
              onAddMaterial={handleAddMaterial} onRequestProposal={(p, m) => void handleRequestProposal(p, m)}
              onExecuteAction={(eid, act) => void handleExecuteAction(eid, act)} onRejectAction={handleRejectAction}
              onAcceptProposal={(id) => void handleAcceptProposal(id)}
              onRejectProposal={(id) => setWs((prev) => (prev ? { ...prev, proposals: prev.proposals.map((p) => (p.id === id ? { ...p, status: 'rejected' } : p)) } : prev))}
              onOpenImportModal={() => setImportOpen(true)} onJumpToConflicts={() => setRightTab('conflicts')}
            />
          )}
          <RightWorkbenchPane
            ws={ws} client={client} activeTab={rightTab} selectedObjectId={selectedObjectId}
            dirOpen={dirOpen} envKeys={envKeys} flowLangReloadToken={flowLangReloadToken} hubSession={authClient?.getSession?.() ?? null}
            onTabChange={setRightTab} onToggleDir={() => setDirOpen((v) => !v)} onSelectObject={setSelectedObjectId}
            onSaveScopes={(next) => void handleSaveScopes(next)} onSaveObject={(obj) => void handleSaveObject(obj)}
            onSaveOperation={(op) => void handleSaveOperation(op)} onSaveUISection={(sec) => void handleSaveUISection(sec)}
            onSaveUIView={(v) => void handleSaveUIView(v)} onResolveConflict={(cid, dec, note) => void handleResolveConflict(cid, dec, note)}
            onCreateObject={(title, scopeRef) => {
              const slug = `obj.${Date.now().toString(36)}`;
              void handleSaveObject({ id: slug, scopeRef, title, identityKey: 'id', identityDisplay: 'name', summaryFields: ['id', 'name'], mappingId: `${slug}_wire`, fields: [{ name: 'id', title: 'ID', type: 'string', required: true }], relations: [], evidence: [], validation: { structureOk: true, evidenceOk: false, testedOk: false, issues: ['缺少源码/文档证据引用'] } }).then(() => setSelectedObjectId(slug));
            }}
            onOpenImportModal={() => setImportOpen(true)} onOpenLocalEnv={() => setLocalEnvOpen(true)}
          />
        </div>
      </main>
      <ImportSpecModal open={importOpen} defaultObjectId={selectedObjectId ?? ws.objects[0]?.id ?? 'mall.product'} onClose={() => setImportOpen(false)} onImportOpenApi={(c) => client.importOpenApi(c)} onImportHarOrCurl={(c) => client.importHarOrCurl(c)} onCommitBundle={(b) => void handleCommitImport(b)} />
      <LocalEnvModal
        open={localEnvOpen} localEnv={ws.localEnv} environments={environments} onClose={() => setLocalEnvOpen(false)}
        onSave={async (baseUrl, ctx, tok) => { const next = await client.setLocalEnv(ws.packDir, baseUrl, ctx, tok); setWs((p) => (p ? { ...p, localEnv: next } : p)); }}
        onSaveEnvironments={handleSaveEnvironments}
      />
      <PublishAndRescanModal
        open={publishOpen} packDir={ws.packDir} unresolvedConflicts={unresolvedConflicts} environments={environments}
        hubSession={authClient?.getSession?.() ?? null} onClose={() => setPublishOpen(false)}
        onJumpToConflicts={() => setRightTab('conflicts')} onOpenEnvManager={() => setLocalEnvOpen(true)}
        onValidate={() => client.validatePack(ws.packDir)} onRescan={(root) => client.rescanEvidence(ws.packDir, root)}
        onRunTests={(online) => client.runTests(ws.packDir, online)} onRunOAuth={(d, b, c) => client.runOAuthConformance(d, b, c)}
        onBuildPack={() => client.buildPack(ws.packDir)} onUploadToHub={(h, t, a, env, opts) => client.uploadToHub(h, t, a, env, opts)}
        onListReleaseRequests={client.listReleaseRequests ? (h, t, pid, eid) => client.listReleaseRequests!(h, t, pid, eid) : undefined}
      />
    </div>
  );
}
