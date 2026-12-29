import React, { useCallback, useEffect, useMemo, useState } from 'react';
import type { BusinessPack } from '../../types/packContract';
import type {
  BusinessObjectSummary,
  OperationIRView,
} from '../../types/workbench/ir';
import type { StudioIrClient } from '../../ipc/bridge/irClient';
import { OntologyTree } from './OntologyTree';
import { OperationCatalogPane } from './OperationCatalogPane';
import { CapabilityWorkbench } from './CapabilityWorkbench';
import { AiAssembleModal } from './AiAssembleModal';

export interface StudioIrWorkbenchPaneProps {
  packDir: string;
  namespace: string;
  pack: BusinessPack;
  irClient: StudioIrClient;
  refreshToken?: number;
  onOpenTrafficImport: () => void;
  onDataMutated?: () => void;
}

/**
 * Live Evidence-Driven IR Workbench Pane mounted inside `WorkbenchMapLayout` (Spec Kit 006/007).
 * Composes OntologyTree + 10k-op OperationCatalogPane + 3-tier CapabilityWorkbench + AiAssembleModal.
 */
export const StudioIrWorkbenchPane: React.FC<StudioIrWorkbenchPaneProps> = ({
  packDir,
  namespace,
  pack,
  irClient,
  refreshToken = 0,
  onOpenTrafficImport,
  onDataMutated,
}) => {
  const [objects, setObjects] = useState<BusinessObjectSummary[]>([]);
  const [operations, setOperations] = useState<OperationIRView[]>([]);
  const [selectedObjectId, setSelectedObjectId] = useState<string | null>(null);
  const [selectedCapId, setSelectedCapId] = useState<string>(
    () => Object.keys(pack.capabilities)[0] ?? '',
  );
  const [assembleObjectId, setAssembleObjectId] = useState<string | null>(null);
  const [createObjOpen, setCreateObjOpen] = useState(false);
  const [newObjId, setNewObjId] = useState('');
  const [newObjTitle, setNewObjTitle] = useState('');
  const [newObjPk, setNewObjPk] = useState('id');
  const [invalidationNotice, setInvalidationNotice] = useState<string | null>(null);

  const loadIrState = useCallback(async () => {
    try {
      const [objRes, opRes] = await Promise.all([
        irClient.irListObjects(packDir),
        irClient.irListOperations({ packDir }),
      ]);
      setObjects(objRes.objects);
      setOperations(opRes.items);
      setSelectedObjectId((prev) => prev ?? objRes.objects[0]?.objectId ?? null);
    } catch {
      // Fallback safely when running in non-Tauri browser preview without injected mock.
    }
  }, [irClient, packDir]);

  useEffect(() => {
    void loadIrState();
  }, [loadIrState, refreshToken]);

  const capIds = useMemo(() => Object.keys(pack.capabilities), [pack.capabilities]);
  const activeCapId = selectedCapId && pack.capabilities[selectedCapId] ? selectedCapId : capIds[0] ?? '';
  const activeCap = activeCapId ? pack.capabilities[activeCapId] : undefined;
  const actionKind = activeCap?.save_endpoint ? 'mutation' : 'query';

  const handleCreateObject = async () => {
    const id = newObjId.trim();
    const title = newObjTitle.trim() || id;
    if (!id) return;
    await irClient.irUpsertObject(packDir, {
      objectId: id,
      systemId: namespace,
      title,
      primaryKey: newObjPk.trim() || 'id',
      states: [],
      links: [],
    });
    setNewObjId('');
    setNewObjTitle('');
    setCreateObjOpen(false);
    await loadIrState();
    setSelectedObjectId(id);
    onDataMutated?.();
  };

  const handleRunInvalidation = async () => {
    const res = await irClient.irRunIncrementalInvalidation({
      packDir,
      sourceId: namespace,
      changedFiles: [],
    });
    setInvalidationNotice(
      `增量失效完成：变更操作 ${res.invalidatedOps.length}，漂移能力 ${res.staleCapabilities.length}，Early Cutoff ${res.earlyCutoffFiles}`,
    );
    await loadIrState();
    onDataMutated?.();
  };

  return (
    <div
      data-testid="studio-ir-workbench-pane"
      style={{ display: 'grid', gridTemplateColumns: '320px 1fr', height: '100%', minHeight: 0 }}
    >
      <aside
        style={{
          borderRight: '1px solid #e2e8f0',
          background: '#ffffff',
          display: 'flex',
          flexDirection: 'column',
          overflowY: 'auto',
          gap: 10,
        }}
      >
        <div style={{ display: 'flex', gap: 6, padding: '10px 10px 0', flexWrap: 'wrap' }}>
          <button
            type="button"
            className="btn-sm"
            data-testid="workbench-import-traffic-btn"
            onClick={onOpenTrafficImport}
          >
            导入 HAR/cURL 流量
          </button>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="workbench-run-invalidation-btn"
            onClick={() => void handleRunInvalidation()}
          >
            增量失效扫描
          </button>
        </div>

        {invalidationNotice && (
          <div data-testid="invalidation-notice" className="small" style={{ padding: '0 10px', color: '#0f766e' }}>
            {invalidationNotice}
          </div>
        )}

        <OntologyTree
          objects={objects}
          selectedObjectId={selectedObjectId}
          onSelectObject={setSelectedObjectId}
          onOpenAssembleModal={(objId) => setAssembleObjectId(objId)}
          onCreateObject={() => setCreateObjOpen((v) => !v)}
        />

        {createObjOpen && (
          <div
            data-testid="create-object-form"
            style={{ margin: '0 10px', padding: 8, border: '1px solid #cbd5e1', borderRadius: 8, display: 'flex', flexDirection: 'column', gap: 6 }}
          >
            <input
              data-testid="new-object-id-input"
              placeholder="对象 ID (如 wms.inventory)"
              value={newObjId}
              onChange={(e) => setNewObjId(e.target.value)}
            />
            <input
              data-testid="new-object-title-input"
              placeholder="中文名称 (如 库存台账)"
              value={newObjTitle}
              onChange={(e) => setNewObjTitle(e.target.value)}
            />
            <input
              data-testid="new-object-pk-input"
              placeholder="主键字段 (默认 id)"
              value={newObjPk}
              onChange={(e) => setNewObjPk(e.target.value)}
            />
            <button
              type="button"
              className="btn-sm"
              data-testid="new-object-submit-btn"
              onClick={() => void handleCreateObject()}
            >
              保存对象本体
            </button>
          </div>
        )}

        <div style={{ borderTop: '1px solid #e2e8f0', flex: 1, minHeight: 220 }}>
          <OperationCatalogPane operations={operations} />
        </div>
      </aside>

      <div style={{ overflowY: 'auto', padding: 12, display: 'flex', flexDirection: 'column', gap: 12 }}>
        {capIds.length > 1 && (
          <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
            {capIds.map((cid) => (
              <button
                key={cid}
                type="button"
                className={cid === activeCapId ? 'btn-sm' : 'btn-secondary btn-sm'}
                onClick={() => setSelectedCapId(cid)}
              >
                {cid}
              </button>
            ))}
          </div>
        )}

        {assembleObjectId && (
          <AiAssembleModal
            open
            packDir={packDir}
            objectId={assembleObjectId}
            seedOpIds={operations.slice(0, 8).map((op) => op.opId)}
            onClose={() => setAssembleObjectId(null)}
            onAssemble={async (req) => {
              const res = await irClient.irAssembleCapability(req);
              await loadIrState();
              onDataMutated?.();
              return res;
            }}
          />
        )}

        {activeCapId && activeCap ? (
          <CapabilityWorkbench
            packDir={packDir}
            capabilityId={activeCapId}
            title={activeCap.description || activeCapId}
            actionKind={actionKind}
            onRunLiveVerify={(req) => irClient.irLiveVerifyCapability(req)}
            onRunSevenGates={() =>
              irClient.packagerPreflightSevenGates(
                packDir,
                pack.manifest.version || '0.1.0-draft',
                [activeCapId],
              )
            }
          />
        ) : (
          <div className="sub-card small muted">
            当前暂无能力规格；请先导入 HAR/cURL 流量并在左侧业务对象上点击「AI 综合能力」。
          </div>
        )}
      </div>
    </div>
  );
};
