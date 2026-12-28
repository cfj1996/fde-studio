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
import { useI18n } from '../i18n';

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
  const { t } = useI18n();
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
      setError(err instanceof Error ? err.message : t('audit.err.load'));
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
      setError(err instanceof Error ? err.message : t('audit.err.query'));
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
          t('audit.notice.ksActivated', {
            scope: res.scope.toUpperCase(),
            targetId: res.targetId,
            mode: res.mode.toUpperCase(),
          }),
        );
      } else {
        const res = await client.deactivateKillSwitch(pendingKsAction.target.id);
        setNotice(
          t('audit.notice.ksCleared', {
            scope: res.scope.toUpperCase(),
            targetId: res.targetId,
          }),
        );
      }
      setPendingKsAction(null);
      await loadAll();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('audit.err.ks'));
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
        t('audit.notice.unlocked', {
          key: resolved.businessObjectKey,
          status: resolved.status,
        }),
      );
      setUnlockTarget(null);
      await loadAll();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('audit.err.unlock'));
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
                      {t('audit.ks.activeBadge', { mode: ks.mode.toUpperCase() })}
                    </span>
                  ) : (
                    <span className="badge badge-ok" data-testid={`killswitch-status-${ks.id}`}>
                      {t('audit.ks.nominalBadge')}
                    </span>
                  )}
                </div>

                {ks.active && (
                  <div className="muted">
                    {t('audit.ks.reasonBy', { reason: ks.reason ?? '', by: ks.activatedBy ?? '' })}
                  </div>
                )}

                <div className="btn-row" style={{ justifyContent: 'space-between' }}>
                  <select
                    aria-label={t('audit.ks.modeAria', { id: ks.id })}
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
                    <option value="readonly">{t('audit.ks.modeReadonly')}</option>
                    <option value="disabled">{t('audit.ks.modeDisabled')}</option>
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
                      {t('audit.ks.clearBtn')}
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
                      {t('audit.ks.tripBtn')}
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
    return <div className="muted">{t('audit.loading')}</div>;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>{t('audit.title')}</h1>
          <p className="page-subtitle">
            {t('audit.subtitlePrefix')}
            <code>readonly</code> {t('audit.subtitleOr')} <code>disabled</code>
            {t('audit.subtitleMiddle')} <code>manual_review</code> {t('audit.subtitleSuffix')}{' '}
            <code>X-Hub-Trace-Id</code> {t('audit.subtitleEnd')}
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
      <section className="card" aria-label={t('audit.ks.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <PowerOff size={16} color="#dc2626" />
            {t('audit.ks.title')}
          </h2>
          <span className="badge badge-danger">{t('audit.ks.badge')}</span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
          {renderKillSwitchGroup('global', t('audit.ks.level1'))}
          {renderKillSwitchGroup('pack', t('audit.ks.level2'))}
          {renderKillSwitchGroup('capability', t('audit.ks.level3'))}
        </div>
      </section>

      {/* Non-Idempotent manual_review Object-Lock Ledger */}
      <section className="card" aria-label={t('audit.locks.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <Lock size={16} color="#d97706" />
            {t('audit.locks.titlePrefix')} <code>manual_review</code>{' '}
            {t('audit.locks.titleSuffix', {
              count: locks.filter((l) => l.status === 'locked').length,
            })}
          </h2>
          <span className="muted">
            {t('audit.locks.subtitlePrefix')} <code>idempotent: false</code>{' '}
            {t('audit.locks.subtitleSuffix')}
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
                      {lock.status === 'locked' ? t('audit.locks.lockedBadge') : lock.status}
                    </span>
                    <span className="badge badge-neutral">{lock.changeId}</span>
                  </div>
                  <div className="muted" style={{ marginTop: 4 }}>
                    {lock.packId}::{lock.capabilityId} {t('audit.locks.metaVia')}{' '}
                    <code>{lock.connectorId}</code> · {t('audit.locks.metaActor')}{' '}
                    <code>{lock.actorId}</code> · {t('audit.locks.metaTrace')}{' '}
                    <code>{lock.traceId}</code>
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
                    {t('audit.locks.reconcileBtn')}
                  </button>
                )}
              </div>

              <div style={{ fontSize: 13 }}>
                <div>
                  <strong>{t('audit.locks.timeout')}</strong> {lock.timeoutReason}
                </div>
                <div>
                  <strong>{t('audit.locks.readback')}</strong> {lock.readbackResult}
                </div>
                {lock.resolutionNote && (
                  <div style={{ marginTop: 4 }}>
                    <strong>{t('audit.locks.resolution', { by: lock.resolvedBy ?? '' })}</strong>{' '}
                    {lock.resolutionNote}
                  </div>
                )}
              </div>

              <div className="diff-grid">
                <div className="diff-pane">
                  <div className="diff-pane-title">{t('audit.locks.before')}</div>
                  <pre>{JSON.stringify(lock.frozenDiff.before, null, 2)}</pre>
                </div>
                <div className="diff-pane">
                  <div className="diff-pane-title">{t('audit.locks.after')}</div>
                  <pre>{JSON.stringify(lock.frozenDiff.after, null, 2)}</pre>
                </div>
              </div>
            </div>
          ))}
        </div>
      </section>

      {/* Global Immutable Audit Log Viewer */}
      <section className="card" aria-label={t('audit.log.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <FileSearch size={16} />
            {t('audit.log.title')}
          </h2>
          <span className="badge badge-info">{t('audit.log.badge')}</span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <form
            onSubmit={handleAuditFilterSubmit}
            className="form-grid"
            style={{ gridTemplateColumns: '1.6fr 1fr 1fr auto', alignItems: 'end' }}
          >
            <div className="form-field">
              <label htmlFor="audit-trace-search">{t('audit.log.traceLabel')}</label>
              <input
                id="audit-trace-search"
                className="input mono"
                value={traceFilter}
                onChange={(e) => setTraceFilter(e.target.value)}
                placeholder={t('audit.log.tracePlaceholder')}
              />
            </div>
            <div className="form-field">
              <label htmlFor="audit-outcome-filter">{t('audit.log.outcomeLabel')}</label>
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
                <option value="all">{t('audit.log.outcomeAll')}</option>
                <option value="committed">{t('badge.outcome.committed')}</option>
                <option value="blocked_cel">{t('badge.outcome.blocked_cel')}</option>
                <option value="denied_permission">{t('badge.outcome.denied_permission')}</option>
                <option value="manual_review">{t('badge.outcome.manual_review')}</option>
                <option value="kill_switched">{t('badge.outcome.kill_switched')}</option>
                <option value="unlocked">{t('badge.outcome.unlocked')}</option>
                <option value="revoked">{t('badge.outcome.revoked')}</option>
                <option value="key_rotated">{t('badge.outcome.key_rotated')}</option>
              </select>
            </div>
            <div className="form-field">
              <label htmlFor="audit-pack-filter">{t('audit.log.packLabel')}</label>
              <input
                id="audit-pack-filter"
                className="input mono"
                value={packFilter}
                onChange={(e) => setPackFilter(e.target.value)}
                placeholder={t('audit.log.packPlaceholder')}
              />
            </div>
            <button type="submit" className="btn btn-primary">
              <Search size={14} />
              {t('audit.log.filterBtn')}
            </button>
          </form>

          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>{t('audit.log.colTrace')}</th>
                  <th>{t('audit.log.colActor')}</th>
                  <th>{t('audit.log.colOutcome')}</th>
                  <th>{t('audit.log.colSummary')}</th>
                  <th>{t('audit.log.colDiff')}</th>
                </tr>
              </thead>
              <tbody>
                {auditLogs.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="muted">
                      {t('audit.log.empty')}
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
                            <span className="badge badge-neutral">{t('audit.log.piiMasked')}</span>
                          </div>
                        </td>
                        <td>
                          <div>{rec.summary}</div>
                          {isExpanded && (
                            <div style={{ marginTop: 10 }} data-testid={`audit-diff-${rec.id}`}>
                              <div className="muted">
                                {t('audit.log.traceparent')} <code>traceparent</code>:{' '}
                                <code>{rec.traceparent}</code>
                              </div>
                              <div className="muted" style={{ marginTop: 2 }}>
                                {t('audit.log.maskedFields')}{' '}
                                <code>
                                  {rec.diffSnapshot.maskedFields.length > 0
                                    ? rec.diffSnapshot.maskedFields.join(', ')
                                    : t('common.none')}
                                </code>{' '}
                                · {t('audit.log.strippedHeaders')}{' '}
                                <code>{rec.diffSnapshot.strippedHeaders.join(', ')}</code>
                              </div>
                              <div className="diff-grid">
                                <div className="diff-pane">
                                  <div className="diff-pane-title">{t('audit.log.diffBefore')}</div>
                                  <pre>{JSON.stringify(rec.diffSnapshot.before, null, 2)}</pre>
                                </div>
                                <div className="diff-pane">
                                  <div className="diff-pane-title">{t('audit.log.diffAfter')}</div>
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
                            {isExpanded ? t('audit.log.hideDiff') : t('audit.log.inspectDiff')}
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
            ? t('audit.ksModal.titleActivate', {
                scope: pendingKsAction.target.scope.toUpperCase(),
                mode: pendingKsAction.desiredMode.toUpperCase(),
              })
            : t('audit.ksModal.titleClear', {
                scope: pendingKsAction?.target.scope.toUpperCase() ?? '',
              })
        }
        description={
          pendingKsAction?.action === 'activate'
            ? t('audit.ksModal.descActivate', {
                label: pendingKsAction.target.targetLabel,
                mode: pendingKsAction.desiredMode,
              })
            : t('audit.ksModal.descClear', {
                label: pendingKsAction?.target.targetLabel ?? '',
              })
        }
        severity={
          pendingKsAction?.action === 'activate' && pendingKsAction.desiredMode === 'disabled'
            ? 'danger'
            : 'warn'
        }
        confirmLabel={
          pendingKsAction?.action === 'activate'
            ? t('audit.ksModal.confirmActivate')
            : t('audit.ksModal.confirmClear')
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
        title={t('audit.unlockModal.title', { changeId: unlockTarget?.changeId ?? '' })}
        description={t('audit.unlockModal.desc', { key: unlockTarget?.businessObjectKey ?? '' })}
        severity="danger"
        confirmLabel={t('audit.unlockModal.confirm')}
        requireReason
        reasonLabel={t('audit.unlockModal.reasonLabel')}
        reasonPlaceholder={t('audit.unlockModal.reasonPlaceholder')}
        requireConfirmPhrase={unlockTarget?.businessObjectKey}
        submitting={unlockSubmitting}
        extraContent={
          <div className="form-field">
            <label htmlFor="unlock-decision-select">{t('audit.unlockModal.verdictLabel')}</label>
            <select
              id="unlock-decision-select"
              className="select"
              value={unlockDecision}
              onChange={(e) => setUnlockDecision(e.target.value as ManualReviewDecision)}
            >
              <option value="abort_and_unlock">{t('audit.unlockModal.verdictAbort')}</option>
              <option value="confirm_downstream_committed">
                {t('audit.unlockModal.verdictCommit')}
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
