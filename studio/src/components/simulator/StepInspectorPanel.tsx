import React, { useMemo, useState } from 'react';
import type {
  Capability,
  EnrichedStepTrace,
  KnowledgeDocSpec,
  RunPipelineReport,
} from '../../types/packContract';

export interface StepInspectorPanelProps {
  report: RunPipelineReport | null;
  capability?: Capability;
  knowledgeDocs?: Record<string, KnowledgeDocSpec>;
  running?: boolean;
  sidecarError?: string | null;
}

function sumDuration(traces: EnrichedStepTrace[]): number {
  return traces.reduce((acc, t) => acc + (t.duration_ms || 0), 0);
}

function resolveDocCitation(
  sourceDocRef: string | undefined,
  knowledgeDocs: Record<string, KnowledgeDocSpec> | undefined,
): { title?: string; excerpt?: string } | null {
  if (!sourceDocRef || !knowledgeDocs) return null;
  const [docId, anchor] = sourceDocRef.split('#');
  const doc = knowledgeDocs[docId];
  if (!doc) return null;
  const lines = (doc.content ?? '').split('\n');
  let excerpt = '';
  if (anchor) {
    const idx = lines.findIndex((line) => line.toLowerCase().includes(anchor.toLowerCase()));
    if (idx >= 0) {
      excerpt = lines
        .slice(idx, idx + 4)
        .filter((l) => l.trim().length > 0)
        .join(' ');
    }
  }
  if (!excerpt) {
    excerpt = lines
      .filter((l) => l.trim().length > 0)
      .slice(0, 3)
      .join(' ');
  }
  return { title: doc.title ?? doc.doc_id, excerpt };
}

interface TraceNodeItemProps {
  trace: EnrichedStepTrace;
  depth: number;
  expandedMap: Record<string, boolean>;
  onToggle: (key: string, currentExpanded: boolean) => void;
  pathKey: string;
}

const TraceNodeItem: React.FC<TraceNodeItemProps> = ({
  trace,
  depth,
  expandedMap,
  onToggle,
  pathKey,
}) => {
  const hasChildren = Boolean(trace.children && trace.children.length > 0);
  const expanded = expandedMap[pathKey] ?? depth === 0;
  const statusClass = trace.error
    ? 'status-blocked'
    : trace.fallback_used
      ? 'status-fallback'
      : 'status-ok';

  return (
    <div
      className={`trace-step-card ${statusClass}`}
      style={{ marginLeft: depth * 18 }}
      data-testid={`trace-step-${trace.step_id}`}
      data-depth={depth}
    >
      <button
        type="button"
        className="trace-step-toggle"
        data-testid={`trace-toggle-${trace.step_id}`}
        aria-expanded={expanded}
        onClick={() => onToggle(pathKey, expanded)}
      >
        <div className="trace-step-summary">
          <span className="op-badge">{trace.op}</span>
          <strong className="mono">{trace.step_id}</strong>
          {depth > 0 && <span className="pill pill-info">Cross-Pack / Child</span>}
          {hasChildren && (
            <span className="pill pill-info">{trace.children!.length} child trace(s)</span>
          )}
          {trace.fallback_used && <span className="pill pill-warn">FALLBACK USED</span>}
          {trace.error && <span className="pill pill-danger">ERROR</span>}
        </div>
        <div className="trace-step-metrics">
          {trace.authorization_stripped && (
            <span
              className="pill pill-ok"
              data-testid={`auth-stripped-badge-${trace.step_id}`}
            >
              Authorization: STRIPPED (No Token Passthrough)
            </span>
          )}
          {trace.null_fields && trace.null_fields.length > 0 && (
            <span className="pill pill-warn" data-testid={`null-fields-count-${trace.step_id}`}>
              {trace.null_fields.length} null field(s)
            </span>
          )}
          <span className="small muted mono">{trace.duration_ms}ms</span>
          <span className="small muted">{expanded ? '▾' : '▸'}</span>
        </div>
      </button>

      {expanded && (
        <div className="trace-step-body">
          {trace.request_url && (
            <div className="trace-meta-row">
              <span>
                <strong>Request URL:</strong>{' '}
                <code className="mono" data-testid={`trace-url-${trace.step_id}`}>
                  {trace.request_url}
                </code>
              </span>
            </div>
          )}

          {trace.authorization_stripped && (
            <div className="notice-ok" style={{ padding: '6px 10px', fontSize: 12 }}>
              <strong>Security Check:</strong>{' '}
              <code className="mono">Authorization: STRIPPED (No Token Passthrough)</code> verified
              on outbound connector request.
            </div>
          )}

          {trace.sanitized_headers && Object.keys(trace.sanitized_headers).length > 0 && (
            <div>
              <div className="small muted">Sanitized Outbound Headers</div>
              <pre className="mono trace-json" data-testid={`trace-headers-${trace.step_id}`}>
                {JSON.stringify(trace.sanitized_headers, null, 2)}
              </pre>
            </div>
          )}

          {trace.null_fields && trace.null_fields.length > 0 && (
            <div
              className="notice-warn"
              style={{ marginBottom: 0 }}
              data-testid={`trace-null-fields-${trace.step_id}`}
            >
              <strong>Null / Missing Fields:</strong>{' '}
              {trace.null_fields.map((field) => (
                <span key={field} className="null-field-badge mono">
                  {field}
                </span>
              ))}
            </div>
          )}

          {trace.error && (
            <div className="notice-danger" role="alert">
              <strong>Step Error:</strong> {trace.error}
            </div>
          )}

          <div className="dual-view-grid">
            <div>
              <div className="small muted">Step Input</div>
              <pre className="mono trace-json">
                {JSON.stringify(trace.input ?? {}, null, 2)}
              </pre>
            </div>
            <div>
              <div className="small muted">Step Output</div>
              <pre className="mono trace-json">
                {JSON.stringify(trace.output ?? {}, null, 2)}
              </pre>
            </div>
          </div>

          {hasChildren && (
            <div
              className="trace-children-group"
              data-testid={`trace-children-${trace.step_id}`}
            >
              <div className="small muted" style={{ marginBottom: 6 }}>
                Nested Child / Cross-Pack Traces ({trace.children!.length})
              </div>
              <div className="trace-step-list">
                {trace.children!.map((child, idx) => (
                  <TraceNodeItem
                    key={`${pathKey}.${child.step_id}.${idx}`}
                    trace={child}
                    depth={depth + 1}
                    expandedMap={expandedMap}
                    onToggle={onToggle}
                    pathKey={`${pathKey}.${child.step_id}.${idx}`}
                  />
                ))}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
};

export const StepInspectorPanel: React.FC<StepInspectorPanelProps> = ({
  report,
  capability,
  knowledgeDocs,
  running = false,
  sidecarError = null,
}) => {
  const [expandedMap, setExpandedMap] = useState<Record<string, boolean>>({});

  const toggleNode = (key: string, currentExpanded: boolean) => {
    setExpandedMap((prev) => ({
      ...prev,
      [key]: !currentExpanded,
    }));
  };

  const totalDurationMs = useMemo(() => (report ? sumDuration(report.traces) : 0), [report]);
  const traceparent = useMemo(() => {
    const tid = (report?.trace_id || '4bf92f3577b34da6a3ce929d0e0e4736').replace(/[^a-fA-F0-9]/g, '');
    const padded = tid.padEnd(32, '0').slice(0, 32);
    return `00-${padded}-00f067aa0ba902b7-01`;
  }, [report?.trace_id]);

  const anyGuardrailBlocked = Boolean(report?.guardrail_results.some((g) => !g.passed));
  const dlpRules = capability?.dlp_rules ?? [];

  return (
    <section
      className="card"
      data-testid="step-inspector"
      aria-label="Step Inspector X-Ray Debug Panel"
    >
      <div className="card-header-row">
        <div>
          <h3 style={{ margin: 0 }}>Step Inspector (X-Ray Pipeline Trace)</h3>
          <div className="small muted">
            Real <code className="mono">fde-cli run-pipeline --trace</code> diagnostics
          </div>
        </div>
        {report && (
          <div className="button-strip">
            <span
              className={`pill ${
                report.manual_review_lock?.locked
                  ? 'pill-warn'
                  : report.ok
                    ? 'pill-ok'
                    : 'pill-danger'
              }`}
              data-testid="inspector-status-pill"
            >
              {report.manual_review_lock?.locked
                ? 'MANUAL REVIEW LOCK'
                : report.ok
                  ? 'SIMULATION PASSED'
                  : 'SIMULATION BLOCKED'}
            </span>
            <span className="pill pill-info mono">{totalDurationMs}ms</span>
          </div>
        )}
      </div>

      {sidecarError && (
        <div className="notice-danger" role="alert" data-testid="sidecar-error-banner">
          <strong>Sidecar Execution Error:</strong> {sidecarError}
        </div>
      )}

      {running && (
        <div className="notice-warn" role="status">
          Executing local <code className="mono">fde-cli run-pipeline --trace</code>...
        </div>
      )}

      {!report && !running && !sidecarError && (
        <div className="sub-card small muted" data-testid="inspector-empty-state">
          Run a local query or commit scenario on the left to inspect outbound URLs, stripped{' '}
          <code className="mono">Authorization</code> headers, nested cross-pack traces, yellow{' '}
          <code className="mono">null_fields</code>, and CEL guardrail citations.
        </div>
      )}

      {report && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div className="trace-meta-row bound-box">
            <span>
              <strong>traceparent:</strong>{' '}
              <code className="mono" data-testid="inspector-traceparent">
                {traceparent}
              </code>
            </span>
            <span>
              <strong>Steps:</strong> {report.traces.length}
            </span>
            {report.error_code && (
              <span>
                <strong>Error Code:</strong>{' '}
                <code className="mono" style={{ color: '#fca5a5' }}>
                  {report.error_code}
                </code>
              </span>
            )}
          </div>

          {!report.ok && report.error_message && (
            <div className="notice-danger" role="alert" data-testid="simulation-error-banner">
              <strong>{report.error_code || 'EXECUTION_FAILED'}:</strong> {report.error_message}
            </div>
          )}

          {/* Non-idempotent write timeout anti-duplicate lock card */}
          {report.manual_review_lock?.locked && (
            <div
              className="prod-block-banner"
              role="alert"
              data-testid="manual-review-lock-card"
            >
              <div className="inline-header" style={{ marginBottom: 4 }}>
                <strong>Anti-Duplicate Write Lock: {report.manual_review_lock.status}</strong>
                <span className="pill pill-warn mono">
                  retry_count: {report.manual_review_lock.retry_count}
                </span>
              </div>
              <div className="small">
                Business Object Key:{' '}
                <code className="mono">
                  {report.manual_review_lock.business_object_key || 'unknown'}
                </code>
              </div>
              <p>{report.manual_review_lock.reason}</p>
            </div>
          )}

          {/* CEL Guardrail Results + source_doc_ref citations */}
          {report.guardrail_results.length > 0 && (
            <div className="sub-card" data-testid="guardrail-results-card">
              <div className="inline-header">
                <strong>CEL Guardrail Evaluations ({report.guardrail_results.length})</strong>
                {anyGuardrailBlocked && (
                  <span className="pill pill-danger" data-testid="zero-downstream-write-badge">
                    0 downstream write calls executed
                  </span>
                )}
              </div>
              <div className="guardrail-trace-list" style={{ marginBottom: 0 }}>
                {report.guardrail_results.map((g) => {
                  const citation = resolveDocCitation(g.source_doc_ref, knowledgeDocs);
                  return (
                    <div
                      key={g.rule_id}
                      className={`guardrail-trace-row ${g.passed ? 'pass' : 'fail'}`}
                      style={{ flexDirection: 'column', gap: 4 }}
                      data-testid={`guardrail-result-${g.rule_id}`}
                    >
                      <div className="inline-header" style={{ marginBottom: 0 }}>
                        <span>
                          <strong>{g.passed ? 'PASS' : 'BLOCKED'}</strong> ·{' '}
                          <code className="mono">{g.rule_id}</code>
                        </span>
                        {g.source_doc_ref && (
                          <span
                            className="pill pill-info mono"
                            data-testid={`guardrail-citation-${g.rule_id}`}
                          >
                            Rule Ref: {g.source_doc_ref}
                          </span>
                        )}
                      </div>
                      <div className="small">{g.message}</div>
                      <div className="small mono" style={{ opacity: 0.85 }}>
                        expr: {g.expr}
                      </div>
                      {citation && (
                        <div className="small" style={{ opacity: 0.9 }}>
                          <strong>{citation.title}:</strong> {citation.excerpt}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {/* DLP Redaction Preview */}
          {dlpRules.length > 0 && (
            <div className="sub-card" data-testid="dlp-redaction-card">
              <div className="inline-header">
                <strong>DLP Redaction Preview ({dlpRules.length} rule(s))</strong>
                <span className="pill pill-info">Output Sanitized</span>
              </div>
              {dlpRules.map((rule, idx) => (
                <div key={rule.id ?? idx} className="small mono">
                  {rule.path}: <span style={{ color: '#fca5a5' }}>138-0013-8000</span> →{' '}
                  <span style={{ color: '#6ee7b7' }}>
                    {rule.action === 'omit' ? '[OMITTED]' : rule.mask_value ?? '***'}
                  </span>
                </div>
              ))}
            </div>
          )}

          {/* Nested Step Traces */}
          <div className="trace-step-list" data-testid="trace-step-list">
            {report.traces.map((trace, idx) => (
              <TraceNodeItem
                key={`${trace.step_id}-${idx}`}
                trace={trace}
                depth={0}
                expandedMap={expandedMap}
                onToggle={toggleNode}
                pathKey={`root.${trace.step_id}.${idx}`}
              />
            ))}
          </div>

          {/* Handoff Candidates */}
          {report.handoff_candidates.length > 0 && (
            <div className="sub-card" data-testid="inspector-handoff-candidates">
              <div className="inline-header">
                <strong>
                  Permission-Filtered Handoff Candidates ({report.handoff_candidates.length})
                </strong>
              </div>
              {report.handoff_candidates.map((cand, idx) => (
                <div key={cand.id ?? cand.target ?? idx} className="bound-box small">
                  <strong className="mono">{cand.title || cand.target}</strong> (
                  <code className="mono">{cand.capability_id || cand.target}</code>) · params:{' '}
                  <code className="mono">{JSON.stringify(cand.mapped_params ?? {})}</code>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </section>
  );
};
