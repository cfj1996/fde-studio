import React, { useEffect, useMemo, useState } from 'react';
import type {
  MapNodeView,
  ReleaseClosurePreview,
  ReleaseHardGate,
  ReleasePackageResult,
} from '../../types/workbench';

export interface SubsetReleaseModalProps {
  open: boolean;
  packDir: string;
  namespace: string;
  nodes: MapNodeView[];
  gates: ReleaseHardGate[];
  isOffline?: boolean;
  onClose: () => void;
  onPreviewClosure: (capabilityIds: string[]) => Promise<ReleaseClosurePreview>;
  onExecuteRelease: (input: {
    version: string;
    capabilityIds: string[];
    releaseNotes: string;
    outPath: string;
    submitToHub: boolean;
  }) => Promise<ReleasePackageResult>;
}

const SEMVER_REGEX = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/;

export const SubsetReleaseModal: React.FC<SubsetReleaseModalProps> = ({
  open,
  packDir,
  namespace,
  nodes,
  gates,
  isOffline = false,
  onClose,
  onPreviewClosure,
  onExecuteRelease,
}) => {
  const capabilityNodes = useMemo(() => nodes.filter((n) => n.level === 2), [nodes]);
  const litOrReleasedNodes = useMemo(
    () =>
      capabilityNodes.filter(
        (n) => !n.excluded && (n.lightState === 'lit' || n.lightState === 'released'),
      ),
    [capabilityNodes],
  );

  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [version, setVersion] = useState('1.0.0');
  const [releaseNotes, setReleaseNotes] = useState('首批已点亮核心能力正式打包发布');
  const [outPath, setOutPath] = useState(`./dist/${namespace || 'pack'}-v1.0.0.fdepack.tar.gz`);
  const [closure, setClosure] = useState<ReleaseClosurePreview | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [receipt, setReceipt] = useState<ReleasePackageResult | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    const defaults = litOrReleasedNodes.map((n) => n.nodeId);
    setSelectedIds(defaults);
    setReceipt(null);
    setError(null);
  }, [open, litOrReleasedNodes]);

  useEffect(() => {
    if (!open) return;
    setOutPath(`./dist/${namespace || 'pack'}-v${version.replace(/^v/, '')}.fdepack.tar.gz`);
  }, [open, namespace, version]);

  useEffect(() => {
    if (!open || selectedIds.length === 0) {
      setClosure(null);
      return;
    }
    let cancelled = false;
    void onPreviewClosure(selectedIds).then((res) => {
      if (!cancelled) setClosure(res);
    });
    return () => {
      cancelled = true;
    };
  }, [open, selectedIds, onPreviewClosure]);

  if (!open) return null;

  const allGatesPassed = gates.length > 0 && gates.every((g) => g.passed);
  const hasLitSelection = selectedIds.length > 0;
  const semverValid = SEMVER_REGEX.test(version.trim());
  const canRelease = hasLitSelection && allGatesPassed && semverValid && !submitting;

  const toggleCap = (nodeId: string) => {
    setSelectedIds((prev) =>
      prev.includes(nodeId) ? prev.filter((id) => id !== nodeId) : [...prev, nodeId],
    );
  };

  const handleRun = async (submitToHub: boolean) => {
    if (!canRelease) return;
    setSubmitting(true);
    setError(null);
    try {
      const res = await onExecuteRelease({
        version: version.trim(),
        capabilityIds: selectedIds,
        releaseNotes: releaseNotes.trim(),
        outPath: outPath.trim(),
        submitToHub,
      });
      if (!res.packageReport.ok || !res.release) {
        setReceipt(null);
        setError(
          res.packageReport.errors.length > 0
            ? res.packageReport.errors.join('；')
            : '打包门禁未通过，已阻断发布',
        );
      } else {
        setReceipt(res);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="按已点亮子集裁剪打包发布"
      data-testid="subset-release-modal"
    >
      <div className="modal-panel" style={{ maxWidth: 820 }}>
        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <div>
            <h2 style={{ margin: 0, fontSize: 18 }}>📦 按已点亮子集裁剪打包发布</h2>
            <div className="small muted">
              自动计算最小依赖闭包、剥离未点亮悬挂连线，强制剔除 .fde/ 与 .fde-local.json（工作区：{packDir}）
            </div>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            关闭
          </button>
        </div>

        {/* Zero Lit Warning */}
        {litOrReleasedNodes.length === 0 && (
          <div className="notice-danger" role="alert" data-testid="release-zero-lit-alert">
            当前地图暂无「已点亮」能力节点（已点亮 0 个），禁止打包发布。请先返回地图补齐缺失项并人工复核点亮至少一个能力。
          </div>
        )}

        {/* 1. Lit Subset Selection */}
        <section className="sub-card">
          <div className="inline-header" style={{ marginBottom: 6 }}>
            <strong>1. 选择发布范围（默认仅勾选已点亮节点）</strong>
            <span className="pill pill-ok">
              已选 {selectedIds.length} / 可发布 {litOrReleasedNodes.length}（总计 {capabilityNodes.length}）
            </span>
          </div>
          <div className="tag-list" style={{ marginBottom: 0 }}>
            {capabilityNodes.map((n) => {
              const eligible = !n.excluded && (n.lightState === 'lit' || n.lightState === 'released');
              const checked = selectedIds.includes(n.nodeId);
              return (
                <label
                  key={n.nodeId}
                  className="tag checkbox-row"
                  style={{ opacity: eligible ? 1 : 0.45, cursor: eligible ? 'pointer' : 'not-allowed' }}
                >
                  <input
                    type="checkbox"
                    disabled={!eligible}
                    checked={checked}
                    data-testid={`release-cap-checkbox-${n.nodeId}`}
                    onChange={() => toggleCap(n.nodeId)}
                  />
                  <span>{n.title}</span>
                  <span className="mono muted">({n.lightState})</span>
                </label>
              );
            })}
          </div>
        </section>

        {/* 2. Closure Preview & Stripped Dangling Edges */}
        {closure && (
          <section className="sub-card" data-testid="release-closure-preview">
            <strong>2. 最小依赖闭包与悬挂边裁剪预览</strong>
            <div className="form-grid-4 top-gap small">
              <div className="bound-box">
                <div className="muted">纳入能力</div>
                <div className="mono">{closure.includedCapabilities.length} 个</div>
              </div>
              <div className="bound-box">
                <div className="muted">最小连接器</div>
                <div className="mono">{closure.includedConnectors.join(', ') || '无'}</div>
              </div>
              <div className="bound-box">
                <div className="muted">托管界面 / 知识</div>
                <div className="mono">
                  {closure.includedSurfaces.length} 页 / {closure.includedPackDocs.length} 专属 +{' '}
                  {closure.includedGlobalKBRefs.length} 全局引用
                </div>
              </div>
              <div className="bound-box">
                <div className="muted">剥离悬挂连线</div>
                <div className="mono">{closure.strippedDanglingEdges.length} 条</div>
              </div>
            </div>

            {closure.strippedDanglingEdges.length > 0 && (
              <div className="notice-warn top-gap" data-testid="stripped-edges-notice">
                已自动剥离指向未点亮节点的悬挂流转边：
                {closure.strippedDanglingEdges.map((e) => `${e.from} → ${e.to}`).join('；')}
              </div>
            )}
          </section>
        )}

        {/* 3. Five Non-Bypassable Hard Gates */}
        <section className="sub-card" data-testid="release-hard-gates">
          <div className="inline-header" style={{ marginBottom: 6 }}>
            <strong>3. 发布前五项硬门禁（不可绕过）</strong>
            <span className={`pill ${allGatesPassed ? 'pill-ok' : 'pill-danger'}`}>
              {allGatesPassed ? '全部通过' : '存在阻断项'}
            </span>
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            {gates.map((gate) => (
              <div
                key={gate.id}
                data-testid={`release-gate-${gate.id}`}
                data-passed={gate.passed ? 'true' : 'false'}
                className="bound-box"
                style={{
                  padding: '6px 10px',
                  borderColor: gate.passed ? '#065f46' : '#ef4444',
                  display: 'flex',
                  justifyContent: 'space-between',
                  alignItems: 'center',
                  gap: 10,
                }}
              >
                <span className="small">
                  {gate.passed ? '✅' : '❌'} <strong>{gate.label}</strong>
                </span>
                <span className="small muted">{gate.detail}</span>
              </div>
            ))}
          </div>
        </section>

        {/* 4. SemVer & Release Notes */}
        <section className="sub-card">
          <div className="form-grid-2">
            <label>
              <span>正式语义版本号 (SemVer) *</span>
              <input
                type="text"
                className="mono"
                data-testid="release-version-input"
                value={version}
                onChange={(e) => setVersion(e.target.value)}
                placeholder="1.0.0"
              />
            </label>
            <label>
              <span>输出归档路径</span>
              <input
                type="text"
                className="mono"
                data-testid="release-outpath-input"
                value={outPath}
                onChange={(e) => setOutPath(e.target.value)}
              />
            </label>
          </div>
          <label className="top-gap">
            <span>版本变更说明</span>
            <input
              type="text"
              data-testid="release-notes-input"
              value={releaseNotes}
              onChange={(e) => setReleaseNotes(e.target.value)}
            />
          </label>
          {!semverValid && <div className="inline-error top-gap">版本号须符合 SemVer 格式（如 1.0.0）</div>}
        </section>

        {error && (
          <div className="notice-danger" role="alert">
            {error}
          </div>
        )}

        {receipt && receipt.release && (
          <div className="notice-ok" data-testid="release-success-receipt">
            <strong>发布成功：v{receipt.release.version}</strong>
            <div className="small mono">
              产物：{receipt.release.archivePath} · SHA-256：{receipt.release.sha256}
            </div>
            {receipt.hubSubmission && (
              <div className="small">
                中台提交回执：{receipt.hubSubmission.id}（状态：{receipt.hubSubmission.status}）
              </div>
            )}
          </div>
        )}

        <div className="button-strip" style={{ justifyContent: 'flex-end' }}>
          <button type="button" className="btn-secondary" onClick={onClose}>
            取消
          </button>
          <button
            type="button"
            className="btn-secondary"
            data-testid="release-export-offline-btn"
            disabled={!canRelease}
            onClick={() => void handleRun(false)}
          >
            离线导出 .fdepack.tar.gz
          </button>
          <button
            type="button"
            data-testid="release-submit-hub-btn"
            disabled={!canRelease || isOffline}
            title={isOffline ? '离线态请先登录公司中台后再提交审核' : undefined}
            onClick={() => void handleRun(true)}
          >
            打包并提交中台审核
          </button>
        </div>
      </div>
    </div>
  );
};
