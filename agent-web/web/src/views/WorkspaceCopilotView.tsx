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
    return <div className="wb-card">暂无可用工作区草稿</div>;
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
        field: '售价',
        before: `¥${item.originalSalePrice.toFixed(2)}`,
        after: `¥${item.salePrice.toFixed(2)}`,
      });
    }
    if (item.suggestedQty !== item.originalSuggestedQty) {
      entries.push({
        key: `${item.skuId}-qty`,
        skuId: item.skuId,
        skuName: item.skuName,
        field: '补货/配货量',
        before: `${item.originalSuggestedQty} 件`,
        after: `${item.suggestedQty} 件`,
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
        `R1 业务 OSS 直传成功（零 Base64 穿透 Hub）：已绑定 ${ref.fileName ?? ref.assetId} (${ref.objectKey})`,
      );
    } catch (err) {
      setErrorNotice(err instanceof Error ? err.message : 'R1 OSS 上传失败');
    } finally {
      e.target.value = '';
    }
  }

  async function handleStageSubmit() {
    setErrorNotice(null);
    try {
      await onStageForApproval(activeWorkspace.workspaceId);
      setStatusNotice(
        `已冻结草稿快照并提交人工审批（${activeWorkspace.approverRoute}），Agent Token 封顶 read/stage 不参与落库放行`,
      );
    } catch (err) {
      setErrorNotice(err instanceof Error ? err.message : '提交审批失败');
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
      setErrorNotice(err instanceof Error ? err.message : '副驾消息发送失败');
    } finally {
      setIsStreaming(false);
    }
  }

  return (
    <div className="wb-stack" data-testid="workspace-copilot-view">
      {/* Multi-Tab Workspace Switcher + 70/30 Controls */}
      <div className="wb-row-between">
        <div className="wb-tabs" role="tablist" aria-label="协同工作区标签页">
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
            aria-label="切换全屏工作区抽屉"
          >
            {mobileFullscreenDrawer ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
            {mobileFullscreenDrawer ? '退出全屏抽屉' : '全屏工作区'}
          </button>
          <button
            type="button"
            className="wb-btn wb-btn-sm"
            onClick={() => setCopilotCollapsed((v) => !v)}
            aria-label={copilotCollapsed ? '展开 30% 业务助理副驾' : '收起 30% 业务助理副驾'}
            data-testid="toggle-copilot-btn"
          >
            {copilotCollapsed ? <PanelRightOpen size={14} /> : <PanelRightClose size={14} />}
            {copilotCollapsed ? '展开助理副驾 (30%)' : '收起副驾'}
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
          aria-label="主协同工作区"
        >
          {mobileFullscreenDrawer && (
            <div
              className="wb-banner wb-banner-info"
              data-testid="fullscreen-drawer-bar"
            >
              <strong>全屏协同工作区 · {activeWorkspace.title}</strong>
              <button
                type="button"
                className="wb-btn wb-btn-primary wb-btn-sm"
                data-testid="exit-fullscreen-drawer-btn"
                onClick={() => setMobileFullscreenDrawer(false)}
              >
                <Minimize2 size={14} />
                退出全屏抽屉
              </button>
            </div>
          )}

          {/* Workspace Metadata Header */}
          <div className="wb-card">
            <div className="wb-row-between">
              <div>
                <div className="wb-row">
                  <h2 className="wb-card-title">{activeWorkspace.title}</h2>
                  <span className="wb-badge wb-badge-info">
                    70% 主工作区 · 0 延迟 / 0 Token 本地直改
                  </span>
                </div>
                <div className="wb-mono wb-muted" style={{ marginTop: 4 }}>
                  workspace_id: {activeWorkspace.workspaceId} · pack: {activeWorkspace.packId}@
                  {activeWorkspace.packVersion} · surface@{activeWorkspace.surfaceVersion} · 乐观锁 v
                  {activeWorkspace.version}
                </div>
              </div>
              <div className="wb-row">
                <button
                  type="button"
                  className="wb-btn wb-btn-sm"
                  onClick={() => onResetDraft(activeWorkspace.workspaceId)}
                >
                  <RotateCcw size={13} />
                  撤销改动
                </button>
                <button
                  type="button"
                  className="wb-btn wb-btn-primary wb-btn-sm"
                  disabled={hardBlockedRules.length > 0}
                  onClick={handleStageSubmit}
                  data-testid="submit-approval-btn"
                >
                  <CheckCircle2 size={14} />
                  提交人工审批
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
                  <strong>CEL 确定性业务硬护栏已拦截提交</strong>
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
              <span className="wb-badge wb-badge-danger">HARD BLOCK</span>
            </div>
          ) : (
            <div className="wb-banner wb-banner-success" data-testid="cel-guardrail-banner">
              <div>
                <div className="wb-row">
                  <ShieldCheck size={16} />
                  <strong>CEL 业务硬护栏校验通过</strong>
                </div>
                <div className="wb-mono" style={{ marginTop: 3 }}>
                  {activeWorkspace.guardrails[0]?.celExpr}
                </div>
              </div>
              <span className="wb-badge wb-badge-success">PASS</span>
            </div>
          )}

          {warningRules.map((warn) => (
            <div key={warn.ruleId} className="wb-banner wb-banner-warning">
              <div className="wb-row">
                <ShieldAlert size={15} />
                <span>{warn.message}</span>
              </div>
              <span className="wb-badge wb-badge-warning">审批路由提示</span>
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
              <h3 className="wb-card-title">SKU 明细表格（点击直接编辑 · 稳定语义 ID）</h3>
              <span className="wb-muted">成本红线 = 成本价 × 80%</span>
            </div>
            <div className="wb-table-wrap">
              <table className="wb-table">
                <thead>
                  <tr>
                    <th>SKU ID / 商品名</th>
                    <th>库存 / 效期</th>
                    <th>成本价</th>
                    <th>成本底线 (80%)</th>
                    <th>原售价</th>
                    <th>调后售价 (¥)</th>
                    <th>建议补货量</th>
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
                          <div>{item.currentStock} 件</div>
                          {item.daysToExpiry !== undefined && (
                            <span className="wb-badge wb-badge-warning">
                              {item.daysToExpiry} 天临期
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
                            aria-label={`${item.skuId} 调后售价`}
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
                            aria-label={`${item.skuId} 建议补货量`}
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
                <h3 className="wb-card-title">变更 Diff 预览（冻结快照核验）</h3>
                <span className="wb-badge wb-badge-info">{diffs.length} 项改动</span>
              </div>
              {diffs.length === 0 ? (
                <div className="wb-muted">当前与基线一致，无未提交改动。</div>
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
                <h3 className="wb-card-title">R1 业务 OSS 主图直传（禁 Base64）</h3>
                <button
                  type="button"
                  className="wb-btn wb-btn-sm"
                  onClick={() => r1FileInputRef.current?.click()}
                >
                  <Upload size={13} />
                  直传图片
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
                前端凭 ≤5 分钟 Presigned URL 直传业务 OSS，仅将结构化 `AssetRef` 写入工作区。
              </div>
              {activeWorkspace.assets.length === 0 ? (
                <div className="wb-muted">暂未挂载图片资产。</div>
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
            aria-label="伴随业务助理副驾"
          >
            <div className="wb-copilot-header">
              <div className="wb-row-between">
                <span className="wb-row" style={{ gap: 6 }}>
                  <Sparkles size={15} color="#1d4ed8" />
                  <strong style={{ fontSize: 14 }}>专属业务助理副驾</strong>
                </span>
                <span className="wb-badge wb-badge-neutral">30% 伴随栏</span>
              </div>

              {/* Explicit per-workspace context isolation badge */}
              <div className="wb-row" style={{ gap: 6 }}>
                <span
                  className="wb-badge wb-badge-info"
                  data-testid="workspace-isolation-badge"
                >
                  单据隔离上下文 · {activeWorkspace.workspaceId}
                </span>
              </div>
              <div className="wb-muted">
                仅加载 <span className="wb-mono">{activeWorkspace.namespace}</span> 域工具；切 Tab
                自动切换独立会话，对话随单据归档。
              </div>

              {/* SSE Streaming & Last-Event-ID Reconnect Status */}
              <div className="wb-row-between">
                <span className="wb-badge wb-badge-neutral" data-testid="copilot-sse-status">
                  SSE:{' '}
                  {sseState === 'streaming'
                    ? '流式输出中'
                    : sseState === 'reconnecting'
                      ? '断线重连中'
                      : sseState === 'caught_up'
                        ? '已无损续传'
                        : '就绪'}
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
                      {msg.role === 'user' ? '我' : '业务助理副驾'}
                    </strong>
                    <span className="wb-muted">{msg.createdAt}</span>
                  </div>
                  {msg.crossRefs && msg.crossRefs.length > 0 && (
                    <div className="wb-row" style={{ marginBottom: 6 }}>
                      {msg.crossRefs.map((ref) => (
                        <span key={ref.workspaceId} className="wb-badge wb-badge-info">
                          @{ref.title}（仅摘要）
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
                  @引用其他草稿摘要
                </button>
                {selectedCrossRefIds.length > 0 && (
                  <span className="wb-muted">已选 {selectedCrossRefIds.length} 份摘要</span>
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
                  <div className="wb-muted">
                    仅注入目标草稿的精简摘要（严禁拷贝其历史对话记录）：
                  </div>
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
                        @{ws.title} · 摘要引用
                      </span>
                    ))}
                </div>
              )}

              <textarea
                rows={2}
                aria-label="工作区副驾输入框"
                className="wb-textarea"
                placeholder={`在 ${activeWorkspace.workspaceId} 隔离上下文中对助理下达批量修改或试算指令...`}
                value={copilotInput}
                onChange={(e) => setCopilotInput(e.target.value)}
              />

              <div className="wb-row-between">
                <button
                  type="button"
                  className="wb-btn wb-btn-sm"
                  disabled={isStreaming || !copilotInput.trim()}
                  onClick={() => void handleSendCopilot(true)}
                  title="发送并模拟流式中断后通过 Last-Event-ID 无损续传"
                >
                  <RefreshCw size={13} />
                  模拟断线续传
                </button>
                <button
                  type="button"
                  className="wb-btn wb-btn-primary wb-btn-sm"
                  disabled={isStreaming || !copilotInput.trim()}
                  onClick={() => void handleSendCopilot(false)}
                  data-testid="copilot-send-btn"
                >
                  <Send size={13} />
                  {isStreaming ? '流式回复中...' : '发送'}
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
          <strong style={{ fontSize: 12.5 }}>助理副驾 · {activeWorkspace.workspaceId}</strong>
        </span>
        <button
          type="button"
          className="wb-btn wb-btn-primary wb-btn-sm"
          onClick={() => setCopilotCollapsed((v) => !v)}
        >
          {copilotCollapsed ? '展开助理' : '收起助理'}
        </button>
      </div>
    </div>
  );
}
