import React, { useState } from 'react';
import type {
  BusinessPack,
  PipelineRunResult,
  ReviewSubmissionBundle,
  SimulationTier,
  ValidationResult,
} from '../types/studio';
import { ERR_PROD_WRITE_FORBIDDEN, fdeCliBridge } from '../ipc/fdeCliBridge';

interface Step4Props {
  pack: BusinessPack;
}

const TIER_INFO: Record<
  SimulationTier,
  { title: string; subtitle: string; transport: string; uiMode: string }
> = {
  L0: {
    title: 'L0 · Bare CLI / Plain Text Chat',
    subtitle: 'Markdown summary + one-time stateful Hosted H5 confirmation URL',
    transport: 'Remote MCP Streamable HTTP (Payload Budget <= 16KB)',
    uiMode: 'Text Summary + One-Time Confirmation Link',
  },
  L2: {
    title: 'L2 · WeCom / DingTalk Rich Container',
    subtitle: 'Interactive Template Card + Hosted React 19 H5 WebView (OAuth2 silent login)',
    transport: 'WeCom 5s Async ACK + Workspace State Bus (WS/SSE)',
    uiMode: 'Template Card + Hosted H5 Drawer (Optional L2.5 Float Bar)',
  },
  L3: {
    title: 'L3 · Full MCP Apps (ui://) / Native App Sidebar',
    subtitle: 'Embedded React 19 A2UI Core Catalog + CustomWidgetSlot (CSP/SRI) + Live WS Bus',
    transport: 'Remote MCP + MCP Apps ui:// + Redis Pub/Sub WS',
    uiMode: 'Live Multi-Tab Collaborative Sidebar',
  },
};

export const Step4SimulatorPublish: React.FC<Step4Props> = ({ pack }) => {
  const [tier, setTier] = useState<SimulationTier>('L3');
  const [discountRate, setDiscountRate] = useState('0.85');
  const [totalQty, setTotalQty] = useState('120');
  const [totalAmount, setTotalAmount] = useState('24500');
  const [storeTier, setStoreTier] = useState('flagship');
  const [runResult, setRunResult] = useState<PipelineRunResult | null>(null);
  const [expandedSteps, setExpandedSteps] = useState<Record<string, boolean>>({});
  const [packDir, setPackDir] = useState(`./packs/${pack.manifest.packId}`);
  const [adminConsoleUrl, setAdminConsoleUrl] = useState('https://hub-admin.internal.corp');
  const [validationResult, setValidationResult] = useState<ValidationResult | null>(null);
  const [exportedFiles, setExportedFiles] = useState<Record<string, string> | null>(null);
  const [selectedExportFile, setSelectedExportFile] = useState<string>('pack.yaml');
  const [reviewBundle, setReviewBundle] = useState<ReviewSubmissionBundle | null>(null);

  const saveConnector = pack.connectors.find(
    (c) => c.id === pack.capability.saveEndpoint.connectorId,
  );
  const saveEnv = saveConnector?.env ?? 'dev';
  const isProdLocked = saveEnv === 'prod';

  const buildSampleInput = () => ({
    draft: {
      store_id: 'STORE-042',
      batch_date: '2026-12-27',
      discount_rate: Number(discountRate),
      total_qty: Number(totalQty),
      total_amount: Number(totalAmount),
      store_tier: storeTier,
    },
  });

  const executeSimulation = async (mode: 'query' | 'mutation') => {
    const res = await fdeCliBridge.runPipeline({
      pack,
      packDir,
      input: buildSampleInput(),
      mode,
      tier,
    });
    setRunResult(res);
    const initialExpand: Record<string, boolean> = {};
    for (const s of res.steps) {
      initialExpand[s.stepId] = true;
    }
    setExpandedSteps(initialExpand);
  };

  const toggleStepExpand = (stepId: string) => {
    setExpandedSteps((prev) => ({ ...prev, [stepId]: !prev[stepId] }));
  };

  const handleValidate = async () => {
    const res = await fdeCliBridge.validatePack(pack, packDir);
    setValidationResult(res);
  };

  const handleExportGitPack = async () => {
    const val = await fdeCliBridge.validatePack(pack, packDir);
    setValidationResult(val);
    const exported = await fdeCliBridge.exportGitPack(pack, packDir);
    setExportedFiles(exported.files);
    if (exported.written.length > 0) {
      setSelectedExportFile(exported.written[0]);
    }
  };

  const handleSubmitForReview = async () => {
    const val = await fdeCliBridge.validatePack(pack, packDir);
    setValidationResult(val);
    if (!val.valid) {
      setReviewBundle(null);
      return;
    }
    const bundle = await fdeCliBridge.buildReviewSubmission(pack, adminConsoleUrl);
    setReviewBundle(bundle);
  };

  return (
    <section className="step-panel" aria-label="Step 4: Local Multi-Tier Simulator and Step Inspector">
      <div className="panel-header">
        <div>
          <h2>Step 4 · Local Multi-Tier Simulator, Step Inspector &amp; Git Pack Publish</h2>
          <p className="muted">
            Zero-backend local simulation via <code>fde-cli run-pipeline --trace</code>. Switch
            between L0/L2/L3 end-user surfaces, inspect every pipeline step trace, and export a
            Git-friendly pack to submit for Hub Admin Console approval.
          </p>
        </div>
      </div>

      {/* Explicit Physical Prod Mutation Lock Banner */}
      {isProdLocked ? (
        <div
          className="prod-block-banner"
          role="alert"
          data-testid="prod-mutation-lock-banner"
        >
          <strong>
            PHYSICAL ENV LOCK ACTIVE ({ERR_PROD_WRITE_FORBIDDEN})
          </strong>
          <p>
            Save connector <code>{saveConnector?.id}</code> is locked to <code>env=&quot;prod&quot;</code>.
            FDE Studio local simulator and <code>fde-cli</code> physically block ALL{' '}
            <code>prod</code> mutation executions. Switch to <code>dev</code> or{' '}
            <code>staging</code> for local write simulation, or submit the validated pack to Hub
            Admin Console for IT approval.
          </p>
        </div>
      ) : (
        <div className="env-safe-banner" data-testid="safe-env-banner">
          Local Simulator Target: <code>{saveConnector?.id}</code> (<code>env={saveEnv}</code>) ·
          Zero Production Secrets · Prod Mutation Guard Armed
        </div>
      )}

      {/* L0 / L2 / L3 Multi-Tier Switcher + Sample Input */}
      <div className="card">
        <div className="card-header-row">
          <h3>Multi-Tier Surface Simulator (L0 / L2 / L3)</h3>
          <div className="button-strip" role="tablist" aria-label="Simulation Tier Switcher">
            {(['L0', 'L2', 'L3'] as SimulationTier[]).map((t) => (
              <button
                key={t}
                type="button"
                role="tab"
                aria-selected={tier === t}
                className={tier === t ? 'btn-primary btn-sm' : 'btn-secondary btn-sm'}
                onClick={() => setTier(t)}
              >
                {t}
              </button>
            ))}
          </div>
        </div>

        <div className="tier-preview-box" data-testid="tier-preview-panel">
          <div className="inline-header">
            <strong>{TIER_INFO[tier].title}</strong>
            <span className="pill pill-info">{TIER_INFO[tier].uiMode}</span>
          </div>
          <p className="small muted">{TIER_INFO[tier].subtitle}</p>
          <p className="small">
            <strong>Transport:</strong> {TIER_INFO[tier].transport}
          </p>
          {tier === 'L0' && (
            <pre className="mono preview-code" data-testid="l0-preview">
{`[L0 Plain Text Output · <=16KB Payload Budget]
Capability: ${pack.capability.id}
Summary: 2 low-stock SKUs | Total Qty: ${totalQty} | Discount: ${discountRate}
Confirm Link (1-time stateful H5): https://hub.internal.corp/h5/ws/sim-001?token=ot_***`}
            </pre>
          )}
          {tier === 'L2' && (
            <div className="l2-card-preview" data-testid="l2-preview">
              <div className="small">
                <strong>WeCom Template Card</strong> · {pack.capability.surface.title}
              </div>
              <div className="small muted">
                OAuth2 Silent Login enforces <code>userid == workspace.ownerId</code> ·{' '}
                {pack.capability.surface.components.length} A2UI blocks rendered in Hosted H5 WebView
              </div>
            </div>
          )}
          {tier === 'L3' && (
            <div className="l3-sidebar-preview" data-testid="l3-preview">
              <div className="small">
                <strong>MCP Apps (ui://{pack.capability.surface.surfaceId})</strong> · Live React 19
                Core Catalog Blocks:
              </div>
              <div className="tag-list">
                {pack.capability.surface.components.map((c) => (
                  <span key={c.id} className="tag">
                    {c.componentType}: {c.label}
                  </span>
                ))}
                {pack.capability.surface.customWidgetSlot.enabled && (
                  <span className="tag tag-approval">
                    CustomWidgetSlot: {pack.capability.surface.customWidgetSlot.widgetName} (CSP/SRI)
                  </span>
                )}
              </div>
            </div>
          )}
        </div>

        {/* Simulation Input Controls */}
        <div className="form-grid-4 top-gap">
          <label>
            <span>draft.discount_rate</span>
            <input
              type="number"
              step="0.05"
              aria-label="Simulated discount rate"
              value={discountRate}
              onChange={(e) => setDiscountRate(e.target.value)}
            />
          </label>
          <label>
            <span>draft.total_qty</span>
            <input
              type="number"
              aria-label="Simulated total qty"
              value={totalQty}
              onChange={(e) => setTotalQty(e.target.value)}
            />
          </label>
          <label>
            <span>draft.total_amount</span>
            <input
              type="number"
              aria-label="Simulated total amount"
              value={totalAmount}
              onChange={(e) => setTotalAmount(e.target.value)}
            />
          </label>
          <label>
            <span>draft.store_tier</span>
            <select
              aria-label="Simulated store tier"
              value={storeTier}
              onChange={(e) => setStoreTier(e.target.value)}
            >
              <option value="flagship">flagship</option>
              <option value="standard">standard</option>
            </select>
          </label>
        </div>

        <div className="button-strip top-gap">
          <button
            type="button"
            className="btn-primary"
            onClick={() => executeSimulation('query')}
          >
            Run Local Query Pipeline (--trace)
          </button>
          <button
            type="button"
            className={isProdLocked ? 'btn-danger' : 'btn-secondary'}
            data-testid="simulate-mutation-btn"
            onClick={() => executeSimulation('mutation')}
          >
            {isProdLocked
              ? 'Simulate Mutation Commit (Blocked on Prod)'
              : 'Simulate Mutation Commit'}
          </button>
        </div>
      </div>

      {/* Step Inspector */}
      {runResult && (
        <div className="card" data-testid="step-inspector">
          <div className="card-header-row">
            <h3>
              Step Inspector · {runResult.capabilityId} ({runResult.mode})
            </h3>
            <div className="button-strip">
              <span className={`pill ${runResult.ok ? 'pill-ok' : 'pill-danger'}`}>
                {runResult.ok ? 'SIMULATION PASSED' : runResult.errorCode ?? 'BLOCKED'}
              </span>
              <span className="pill pill-info">Total: {runResult.totalDurationMs}ms</span>
              <span className="pill">Engine: {runResult.engine}</span>
            </div>
          </div>

          {runResult.errorMessage && (
            <div className="notice-danger" role="alert" data-testid="simulation-error-banner">
              <strong>{runResult.errorCode}:</strong> {runResult.errorMessage}
            </div>
          )}

          {runResult.guardrailResults.length > 0 && (
            <div className="guardrail-trace-list">
              <h4>Deterministic CEL Guardrail Trace</h4>
              {runResult.guardrailResults.map((g) => (
                <div
                  key={g.id}
                  className={`guardrail-trace-row ${g.passed ? 'pass' : 'fail'}`}
                >
                  <span>
                    <strong>{g.name}</strong> (<code>{g.celExpr}</code>)
                  </span>
                  <span>{g.passed ? 'PASS' : `BLOCKED — ${g.message}`}</span>
                </div>
              ))}
            </div>
          )}

          <div className="trace-step-list">
            {runResult.steps.map((step) => {
              const isOpen = Boolean(expandedSteps[step.stepId]);
              return (
                <div
                  key={step.stepId}
                  className={`trace-step-card status-${step.status}`}
                  data-testid={`trace-step-${step.stepId}`}
                >
                  <button
                    type="button"
                    className="trace-step-toggle"
                    aria-expanded={isOpen}
                    onClick={() => toggleStepExpand(step.stepId)}
                  >
                    <div className="trace-step-summary">
                      <span className="op-badge">{step.operator}</span>
                      <strong>{step.stepName}</strong>
                      <span className="small muted">
                        ({step.connectorId}/{step.endpointId})
                      </span>
                    </div>
                    <div className="trace-step-metrics">
                      <span className="pill">{step.durationMs}ms</span>
                      {step.fallbackUsed && (
                        <span className="pill pill-warn" data-testid={`fallback-flag-${step.stepId}`}>
                          FALLBACK USED
                        </span>
                      )}
                      {step.nullFields.length > 0 && (
                        <span className="pill pill-info" data-testid={`null-count-${step.stepId}`}>
                          {step.nullFields.length} null field(s)
                        </span>
                      )}
                      <span>{isOpen ? '▾' : '▸'}</span>
                    </div>
                  </button>

                  {isOpen && (
                    <div className="trace-step-body">
                      <div className="trace-meta-row">
                        <div>
                          <strong>Fallback Flag:</strong>{' '}
                          <code>{String(step.fallbackUsed)}</code>
                        </div>
                        <div>
                          <strong>Null Values:</strong>{' '}
                          <code>
                            {step.nullFields.length > 0 ? step.nullFields.join(', ') : '(none)'}
                          </code>
                        </div>
                        <div>
                          <strong>Duration:</strong> <code>{step.durationMs}ms</code>
                        </div>
                      </div>

                      {step.celTrace && (
                        <div className="cel-trace-box" data-testid={`cel-trace-${step.stepId}`}>
                          <strong>CEL Trace:</strong> <code>{step.celTrace.expr}</code> ⇒{' '}
                          <code>{String(step.celTrace.result)}</code> (matched:{' '}
                          <code>{String(step.celTrace.matched)}</code>)
                        </div>
                      )}

                      <div className="dual-view-grid">
                        <div>
                          <div className="small">
                            <strong>Step Input</strong>
                          </div>
                          <pre className="mono trace-json">
                            {JSON.stringify(step.input, null, 2)}
                          </pre>
                        </div>
                        <div>
                          <div className="small">
                            <strong>Step Output</strong>
                          </div>
                          <pre className="mono trace-json">
                            {JSON.stringify(step.output, null, 2)}
                          </pre>
                        </div>
                      </div>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      )}

      {/* Git Pack Export & Submit-for-Review */}
      <div className="card" data-testid="git-export-submit-card">
        <div className="card-header-row">
          <h3>Git Pack Export &amp; Submit-for-Review to Hub Admin Console</h3>
          <span className="pill pill-info">No Prod Approval Power in FDE Studio</span>
        </div>
        <div className="form-grid-2">
          <label>
            <span>Local Git Pack Directory</span>
            <input
              type="text"
              value={packDir}
              onChange={(e) => setPackDir(e.target.value)}
            />
          </label>
          <label>
            <span>Hub Admin Console URL</span>
            <input
              type="text"
              value={adminConsoleUrl}
              onChange={(e) => setAdminConsoleUrl(e.target.value)}
            />
          </label>
        </div>

        <div className="button-strip top-gap">
          <button type="button" className="btn-secondary" onClick={handleValidate}>
            Run fde-cli validate
          </button>
          <button type="button" className="btn-secondary" onClick={handleExportGitPack}>
            Export Git Pack Files
          </button>
          <button type="button" className="btn-primary" onClick={handleSubmitForReview}>
            Submit Pack for Review to Hub Admin Console
          </button>
        </div>

        {validationResult && (
          <div
            className={`top-gap ${validationResult.valid ? 'notice-ok' : 'notice-danger'}`}
            data-testid="step4-validation-result"
          >
            <strong>
              fde-cli validate ({validationResult.engine}):{' '}
              {validationResult.valid
                ? 'PASSED (0 errors)'
                : `FAILED (${validationResult.issues.filter((i) => i.severity === 'error').length} error(s))`}
            </strong>
            {validationResult.issues.length > 0 && (
              <ul className="issue-list">
                {validationResult.issues.map((issue, i) => (
                  <li key={`${issue.code}-${i}`}>
                    <code>[{issue.code}]</code> ({issue.field}): {issue.message}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        {exportedFiles && (
          <div className="top-gap" data-testid="exported-git-files">
            <div className="button-strip">
              {Object.keys(exportedFiles)
                .sort()
                .map((file) => (
                  <button
                    key={file}
                    type="button"
                    className={`btn-sm ${
                      selectedExportFile === file ? 'btn-primary' : 'btn-secondary'
                    }`}
                    onClick={() => setSelectedExportFile(file)}
                  >
                    {file}
                  </button>
                ))}
            </div>
            <pre className="mono trace-json top-gap">{exportedFiles[selectedExportFile]}</pre>
          </div>
        )}

        {reviewBundle && (
          <div className="notice-ok top-gap" data-testid="review-submission-receipt" role="status">
            <strong>Review Bundle Ready for Hub Admin Console</strong>
            <div className="small">
              Pack: <code>{reviewBundle.packId}</code> v{reviewBundle.version} · Target Env:{' '}
              <code>{reviewBundle.targetEnv}</code> · Files: {reviewBundle.filesCount} · Prod
              Secrets: <code>{String(reviewBundle.containsProdSecrets)}</code>
            </div>
            <div className="small muted">
              Endpoint: <code>{reviewBundle.adminConsoleEndpoint}</code> · Checksum:{' '}
              <code>{reviewBundle.checksumSha256.slice(0, 24)}...</code>
            </div>
          </div>
        )}
      </div>
    </section>
  );
};
