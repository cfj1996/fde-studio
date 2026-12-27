import { useEffect, useState } from 'react';
import {
  FileSearch,
  Lock,
  PowerOff,
  Search,
  ShieldAlert,
  ShieldCheck,
  Unlock,
} from 'lucide-react';
import type { ControlPlaneClient } from '../api/controlClient';
import type {
  AuditOutcome,
  AuditRecordDTO,
  KillSwitchDTO,
  KillSwitchMode,
  KillSwitchScope,
  ManualReviewDecision,
  ManualReviewLockDTO,
} from '../api/types';
import { OutcomeBadge } from '../components/StatusBadges';
import { ConfirmGuardModal } from '../components/ConfirmGuardModal';

interface AuditKillSwitchPageProps {
  client: ControlPlaneClient;
  onDataMutated: () => void;
}

interface PendingKillSwitchAction {
  target: KillSwitchDTO;
  action: 'activate' | 'deactivate';
  desiredMode: KillSwitchMode;
}

export function AuditKillSwitchPage({
  client,
  onDataMutated,
}: AuditKillSwitchPageProps) {
  const [killSwitches, setKillSwitches] = useState<KillSwitchDTO[]>([]);
  const [locks, setLocks] = useState<ManualReviewLockDTO[]>([]);
  const [auditLogs, setAuditLogs] = useState<AuditRecordDTO[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // Per-switch selected mode before activation
  const [selectedModes, setSelectedModes] = useState<Record<string, KillSwitchMode>>({});
  const [pendingKsAction, setPendingKsAction] = useState<PendingKillSwitchAction | null>(null);
  const [ksSubmitting, setKsSubmitting] = useState(false);

  // Manual review reconcile/unlock modal state
  const [unlockTarget, setUnlockTarget] = useState<ManualReviewLockDTO | null>(null);
  const [unlockDecision, setUnlockDecision] =
    useState<ManualReviewDecision>('abort_and_unlock');
  const [unlockSubmitting, setUnlockSubmitting] = useState(false);

  // Audit filter & expanded diff state
  const [traceFilter, setTraceFilter] = useState('');
  const [outcomeFilter, setOutcomeFilter] = useState<AuditOutcome | 'all'>('all');
  const [packFilter, setPackFilter] = useState('');
  const [expandedAuditId, setExpandedAuditId] = useState<string | null>(null);

  const loadAll = async (customTrace?: string, customOutcome?: AuditOutcome | 'all', customPack?: string) => {
    setLoading(true);
    setError(null);
    try {
      const [ks, manualLocks, audits] = await Promise.all([
        client.listKillSwitches(),
        client.listManualReviewLocks(),
        client.listAuditLogs({
          traceId: customTrace ?? traceFilter,
          outcome: customOutcome ?? outcomeFilter,
          packId: customPack ?? packFilter,
        }),
      ]);
      setKillSwitches(ks);
      setLocks(manualLocks);
      setAuditLogs(audits);
      setSelectedModes((prev) => {
        const next = { ...prev };
        for (const item of ks) {
          if (!next[item.id]) {
            next[item.id] = item.mode;
          }
        }
        return next;
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load governance controls');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client]);

  const handleAuditFilterSubmit = async (e?: React.FormEvent) => {
    e?.preventDefault();
    try {
      const audits = await client.listAuditLogs({
        traceId: traceFilter,
        outcome: outcomeFilter,
        packId: packFilter,
      });
      setAuditLogs(audits);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to query audit log');
    }
  };

  const handleConfirmKillSwitch = async (reason: string) => {
    if (!pendingKsAction) return;
    setKsSubmitting(true);
    setError(null);
    setNotice(null);
    try {
      if (pendingKsAction.action === 'activate') {
        const res = await client.activateKillSwitch({
          id: pendingKsAction.target.id,
          scope: pendingKsAction.target.scope,
          targetId: pendingKsAction.target.targetId,
          targetLabel: pendingKsAction.target.targetLabel,
          mode: pendingKsAction.desiredMode,
          reason,
        });
        setNotice(
          `Kill-Switch ACTIVATED (${res.scope.toUpperCase()} · ${res.targetId} -> ${res.mode.toUpperCase()}). Enforced across Hub replicas within ≤3s.`,
        );
      } else {
        const res = await client.deactivateKillSwitch(pendingKsAction.target.id);
        setNotice(
          `Kill-Switch CLEARED (${res.scope.toUpperCase()} · ${res.targetId}). Normal operations resumed.`,
        );
      }
      setPendingKsAction(null);
      await loadAll();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Kill-switch operation failed');
    } finally {
      setKsSubmitting(false);
    }
  };

  const handleConfirmUnlock = async (note: string) => {
    if (!unlockTarget) return;
    setUnlockSubmitting(true);
    setError(null);
    setNotice(null);
    try {
      const resolved = await client.resolveManualReview(
        unlockTarget.changeId,
        unlockDecision,
        note,
      );
      setNotice(
        `Reconciled & unlocked ${resolved.businessObjectKey} (${resolved.status}). Immutable audit entry written.`,
      );
      setUnlockTarget(null);
      await loadAll();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to unlock manual_review object');
    } finally {
      setUnlockSubmitting(false);
    }
  };

  const renderKillSwitchGroup = (scope: KillSwitchScope, heading: string) => {
    const items = killSwitches.filter((k) => k.scope === scope);
    return (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <div style={{ fontSize: 12.5, fontWeight: 700, textTransform: 'uppercase', color: '#475569' }}>
          {heading}
        </div>
        <div className={scope === 'global' ? '' : 'grid-2'}>
          {items.map((ks) => {
            const desiredMode = selectedModes[ks.id] ?? ks.mode;
            const activeClass = ks.active
              ? ks.mode === 'disabled'
                ? 'active-disabled'
                : 'active-readonly'
              : '';
            return (
              <div
                key={ks.id}
                className={`ks-card ${activeClass}`}
                data-testid={`killswitch-card-${ks.id}`}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 8 }}>
                  <div>
                    <strong>{ks.targetLabel}</strong>
                    <div className="mono muted">{ks.targetId}</div>
                  </div>
                  {ks.active ? (
                    <span
                      className={`badge ${ks.mode === 'disabled' ? 'badge-danger' : 'badge-warn'}`}
                      data-testid={`killswitch-status-${ks.id}`}
                    >
                      ACTIVE · {ks.mode.toUpperCase()}
                    </span>
                  ) : (
                    <span className="badge badge-ok" data-testid={`killswitch-status-${ks.id}`}>
                      NOMINAL
                    </span>
                  )}
                </div>

                {ks.active && (
                  <div className="muted">
                    Reason: <strong>{ks.reason}</strong> (by {ks.activatedBy})
                  </div>
                )}

                <div className="btn-row" style={{ justifyContent: 'space-between' }}>
                  <select
                    aria-label={`Kill-switch mode for ${ks.id}`}
                    className="select"
                    style={{ maxWidth: 190 }}
                    value={desiredMode}
                    onChange={(e) =>
                      setSelectedModes((prev) => ({
                        ...prev,
                        [ks.id]: e.target.value as KillSwitchMode,
                      }))
                    }
                  >
                    <option value="readonly">readonly (block writes)</option>
                    <option value="disabled">disabled (block all)</option>
                  </select>

                  {ks.active ? (
                    <button
                      type="button"
                      className="btn btn-sm"
                      onClick={() =>
                        setPendingKsAction({
                          target: ks,
                          action: 'deactivate',
                          desiredMode,
                        })
                      }
                      data-testid={`killswitch-clear-${ks.id}`}
                    >
                      Clear Switch
                    </button>
                  ) : (
                    <button
                      type="button"
                      className={`btn btn-sm ${desiredMode === 'disabled' ? 'btn-danger' : 'btn-warn'}`}
                      onClick={() =>
                        setPendingKsAction({
                          target: ks,
                          action: 'activate',
                          desiredMode,
                        })
                      }
                      data-testid={`killswitch-activate-${ks.id}`}
                    >
                      <PowerOff size={12} />
                      Trip Switch
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </div>
    );
  };

  if (loading) {
    return <div className="muted">Loading audit, manual review locks, and kill-switches...</div>;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>Audit, Manual Review &amp; 3-Level Kill-Switch</h1>
          <p className="page-subtitle">
            3-second Global / Pack / Capability circuit kill-switches (<code>readonly</code> or{' '}
            <code>disabled</code>), non-idempotent <code>manual_review</code> object-lock
            reconciliation ledger, and immutable PII-masked audit log with{' '}
            <code>X-Hub-Trace-Id</code> search.
          </p>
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
          <ShieldCheck size={16} />
          <div>{notice}</div>
        </div>
      )}

      {/* 3-Level Kill-Switch Board */}
      <section className="card" aria-label="3-Level Kill-Switch Board">
        <div className="card-header">
          <h2 className="card-title">
            <PowerOff size={16} color="#dc2626" />
            3-Level Emergency Kill-Switch Board (Global / Pack / Capability)
          </h2>
          <span className="badge badge-danger">Redis-Backed · ≤3s Propagation</span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
          {renderKillSwitchGroup('global', 'Level 1 · Global Hub Kill-Switch')}
          {renderKillSwitchGroup('pack', 'Level 2 · Business Pack Kill-Switches')}
          {renderKillSwitchGroup('capability', 'Level 3 · Single Capability Kill-Switches')}
        </div>
      </section>

      {/* Non-Idempotent manual_review Object-Lock Ledger */}
      <section className="card" aria-label="Manual Review Object-Lock Ledger">
        <div className="card-header">
          <h2 className="card-title">
            <Lock size={16} color="#d97706" />
            Non-Idempotent <code>manual_review</code> Object-Lock Ledger (
            {locks.filter((l) => l.status === 'locked').length} locked)
          </h2>
          <span className="muted">
            Timeout on <code>idempotent: false</code> never retries — blocks duplicate staging until
            reconciled
          </span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          {locks.map((lock) => (
            <div
              key={lock.changeId}
              data-testid={`manual-lock-${lock.changeId}`}
              style={{
                border: `1px solid ${lock.status === 'locked' ? '#f59e0b' : '#cbd5e1'}`,
                borderRadius: 10,
                padding: 14,
                background: lock.status === 'locked' ? '#fffbeb' : '#ffffff',
                display: 'flex',
                flexDirection: 'column',
                gap: 10,
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', gap: 10, flexWrap: 'wrap' }}>
                <div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                    <strong className="mono">{lock.businessObjectKey}</strong>
                    <span
                      className={`badge ${
                        lock.status === 'locked' ? 'badge-danger' : 'badge-ok'
                      }`}
                      data-testid={`manual-lock-status-${lock.changeId}`}
                    >
                      {lock.status === 'locked' ? 'OBJECT LOCKED (409)' : lock.status}
                    </span>
                    <span className="badge badge-neutral">{lock.changeId}</span>
                  </div>
                  <div className="muted" style={{ marginTop: 4 }}>
                    {lock.packId}::{lock.capabilityId} via <code>{lock.connectorId}</code> · actor{' '}
                    <code>{lock.actorId}</code> · trace <code>{lock.traceId}</code>
                  </div>
                </div>

                {lock.status === 'locked' && (
                  <button
                    type="button"
                    className="btn btn-warn"
                    onClick={() => {
                      setUnlockDecision('abort_and_unlock');
                      setUnlockTarget(lock);
                    }}
                    data-testid={`reconcile-unlock-btn-${lock.changeId}`}
                  >
                    <Unlock size={14} />
                    Reconcile &amp; Unlock
                  </button>
                )}
              </div>

              <div style={{ fontSize: 13 }}>
                <div>
                  <strong>Timeout:</strong> {lock.timeoutReason}
                </div>
                <div>
                  <strong>Readback:</strong> {lock.readbackResult}
                </div>
                {lock.resolutionNote && (
                  <div style={{ marginTop: 4 }}>
                    <strong>Resolution ({lock.resolvedBy}):</strong> {lock.resolutionNote}
                  </div>
                )}
              </div>

              <div className="diff-grid">
                <div className="diff-pane">
                  <div className="diff-pane-title">Frozen Base Snapshot (Before)</div>
                  <pre>{JSON.stringify(lock.frozenDiff.before, null, 2)}</pre>
                </div>
                <div className="diff-pane">
                  <div className="diff-pane-title">Attempted Mutation Payload (After)</div>
                  <pre>{JSON.stringify(lock.frozenDiff.after, null, 2)}</pre>
                </div>
              </div>
            </div>
          ))}
        </div>
      </section>

      {/* Global Immutable Audit Log Viewer */}
      <section className="card" aria-label="Global Immutable Audit Log Viewer">
        <div className="card-header">
          <h2 className="card-title">
            <FileSearch size={16} />
            Global Immutable Audit Log (PII-Masked Diff Snapshots)
          </h2>
          <span className="badge badge-info">Zero Secret Leakage · Append-Only PG Partition</span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <form
            onSubmit={handleAuditFilterSubmit}
            className="form-grid"
            style={{ gridTemplateColumns: '1.6fr 1fr 1fr auto', alignItems: 'end' }}
          >
            <div className="form-field">
              <label htmlFor="audit-trace-search">Search X-Hub-Trace-Id / traceparent</label>
              <input
                id="audit-trace-search"
                className="input mono"
                value={traceFilter}
                onChange={(e) => setTraceFilter(e.target.value)}
                placeholder="e.g. hub-tr-882410"
              />
            </div>
            <div className="form-field">
              <label htmlFor="audit-outcome-filter">Outcome</label>
              <select
                id="audit-outcome-filter"
                className="select"
                value={outcomeFilter}
                onChange={(e) => {
                  const val = e.target.value as AuditOutcome | 'all';
                  setOutcomeFilter(val);
                  void client
                    .listAuditLogs({ traceId: traceFilter, outcome: val, packId: packFilter })
                    .then(setAuditLogs);
                }}
              >
                <option value="all">All Outcomes</option>
                <option value="committed">committed</option>
                <option value="blocked_cel">blocked_cel</option>
                <option value="denied_permission">denied_permission</option>
                <option value="manual_review">manual_review</option>
                <option value="kill_switched">kill_switched</option>
                <option value="unlocked">unlocked</option>
                <option value="revoked">revoked</option>
                <option value="key_rotated">key_rotated</option>
              </select>
            </div>
            <div className="form-field">
              <label htmlFor="audit-pack-filter">Pack ID</label>
              <input
                id="audit-pack-filter"
                className="input mono"
                value={packFilter}
                onChange={(e) => setPackFilter(e.target.value)}
                placeholder="e.g. store-replenish"
              />
            </div>
            <button type="submit" className="btn btn-primary">
              <Search size={14} />
              Filter Logs
            </button>
          </form>

          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Timestamp &amp; X-Hub-Trace-Id</th>
                  <th>Actor &amp; Scope</th>
                  <th>Outcome</th>
                  <th>Summary</th>
                  <th>Diff Snapshot</th>
                </tr>
              </thead>
              <tbody>
                {auditLogs.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="muted">
                      No immutable audit records match the current filter.
                    </td>
                  </tr>
                ) : (
                  auditLogs.map((rec) => {
                    const isExpanded = expandedAuditId === rec.id;
                    return (
                      <tr key={rec.id} data-testid={`audit-row-${rec.traceId}`}>
                        <td>
                          <div className="mono">
                            <strong>{rec.traceId}</strong>
                          </div>
                          <div className="muted">{rec.timestamp}</div>
                        </td>
                        <td>
                          <div className="mono">{rec.actorId}</div>
                          <div className="muted">
                            {rec.packId}::{rec.capabilityId} ({rec.connectorId})
                          </div>
                        </td>
                        <td>
                          <div style={{ display: 'flex', flexDirection: 'column', gap: 4, alignItems: 'flex-start' }}>
                            <OutcomeBadge outcome={rec.outcome} />
                            <span className="badge badge-neutral">PII Masked</span>
                          </div>
                        </td>
                        <td>
                          <div>{rec.summary}</div>
                          {isExpanded && (
                            <div style={{ marginTop: 10 }} data-testid={`audit-diff-${rec.id}`}>
                              <div className="muted">
                                W3C <code>traceparent</code>: <code>{rec.traceparent}</code>
                              </div>
                              <div className="muted" style={{ marginTop: 2 }}>
                                Masked PII fields:{' '}
                                <code>
                                  {rec.diffSnapshot.maskedFields.length > 0
                                    ? rec.diffSnapshot.maskedFields.join(', ')
                                    : 'none'}
                                </code>{' '}
                                · Stripped headers:{' '}
                                <code>{rec.diffSnapshot.strippedHeaders.join(', ')}</code>
                              </div>
                              <div className="diff-grid">
                                <div className="diff-pane">
                                  <div className="diff-pane-title">Before (PII Masked)</div>
                                  <pre>{JSON.stringify(rec.diffSnapshot.before, null, 2)}</pre>
                                </div>
                                <div className="diff-pane">
                                  <div className="diff-pane-title">After (PII Masked)</div>
                                  <pre>{JSON.stringify(rec.diffSnapshot.after, null, 2)}</pre>
                                </div>
                              </div>
                            </div>
                          )}
                        </td>
                        <td>
                          <button
                            type="button"
                            className="btn btn-sm"
                            onClick={() => setExpandedAuditId(isExpanded ? null : rec.id)}
                          >
                            {isExpanded ? 'Hide Diff' : 'Inspect Diff'}
                          </button>
                        </td>
                      </tr>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>
        </div>
      </section>

      {/* Kill-Switch Confirmation Guard */}
      <ConfirmGuardModal
        open={Boolean(pendingKsAction)}
        title={
          pendingKsAction?.action === 'activate'
            ? `Trip ${pendingKsAction.target.scope.toUpperCase()} Kill-Switch (${pendingKsAction.desiredMode.toUpperCase()})`
            : `Clear ${pendingKsAction?.target.scope.toUpperCase() ?? ''} Kill-Switch`
        }
        description={
          pendingKsAction?.action === 'activate'
            ? `Target: ${pendingKsAction.target.targetLabel}. Mode "${pendingKsAction.desiredMode}" will take effect across all Hub replicas within 3 seconds.`
            : `Clearing the kill-switch on ${pendingKsAction?.target.targetLabel ?? ''} immediately restores normal traffic routing.`
        }
        severity={
          pendingKsAction?.action === 'activate' && pendingKsAction.desiredMode === 'disabled'
            ? 'danger'
            : 'warn'
        }
        confirmLabel={
          pendingKsAction?.action === 'activate' ? 'Confirm Trip Kill-Switch' : 'Confirm Clear'
        }
        requireReason={pendingKsAction?.action === 'activate'}
        requireConfirmPhrase={
          pendingKsAction?.action === 'activate' && pendingKsAction.target.scope === 'global'
            ? 'GLOBAL'
            : undefined
        }
        submitting={ksSubmitting}
        onCancel={() => setPendingKsAction(null)}
        onConfirm={handleConfirmKillSwitch}
      />

      {/* Manual Review Reconcile & Unlock Guard Modal */}
      <ConfirmGuardModal
        open={Boolean(unlockTarget)}
        title={`Reconcile & Unlock: ${unlockTarget?.changeId ?? ''}`}
        description={`Verify downstream legacy database state before releasing lock on ${unlockTarget?.businessObjectKey ?? ''}. Unlocking without ledger verification risks duplicate non-idempotent writes.`}
        severity="danger"
        confirmLabel="Confirm Reconcile & Unlock"
        requireReason
        reasonLabel="Reconciliation Ticket / DBA Verification Note"
        reasonPlaceholder="e.g. INC-5120 verified with WMS DBA: order not persisted"
        requireConfirmPhrase={unlockTarget?.businessObjectKey}
        submitting={unlockSubmitting}
        extraContent={
          <div className="form-field">
            <label htmlFor="unlock-decision-select">Reconciliation Verdict</label>
            <select
              id="unlock-decision-select"
              className="select"
              value={unlockDecision}
              onChange={(e) => setUnlockDecision(e.target.value as ManualReviewDecision)}
            >
              <option value="abort_and_unlock">
                Downstream NOT applied — Abort &amp; unlock for user re-stage
              </option>
              <option value="confirm_downstream_committed">
                Downstream ALREADY committed — Mark confirmed &amp; unlock object
              </option>
            </select>
          </div>
        }
        onCancel={() => setUnlockTarget(null)}
        onConfirm={handleConfirmUnlock}
      />
    </div>
  );
}
