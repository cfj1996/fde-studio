import React, { useEffect, useRef, useState } from 'react';
import type {
  FeatureDetail,
  JumpSection,
  LightingEvaluationResult,
  MapNodeView,
  NodeCallChainResponse,
  OperationLightResult,
} from '../../../types/workbench';
import { useI18n } from '../../../i18n';
import { NodeCallChainSection } from '../NodeCallChainSection';
import { FeatureOperationsSection } from '../inspector/FeatureOperationsSection';
import { PermissionKeyField } from '../inspector/PermissionKeyField';
import { KnowledgeSection } from '../inspector/KnowledgeSection';

export interface InspectorPanelProps {
  node: MapNodeView | null;
  evaluation: LightingEvaluationResult | null;
  readOnly?: boolean;
  width?: number;
  focusSection?: JumpSection | null;
  focusRequestId?: number;
  onClose: () => void;
  onUpdateNode: (patch: { title?: string; subtitle?: string }, lockFields: string[]) => Promise<void> | void;
  onMarkReviewedAndLight: () => Promise<void> | void;
  onToggleExcluded: (excluded: boolean) => Promise<void> | void;
  onJumpToFix: (section: JumpSection) => void;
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
  onOpenInEditor?: (req: { sourceId?: string; filePath: string; line?: number }) => void;
  inlineSimResult?: { ok: boolean; summary: string } | null;
}

const STATE_CLASS: Record<MapNodeView['lightState'], string> = {
  dark: 'pill',
  warm: 'pill pill-warn',
  lit: 'pill pill-ok',
  released: 'pill pill-info',
};

export const InspectorPanel: React.FC<InspectorPanelProps> = ({
  node,
  evaluation,
  readOnly = false,
  width = 360,
  focusSection = null,
  focusRequestId = 0,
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
  onOpenInEditor,
  inlineSimResult = null,
}) => {
  const { t } = useI18n();
  const [titleDraft, setTitleDraft] = useState('');
  const [subtitleDraft, setSubtitleDraft] = useState('');
  const [featureDetail, setFeatureDetail] = useState<FeatureDetail | null>(null);
  const containerRef = useRef<HTMLElement | null>(null);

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

  useEffect(() => {
    if (!focusSection || !containerRef.current) return;
    const el = containerRef.current.querySelector<HTMLElement>(
      `[data-inspector-section="${focusSection}"]`,
    );
    el?.scrollIntoView?.({ block: 'nearest' });
    if (focusSection === 'permissions') {
      const inp = el?.querySelector<HTMLInputElement>('input');
      inp?.focus();
    }
  }, [focusSection, focusRequestId, featureDetail]);

  if (!node) return null;

  const checks = evaluation?.checks ?? [];
  const blockingNonReview = checks.filter((c) => !c.passed && c.code !== 'UNREVIEWED_CHANGES');
  const canConfirm = !readOnly && !node.excluded && blockingNonReview.length === 0;
  const statusLabel = t(`ide.status.${node.lightState}`);

  const sectionBorder = (sec: JumpSection) =>
    focusSection === sec ? '1.5px solid #2563eb' : '1px solid #e2e8f0';

  return (
    <aside
      ref={containerRef}
      aria-label="属性面板"
      data-testid="node-inspector-drawer"
      style={{
        width,
        height: '100%',
        background: '#ffffff',
        color: '#0f172a',
        borderLeft: '1px solid #cbd5e1',
        display: 'flex',
        flexDirection: 'column',
        flexShrink: 0,
        overflow: 'hidden',
      }}
    >
      {/* Sticky Header + 3 Primary Actions */}
      <div
        data-testid="inspector-sticky-actions"
        style={{
          padding: '10px 12px',
          borderBottom: '1px solid #e2e8f0',
          background: '#f8fafc',
          display: 'flex',
          flexDirection: 'column',
          gap: 8,
        }}
      >
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <div style={{ minWidth: 0 }}>
            <div className="button-strip">
              <span className={STATE_CLASS[node.lightState]} data-testid="inspector-light-state">
                {statusLabel}
              </span>
              {node.lastReleasedVersion && (
                <span className="pill pill-info mono">v{node.lastReleasedVersion.replace(/^v/, '')}</span>
              )}
            </div>
            <div className="small muted mono" style={{ marginTop: 2, overflow: 'hidden', textOverflow: 'ellipsis' }}>
              {node.nodeId}
            </div>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            ×
          </button>
        </div>

        {node.level === 2 && (
          <div
            data-inspector-section="review"
            data-testid="inspector-section-review"
            data-focused={focusSection === 'review' ? 'true' : 'false'}
            style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}
          >
            <button
              type="button"
              className="btn-sm"
              data-testid="inspector-light-btn"
              disabled={!canConfirm}
              title={
                blockingNonReview.length > 0
                  ? `仍有 ${blockingNonReview.length} 项配置缺口未修复`
                  : t('ide.action.confirmReady')
              }
              onClick={() => void onMarkReviewedAndLight()}
            >
              ✓ {t('ide.action.confirmReady')}
            </button>
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="inspector-inline-simulate-btn"
              onClick={onRunInlineSimulate}
            >
              ▶ {t('ide.action.simulate')}
            </button>
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="inspector-enter-l3-btn"
              onClick={onEnterL3}
            >
              {t('ide.action.detailConfig')}
            </button>
            {!readOnly && (
              <button
                type="button"
                className="btn-secondary btn-sm"
                data-testid="inspector-toggle-dark-btn"
                onClick={() => void onToggleExcluded(!node.excluded)}
              >
                {node.excluded ? '恢复纳入' : t('ide.status.dark')}
              </button>
            )}
          </div>
        )}
      </div>

      {/* Scrollable Sections */}
      <div style={{ flex: 1, overflowY: 'auto', padding: 12, display: 'flex', flexDirection: 'column', gap: 10 }}>
        {inlineSimResult && (
          <div
            className={inlineSimResult.ok ? 'notice-ok' : 'notice-danger'}
            data-testid="inspector-inline-sim-result"
          >
            {inlineSimResult.summary}
          </div>
        )}

        <section
          className="sub-card"
          data-inspector-section="basic"
          data-testid="inspector-section-basic"
          data-focused={focusSection === 'basic' ? 'true' : 'false'}
          style={{ border: sectionBorder('basic'), display: 'flex', flexDirection: 'column', gap: 8 }}
        >
          <div className="inline-header" style={{ marginBottom: 0 }}>
            <strong>{t('ide.inspector.basic')}</strong>
            {node.lockedFields.length > 0 && (
              <span className="pill pill-warn" data-testid="inspector-locked-fields">
                🔒 {node.lockedFields.join(', ')}
              </span>
            )}
          </div>
          <label>
            <span>名称</span>
            <input
              type="text"
              disabled={readOnly}
              data-testid="inspector-title-input"
              value={titleDraft}
              onChange={(e) => setTitleDraft(e.target.value)}
            />
          </label>
          <label>
            <span>说明</span>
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
              {t('common.save')} 🔒
            </button>
          )}
        </section>

        {node.level === 2 && checks.length > 0 && (
          <section className="sub-card" data-testid="inspector-lighting-checklist">
            <div className="inline-header" style={{ marginBottom: 6 }}>
              <strong>{t('ide.inspector.problems')}</strong>
              <span className="small muted">
                {checks.filter((c) => c.passed).length} / {checks.length}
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
                    borderColor: item.passed ? '#10b981' : '#f59e0b',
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
                      {t('ide.action.fix')}
                    </button>
                  )}
                </div>
              ))}
            </div>
          </section>
        )}

        {node.level === 2 && featureDetail && onUpdatePermissionKey && (
          <div
            data-inspector-section="permissions"
            data-testid="inspector-section-permissions"
            data-focused={focusSection === 'permissions' ? 'true' : 'false'}
            style={{ borderRadius: 8, border: sectionBorder('permissions') }}
          >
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
          </div>
        )}

        {node.level === 2 && featureDetail && (
          <FeatureOperationsSection
            operations={featureDetail.operations}
            readOnly={readOnly}
            onSetOperationLight={
              onSetOperationLight
                ? async (opKey, lit) => {
                    const res = await onSetOperationLight(node.nodeId, opKey, lit);
                    if (onLoadFeatureDetail) setFeatureDetail(await onLoadFeatureDetail(node.nodeId));
                    return res;
                  }
                : undefined
            }
          />
        )}

        {node.level === 2 && featureDetail && (
          <div
            data-inspector-section="knowledge"
            data-testid="inspector-section-knowledge"
            data-focused={focusSection === 'knowledge' ? 'true' : 'false'}
            style={{ borderRadius: 8, border: sectionBorder('knowledge') }}
          >
            <KnowledgeSection items={featureDetail.knowledge} />
          </div>
        )}

        {node.level === 2 && onLoadCallChain && (
          <NodeCallChainSection
            nodeId={node.nodeId}
            onLoadCallChain={onLoadCallChain}
            onOpenInEditor={onOpenInEditor}
          />
        )}
      </div>
    </aside>
  );
};
