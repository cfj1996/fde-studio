import { useEffect, useMemo, useState } from 'react';
import { createBizPackStudioClient } from './bizPackStudioClient';
import { computeObjectValidation } from './bizPackStudioDemo';
import type {
  BizObjectDraft, BizOperationDraft, BizPackProjectSummary, BizPackStudioClient,
  BizPackWorkspaceSnapshot, ConflictDecision, DiffProposal, ImportDraftBundle,
  ReferenceMaterial, ScopeItem,
} from './bizPackStudioTypes';
import { BizPackProjectsView } from './components/BizPackProjectsView';
import { DevAssistantAndEvidencePane } from './components/DevAssistantAndEvidencePane';
import { FlowLangEditorPane } from './components/FlowLangEditorPane';
import { ImportSpecModal } from './components/ImportSpecModal';
import { LocalEnvModal } from './components/LocalEnvModal';
import { ObjectWorkbenchPane } from './components/ObjectWorkbenchPane';
import { OpsSimulatorDrawer } from './components/OpsSimulatorDrawer';
import { PublishAndRescanModal } from './components/PublishAndRescanModal';
import { ScopeAndObjectsSidebar } from './components/ScopeAndObjectsSidebar';
import './bizPackWorkbench.css';

export interface BizPackWorkbenchPageProps {
  client?: BizPackStudioClient;
  authLabel?: string;
  onOpenAuth?: () => void;
  onOpenKnowledge?: () => void;
}

function applyAcceptedProposal(ws: BizPackWorkspaceSnapshot, proposalId: string): BizPackWorkspaceSnapshot {
  const proposal = ws.proposals.find((p) => p.id === proposalId);
  if (!proposal || proposal.status !== 'pending') return ws;
  let { objects, operations } = ws;
  if (proposal.rulePatch) {
    const { operationId, rule } = proposal.rulePatch;
    operations = operations.map((op) => (op.id === operationId && !op.rules.some((r) => r.id === rule.id) ? { ...op, rules: [...op.rules, rule] } : op));
  }
  if (proposal.fieldPatch) {
    const { objectId, field } = proposal.fieldPatch;
    objects = objects.map((obj) => (obj.id === objectId && !obj.fields.some((f) => f.name === field.name) ? { ...obj, fields: [...obj.fields, field] } : obj));
  }
  objects = objects.map((o) => ({ ...o, validation: computeObjectValidation(o, operations, ws.conflicts) }));
  return { ...ws, objects, operations, proposals: ws.proposals.map((p) => (p.id === proposalId ? { ...p, status: 'accepted' } : p)) };
}

function createWorkspaceHandlers(
  ws: BizPackWorkspaceSnapshot,
  client: BizPackStudioClient,
  onUpdateWorkspace: (fn: (prev: BizPackWorkspaceSnapshot) => BizPackWorkspaceSnapshot) => void,
  onRefreshProjects: () => Promise<void>,
) {
  return {
    saveScopes: async (scopes: ScopeItem[]) => {
      const saved = await client.saveScope(ws.packDir, scopes);
      onUpdateWorkspace((prev) => ({ ...prev, scopes: saved }));
      await onRefreshProjects();
    },
    saveObject: async (obj: BizObjectDraft) => {
      const saved = await client.saveObject(ws.packDir, obj);
      onUpdateWorkspace((prev) => ({
        ...prev,
        objects: prev.objects.some((o) => o.id === saved.id) ? prev.objects.map((o) => (o.id === saved.id ? saved : o)) : [...prev.objects, saved],
      }));
    },
    saveOperation: async (op: BizOperationDraft) => {
      const saved = await client.saveOperation(ws.packDir, op);
      onUpdateWorkspace((prev) => {
        const operations = prev.operations.some((o) => o.id === saved.id) ? prev.operations.map((o) => (o.id === saved.id ? saved : o)) : [...prev.operations, saved];
        return { ...prev, operations, objects: prev.objects.map((o) => ({ ...o, validation: computeObjectValidation(o, operations, prev.conflicts) })) };
      });
    },
    resolveConflict: async (conflictId: string, decision: ConflictDecision, note: string) => {
      const resolved = await client.resolveConflict(ws.packDir, conflictId, decision, 'dev@studio', note);
      onUpdateWorkspace((prev) => {
        const conflicts = prev.conflicts.map((c) => (c.id === resolved.id ? resolved : c));
        return { ...prev, conflicts, objects: prev.objects.map((o) => ({ ...o, validation: computeObjectValidation(o, prev.operations, conflicts) })) };
      });
      await onRefreshProjects();
    },
  };
}

interface WorkbenchTopBarProps {
  ws: BizPackWorkspaceSnapshot | null;
  wsMode: 'objects' | 'flowlang';
  unresolvedConflicts: number;
  authLabel?: string;
  onWsModeChange: (mode: 'objects' | 'flowlang') => void;
  onBackHome: () => void;
  onOpenLocalEnv: () => void;
  onOpenPublish: () => void;
  onOpenKnowledge?: () => void;
  onOpenAuth?: () => void;
}

function WorkbenchTopBar({
  ws, wsMode, unresolvedConflicts, authLabel,
  onWsModeChange, onBackHome, onOpenLocalEnv, onOpenPublish, onOpenKnowledge, onOpenAuth,
}: WorkbenchTopBarProps) {
  return (
    <header className="bp-topbar">
      <div className="button-strip">
        <img src={`${import.meta.env.BASE_URL}icon.svg`} alt="FDE Studio" width={28} height={28} style={{ borderRadius: 6 }} />
        <strong>FDE Studio</strong>
        {ws && (
          <>
            <span className="pill pill-info">{ws.manifest.title} (v{ws.manifest.version})</span>
            <button type="button" className={wsMode === 'objects' ? 'btn-sm' : 'btn-secondary btn-sm'} onClick={() => onWsModeChange('objects')}>
              对象与操作
            </button>
            <button type="button" className={wsMode === 'flowlang' ? 'btn-sm' : 'btn-secondary btn-sm'} onClick={() => onWsModeChange('flowlang')}>
              FlowLang 编排
            </button>
            <button type="button" className="btn-secondary btn-sm" onClick={onBackHome}>项目列表</button>
          </>
        )}
      </div>
      <div className="button-strip">
        {ws && (
          <>
            <button type="button" className="btn-secondary btn-sm" onClick={onOpenLocalEnv}>本地环境{ws.localEnv.hasToken ? '（钥匙串已托管）' : ''}</button>
            <button type="button" className="btn-sm" onClick={onOpenPublish}>校验与发布 {unresolvedConflicts > 0 ? `(阻断 ${unresolvedConflicts})` : '✓'}</button>
          </>
        )}
        {onOpenKnowledge && <button type="button" className="btn-secondary btn-sm" onClick={onOpenKnowledge}>公司知识库</button>}
        {onOpenAuth && <button type="button" className="btn-secondary btn-sm" onClick={onOpenAuth}>{authLabel || '登录 Hub'}</button>}
      </div>
    </header>
  );
}

interface WorkspaceBodyProps {
  ws: BizPackWorkspaceSnapshot;
  client: BizPackStudioClient;
  selectedObjectId: string | null;
  rightTab: 'assistant' | 'evidence';
  onSelectObject: (id: string) => void;
  onRightTabChange: (tab: 'assistant' | 'evidence') => void;
  onUpdateWorkspace: (updater: (prev: BizPackWorkspaceSnapshot) => BizPackWorkspaceSnapshot) => void;
  onRefreshProjects: () => Promise<void>;
  onOpenImport: () => void;
}

function WorkspaceThreePane({
  ws, client, selectedObjectId, rightTab,
  onSelectObject, onRightTabChange, onUpdateWorkspace, onRefreshProjects, onOpenImport,
}: WorkspaceBodyProps) {
  const activeObject = ws.objects.find((o) => o.id === selectedObjectId) ?? ws.objects[0] ?? null;
  const h = createWorkspaceHandlers(ws, client, onUpdateWorkspace, onRefreshProjects);

  function handleRequestProposal(prompt: string, mentions: string[]) {
    const next: DiffProposal = {
      id: `prop_${Date.now().toString(36)}`, targetKind: 'rule', targetId: activeObject?.id ?? 'mall.product',
      title: `AI 建议：${prompt.slice(0, 28)}`, summary: `引用资料 ${mentions.join(' ') || '无'}，等待人工审阅（绝不静默写入）`,
      beforeSnippet: `object: ${activeObject?.id ?? 'mall.product'}`, afterSnippet: `+ 建议变更：${prompt}`, mentions, status: 'pending',
    };
    onUpdateWorkspace((prev) => ({ ...prev, proposals: [next, ...prev.proposals] }));
  }

  return (
    <div className="bp-three-pane">
      <ScopeAndObjectsSidebar
        scopes={ws.scopes} objects={ws.objects} operations={ws.operations} selectedObjectId={activeObject?.id ?? null}
        onSelectObject={onSelectObject} onSaveScopes={(next) => void h.saveScopes(next)}
        onImportRoutes={(content, format) => client.importRoutes(content, format)}
        onCreateObject={(title, scopeRef) => {
          const slug = `obj.${Date.now().toString(36)}`;
          void h.saveObject({ id: slug, scopeRef, title, identityKey: 'id', identityDisplay: 'name', summaryFields: ['id', 'name'], mappingId: `${slug}_wire`, fields: [{ name: 'id', title: 'ID', type: 'string', required: true }], relations: [], evidence: [], validation: { structureOk: true, evidenceOk: false, testedOk: false, issues: ['缺少源码/文档证据引用'] } }).then(() => onSelectObject(slug));
        }}
      />
      <ObjectWorkbenchPane object={activeObject} operations={ws.operations} onSaveObject={(obj) => void h.saveObject(obj)} onSaveOperation={(op) => void h.saveOperation(op)} onOpenImportModal={onOpenImport} onRequestAiProposal={() => onRightTabChange('assistant')} />
      <DevAssistantAndEvidencePane
        activeTab={rightTab} onTabChange={onRightTabChange} materials={ws.materials} proposals={ws.proposals} conflicts={ws.conflicts} evidence={ws.evidence}
        onToggleMaterial={(id) => onUpdateWorkspace((prev) => ({ ...prev, materials: prev.materials.map((m) => (m.id === id ? { ...m, attached: !m.attached } : m)) }))}
        onAddMaterial={(kind: ReferenceMaterial['kind'], label: string, locator: string) => onUpdateWorkspace((prev) => ({ ...prev, materials: [...prev.materials, { id: `mat_${Date.now().toString(36)}`, kind, label, locator, attached: true }] }))}
        onRequestProposal={handleRequestProposal}
        onAcceptProposal={(id) => onUpdateWorkspace((prev) => applyAcceptedProposal(prev, id))}
        onRejectProposal={(id) => onUpdateWorkspace((prev) => ({ ...prev, proposals: prev.proposals.map((p) => (p.id === id ? { ...p, status: 'rejected' } : p)) }))}
        onResolveConflict={(cid, dec, note) => void h.resolveConflict(cid, dec, note)}
      />
    </div>
  );
}

interface WorkspaceOverlaysProps {
  ws: BizPackWorkspaceSnapshot;
  client: BizPackStudioClient;
  selectedObjectId: string | null;
  unresolvedConflicts: number;
  simOpen: boolean; simFull: boolean; importOpen: boolean; localEnvOpen: boolean; publishOpen: boolean;
  onToggleSim: () => void; onToggleFull: () => void; onCloseImport: () => void;
  onOpenLocalEnv: () => void; onCloseLocalEnv: () => void; onClosePublish: () => void;
  onJumpToConflicts: () => void;
  onCommitImport: (bundle: ImportDraftBundle) => Promise<void>;
  onLocalEnvSaved: (next: BizPackWorkspaceSnapshot['localEnv']) => void;
}

function WorkspaceOverlays(p: WorkspaceOverlaysProps) {
  return (
    <>
      <OpsSimulatorDrawer packDir={p.ws.packDir} localEnv={p.ws.localEnv} open={p.simOpen} fullscreen={p.simFull} onToggleOpen={p.onToggleSim} onToggleFullscreen={p.onToggleFull} onOpenLocalEnv={p.onOpenLocalEnv} onSimulateTurn={(req) => p.client.simulateTurn(req)} />
      <ImportSpecModal open={p.importOpen} defaultObjectId={p.selectedObjectId ?? p.ws.objects[0]?.id ?? 'mall.product'} onClose={p.onCloseImport} onImportOpenApi={(c) => p.client.importOpenApi(c)} onImportHarOrCurl={(c) => p.client.importHarOrCurl(c)} onCommitBundle={(b) => void p.onCommitImport(b)} />
      <LocalEnvModal open={p.localEnvOpen} localEnv={p.ws.localEnv} onClose={p.onCloseLocalEnv} onSave={async (baseUrl, ctx, tok) => p.onLocalEnvSaved(await p.client.setLocalEnv(p.ws.packDir, baseUrl, ctx, tok))} />
      <PublishAndRescanModal open={p.publishOpen} packDir={p.ws.packDir} unresolvedConflicts={p.unresolvedConflicts} onClose={p.onClosePublish} onJumpToConflicts={p.onJumpToConflicts} onValidate={() => p.client.validatePack(p.ws.packDir)} onRescan={(root) => p.client.rescanEvidence(p.ws.packDir, root)} onRunTests={(online) => p.client.runTests(p.ws.packDir, online)} onRunOAuth={(d, b, c) => p.client.runOAuthConformance(d, b, c)} onBuildPack={() => p.client.buildPack(p.ws.packDir)} onUploadToHub={(h, t, a) => p.client.uploadToHub(h, t, a)} />
    </>
  );
}

export function BizPackWorkbenchPage({
  client: injectedClient,
  authLabel,
  onOpenAuth,
  onOpenKnowledge,
}: BizPackWorkbenchPageProps) {
  const client = useMemo(() => injectedClient ?? createBizPackStudioClient(), [injectedClient]);
  const [projects, setProjects] = useState<BizPackProjectSummary[]>([]);
  const [ws, setWs] = useState<BizPackWorkspaceSnapshot | null>(null);
  const [wsMode, setWsMode] = useState<'objects' | 'flowlang'>('objects');
  const [selectedObjectId, setSelectedObjectId] = useState<string | null>(null);
  const [rightTab, setRightTab] = useState<'assistant' | 'evidence'>('assistant');
  const [simOpen, setSimOpen] = useState(false);
  const [simFull, setSimFull] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [localEnvOpen, setLocalEnvOpen] = useState(false);
  const [publishOpen, setPublishOpen] = useState(false);

  const refreshProjects = async () => setProjects(await client.listProjects());
  useEffect(() => { void refreshProjects(); }, [client]);

  async function openProject(packDir: string) {
    const loaded = await client.loadWorkspace(packDir);
    setWs(loaded);
    setWsMode('objects');
    setSelectedObjectId(loaded.objects[0]?.id ?? null);
  }

  async function createProject(name: string, packDir: string) {
    const created = await client.createProject(name, packDir);
    await refreshProjects();
    await openProject(created.packDir);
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

  const unresolvedConflicts = ws ? ws.conflicts.filter((c) => c.status === 'open').length : 0;

  return (
    <div className="bp-shell" data-testid="bizpack-workbench-page">
      <WorkbenchTopBar
        ws={ws} wsMode={wsMode} unresolvedConflicts={unresolvedConflicts} authLabel={authLabel}
        onWsModeChange={setWsMode}
        onBackHome={() => { setWs(null); void refreshProjects(); }}
        onOpenLocalEnv={() => setLocalEnvOpen(true)}
        onOpenPublish={() => setPublishOpen(true)}
        onOpenKnowledge={onOpenKnowledge}
        onOpenAuth={onOpenAuth}
      />
      <main className="bp-main">
        {!ws ? (
          <BizPackProjectsView projects={projects} onOpenProject={(dir) => void openProject(dir)} onCreateProject={createProject} />
        ) : wsMode === 'flowlang' ? (
          <FlowLangEditorPane packTitle={ws.manifest.title} />
        ) : (
          <WorkspaceThreePane ws={ws} client={client} selectedObjectId={selectedObjectId} rightTab={rightTab} onSelectObject={setSelectedObjectId} onRightTabChange={setRightTab} onUpdateWorkspace={(fn) => setWs((prev) => (prev ? fn(prev) : prev))} onRefreshProjects={refreshProjects} onOpenImport={() => setImportOpen(true)} />
        )}
      </main>
      {ws && (
        <WorkspaceOverlays
          ws={ws} client={client} selectedObjectId={selectedObjectId} unresolvedConflicts={unresolvedConflicts}
          simOpen={simOpen} simFull={simFull} importOpen={importOpen} localEnvOpen={localEnvOpen} publishOpen={publishOpen}
          onToggleSim={() => setSimOpen((v) => !v)} onToggleFull={() => setSimFull((v) => !v)} onCloseImport={() => setImportOpen(false)}
          onOpenLocalEnv={() => setLocalEnvOpen(true)} onCloseLocalEnv={() => setLocalEnvOpen(false)} onClosePublish={() => setPublishOpen(false)}
          onJumpToConflicts={() => { setWsMode('objects'); setRightTab('evidence'); }}
          onCommitImport={handleCommitImport}
          onLocalEnvSaved={(next) => setWs((p) => (p ? { ...p, localEnv: next } : p))}
        />
      )}
    </div>
  );
}
