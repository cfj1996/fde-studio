import { useState } from 'react';
import type {
  BizObjectDraft,
  BizOperationDraft,
  BizPackStudioClient,
  BizPackWorkspaceSnapshot,
  ConflictDecision,
  ScopeItem,
} from '../bizPackStudioTypes';
import { EvidenceConflictsPanel } from './EvidenceConflictsPanel';
import { FlowLangEditorPane } from './FlowLangEditorPane';
import { ObjectWorkbenchPane } from './ObjectWorkbenchPane';
import { OpsSimulatorDrawer } from './OpsSimulatorDrawer';
import { ScopeAndObjectsSidebar } from './ScopeAndObjectsSidebar';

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
  onSaveUISection?: (sec: import('../bizPackStudioTypes').BizUISectionDraft) => void | Promise<void>;
  onSaveUIView?: (view: import('../bizPackStudioTypes').BizUIViewDraft) => void | Promise<void>;
  onResolveConflict: (conflictId: string, decision: ConflictDecision, note: string) => void;
  onCreateObject: (title: string, scopeRef: string) => void;
  onOpenImportModal: () => void;
  onOpenLocalEnv: () => void;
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
    <div className="bp-empty-canvas" data-testid="right-empty-blueprint">
      <h3>业务蓝图将在此实时呈现</h3>
      <p className="muted small">
        在左侧向 AI 助手挂载资料并描述接入需求，识别出的对象、字段、操作规则与冲突会直接落盘并显示在此处。
      </p>
      <div className="sub-card step-panel" style={{ width: '100%' }}>
        <div className="muted small">或者随时以手动方式接入（不依赖 AI）：</div>
        <div className="button-strip" style={{ justifyContent: 'center' }}>
          <button type="button" className="btn-secondary btn-sm" onClick={onCreateQuickObject}>+ 手动新建对象</button>
          <button type="button" className="btn-secondary btn-sm" onClick={onOpenImportModal}>手动 / OpenAPI / HAR / curl</button>
          <button type="button" className="btn-secondary btn-sm" onClick={onOpenDir}>导入前端路由 / 范围树</button>
        </div>
      </div>
    </div>
  );
}

export function RightWorkbenchPane({
  ws, client, activeTab, selectedObjectId, dirOpen, envKeys,
  onTabChange, onToggleDir, onSelectObject, onSaveScopes, onSaveObject,
  onSaveOperation, onSaveUISection, onSaveUIView, onResolveConflict, onCreateObject, onOpenImportModal, onOpenLocalEnv,
}: RightWorkbenchPaneProps) {
  const [showProtocol, setShowProtocol] = useState(false);
  const activeObject = ws.objects.find((o) => o.id === selectedObjectId) ?? ws.objects[0] ?? null;
  const openConflicts = ws.conflicts.filter((c) => c.status === 'open').length;

  return (
    <section className="bp-right-workbench" aria-label="右侧业务工作台">
      <div className="bp-right-toolbar">
        <div className="bp-tab-strip" role="tablist" aria-label="工作台视图切换">
          <button type="button" className="btn-secondary btn-sm" onClick={onToggleDir} style={{ marginRight: 6 }}>
            ◧ 目录 · {activeObject ? activeObject.title : `对象(${ws.objects.length})`}
          </button>
          <button type="button" role="tab" aria-selected={activeTab === 'blueprint'} className={`bp-tab-btn ${activeTab === 'blueprint' ? 'active' : ''}`} onClick={() => onTabChange('blueprint')}>
            业务蓝图
          </button>
          <button type="button" role="tab" aria-selected={activeTab === 'conflicts'} className={`bp-tab-btn ${activeTab === 'conflicts' ? 'active' : ''}`} onClick={() => onTabChange('conflicts')}>
            待决冲突 {openConflicts > 0 ? `(${openConflicts})` : '✓'}
          </button>
          <button type="button" role="tab" aria-selected={activeTab === 'simulator'} className={`bp-tab-btn ${activeTab === 'simulator' ? 'active' : ''}`} onClick={() => onTabChange('simulator')}>
            试跑验证
          </button>
          <button type="button" role="tab" aria-selected={activeTab === 'flowlang'} className={`bp-tab-btn ${activeTab === 'flowlang' ? 'active' : ''}`} onClick={() => onTabChange('flowlang')}>
            FlowLang 编排
          </button>
        </div>

        <div className="button-strip">
          {activeTab === 'blueprint' && activeObject && (
            <button
              type="button"
              className={showProtocol ? 'btn-sm' : 'btn-secondary btn-sm'}
              onClick={() => setShowProtocol((v) => !v)}
            >
              {showProtocol ? '✓ 协议详情' : '协议详情'}
            </button>
          )}
          <button type="button" className="btn-secondary btn-sm" onClick={onOpenImportModal}>
            手动 / OpenAPI / HAR / curl
          </button>
        </div>
      </div>

      <div className="bp-right-body">
        {dirOpen && (
          <div className="bp-dir-drawer">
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
            <FlowLangEditorPane packTitle={ws.manifest.title} envKeys={envKeys} />
          )}
        </div>
      </div>
    </section>
  );
}
