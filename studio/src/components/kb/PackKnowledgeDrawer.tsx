import React, { useState } from 'react';
import type {
  BusinessPack,
  GlobalKBRef,
  KnowledgeDocSpec,
} from '../../types/packContract';
import type { GlobalKnowledgeDoc } from '../../types/workbench';

export interface PackKnowledgeDrawerProps {
  open: boolean;
  pack: BusinessPack;
  globalDocs: GlobalKnowledgeDoc[];
  onClose: () => void;
  onChangePack: (nextPack: BusinessPack) => void;
  onPromoteToGlobalKb: (doc: KnowledgeDocSpec) => Promise<void> | void;
}

export const PackKnowledgeDrawer: React.FC<PackKnowledgeDrawerProps> = ({
  open,
  pack,
  globalDocs,
  onClose,
  onChangePack,
  onPromoteToGlobalKb,
}) => {
  const [newDocId, setNewDocId] = useState('');
  const [newDocTitle, setNewDocTitle] = useState('');
  const [newDocContent, setNewDocContent] = useState('## §1 项目专属业务规范\n');
  const [newDocPerms, setNewDocPerms] = useState('order:read');
  const [promotedNotice, setPromotedNotice] = useState<string | null>(null);

  if (!open) return null;

  const packDocs = Object.values(pack.knowledge_docs ?? {});
  const globalRefs = pack.global_kb_refs ?? [];

  const handleAddPackDoc = (e: React.FormEvent) => {
    e.preventDefault();
    const id = newDocId.trim();
    if (!id) return;
    const keys = newDocPerms
      .split(/[,，]/)
      .map((s) => s.trim())
      .filter(Boolean);
    const nextDoc: KnowledgeDocSpec = {
      doc_id: id,
      title: newDocTitle.trim() || id,
      base_revision: 1,
      required_permissions: { match: 'ALL', keys },
      content: newDocContent,
      source_path: `knowledge/${id}.md`,
    };
    onChangePack({
      ...pack,
      knowledge_docs: {
        ...(pack.knowledge_docs ?? {}),
        [id]: nextDoc,
      },
    });
    setNewDocId('');
    setNewDocTitle('');
  };

  const toggleGlobalRef = (gDoc: GlobalKnowledgeDoc) => {
    const exists = globalRefs.some((r) => r.doc_id === gDoc.doc_id);
    const nextRefs: GlobalKBRef[] = exists
      ? globalRefs.filter((r) => r.doc_id !== gDoc.doc_id)
      : [
          ...globalRefs,
          {
            doc_id: gDoc.doc_id,
            base_revision: gDoc.revision,
            override_policy: gDoc.override_policy,
            linked_capabilities: Object.keys(pack.capabilities),
          },
        ];
    onChangePack({
      ...pack,
      global_kb_refs: nextRefs,
    });
  };

  const handlePromote = async (doc: KnowledgeDocSpec) => {
    await onPromoteToGlobalKb(doc);
    // Replace local exclusive copy with a global_kb_ref pointer (no redundant body copy)
    const remainingDocs = { ...(pack.knowledge_docs ?? {}) };
    delete remainingDocs[doc.doc_id];
    const nextRefs: GlobalKBRef[] = [
      ...globalRefs.filter((r) => r.doc_id !== doc.doc_id),
      {
        doc_id: doc.doc_id,
        base_revision: 1,
        override_policy: 'overridable',
        linked_capabilities: doc.linked_capabilities ?? Object.keys(pack.capabilities),
      },
    ];
    onChangePack({
      ...pack,
      knowledge_docs: remainingDocs,
      global_kb_refs: nextRefs,
    });
    setPromotedNotice(`已将「${doc.title || doc.doc_id}」一键提升为公司全局知识草稿，并切换当前项目为全局引用！`);
  };

  return (
    <div
      className="ai-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="项目专属知识库与全局引用"
      data-testid="pack-knowledge-drawer"
      onClick={onClose}
    >
      <div
        className="ai-drawer"
        style={{ width: 'min(740px, 95vw)', display: 'flex', flexDirection: 'column', gap: 14 }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 18 }}>📖 项目专属知识库 & 公司知识引用</h2>
            <div className="small muted">
              项目引用公司知识仅保存 global_kb_refs 与基线版本，不冗余拷贝正文；专属知识可一键提升至公司知识库
            </div>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            关闭
          </button>
        </div>

        {promotedNotice && (
          <div className="notice-ok" data-testid="pack-kb-promoted-notice">
            {promotedNotice}
          </div>
        )}

        {/* Section 1: Global KB References */}
        <section className="sub-card" data-testid="pack-global-kb-refs-section">
          <strong>1. 关联公司全局知识库（global_kb_refs）</strong>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6, marginTop: 8 }}>
            {globalDocs.length === 0 ? (
              <div className="small muted">所属公司暂无全局知识文档。</div>
            ) : (
              globalDocs.map((gDoc) => {
                const ref = globalRefs.find((r) => r.doc_id === gDoc.doc_id);
                const isStale = Boolean(ref && gDoc.revision > ref.base_revision);
                return (
                  <label
                    key={gDoc.doc_id}
                    className="bound-box checkbox-row"
                    style={{ justifyContent: 'space-between', cursor: 'pointer' }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      <input
                        type="checkbox"
                        data-testid={`bind-global-kb-${gDoc.doc_id}`}
                        checked={Boolean(ref)}
                        onChange={() => toggleGlobalRef(gDoc)}
                      />
                      <div>
                        <strong>{gDoc.title}</strong>{' '}
                        <span className="mono small muted">global://{gDoc.doc_id}</span>
                      </div>
                    </div>
                    <div className="button-strip">
                      <span
                        className={`pill ${gDoc.override_policy === 'locked' ? 'pill-danger' : 'pill-info'}`}
                      >
                        {gDoc.override_policy === 'locked' ? '强制红线' : '默认指引'}
                      </span>
                      {isStale && (
                        <span className="pill pill-warn">
                          已升版 rev.{ref?.base_revision} → rev.{gDoc.revision}
                        </span>
                      )}
                    </div>
                  </label>
                );
              })
            )}
          </div>
        </section>

        {/* Section 2: Project Exclusive Knowledge Docs (knowledge/*.md) */}
        <section className="sub-card" data-testid="pack-exclusive-kb-section">
          <strong>2. 项目专属知识文档（knowledge/*.md）</strong>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 8 }}>
            {packDocs.length === 0 ? (
              <div className="small muted">当前项目暂无专属知识文档。</div>
            ) : (
              packDocs.map((doc) => (
                <div
                  key={doc.doc_id}
                  className="bound-box"
                  data-testid={`pack-kb-doc-${doc.doc_id}`}
                >
                  <div className="inline-header" style={{ marginBottom: 4 }}>
                    <div>
                      <strong>{doc.title || doc.doc_id}</strong>{' '}
                      <span className="mono small muted">pack://{doc.doc_id}</span>
                    </div>
                    <button
                      type="button"
                      className="btn-sm"
                      data-testid={`promote-pack-kb-${doc.doc_id}`}
                      onClick={() => void handlePromote(doc)}
                    >
                      ⬆ 提升至公司知识库
                    </button>
                  </div>
                  <div className="small muted">
                    权限：{(doc.required_permissions?.keys ?? []).join(', ') || '未声明（阻断）'}
                  </div>
                </div>
              ))
            )}
          </div>

          <form
            onSubmit={handleAddPackDoc}
            style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 12 }}
          >
            <div className="form-grid-2">
              <input
                type="text"
                className="mono"
                data-testid="pack-kb-new-id"
                placeholder="文档 ID (如 mall-special-rules)"
                value={newDocId}
                onChange={(e) => setNewDocId(e.target.value)}
              />
              <input
                type="text"
                data-testid="pack-kb-new-title"
                placeholder="文档标题"
                value={newDocTitle}
                onChange={(e) => setNewDocTitle(e.target.value)}
              />
            </div>
            <input
              type="text"
              className="mono"
              data-testid="pack-kb-new-perms"
              placeholder="required_permissions.keys (逗号分隔)"
              value={newDocPerms}
              onChange={(e) => setNewDocPerms(e.target.value)}
            />
            <textarea
              rows={3}
              className="mono"
              data-testid="pack-kb-new-content"
              value={newDocContent}
              onChange={(e) => setNewDocContent(e.target.value)}
            />
            <button type="submit" className="btn-secondary btn-sm" data-testid="pack-kb-add-btn">
              + 新增项目专属知识文档
            </button>
          </form>
        </section>
      </div>
    </div>
  );
};
