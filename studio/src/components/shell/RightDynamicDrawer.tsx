import React from 'react';
import type {
  BusinessPack,
  PackDepsLock,
  PackValidationError,
} from '../../types/packContract';
import { useI18n } from '../../i18n';

export type RightDrawerTab = 'inspector' | 'ai' | 'diagnostics' | 'git' | null;

export type L2EditorSection = 'permissions_kb' | 'pipeline' | 'surface_guardrails';

export type SelectedNodeRef =
  | { kind: 'context'; id: string }
  | { kind: 'knowledge_doc'; id: string }
  | { kind: 'connector'; id: string }
  | { kind: 'pack_ref'; id: string; exportId?: string }
  | { kind: 'capability'; id: string }
  | { kind: 'surface'; id: string; capabilityId?: string }
  | { kind: 'guardrail'; id: string; capabilityId: string }
  | { kind: 'save_endpoint'; id: string; capabilityId: string }
  | { kind: 'handoff_edge'; id: string; capabilityId: string }
  | { kind: 'export'; id: string }
  | { kind: 'trigger'; id: string }
  | { kind: 'entity'; id: string };

export interface DiagnosticJumpTarget {
  error: PackValidationError;
  capabilityId?: string;
  fieldPath: string;
  l2Section?: L2EditorSection;
  nodeRef?: SelectedNodeRef;
}

/**
 * Resolves a Go `fde-cli validate` error path (e.g. `capabilities.order.refund.guardrails[0].expr`)
 * to the exact offending capability, L2 section, field path, and graph/tree node reference.
 */
export function parseDiagnosticTarget(
  error: PackValidationError,
  pack: BusinessPack,
): DiagnosticJumpTarget {
  const path = (error.path || '').trim();

  if (path.startsWith('capabilities.')) {
    const rest = path.slice('capabilities.'.length);
    const capIds = Object.keys(pack.capabilities ?? {}).sort((a, b) => b.length - a.length);
    let matchedCapId = capIds.find((id) => rest === id || rest.startsWith(`${id}.`));
    if (!matchedCapId) {
      // Fallback for dotted IDs like ns.cap.field when cap wasn't matched verbatim
      const parts = rest.split('.');
      matchedCapId = parts.length >= 2 ? `${parts[0]}.${parts[1]}` : parts[0];
    }
    const fieldPath =
      rest === matchedCapId
        ? ''
        : rest.startsWith(`${matchedCapId}.`)
          ? rest.slice(matchedCapId.length + 1)
          : rest;

    let l2Section: L2EditorSection = 'permissions_kb';
    if (
      fieldPath.startsWith('query_pipeline') ||
      fieldPath.startsWith('save_endpoint') ||
      fieldPath.startsWith('readback_endpoint') ||
      fieldPath.startsWith('atomic_actions') ||
      fieldPath.startsWith('business_object_key_expr')
    ) {
      l2Section = 'pipeline';
    } else if (
      fieldPath.startsWith('guardrails') ||
      fieldPath.startsWith('surface_id') ||
      fieldPath.startsWith('approval_route_expr') ||
      fieldPath.startsWith('dlp_rules')
    ) {
      l2Section = 'surface_guardrails';
    }

    return {
      error,
      capabilityId: matchedCapId,
      fieldPath: fieldPath || path,
      l2Section,
      nodeRef: { kind: 'capability', id: matchedCapId },
    };
  }

  if (path.startsWith('connectors.')) {
    const rest = path.slice('connectors.'.length);
    const connIds = Object.keys(pack.connectors ?? {}).sort((a, b) => b.length - a.length);
    const connId = connIds.find((id) => rest === id || rest.startsWith(`${id}.`)) ?? rest.split('.')[0];
    const fieldPath = rest.startsWith(`${connId}.`) ? rest.slice(connId.length + 1) : '';
    return {
      error,
      fieldPath: fieldPath || path,
      nodeRef: { kind: 'connector', id: connId },
    };
  }

  if (path.startsWith('knowledge_docs.')) {
    const rest = path.slice('knowledge_docs.'.length);
    const docIds = Object.keys(pack.knowledge_docs ?? {}).sort((a, b) => b.length - a.length);
    const docId = docIds.find((id) => rest === id || rest.startsWith(`${id}.`)) ?? rest.split('.')[0];
    const fieldPath = rest.startsWith(`${docId}.`) ? rest.slice(docId.length + 1) : '';
    return {
      error,
      fieldPath: fieldPath || path,
      nodeRef: { kind: 'knowledge_doc', id: docId },
    };
  }

  if (path.startsWith('exports.')) {
    const rest = path.slice('exports.'.length);
    const expIds = Object.keys(pack.exports ?? {}).sort((a, b) => b.length - a.length);
    const expId = expIds.find((id) => rest === id || rest.startsWith(`${id}.`)) ?? rest.split('.')[0];
    const fieldPath = rest.startsWith(`${expId}.`) ? rest.slice(expId.length + 1) : '';
    return {
      error,
      fieldPath: fieldPath || path,
      nodeRef: { kind: 'export', id: expId },
    };
  }

  if (path.startsWith('surfaces.')) {
    const rest = path.slice('surfaces.'.length);
    const surfIds = Object.keys(pack.surfaces ?? {}).sort((a, b) => b.length - a.length);
    const surfId = surfIds.find((id) => rest === id || rest.startsWith(`${id}.`)) ?? rest.split('.')[0];
    const fieldPath = rest.startsWith(`${surfId}.`) ? rest.slice(surfId.length + 1) : '';
    return {
      error,
      fieldPath: fieldPath || path,
      nodeRef: { kind: 'surface', id: surfId },
    };
  }

  const trigMatch = path.match(/^triggers\[(\d+)\](?:\.(.*))?$/);
  if (trigMatch) {
    const idx = Number(trigMatch[1]);
    const trig = pack.triggers?.[idx];
    return {
      error,
      capabilityId: trig?.capability_id,
      fieldPath: trigMatch[2] || path,
      nodeRef: { kind: 'trigger', id: trig?.id ?? String(idx) },
    };
  }

  const packRefMatch = path.match(/^pack_refs\[(\d+)\](?:\.(.*))?$/);
  if (packRefMatch) {
    const idx = Number(packRefMatch[1]);
    const ref = pack.pack_refs?.[idx];
    return {
      error,
      fieldPath: packRefMatch[2] || path,
      nodeRef: ref ? { kind: 'pack_ref', id: ref.pack_id } : undefined,
    };
  }

  return {
    error,
    fieldPath: path || 'manifest',
  };
}

export interface RightDynamicDrawerProps {
  pack: BusinessPack;
  depsLock?: PackDepsLock | null;
  activeDrawer: RightDrawerTab;
  selectedNodeRef: SelectedNodeRef | null;
  diagnostics: PackValidationError[];
  gitBranch?: string;
  onChangeDrawer: (tab: RightDrawerTab) => void;
  onSelectNode: (ref: SelectedNodeRef) => void;
  onDrillDownCapability: (capId: string, section?: L2EditorSection) => void;
  onSelectDiagnostic: (target: DiagnosticJumpTarget) => void;
  renderInspectorExtra?: (ref: SelectedNodeRef, pack: BusinessPack) => React.ReactNode;
  renderAiDrawer?: () => React.ReactNode;
  renderGitDrawer?: () => React.ReactNode;
}

export const RightDynamicDrawer: React.FC<RightDynamicDrawerProps> = ({
  pack,
  depsLock,
  activeDrawer,
  selectedNodeRef,
  diagnostics,
  gitBranch = 'main',
  onChangeDrawer,
  onSelectNode,
  onDrillDownCapability,
  onSelectDiagnostic,
  renderInspectorExtra,
  renderAiDrawer,
  renderGitDrawer,
}) => {
  const { t } = useI18n();
  if (activeDrawer === null) {
    return null;
  }

  const drawerTabs: Array<{ id: Exclude<RightDrawerTab, null>; label: string }> = [
    { id: 'inspector', label: t('drawer.tab.inspector') },
    { id: 'diagnostics', label: t('drawer.tab.diagnostics') },
    { id: 'ai', label: t('drawer.tab.ai') },
    { id: 'git', label: t('drawer.tab.git') },
  ];

  const renderInspectorBody = () => {
    if (!selectedNodeRef) {
      return (
        <div className="sub-card muted small" data-testid="inspector-empty">
          {t('drawer.inspector.empty')}
        </div>
      );
    }

    switch (selectedNodeRef.kind) {
      case 'capability': {
        const cap = pack.capabilities[selectedNodeRef.id];
        if (!cap) {
          return <div className="notice-warn">{t('drawer.inspector.capNotFound', { id: selectedNodeRef.id })}</div>;
        }
        const capErrors = diagnostics.filter(
          (e) =>
            e.path === `capabilities.${selectedNodeRef.id}` ||
            e.path.startsWith(`capabilities.${selectedNodeRef.id}.`),
        );
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-capability">
            <div className="sub-card">
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-info">{t('drawer.inspector.capability')}</span>
                <span className={capErrors.length === 0 ? 'pill pill-ok' : 'pill pill-danger'}>
                  {capErrors.length === 0 ? t('drawer.inspector.lintOk') : t('drawer.inspector.lintIssues', { count: capErrors.length })}
                </span>
              </div>
              <div style={{ fontWeight: 700, fontSize: 15 }}>{cap.name || selectedNodeRef.id}</div>
              <div className="mono muted small">{selectedNodeRef.id}</div>
              {cap.description && (
                <p className="small" style={{ margin: '8px 0 0 0', color: '#cbd5e1' }}>
                  {cap.description}
                </p>
              )}
              <div style={{ marginTop: 10 }}>
                <button
                  type="button"
                  className="btn-sm"
                  data-testid="inspector-drill-down-btn"
                  onClick={() => onDrillDownCapability(selectedNodeRef.id)}
                >
                  {t('drawer.inspector.openL2')}
                </button>
              </div>
            </div>

            <div className="sub-card">
              <div className="small" style={{ fontWeight: 700, marginBottom: 6 }}>
                {t('drawer.inspector.entitiesPerms')}
              </div>
              <div className="tag-list">
                {(cap.entities ?? []).length > 0 ? (
                  (cap.entities ?? []).map((ent) => (
                    <span key={ent} className="tag mono">
                      entity:{ent}
                    </span>
                  ))
                ) : (
                  <span className="muted small">{t('drawer.inspector.noEntities')}</span>
                )}
              </div>
              <div className="small muted">
                {t('drawer.inspector.required', { match: cap.required_permissions?.match ?? 'ALL' })}{' '}
                <span className="mono">
                  {(cap.required_permissions?.keys ?? [])
                    .map((k) =>
                      cap.required_permissions?.connector_id
                        ? `${cap.required_permissions.connector_id}::${k}`
                        : k,
                    )
                    .join(', ') || t('common.none')}
                </span>
              </div>
              {cap.approval_route_expr && (
                <div className="small muted" style={{ marginTop: 6 }}>
                  {t('drawer.inspector.approvalRoute')} <code className="mono">{cap.approval_route_expr}</code>
                </div>
              )}
            </div>

            <div className="sub-card">
              <div className="small" style={{ fontWeight: 700, marginBottom: 6 }}>
                {t('drawer.inspector.pipelineSurfaceWrite')}
              </div>
              <div className="small">
                {t('drawer.inspector.querySteps')} <strong>{cap.query_pipeline?.steps.length ?? 0}</strong> ({t('drawer.inspector.timeout')}{' '}
                <code className="mono">{cap.query_pipeline?.timeout ?? t('drawer.inspector.unset')}</code>)
              </div>
              <div className="small" style={{ marginTop: 4 }}>
                {t('drawer.inspector.surface')}{' '}
                {cap.surface_id ? (
                  <button
                    type="button"
                    className="btn-secondary btn-sm mono"
                    style={{ padding: '2px 6px', fontSize: 11 }}
                    onClick={() =>
                      onSelectNode({ kind: 'surface', id: cap.surface_id!, capabilityId: selectedNodeRef.id })
                    }
                  >
                    {cap.surface_id}
                  </button>
                ) : (
                  <span className="muted">{t('common.none')}</span>
                )}
              </div>
              <div className="small" style={{ marginTop: 4 }}>
                {t('drawer.inspector.singleWrite')}{' '}
                <code className="mono">
                  {cap.save_endpoint
                    ? `${cap.save_endpoint.connector_id ?? ''}.${cap.save_endpoint.endpoint_id ?? cap.save_endpoint.call ?? ''}`
                    : t('drawer.inspector.readOnly')}
                </code>{' '}
                ({cap.idempotent ? t('drawer.inspector.idempotent') : t('drawer.inspector.nonIdempotent')})
              </div>
            </div>

            <div className="sub-card">
              <div className="small" style={{ fontWeight: 700, marginBottom: 6 }}>
                {t('drawer.inspector.guardrailsHandoffs', {
                  gCount: cap.guardrails?.length ?? 0,
                  hCount: cap.handoff_edges?.length ?? 0,
                })}
              </div>
              {(cap.guardrails ?? []).map((g) => (
                <div key={g.id} style={{ marginBottom: 6 }} className="small">
                  <div className="mono" style={{ color: '#fcd34d' }}>
                    {g.id}
                  </div>
                  <div className="mono muted" style={{ fontSize: 11 }}>
                    {g.expr}
                  </div>
                  {g.source_doc_ref && (
                    <div className="muted" style={{ fontSize: 11 }}>
                      {t('drawer.inspector.ref')} <span className="mono">{g.source_doc_ref}</span>
                    </div>
                  )}
                </div>
              ))}
              {(cap.handoff_edges ?? []).map((edge, idx) => (
                <div key={edge.id ?? idx} style={{ marginTop: 6 }} className="small">
                  <span className="pill pill-warn mono" style={{ marginRight: 6 }}>
                    → {edge.target}
                  </span>
                  <span>{edge.title}</span>
                </div>
              ))}
            </div>
          </div>
        );
      }

      case 'connector': {
        const conn = pack.connectors?.[selectedNodeRef.id];
        if (!conn) {
          return <div className="notice-warn">{t('drawer.inspector.connNotFound', { id: selectedNodeRef.id })}</div>;
        }
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-connector">
            <div className="sub-card">
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-info">{t('drawer.inspector.connectorSnapshot')}</span>
                <span className={`env-lock-badge env-${conn.env}`}>{conn.env.toUpperCase()}</span>
              </div>
              <div style={{ fontWeight: 700, fontSize: 15 }}>{conn.name || selectedNodeRef.id}</div>
              <div className="mono muted small">{selectedNodeRef.id}</div>
              <div className="small" style={{ marginTop: 8 }}>
                {t('drawer.inspector.baseUrl')} <code className="mono">{conn.base_url}</code>
              </div>
              <div className="small" style={{ marginTop: 4 }}>
                {t('drawer.inspector.authMode')} <code className="mono">{conn.auth_mode}</code>
              </div>
              {conn.permission_provider && (
                <div className="small" style={{ marginTop: 4 }}>
                  {t('drawer.inspector.permProvider')}{' '}
                  <code className="mono">
                    {conn.permission_provider.endpoint_id} → {conn.permission_provider.permissions_expr}
                  </code>
                </div>
              )}
            </div>
            <div className="sub-card">
              <div className="small" style={{ fontWeight: 700, marginBottom: 6 }}>
                {t('drawer.inspector.allowlistedEndpoints', { count: Object.keys(conn.endpoints ?? {}).length })}
              </div>
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                {Object.entries(conn.endpoints ?? {}).map(([epId, ep]) => (
                  <div key={epId} className="bound-box small">
                    <div style={{ display: 'flex', justifyContent: 'space-between', gap: 6 }}>
                      <span className="mono" style={{ fontWeight: 600 }}>
                        {ep.method} {epId}
                      </span>
                      <span className={ep.kind === 'mutation' ? 'pill pill-warn' : 'pill pill-ok'}>
                        {ep.kind}
                      </span>
                    </div>
                    <div className="mono muted" style={{ fontSize: 11 }}>
                      {ep.path}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          </div>
        );
      }

      case 'knowledge_doc': {
        const doc = pack.knowledge_docs?.[selectedNodeRef.id];
        if (!doc) {
          return <div className="notice-warn">{t('drawer.inspector.docNotFound', { id: selectedNodeRef.id })}</div>;
        }
        const permKeys = doc.required_permissions?.keys ?? [];
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-knowledge-doc">
            <div className="sub-card">
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-info">{t('drawer.inspector.governedRuleKb')}</span>
                <span className="pill mono">base_rev: {doc.base_revision ?? 0}</span>
              </div>
              <div style={{ fontWeight: 700, fontSize: 15 }}>{doc.title || doc.doc_id}</div>
              <div className="mono muted small">{doc.source_path || `knowledge/${doc.doc_id}.md`}</div>
              <div style={{ marginTop: 8 }} className="small">
                <span className={permKeys.length > 0 ? 'pill pill-ok' : 'pill pill-danger'}>
                  {permKeys.length > 0
                    ? t('drawer.inspector.docPerms', { keys: permKeys.join(', ') })
                    : t('drawer.inspector.docMissingPerms')}
                </span>
              </div>
              {(doc.anchors ?? []).length > 0 && (
                <div className="tag-list" style={{ marginTop: 8, marginBottom: 0 }}>
                  {(doc.anchors ?? []).map((a) => (
                    <span key={a} className="tag mono">
                      #{a}
                    </span>
                  ))}
                </div>
              )}
            </div>
            <div className="sub-card">
              <div className="small" style={{ fontWeight: 700, marginBottom: 6 }}>
                {t('drawer.inspector.mdPreview')}
              </div>
              <pre className="preview-code" style={{ whiteSpace: 'pre-wrap', maxHeight: 280 }}>
                {doc.content || t('drawer.inspector.emptyDoc')}
              </pre>
            </div>
          </div>
        );
      }

      case 'pack_ref': {
        const ref = (pack.pack_refs ?? []).find(
          (r) => r.pack_id === selectedNodeRef.id || r.alias === selectedNodeRef.id,
        );
        const lockedPack = ref ? depsLock?.packs?.[ref.pack_id] : depsLock?.packs?.[selectedNodeRef.id];
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-pack-ref">
            <div className="sub-card">
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-info">{t('drawer.inspector.crossPackRef')}</span>
                <span className="pill mono">{ref?.semver_range || ref?.version || 'latest'}</span>
              </div>
              <div style={{ fontWeight: 700, fontSize: 15 }}>{ref?.pack_id ?? selectedNodeRef.id}</div>
              {ref?.alias && (
                <div className="mono muted small">{t('drawer.inspector.alias')} {ref.alias}</div>
              )}
              {selectedNodeRef.exportId && (
                <div className="small" style={{ marginTop: 6 }}>
                  {t('drawer.inspector.focusedExport')} <code className="mono">{selectedNodeRef.exportId}</code>
                </div>
              )}
            </div>
            {lockedPack?.exports && (
              <div className="sub-card">
                <div className="small" style={{ fontWeight: 700, marginBottom: 6 }}>
                  {t('drawer.inspector.lockedExports', { count: Object.keys(lockedPack.exports).length })}
                </div>
                {Object.entries(lockedPack.exports).map(([eid, exp]) => (
                  <div key={eid} className="bound-box small" style={{ marginBottom: 6 }}>
                    <div className="mono" style={{ fontWeight: 600 }}>
                      {eid}
                    </div>
                    {exp.name && <div className="muted">{exp.name}</div>}
                    {exp.required_permissions?.keys && (
                      <div className="mono muted" style={{ fontSize: 11 }}>
                        perms: {exp.required_permissions.keys.join(', ')}
                      </div>
                    )}
                  </div>
                ))}
              </div>
            )}
          </div>
        );
      }

      case 'surface': {
        const surf = pack.surfaces?.[selectedNodeRef.id];
        if (!surf) {
          return <div className="notice-warn">{t('drawer.inspector.surfaceNotFound', { id: selectedNodeRef.id })}</div>;
        }
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-surface">
            <div className="sub-card">
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-info">{t('drawer.inspector.a2uiSurface')}</span>
                <span className="pill mono">v{surf.version ?? '1.0.0'}</span>
              </div>
              <div style={{ fontWeight: 700, fontSize: 15 }}>{surf.title || selectedNodeRef.id}</div>
              <div className="mono muted small">{selectedNodeRef.id}</div>
              <div className="small" style={{ marginTop: 8 }}>
                {t('drawer.inspector.rootComponent')} <code className="mono">{surf.root?.type ?? 'flat'}</code>{' '}
                {t('drawer.inspector.childrenCount', { count: surf.root?.children?.length ?? surf.components?.length ?? 0 })}
              </div>
              {surf.root?.children && (
                <div className="tag-list" style={{ marginTop: 8, marginBottom: 0 }}>
                  {surf.root.children.map((ch) => (
                    <span key={ch.id} className="tag mono">
                      {ch.type}
                    </span>
                  ))}
                </div>
              )}
              {selectedNodeRef.capabilityId && (
                <div style={{ marginTop: 10 }}>
                  <button
                    type="button"
                    className="btn-sm"
                    onClick={() => onDrillDownCapability(selectedNodeRef.capabilityId!, 'surface_guardrails')}
                  >
                    {t('drawer.inspector.editSurfaceL2')}
                  </button>
                </div>
              )}
            </div>
          </div>
        );
      }

      case 'guardrail': {
        const cap = pack.capabilities[selectedNodeRef.capabilityId];
        const rule = cap?.guardrails?.find((g) => g.id === selectedNodeRef.id);
        if (!rule) {
          return <div className="notice-warn">{t('drawer.inspector.guardrailNotFound', { id: selectedNodeRef.id })}</div>;
        }
        const docId = rule.source_doc_ref?.split('#')[0];
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-guardrail">
            <div className="sub-card">
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-danger">{t('drawer.inspector.celHardGuardrail')}</span>
                <span className="pill mono">{selectedNodeRef.capabilityId}</span>
              </div>
              <div style={{ fontWeight: 700 }}>{rule.id}</div>
              <div className="small" style={{ marginTop: 6 }}>
                {t('drawer.inspector.expression')}
                <pre className="preview-code mono">{rule.expr}</pre>
              </div>
              <div className="small" style={{ marginTop: 8 }}>
                {t('drawer.inspector.blockMessage')} {rule.message}
              </div>
              {rule.source_doc_ref && (
                <div className="small" style={{ marginTop: 8 }}>
                  {t('drawer.inspector.ruleCitation')}{' '}
                  {docId && pack.knowledge_docs?.[docId] ? (
                    <button
                      type="button"
                      className="btn-secondary btn-sm mono"
                      onClick={() => onSelectNode({ kind: 'knowledge_doc', id: docId })}
                    >
                      {rule.source_doc_ref}
                    </button>
                  ) : (
                    <code className="mono">{rule.source_doc_ref}</code>
                  )}
                </div>
              )}
              <div style={{ marginTop: 10 }}>
                <button
                  type="button"
                  className="btn-sm"
                  onClick={() => onDrillDownCapability(selectedNodeRef.capabilityId, 'surface_guardrails')}
                >
                  {t('drawer.inspector.editGuardrailL2')}
                </button>
              </div>
            </div>
          </div>
        );
      }

      case 'save_endpoint': {
        const cap = pack.capabilities[selectedNodeRef.capabilityId];
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-save-endpoint">
            <div className="sub-card">
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-warn">{t('drawer.inspector.singleWriteBadge')}</span>
                <span className="pill mono">{selectedNodeRef.capabilityId}</span>
              </div>
              <div className="mono" style={{ fontWeight: 700 }}>
                {selectedNodeRef.id}
              </div>
              <div className="small" style={{ marginTop: 6 }}>
                {t('drawer.inspector.idempotentLabel')} <strong>{cap?.idempotent ? t('common.yes') : t('drawer.inspector.idempotentNo')}</strong>
              </div>
              {cap?.business_object_key_expr && (
                <div className="small" style={{ marginTop: 4 }}>
                  {t('drawer.inspector.bizObjKey')} <code className="mono">{cap.business_object_key_expr}</code>
                </div>
              )}
              {cap?.readback_endpoint && (
                <div className="small" style={{ marginTop: 4 }}>
                  {t('drawer.inspector.readback')}{' '}
                  <code className="mono">
                    {cap.readback_endpoint.connector_id}.{cap.readback_endpoint.endpoint_id}
                  </code>
                </div>
              )}
              <div style={{ marginTop: 10 }}>
                <button
                  type="button"
                  className="btn-sm"
                  onClick={() => onDrillDownCapability(selectedNodeRef.capabilityId, 'pipeline')}
                >
                  {t('drawer.inspector.configWriteL2')}
                </button>
              </div>
            </div>
          </div>
        );
      }

      case 'handoff_edge': {
        const cap = pack.capabilities[selectedNodeRef.capabilityId];
        const edge = cap?.handoff_edges?.find(
          (e, idx) => (e.id ?? `edge_${idx}`) === selectedNodeRef.id,
        );
        if (!edge) {
          return <div className="notice-warn">{t('drawer.inspector.handoffNotFound', { id: selectedNodeRef.id })}</div>;
        }
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-handoff-edge">
            <div className="sub-card" style={{ borderColor: 'var(--warn)' }}>
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-warn">{t('drawer.inspector.handoffEdge')}</span>
                <span className="pill mono">{selectedNodeRef.capabilityId}</span>
              </div>
              <div style={{ fontWeight: 700, fontSize: 15 }}>{edge.title || edge.target}</div>
              <div className="mono small" style={{ color: '#fcd34d', marginTop: 4 }}>
                {t('drawer.inspector.target')} {edge.target}
              </div>
              {edge.when_expr && (
                <div className="small" style={{ marginTop: 8 }}>
                  {t('drawer.inspector.condition')}
                  <pre className="preview-code mono">{edge.when_expr}</pre>
                </div>
              )}
              {edge.param_mapping && Object.keys(edge.param_mapping).length > 0 && (
                <div className="small" style={{ marginTop: 8 }}>
                  {t('drawer.inspector.paramMapping')}
                  <pre className="preview-code mono">
                    {JSON.stringify(edge.param_mapping, null, 2)}
                  </pre>
                </div>
              )}
              {(edge.intent_hints ?? []).length > 0 && (
                <div className="tag-list" style={{ marginTop: 8, marginBottom: 0 }}>
                  {(edge.intent_hints ?? []).map((hint) => (
                    <span key={hint} className="tag">
                      {hint}
                    </span>
                  ))}
                </div>
              )}
            </div>
          </div>
        );
      }

      case 'export': {
        const exp = pack.exports?.[selectedNodeRef.id];
        if (!exp) {
          return <div className="notice-warn">{t('drawer.inspector.exportNotFound', { id: selectedNodeRef.id })}</div>;
        }
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-export">
            <div className="sub-card">
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-ok">{t('drawer.inspector.packExportRo')}</span>
              </div>
              <div style={{ fontWeight: 700, fontSize: 15 }}>{exp.name || selectedNodeRef.id}</div>
              <div className="mono muted small">{selectedNodeRef.id}</div>
              {exp.description && (
                <p className="small muted" style={{ marginTop: 6 }}>
                  {exp.description}
                </p>
              )}
              {exp.required_permissions?.keys && (
                <div className="small" style={{ marginTop: 6 }}>
                  {t('drawer.inspector.jointPermKeys')}{' '}
                  <code className="mono">{exp.required_permissions.keys.join(', ')}</code>
                </div>
              )}
              {exp.sample_response && (
                <pre className="preview-code mono" style={{ marginTop: 8 }}>
                  {JSON.stringify(exp.sample_response, null, 2)}
                </pre>
              )}
            </div>
          </div>
        );
      }

      case 'trigger': {
        const trig = (pack.triggers ?? []).find((tItem) => tItem.id === selectedNodeRef.id);
        if (!trig) {
          return <div className="notice-warn">{t('drawer.inspector.triggerNotFound', { id: selectedNodeRef.id })}</div>;
        }
        return (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }} data-testid="inspector-trigger">
            <div className="sub-card">
              <div className="card-header-row" style={{ marginBottom: 6 }}>
                <span className="pill pill-info">{t('drawer.inspector.proactiveTrigger')}</span>
                <span className="pill mono">{trig.type}</span>
              </div>
              <div style={{ fontWeight: 700 }}>{trig.id}</div>
              {trig.schedule && (
                <div className="small" style={{ marginTop: 4 }}>
                  Cron: <code className="mono">{trig.schedule}</code>
                </div>
              )}
              <div className="small" style={{ marginTop: 4 }}>
                {t('drawer.inspector.alertCondition')} <code className="mono">{trig.alert_condition}</code>
              </div>
              {trig.capability_id && (
                <div className="small" style={{ marginTop: 4 }}>
                  {t('drawer.inspector.targetCapability')} <code className="mono">{trig.capability_id}</code>
                </div>
              )}
              {trig.channel && (
                <div className="small" style={{ marginTop: 4 }}>
                  {t('drawer.inspector.channel')} <code className="mono">{trig.channel}</code>
                </div>
              )}
            </div>
          </div>
        );
      }

      case 'context':
      case 'entity':
        return (
          <div className="sub-card" data-testid={`inspector-${selectedNodeRef.kind}`}>
            <div className="pill pill-info" style={{ marginBottom: 6 }}>
              {selectedNodeRef.kind === 'context' ? t('drawer.inspector.contextSource') : t('drawer.inspector.businessEntity')}
            </div>
            <div className="mono" style={{ fontWeight: 700 }}>
              {selectedNodeRef.id}
            </div>
            <p className="small muted" style={{ marginTop: 6 }}>
              {selectedNodeRef.kind === 'context'
                ? t('drawer.inspector.contextDesc')
                : t('drawer.inspector.entityDesc')}
            </p>
          </div>
        );
    }
  };

  const renderDiagnosticsBody = () => (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }} data-testid="drawer-diagnostics-list">
      <div className="small muted">
        {t('drawer.diagnostics.hint')}
      </div>
      {diagnostics.length === 0 ? (
        <div className="notice-ok" data-testid="diagnostics-empty-ok">
          {t('drawer.diagnostics.emptyOk')}
        </div>
      ) : (
        diagnostics.map((err, idx) => {
          const target = parseDiagnosticTarget(err, pack);
          return (
            <button
              key={`${err.code}-${err.path}-${idx}`}
              type="button"
              data-testid={`diagnostic-item-${idx}`}
              onClick={() => onSelectDiagnostic(target)}
              className="sub-card"
              style={{
                textAlign: 'left',
                borderColor: '#991b1b',
                background: '#2a131a',
                color: 'var(--text)',
                display: 'flex',
                flexDirection: 'column',
                gap: 4,
                padding: 10,
                cursor: 'pointer',
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
                <span className="pill pill-danger mono">{err.code}</span>
                {target.capabilityId && (
                  <span className="pill pill-info mono">{target.capabilityId}</span>
                )}
              </div>
              <div className="mono small" style={{ color: '#fca5a5' }}>
                {err.path}
              </div>
              <div className="small">{err.message}</div>
            </button>
          );
        })
      )}
    </div>
  );

  return (
    <aside
      aria-label={t('drawer.aria')}
      data-testid="right-dynamic-drawer"
      data-drawer-mode={activeDrawer}
      style={{
        width: 360,
        minWidth: 320,
        maxWidth: '42vw',
        background: 'var(--surface)',
        borderLeft: '1px solid var(--border)',
        display: 'flex',
        flexDirection: 'column',
        height: 'calc(100vh - 58px)',
        position: 'sticky',
        top: 58,
      }}
    >
      {/* Mutually Exclusive Drawer Tab Strip */}
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          padding: '8px 10px',
          borderBottom: '1px solid var(--border)',
          gap: 6,
        }}
      >
        <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
          {drawerTabs.map((tab) => {
            const isActive = activeDrawer === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                data-testid={`drawer-tab-${tab.id}`}
                onClick={() => onChangeDrawer(tab.id)}
                className={isActive ? 'btn-sm' : 'btn-secondary btn-sm'}
                style={{ padding: '4px 8px', fontSize: 11 }}
              >
                {tab.label}
                {tab.id === 'diagnostics' && diagnostics.length > 0 ? ` (${diagnostics.length})` : ''}
              </button>
            );
          })}
        </div>
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="drawer-close-btn"
          onClick={() => onChangeDrawer(null)}
          aria-label={t('drawer.closeAria')}
          style={{ padding: '4px 8px', fontSize: 12 }}
        >
          ×
        </button>
      </div>

      {/* Active Drawer Content */}
      <div style={{ flex: 1, overflowY: 'auto', padding: 14 }}>
        {activeDrawer === 'inspector' && (
          <>
            {renderInspectorBody()}
            {selectedNodeRef && renderInspectorExtra && (
              <div style={{ marginTop: 12 }}>{renderInspectorExtra(selectedNodeRef, pack)}</div>
            )}
          </>
        )}

        {activeDrawer === 'diagnostics' && renderDiagnosticsBody()}

        {activeDrawer === 'ai' &&
          (renderAiDrawer ? (
            renderAiDrawer()
          ) : (
            <div className="sub-card" data-testid="drawer-ai-slot">
              <div className="pill pill-info" style={{ marginBottom: 8 }}>
                {t('drawer.ai.fallbackTitle')}
              </div>
              <p className="small muted" style={{ margin: 0 }}>
                {t('drawer.ai.fallbackDesc')}
              </p>
            </div>
          ))}

        {activeDrawer === 'git' &&
          (renderGitDrawer ? (
            renderGitDrawer()
          ) : (
            <div className="sub-card" data-testid="drawer-git-slot">
              <div className="card-header-row" style={{ marginBottom: 8 }}>
                <span className="pill pill-info">{t('drawer.git.fallbackTitle')}</span>
                <span className="pill mono">branch: {gitBranch}</span>
              </div>
              <p className="small muted" style={{ margin: 0 }}>
                {t('drawer.git.fallbackDesc')}
              </p>
            </div>
          ))}
      </div>
    </aside>
  );
};
