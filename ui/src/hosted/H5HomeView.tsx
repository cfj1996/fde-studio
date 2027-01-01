import { ArrowRight, ClipboardCheck, Sparkles } from 'lucide-react';
import type { ApprovalPlanView, PackCatalogSummary } from '@fde/a2ui-kit';

export interface H5HomeViewProps {
  pendingApprovals: ApprovalPlanView[];
  packs: PackCatalogSummary[];
  loading?: boolean;
  onOpenApproval: (approvalId: string) => void;
  onQuickAction: (packId: string, opId: string, title: string) => void;
}

const FALLBACK_SHORTCUTS = [
  { packId: 'kp-mall', opId: 'product.price.update', title: '快捷调整商品价格', subtitle: '商城业务' },
  { packId: 'kp-mall', opId: 'product.list', title: '查询在售商品', subtitle: '商城业务' },
];

export function H5HomeView({
  pendingApprovals,
  packs,
  loading = false,
  onOpenApproval,
  onQuickAction,
}: H5HomeViewProps) {
  const shortcuts: Array<{ packId: string; opId: string; title: string; subtitle: string }> = [];
  for (const pack of packs) {
    for (const op of pack.top_ops ?? []) {
      shortcuts.push({
        packId: pack.pack_id,
        opId: op.op_id,
        title: op.title || op.op_id,
        subtitle: pack.title || pack.pack_id,
      });
      if (shortcuts.length >= 6) break;
    }
    if (shortcuts.length >= 6) break;
  }
  const effectiveShortcuts = shortcuts.length > 0 ? shortcuts : FALLBACK_SHORTCUTS;

  return (
    <div className="h5-home-stack" data-testid="h5-home-view">
      <section className="h5-card" data-testid="h5-pending-approvals-section">
        <div className="h5-card-head">
          <ClipboardCheck size={17} aria-hidden="true" />
          <h2 className="h5-card-title">待我审批</h2>
          <span className="h5-pill is-warn">{pendingApprovals.length}</span>
        </div>

        {loading && pendingApprovals.length === 0 ? (
          <p className="h5-card-desc">正在加载待办审批…</p>
        ) : pendingApprovals.length === 0 ? (
          <p className="h5-card-desc" data-testid="h5-empty-approvals">
            当前暂无待您审批的业务变更单。
          </p>
        ) : (
          <ul className="h5-home-list">
            {pendingApprovals.map((item) => (
              <li key={item.approval_id}>
                <button
                  type="button"
                  className="h5-home-item-btn"
                  onClick={() => onOpenApproval(item.approval_id)}
                  data-testid={`h5-approval-item-${item.approval_id}`}
                >
                  <div>
                    <div className="h5-cand-label">
                      {item.summary_title || item.operation_title || item.operation_id}
                    </div>
                    <div className="h5-card-sub">
                      发起人：{item.initiator_name || item.initiator_user_id} · {item.pack_title || item.pack_id}
                    </div>
                  </div>
                  <ArrowRight size={15} aria-hidden="true" />
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section className="h5-card" data-testid="h5-quick-actions-section">
        <div className="h5-card-head">
          <Sparkles size={17} aria-hidden="true" />
          <h2 className="h5-card-title">我的常用快捷办理</h2>
        </div>
        <div className="h5-quick-grid">
          {effectiveShortcuts.map((sc) => (
            <button
              key={`${sc.packId}-${sc.opId}`}
              type="button"
              className="h5-quick-card"
              onClick={() => onQuickAction(sc.packId, sc.opId, sc.title)}
              data-testid={`h5-quick-action-${sc.opId}`}
            >
              <span className="h5-quick-title">{sc.title}</span>
              <span className="h5-meta-tag">{sc.subtitle}</span>
            </button>
          ))}
        </div>
      </section>
    </div>
  );
}
