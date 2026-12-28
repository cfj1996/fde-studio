import React, { useEffect, useState } from 'react';
import type {
  FeatureDetail,
  LightingCheckItem,
  LightingEvaluationResult,
  MapNodeView,
  NodeCallChainResponse,
  OperationLightResult,
} from '../../types/workbench';
import { NodeCallChainSection } from './NodeCallChainSection';
import { FeatureOperationsSection } from './inspector/FeatureOperationsSection';
import { PermissionKeyField } from './inspector/PermissionKeyField';
import { KnowledgeSection } from './inspector/KnowledgeSection';

export interface NodeInspectorDrawerProps {
  node: MapNodeView | null;
  evaluation: LightingEvaluationResult | null;
  readOnly?: boolean;
  onClose: () => void;
  onUpdateNode: (patch: { title?: string; subtitle?: string }, lockFields: string[]) => Promise<void> | void;
  onMarkReviewedAndLight: () => Promise<void> | void;
  onToggleExcluded: (excluded: boolean) => Promise<void> | void;
  onJumpToFix: (section: NonNullable<LightingCheckItem['jumpSection']>) => void;
  onEnterL3: () => void;
  onRunInlineSimulate: () => void;
  onLoadCallChain?: (nodeId: string) => Promise<NodeCallChainResponse>;
  onLoadFeatureDetail?: (nodeId: string) => Promise<FeatureDetail>;
  onUpdatePermissionKey?: (
    nodeId: string,
    permissionKey: string,
  ) => Promise<{ permissionKey: string; lockedFields: string[] }>;
  onSetOperationLight?: (
    nodeId: string,
    opKey: string,
    lit: boolean,
  ) => Promise<OperationLightResult>;
  inlineSimResult?: { ok: boolean; summary: string } | null;
}

const STATE_BADGE: Record<MapNodeView['lightState'], { text: string; cls: string }> = {
  dark: { text: '未纳入 (dark)', cls: 'pill' },
  warm: { text: '待完善 (warm)', cls: 'pill pill-warn' },
  lit: { text: '已点亮 (lit)', cls: 'pill pill-ok' },
  released: { text: '已发布 (released)', cls: 'pill pill-info' },
};

export const NodeInspectorDrawer: React.FC<NodeInspectorDrawerProps> = ({
  node,
  evaluation,
  readOnly = false,
  onClose,
  onUpdateNode,
  onMarkReviewedAndLight,
  onToggleExcluded,
  onJumpToFix,
  onEnterL3,
  onRunInlineSimulate,
  onLoadCallChain,
  onLoadFeatureDetail,
  onUpdatePermissionKey,
  onSetOperationLight,
  inlineSimResult = null,
}) => {
  const [titleDraft, setTitleDraft] = useState('');
  const [subtitleDraft, setSubtitleDraft] = useState('');
  const [featureDetail, setFeatureDetail] = useState<FeatureDetail | null>(null);

  useEffect(() => {
    setTitleDraft(node?.title ?? '');
    setSubtitleDraft(node?.subtitle ?? '');
  }, [node?.nodeId, node?.title, node?.subtitle]);

  useEffect(() => {
    if (!node || node.level !== 2 || !onLoadFeatureDetail) {
      setFeatureDetail(null);
      return;
    }
    let cancelled = false;
    void onLoadFeatureDetail(node.nodeId)
      .then((d) => {
        if (!cancelled) setFeatureDetail(d);
      })
      .catch(() => {
        if (!cancelled) setFeatureDetail(null);
      });
    return () => {
      cancelled = true;
    };
  }, [node?.nodeId, node?.level, onLoadFeatureDetail]);

  if (!node) return null;

  const badge = STATE_BADGE[node.lightState];
  const checks = evaluation?.checks ?? [];
  const blockingNonReview = checks.filter(
    (c) => !c.passed && c.code !== 'UNREVIEWED_CHANGES',
  );
  const canClickLight = !readOnly && !node.excluded && blockingNonReview.length === 0;

  return (
    <aside
      aria-label="节点轻量检查器"
      data-testid="node-inspector-drawer"
      style={{
        position: 'absolute',
        top: 60,
        right: 14,
        bottom: 62,
        width: 390,
        background: 'rgba(15, 23, 42, 0.97)',
        border: '1px solid var(--border)',
        borderRadius: 12,
        padding: 14,
        zIndex: 34,
        boxShadow: '0 20px 50px rgba(0, 0, 0, 0.6)',
        display: 'flex',
        flexDirection: 'column',
        gap: 12,
        overflowY: 'auto',
      }}
    >
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <div>
          <div className="button-strip">
            <span className={badge.cls} data-testid="inspector-light-state">
              {badge.text}
            </span>
            {node.lastReleasedVersion && (
              <span className="pill pill-info mono">v{node.lastReleasedVersion.replace(/^v/, '')}</span>
            )}
          </div>
          <div className="small muted mono" style={{ marginTop: 4 }}>
            {node.nodeId}
          </div>
        </div>
        <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
          关闭
        </button>
      </div>

      {/* Quick Properties Edit (auto-locks edited fields with 🔒) */}
      <section className="sub-card" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <strong>基础属性</strong>
          {node.lockedFields.length > 0 && (
            <span className="pill pill-warn" data-testid="inspector-locked-fields">
              🔒 已人工锁定：{node.lockedFields.join(', ')}
            </span>
          )}
        </div>
        <label>
          <span>节点名称</span>
          <input
            type="text"
            disabled={readOnly}
            data-testid="inspector-title-input"
            value={titleDraft}
            onChange={(e) => setTitleDraft(e.target.value)}
          />
        </label>
        <label>
          <span>摘要说明</span>
          <input
            type="text"
            disabled={readOnly}
            data-testid="inspector-subtitle-input"
            value={subtitleDraft}
            onChange={(e) => setSubtitleDraft(e.target.value)}
          />
        </label>
        {!readOnly && (
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="inspector-save-props-btn"
            onClick={() => {
              const locked: string[] = [];
              if (titleDraft !== node.title) locked.push('title');
              if (subtitleDraft !== (node.subtitle ?? '')) locked.push('subtitle');
              void onUpdateNode(
                { title: titleDraft.trim() || node.title, subtitle: subtitleDraft },
                locked,
              );
            }}
          >
            保存基础属性并锁定字段 🔒
          </button>
        )}
      </section>

      {/* Lighting 6-Check Checklist */}
      {node.level === 2 && (
        <section className="sub-card" data-testid="inspector-lighting-checklist">
          <div className="inline-header" style={{ marginBottom: 6 }}>
            <strong>点亮门禁校验清单（6 项）</strong>
            <span className="small muted">
              已通过 {checks.filter((c) => c.passed).length} / {checks.length}
            </span>
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            {checks.map((item) => (
              <div
                key={item.code}
                data-testid={`lighting-check-${item.code}`}
                data-passed={item.passed ? 'true' : 'false'}
                className="bound-box"
                style={{
                  padding: 8,
                  borderColor: item.passed ? '#065f46' : '#b45309',
                  display: 'flex',
                  justifyContent: 'space-between',
                  alignItems: 'flex-start',
                  gap: 8,
                }}
              >
                <div>
                  <div className="small" style={{ fontWeight: 600 }}>
                    {item.passed ? '✅' : '⚠️'} {item.label}
                  </div>
                  <div className="small muted">{item.detail}</div>
                </div>
                {!item.passed && item.jumpSection && item.jumpSection !== 'review' && (
                  <button
                    type="button"
                    className="btn-secondary btn-sm"
                    data-testid={`jump-fix-${item.code}`}
                    onClick={() => onJumpToFix(item.jumpSection!)}
                  >
                    去修复
                  </button>
                )}
              </div>
            ))}
          </div>
        </section>
      )}

      {/* Provenance Summary */}
      <section className="sub-card">
        <strong>资料溯源与来源</strong>
        <div className="small muted" style={{ marginTop: 4 }}>
          来源类型：<span className="mono">{node.origin}</span> · 关联原始事实：{node.factCount} 条 · 复核态：
          <span className="mono">{node.reviewStatus}</span>
        </div>
        {node.sourceRemovedWarning && (
          <div className="notice-danger top-gap">
            警告：该节点引用的上游资料已消失，请复核是否继续保留。
          </div>
        )}
      </section>

      {node.level === 2 && featureDetail && onUpdatePermissionKey && (
        <PermissionKeyField
          permissionKey={featureDetail.permissionKey}
          lockedFields={featureDetail.lockedFields}
          readOnly={readOnly}
          onSave={async (pk) => {
            const res = await onUpdatePermissionKey(node.nodeId, pk);
            setFeatureDetail((prev) =>
              prev ? { ...prev, permissionKey: res.permissionKey, lockedFields: res.lockedFields } : prev,
            );
            return res;
          }}
        />
      )}

      {node.level === 2 && featureDetail && (
        <FeatureOperationsSection
          operations={featureDetail.operations}
          readOnly={readOnly}
          onSetOperationLight={
            onSetOperationLight
              ? async (opKey, lit) => {
                  const res = await onSetOperationLight(node.nodeId, opKey, lit);
                  if (onLoadFeatureDetail) {
                    const fresh = await onLoadFeatureDetail(node.nodeId);
                    setFeatureDetail(fresh);
                  }
                  return res;
                }
              : undefined
          }
        />
      )}

      {node.level === 2 && featureDetail && <KnowledgeSection items={featureDetail.knowledge} />}

      {node.level === 2 && onLoadCallChain && (
        <NodeCallChainSection nodeId={node.nodeId} onLoadCallChain={onLoadCallChain} />
      )}

      {/* In-Place Single-Node Simulate */}
      {node.level === 2 && (
        <section className="sub-card">
          <div className="inline-header" style={{ marginBottom: 6 }}>
            <strong>就地单点试跑</strong>
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="inspector-inline-simulate-btn"
              onClick={onRunInlineSimulate}
            >
              ▶ 就地试跑
            </button>
          </div>
          {inlineSimResult ? (
            <div
              className={inlineSimResult.ok ? 'notice-ok' : 'notice-danger'}
              data-testid="inspector-inline-sim-result"
            >
              {inlineSimResult.summary}
            </div>
          ) : (
            <div className="small muted">使用本地仿真覆盖配置隔离执行，严禁向生产环境写入。</div>
          )}
        </section>
      )}

      {/* Primary Actions */}
      {node.level === 2 && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 'auto' }}>
          <button
            type="button"
            data-testid="inspector-light-btn"
            disabled={!canClickLight}
            title={
              blockingNonReview.length > 0
                ? `仍有 ${blockingNonReview.length} 项硬门槛未通过，需先修复后再点亮`
                : '确认人工复核并点亮该能力节点'
            }
            onClick={() => void onMarkReviewedAndLight()}
          >
            {node.lightState === 'lit' || node.lightState === 'released'
              ? '✓ 已点亮（重新确认复核）'
              : '✨ 标记已复核 / 点亮'}
          </button>

          <div className="button-strip">
            <button
              type="button"
              className="btn-secondary"
              style={{ flex: 1 }}
              data-testid="inspector-enter-l3-btn"
              onClick={onEnterL3}
            >
              进入 L3 精编
            </button>
            {!readOnly && (
              <button
                type="button"
                className="btn-secondary"
                data-testid="inspector-toggle-dark-btn"
                onClick={() => void onToggleExcluded(!node.excluded)}
              >
                {node.excluded ? '重新纳入规划' : '标记未纳入'}
              </button>
            )}
          </div>
        </div>
      )}
    </aside>
  );
};
