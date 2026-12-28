import React from 'react';
import type {
  GlobalKnowledgeDraft,
  GlobalKnowledgeImpact,
} from '../../types/workbench';

export interface KnowledgeImpactSidebarProps {
  impact?: GlobalKnowledgeImpact;
  pendingDrafts: GlobalKnowledgeDraft[];
  isAdmin: boolean;
  onApproveDraft?: (draftId: string, comment: string) => Promise<void> | void;
  onRejectDraft?: (draftId: string, comment: string) => Promise<void> | void;
}

export const KnowledgeImpactSidebar: React.FC<KnowledgeImpactSidebarProps> = ({
  impact,
  pendingDrafts,
  isAdmin,
  onApproveDraft,
  onRejectDraft,
}) => (
  <aside style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
    <section className="card" data-testid="kb-impact-sidebar">
      <h3 style={{ margin: '0 0 8px 0' }}>影响范围分析</h3>
      {!impact || impact.references.length === 0 ? (
        <div className="small muted">当前文档暂未被任何项目引用。</div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          {impact.references.map((ref) => (
            <div
              key={`${ref.pack_id}:${ref.pack_version}`}
              className="sub-card"
              data-testid={`kb-impact-ref-${ref.pack_id}`}
            >
              <div className="inline-header" style={{ marginBottom: 4 }}>
                <strong className="mono small">{ref.pack_id}</strong>
                <span className={`pill ${ref.stale ? 'pill-warn' : 'pill-ok'}`}>
                  {ref.stale
                    ? `待同步 (基线 rev.${ref.base_revision})`
                    : `最新 rev.${ref.base_revision}`}
                </span>
              </div>
              <div className="small muted mono">关联能力：{ref.capabilities.join(', ')}</div>
            </div>
          ))}
        </div>
      )}
    </section>

    <section className="card" data-testid="kb-drafts-panel">
      <h3 style={{ margin: '0 0 8px 0' }}>待审草稿队列（{pendingDrafts.length}）</h3>
      {pendingDrafts.length === 0 ? (
        <div className="small muted">暂无待审批的公司知识草稿。</div>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          {pendingDrafts.map((d) => (
            <div key={d.draft_id} className="sub-card" data-testid={`kb-draft-${d.draft_id}`}>
              <div className="small" style={{ fontWeight: 600 }}>
                {d.title} <span className="mono muted">({d.doc_id})</span>
              </div>
              <div className="small muted">
                提交人：{d.submitted_by} · 基线 rev.{d.base_revision}
              </div>
              <div className="small muted">{d.change_note}</div>
              {isAdmin && onApproveDraft && onRejectDraft ? (
                <div className="button-strip top-gap">
                  <button
                    type="button"
                    className="btn-sm"
                    data-testid={`kb-approve-draft-${d.draft_id}`}
                    onClick={() => void onApproveDraft(d.draft_id, '审批通过定版')}
                  >
                    审批发布
                  </button>
                  <button
                    type="button"
                    className="btn-danger-ghost btn-sm"
                    data-testid={`kb-reject-draft-${d.draft_id}`}
                    onClick={() => void onRejectDraft(d.draft_id, '条款需补充')}
                  >
                    驳回
                  </button>
                </div>
              ) : (
                <div className="small muted top-gap">仅企业管理员可审批定版</div>
              )}
            </div>
          ))}
        </div>
      )}
    </section>
  </aside>
);
