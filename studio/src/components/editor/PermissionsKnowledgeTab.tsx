import React, { useMemo, useState } from 'react';
import type {
  BusinessPack,
  Capability,
  HandoffEdge,
  KnowledgeDocSpec,
  PackDepsLock,
  PermissionRequirement,
} from '../../types/packContract';
import { serializeKnowledgeMarkdown } from '../../utils/packSerializer';
import {
  importOpenApiSpec,
  type ImportedConnectorEndpoints,
} from '../../utils/openapiImporter';
import { useI18n } from '../../i18n';

export interface PermissionsKnowledgeTabProps {
  pack: BusinessPack;
  capabilityId: string;
  capability: Capability;
  packDepsLock?: PackDepsLock;
  onChangeCapability: (next: Capability) => void;
  onChangeKnowledgeDocs: (next: Record<string, KnowledgeDocSpec>) => void;
  onSyncKnowledgeFromHub?: () => void | Promise<void>;
  onImportOpenApiEndpoints?: (connectorId: string, imported: ImportedConnectorEndpoints) => void;
  syncingHub?: boolean;
}

function isFederatedKeyValid(key: string): boolean {
  const parts = key.split('::');
  return parts.length === 2 && parts[0].trim().length > 0 && parts[1].trim().length > 0;
}

function extractAnchorsFromMarkdown(markdown: string): string[] {
  const anchors: string[] = [];
  const regex = /^#{2,4}\s+(.+)$/gm;
  let match: RegExpExecArray | null = regex.exec(markdown);
  while (match) {
    const slug = match[1]
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9\u4e00-\u9fa5_-]+/g, '-')
      .replace(/^-+|-+$/g, '');
    if (slug && !anchors.includes(slug)) {
      anchors.push(slug);
    }
    match = regex.exec(markdown);
  }
  return anchors;
}

export const PermissionsKnowledgeTab: React.FC<PermissionsKnowledgeTabProps> = ({
  pack,
  capabilityId,
  capability,
  packDepsLock,
  onChangeCapability,
  onChangeKnowledgeDocs,
  onSyncKnowledgeFromHub,
  onImportOpenApiEndpoints,
  syncingHub = false,
}) => {
  const { t } = useI18n();
  const connectorIds = useMemo(() => Object.keys(pack.connectors ?? {}).sort(), [pack.connectors]);
  const knowledgeDocs = pack.knowledge_docs ?? {};
  const knowledgeDocIds = useMemo(() => Object.keys(knowledgeDocs).sort(), [knowledgeDocs]);

  const [selectedConnectorForPerm, setSelectedConnectorForPerm] = useState(
    connectorIds[0] ?? 'mall-api',
  );
  const [newReqPerm, setNewReqPerm] = useState('');
  const [newApprovalPerm, setNewApprovalPerm] = useState('');
  const [newEntity, setNewEntity] = useState('');

  // Rule KB editor state
  const [selectedDocId, setSelectedDocId] = useState<string>(knowledgeDocIds[0] ?? '');
  const [newDocPermKey, setNewDocPermKey] = useState('');
  const [showFrontmatterPreview, setShowFrontmatterPreview] = useState(false);

  // OpenAPI Importer state
  const [showOpenApiImporter, setShowOpenApiImporter] = useState(false);
  const [openApiConnectorId, setOpenApiConnectorId] = useState(connectorIds[0] ?? 'mall-api');
  const [openApiText, setOpenApiText] = useState('');
  const [openApiPreview, setOpenApiPreview] = useState<ImportedConnectorEndpoints | null>(null);
  const [openApiError, setOpenApiError] = useState<string | null>(null);

  const activeDocId =
    selectedDocId && knowledgeDocs[selectedDocId] ? selectedDocId : (knowledgeDocIds[0] ?? '');
  const activeDoc = activeDocId ? knowledgeDocs[activeDocId] : undefined;

  // Candidate targets for handoff_edges: same-pack capabilities + cross-pack exports
  const handoffTargetOptions = useMemo(() => {
    const opts: Array<{ value: string; label: string }> = [];
    for (const [id, cap] of Object.entries(pack.capabilities ?? {})) {
      if (id === capabilityId) continue;
      opts.push({ value: id, label: `[Local] ${id}${cap.name ? ` — ${cap.name}` : ''}` });
    }
    for (const ref of pack.pack_refs ?? []) {
      const alias = ref.alias || ref.pack_id;
      const lockedPack = packDepsLock?.packs?.[ref.pack_id];
      if (lockedPack?.exports) {
        for (const [expId, exp] of Object.entries(lockedPack.exports)) {
          opts.push({
            value: `${alias}::${expId}`,
            label: `[Cross-Pack ${ref.pack_id}] ${alias}::${expId}${exp.name ? ` — ${exp.name}` : ''}`,
          });
        }
      }
    }
    if (packDepsLock?.exports) {
      for (const [key, exp] of Object.entries(packDepsLock.exports)) {
        const val = exp.pack_id && exp.export_id ? `${exp.pack_id}::${exp.export_id}` : key;
        if (!opts.some((o) => o.value === val)) {
          opts.push({ value: val, label: `[Cross-Pack] ${val}` });
        }
      }
    }
    return opts;
  }, [pack.capabilities, pack.pack_refs, packDepsLock, capabilityId]);

  const reqPerms: PermissionRequirement = capability.required_permissions ?? {
    match: 'ALL',
    keys: [],
  };
  const approvalPerms: PermissionRequirement = capability.approval_permissions ?? {
    match: 'ANY',
    keys: [],
  };

  const formatPermKey = (raw: string): string => {
    const trimmed = raw.trim();
    if (!trimmed) return '';
    if (trimmed.includes('::')) return trimmed;
    return `${selectedConnectorForPerm}::${trimmed}`;
  };

  const addRequiredPerm = () => {
    const formatted = formatPermKey(newReqPerm);
    if (!formatted) return;
    const keys = reqPerms.keys ?? [];
    if (keys.includes(formatted)) {
      setNewReqPerm('');
      return;
    }
    onChangeCapability({
      ...capability,
      required_permissions: {
        ...reqPerms,
        match: reqPerms.match ?? 'ALL',
        keys: [...keys, formatted],
      },
    });
    setNewReqPerm('');
  };

  const removeRequiredPerm = (key: string) => {
    onChangeCapability({
      ...capability,
      required_permissions: {
        ...reqPerms,
        keys: (reqPerms.keys ?? []).filter((k) => k !== key),
      },
    });
  };

  const addApprovalPerm = () => {
    const formatted = formatPermKey(newApprovalPerm);
    if (!formatted) return;
    const keys = approvalPerms.keys ?? [];
    if (keys.includes(formatted)) {
      setNewApprovalPerm('');
      return;
    }
    onChangeCapability({
      ...capability,
      approval_permissions: {
        ...approvalPerms,
        match: approvalPerms.match ?? 'ANY',
        keys: [...keys, formatted],
      },
    });
    setNewApprovalPerm('');
  };

  const removeApprovalPerm = (key: string) => {
    onChangeCapability({
      ...capability,
      approval_permissions: {
        ...approvalPerms,
        keys: (approvalPerms.keys ?? []).filter((k) => k !== key),
      },
    });
  };

  const addEntity = (entityRaw?: string) => {
    const cleaned = (entityRaw ?? newEntity).trim().toLowerCase();
    if (!cleaned) return;
    const current = capability.entities ?? [];
    if (current.includes(cleaned)) {
      setNewEntity('');
      return;
    }
    onChangeCapability({
      ...capability,
      entities: [...current, cleaned],
    });
    setNewEntity('');
  };

  const removeEntity = (entity: string) => {
    onChangeCapability({
      ...capability,
      entities: (capability.entities ?? []).filter((e) => e !== entity),
    });
  };

  // Handoff Edges CRUD
  const handoffEdges = capability.handoff_edges ?? [];

  const addHandoffEdge = () => {
    const nextEdge: HandoffEdge = {
      id: `handoff_${handoffEdges.length + 1}`,
      target: handoffTargetOptions[0]?.value ?? '',
      title: 'Follow-up Action',
      when_expr: 'true',
      param_mapping: { entity_id: 'output.id' },
      intent_hints: [],
      preference_weight: 0.8,
    };
    onChangeCapability({
      ...capability,
      handoff_edges: [...handoffEdges, nextEdge],
    });
  };

  const updateHandoffEdge = (idx: number, patch: Partial<HandoffEdge>) => {
    const next = handoffEdges.map((edge, i) => (i === idx ? { ...edge, ...patch } : edge));
    onChangeCapability({ ...capability, handoff_edges: next });
  };

  const removeHandoffEdge = (idx: number) => {
    onChangeCapability({
      ...capability,
      handoff_edges: handoffEdges.filter((_, i) => i !== idx),
    });
  };

  // Knowledge Docs CRUD
  const createNewKnowledgeDoc = () => {
    const idx = knowledgeDocIds.length + 1;
    const docId = `rule-${capabilityId.replace(/[^a-zA-Z0-9_-]/g, '-')}-${idx}`;
    const defaultPermKeys =
      (reqPerms.keys ?? []).length > 0
        ? [...(reqPerms.keys ?? [])]
        : [`${selectedConnectorForPerm}::rule:read`];
    const nextDoc: KnowledgeDocSpec = {
      doc_id: docId,
      title: `${capability.name ?? capabilityId} Business Rules`,
      base_revision: 1,
      required_permissions: {
        match: 'ALL',
        keys: defaultPermKeys,
      },
      linked_entities: [...(capability.entities ?? [])],
      linked_capabilities: [capabilityId],
      anchors: ['section-1'],
      content: `# ${capability.name ?? capabilityId} Rules\n\n## section-1\nDescribe governed policy thresholds and approval rules here.`,
      source_path: `knowledge/${docId}.md`,
    };
    onChangeKnowledgeDocs({
      ...knowledgeDocs,
      [docId]: nextDoc,
    });
    setSelectedDocId(docId);
  };

  const updateActiveDoc = (patch: Partial<KnowledgeDocSpec>) => {
    if (!activeDoc) return;
    const updated: KnowledgeDocSpec = { ...activeDoc, ...patch };
    if (patch.content !== undefined) {
      const extracted = extractAnchorsFromMarkdown(patch.content);
      if (extracted.length > 0) {
        updated.anchors = extracted;
      }
    }
    onChangeKnowledgeDocs({
      ...knowledgeDocs,
      [activeDoc.doc_id]: updated,
    });
  };

  const addActiveDocPerm = () => {
    if (!activeDoc) return;
    const formatted = formatPermKey(newDocPermKey);
    if (!formatted) return;
    const existing = activeDoc.required_permissions.keys ?? [];
    if (existing.includes(formatted)) {
      setNewDocPermKey('');
      return;
    }
    updateActiveDoc({
      required_permissions: {
        ...activeDoc.required_permissions,
        match: activeDoc.required_permissions.match ?? 'ALL',
        keys: [...existing, formatted],
      },
    });
    setNewDocPermKey('');
  };

  const removeActiveDocPerm = (key: string) => {
    if (!activeDoc) return;
    updateActiveDoc({
      required_permissions: {
        ...activeDoc.required_permissions,
        keys: (activeDoc.required_permissions.keys ?? []).filter((k) => k !== key),
      },
    });
  };

  const deleteActiveDoc = () => {
    if (!activeDoc) return;
    const next = { ...knowledgeDocs };
    delete next[activeDoc.doc_id];
    onChangeKnowledgeDocs(next);
    const remaining = Object.keys(next).sort();
    setSelectedDocId(remaining[0] ?? '');
  };

  const handleParseOpenApi = () => {
    setOpenApiError(null);
    try {
      const parsed = importOpenApiSpec(openApiText);
      setOpenApiPreview(parsed);
    } catch (err) {
      setOpenApiPreview(null);
      setOpenApiError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleApplyOpenApi = () => {
    if (!openApiPreview || !onImportOpenApiEndpoints) return;
    onImportOpenApiEndpoints(openApiConnectorId, openApiPreview);
    setOpenApiPreview(null);
    setOpenApiText('');
    setShowOpenApiImporter(false);
  };

  return (
    <div className="step-panel" data-testid="permissions-knowledge-tab">
      {/* Section 1: Federated Permissions */}
      <div className="card">
        <div className="card-header-row">
          <div>
            <h3>{t('perm.title')}</h3>
            <div className="muted small">
              {t('perm.desc')}
            </div>
          </div>
          <label style={{ width: 'auto', minWidth: 160 }}>
            <span className="small muted">{t('perm.connectorPrefix')}</span>
            <select
              aria-label="Permission Connector Prefix"
              value={selectedConnectorForPerm}
              onChange={(e) => setSelectedConnectorForPerm(e.target.value)}
            >
              {connectorIds.map((id) => (
                <option key={id} value={id}>
                  {id}
                </option>
              ))}
              {connectorIds.length === 0 && <option value="mall-api">mall-api</option>}
            </select>
          </label>
        </div>

        <div className="dual-view-grid">
          {/* Required Permissions */}
          <div className="sub-card">
            <div className="inline-header">
              <strong>{t('perm.requiredTitle')}</strong>
              <select
                aria-label="Required Permissions Match Mode"
                style={{ width: 96 }}
                value={reqPerms.match ?? 'ALL'}
                onChange={(e) =>
                  onChangeCapability({
                    ...capability,
                    required_permissions: {
                      ...reqPerms,
                      match: e.target.value as 'ALL' | 'ANY',
                    },
                  })
                }
              >
                <option value="ALL">ALL</option>
                <option value="ANY">ANY</option>
              </select>
            </div>
            <div className="tag-list" data-testid="required-permissions-list">
              {(reqPerms.keys ?? []).map((key) => {
                const fullKey =
                  key.includes('::') || !reqPerms.connector_id
                    ? key
                    : `${reqPerms.connector_id}::${key}`;
                const valid = isFederatedKeyValid(fullKey);
                return (
                  <span
                    key={key}
                    className={`tag mono ${valid ? '' : 'tag-approval'}`}
                    title={valid ? 'Valid federated key' : 'Missing <connector_id>:: prefix'}
                  >
                    {fullKey}
                    <button
                      type="button"
                      className="tag-remove"
                      aria-label={`Remove required permission ${key}`}
                      onClick={() => removeRequiredPerm(key)}
                    >
                      ×
                    </button>
                  </span>
                );
              })}
              {(reqPerms.keys ?? []).length === 0 && (
                <span className="inline-error">
                  {t('perm.requiredEmpty')}
                </span>
              )}
            </div>
            <div className="input-row">
              <input
                type="text"
                aria-label="Add Required Permission Key"
                placeholder={`${selectedConnectorForPerm}::order:refund`}
                value={newReqPerm}
                onChange={(e) => setNewReqPerm(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    addRequiredPerm();
                  }
                }}
              />
              <button type="button" className="btn-sm" onClick={addRequiredPerm}>
                {t('common.add')}
              </button>
            </div>
          </div>

          {/* Approval Permissions */}
          <div className="sub-card">
            <div className="inline-header">
              <strong>{t('perm.approvalTitle')}</strong>
              <select
                aria-label="Approval Permissions Match Mode"
                style={{ width: 96 }}
                value={approvalPerms.match ?? 'ANY'}
                onChange={(e) =>
                  onChangeCapability({
                    ...capability,
                    approval_permissions: {
                      ...approvalPerms,
                      match: e.target.value as 'ALL' | 'ANY',
                    },
                  })
                }
              >
                <option value="ALL">ALL</option>
                <option value="ANY">ANY</option>
              </select>
            </div>
            <div className="tag-list" data-testid="approval-permissions-list">
              {(approvalPerms.keys ?? []).map((key) => {
                const fullKey =
                  key.includes('::') || !approvalPerms.connector_id
                    ? key
                    : `${approvalPerms.connector_id}::${key}`;
                return (
                  <span key={key} className="tag tag-approval mono">
                    {fullKey}
                    <button
                      type="button"
                      className="tag-remove"
                      aria-label={`Remove approval permission ${key}`}
                      onClick={() => removeApprovalPerm(key)}
                    >
                      ×
                    </button>
                  </span>
                );
              })}
              {(approvalPerms.keys ?? []).length === 0 && (
                <span className="muted small">{t('perm.approvalEmpty')}</span>
              )}
            </div>
            <div className="input-row">
              <input
                type="text"
                aria-label="Add Approval Permission Key"
                placeholder={`${selectedConnectorForPerm}::finance:approve`}
                value={newApprovalPerm}
                onChange={(e) => setNewApprovalPerm(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    addApprovalPerm();
                  }
                }}
              />
              <button type="button" className="btn-sm btn-secondary" onClick={addApprovalPerm}>
                {t('common.add')}
              </button>
            </div>
          </div>
        </div>
      </div>

      {/* Section 2: Entities & Handoff Edges */}
      <div className="card">
        <div className="card-header-row">
          <div>
            <h3>{t('perm.handoff.title')}</h3>
            <div className="muted small">
              {t('perm.handoff.desc')}
            </div>
          </div>
          <button type="button" className="btn-sm" onClick={addHandoffEdge}>
            {t('perm.handoff.addBtn')}
          </button>
        </div>

        {/* Entities */}
        <div className="sub-card" style={{ marginBottom: 12 }}>
          <div className="inline-header">
            <strong>{t('perm.entities.title')}</strong>
            <div className="button-strip">
              {['order', 'sku', 'store', 'refund'].map((preset) => (
                <button
                  key={preset}
                  type="button"
                  className="btn-sm btn-secondary"
                  onClick={() => addEntity(preset)}
                >
                  + {preset}
                </button>
              ))}
            </div>
          </div>
          <div className="tag-list" data-testid="capability-entities-list">
            {(capability.entities ?? []).map((entity) => (
              <span key={entity} className="tag mono">
                {entity}
                <button
                  type="button"
                  className="tag-remove"
                  aria-label={`Remove entity ${entity}`}
                  onClick={() => removeEntity(entity)}
                >
                  ×
                </button>
              </span>
            ))}
          </div>
          <div className="input-row">
            <input
              type="text"
              aria-label="Add Business Entity"
              placeholder={t('perm.entities.placeholder')}
              value={newEntity}
              onChange={(e) => setNewEntity(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  addEntity();
                }
              }}
            />
            <button type="button" className="btn-sm" onClick={() => addEntity()}>
              {t('perm.entities.addBtn')}
            </button>
          </div>
        </div>

        {/* Handoff Edges List */}
        <div className="pipeline-list" data-testid="handoff-edges-list">
          {handoffEdges.length === 0 && (
            <div className="muted small">
              {t('perm.handoff.empty')}
            </div>
          )}
          {handoffEdges.map((edge, idx) => {
            const paramEntries = Object.entries(edge.param_mapping ?? {});
            return (
              <div
                key={edge.id || `edge_${idx}`}
                className="sub-card"
                data-testid={`handoff-edge-${idx}`}
              >
                <div className="inline-header">
                  <span className="pill pill-warn">{t('perm.handoff.badge', { idx: idx + 1 })}</span>
                  <button
                    type="button"
                    className="btn-sm btn-danger-ghost"
                    onClick={() => removeHandoffEdge(idx)}
                  >
                    {t('perm.handoff.removeBtn')}
                  </button>
                </div>

                <div className="form-grid-3">
                  <label>
                    <span>{t('perm.handoff.target')}</span>
                    <input
                      type="text"
                      list={`handoff-targets-${idx}`}
                      aria-label={`Handoff ${idx + 1} Target`}
                      value={edge.target}
                      placeholder="wms::wms.release_stock"
                      onChange={(e) => updateHandoffEdge(idx, { target: e.target.value })}
                    />
                    <datalist id={`handoff-targets-${idx}`}>
                      {handoffTargetOptions.map((opt) => (
                        <option key={opt.value} value={opt.value}>
                          {opt.label}
                        </option>
                      ))}
                    </datalist>
                  </label>
                  <label>
                    <span>{t('perm.handoff.displayTitle')}</span>
                    <input
                      type="text"
                      aria-label={`Handoff ${idx + 1} Title`}
                      value={edge.title ?? ''}
                      placeholder="Release Reserved Stock"
                      onChange={(e) => updateHandoffEdge(idx, { title: e.target.value })}
                    />
                  </label>
                  <label>
                    <span>{t('perm.handoff.whenExpr')}</span>
                    <input
                      type="text"
                      className="mono"
                      aria-label={`Handoff ${idx + 1} When Expr`}
                      value={edge.when_expr ?? ''}
                      placeholder="output.refundable_balance >= 0"
                      onChange={(e) => updateHandoffEdge(idx, { when_expr: e.target.value })}
                    />
                  </label>
                </div>

                <div className="form-grid-2 top-gap">
                  <div>
                    <div className="inline-header">
                      <span className="small">{t('perm.handoff.paramMapping')}</span>
                      <button
                        type="button"
                        className="btn-sm btn-secondary"
                        onClick={() => {
                          const nextMap = {
                            ...(edge.param_mapping ?? {}),
                            [`param_${paramEntries.length + 1}`]: 'output.id',
                          };
                          updateHandoffEdge(idx, { param_mapping: nextMap });
                        }}
                      >
                        {t('perm.handoff.addParam')}
                      </button>
                    </div>
                    {paramEntries.map(([pKey, pVal]) => (
                      <div key={pKey} className="input-row" style={{ marginBottom: 6 }}>
                        <input
                          type="text"
                          className="mono"
                          aria-label={`Handoff ${idx + 1} Param Key ${pKey}`}
                          value={pKey}
                          onChange={(e) => {
                            const nextMap: Record<string, string> = {};
                            for (const [k, v] of paramEntries) {
                              nextMap[k === pKey ? e.target.value : k] = v;
                            }
                            updateHandoffEdge(idx, { param_mapping: nextMap });
                          }}
                        />
                        <span className="muted">=</span>
                        <input
                          type="text"
                          className="mono"
                          aria-label={`Handoff ${idx + 1} Param Expr ${pKey}`}
                          value={pVal}
                          onChange={(e) =>
                            updateHandoffEdge(idx, {
                              param_mapping: { ...(edge.param_mapping ?? {}), [pKey]: e.target.value },
                            })
                          }
                        />
                        <button
                          type="button"
                          className="btn-sm btn-danger-ghost"
                          onClick={() => {
                            const nextMap = { ...(edge.param_mapping ?? {}) };
                            delete nextMap[pKey];
                            updateHandoffEdge(idx, { param_mapping: nextMap });
                          }}
                        >
                          ×
                        </button>
                      </div>
                    ))}
                  </div>

                  <label>
                    <span>{t('perm.handoff.intentHints')}</span>
                    <input
                      type="text"
                      aria-label={`Handoff ${idx + 1} Intent Hints`}
                      value={(edge.intent_hints ?? []).join(', ')}
                      placeholder="after_sales_clerk, inventory_ops"
                      onChange={(e) =>
                        updateHandoffEdge(idx, {
                          intent_hints: e.target.value
                            .split(',')
                            .map((s) => s.trim())
                            .filter(Boolean),
                        })
                      }
                    />
                  </label>
                </div>
              </div>
            );
          })}
        </div>
      </div>

      {/* Section 3: Governed Rule KB Markdown Editor (knowledge/*.md) */}
      <div className="card" data-testid="rule-kb-editor-card">
        <div className="card-header-row">
          <div>
            <h3>{t('perm.kb.title')}</h3>
            <div className="muted small">
              {t('perm.kb.desc')}
            </div>
          </div>
          <div className="button-strip">
            {onSyncKnowledgeFromHub && (
              <button
                type="button"
                className="btn-sm btn-secondary"
                disabled={syncingHub}
                onClick={() => void onSyncKnowledgeFromHub()}
                data-testid="sync-rule-kb-hub-btn"
              >
                {syncingHub ? t('perm.kb.syncingBtn') : t('perm.kb.syncBtn')}
              </button>
            )}
            <button type="button" className="btn-sm" onClick={createNewKnowledgeDoc}>
              {t('perm.kb.newDocBtn')}
            </button>
          </div>
        </div>

        <div className="dual-view-grid" style={{ gridTemplateColumns: '220px 1fr' }}>
          {/* Doc list */}
          <div className="sub-card">
            <strong className="small">{t('perm.kb.listTitle', { count: knowledgeDocIds.length })}</strong>
            <div className="catalog-list top-gap">
              {knowledgeDocIds.map((docId) => {
                const doc = knowledgeDocs[docId];
                const missingPerms = (doc.required_permissions?.keys ?? []).length === 0;
                return (
                  <button
                    key={docId}
                    type="button"
                    className={`stepper-btn ${activeDocId === docId ? 'active' : ''}`}
                    onClick={() => setSelectedDocId(docId)}
                  >
                    <span className="mono small">{docId}</span>
                    <span className="muted small">
                      rev {doc.base_revision ?? 1} · {missingPerms ? t('perm.kb.noPerms') : t('perm.kb.protected')}
                    </span>
                  </button>
                );
              })}
              {knowledgeDocIds.length === 0 && (
                <span className="muted small">{t('perm.kb.emptyList')}</span>
              )}
            </div>
          </div>

          {/* Active doc editor */}
          {activeDoc ? (
            <div className="sub-card" data-testid="active-rule-doc-editor">
              <div className="inline-header">
                <div className="button-strip">
                  <span className="pill pill-info mono">knowledge/{activeDoc.doc_id}.md</span>
                  <span className="pill pill-ok" data-testid="rule-doc-base-revision">
                    base_revision: {activeDoc.base_revision ?? 1}
                  </span>
                </div>
                <div className="button-strip">
                  <button
                    type="button"
                    className="btn-sm btn-secondary"
                    onClick={() => setShowFrontmatterPreview((v) => !v)}
                  >
                    {showFrontmatterPreview ? t('perm.kb.hideFrontmatter') : t('perm.kb.showFrontmatter')}
                  </button>
                  <button
                    type="button"
                    className="btn-sm btn-danger-ghost"
                    onClick={deleteActiveDoc}
                  >
                    {t('perm.kb.deleteDoc')}
                  </button>
                </div>
              </div>

              {(activeDoc.required_permissions.keys ?? []).length === 0 && (
                <div className="notice-danger" role="alert" style={{ marginBottom: 10 }}>
                  {t('perm.kb.missingPermGate', { docId: activeDoc.doc_id })}
                </div>
              )}

              <div className="form-grid-2">
                <label>
                  <span>{t('perm.kb.docTitle')}</span>
                  <input
                    type="text"
                    aria-label="Rule Doc Title"
                    value={activeDoc.title ?? ''}
                    onChange={(e) => updateActiveDoc({ title: e.target.value })}
                  />
                </label>
                <label>
                  <span>{t('perm.kb.anchors')}</span>
                  <input
                    type="text"
                    className="mono"
                    aria-label="Rule Doc Anchors"
                    value={(activeDoc.anchors ?? []).join(', ')}
                    onChange={(e) =>
                      updateActiveDoc({
                        anchors: e.target.value
                          .split(',')
                          .map((s) => s.trim())
                          .filter(Boolean),
                      })
                    }
                  />
                </label>
              </div>

              {/* Doc Required Permissions */}
              <div className="bound-box top-gap">
                <div className="inline-header">
                  <span className="small">
                    <strong>{t('perm.kb.docPermsTitle')}</strong>
                  </span>
                  <select
                    aria-label="Rule Doc Permission Match"
                    style={{ width: 92 }}
                    value={activeDoc.required_permissions.match ?? 'ALL'}
                    onChange={(e) =>
                      updateActiveDoc({
                        required_permissions: {
                          ...activeDoc.required_permissions,
                          match: e.target.value as 'ALL' | 'ANY',
                        },
                      })
                    }
                  >
                    <option value="ALL">ALL</option>
                    <option value="ANY">ANY</option>
                  </select>
                </div>
                <div className="tag-list">
                  {(activeDoc.required_permissions.keys ?? []).map((key) => (
                    <span key={key} className="tag mono">
                      {key}
                      <button
                        type="button"
                        className="tag-remove"
                        aria-label={`Remove doc permission ${key}`}
                        onClick={() => removeActiveDocPerm(key)}
                      >
                        ×
                      </button>
                    </span>
                  ))}
                </div>
                <div className="input-row">
                  <input
                    type="text"
                    aria-label="Add Rule Doc Permission Key"
                    placeholder={`${selectedConnectorForPerm}::order:refund`}
                    value={newDocPermKey}
                    onChange={(e) => setNewDocPermKey(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        addActiveDocPerm();
                      }
                    }}
                  />
                  <button type="button" className="btn-sm" onClick={addActiveDocPerm}>
                    {t('perm.kb.addPermBtn')}
                  </button>
                </div>
              </div>

              <label className="top-gap">
                <span>{t('perm.kb.bodyLabel')}</span>
                <textarea
                  rows={6}
                  className="mono code-area"
                  aria-label="Rule Doc Markdown Content"
                  value={activeDoc.content ?? ''}
                  onChange={(e) => updateActiveDoc({ content: e.target.value })}
                />
              </label>

              {showFrontmatterPreview && (
                <pre className="preview-code mono" data-testid="rule-doc-frontmatter-preview">
                  {serializeKnowledgeMarkdown(activeDoc)}
                </pre>
              )}
            </div>
          ) : (
            <div className="sub-card muted small">
              {t('perm.kb.emptyEditor')}
            </div>
          )}
        </div>
      </div>

      {/* Section 4: Deterministic OpenAPI 3 / Swagger Importer */}
      <div className="card">
        <div className="card-header-row">
          <div>
            <h3>{t('perm.openapi.title')}</h3>
            <div className="muted small">
              {t('perm.openapi.desc')}
            </div>
          </div>
          <button
            type="button"
            className="btn-sm btn-secondary"
            onClick={() => setShowOpenApiImporter((v) => !v)}
          >
            {showOpenApiImporter ? t('perm.openapi.hideBtn') : t('perm.openapi.showBtn')}
          </button>
        </div>

        {showOpenApiImporter && (
          <div className="sub-card" data-testid="openapi-importer-panel">
            <div className="form-grid-2">
              <label>
                <span>{t('perm.openapi.targetConnector')}</span>
                <select
                  aria-label="OpenAPI Target Connector"
                  value={openApiConnectorId}
                  onChange={(e) => setOpenApiConnectorId(e.target.value)}
                >
                  {connectorIds.map((id) => (
                    <option key={id} value={id}>
                      {id}
                    </option>
                  ))}
                  {connectorIds.length === 0 && <option value="mall-api">mall-api</option>}
                </select>
              </label>
              <div className="align-bottom button-strip">
                <button type="button" className="btn-sm" onClick={handleParseOpenApi}>
                  {t('perm.openapi.parseBtn')}
                </button>
                {openApiPreview && onImportOpenApiEndpoints && (
                  <button
                    type="button"
                    className="btn-sm"
                    onClick={handleApplyOpenApi}
                    data-testid="apply-openapi-btn"
                  >
                    {t('perm.openapi.applyBtn', { count: openApiPreview.endpointDetails.length })}
                  </button>
                )}
              </div>
            </div>

            <label className="top-gap">
              <span>{t('perm.openapi.specLabel')}</span>
              <textarea
                rows={6}
                className="mono code-area"
                aria-label="OpenAPI Spec Input"
                placeholder={t('perm.openapi.specPlaceholder')}
                value={openApiText}
                onChange={(e) => setOpenApiText(e.target.value)}
              />
            </label>

            {openApiError && (
              <div className="notice-danger top-gap" role="alert">
                {openApiError}
              </div>
            )}

            {openApiPreview && (
              <div className="bound-box top-gap" data-testid="openapi-preview-results">
                <div className="inline-header">
                  <strong>
                    {openApiPreview.title} ({openApiPreview.version}) · {openApiPreview.specFormat}
                  </strong>
                  <span className="pill pill-ok">
                    {t('perm.openapi.parsedCount', { count: openApiPreview.endpointDetails.length })}
                  </span>
                </div>
                {openApiPreview.endpointDetails.map((ep) => (
                  <div key={ep.id} className="action-row small mono" style={{ padding: '3px 0' }}>
                    <span>
                      <span className="op-badge">{ep.spec.method}</span>
                      {ep.spec.path} → <strong>{ep.id}</strong>
                    </span>
                    <span className={`pill ${ep.spec.kind === 'mutation' ? 'pill-warn' : 'pill-info'}`}>
                      {ep.spec.kind} · idempotent={String(Boolean(ep.spec.idempotent))}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
};
