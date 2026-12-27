import { useCallback, useEffect, useState } from 'react';
import {
  BookOpen,
  CheckCircle2,
  History,
  KeyRound,
  Plus,
  Save,
  ShieldAlert,
} from 'lucide-react';
import type { ControlPlaneClient } from '../api/controlClient';
import type { RuleDocumentDTO, RuleDocumentRevisionDTO } from '../api/types';

interface KnowledgeBasePageProps {
  client: ControlPlaneClient;
  onDataMutated: () => void;
}

function parseCsvTags(raw: string): string[] {
  return Array.from(
    new Set(
      raw
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean),
    ),
  );
}

export function KnowledgeBasePage({ client, onDataMutated }: KnowledgeBasePageProps) {
  const [docs, setDocs] = useState<RuleDocumentDTO[]>([]);
  const [selectedDocId, setSelectedDocId] = useState<string | null>(null);
  const [revisions, setRevisions] = useState<RuleDocumentRevisionDTO[]>([]);
  const [isCreatingNew, setIsCreatingNew] = useState(false);

  const [docIdInput, setDocIdInput] = useState('');
  const [title, setTitle] = useState('');
  const [contentMd, setContentMd] = useState('');
  const [requiredPermissions, setRequiredPermissions] = useState<string[]>([]);
  const [permInput, setPermInput] = useState('');
  const [dataScopesInput, setDataScopesInput] = useState('');
  const [linkedEntitiesInput, setLinkedEntitiesInput] = useState('');
  const [linkedCapabilitiesInput, setLinkedCapabilitiesInput] = useState('');
  const [changeNote, setChangeNote] = useState('');

  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const populateEditor = useCallback((doc: RuleDocumentDTO) => {
    setIsCreatingNew(false);
    setSelectedDocId(doc.doc_id);
    setDocIdInput(doc.doc_id);
    setTitle(doc.title);
    setContentMd(doc.content_md);
    setRequiredPermissions([...doc.required_permissions]);
    setPermInput('');
    setDataScopesInput(doc.data_scopes.join(', '));
    setLinkedEntitiesInput(doc.linked_entities.join(', '));
    setLinkedCapabilitiesInput(doc.linked_capabilities.join(', '));
    setChangeNote('');
  }, []);

  const loadRevisions = useCallback(
    async (docId: string) => {
      try {
        const history = await client.listKnowledgeRevisions(docId);
        setRevisions(history);
      } catch {
        setRevisions([]);
      }
    },
    [client],
  );

  const loadDocs = useCallback(
    async (preferDocId?: string | null) => {
      setLoading(true);
      setError(null);
      try {
        const list = await client.listKnowledgeDocs();
        setDocs(list);
        const target =
          (preferDocId ? list.find((d) => d.doc_id === preferDocId) : undefined) ?? list[0] ?? null;
        if (target) {
          populateEditor(target);
          await loadRevisions(target.doc_id);
        } else {
          setSelectedDocId(null);
          setRevisions([]);
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to load Rule KB documents');
      } finally {
        setLoading(false);
      }
    },
    [client, loadRevisions, populateEditor],
  );

  useEffect(() => {
    void loadDocs(null);
  }, [loadDocs]);

  const handleSelectDoc = async (doc: RuleDocumentDTO) => {
    setError(null);
    setNotice(null);
    populateEditor(doc);
    await loadRevisions(doc.doc_id);
  };

  const handleStartNewDoc = () => {
    setIsCreatingNew(true);
    setSelectedDocId(null);
    setDocIdInput('');
    setTitle('');
    setContentMd('# New Business Rule\n\n## Section 1\n');
    setRequiredPermissions([]);
    setPermInput('');
    setDataScopesInput('');
    setLinkedEntitiesInput('');
    setLinkedCapabilitiesInput('');
    setChangeNote('Initial creation in Admin Console');
    setRevisions([]);
    setError(null);
    setNotice(null);
  };

  const handleAddPermission = () => {
    const incoming = parseCsvTags(permInput);
    if (incoming.length === 0) return;
    setRequiredPermissions((prev) => Array.from(new Set([...prev, ...incoming])));
    setPermInput('');
  };

  const handleRemovePermission = (perm: string) => {
    setRequiredPermissions((prev) => prev.filter((p) => p !== perm));
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    const targetId = docIdInput.trim();
    if (!targetId || !title.trim() || !contentMd.trim() || requiredPermissions.length === 0) {
      return;
    }

    setSaving(true);
    setError(null);
    setNotice(null);
    try {
      const saved = await client.upsertKnowledgeDoc(targetId, {
        title: title.trim(),
        content_md: contentMd,
        required_permissions: requiredPermissions,
        data_scopes: parseCsvTags(dataScopesInput),
        linked_entities: parseCsvTags(linkedEntitiesInput),
        linked_capabilities: parseCsvTags(linkedCapabilitiesInput),
        change_note: changeNote.trim() || undefined,
      });

      const updatedList = await client.listKnowledgeDocs();
      setDocs(updatedList);
      populateEditor(saved);
      await loadRevisions(saved.doc_id);
      setNotice(
        `Saved ${saved.doc_id} hot-edit revision v${saved.revision}. Pack rollbacks will not revert this document.`,
      );
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save Rule KB document');
    } finally {
      setSaving(false);
    }
  };

  if (loading && docs.length === 0) {
    return <div className="muted">Loading Governed Rule Knowledge Base...</div>;
  }

  const contentBytes = new TextEncoder().encode(contentMd).length;
  const canSave =
    Boolean(docIdInput.trim()) &&
    Boolean(title.trim()) &&
    Boolean(contentMd.trim()) &&
    requiredPermissions.length > 0 &&
    !saving;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>Governed Rule Knowledge Base</h1>
          <p className="page-subtitle">
            Independently versioned business rules &amp; SOPs with mandatory Fail-Closed{' '}
            <code>&lt;connector_id&gt;::&lt;perm_key&gt;</code> isolation. Online hot-edits take
            precedence over stale Git pack docs and remain untouched during pack code rollbacks.
          </p>
        </div>
        <button
          type="button"
          className="btn btn-primary"
          onClick={handleStartNewDoc}
          data-testid="new-kb-doc-btn"
        >
          <Plus size={15} />
          New Rule Document
        </button>
      </div>

      {error && (
        <div className="callout callout-danger" role="alert">
          <ShieldAlert size={16} />
          <div>{error}</div>
        </div>
      )}

      {notice && (
        <div className="callout callout-ok" role="status">
          <CheckCircle2 size={16} />
          <div>{notice}</div>
        </div>
      )}

      <div className="master-detail">
        {/* Left Document List */}
        <section className="card" aria-label="Rule Documents List">
          <div className="card-header">
            <h2 className="card-title">
              <BookOpen size={16} />
              Rule Documents ({docs.length})
            </h2>
          </div>
          <div className="card-body list-stack">
            {docs.length === 0 ? (
              <div className="muted">No governed rule documents yet.</div>
            ) : (
              docs.map((doc) => (
                <button
                  key={doc.doc_id}
                  type="button"
                  data-testid={`kb-doc-item-${doc.doc_id}`}
                  className={`list-item-btn ${
                    !isCreatingNew && doc.doc_id === selectedDocId ? 'selected' : ''
                  }`}
                  onClick={() => void handleSelectDoc(doc)}
                >
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      gap: 8,
                    }}
                  >
                    <strong>{doc.title}</strong>
                    <span className="badge badge-info mono">v{doc.revision}</span>
                  </div>
                  <div className="mono muted">{doc.doc_id}</div>
                  <div className="btn-row">
                    <span
                      className={`badge ${
                        doc.source === 'admin_hot_edit' ? 'badge-warn' : 'badge-neutral'
                      }`}
                    >
                      {doc.source === 'admin_hot_edit' ? 'Hot-Edited' : 'Pack Import'}
                    </span>
                    <span className="badge badge-ok">
                      {doc.required_permissions.length} perm key
                      {doc.required_permissions.length === 1 ? '' : 's'}
                    </span>
                  </div>
                </button>
              ))
            )}
          </div>
        </section>

        {/* Right Editor & Revision Timeline */}
        <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
          <section className="card" aria-label="Rule Document Editor">
            <div className="card-header">
              <h2 className="card-title">
                <BookOpen size={16} />
                {isCreatingNew
                  ? 'Create New Governed Rule Document'
                  : `Online Hot-Edit: ${selectedDocId ?? ''}`}
              </h2>
              <span
                className={`badge ${contentBytes <= 16384 ? 'badge-ok' : 'badge-warn'}`}
                title="MCP Payload Budget is 16KB"
              >
                {(contentBytes / 1024).toFixed(2)} KB / 16 KB MCP Budget
              </span>
            </div>

            <form
              className="card-body"
              style={{ display: 'flex', flexDirection: 'column', gap: 14 }}
              onSubmit={(e) => void handleSave(e)}
            >
              <div className="form-grid">
                <div className="form-field">
                  <label htmlFor="kb-doc-id-input">Document ID</label>
                  <input
                    id="kb-doc-id-input"
                    data-testid="kb-doc-id-input"
                    type="text"
                    className="input mono"
                    placeholder="e.g. rule-refund-2026"
                    value={docIdInput}
                    readOnly={!isCreatingNew}
                    onChange={(e) => setDocIdInput(e.target.value)}
                  />
                </div>
                <div className="form-field">
                  <label htmlFor="kb-title-input">Document Title</label>
                  <input
                    id="kb-title-input"
                    data-testid="kb-title-input"
                    type="text"
                    className="input"
                    placeholder="e.g. 2026 After-Sales Refund Policy"
                    value={title}
                    onChange={(e) => setTitle(e.target.value)}
                  />
                </div>
              </div>

              {/* Mandatory required_permissions tags */}
              <div className="form-field">
                <label htmlFor="kb-permission-input">
                  <KeyRound size={12} style={{ verticalAlign: 'middle', marginRight: 4 }} />
                  Required Permission Keys (<code>required_permissions</code> · Cannot Be Empty)
                </label>
                <div className="key-chip-list" data-testid="kb-permission-tags">
                  {requiredPermissions.map((perm) => (
                    <span key={perm} className="key-chip">
                      {perm}
                      <button
                        type="button"
                        className="key-chip-remove"
                        aria-label={`Remove permission ${perm}`}
                        onClick={() => handleRemovePermission(perm)}
                      >
                        ×
                      </button>
                    </span>
                  ))}
                </div>
                <div className="btn-row" style={{ marginTop: 6 }}>
                  <input
                    id="kb-permission-input"
                    data-testid="kb-permission-input"
                    type="text"
                    className="input mono"
                    style={{ flex: 1, minWidth: 220 }}
                    placeholder="e.g. mall-api::order:refund:read"
                    value={permInput}
                    onChange={(e) => setPermInput(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault();
                        handleAddPermission();
                      }
                    }}
                  />
                  <button
                    type="button"
                    className="btn"
                    data-testid="add-kb-permission-btn"
                    onClick={handleAddPermission}
                  >
                    <Plus size={14} />
                    Add Key
                  </button>
                </div>
                {requiredPermissions.length === 0 && (
                  <div
                    className="callout callout-danger"
                    style={{ marginTop: 6 }}
                    data-testid="kb-permissions-error"
                    role="alert"
                  >
                    <ShieldAlert size={15} />
                    <div>
                      At least one <code>required_permissions</code> key (
                      <code>&lt;connector_id&gt;::&lt;perm_key&gt;</code>) is required to prevent
                      unauthorized Rule KB exposure (Fail-Closed).
                    </div>
                  </div>
                )}
              </div>

              {/* Optional data_scopes, linked_entities, linked_capabilities */}
              <div className="grid-3">
                <div className="form-field">
                  <label htmlFor="kb-data-scopes-input">Optional data_scopes (CSV)</label>
                  <input
                    id="kb-data-scopes-input"
                    data-testid="kb-data-scopes-input"
                    type="text"
                    className="input mono"
                    placeholder="store_ids, legal_entities"
                    value={dataScopesInput}
                    onChange={(e) => setDataScopesInput(e.target.value)}
                  />
                </div>
                <div className="form-field">
                  <label htmlFor="kb-linked-entities-input">Optional linked_entities (CSV)</label>
                  <input
                    id="kb-linked-entities-input"
                    data-testid="kb-linked-entities-input"
                    type="text"
                    className="input mono"
                    placeholder="order, refund_ticket"
                    value={linkedEntitiesInput}
                    onChange={(e) => setLinkedEntitiesInput(e.target.value)}
                  />
                </div>
                <div className="form-field">
                  <label htmlFor="kb-linked-capabilities-input">
                    Optional linked_capabilities (CSV)
                  </label>
                  <input
                    id="kb-linked-capabilities-input"
                    data-testid="kb-linked-capabilities-input"
                    type="text"
                    className="input mono"
                    placeholder="order.refund"
                    value={linkedCapabilitiesInput}
                    onChange={(e) => setLinkedCapabilitiesInput(e.target.value)}
                  />
                </div>
              </div>

              {/* Online Markdown Editor */}
              <div className="form-field">
                <label htmlFor="kb-markdown-editor">Rule Markdown Content</label>
                <textarea
                  id="kb-markdown-editor"
                  data-testid="kb-markdown-editor"
                  className="textarea mono"
                  rows={10}
                  value={contentMd}
                  onChange={(e) => setContentMd(e.target.value)}
                />
              </div>

              <div className="form-field">
                <label htmlFor="kb-change-note-input">Audit Revision Change Note</label>
                <input
                  id="kb-change-note-input"
                  data-testid="kb-change-note-input"
                  type="text"
                  className="input"
                  placeholder="Describe why this business rule was updated online..."
                  value={changeNote}
                  onChange={(e) => setChangeNote(e.target.value)}
                />
              </div>

              <div className="btn-row">
                <button
                  type="submit"
                  className="btn btn-primary"
                  data-testid="save-kb-doc-btn"
                  disabled={!canSave}
                >
                  <Save size={15} />
                  {saving ? 'Saving Revision...' : 'Save Hot-Edit Revision'}
                </button>
              </div>
            </form>
          </section>

          {/* Audit Revision History Timeline */}
          <section className="card" aria-label="Audit Revision History Timeline">
            <div className="card-header">
              <h2 className="card-title">
                <History size={16} />
                Audit Revision History Timeline ({revisions.length})
              </h2>
              <span className="muted">Immutable audit trail decoupled from pack code releases</span>
            </div>
            <div className="card-body">
              {revisions.length === 0 ? (
                <div className="muted">No revision history recorded yet.</div>
              ) : (
                <div className="timeline-list" data-testid="kb-revision-list">
                  {revisions.map((rev) => (
                    <div
                      key={`${rev.doc_id}-v${rev.revision}`}
                      className="timeline-item"
                      data-testid={`kb-revision-${rev.revision}`}
                    >
                      <div
                        style={{
                          display: 'flex',
                          justifyContent: 'space-between',
                          alignItems: 'center',
                          gap: 8,
                          flexWrap: 'wrap',
                        }}
                      >
                        <div className="btn-row">
                          <span className="badge badge-info mono">v{rev.revision}</span>
                          <span
                            className={`badge ${
                              rev.source === 'admin_hot_edit' ? 'badge-warn' : 'badge-neutral'
                            }`}
                          >
                            {rev.source}
                          </span>
                          <strong>{rev.changed_by}</strong>
                        </div>
                        <span className="muted mono">{rev.changed_at}</span>
                      </div>
                      <div style={{ fontSize: 13 }}>{rev.change_note}</div>
                      <div className="key-chip-list">
                        {rev.required_permissions.map((perm) => (
                          <span key={perm} className="key-chip">
                            {perm}
                          </span>
                        ))}
                      </div>
                      <div className="diff-pane" style={{ marginTop: 4 }}>
                        <pre>{rev.content_md}</pre>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </section>
        </div>
      </div>
    </div>
  );
}
