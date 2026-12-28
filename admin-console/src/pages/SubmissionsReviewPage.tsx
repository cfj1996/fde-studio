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
import { useI18n } from '../i18n';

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
  const { t } = useI18n();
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
        setError(err instanceof Error ? err.message : t('submissions.err.load'));
      } finally {
        setLoading(false);
      }
    },
    [client, t],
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
      setError(t('submissions.err.semver'));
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
        t('submissions.notice.approved', {
          packId: updated.pack_id,
          version: updated.formal_version ?? '',
          env: targetEnv.toUpperCase(),
        }),
      );
      setFormalVersion('');
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('submissions.err.approve'));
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
      setNotice(t('submissions.notice.rejected', { id: updated.id, packId: updated.pack_id }));
      setRejectReason('');
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('submissions.err.reject'));
    } finally {
      setSubmitting(false);
    }
  };

  if (loading && submissions.length === 0) {
    return <div className="muted">{t('submissions.loading')}</div>;
  }

  const pendingCount = submissions.filter((s) => s.status === 'pending_review').length;
  const allChecksPassed = selected ? selected.validation_checks.every((c) => c.passed) : false;
  const semverValid = isValidFormalSemver(formalVersion);

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>{t('submissions.title')}</h1>
          <p className="page-subtitle">{t('submissions.subtitle')}</p>
        </div>
        <div className="btn-row">
          <EnvBadge env={hubEnv} labelPrefix={t('submissions.hubEnvPrefix')} />
          <span className="badge badge-warn">
            {t('submissions.pendingBadge', { count: pendingCount })}
          </span>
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
        <section className="card" aria-label={t('submissions.queue.aria')}>
          <div className="card-header">
            <h2 className="card-title">
              <ClipboardCheck size={16} />
              {t('submissions.queue.title', { count: submissions.length })}
            </h2>
          </div>
          <div className="card-body list-stack">
            {submissions.length === 0 ? (
              <div className="muted">{t('submissions.queue.empty')}</div>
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
                    {sub.formal_version ? `v${sub.formal_version}` : sub.draft_version} ·{' '}
                    {t('submissions.queue.by', { author: sub.submitted_by })}
                  </div>
                  {sub.knowledge_conflicts.length > 0 && (
                    <div>
                      <span className="badge badge-warn">
                        <AlertTriangle size={11} />
                        {sub.knowledge_conflicts.length === 1
                          ? t('submissions.queue.conflictBadge', { count: 1 })
                          : t('submissions.queue.conflictBadgePlural', {
                              count: sub.knowledge_conflicts.length,
                            })}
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
            aria-label={t('submissions.detail.aria')}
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
                  {t('submissions.detail.metaSub')} <span className="mono">{selected.id}</span> · ns:{' '}
                  <span className="mono">{selected.namespace}</span> ·{' '}
                  {t('submissions.detail.metaBy')} <strong>{selected.submitted_by}</strong>
                </div>
              </div>
              <SubmissionStatusBadge status={selected.status} />
            </div>

            <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
              {/* Summary & Archive Integrity */}
              <div>
                <div style={{ fontWeight: 600, marginBottom: 4 }}>
                  {t('submissions.detail.changeSummary')}
                </div>
                <div>{selected.change_summary}</div>
                <div className="muted mono" style={{ marginTop: 6 }}>
                  {t('submissions.detail.archiveHash', {
                    hash: selected.archive_sha256.slice(0, 16),
                    kb: (selected.archive_size_bytes / 1024).toFixed(1),
                  })}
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
                        {selected.knowledge_conflicts.length === 1
                          ? t('submissions.conflict.bannerTitle', { count: 1 })
                          : t('submissions.conflict.bannerTitlePlural', {
                              count: selected.knowledge_conflicts.length,
                            })}
                      </strong>{' '}
                      {t('submissions.conflict.bannerBodyBefore')} <code>base_revision</code>
                      {t('submissions.conflict.bannerBodyMid')}{' '}
                      <strong>{t('submissions.conflict.bannerKeepLiveStrong')}</strong>
                      {t('submissions.conflict.bannerBodyAfter')}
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
                          {t('submissions.conflict.liveUpdatedBy')}{' '}
                          <strong>{conflict.live_updated_by}</strong>{' '}
                          {t('submissions.conflict.liveUpdatedAt')}{' '}
                          <span className="mono">{conflict.live_updated_at}</span>
                        </div>

                        <div className="diff-grid">
                          <div className="diff-pane">
                            <div className="diff-pane-title">
                              {t('submissions.conflict.livePane', { rev: conflict.live_revision })}
                            </div>
                            <pre>{conflict.live_content_md}</pre>
                          </div>
                          <div className="diff-pane">
                            <div className="diff-pane-title">
                              {t('submissions.conflict.submittedPane', { rev: conflict.base_revision })}
                            </div>
                            <pre>{conflict.submitted_content_md}</pre>
                          </div>
                        </div>

                        {selected.status === 'pending_review' ? (
                          <div
                            className="radio-group-row"
                            role="radiogroup"
                            aria-label={t('submissions.conflict.radioAria', { docId: conflict.doc_id })}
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
                              {t('submissions.conflict.keepLive')}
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
                              {t('submissions.conflict.overwrite')}
                            </label>
                          </div>
                        ) : (
                          <div className="muted">
                            {t('submissions.conflict.applied')}{' '}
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
                    {t('submissions.checks.title')}
                  </h3>
                  <span className={`badge ${allChecksPassed ? 'badge-ok' : 'badge-danger'}`}>
                    {t('submissions.checks.passed', {
                      passed: selected.validation_checks.filter((c) => c.passed).length,
                      total: selected.validation_checks.length,
                    })}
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
                    {t('submissions.sim.title')}
                  </h3>
                  <span
                    className={`badge ${
                      selected.simulation_summary.failed_cases === 0 ? 'badge-ok' : 'badge-danger'
                    }`}
                  >
                    {t('submissions.sim.passed', {
                      passed: selected.simulation_summary.passed_cases,
                      total: selected.simulation_summary.total_cases,
                    })}
                  </span>
                </div>
                <div className="table-wrap">
                  <table className="data-table">
                    <thead>
                      <tr>
                        <th>{t('submissions.sim.colScenario')}</th>
                        <th>{t('submissions.sim.colCapability')}</th>
                        <th>{t('submissions.sim.colStatus')}</th>
                        <th>{t('submissions.sim.colNote')}</th>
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
                  {t('submissions.diff.titlePrefix')}{' '}
                  <span className="mono">
                    {selected.pack_diff.previous_version
                      ? `v${selected.pack_diff.previous_version}`
                      : t('submissions.diff.initial')}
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
                      {t('submissions.diff.capTitle')}
                    </div>
                    <div className="muted">
                      {t('submissions.diff.added')}{' '}
                      <span className="mono">
                        {selected.pack_diff.capabilities_added.join(', ') || t('common.none')}
                      </span>
                    </div>
                    <div className="muted">
                      {t('submissions.diff.modified')}{' '}
                      <span className="mono">
                        {selected.pack_diff.capabilities_modified.join(', ') || t('common.none')}
                      </span>
                    </div>
                    <div className="muted">
                      {t('submissions.diff.removed')}{' '}
                      <span className="mono">
                        {selected.pack_diff.capabilities_removed.join(', ') || t('common.none')}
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
                      {t('submissions.diff.bindingsTitle')}
                    </div>
                    <div className="muted">
                      {t('submissions.diff.connectorRefs')}{' '}
                      <span className="mono">
                        {selected.pack_diff.connector_refs.join(', ') || t('common.none')}
                      </span>
                    </div>
                    <div className="muted">
                      {t('submissions.diff.packRefs')}{' '}
                      <span className="mono">
                        {selected.pack_diff.pack_refs.join(', ') || t('common.none')}
                      </span>
                    </div>
                    <div className="muted" style={{ marginTop: 6 }}>
                      {t('submissions.diff.widgets')}{' '}
                      {selected.pack_diff.widgets_bundled.length === 0 ? (
                        <span>{t('common.none')}</span>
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
                        {t('submissions.action.versionLabel')}
                      </label>
                      <input
                        id="formal-version-input"
                        data-testid="formal-version-input"
                        type="text"
                        className="input mono"
                        placeholder={t('submissions.action.versionPlaceholder')}
                        value={formalVersion}
                        onChange={(e) => setFormalVersion(e.target.value)}
                      />
                      {formalVersion.trim() && !semverValid && (
                        <span style={{ color: '#b91c1c', fontSize: 12 }}>
                          {t('submissions.action.versionErr')}
                        </span>
                      )}
                    </div>

                    <div className="form-field">
                      <label htmlFor="target-env-select">
                        {t('submissions.action.targetEnvLabel')}
                      </label>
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
                      {submitting
                        ? t('submissions.action.publishingBtn')
                        : t('submissions.action.approveBtn')}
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
                      <label htmlFor="reject-reason-input">
                        {t('submissions.action.rejectLabel')}
                      </label>
                      <input
                        id="reject-reason-input"
                        data-testid="reject-reason-input"
                        type="text"
                        className="input"
                        placeholder={t('submissions.action.rejectPlaceholder')}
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
                        {t('submissions.action.rejectBtn')}
                      </button>
                    </div>
                  </div>
                </div>
              ) : selected.status === 'approved' ? (
                <div className="callout callout-ok">
                  <CheckCircle2 size={16} />
                  <div>
                    {t('submissions.status.approvedText', {
                      version: `v${selected.formal_version ?? ''}`,
                      env: (selected.target_env ?? hubEnv).toUpperCase(),
                      by: selected.reviewed_by ?? 'admin',
                    })}
                  </div>
                </div>
              ) : (
                <div className="callout callout-danger">
                  <XCircle size={16} />
                  <div>
                    <strong>
                      {t('submissions.status.rejectedText', {
                        by: selected.reviewed_by ?? 'admin',
                      })}
                    </strong>{' '}
                    {selected.rejection_reason}
                  </div>
                </div>
              )}
            </div>
          </section>
        ) : (
          <section className="card">
            <div className="card-body muted">{t('submissions.detail.empty')}</div>
          </section>
        )}
      </div>
    </div>
  );
}
