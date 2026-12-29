import React from 'react';
import type { BusinessObjectSummary } from '../../types/workbench/ir';

export interface OntologyTreeProps {
  objects: BusinessObjectSummary[];
  selectedObjectId: string | null;
  onSelectObject: (objectId: string) => void;
  onOpenAssembleModal?: (objectId: string) => void;
  onCreateObject?: () => void;
}

/**
 * Object-Centric ontology navigation tree (Spec Kit 006 · T046).
 * Displays strictly registered `BusinessObject` entities and their capability/evidence rollup —
 * raw unlinked `OperationIR` entries NEVER pollute this tree or the spatial canvas.
 */
export const OntologyTree: React.FC<OntologyTreeProps> = ({
  objects,
  selectedObjectId,
  onSelectObject,
  onOpenAssembleModal,
  onCreateObject,
}) => {
  return (
    <section
      aria-label="业务对象本体树"
      data-testid="ontology-tree"
      style={{ display: 'flex', flexDirection: 'column', gap: 8, padding: 10 }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <strong style={{ fontSize: 13 }}>对象本体 ({objects.length})</strong>
        {onCreateObject && (
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="ontology-create-object-btn"
            onClick={onCreateObject}
          >
            + 新建对象
          </button>
        )}
      </div>

      {objects.length === 0 ? (
        <div className="small muted" data-testid="ontology-empty">
          尚未定义业务对象本体，请先创建核心业务实体（如 mall.order、wms.inventory）。
        </div>
      ) : (
        <ul
          role="tree"
          style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: 6 }}
        >
          {objects.map((obj) => {
            const active = obj.objectId === selectedObjectId;
            return (
              <li key={obj.objectId} role="treeitem" aria-selected={active}>
                <div
                  data-testid={`ontology-item-${obj.objectId}`}
                  onClick={() => onSelectObject(obj.objectId)}
                  style={{
                    border: active ? '1px solid var(--accent, #2563eb)' : '1px solid var(--border, #e5e7eb)',
                    borderRadius: 8,
                    padding: '8px 10px',
                    cursor: 'pointer',
                    background: active ? 'rgba(37, 99, 235, 0.08)' : 'transparent',
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
                    <span style={{ fontWeight: 600, fontSize: 13 }}>{obj.title}</span>
                    <span className="small muted">{obj.systemId}</span>
                  </div>
                  <div className="small muted" style={{ fontFamily: 'monospace', fontSize: 11 }}>
                    {obj.objectId} · PK: {obj.primaryKey}
                  </div>
                  <div
                    style={{
                      display: 'flex',
                      gap: 8,
                      marginTop: 6,
                      fontSize: 11,
                      alignItems: 'center',
                      flexWrap: 'wrap',
                    }}
                  >
                    <span>能力 {obj.capabilityCount}</span>
                    <span style={{ color: '#16a34a' }}>已验真 {obj.validatedCount}</span>
                    {obj.staleCount > 0 && <span style={{ color: '#d97706' }}>漂移 {obj.staleCount}</span>}
                    {obj.links.length > 0 && <span className="muted">关联 {obj.links.length}</span>}
                    {onOpenAssembleModal && (
                      <button
                        type="button"
                        className="btn-secondary btn-sm"
                        style={{ marginLeft: 'auto', fontSize: 11, padding: '2px 6px' }}
                        data-testid={`assemble-cap-btn-${obj.objectId}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          onOpenAssembleModal(obj.objectId);
                        }}
                      >
                        AI 综合能力
                      </button>
                    )}
                  </div>
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
};
