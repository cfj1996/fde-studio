import { useCallback, useEffect, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  ClipboardCheck,
  FileDiff,
  FlaskConical,
  ShieldAlert,
  ShieldCheck,
  XCircle,
} from 'lucide-react';
import {
  isValidFormalSemver,
  type ControlPlaneClient,
} from '../api/controlClient';
import type {
  HubEnvironment,
  KnowledgeResolutionAction,
  PackSubmissionDTO,
} from '../api/types';
import { EnvBadge } from '../components/StatusBadges';

interface SubmissionsReviewPageProps {
  client: ControlPlaneClient;
  onDataMutated: () => void;
}

function buildDefaultResolutions(
  submission: PackSubmissionDTO | null,
): Record<string, KnowledgeResolutionAction> {
  if (!submission) return {};
  const map: Record<string, KnowledgeResolutionAction> = {};
  for (const conflict of submission.knowledge_conflicts) {
    map[conflict.doc_id] = conflict.default_resolution === 'overwrite' ? 'overwrite' : 'keep_live';
  }
  return map;
}

function SubmissionStatusBadge({ status }: { status: PackSubmissionDTO['status'] }) {
  if (status === 'approved') {
    return (
      <span className="badge badge-ok" data-testid="submission-status-badge">
        approved
      </span>
    );
  }
  if (status === 'rejected') {
    return (
      <span className="badge badge-danger" data-testid="submission-status-badge">
        rejected
      </span>
    );
  }
  return (
    <span className="badge badge-warn" data-testid="submission-status-badge">
      pending_review
    </span>
  );
}

export function SubmissionsReviewPage({
  client,
  onDataMutated,
}: SubmissionsReviewPageProps) {
  const [submissions, setSubmissions] = useState<PackSubmissionDTO[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [hubEnv, setHubEnv] = useState<HubEnvironment>('prod');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const [formalVersion, setFormalVersion] = useState('');
  const [targetEnv, setTargetEnv] = useState<HubEnvironment>('prod');
  const [resolutions, setResolutions] = useState<Record<string, KnowledgeResolutionAction>>({});
  const [rejectReason, setRejectReason] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const loadData = useCallback(
    async (preserveSelectionId?: string | null) => {
      setLoading(true);
      setError(null);
      try {
        const [list, status] = await Promise.all([
          client.listSubmissions(),
          client.getStatusSummary().catch(() => null),
        ]);
        if (status?.hubEnv) {
          setHubEnv(status.hubEnv);
          setTargetEnv((prev) => prev || status.hubEnv);
        }
        setSubmissions(list);

        const nextSelected =
          (preserveSelectionId ? list.find((s) => s.id === preserveSelectionId) : undefined) ??
          list.find((s) => s.status === 'pending_review') ??
          list[0] ??
          null;

        setSelectedId(nextSelected?.id ?? null);
        if (nextSelected && nextSelected.id !== preserveSelectionId) {
          setResolutions(buildDefaultResolutions(nextSelected));
          setFormalVersion('');
          setRejectReason('');
          if (status?.hubEnv) {
            setTargetEnv(status.hubEnv);
          }
        } else if (nextSelected) {
          setResolutions((prev) => ({
            ...buildDefaultResolutions(nextSelected),
            ...prev,
          }));
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : 'Failed to load submissions');
      } finally {
        setLoading(false);
      }
    },
    [client],
  );

  useEffect(() => {
    void loadData(null);
  }, [loadData]);

  const selected = submissions.find((s) => s.id === selectedId) ?? null;

  const handleSelectSubmission = (sub: PackSubmissionDTO) => {
    setSelectedId(sub.id);
    setResolutions(buildDefaultResolutions(sub));
    setFormalVersion('');
    setRejectReason('');
    setTargetEnv(hubEnv);
    setError(null);
    setNotice(null);
  };

  const handleResolutionChange = (docId: string, action: KnowledgeResolutionAction) => {
    setResolutions((prev) => ({
      ...prev,
      [docId]: action,
    }));
  };

  const handleApprove = async () => {
    if (!selected) return;
    if (!isValidFormalSemver(formalVersion)) {
      setError('Formal Semver version (e.g. 1.2.0) is required before publishing.');
      return;
    }

    setSubmitting(true);
    setError(null);
    setNotice(null);
    try {
      const knowledgeResolutions: Record<string, KnowledgeResolutionAction> = {};
      for (const conflict of selected.knowledge_conflicts) {
        knowledgeResolutions[conflict.doc_id] = resolutions[conflict.doc_id] ?? 'keep_live';
      }

      const updated = await client.approveSubmission(selected.id, {
        formal_version: formalVersion.trim(),
        env: targetEnv,
        knowledge_resolutions: knowledgeResolutions,
      });

      setSubmissions((prev) => prev.map((s) => (s.id === updated.id ? updated : s)));
      setNotice(
        `Approved & published ${updated.pack_id} v${updated.formal_version} to ${targetEnv.toUpperCase()}.`,
      );
      setFormalVersion('');
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to approve submission');
    } finally {
      setSubmitting(false);
    }
  };

  const handleReject = async () => {
    if (!selected || !rejectReason.trim()) return;
    setSubmitting(true);
    setError(null);
    setNotice(null);
    try {
      const updated = await client.rejectSubmission(selected.id, rejectReason.trim());
      setSubmissions((prev) => prev.map((s) => (s.id === updated.id ? updated : s)));
      setNotice(`Rejected submission ${updated.id} (${updated.pack_id}).`);
      setRejectReason('');
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to reject submission');
    } finally {
      setSubmitting(false);
    }
  };

  if (loading && submissions.length === 0) {
    return <div className="muted">Loading FDE pack submissions review queue...</div>;
  }

  const pendingCount = submissions.filter((s) => s.status === 'pending_review').length;
  const allChecksPassed = selected ? selected.validation_checks.every((c) => c.passed) : false;
  const semverValid = isValidFormalSemver(formalVersion);

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>Pack Submissions Review Queue</h1>
          <p className="page-subtitle">
            Review draft Business Packs submitted by FDE Studio, inspect 5-gate validation &amp;
            simulation reports, resolve Governed Rule KB hot-edit conflicts (defaulting to Keep
            Live), and stamp formal Semver versions for publication.
          </p>
        </div>
        <div className="btn-row">
          <EnvBadge env={hubEnv} labelPrefix="Hub Env" />
          <span className="badge badge-warn">{pendingCount} Pending Review</span>
        </div>
      </div>

      {error && (
        <div className="callout callout-danger" role="alert">
          <ShieldAlert size={16} />
          <div>{error}</div>
        </div>
      )}

      {notice && (
        <div className="callout callout-ok" role="status">
          <CheckCircle2 size={16} />
          <div>{notice}</div>
        </div>
      )}

      <div className="master-detail">
        {/* Left Queue */}
        <section className="card" aria-label="Submissions Queue">
          <div className="card-header">
            <h2 className="card-title">
              <ClipboardCheck size={16} />
              Submissions ({submissions.length})
            </h2>
          </div>
          <div className="card-body list-stack">
            {submissions.length === 0 ? (
              <div className="muted">No FDE pack submissions received yet.</div>
            ) : (
              submissions.map((sub) => (
                <button
                  key={sub.id}
                  type="button"
                  data-testid={`submission-item-${sub.id}`}
                  className={`list-item-btn ${sub.id === selectedId ? 'selected' : ''}`}
                  onClick={() => handleSelectSubmission(sub)}
                >
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      gap: 8,
                    }}
                  >
                    <strong>{sub.pack_id}</strong>
                    <span
                      className={`badge ${
                        sub.status === 'approved'
                          ? 'badge-ok'
                          : sub.status === 'rejected'
                            ? 'badge-danger'
                            : 'badge-warn'
                      }`}
                    >
                      {sub.status}
                    </span>
                  </div>
                  <div className="mono muted">
                    {sub.formal_version ? `v${sub.formal_version}` : sub.draft_version} · by{' '}
                    {sub.submitted_by}
                  </div>
                  {sub.knowledge_conflicts.length > 0 && (
                    <div>
                      <span className="badge badge-warn">
                        <AlertTriangle size={11} />
                        {sub.knowledge_conflicts.length} KB Conflict
                        {sub.knowledge_conflicts.length > 1 ? 's' : ''}
                      </span>
                    </div>
                  )}
                </button>
              ))
            )}
          </div>
        </section>

        {/* Right Detail & Approval Workbench */}
        {selected ? (
          <section
            className="card"
            aria-label="Submission Review Details"
            data-testid="submission-detail"
          >
            <div className="card-header">
              <div>
                <h2 className="card-title">
                  {selected.pack_id}{' '}
                  <span className="mono">
                    {selected.formal_version ? `v${selected.formal_version}` : selected.draft_version}
                  </span>
                </h2>
                <div className="muted" style={{ marginTop: 4 }}>
                  Submission <span className="mono">{selected.id}</span> · ns:{' '}
                  <span className="mono">{selected.namespace}</span> · submitted by{' '}
                  <strong>{selected.submitted_by}</strong>
                </div>
              </div>
              <SubmissionStatusBadge status={selected.status} />
            </div>

            <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
              {/* Summary & Archive Integrity */}
              <div>
                <div style={{ fontWeight: 600, marginBottom: 4 }}>Change Summary</div>
                <div>{selected.change_summary}</div>
                <div className="muted mono" style={{ marginTop: 6 }}>
                  Archive SHA-256: {selected.archive_sha256.slice(0, 16)}... ·{' '}
                  {(selected.archive_size_bytes / 1024).toFixed(1)} KB
                </div>
              </div>

              {/* Yellow Rule KB Conflict Alert */}
              {selected.knowledge_conflicts.length > 0 && (
                <div
                  style={{ display: 'flex', flexDirection: 'column', gap: 12 }}
                  data-testid="kb-conflicts-section"
                >
                  <div className="callout callout-warn" role="alert">
                    <AlertTriangle size={18} />
                    <div>
                      <strong>
                        Rule KB Conflict Detected ({selected.knowledge_conflicts.length} doc
                        {selected.knowledge_conflicts.length > 1 ? 's' : ''}):
                      </strong>{' '}
                      Online hot-edited Rule KB document(s) have a newer revision than the
                      submitted pack&apos;s <code>base_revision</code>. Per governance policy,
                      resolution defaults to <strong>Keep Live Hot-Edited Version</strong>; pack
                      rollbacks never revert hot-edited rules.
                    </div>
                  </div>

                  {selected.knowledge_conflicts.map((conflict) => {
                    const currentChoice =
                      selected.status === 'pending_review'
                        ? (resolutions[conflict.doc_id] ?? 'keep_live')
                        : (selected.applied_knowledge_resolutions?.[conflict.doc_id] ?? 'keep_live');

                    return (
                      <div
                        key={conflict.doc_id}
                        className="conflict-card"
                        data-testid={`kb-conflict-${conflict.doc_id}`}
                      >
                        <div
                          style={{
                            display: 'flex',
                            justifyContent: 'space-between',
                            alignItems: 'center',
                            gap: 8,
                            flexWrap: 'wrap',
                          }}
                        >
                          <div>
                            <strong>{conflict.title}</strong>{' '}
                            <span className="mono muted">({conflict.doc_id})</span>
                          </div>
                          <div className="btn-row">
                            <span className="badge badge-warn">
                              base_revision: v{conflict.base_revision}
                            </span>
                            <span className="badge badge-info">
                              live_revision: v{conflict.live_revision}
                            </span>
                          </div>
                        </div>

                        <div className="muted">
                          Live hot-edit by <strong>{conflict.live_updated_by}</strong> at{' '}
                          <span className="mono">{conflict.live_updated_at}</span>
                        </div>

                        <div className="diff-grid">
                          <div className="diff-pane">
                            <div className="diff-pane-title">
                              Live Hot-Edited Version (v{conflict.live_revision})
                            </div>
                            <pre>{conflict.live_content_md}</pre>
                          </div>
                          <div className="diff-pane">
                            <div className="diff-pane-title">
                              Submitted Pack Draft (base v{conflict.base_revision})
                            </div>
                            <pre>{conflict.submitted_content_md}</pre>
                          </div>
                        </div>

                        {selected.status === 'pending_review' ? (
                          <div
                            className="radio-group-row"
                            role="radiogroup"
                            aria-label={`Resolution for ${conflict.doc_id}`}
                          >
                            <label
                              className={`radio-option ${
                                currentChoice === 'keep_live' ? 'selected' : ''
                              }`}
                            >
                              <input
                                type="radio"
                                name={`kb-resolution-${conflict.doc_id}`}
                                value="keep_live"
                                checked={currentChoice === 'keep_live'}
                                onChange={() =>
                                  handleResolutionChange(conflict.doc_id, 'keep_live')
                                }
                              />
                              Keep Live Hot-Edited Version (Recommended)
                            </label>
                            <label
                              className={`radio-option ${
                                currentChoice === 'overwrite' ? 'selected' : ''
                              }`}
                            >
                              <input
                                type="radio"
                                name={`kb-resolution-${conflict.doc_id}`}
                                value="overwrite"
                                checked={currentChoice === 'overwrite'}
                                onChange={() =>
                                  handleResolutionChange(conflict.doc_id, 'overwrite')
                                }
                              />
                              Overwrite with Submitted Doc
                            </label>
                          </div>
                        ) : (
                          <div className="muted">
                            Applied resolution:{' '}
                            <strong className="mono">{currentChoice}</strong>
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {/* 5-Gate Pre-Submission Validation Checks */}
              <div data-testid="submission-validation-checks">
                <div
                  style={{
                    display: 'flex',
                    justifyContent: 'space-between',
                    alignItems: 'center',
                    marginBottom: 8,
                  }}
                >
                  <h3 className="card-title" style={{ fontSize: 14 }}>
                    <ShieldCheck size={15} />
                    5-Gate Pre-Submission Validation
                  </h3>
                  <span className={`badge ${allChecksPassed ? 'badge-ok' : 'badge-danger'}`}>
                    {selected.validation_checks.filter((c) => c.passed).length}/
                    {selected.validation_checks.length} Passed
                  </span>
                </div>
                <div className="list-stack">
                  {selected.validation_checks.map((check) => (
                    <div
                      key={check.id}
                      style={{
                        display: 'flex',
                        alignItems: 'flex-start',
                        gap: 8,
                        padding: '8px 10px',
                        borderRadius: 6,
                        border: '1px solid var(--border-subtle)',
                        background: check.passed ? '#f8fafc' : '#fef2f2',
                      }}
                    >
                      {check.passed ? (
                        <CheckCircle2 size={15} color="#047857" style={{ flexShrink: 0, marginTop: 2 }} />
                      ) : (
                        <XCircle size={15} color="#b91c1c" style={{ flexShrink: 0, marginTop: 2 }} />
                      )}
                      <div>
                        <div style={{ fontWeight: 600, fontSize: 13 }}>{check.name}</div>
                        <div className="muted">{check.detail}</div>
                      </div>
                    </div>
                  ))}
                </div>
              </div>

              {/* Local Simulation Summary */}
              <div data-testid="submission-simulation-summary">
                <div
                  style={{
                    display: 'flex',
                    justifyContent: 'space-between',
                    alignItems: 'center',
                    marginBottom: 8,
                  }}
                >
                  <h3 className="card-title" style={{ fontSize: 14 }}>
                    <FlaskConical size={15} />
                    Local Simulation Fixture Summary
                  </h3>
                  <span
                    className={`badge ${
                      selected.simulation_summary.failed_cases === 0 ? 'badge-ok' : 'badge-danger'
                    }`}
                  >
                    {selected.simulation_summary.passed_cases}/
                    {selected.simulation_summary.total_cases} Passed
                  </span>
                </div>
                <div className="table-wrap">
                  <table className="data-table">
                    <thead>
                      <tr>
                        <th>Scenario</th>
                        <th>Capability</th>
                        <th>Status</th>
                        <th>Verification Note</th>
                      </tr>
                    </thead>
                    <tbody>
                      {selected.simulation_summary.scenarios.map((sc) => (
                        <tr key={`${sc.capability_id}-${sc.name}`}>
                          <td>{sc.name}</td>
                          <td className="mono">{sc.capability_id}</td>
                          <td>
                            <span
                              className={`badge ${
                                sc.status === 'passed' ? 'badge-ok' : 'badge-danger'
                              }`}
                            >
                              {sc.status}
                            </span>
                          </td>
                          <td className="muted">{sc.note ?? '—'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>

              {/* Pack Diff Viewer */}
              <div data-testid="submission-pack-diff">
                <h3 className="card-title" style={{ fontSize: 14, marginBottom: 8 }}>
                  <FileDiff size={15} />
                  Structured Pack Diff (vs{' '}
                  <span className="mono">
                    {selected.pack_diff.previous_version
                      ? `v${selected.pack_diff.previous_version}`
                      : 'initial'}
                  </span>
                  )
                </h3>
                <div className="grid-2">
                  <div
                    style={{
                      border: '1px solid var(--border-subtle)',
                      borderRadius: 6,
                      padding: 12,
                    }}
                  >
                    <div style={{ fontWeight: 600, fontSize: 12.5, marginBottom: 6 }}>
                      Capabilities &amp; Guardrails
                    </div>
                    <div className="muted">
                      Added:{' '}
                      <span className="mono">
                        {selected.pack_diff.capabilities_added.join(', ') || 'none'}
                      </span>
                    </div>
                    <div className="muted">
                      Modified:{' '}
                      <span className="mono">
                        {selected.pack_diff.capabilities_modified.join(', ') || 'none'}
                      </span>
                    </div>
                    <div className="muted">
                      Removed:{' '}
                      <span className="mono">
                        {selected.pack_diff.capabilities_removed.join(', ') || 'none'}
                      </span>
                    </div>
                    {selected.pack_diff.guardrails_summary.length > 0 && (
                      <ul style={{ margin: '8px 0 0', paddingLeft: 18, fontSize: 12 }}>
                        {selected.pack_diff.guardrails_summary.map((g) => (
                          <li key={g} className="mono">
                            {g}
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                  <div
                    style={{
                      border: '1px solid var(--border-subtle)',
                      borderRadius: 6,
                      padding: 12,
                    }}
                  >
                    <div style={{ fontWeight: 600, fontSize: 12.5, marginBottom: 6 }}>
                      Bindings, Cross-Pack Refs &amp; Precompiled Widgets
                    </div>
                    <div className="muted">
                      Connector Refs:{' '}
                      <span className="mono">
                        {selected.pack_diff.connector_refs.join(', ') || 'none'}
                      </span>
                    </div>
                    <div className="muted">
                      Cross-Pack Refs:{' '}
                      <span className="mono">
                        {selected.pack_diff.pack_refs.join(', ') || 'none'}
                      </span>
                    </div>
                    <div className="muted" style={{ marginTop: 6 }}>
                      Widgets:{' '}
                      {selected.pack_diff.widgets_bundled.length === 0 ? (
                        <span>none</span>
                      ) : (
                        selected.pack_diff.widgets_bundled.map((w) => (
                          <div key={w.slot_id} className="mono">
                            {w.slot_id} ({w.gzip_kb} KB · {w.sri_hash.slice(0, 22)}...)
                          </div>
                        ))
                      )}
                    </div>
                  </div>
                </div>
              </div>

              {/* Approval / Rejection Controls */}
              {selected.status === 'pending_review' ? (
                <div
                  style={{
                    borderTop: '1px solid var(--border-subtle)',
                    paddingTop: 16,
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 16,
                  }}
                >
                  <div className="form-grid">
                    <div className="form-field">
                      <label htmlFor="formal-version-input">
                        Formal Semver Version (Required to Publish)
                      </label>
                      <input
                        id="formal-version-input"
                        data-testid="formal-version-input"
                        type="text"
                        className="input mono"
                        placeholder="e.g. 1.2.0"
                        value={formalVersion}
                        onChange={(e) => setFormalVersion(e.target.value)}
                      />
                      {formalVersion.trim() && !semverValid && (
                        <span style={{ color: '#b91c1c', fontSize: 12 }}>
                          Must be a valid formal Semver (e.g. 1.2.0); draft versions are rejected.
                        </span>
                      )}
                    </div>

                    <div className="form-field">
                      <label htmlFor="target-env-select">Target Environment</label>
                      <select
                        id="target-env-select"
                        data-testid="target-env-select"
                        className="select"
                        value={targetEnv}
                        onChange={(e) => setTargetEnv(e.target.value as HubEnvironment)}
                      >
                        <option value="dev">dev</option>
                        <option value="staging">staging</option>
                        <option value="prod">prod</option>
                      </select>
                    </div>
                  </div>

                  <div className="btn-row">
                    <button
                      type="button"
                      className="btn btn-primary"
                      data-testid="approve-submission-btn"
                      disabled={!semverValid || !allChecksPassed || submitting}
                      onClick={() => void handleApprove()}
                    >
                      <CheckCircle2 size={15} />
                      {submitting ? 'Publishing...' : 'Approve & Publish'}
                    </button>
                  </div>

                  <div
                    style={{
                      borderTop: '1px dashed var(--border-subtle)',
                      paddingTop: 12,
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 8,
                    }}
                  >
                    <div className="form-field">
                      <label htmlFor="reject-reason-input">Rejection Reason</label>
                      <input
                        id="reject-reason-input"
                        data-testid="reject-reason-input"
                        type="text"
                        className="input"
                        placeholder="Explain required fixes before rejecting submission..."
                        value={rejectReason}
                        onChange={(e) => setRejectReason(e.target.value)}
                      />
                    </div>
                    <div className="btn-row">
                      <button
                        type="button"
                        className="btn btn-danger"
                        data-testid="reject-submission-btn"
                        disabled={!rejectReason.trim() || submitting}
                        onClick={() => void handleReject()}
                      >
                        <XCircle size={15} />
                        Reject Submission
                      </button>
                    </div>
                  </div>
                </div>
              ) : selected.status === 'approved' ? (
                <div className="callout callout-ok">
                  <CheckCircle2 size={16} />
                  <div>
                    Published as <strong>v{selected.formal_version}</strong> to{' '}
                    <strong>{(selected.target_env ?? hubEnv).toUpperCase()}</strong> by{' '}
                    <strong>{selected.reviewed_by ?? 'admin'}</strong>.
                  </div>
                </div>
              ) : (
                <div className="callout callout-danger">
                  <XCircle size={16} />
                  <div>
                    <strong>Rejected by {selected.reviewed_by ?? 'admin'}:</strong>{' '}
                    {selected.rejection_reason}
                  </div>
                </div>
              )}
            </div>
          </section>
        ) : (
          <section className="card">
            <div className="card-body muted">Select a submission from the queue to inspect.</div>
          </section>
        )}
      </div>
    </div>
  );
}
