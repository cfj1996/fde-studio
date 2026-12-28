import { useEffect, useState } from 'react';
import {
  AlertOctagon,
  CheckCircle2,
  GitBranch,
  Layers,
  PackageCheck,
  RotateCcw,
  ShieldAlert,
  X,
} from 'lucide-react';
import { evaluateEnvMatch, type ControlPlaneClient } from '../api/controlClient';
import type {
  CanaryStrategy,
  InstalledPackDTO,
  PackGovernanceSnapshotDTO,
  PendingPackReleaseDTO,
} from '../api/types';
import { EnvBadge } from '../components/StatusBadges';
import { ConfirmGuardModal } from '../components/ConfirmGuardModal';
import { useI18n } from '../i18n';

interface PacksPageProps {
  client: ControlPlaneClient;
  onDataMutated: () => void;
}

export function PacksPage({ client, onDataMutated }: PacksPageProps) {
  const { t } = useI18n();
  const [snapshot, setSnapshot] = useState<PackGovernanceSnapshotDTO | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [installingId, setInstallingId] = useState<string | null>(null);

  // Canary modal state
  const [canaryPack, setCanaryPack] = useState<InstalledPackDTO | null>(null);
  const [canaryVersion, setCanaryVersion] = useState('');
  const [canaryMode, setCanaryMode] = useState<'stores' | 'users'>('stores');
  const [canaryTargets, setCanaryTargets] = useState('STORE-SH-001, STORE-HZ-008');
  const [canaryPercentage, setCanaryPercentage] = useState(20);

  // Rollback guard state
  const [rollbackTarget, setRollbackTarget] = useState<InstalledPackDTO | null>(null);
  const [rollingBack, setRollingBack] = useState(false);

  const loadGovernance = async () => {
    setLoading(true);
    setError(null);
    try {
      const data = await client.getPackGovernance();
      setSnapshot(data);
    } catch (err) {
      setError(err instanceof Error ? err.message : t('packs.err.load'));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadGovernance();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client]);

  const handleInstallRelease = async (release: PendingPackReleaseDTO) => {
    if (!snapshot) return;
    const precheck = evaluateEnvMatch(release, snapshot.hubEnv);
    if (!precheck.matched) {
      const details = precheck.mismatches
        .map((m) => `${m.connectorId} (${m.connectorEnv} != ${m.hubEnv})`)
        .join(', ');
      setError(t('packs.err.envMismatch', { details }));
      return;
    }

    setInstallingId(release.releaseId);
    setError(null);
    setNotice(null);
    try {
      const installed = await client.installPack(release.releaseId);
      setNotice(
        t('packs.notice.installed', {
          packId: installed.packId,
          version: installed.activeVersion,
          env: installed.env.toUpperCase(),
        }),
      );
      await loadGovernance();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('packs.err.install'));
    } finally {
      setInstallingId(null);
    }
  };

  const openCanaryModal = (pack: InstalledPackDTO) => {
    setCanaryPack(pack);
    setCanaryVersion(pack.canaryVersion ?? `${pack.activeVersion}-canary`);
    setCanaryMode(pack.canaryStrategy?.mode ?? 'stores');
    setCanaryTargets(
      pack.canaryStrategy?.targets.join(', ') ?? 'STORE-SH-001, STORE-HZ-008',
    );
    setCanaryPercentage(pack.canaryStrategy?.percentage ?? 15);
  };

  const handleSaveCanary = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!canaryPack) return;
    const strategy: CanaryStrategy = {
      mode: canaryMode,
      targets: canaryTargets
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean),
      percentage: canaryPercentage,
    };
    setError(null);
    try {
      await client.updateCanaryRollout(canaryPack.packId, canaryVersion.trim(), strategy);
      setNotice(
        t('packs.notice.canary', {
          packId: canaryPack.packId,
          version: canaryVersion.trim(),
          pct: strategy.percentage,
          mode: strategy.mode,
        }),
      );
      setCanaryPack(null);
      await loadGovernance();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('packs.err.canary'));
    }
  };

  const handleConfirmRollback = async () => {
    if (!rollbackTarget) return;
    setRollingBack(true);
    setError(null);
    setNotice(null);
    try {
      const updated = await client.rollbackPack(rollbackTarget.packId);
      setNotice(
        t('packs.notice.rollback', {
          packId: updated.packId,
          version: updated.activeVersion,
        }),
      );
      setRollbackTarget(null);
      await loadGovernance();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('packs.err.rollback'));
    } finally {
      setRollingBack(false);
    }
  };

  if (loading || !snapshot) {
    return <div className="muted">{t('packs.loading')}</div>;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>{t('packs.title')}</h1>
          <p className="page-subtitle">
            {t('packs.subtitlePrefix')}
            <code>connector.env == hub.env</code>
            {t('packs.subtitleSuffix')}
          </p>
        </div>
        <EnvBadge env={snapshot.hubEnv} labelPrefix={t('packs.envLockPrefix')} />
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

      {/* Pending FDE Pack Release Queue */}
      <section className="card" aria-label={t('packs.pending.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <PackageCheck size={16} />
            {t('packs.pending.title', { count: snapshot.pendingReleases.length })}
          </h2>
          <span className="muted">
            {t('packs.pending.enforcesPrefix')}{' '}
            <code>connector.env == {snapshot.hubEnv}</code>{' '}
            {t('packs.pending.enforcesSuffix')}
          </span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          {snapshot.pendingReleases.length === 0 ? (
            <div className="muted">{t('packs.pending.empty')}</div>
          ) : (
            snapshot.pendingReleases.map((release) => {
              const envCheck = evaluateEnvMatch(release, snapshot.hubEnv);
              return (
                <div
                  key={release.releaseId}
                  data-testid={`pending-release-${release.releaseId}`}
                  style={{
                    border: `1px solid ${envCheck.matched ? '#cbd5e1' : '#fca5a5'}`,
                    borderRadius: 10,
                    padding: 16,
                    background: envCheck.matched ? '#ffffff' : '#fef2f2',
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 10,
                  }}
                >
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'flex-start',
                      gap: 12,
                      flexWrap: 'wrap',
                    }}
                  >
                    <div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                        <strong style={{ fontSize: 15 }}>
                          {release.packId} <span className="mono">v{release.version}</span>
                        </strong>
                        <span className="badge badge-neutral">ns: {release.namespace}</span>
                        {envCheck.matched ? (
                          <span className="badge badge-ok" data-testid={`env-check-ok-${release.releaseId}`}>
                            {t('packs.pending.envMatchOk', { env: snapshot.hubEnv.toUpperCase() })}
                          </span>
                        ) : (
                          <span
                            className="badge badge-danger"
                            data-testid={`env-check-mismatch-${release.releaseId}`}
                          >
                            {t('packs.pending.envMismatch')}
                          </span>
                        )}
                      </div>
                      <div className="muted" style={{ marginTop: 4 }}>
                        {t('packs.pending.submittedBy')} <strong>{release.submittedBy}</strong> ·{' '}
                        {t('packs.pending.meta', {
                          capabilities: release.capabilitiesCount,
                          cel: release.celGuardrailsCount,
                          status: release.staticCheckPassed
                            ? t('packs.pending.passed')
                            : t('packs.pending.failed'),
                        })}
                      </div>
                    </div>

                    <button
                      type="button"
                      className={`btn ${envCheck.matched ? 'btn-primary' : 'btn-danger'}`}
                      disabled={!envCheck.matched || installingId === release.releaseId}
                      onClick={() => handleInstallRelease(release)}
                      data-testid={`install-btn-${release.releaseId}`}
                    >
                      {installingId === release.releaseId
                        ? t('packs.pending.installing')
                        : envCheck.matched
                          ? t('packs.pending.approveInstall')
                          : t('packs.pending.blockedBtn')}
                    </button>
                  </div>

                  <div style={{ fontSize: 13 }}>{release.changeSummary}</div>

                  <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                    <span className="muted">{t('packs.pending.slotBindings')}</span>
                    {release.connectorBindings.map((b) => (
                      <span
                        key={`${release.releaseId}-${b.connectorId}`}
                        className={`badge ${
                          b.requiredEnv === snapshot.hubEnv ? 'badge-ok' : 'badge-danger'
                        }`}
                      >
                        {b.connectorId}: {b.requiredEnv.toUpperCase()}
                      </span>
                    ))}
                  </div>

                  {!envCheck.matched && (
                    <div
                      className="callout callout-danger"
                      role="alert"
                      data-testid={`env-mismatch-warning-${release.releaseId}`}
                    >
                      <AlertOctagon size={16} />
                      <div>
                        <strong>
                          {t('packs.pending.mismatchTitle', { code: envCheck.errorCode ?? '' })}
                        </strong>{' '}
                        {t('packs.pending.mismatchBefore')}{' '}
                        <code>hub.env={snapshot.hubEnv}</code>{' '}
                        {t('packs.pending.mismatchBecause')}{' '}
                        {envCheck.mismatches.map((m) => (
                          <code key={m.connectorId} style={{ marginRight: 6 }}>
                            {m.connectorId} ({m.connectorEnv} != {m.hubEnv})
                          </code>
                        ))}{' '}
                        {t('packs.pending.mismatchViolate')}{' '}
                        <code>connector.env == hub.env</code>.{' '}
                        {t('packs.pending.mismatchAfter')}
                      </div>
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>
      </section>

      {/* Installed Packs with Canary & 1-Click Rollback */}
      <section className="card" aria-label={t('packs.installed.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <GitBranch size={16} />
            {t('packs.installed.title', { count: snapshot.installedPacks.length })}
          </h2>
          <span className="muted">{t('packs.installed.subtitle')}</span>
        </div>
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>{t('packs.installed.colPack')}</th>
                <th>{t('packs.installed.colActive')}</th>
                <th>{t('packs.installed.colCanary')}</th>
                <th>{t('packs.installed.colSlots')}</th>
                <th>{t('packs.installed.colActions')}</th>
              </tr>
            </thead>
            <tbody>
              {snapshot.installedPacks.map((pack) => (
                <tr key={pack.packId} data-testid={`installed-pack-${pack.packId}`}>
                  <td>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                      <strong>{pack.packId}</strong>
                      <EnvBadge env={pack.env} />
                    </div>
                    <div className="muted">ns: {pack.namespace}</div>
                  </td>
                  <td>
                    <div className="mono">
                      <strong>v{pack.activeVersion}</strong>
                    </div>
                    <div className="muted">
                      {t('packs.installed.prev', {
                        prev: pack.previousVersion ? `v${pack.previousVersion}` : t('common.none'),
                        status: pack.status,
                      })}
                    </div>
                  </td>
                  <td>
                    {pack.canaryVersion && pack.canaryStrategy ? (
                      <div>
                        <span className="badge badge-warn">
                          {t('packs.installed.canaryBadge', {
                            version: pack.canaryVersion,
                            pct: pack.canaryStrategy.percentage,
                          })}
                        </span>
                        <div className="muted" style={{ marginTop: 4 }}>
                          {pack.canaryStrategy.mode}: {pack.canaryStrategy.targets.join(', ')}
                        </div>
                      </div>
                    ) : (
                      <span className="muted">{t('packs.installed.stable')}</span>
                    )}
                  </td>
                  <td>
                    <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap' }}>
                      {pack.connectorSlots.map((slot) => (
                        <span key={slot} className="badge badge-neutral">
                          {slot}
                        </span>
                      ))}
                    </div>
                  </td>
                  <td>
                    <div className="btn-row">
                      <button
                        type="button"
                        className="btn btn-sm"
                        onClick={() => openCanaryModal(pack)}
                      >
                        {t('packs.installed.canaryBtn')}
                      </button>
                      <button
                        type="button"
                        className="btn btn-sm btn-danger"
                        disabled={!pack.previousVersion}
                        onClick={() => setRollbackTarget(pack)}
                        aria-label={t('packs.installed.rollbackAria', { packId: pack.packId })}
                      >
                        <RotateCcw size={12} />
                        {t('packs.installed.rollbackBtn')}
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      {/* Active Version-Pinned Workspaces Overview */}
      <section className="card" aria-label={t('packs.pinned.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <Layers size={16} />
            {t('packs.pinned.title', { count: snapshot.pinnedWorkspaces.length })}
          </h2>
          <span className="muted">
            {t('packs.pinned.subtitlePrefix')} <code>pack_version</code> +{' '}
            <code>surface_version</code>
          </span>
        </div>
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>{t('packs.pinned.colWs')}</th>
                <th>{t('packs.pinned.colOwner')}</th>
                <th>{t('packs.pinned.colPack')}</th>
                <th>{t('packs.pinned.colPinned')}</th>
                <th>{t('packs.pinned.colStatus')}</th>
                <th>{t('packs.pinned.colCompat')}</th>
              </tr>
            </thead>
            <tbody>
              {snapshot.pinnedWorkspaces.map((ws) => (
                <tr key={ws.workspaceId}>
                  <td className="mono">{ws.workspaceId}</td>
                  <td>
                    <div>{ws.ownerName}</div>
                    <div className="mono muted">{ws.ownerId}</div>
                  </td>
                  <td className="mono">{ws.packId}</td>
                  <td className="mono">
                    {t('packs.pinned.pinnedVersion', {
                      pack: ws.pinnedPackVersion,
                      surface: ws.pinnedSurfaceVersion,
                    })}
                  </td>
                  <td>
                    <span
                      className={`badge ${
                        ws.status === 'pending_approval' ? 'badge-warn' : 'badge-info'
                      }`}
                    >
                      {ws.status}
                    </span>
                  </td>
                  <td>
                    <span className={`badge ${ws.compatibleWithActive ? 'badge-ok' : 'badge-danger'}`}>
                      {ws.compatibleWithActive
                        ? t('packs.pinned.compatOk')
                        : t('packs.pinned.compatWarn')}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      {/* Canary Rollout Modal */}
      {canaryPack && (
        <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label={t('packs.canaryModal.aria')}>
          <div className="modal-panel">
            <div className="modal-header">
              <h2>{t('packs.canaryModal.title', { packId: canaryPack.packId })}</h2>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setCanaryPack(null)}
                aria-label={t('packs.canaryModal.closeAria')}
              >
                <X size={14} />
              </button>
            </div>
            <form onSubmit={handleSaveCanary}>
              <div className="modal-body">
                <div className="form-grid">
                  <div className="form-field">
                    <label htmlFor="canary-version">{t('packs.canaryModal.version')}</label>
                    <input
                      id="canary-version"
                      className="input mono"
                      required
                      value={canaryVersion}
                      onChange={(e) => setCanaryVersion(e.target.value)}
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="canary-mode">{t('packs.canaryModal.mode')}</label>
                    <select
                      id="canary-mode"
                      className="select"
                      value={canaryMode}
                      onChange={(e) => setCanaryMode(e.target.value as 'stores' | 'users')}
                    >
                      <option value="stores">{t('packs.canaryModal.modeStores')}</option>
                      <option value="users">{t('packs.canaryModal.modeUsers')}</option>
                    </select>
                  </div>
                  <div className="form-field">
                    <label htmlFor="canary-pct">{t('packs.canaryModal.pct')}</label>
                    <input
                      id="canary-pct"
                      type="number"
                      min={1}
                      max={100}
                      className="input"
                      value={canaryPercentage}
                      onChange={(e) => setCanaryPercentage(Number(e.target.value))}
                    />
                  </div>
                  <div className="form-field full">
                    <label htmlFor="canary-targets">{t('packs.canaryModal.targets')}</label>
                    <input
                      id="canary-targets"
                      className="input mono"
                      required
                      value={canaryTargets}
                      onChange={(e) => setCanaryTargets(e.target.value)}
                    />
                  </div>
                </div>
              </div>
              <div className="modal-footer">
                <button type="button" className="btn" onClick={() => setCanaryPack(null)}>
                  {t('common.cancel')}
                </button>
                <button type="submit" className="btn btn-primary">
                  {t('packs.canaryModal.apply')}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* 1-Click Rollback Guard Modal */}
      <ConfirmGuardModal
        open={Boolean(rollbackTarget)}
        title={t('packs.rollbackModal.title', { packId: rollbackTarget?.packId ?? '' })}
        description={t('packs.rollbackModal.desc', {
          packId: rollbackTarget?.packId ?? '',
          from: rollbackTarget?.activeVersion ?? '',
          to: rollbackTarget?.previousVersion ?? '',
        })}
        severity="danger"
        confirmLabel={t('packs.rollbackModal.confirm')}
        submitting={rollingBack}
        onCancel={() => setRollbackTarget(null)}
        onConfirm={handleConfirmRollback}
      />
    </div>
  );
}
