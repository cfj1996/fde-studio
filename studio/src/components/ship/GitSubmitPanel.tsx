import React, { useEffect, useMemo, useState } from 'react';
import {
  FdeSidecarUnavailableError,
  fdeCliV2Bridge,
  type FdeCliV2Bridge,
} from '../../ipc/fdeCliBridge';
import {
  DRAFT_VERSION_SENTINEL,
  MAX_WIDGET_GZIP_BYTES,
  type BusinessPack,
  type GitCommitPushResult,
  type GitStatusDiffReport,
  type HubSubmissionResult,
  type PackageReport,
  type SecretScanReport,
  type ValidateReport,
  type WidgetBuildResult,
} from '../../types/packContract';
import type { HubConnectionConfig } from '../shell/ProjectLauncher';
import type { SimulationRegressionSummary } from '../simulator/MultiTierSimulator';

export interface GitSubmitPanelProps {
  pack: BusinessPack;
  packDir?: string;
  hubConfig: HubConnectionConfig;
  simulationSummary?: SimulationRegressionSummary | null;
  aiDraftedNodes?: string[];
  onMarkAiNodesReviewed?: () => void;
  widgetBuildResults?: Record<string, WidgetBuildResult>;
  onJumpToSimulator?: () => void;
  bridge?: Pick<
    FdeCliV2Bridge,
    | 'validatePack'
    | 'secretScanPack'
    | 'gitStatusDiff'
    | 'gitCommitPush'
    | 'packagePack'
    | 'submitPackBundle'
  >;
}

export interface HealthGateStatus {
  id: 'validate' | 'widgets' | 'secrets' | 'knowledge' | 'simulation';
  label: string;
  passed: boolean;
  warning?: boolean;
  detail: string;
}

export const GitSubmitPanel: React.FC<GitSubmitPanelProps> = ({
  pack,
  packDir = './pack',
  hubConfig,
  simulationSummary = null,
  aiDraftedNodes = [],
  onMarkAiNodesReviewed,
  widgetBuildResults = {},
  onJumpToSimulator,
  bridge = fdeCliV2Bridge,
}) => {
  const [diffMode, setDiffMode] = useState<'structured' | 'raw'>('structured');
  const [gitStatus, setGitStatus] = useState<GitStatusDiffReport | null>(null);
  const [gitError, setGitError] = useState<string | null>(null);
  const [commitMessage, setCommitMessage] = useState<string>(
    `feat(${pack.manifest.namespace || 'pack'}): update draft business pack`,
  );
  const [commitResult, setCommitResult] = useState<GitCommitPushResult | null>(null);
  const [gitBusy, setGitBusy] = useState(false);

  const [validateReport, setValidateReport] = useState<ValidateReport | null>(null);
  const [secretReport, setSecretReport] = useState<SecretScanReport | null>(null);
  const [checkingHealth, setCheckingHealth] = useState(false);
  const [healthError, setHealthError] = useState<string | null>(null);

  const [submissionSummaryText, setSubmissionSummaryText] = useState<string>(
    `Draft submission for ${pack.manifest.id} (${Object.keys(pack.capabilities).length} capabilities)`,
  );
  const [submitting, setSubmitting] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [submissionReceipt, setSubmissionReceipt] = useState<HubSubmissionResult | null>(null);
  const [packageReceipt, setPackageReceipt] = useState<PackageReport | null>(null);
  const [submitError, setSubmitError] = useState<string | null>(null);

  const refreshGit = async () => {
    setGitBusy(true);
    setGitError(null);
    try {
      const res = await bridge.gitStatusDiff(packDir);
      setGitStatus(res);
    } catch (err) {
      setGitError(err instanceof Error ? err.message : String(err));
    } finally {
      setGitBusy(false);
    }
  };

  const runHealthChecks = async () => {
    setCheckingHealth(true);
    setHealthError(null);
    try {
      const [valRes, secRes] = await Promise.all([
        bridge.validatePack(packDir, { draft: true, format: 'json' }),
        bridge.secretScanPack(packDir),
      ]);
      setValidateReport(valRes);
      setSecretReport(secRes);
    } catch (err) {
      if (err instanceof FdeSidecarUnavailableError) {
        setHealthError(err.message);
      } else {
        setHealthError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      setCheckingHealth(false);
    }
  };

  useEffect(() => {
    void refreshGit();
    void runHealthChecks();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [packDir]);

  const handleCommit = async (push: boolean) => {
    if (!commitMessage.trim()) return;
    setGitBusy(true);
    setGitError(null);
    try {
      const res = await bridge.gitCommitPush({
        packDir,
        message: commitMessage.trim(),
        push,
      });
      setCommitResult(res);
      await refreshGit();
    } catch (err) {
      setGitError(err instanceof Error ? err.message : String(err));
    } finally {
      setGitBusy(false);
    }
  };

  // Compute 5-Gate Pre-Submission Health Check
  const gates = useMemo<HealthGateStatus[]>(() => {
    // Gate 1: fde-cli validate --draft 0 errors
    const g1Passed = Boolean(
      validateReport && validateReport.valid && validateReport.error_count === 0,
    );
    const g1Detail = !validateReport
      ? 'Not yet validated via fde-cli validate --draft'
      : g1Passed
        ? `0 errors (${validateReport.pack_id ?? pack.manifest.id}, draft mode)`
        : `${validateReport.error_count} error(s): ${validateReport.errors
            .slice(0, 2)
            .map((e) => e.code)
            .join(', ')}`;

    // Gate 2: Enabled CustomWidgetSlot precompiled (SHA-256 SRI, <=300KB gzip, AST 0 forbidden APIs)
    const widgetSurfaces = Object.entries(pack.surfaces ?? {}).filter(([, s]) =>
      Boolean(s.custom_widget && s.custom_widget.url?.trim()),
    );
    let g2Passed = true;
    const g2Issues: string[] = [];
    for (const [sid, surf] of widgetSurfaces) {
      const cw = surf.custom_widget!;
      if (!cw.sri_hash || !cw.sri_hash.startsWith('sha256-') || cw.sri_hash.length < 16) {
        g2Passed = false;
        g2Issues.push(`${sid}: missing real sha256 SRI hash`);
      }
      if ((cw.max_gzip_bytes ?? 0) > MAX_WIDGET_GZIP_BYTES) {
        g2Passed = false;
        g2Issues.push(`${sid}: max_gzip_bytes exceeds 300KB`);
      }
      const buildRes = widgetBuildResults[sid];
      if (buildRes) {
        if (!buildRes.ok || buildRes.forbiddenApis.length > 0 || buildRes.gzipBytes > MAX_WIDGET_GZIP_BYTES) {
          g2Passed = false;
          g2Issues.push(
            `${sid}: precompile failed (gzip=${buildRes.gzipBytes}B, forbidden=${buildRes.forbiddenApis.join(',') || 'none'})`,
          );
        }
      }
    }
    const g2Detail =
      widgetSurfaces.length === 0
        ? 'No CustomWidgetSlot enabled (0 widgets to precompile)'
        : g2Passed
          ? `${widgetSurfaces.length} CustomWidgetSlot(s) precompiled with SHA-256 SRI, <=300KB gzip, AST clean`
          : g2Issues.join('; ');

    // Gate 3: Secret & dirty-file scan 0 hits (.fde-local.json excluded)
    const g3Passed = Boolean(secretReport && secretReport.clean && secretReport.findings.length === 0);
    const g3Detail = !secretReport
      ? 'Secret scan not run yet'
      : g3Passed
        ? `0 findings across ${secretReport.filesScanned} file(s) (.fde-local.json excluded: ${String(secretReport.excludedLocalOverride)})`
        : `${secretReport.findings.length} secret finding(s): ${secretReport.findings
            .slice(0, 2)
            .map((f) => `${f.filePath} (${f.rule})`)
            .join(', ')}`;

    // Gate 4: All knowledge/*.md declare non-empty required_permissions
    const docs = Object.entries(pack.knowledge_docs ?? {});
    const missingPermDocs = docs
      .filter(([, doc]) => !doc.required_permissions?.keys || doc.required_permissions.keys.length === 0)
      .map(([docId]) => docId);
    const g4Passed = missingPermDocs.length === 0;
    const g4Detail =
      docs.length === 0
        ? 'No knowledge/*.md documents in pack'
        : g4Passed
          ? `All ${docs.length} knowledge doc(s) declare non-empty required_permissions`
          : `Missing required_permissions on: ${missingPermDocs.join(', ')}`;

    // Gate 5: Latest local simulation summary attached (yellow reminder if unrun or ai_drafted unreviewed)
    const hasSimulation = Boolean(simulationSummary && simulationSummary.total > 0);
    const simAllPassed = Boolean(hasSimulation && simulationSummary!.failed === 0);
    const hasUnreviewedAi = aiDraftedNodes.length > 0;
    const g5Passed = simAllPassed;
    const g5Detail = !hasSimulation
      ? 'Local simulation suite not run yet — run Local Simulator to attach regression summary'
      : !simAllPassed
        ? `Simulation failed: ${simulationSummary!.passed}/${simulationSummary!.total} passed`
        : hasUnreviewedAi
          ? `Attached (${simulationSummary!.passed}/${simulationSummary!.total} passed) · Yellow reminder: ${aiDraftedNodes.length} ai_drafted node(s) unreviewed`
          : `Attached (${simulationSummary!.passed}/${simulationSummary!.total} passed)`;

    return [
      { id: 'validate', label: '1. fde-cli validate --draft (0 errors)', passed: g1Passed, detail: g1Detail },
      {
        id: 'widgets',
        label: '2. CustomWidgetSlot Precompiled (SRI / <=300KB / AST)',
        passed: g2Passed,
        detail: g2Detail,
      },
      {
        id: 'secrets',
        label: '3. Secret & Dirty-File Scan (.fde-local.json excluded)',
        passed: g3Passed,
        detail: g3Detail,
      },
      {
        id: 'knowledge',
        label: '4. Rule KB Docs Declare required_permissions',
        passed: g4Passed,
        detail: g4Detail,
      },
      {
        id: 'simulation',
        label: '5. Local Simulation Regression Summary Attached',
        passed: g5Passed,
        warning: !hasSimulation || hasUnreviewedAi,
        detail: g5Detail,
      },
    ];
  }, [validateReport, secretReport, pack, widgetBuildResults, simulationSummary, aiDraftedNodes]);

  const allFiveGatesGreen = gates.every((g) => g.passed);

  const handleOfflineExport = async () => {
    if (!allFiveGatesGreen) return;
    setExporting(true);
    setSubmitError(null);
    try {
      const outPath = `${packDir}/${pack.manifest.id}-draft.fdepack.tar.gz`;
      const pkg = await bridge.packagePack(packDir, outPath);
      setPackageReceipt(pkg);
      if (!pkg.ok) {
        setSubmitError(pkg.errors.join('; ') || 'fde-cli package failed');
      }
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : String(err));
    } finally {
      setExporting(false);
    }
  };

  const handleOnlineSubmit = async () => {
    if (!allFiveGatesGreen) return;
    setSubmitting(true);
    setSubmitError(null);
    try {
      const outPath = `${packDir}/${pack.manifest.id}-draft.fdepack.tar.gz`;
      const pkg = await bridge.packagePack(packDir, outPath);
      setPackageReceipt(pkg);
      if (!pkg.ok || !pkg.archive_path) {
        setSubmitError(pkg.errors.join('; ') || 'Packaging failed before submission');
        return;
      }
      const receipt = await bridge.submitPackBundle({
        hubUrl: hubConfig.hubUrl,
        token: hubConfig.submitterToken,
        archivePath: pkg.archive_path,
        packId: pack.manifest.id,
        summary: submissionSummaryText.trim() || `Draft submission for ${pack.manifest.id}`,
        simulationSummaryJson: simulationSummary ? JSON.stringify(simulationSummary) : undefined,
      });
      setSubmissionReceipt(receipt);
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  const structuredSummary = useMemo(
    () => ({
      packId: pack.manifest.id,
      version: pack.manifest.version || DRAFT_VERSION_SENTINEL,
      connectors: Object.keys(pack.connectors ?? {}),
      capabilities: Object.keys(pack.capabilities ?? {}),
      exports: Object.keys(pack.exports ?? {}),
      surfaces: Object.keys(pack.surfaces ?? {}),
      knowledgeDocs: Object.keys(pack.knowledge_docs ?? {}),
      triggers: (pack.triggers ?? []).map((t) => t.id),
    }),
    [pack],
  );

  return (
    <div
      style={{ display: 'flex', flexDirection: 'column', gap: 12 }}
      data-testid="git-submit-panel"
    >
      {/* Clear Authoring-Only Boundary Notice */}
      <div className="sub-card">
        <div className="inline-header" style={{ marginBottom: 4 }}>
          <strong>Git &amp; Pre-Submission Handoff</strong>
          <span className="pill pill-info mono">{DRAFT_VERSION_SENTINEL}</span>
        </div>
        <div className="small muted">
          Studio performs authoring &amp; draft submission only. Formal Semver assignment, release,
          canary, rollback, and multi-env distribution belong exclusively to Enterprise Hub Admin
          Console.
        </div>
      </div>

      {/* Minimal Git Panel */}
      <section className="sub-card" data-testid="minimal-git-section">
        <div className="inline-header">
          <div>
            <strong>Git Workspace</strong>{' '}
            {gitStatus && <span className="pill pill-info mono">{gitStatus.branch}</span>}
          </div>
          <div className="button-strip">
            <button
              type="button"
              className={diffMode === 'structured' ? 'btn-sm' : 'btn-secondary btn-sm'}
              data-testid="diff-mode-structured-btn"
              onClick={() => setDiffMode('structured')}
            >
              Structured Diff
            </button>
            <button
              type="button"
              className={diffMode === 'raw' ? 'btn-sm' : 'btn-secondary btn-sm'}
              data-testid="diff-mode-raw-btn"
              onClick={() => setDiffMode('raw')}
            >
              Raw Diff
            </button>
            <button
              type="button"
              className="btn-secondary btn-sm"
              disabled={gitBusy}
              onClick={() => void refreshGit()}
            >
              Refresh
            </button>
          </div>
        </div>

        {gitError && (
          <div className="notice-warn" role="status">
            Git status unavailable: {gitError}
          </div>
        )}

        {diffMode === 'structured' ? (
          <div className="bound-box small" data-testid="structured-business-diff">
            <div>
              <strong>Capabilities ({structuredSummary.capabilities.length}):</strong>{' '}
              <code className="mono">{structuredSummary.capabilities.join(', ') || 'none'}</code>
            </div>
            <div>
              <strong>Connectors ({structuredSummary.connectors.length}):</strong>{' '}
              <code className="mono">{structuredSummary.connectors.join(', ') || 'none'}</code>
            </div>
            <div>
              <strong>Surfaces ({structuredSummary.surfaces.length}):</strong>{' '}
              <code className="mono">{structuredSummary.surfaces.join(', ') || 'none'}</code>
            </div>
            <div>
              <strong>Knowledge Docs ({structuredSummary.knowledgeDocs.length}):</strong>{' '}
              <code className="mono">{structuredSummary.knowledgeDocs.join(', ') || 'none'}</code>
            </div>
            {gitStatus && gitStatus.files.length > 0 && (
              <div className="top-gap">
                <strong>Changed Files ({gitStatus.files.length}):</strong>
                <ul className="issue-list">
                  {gitStatus.files.map((f) => (
                    <li key={f.path} className="mono">
                      [{f.status}] {f.path}
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        ) : (
          <pre className="mono trace-json" data-testid="raw-git-diff">
            {gitStatus?.diff?.trim() || 'Working tree clean (no raw git diff).'}
          </pre>
        )}

        <label className="top-gap">
          <span>Commit Message</span>
          <input
            type="text"
            aria-label="Git commit message"
            data-testid="git-commit-message-input"
            value={commitMessage}
            onChange={(e) => setCommitMessage(e.target.value)}
          />
        </label>
        <div className="button-strip top-gap">
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="git-commit-btn"
            disabled={gitBusy || !commitMessage.trim()}
            onClick={() => void handleCommit(false)}
          >
            Commit
          </button>
          <button
            type="button"
            className="btn-primary btn-sm"
            data-testid="git-commit-push-btn"
            disabled={gitBusy || !commitMessage.trim()}
            onClick={() => void handleCommit(true)}
          >
            Commit &amp; Push
          </button>
        </div>

        {commitResult && (
          <div className="notice-ok top-gap" role="status" data-testid="git-commit-result">
            {commitResult.message}{' '}
            {commitResult.commitHash && <code className="mono">({commitResult.commitHash})</code>}
          </div>
        )}
      </section>

      {/* 5-Gate Pre-Submission Health Check */}
      <section className="sub-card" data-testid="pre-submission-health-gates">
        <div className="inline-header">
          <strong>5-Gate Pre-Submission Health Check</strong>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="rerun-health-gates-btn"
            disabled={checkingHealth}
            onClick={() => void runHealthChecks()}
          >
            {checkingHealth ? 'Checking...' : 'Re-Run Checks'}
          </button>
        </div>

        {healthError && (
          <div className="notice-danger" role="alert">
            Health check error: {healthError}
          </div>
        )}

        <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
          {gates.map((gate) => (
            <div
              key={gate.id}
              className={`bound-box ${
                gate.passed ? 'gate-pass' : gate.warning ? 'gate-warn' : 'gate-fail'
              }`}
              data-testid={`health-gate-${gate.id}`}
              data-gate-passed={String(gate.passed)}
            >
              <div className="inline-header" style={{ marginBottom: 2 }}>
                <strong className="small">{gate.label}</strong>
                <span
                  className={`pill ${
                    gate.passed
                      ? gate.warning
                        ? 'pill-warn'
                        : 'pill-ok'
                      : 'pill-danger'
                  }`}
                >
                  {gate.passed ? (gate.warning ? 'PASS · REVIEW' : 'PASS') : 'BLOCKED'}
                </span>
              </div>
              <div className="small muted">{gate.detail}</div>
            </div>
          ))}
        </div>

        {!simulationSummary && onJumpToSimulator && (
          <div className="notice-warn top-gap" data-testid="unrun-simulation-reminder">
            Local simulation has not been run yet.{' '}
            <button
              type="button"
              className="btn-secondary btn-sm"
              onClick={onJumpToSimulator}
            >
              Open Local Simulator
            </button>
          </div>
        )}

        {aiDraftedNodes.length > 0 && (
          <div className="notice-warn top-gap" data-testid="ai-drafted-review-callout">
            <div className="inline-header" style={{ marginBottom: 4 }}>
              <strong>AI-Drafted Nodes Pending Manual Review ({aiDraftedNodes.length})</strong>
              {onMarkAiNodesReviewed && (
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  data-testid="mark-ai-reviewed-btn"
                  onClick={onMarkAiNodesReviewed}
                >
                  Mark Reviewed
                </button>
              )}
            </div>
            <div className="small mono">{aiDraftedNodes.join(', ')}</div>
          </div>
        )}
      </section>

      {/* Dual Submission Channels */}
      <section className="sub-card" data-testid="dual-submit-channels">
        <div className="inline-header">
          <strong>Submit Draft Pack to Hub Admin Console</strong>
          <span className={`pill ${allFiveGatesGreen ? 'pill-ok' : 'pill-danger'}`}>
            {allFiveGatesGreen ? '5/5 Gates Green' : 'Gates Incomplete — Submit Locked'}
          </span>
        </div>

        <label>
          <span>Submission Change Summary</span>
          <textarea
            rows={2}
            aria-label="Submission change summary"
            value={submissionSummaryText}
            onChange={(e) => setSubmissionSummaryText(e.target.value)}
          />
        </label>

        <div className="small muted top-gap">
          Target Hub: <code className="mono">{hubConfig.hubUrl}</code> (role:{' '}
          <code className="mono">pack_submitter</code>)
        </div>

        <div className="button-strip top-gap">
          <button
            type="button"
            className="btn-primary"
            data-testid="submit-online-hub-btn"
            disabled={!allFiveGatesGreen || submitting}
            onClick={() => void handleOnlineSubmit()}
          >
            {submitting ? 'Submitting...' : 'Submit Online (POST /control/v1/submissions)'}
          </button>
          <button
            type="button"
            className="btn-secondary"
            data-testid="export-offline-tarball-btn"
            disabled={!allFiveGatesGreen || exporting}
            onClick={() => void handleOfflineExport()}
          >
            {exporting ? 'Packaging...' : 'Export Offline .fdepack.tar.gz'}
          </button>
        </div>

        {submitError && (
          <div className="notice-danger top-gap" role="alert" data-testid="submit-error-banner">
            {submitError}
          </div>
        )}

        {submissionReceipt && (
          <div
            className="notice-ok top-gap"
            role="status"
            data-testid="online-submission-receipt"
          >
            <div className="inline-header" style={{ marginBottom: 4 }}>
              <strong>Submitted for Review ({submissionReceipt.status})</strong>
              <span className="pill pill-info mono">{submissionReceipt.id}</span>
            </div>
            <div className="small">
              SHA-256: <code className="mono">{submissionReceipt.sha256}</code>
            </div>
            <div className="small">
              Admin Console Review Link:{' '}
              <a
                href={submissionReceipt.review_url}
                target="_blank"
                rel="noreferrer"
                data-testid="submission-review-link"
                style={{ color: '#93c5fd' }}
              >
                {submissionReceipt.review_url}
              </a>
            </div>
            {submissionReceipt.knowledge_conflicts.length > 0 && (
              <div className="small" style={{ color: '#fde68a', marginTop: 4 }}>
                Note: {submissionReceipt.knowledge_conflicts.length} Rule KB conflict(s) flagged for
                Admin Console review (defaults to Keep Live).
              </div>
            )}
          </div>
        )}

        {packageReceipt && packageReceipt.ok && (
          <div
            className="notice-ok top-gap"
            role="status"
            data-testid="offline-package-receipt"
          >
            <strong>Offline Bundle Exported:</strong>{' '}
            <code className="mono">{packageReceipt.archive_path}</code> ({packageReceipt.files_count}{' '}
            files) · SHA-256: <code className="mono">{packageReceipt.sha256}</code>
          </div>
        )}
      </section>
    </div>
  );
};
