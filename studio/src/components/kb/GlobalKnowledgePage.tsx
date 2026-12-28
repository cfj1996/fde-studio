import React, { useMemo, useState } from 'react';
import type { GlobalKBOverridePolicy } from '../../types/packContract';
import type {
  GlobalKnowledgeDoc,
  GlobalKnowledgeDraft,
  GlobalKnowledgeImpact,
  TenantProfile,
} from '../../types/workbench';
import { KnowledgeDocEditor } from './KnowledgeDocEditor';
import { KnowledgeImpactSidebar } from './KnowledgeImpactSidebar';

export interface GlobalKnowledgePageProps {
  tenant: TenantProfile;
  docs: GlobalKnowledgeDoc[];
  drafts: GlobalKnowledgeDraft[];
  impacts: Record<string, GlobalKnowledgeImpact>;
  isOffline?: boolean;
  apiError?: string | null;
  onSubmitDraft: (input: {
    doc_id: string;
    base_revision: number;
    title: string;
    category: string;
    override_policy: GlobalKBOverridePolicy;
    content: string;
    required_permissions: { connector_id?: string; match?: 'ALL' | 'ANY'; keys: string[] };
    data_scopes: string[];
    change_note: string;
  }) => Promise<void> | void;
  onDirectPublish?: (input: {
    doc_id: string;
    title: string;
    category: string;
    override_policy: GlobalKBOverridePolicy;
    content: string;
    required_permissions: { connector_id?: string; match?: 'ALL' | 'ANY'; keys: string[] };
    data_scopes: string[];
  }) => Promise<void> | void;
  onApproveDraft?: (draftId: string, comment: string) => Promise<void> | void;
  onRejectDraft?: (draftId: string, comment: string) => Promise<void> | void;
  onOpenAuth?: () => void;
}

const CATEGORIES = [
  { id: 'all', label: '全部分类' },
  { id: 'compliance', label: '合规红线' },
  { id: 'terminology', label: '业务术语' },
  { id: 'workflow', label: '通用流程' },
  { id: 'general', label: '其他规范' },
];

export const GlobalKnowledgePage: React.FC<GlobalKnowledgePageProps> = ({
  tenant,
  docs,
  drafts,
  impacts,
  isOffline = false,
  apiError = null,
  onSubmitDraft,
  onDirectPublish,
  onApproveDraft,
  onRejectDraft,
  onOpenAuth,
}) => {
  const isAdmin = tenant.role === 'tenant_admin' || tenant.role === 'operator';
  const [categoryFilter, setCategoryFilter] = useState('all');
  const [search, setSearch] = useState('');
  const [selectedDocId, setSelectedDocId] = useState<string | null>(docs[0]?.doc_id ?? null);

  const selectedDoc = useMemo(
    () => docs.find((d) => d.doc_id === selectedDocId) ?? docs[0] ?? null,
    [docs, selectedDocId],
  );

  const [docIdInput, setDocIdInput] = useState(selectedDoc?.doc_id ?? 'new-policy-doc');
  const [titleInput, setTitleInput] = useState(selectedDoc?.title ?? '');
  const [categoryInput, setCategoryInput] = useState(selectedDoc?.category ?? 'compliance');
  const [policyInput, setPolicyInput] = useState<GlobalKBOverridePolicy>(
    selectedDoc?.override_policy ?? 'overridable',
  );
  const [contentInput, setContentInput] = useState(selectedDoc?.content ?? '');
  const [permKeysText, setPermKeysText] = useState(
    (selectedDoc?.required_permissions?.keys ?? []).join(', '),
  );
  const [dataScopesText, setDataScopesText] = useState((selectedDoc?.data_scopes ?? []).join(', '));
  const [changeNote, setChangeNote] = useState('');
  const [formError, setFormError] = useState<string | null>(null);
  const [statusMessage, setStatusMessage] = useState<string | null>(null);

  const selectDoc = (doc: GlobalKnowledgeDoc) => {
    setSelectedDocId(doc.doc_id);
    setDocIdInput(doc.doc_id);
    setTitleInput(doc.title);
    setCategoryInput(doc.category);
    setPolicyInput(doc.override_policy);
    setContentInput(doc.content);
    setPermKeysText((doc.required_permissions?.keys ?? []).join(', '));
    setDataScopesText((doc.data_scopes ?? []).join(', '));
    setChangeNote('');
    setFormError(null);
  };

  const startNewDoc = () => {
    setSelectedDocId(null);
    setDocIdInput(`corp-rule-${docs.length + 1}`);
    setTitleInput('');
    setCategoryInput('compliance');
    setPolicyInput('overridable');
    setContentInput('## §1 规则说明\n');
    setPermKeysText('order:read');
    setDataScopesText('store_ids');
    setChangeNote('新建公司全局规则文档');
    setFormError(null);
  };

  const filteredDocs = useMemo(() => {
    const q = search.trim().toLowerCase();
    return docs.filter((d) => {
      if (categoryFilter !== 'all' && d.category !== categoryFilter) return false;
      if (q && !d.title.toLowerCase().includes(q) && !d.doc_id.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  }, [docs, categoryFilter, search]);

  const parsedPermKeys = permKeysText.split(/[,，\n]/).map((s) => s.trim()).filter(Boolean);
  const parsedScopes = dataScopesText.split(/[,，\n]/).map((s) => s.trim()).filter(Boolean);

  const validateEditor = (): boolean => {
    if (!docIdInput.trim() || !titleInput.trim()) {
      setFormError('文档 ID 与标题不能为空');
      return false;
    }
    if (parsedPermKeys.length === 0) {
      setFormError('KNOWLEDGE_MISSING_PERMISSIONS：必须声明至少一项 required_permissions 权限键');
      return false;
    }
    setFormError(null);
    return true;
  };

  const handleSubmitDraft = async () => {
    if (!validateEditor()) return;
    setFormError(null);
    setStatusMessage(null);
    try {
      await onSubmitDraft({
        doc_id: docIdInput.trim(),
        base_revision: selectedDoc?.revision ?? 0,
        title: titleInput.trim(),
        category: categoryInput,
        override_policy: policyInput,
        content: contentInput,
        required_permissions: { match: 'ALL', keys: parsedPermKeys },
        data_scopes: parsedScopes,
        change_note: changeNote.trim() || '提交公司知识修改草稿',
      });
      setStatusMessage('已提交公司知识草稿至企业中台，等待管理员审批定版。');
    } catch (err) {
      setFormError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleDirectPublish = async () => {
    if (!onDirectPublish || !validateEditor()) return;
    setFormError(null);
    setStatusMessage(null);
    try {
      await onDirectPublish({
        doc_id: docIdInput.trim(),
        title: titleInput.trim(),
        category: categoryInput,
        override_policy: policyInput,
        content: contentInput,
        required_permissions: { match: 'ALL', keys: parsedPermKeys },
        data_scopes: parsedScopes,
      });
      setStatusMessage('已直接定版发布并热更生效，关联项目将收到增量变更提案。');
    } catch (err) {
      setFormError(err instanceof Error ? err.message : String(err));
    }
  };

  const wrapDraftAction = (
    fn: ((id: string, comment: string) => Promise<void> | void) | undefined,
    okMsg: string,
  ) =>
    fn
      ? async (draftId: string, comment: string) => {
          setFormError(null);
          try {
            await fn(draftId, comment);
            setStatusMessage(okMsg);
          } catch (err) {
            setFormError(err instanceof Error ? err.message : String(err));
          }
        }
      : undefined;

  const activeImpact = selectedDoc ? impacts[selectedDoc.doc_id] : undefined;
  const pendingDrafts = drafts.filter((d) => d.status === 'pending');

  return (
    <div data-testid="global-knowledge-page" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="card-header-row" style={{ marginBottom: 0 }}>
        <div>
          <h1 style={{ margin: 0, fontSize: 22 }}>公司知识库 · {tenant.tenantName}</h1>
          <div className="small muted">
            跨项目复用的企业级通用规则、业务术语与合规红线（当前角色：
            <span className="mono">{tenant.role ?? 'fde_developer'}</span>）
          </div>
        </div>
        <div className="button-strip">
          <span className={`pill ${isAdmin ? 'pill-ok' : 'pill-info'}`} data-testid="kb-role-badge">
            {isAdmin ? '管理员 · 可直接定版发布与审批草稿' : 'FDE 开发者 · 仅可提交草稿待管理员审批'}
          </span>
          <button type="button" className="btn-sm" data-testid="kb-new-doc-btn" onClick={startNewDoc}>
            + 新建公司规则文档
          </button>
        </div>
      </div>

      {isOffline && (
        <div className="notice-warn" role="status" data-testid="kb-offline-banner">
          离线快照只读模式：当前展示本地缓存快照，提交草稿或定版发布需先登录企业中台。
          {onOpenAuth && (
            <button type="button" className="btn-sm" style={{ marginLeft: 10 }} onClick={onOpenAuth}>
              立即登录
            </button>
          )}
        </div>
      )}

      <div
        style={{
          display: 'grid',
          gridTemplateColumns: '260px minmax(0, 1fr) 300px',
          gap: 16,
          alignItems: 'start',
        }}
      >
        <section className="card" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <input
            type="text"
            aria-label="搜索公司知识文档"
            data-testid="kb-search-input"
            placeholder="搜索文档标题或 ID..."
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          <div className="button-strip">
            {CATEGORIES.map((cat) => (
              <button
                key={cat.id}
                type="button"
                className={categoryFilter === cat.id ? 'btn-sm' : 'btn-secondary btn-sm'}
                onClick={() => setCategoryFilter(cat.id)}
              >
                {cat.label}
              </button>
            ))}
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            {filteredDocs.map((doc) => (
              <button
                key={doc.doc_id}
                type="button"
                data-testid={`kb-doc-item-${doc.doc_id}`}
                className={selectedDoc?.doc_id === doc.doc_id ? '' : 'btn-secondary'}
                onClick={() => selectDoc(doc)}
                style={{ textAlign: 'left', display: 'flex', flexDirection: 'column', gap: 4 }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', gap: 6 }}>
                  <strong>{doc.title}</strong>
                  <span className="mono small">rev.{doc.revision}</span>
                </div>
                <div className="button-strip">
                  <span
                    className={`pill ${doc.override_policy === 'locked' ? 'pill-danger' : 'pill-info'}`}
                    style={{ fontSize: 10 }}
                  >
                    {doc.override_policy === 'locked' ? '强制红线 (locked)' : '默认指引 (overridable)'}
                  </span>
                </div>
              </button>
            ))}
          </div>
        </section>

        <KnowledgeDocEditor
          docId={docIdInput}
          title={titleInput}
          category={categoryInput}
          overridePolicy={policyInput}
          content={contentInput}
          permKeysText={permKeysText}
          dataScopesText={dataScopesText}
          changeNote={changeNote}
          isAdmin={isAdmin}
          isOffline={isOffline}
          errorMessage={formError || apiError}
          statusMessage={statusMessage}
          onDocIdChange={setDocIdInput}
          onTitleChange={setTitleInput}
          onCategoryChange={setCategoryInput}
          onOverridePolicyChange={setPolicyInput}
          onContentChange={setContentInput}
          onPermKeysChange={setPermKeysText}
          onDataScopesChange={setDataScopesText}
          onChangeNoteChange={setChangeNote}
          onSubmitDraft={() => void handleSubmitDraft()}
          onDirectPublish={onDirectPublish ? () => void handleDirectPublish() : undefined}
        />

        <KnowledgeImpactSidebar
          impact={activeImpact}
          pendingDrafts={pendingDrafts}
          isAdmin={isAdmin}
          onApproveDraft={wrapDraftAction(onApproveDraft, '已审批发布该知识草稿。')}
          onRejectDraft={wrapDraftAction(onRejectDraft, '已驳回该知识草稿。')}
        />
      </div>
    </div>
  );
};
