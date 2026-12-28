import React, { useMemo, useRef, useState } from 'react';
import {
  AlertOctagon,
  AtSign,
  CheckCircle2,
  Maximize2,
  Minimize2,
  PanelRightClose,
  PanelRightOpen,
  RefreshCw,
  RotateCcw,
  Send,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Upload,
} from 'lucide-react';
import { countWorkspaceDirtyFields } from '../data/demoData';
import { useI18n } from '../i18n';
import type {
  AssetRef,
  AssistantMessage,
  CrossWorkspaceRef,
  SseConnectionState,
  WorkspaceTab,
} from '../types/workbench';

export interface WorkspaceCopilotViewProps {
  workspaces: WorkspaceTab[];
  activeWorkspaceId: string;
  workspaceThreads: Record<string, AssistantMessage[]>;
  sseState: SseConnectionState;
  lastEventId: string;
  onSelectWorkspace: (workspaceId: string) => void;
  onDirectEditSku: (
    workspaceId: string,
    skuId: string,
    patch: { salePrice?: number; suggestedQty?: number },
  ) => Promise<void>;
  onResetDraft: (workspaceId: string) => Promise<void>;
  onUploadR1Asset: (workspaceId: string, file: File) => Promise<AssetRef>;
  onStageForApproval: (workspaceId: string) => Promise<void>;
  onSendWorkspaceMessage: (params: {
    workspaceId: string;
    content: string;
    crossWorkspaceRefs: CrossWorkspaceRef[];
    simulateDropReconnect?: boolean;
  }) => Promise<void>;
}

export function WorkspaceCopilotView({
  workspaces,
  activeWorkspaceId,
  workspaceThreads,
  sseState,
  lastEventId,
  onSelectWorkspace,
  onDirectEditSku,
  onResetDraft,
  onUploadR1Asset,
  onStageForApproval,
  onSendWorkspaceMessage,
}: WorkspaceCopilotViewProps) {
  const { t } = useI18n();
  const [copilotCollapsed, setCopilotCollapsed] = useState(false);
  const [mobileFullscreenDrawer, setMobileFullscreenDrawer] = useState(false);
  const [copilotInput, setCopilotInput] = useState('');
  const [selectedCrossRefIds, setSelectedCrossRefIds] = useState<string[]>([]);
  const [showRefPicker, setShowRefPicker] = useState(false);
  const [statusNotice, setStatusNotice] = useState<string | null>(null);
  const [errorNotice, setErrorNotice] = useState<string | null>(null);
  const [isStreaming, setIsStreaming] = useState(false);
  const r1FileInputRef = useRef<HTMLInputElement | null>(null);

  const activeWorkspace = useMemo(
    () => workspaces.find((w) => w.workspaceId === activeWorkspaceId) ?? workspaces[0],
    [workspaces, activeWorkspaceId],
  );

  const otherWorkspaces = useMemo(
    () => workspaces.filter((w) => w.workspaceId !== activeWorkspace?.workspaceId),
    [workspaces, activeWorkspace],
  );

  const activeMessages = activeWorkspace
    ? workspaceThreads[activeWorkspace.workspaceId] ?? []
    : [];

  if (!activeWorkspace) {
    return <div className="wb-card">{t('workspace.empty')}</div>;
  }

  const hardBlockedRules = activeWorkspace.guardrails.filter(
    (g) => g.severity === 'hard_block' && !g.passed,
  );
  const warningRules = activeWorkspace.guardrails.filter((g) => g.severity === 'warning');
  const violatedSkuSet = new Set(
    hardBlockedRules.flatMap((g) => g.violatingSkuIds ?? []),
  );

  const diffs = activeWorkspace.items.flatMap((item) => {
    const entries: Array<{
      key: string;
      skuId: string;
      skuName: string;
      field: string;
      before: string;
      after: string;
    }> = [];
    if (item.salePrice !== item.originalSalePrice) {
      entries.push({
        key: `${item.skuId}-price`,
        skuId: item.skuId,
        skuName: item.skuName,
        field: t('workspace.diff.fieldPrice'),
        before: `¥${item.originalSalePrice.toFixed(2)}`,
        after: `¥${item.salePrice.toFixed(2)}`,
      });
    }
    if (item.suggestedQty !== item.originalSuggestedQty) {
      entries.push({
        key: `${item.skuId}-qty`,
        skuId: item.skuId,
        skuName: item.skuName,
        field: t('workspace.diff.fieldQty'),
        before: t('common.units.pieces', { count: item.originalSuggestedQty }),
        after: t('common.units.pieces', { count: item.suggestedQty }),
      });
    }
    return entries;
  });

  function toggleCrossRef(workspaceId: string) {
    setSelectedCrossRefIds((prev) =>
      prev.includes(workspaceId) ? prev.filter((id) => id !== workspaceId) : [...prev, workspaceId],
    );
  }

  async function handleR1FileChange(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    setErrorNotice(null);
    try {
      const ref = await onUploadR1Asset(activeWorkspace.workspaceId, file);
      setStatusNotice(
        t('workspace.r1UploadSuccess', {
          name: ref.fileName ?? ref.assetId,
          objectKey: ref.objectKey,
        }),
      );
    } catch (err) {
      setErrorNotice(err instanceof Error ? err.message : t('workspace.r1UploadError'));
    } finally {
      e.target.value = '';
    }
  }

  async function handleStageSubmit() {
    setErrorNotice(null);
    try {
      await onStageForApproval(activeWorkspace.workspaceId);
      setStatusNotice(t('workspace.stageSuccess', { route: activeWorkspace.approverRoute }));
    } catch (err) {
      setErrorNotice(err instanceof Error ? err.message : t('workspace.stageError'));
    }
  }

  async function handleSendCopilot(simulateDropReconnect = false) {
    const trimmed = copilotInput.trim();
    if (!trimmed || isStreaming) return;
    setErrorNotice(null);
    setIsStreaming(true);

    const crossRefs: CrossWorkspaceRef[] = otherWorkspaces
      .filter((ws) => selectedCrossRefIds.includes(ws.workspaceId))
      .map((ws) => ({
        workspaceId: ws.workspaceId,
        title: ws.title,
        namespace: ws.namespace,
        summary: ws.summary,
        dirtyCount: countWorkspaceDirtyFields(ws),
        status: ws.status,
      }));

    try {
      await onSendWorkspaceMessage({
        workspaceId: activeWorkspace.workspaceId,
        content: trimmed,
        crossWorkspaceRefs: crossRefs,
        simulateDropReconnect,
      });
      setCopilotInput('');
    } catch (err) {
      setErrorNotice(err instanceof Error ? err.message : t('workspace.copilotSendError'));
    } finally {
      setIsStreaming(false);
    }
  }

  const sseLabel =
    sseState === 'streaming'
      ? t('workspace.copilot.sseStreaming')
      : sseState === 'reconnecting'
        ? t('workspace.copilot.sseReconnecting')
        : sseState === 'caught_up'
          ? t('workspace.copilot.sseCaughtUp')
          : t('workspace.copilot.sseIdle');

  return (
    <div className="wb-stack" data-testid="workspace-copilot-view">
      {/* Multi-Tab Workspace Switcher + 70/30 Controls */}
      <div className="wb-row-between">
        <div className="wb-tabs" role="tablist" aria-label={t('workspace.tabsAria')}>
          {workspaces.map((ws) => {
            const selected = ws.workspaceId === activeWorkspace.workspaceId;
            return (
              <button
                key={ws.workspaceId}
                type="button"
                role="tab"
                aria-selected={selected}
                className="wb-tab"
                data-testid={`ws-tab-${ws.workspaceId}`}
                onClick={() => {
                  onSelectWorkspace(ws.workspaceId);
                  setSelectedCrossRefIds((prev) => prev.filter((id) => id !== ws.workspaceId));
                }}
              >
                <span>{ws.title}</span>
                <span className="wb-badge wb-badge-neutral">v{ws.version}</span>
              </button>
            );
          })}
        </div>

        <div className="wb-row">
          <button
            type="button"
            className="wb-btn wb-btn-sm"
            onClick={() => setMobileFullscreenDrawer((v) => !v)}
            aria-label={t('workspace.toggleFullscreenAria')}
          >
            {mobileFullscreenDrawer ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
            {mobileFullscreenDrawer ? t('workspace.exitFullscreen') : t('workspace.enterFullscreen')}
          </button>
          <button
            type="button"
            className="wb-btn wb-btn-sm"
            onClick={() => setCopilotCollapsed((v) => !v)}
            aria-label={
              copilotCollapsed
                ? t('workspace.expandCopilotAria')
                : t('workspace.collapseCopilotAria')
            }
            data-testid="toggle-copilot-btn"
          >
            {copilotCollapsed ? <PanelRightOpen size={14} /> : <PanelRightClose size={14} />}
            {copilotCollapsed ? t('workspace.expandCopilot') : t('workspace.collapseCopilot')}
          </button>
        </div>
      </div>

      {/* Main 70% Collaborative Workspace + 30% Companion Copilot Split */}
      <div
        className="wb-split-70-30"
        data-testid="workspace-70-30-layout"
        data-copilot-collapsed={copilotCollapsed ? 'true' : 'false'}
      >
        {/* LEFT 70%: Main Collaborative Workspace */}
        <section
          className="wb-workspace-pane wb-workspace-drawer"
          data-mobile-fullscreen={mobileFullscreenDrawer ? 'true' : 'false'}
          data-testid="main-workspace-70"
          aria-label={t('workspace.mainAria')}
        >
          {mobileFullscreenDrawer && (
            <div
              className="wb-banner wb-banner-info"
              data-testid="fullscreen-drawer-bar"
            >
              <strong>{t('workspace.fullscreenBanner', { title: activeWorkspace.title })}</strong>
              <button
                type="button"
                className="wb-btn wb-btn-primary wb-btn-sm"
                data-testid="exit-fullscreen-drawer-btn"
                onClick={() => setMobileFullscreenDrawer(false)}
              >
                <Minimize2 size={14} />
                {t('workspace.exitFullscreen')}
              </button>
            </div>
          )}

          {/* Workspace Metadata Header */}
          <div className="wb-card">
            <div className="wb-row-between">
              <div>
                <div className="wb-row">
                  <h2 className="wb-card-title">{activeWorkspace.title}</h2>
                  <span className="wb-badge wb-badge-info">{t('workspace.localEditBadge')}</span>
                </div>
                <div className="wb-mono wb-muted" style={{ marginTop: 4 }}>
                  {t('workspace.metaLine', {
                    workspaceId: activeWorkspace.workspaceId,
                    packId: activeWorkspace.packId,
                    packVersion: activeWorkspace.packVersion,
                    surfaceVersion: activeWorkspace.surfaceVersion,
                    version: activeWorkspace.version,
                  })}
                </div>
              </div>
              <div className="wb-row">
                <button
                  type="button"
                  className="wb-btn wb-btn-sm"
                  onClick={() => onResetDraft(activeWorkspace.workspaceId)}
                >
                  <RotateCcw size={13} />
                  {t('workspace.resetDraftBtn')}
                </button>
                <button
                  type="button"
                  className="wb-btn wb-btn-primary wb-btn-sm"
                  disabled={hardBlockedRules.length > 0}
                  onClick={handleStageSubmit}
                  data-testid="submit-approval-btn"
                >
                  <CheckCircle2 size={14} />
                  {t('workspace.submitApprovalBtn')}
                </button>
              </div>
            </div>
          </div>

          {/* Deterministic CEL Guardrail Banner */}
          {hardBlockedRules.length > 0 ? (
            <div
              className="wb-banner wb-banner-danger"
              role="alert"
              data-testid="cel-guardrail-banner"
            >
              <div>
                <div className="wb-row">
                  <AlertOctagon size={16} />
                  <strong>{t('workspace.guardrailBlockedTitle')}</strong>
                </div>
                {hardBlockedRules.map((rule) => (
                  <div key={rule.ruleId} style={{ marginTop: 4 }}>
                    <div>{rule.message}</div>
                    <div className="wb-mono" style={{ opacity: 0.85 }}>
                      CEL: {rule.celExpr}
                    </div>
                  </div>
                ))}
              </div>
              <span className="wb-badge wb-badge-danger">{t('workspace.guardrailHardBlock')}</span>
            </div>
          ) : (
            <div className="wb-banner wb-banner-success" data-testid="cel-guardrail-banner">
              <div>
                <div className="wb-row">
                  <ShieldCheck size={16} />
                  <strong>{t('workspace.guardrailPassedTitle')}</strong>
                </div>
                <div className="wb-mono" style={{ marginTop: 3 }}>
                  {activeWorkspace.guardrails[0]?.celExpr}
                </div>
              </div>
              <span className="wb-badge wb-badge-success">{t('workspace.guardrailPass')}</span>
            </div>
          )}

          {warningRules.map((warn) => (
            <div key={warn.ruleId} className="wb-banner wb-banner-warning">
              <div className="wb-row">
                <ShieldAlert size={15} />
                <span>{warn.message}</span>
              </div>
              <span className="wb-badge wb-badge-warning">{t('workspace.approvalRouteHint')}</span>
            </div>
          ))}

          {statusNotice && <div className="wb-banner wb-banner-info">{statusNotice}</div>}
          {errorNotice && (
            <div className="wb-banner wb-banner-danger" role="alert">
              {errorNotice}
            </div>
          )}

          {/* Direct Click-Edit SKU Table */}
          <div className="wb-card">
            <div className="wb-card-header">
              <h3 className="wb-card-title">{t('workspace.table.title')}</h3>
              <span className="wb-muted">{t('workspace.table.hint')}</span>
            </div>
            <div className="wb-table-wrap">
              <table className="wb-table">
                <thead>
                  <tr>
                    <th>{t('workspace.table.colSku')}</th>
                    <th>{t('workspace.table.colStock')}</th>
                    <th>{t('workspace.table.colCost')}</th>
                    <th>{t('workspace.table.colFloor')}</th>
                    <th>{t('workspace.table.colOrigPrice')}</th>
                    <th>{t('workspace.table.colSalePrice')}</th>
                    <th>{t('workspace.table.colQty')}</th>
                  </tr>
                </thead>
                <tbody>
                  {activeWorkspace.items.map((item) => {
                    const costFloor = Number((item.costPrice * 0.8).toFixed(2));
                    const isViolated = violatedSkuSet.has(item.skuId);
                    const isDirty =
                      item.salePrice !== item.originalSalePrice ||
                      item.suggestedQty !== item.originalSuggestedQty;
                    return (
                      <tr
                        key={item.skuId}
                        data-violated={isViolated ? 'true' : 'false'}
                        data-dirty={isDirty ? 'true' : 'false'}
                      >
                        <td>
                          <div style={{ fontWeight: 600 }}>{item.skuName}</div>
                          <div className="wb-mono wb-muted">
                            {item.skuId}
                            {item.slotCode ? ` · ${item.slotCode}` : ''}
                          </div>
                        </td>
                        <td>
                          <div>{t('common.units.pieces', { count: item.currentStock })}</div>
                          {item.daysToExpiry !== undefined && (
                            <span className="wb-badge wb-badge-warning">
                              {t('common.units.daysExpiry', { count: item.daysToExpiry })}
                            </span>
                          )}
                        </td>
                        <td>¥{item.costPrice.toFixed(2)}</td>
                        <td className="wb-mono">≥ ¥{costFloor.toFixed(2)}</td>
                        <td className="wb-muted">¥{item.originalSalePrice.toFixed(2)}</td>
                        <td>
                          <input
                            type="number"
                            step="0.5"
                            aria-label={t('workspace.table.salePriceAria', { skuId: item.skuId })}
                            className="wb-input wb-input-compact"
                            value={item.salePrice}
                            onChange={(e) => {
                              const next = Number(e.target.value);
                              if (!Number.isNaN(next)) {
                                void onDirectEditSku(activeWorkspace.workspaceId, item.skuId, {
                                  salePrice: next,
                                });
                              }
                            }}
                          />
                        </td>
                        <td>
                          <input
                            type="number"
                            step="5"
                            aria-label={t('workspace.table.qtyAria', { skuId: item.skuId })}
                            className="wb-input wb-input-compact"
                            value={item.suggestedQty}
                            onChange={(e) => {
                              const next = Number(e.target.value);
                              if (!Number.isNaN(next)) {
                                void onDirectEditSku(activeWorkspace.workspaceId, item.skuId, {
                                  suggestedQty: next,
                                });
                              }
                            }}
                          />
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </div>

          {/* Diff Preview + R1 Direct-to-OSS Uploader */}
          <div className="wb-grid-2">
            <div className="wb-card" data-testid="diff-preview-panel">
              <div className="wb-card-header">
                <h3 className="wb-card-title">{t('workspace.diff.title')}</h3>
                <span className="wb-badge wb-badge-info">
                  {t('common.units.items', { count: diffs.length })}
                </span>
              </div>
              {diffs.length === 0 ? (
                <div className="wb-muted">{t('workspace.diff.empty')}</div>
              ) : (
                <div className="wb-item-list">
                  {diffs.map((d) => (
                    <div key={d.key} className="wb-row-between" style={{ fontSize: 12.5 }}>
                      <span>
                        <strong>{d.skuName}</strong> · {d.field}
                      </span>
                      <span className="wb-mono">
                        <span className="wb-muted">{d.before}</span> →{' '}
                        <strong style={{ color: 'var(--primary)' }}>{d.after}</strong>
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>

            <div className="wb-card" data-testid="r1-oss-uploader">
              <div className="wb-card-header">
                <h3 className="wb-card-title">{t('workspace.r1.title')}</h3>
                <button
                  type="button"
                  className="wb-btn wb-btn-sm"
                  onClick={() => r1FileInputRef.current?.click()}
                >
                  <Upload size={13} />
                  {t('workspace.r1.uploadBtn')}
                </button>
                <input
                  ref={r1FileInputRef}
                  type="file"
                  accept="image/*"
                  style={{ display: 'none' }}
                  data-testid="r1-oss-file-input"
                  onChange={handleR1FileChange}
                />
              </div>
              <div className="wb-muted" style={{ marginBottom: 8 }}>
                {t('workspace.r1.desc')}
              </div>
              {activeWorkspace.assets.length === 0 ? (
                <div className="wb-muted">{t('workspace.r1.empty')}</div>
              ) : (
                <div className="wb-item-list">
                  {activeWorkspace.assets.map((ref) => (
                    <div key={ref.assetId} className="wb-list-tile" style={{ padding: '8px 10px' }}>
                      <div className="wb-row-between">
                        <strong style={{ fontSize: 12.5 }}>{ref.fileName ?? ref.assetId}</strong>
                        <span className="wb-badge wb-badge-success">{ref.mode}</span>
                      </div>
                      <div className="wb-mono wb-muted">{ref.objectKey}</div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        </section>

        {/* RIGHT 30%: Collapsible Companion Business Assistant Copilot */}
        {!copilotCollapsed && (
          <aside
            className="wb-copilot-pane"
            data-testid="companion-copilot-30"
            aria-label={t('workspace.copilot.aria')}
          >
            <div className="wb-copilot-header">
              <div className="wb-row-between">
                <span className="wb-row" style={{ gap: 6 }}>
                  <Sparkles size={15} color="#1d4ed8" />
                  <strong style={{ fontSize: 14 }}>{t('workspace.copilot.title')}</strong>
                </span>
                <span className="wb-badge wb-badge-neutral">{t('workspace.copilot.badge')}</span>
              </div>

              {/* Explicit per-workspace context isolation badge */}
              <div className="wb-row" style={{ gap: 6 }}>
                <span
                  className="wb-badge wb-badge-info"
                  data-testid="workspace-isolation-badge"
                >
                  {t('workspace.copilot.isolationBadge', {
                    workspaceId: activeWorkspace.workspaceId,
                  })}
                </span>
              </div>
              <div className="wb-muted">
                {t('workspace.copilot.isolationDescPrefix')}{' '}
                <span className="wb-mono">{activeWorkspace.namespace}</span>{' '}
                {t('workspace.copilot.isolationDescSuffix')}
              </div>

              {/* SSE Streaming & Last-Event-ID Reconnect Status */}
              <div className="wb-row-between">
                <span className="wb-badge wb-badge-neutral" data-testid="copilot-sse-status">
                  {t('workspace.copilot.ssePrefix', { state: sseLabel })}
                  {lastEventId ? ` · Last-Event-ID #${lastEventId}` : ''}
                </span>
              </div>
            </div>

            {/* Isolated Workspace Message Thread */}
            <div className="wb-copilot-messages" data-testid="copilot-messages">
              {activeMessages.map((msg) => (
                <div
                  key={msg.id}
                  className={`wb-msg ${msg.role === 'user' ? 'wb-msg-user' : 'wb-msg-assistant'}`}
                >
                  <div className="wb-row-between" style={{ marginBottom: 4 }}>
                    <strong style={{ fontSize: 12 }}>
                      {msg.role === 'user' ? t('common.me') : t('workspace.copilot.assistantSender')}
                    </strong>
                    <span className="wb-muted">{msg.createdAt}</span>
                  </div>
                  {msg.crossRefs && msg.crossRefs.length > 0 && (
                    <div className="wb-row" style={{ marginBottom: 6 }}>
                      {msg.crossRefs.map((ref) => (
                        <span key={ref.workspaceId} className="wb-badge wb-badge-info">
                          {t('workspace.copilot.summaryOnlyTag', { title: ref.title })}
                        </span>
                      ))}
                    </div>
                  )}
                  <div>{msg.content}</div>
                  {msg.toolCalls && msg.toolCalls.length > 0 && (
                    <div className="wb-row" style={{ marginTop: 6 }}>
                      {msg.toolCalls.map((tc) => (
                        <span key={tc.name} className="wb-badge wb-badge-neutral wb-mono">
                          {tc.name} [{tc.scope}]
                        </span>
                      ))}
                    </div>
                  )}
                </div>
              ))}
            </div>

            {/* Cross-Workspace Summary Reference Chips + Copilot Input */}
            <div className="wb-copilot-footer">
              <div className="wb-row-between">
                <button
                  type="button"
                  className="wb-btn wb-btn-sm"
                  onClick={() => setShowRefPicker((v) => !v)}
                  data-testid="cross-ref-picker-btn"
                >
                  <AtSign size={13} />
                  {t('workspace.copilot.crossRefBtn')}
                </button>
                {selectedCrossRefIds.length > 0 && (
                  <span className="wb-muted">
                    {t('workspace.copilot.crossRefCount', { count: selectedCrossRefIds.length })}
                  </span>
                )}
              </div>

              {showRefPicker && (
                <div
                  className="wb-stack"
                  style={{
                    gap: 6,
                    padding: 8,
                    borderRadius: 6,
                    background: 'var(--surface-subtle)',
                    border: '1px solid var(--border)',
                  }}
                  data-testid="cross-ref-picker"
                >
                  <div className="wb-muted">{t('workspace.copilot.crossRefHint')}</div>
                  <div className="wb-row">
                    {otherWorkspaces.map((ws) => {
                      const picked = selectedCrossRefIds.includes(ws.workspaceId);
                      return (
                        <button
                          key={ws.workspaceId}
                          type="button"
                          className="wb-chip"
                          data-selected={picked ? 'true' : 'false'}
                          data-testid={`cross-ref-chip-${ws.workspaceId}`}
                          onClick={() => toggleCrossRef(ws.workspaceId)}
                        >
                          @{ws.title}
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              {selectedCrossRefIds.length > 0 && (
                <div className="wb-row" data-testid="selected-cross-refs">
                  {otherWorkspaces
                    .filter((ws) => selectedCrossRefIds.includes(ws.workspaceId))
                    .map((ws) => (
                      <span key={ws.workspaceId} className="wb-badge wb-badge-info">
                        {t('workspace.copilot.crossRefSelectedTag', { title: ws.title })}
                      </span>
                    ))}
                </div>
              )}

              <textarea
                rows={2}
                aria-label={t('workspace.copilot.inputAria')}
                className="wb-textarea"
                placeholder={t('workspace.copilot.inputPlaceholder', {
                  workspaceId: activeWorkspace.workspaceId,
                })}
                value={copilotInput}
                onChange={(e) => setCopilotInput(e.target.value)}
              />

              <div className="wb-row-between">
                <button
                  type="button"
                  className="wb-btn wb-btn-sm"
                  disabled={isStreaming || !copilotInput.trim()}
                  onClick={() => void handleSendCopilot(true)}
                  title={t('workspace.copilot.simDropTitle')}
                >
                  <RefreshCw size={13} />
                  {t('workspace.copilot.simDropBtn')}
                </button>
                <button
                  type="button"
                  className="wb-btn wb-btn-primary wb-btn-sm"
                  disabled={isStreaming || !copilotInput.trim()}
                  onClick={() => void handleSendCopilot(false)}
                  data-testid="copilot-send-btn"
                >
                  <Send size={13} />
                  {isStreaming
                    ? t('workspace.copilot.sendingBtn')
                    : t('workspace.copilot.sendBtn')}
                </button>
              </div>
            </div>
          </aside>
        )}
      </div>

      {/* Mobile (<768px) Adaptive H5 Bottom Assistant Bar */}
      <div className="wb-mobile-assistant-bar" data-testid="mobile-bottom-assistant-bar">
        <span className="wb-row" style={{ gap: 6 }}>
          <Sparkles size={15} color="#1d4ed8" />
          <strong style={{ fontSize: 12.5 }}>
            {t('workspace.mobileBarLabel', { workspaceId: activeWorkspace.workspaceId })}
          </strong>
        </span>
        <button
          type="button"
          className="wb-btn wb-btn-primary wb-btn-sm"
          onClick={() => setCopilotCollapsed((v) => !v)}
        >
          {copilotCollapsed ? t('workspace.mobileBarExpand') : t('workspace.mobileBarCollapse')}
        </button>
      </div>
    </div>
  );
}
