import React from 'react';
import type {
  BusinessPack,
  PackDepsLock,
  PackValidationError,
} from '../../types/packContract';
import type { SelectedNodeRef } from './RightDynamicDrawer';

export interface AssetTreeSidebarProps {
  pack: BusinessPack;
  depsLock?: PackDepsLock | null;
  selectedNodeRef: SelectedNodeRef | null;
  selectedCapabilityId: string | null;
  diagnostics: PackValidationError[];
  onSelectNode: (ref: SelectedNodeRef) => void;
  onDrillDownCapability: (capId: string) => void;
  onAddCapability: () => void;
  onDuplicateCapability: (capId: string) => void;
  onOpenGitDrawer: () => void;
}

function isSameSelection(a: SelectedNodeRef | null, b: SelectedNodeRef): boolean {
  if (!a || a.kind !== b.kind || a.id !== b.id) return false;
  if ('capabilityId' in a && 'capabilityId' in b) {
    return a.capabilityId === b.capabilityId;
  }
  if ('exportId' in a && 'exportId' in b) {
    return a.exportId === b.exportId;
  }
  return true;
}

export const AssetTreeSidebar: React.FC<AssetTreeSidebarProps> = ({
  pack,
  depsLock,
  selectedNodeRef,
  selectedCapabilityId,
  diagnostics,
  onSelectNode,
  onDrillDownCapability,
  onAddCapability,
  onDuplicateCapability,
  onOpenGitDrawer,
}) => {
  const capabilityIds = Object.keys(pack.capabilities ?? {});
  const connectorIds = Array.from(
    new Set([...Object.keys(pack.connectors ?? {}), ...(pack.connector_refs ?? [])]),
  );
  const knowledgeDocIds = Object.keys(pack.knowledge_docs ?? {});
  const exportIds = Object.keys(pack.exports ?? {});
  const triggers = pack.triggers ?? [];
  const packRefs = pack.pack_refs ?? [];

  const getCapErrorCount = (capId: string) =>
    diagnostics.filter(
      (e) => e.path === `capabilities.${capId}` || e.path.startsWith(`capabilities.${capId}.`),
    ).length;

  const getDocErrorCount = (docId: string) =>
    diagnostics.filter(
      (e) =>
        e.path === `knowledge_docs.${docId}` || e.path.startsWith(`knowledge_docs.${docId}.`),
    ).length;

  const itemStyle = (active: boolean): React.CSSProperties => ({
    width: '100%',
    textAlign: 'left',
    background: active ? '#1d2d4a' : 'transparent',
    border: active ? '1px solid var(--primary)' : '1px solid transparent',
    color: 'var(--text)',
    borderRadius: 6,
    padding: '6px 8px',
    fontSize: 12,
    display: 'flex',
    alignItems: 'center',
    justifyContent: 'space-between',
    gap: 6,
    cursor: 'pointer',
  });

  const sectionTitleStyle: React.CSSProperties = {
    fontSize: 11,
    fontWeight: 700,
    textTransform: 'uppercase',
    letterSpacing: '0.04em',
    color: 'var(--muted)',
    display: 'flex',
    justifyContent: 'space-between',
    alignItems: 'center',
    marginBottom: 4,
    padding: '0 4px',
  };

  return (
    <aside
      aria-label="Business Pack Asset Tree"
      data-testid="asset-tree-sidebar"
      style={{
        width: 248,
        minWidth: 224,
        background: 'var(--surface-alt)',
        borderRight: '1px solid var(--border)',
        padding: '12px 10px',
        display: 'flex',
        flexDirection: 'column',
        gap: 14,
        overflowY: 'auto',
        height: 'calc(100vh - 58px)',
        position: 'sticky',
        top: 58,
      }}
    >
      {/* 1. Context & Rule KB */}
      <section aria-label="Context and Rule KB">
        <div style={sectionTitleStyle}>
          <span>Context &amp; Rule KB</span>
          <span className="mono">{knowledgeDocIds.length}</span>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          <button
            type="button"
            data-testid="tree-context-sources"
            style={itemStyle(isSameSelection(selectedNodeRef, { kind: 'context', id: 'mounted-context' }))}
            onClick={() => onSelectNode({ kind: 'context', id: 'mounted-context' })}
          >
            <span>OpenAPI / Dev MCP</span>
            <span className="muted" style={{ fontSize: 10 }}>
              ctx
            </span>
          </button>
          {knowledgeDocIds.map((docId) => {
            const doc = pack.knowledge_docs![docId];
            const ref: SelectedNodeRef = { kind: 'knowledge_doc', id: docId };
            const hasErr =
              getDocErrorCount(docId) > 0 || (doc.required_permissions?.keys?.length ?? 0) === 0;
            return (
              <button
                key={docId}
                type="button"
                data-testid={`tree-knowledge-${docId}`}
                style={itemStyle(isSameSelection(selectedNodeRef, ref))}
                onClick={() => onSelectNode(ref)}
              >
                <span style={{ display: 'flex', alignItems: 'center', gap: 6, overflow: 'hidden' }}>
                  <span
                    aria-hidden="true"
                    style={{
                      width: 7,
                      height: 7,
                      borderRadius: '50%',
                      background: hasErr ? 'var(--danger)' : 'var(--ok)',
                      flexShrink: 0,
                    }}
                  />
                  <span className="mono" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {doc.doc_id}
                  </span>
                </span>
                <span className="muted mono" style={{ fontSize: 10 }}>
                  r{doc.base_revision ?? 0}
                </span>
              </button>
            );
          })}
        </div>
      </section>

      {/* 2. Connectors */}
      <section aria-label="Connectors">
        <div style={sectionTitleStyle}>
          <span>Connectors</span>
          <span className="mono">{connectorIds.length}</span>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          {connectorIds.map((connId) => {
            const conn = pack.connectors?.[connId];
            const ref: SelectedNodeRef = { kind: 'connector', id: connId };
            return (
              <button
                key={connId}
                type="button"
                data-testid={`tree-connector-${connId}`}
                style={itemStyle(isSameSelection(selectedNodeRef, ref))}
                onClick={() => onSelectNode(ref)}
              >
                <span className="mono" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                  {connId}
                </span>
                <span
                  className={`pill mono ${
                    conn?.env === 'prod'
                      ? 'pill-danger'
                      : conn?.env === 'staging'
                        ? 'pill-warn'
                        : 'pill-ok'
                  }`}
                  style={{ fontSize: 10, padding: '1px 6px' }}
                >
                  {conn?.env ?? 'ref'}
                </span>
              </button>
            );
          })}
        </div>
      </section>

      {/* 3. Cross-Pack Exports */}
      <section aria-label="Cross-Pack Exports">
        <div style={sectionTitleStyle}>
          <span>Cross-Pack Exports</span>
          <span className="mono">{packRefs.length}</span>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          {packRefs.length === 0 ? (
            <div className="muted" style={{ fontSize: 11, padding: '2px 6px' }}>
              No pack_refs declared
            </div>
          ) : (
            packRefs.map((pr) => {
              const ref: SelectedNodeRef = { kind: 'pack_ref', id: pr.pack_id };
              const lockedExports = Object.keys(depsLock?.packs?.[pr.pack_id]?.exports ?? {});
              return (
                <div key={pr.pack_id} style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
                  <button
                    type="button"
                    data-testid={`tree-pack-ref-${pr.pack_id}`}
                    style={itemStyle(isSameSelection(selectedNodeRef, ref))}
                    onClick={() => onSelectNode(ref)}
                  >
                    <span className="mono">{pr.pack_id}</span>
                    <span className="muted mono" style={{ fontSize: 10 }}>
                      {pr.semver_range || pr.version || '*'}
                    </span>
                  </button>
                  {lockedExports.map((eid) => {
                    const expRef: SelectedNodeRef = {
                      kind: 'pack_ref',
                      id: pr.pack_id,
                      exportId: eid,
                    };
                    return (
                      <button
                        key={`${pr.pack_id}::${eid}`}
                        type="button"
                        data-testid={`tree-cross-export-${eid}`}
                        style={{
                          ...itemStyle(isSameSelection(selectedNodeRef, expRef)),
                          paddingLeft: 18,
                          fontSize: 11,
                        }}
                        onClick={() => onSelectNode(expRef)}
                      >
                        <span className="mono muted">↳ {eid}</span>
                      </button>
                    );
                  })}
                </div>
              );
            })
          )}
        </div>
      </section>

      {/* 4. Capabilities */}
      <section aria-label="Capabilities">
        <div style={sectionTitleStyle}>
          <span>Capabilities ({capabilityIds.length})</span>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="tree-add-capability-btn"
            onClick={onAddCapability}
            style={{ padding: '2px 7px', fontSize: 11 }}
            title="Add new capability"
          >
            + Add
          </button>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          {capabilityIds.map((capId) => {
            const cap = pack.capabilities[capId];
            const errCount = getCapErrorCount(capId);
            const ref: SelectedNodeRef = { kind: 'capability', id: capId };
            const isSelected =
              isSameSelection(selectedNodeRef, ref) || selectedCapabilityId === capId;
            return (
              <div
                key={capId}
                style={{ display: 'flex', alignItems: 'center', gap: 4 }}
                data-testid={`tree-capability-row-${capId}`}
              >
                <button
                  type="button"
                  data-testid={`tree-capability-${capId}`}
                  style={{ ...itemStyle(isSelected), flex: 1, minWidth: 0 }}
                  onClick={() => onSelectNode(ref)}
                  onDoubleClick={() => onDrillDownCapability(capId)}
                  title={`${cap.name || capId} — double-click to edit in L2`}
                >
                  <span style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                    <span
                      data-testid={`tree-capability-lint-dot-${capId}`}
                      data-lint-status={errCount === 0 ? 'ok' : 'error'}
                      aria-label={errCount === 0 ? 'Lint passing' : `${errCount} lint errors`}
                      style={{
                        width: 8,
                        height: 8,
                        borderRadius: '50%',
                        background: errCount === 0 ? 'var(--ok)' : 'var(--danger)',
                        flexShrink: 0,
                      }}
                    />
                    <span
                      className="mono"
                      style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                    >
                      {capId}
                    </span>
                  </span>
                </button>
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  data-testid={`tree-duplicate-capability-${capId}`}
                  onClick={() => onDuplicateCapability(capId)}
                  title={`Duplicate ${capId}`}
                  style={{ padding: '3px 6px', fontSize: 10, flexShrink: 0 }}
                >
                  Dup
                </button>
              </div>
            );
          })}
        </div>
      </section>

      {/* 5. Pack Exports (本包 Exports) */}
      <section aria-label="Pack Exports">
        <div style={sectionTitleStyle}>
          <span>本包 Exports</span>
          <span className="mono">{exportIds.length}</span>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          {exportIds.length === 0 ? (
            <div className="muted" style={{ fontSize: 11, padding: '2px 6px' }}>
              No exported nodes
            </div>
          ) : (
            exportIds.map((expId) => {
              const ref: SelectedNodeRef = { kind: 'export', id: expId };
              return (
                <button
                  key={expId}
                  type="button"
                  data-testid={`tree-export-${expId}`}
                  style={itemStyle(isSameSelection(selectedNodeRef, ref))}
                  onClick={() => onSelectNode(ref)}
                >
                  <span className="mono" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {expId}
                  </span>
                  <span className="pill pill-ok" style={{ fontSize: 9, padding: '1px 5px' }}>
                    RO
                  </span>
                </button>
              );
            })
          )}
        </div>
      </section>

      {/* 6. Triggers */}
      <section aria-label="Triggers">
        <div style={sectionTitleStyle}>
          <span>Triggers</span>
          <span className="mono">{triggers.length}</span>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          {triggers.length === 0 ? (
            <div className="muted" style={{ fontSize: 11, padding: '2px 6px' }}>
              No triggers configured
            </div>
          ) : (
            triggers.map((trig) => {
              const ref: SelectedNodeRef = { kind: 'trigger', id: trig.id };
              return (
                <button
                  key={trig.id}
                  type="button"
                  data-testid={`tree-trigger-${trig.id}`}
                  style={itemStyle(isSameSelection(selectedNodeRef, ref))}
                  onClick={() => onSelectNode(ref)}
                >
                  <span className="mono" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {trig.id}
                  </span>
                  <span className="muted mono" style={{ fontSize: 10 }}>
                    {trig.type}
                  </span>
                </button>
              );
            })
          )}
        </div>
      </section>

      {/* 7. Git & Submit */}
      <section aria-label="Git and Submit" style={{ marginTop: 'auto', paddingTop: 8, borderTop: '1px solid var(--border)' }}>
        <button
          type="button"
          className="btn-secondary"
          data-testid="tree-git-submit-btn"
          onClick={onOpenGitDrawer}
          style={{ width: '100%', fontSize: 12 }}
        >
          Git &amp; Submit to Hub
        </button>
      </section>
    </aside>
  );
};
