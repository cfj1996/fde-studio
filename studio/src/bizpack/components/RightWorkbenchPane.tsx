import { useState } from 'react';
import type { StudioAuthSession } from '../../auth/studioAuth';
import type {
  BizObjectDraft,
  BizOperationDraft,
  BizPackStudioClient,
  BizPackWorkspaceSnapshot,
  BizUISectionDraft,
  BizUIViewDraft,
  ConflictDecision,
  ScopeItem,
} from '../bizPackStudioTypes';
import { EvidenceConflictsPanel } from './EvidenceConflictsPanel';
import { FlowLangEditorPane } from './FlowLangEditorPane';
import { ObjectWorkbenchPane } from './ObjectWorkbenchPane';
import { OpsSimulatorDrawer } from './OpsSimulatorDrawer';
import { ScopeAndObjectsSidebar } from './ScopeAndObjectsSidebar';
import { IconCode, IconImport, IconPanelLeft } from './StudioIcons';

export type RightWorkbenchTab = 'blueprint' | 'conflicts' | 'simulator' | 'flowlang';

export interface RightWorkbenchPaneProps {
  ws: BizPackWorkspaceSnapshot;
  client: BizPackStudioClient;
  activeTab: RightWorkbenchTab;
  selectedObjectId: string | null;
  dirOpen: boolean;
  envKeys: string[];
  onTabChange: (tab: RightWorkbenchTab) => void;
  onToggleDir: () => void;
  onSelectObject: (id: string) => void;
  onSaveScopes: (scopes: ScopeItem[]) => void;
  onSaveObject: (obj: BizObjectDraft) => void;
  onSaveOperation: (op: BizOperationDraft) => void;
  onSaveUISection?: (sec: BizUISectionDraft) => void | Promise<void>;
  onSaveUIView?: (view: BizUIViewDraft) => void | Promise<void>;
  onResolveConflict: (conflictId: string, decision: ConflictDecision, note: string) => void;
  onCreateObject: (title: string, scopeRef: string) => void;
  onOpenImportModal: () => void;
  onOpenLocalEnv: () => void;
  flowLangReloadToken?: number;
  hubSession?: StudioAuthSession | null;
}

function EmptyBlueprintCanvas({
  onOpenDir,
  onOpenImportModal,
  onCreateQuickObject,
}: {
  onOpenDir: () => void;
  onOpenImportModal: () => void;
  onCreateQuickObject: () => void;
}) {
  return (
    <div className="bp-empty-state" data-testid="right-empty-blueprint">
      <h3>业务蓝图将在此实时呈现</h3>
      <p className="muted small">
        在左侧向 AI 助手挂载资料并描述接入需求，识别出的对象、字段、操作规则与冲突会直接落盘并显示在此处。
      </p>
      <div className="button-strip" style={{ justifyContent: 'center' }}>
        <button type="button" className="btn-secondary btn-sm" onClick={onCreateQuickObject}>+ 手动新建对象</button>
        <button type="button" className="btn-secondary btn-sm" onClick={onOpenImportModal}>导入 OpenAPI / HAR / curl</button>
        <button type="button" className="btn-secondary btn-sm" onClick={onOpenDir}>导入前端路由 / 范围树</button>
      </div>
    </div>
  );
}

export function RightWorkbenchPane({
  ws, client, activeTab, selectedObjectId, dirOpen, envKeys, flowLangReloadToken = 0, hubSession = null,
  onTabChange, onToggleDir, onSelectObject, onSaveScopes, onSaveObject,
  onSaveOperation, onSaveUISection, onSaveUIView, onResolveConflict, onCreateObject, onOpenImportModal, onOpenLocalEnv,
}: RightWorkbenchPaneProps) {
  const [showProtocol, setShowProtocol] = useState(false);
  const activeObject = ws.objects.find((o) => o.id === selectedObjectId) ?? ws.objects[0] ?? null;
  const openConflicts = ws.conflicts.filter((c) => c.status === 'open').length;

  return (
    <section className="bp-right-pane" aria-label="右侧业务工作台">
      <div className="bp-right-toolbar">
        <div className="bp-topbar-left">
          <button
            type="button"
            className={`btn-ghost btn-sm ${dirOpen ? 'active' : ''}`}
            onClick={onToggleDir}
            title="展开或收起范围树与对象目录"
          >
            <IconPanelLeft size={14} />
            <span>{activeObject ? activeObject.title : `目录 (${ws.objects.length})`}</span>
          </button>

          <div className="bp-segmented-tabs" role="tablist" aria-label="工作台视图切换">
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === 'blueprint'}
              className={`bp-tab ${activeTab === 'blueprint' ? 'active' : ''}`}
              onClick={() => onTabChange('blueprint')}
            >
              业务蓝图
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === 'conflicts'}
              className={`bp-tab ${activeTab === 'conflicts' ? 'active' : ''}`}
              onClick={() => onTabChange('conflicts')}
            >
              待决冲突 {openConflicts > 0 ? `(${openConflicts})` : '✓'}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === 'simulator'}
              className={`bp-tab ${activeTab === 'simulator' ? 'active' : ''}`}
              onClick={() => onTabChange('simulator')}
            >
              试跑验证
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={activeTab === 'flowlang'}
              className={`bp-tab ${activeTab === 'flowlang' ? 'active' : ''}`}
              onClick={() => onTabChange('flowlang')}
            >
              FlowLang 编排
            </button>
          </div>
        </div>

        <div className="bp-topbar-right">
          {activeTab === 'blueprint' && activeObject && (
            <button
              type="button"
              className={showProtocol ? 'btn-secondary btn-sm' : 'btn-ghost btn-sm'}
              onClick={() => setShowProtocol((v) => !v)}
            >
              <IconCode size={13} />
              <span>{showProtocol ? '协议详情 ✓' : '协议详情'}</span>
            </button>
          )}
          <button
            type="button"
            className="btn-secondary btn-sm"
            aria-label="手动 / OpenAPI / HAR / curl"
            title="手动 / OpenAPI / HAR / curl 导入接口"
            onClick={onOpenImportModal}
          >
            <IconImport size={13} />
            <span>+ 导入接口</span>
          </button>
        </div>
      </div>

      <div className="bp-right-body">
        {dirOpen && (
          <div className="bp-catalog-drawer">
            <ScopeAndObjectsSidebar
              scopes={ws.scopes}
              objects={ws.objects}
              operations={ws.operations}
              selectedObjectId={activeObject?.id ?? null}
              onSelectObject={(id) => { onSelectObject(id); onTabChange('blueprint'); }}
              onSaveScopes={onSaveScopes}
              onImportRoutes={(content, format) => client.importRoutes(content, format)}
              onCreateObject={onCreateObject}
            />
          </div>
        )}

        <div className="bp-right-canvas">
          {activeTab === 'blueprint' && (
            activeObject ? (
              <ObjectWorkbenchPane
                object={activeObject}
                operations={ws.operations}
                uiSections={ws.uiSections ?? []}
                uiViews={ws.uiViews ?? []}
                showProtocol={showProtocol}
                envKeys={envKeys}
                onSaveObject={onSaveObject}
                onSaveOperation={onSaveOperation}
                onSaveUISection={onSaveUISection}
                onSaveUIView={onSaveUIView}
                onOpenImportModal={onOpenImportModal}
                onRequestAiProposal={() => {}}
              />
            ) : (
              <EmptyBlueprintCanvas
                onOpenDir={() => { if (!dirOpen) onToggleDir(); }}
                onOpenImportModal={onOpenImportModal}
                onCreateQuickObject={() => onCreateObject('新业务对象', ws.scopes[0]?.id ?? 'default')}
              />
            )
          )}

          {activeTab === 'conflicts' && (
            <EvidenceConflictsPanel
              conflicts={ws.conflicts}
              evidence={ws.evidence}
              onResolveConflict={onResolveConflict}
            />
          )}

          {activeTab === 'simulator' && (
            <OpsSimulatorDrawer
              packDir={ws.packDir}
              localEnv={ws.localEnv}
              open
              fullscreen={false}
              inline
              onToggleOpen={() => {}}
              onToggleFullscreen={() => {}}
              onOpenLocalEnv={onOpenLocalEnv}
              onSimulateTurn={(req) => client.simulateTurn(req)}
              onSimulateValueSet={client.simulateValueSet ? (req) => client.simulateValueSet!(req) : undefined}
              onSimulateUpload={client.simulateUpload ? (req, file) => client.simulateUpload!(req, file) : undefined}
            />
          )}

          {activeTab === 'flowlang' && (
            <FlowLangEditorPane
              packDir={ws.packDir}
              packId={ws.manifest.id}
              packTitle={ws.manifest.title}
              envKeys={envKeys}
              reloadToken={flowLangReloadToken}
              hubSession={hubSession}
            />
          )}
        </div>
      </div>
    </section>
  );
}
