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

interface PacksPageProps {
  client: ControlPlaneClient;
  onDataMutated: () => void;
}

export function PacksPage({ client, onDataMutated }: PacksPageProps) {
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
      setError(err instanceof Error ? err.message : 'Failed to load pack governance');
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
      setError(`ErrEnvMismatch: Install blocked — ${details}`);
      return;
    }

    setInstallingId(release.releaseId);
    setError(null);
    setNotice(null);
    try {
      const installed = await client.installPack(release.releaseId);
      setNotice(
        `Installed ${installed.packId} v${installed.activeVersion} into ${installed.env.toUpperCase()} Hub. In-flight workspaces remain safely version-pinned.`,
      );
      await loadGovernance();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Pack installation failed');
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
        `Updated canary rollout for ${canaryPack.packId} (${canaryVersion.trim()} · ${strategy.percentage}% via ${strategy.mode}).`,
      );
      setCanaryPack(null);
      await loadGovernance();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to update canary rollout');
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
        `Rolled back ${updated.packId} to v${updated.activeVersion}. Version-pinned workspaces continue running without disruption.`,
      );
      setRollbackTarget(null);
      await loadGovernance();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Rollback failed');
    } finally {
      setRollingBack(false);
    }
  };

  if (loading || !snapshot) {
    return <div className="muted">Loading pack release governance...</div>;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>Packs &amp; Release Governance</h1>
          <p className="page-subtitle">
            Approve FDE Studio pack submissions with mandatory physical env-match pre-check (
            <code>connector.env == hub.env</code>), manage canary rollouts &amp; 1-click rollbacks,
            and inspect active version-pinned workspaces.
          </p>
        </div>
        <EnvBadge env={snapshot.hubEnv} labelPrefix="Hub Env Lock" />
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
      <section className="card" aria-label="Pending FDE Pack Release Queue">
        <div className="card-header">
          <h2 className="card-title">
            <PackageCheck size={16} />
            Pending FDE Pack Release Queue ({snapshot.pendingReleases.length})
          </h2>
          <span className="muted">
            Enforces <code>connector.env == {snapshot.hubEnv}</code> before installation
          </span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          {snapshot.pendingReleases.length === 0 ? (
            <div className="muted">No pending pack releases awaiting approval.</div>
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
                            Env Match Passed ({snapshot.hubEnv.toUpperCase()})
                          </span>
                        ) : (
                          <span
                            className="badge badge-danger"
                            data-testid={`env-check-mismatch-${release.releaseId}`}
                          >
                            ErrEnvMismatch · Install Blocked
                          </span>
                        )}
                      </div>
                      <div className="muted" style={{ marginTop: 4 }}>
                        Submitted by <strong>{release.submittedBy}</strong> ·{' '}
                        {release.capabilitiesCount} capabilities · {release.celGuardrailsCount} CEL
                        guardrails · fde-cli static check:{' '}
                        {release.staticCheckPassed ? 'PASSED' : 'FAILED'}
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
                        ? 'Installing...'
                        : envCheck.matched
                          ? 'Approve & Install Pack'
                          : 'Blocked (Env Mismatch)'}
                    </button>
                  </div>

                  <div style={{ fontSize: 13 }}>{release.changeSummary}</div>

                  <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                    <span className="muted">Connector Slot Bindings:</span>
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
                        <strong>Physical Environment Lock Warning ({envCheck.errorCode}):</strong>{' '}
                        Cannot install into <code>hub.env={snapshot.hubEnv}</code> because connector
                        binding(s){' '}
                        {envCheck.mismatches.map((m) => (
                          <code key={m.connectorId} style={{ marginRight: 6 }}>
                            {m.connectorId} ({m.connectorEnv} != {m.hubEnv})
                          </code>
                        ))}{' '}
                        violate <code>connector.env == hub.env</code>. Return pack to FDE Studio to
                        re-bind target connectors.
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
      <section className="card" aria-label="Installed Packs">
        <div className="card-header">
          <h2 className="card-title">
            <GitBranch size={16} />
            Installed Business Packs ({snapshot.installedPacks.length})
          </h2>
          <span className="muted">Multi-version read-only residency preserves in-flight drafts</span>
        </div>
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>Pack &amp; Namespace</th>
                <th>Active Version</th>
                <th>Canary Rollout</th>
                <th>Connector Slots</th>
                <th>Actions</th>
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
                      Prev: {pack.previousVersion ? `v${pack.previousVersion}` : 'none'} ·{' '}
                      {pack.status}
                    </div>
                  </td>
                  <td>
                    {pack.canaryVersion && pack.canaryStrategy ? (
                      <div>
                        <span className="badge badge-warn">
                          Canary v{pack.canaryVersion} ({pack.canaryStrategy.percentage}%)
                        </span>
                        <div className="muted" style={{ marginTop: 4 }}>
                          {pack.canaryStrategy.mode}: {pack.canaryStrategy.targets.join(', ')}
                        </div>
                      </div>
                    ) : (
                      <span className="muted">100% stable</span>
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
                        Canary Rollout
                      </button>
                      <button
                        type="button"
                        className="btn btn-sm btn-danger"
                        disabled={!pack.previousVersion}
                        onClick={() => setRollbackTarget(pack)}
                        aria-label={`Rollback ${pack.packId}`}
                      >
                        <RotateCcw size={12} />
                        1-Click Rollback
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
      <section className="card" aria-label="Active Version-Pinned Workspaces">
        <div className="card-header">
          <h2 className="card-title">
            <Layers size={16} />
            Active Version-Pinned Workspaces ({snapshot.pinnedWorkspaces.length})
          </h2>
          <span className="muted">
            Each Workspace &amp; ChangePlan pins <code>pack_version</code> +{' '}
            <code>surface_version</code>
          </span>
        </div>
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>Workspace ID</th>
                <th>Owner</th>
                <th>Pack</th>
                <th>Pinned Pack / Surface Version</th>
                <th>Lifecycle Status</th>
                <th>Compatibility</th>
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
                    pack v{ws.pinnedPackVersion} · surface v{ws.pinnedSurfaceVersion}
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
                      {ws.compatibleWithActive ? 'Pinned & Isolated' : 'Baseline Refresh Needed'}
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
        <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label="Configure Canary Rollout">
          <div className="modal-panel">
            <div className="modal-header">
              <h2>Canary Rollout: {canaryPack.packId}</h2>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setCanaryPack(null)}
                aria-label="Close canary dialog"
              >
                <X size={14} />
              </button>
            </div>
            <form onSubmit={handleSaveCanary}>
              <div className="modal-body">
                <div className="form-grid">
                  <div className="form-field">
                    <label htmlFor="canary-version">Canary Pack Version</label>
                    <input
                      id="canary-version"
                      className="input mono"
                      required
                      value={canaryVersion}
                      onChange={(e) => setCanaryVersion(e.target.value)}
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="canary-mode">Target Cohort</label>
                    <select
                      id="canary-mode"
                      className="select"
                      value={canaryMode}
                      onChange={(e) => setCanaryMode(e.target.value as 'stores' | 'users')}
                    >
                      <option value="stores">By Store IDs</option>
                      <option value="users">By Pilot User IDs</option>
                    </select>
                  </div>
                  <div className="form-field">
                    <label htmlFor="canary-pct">Traffic Share (%)</label>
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
                    <label htmlFor="canary-targets">Target IDs (comma-separated)</label>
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
                  Cancel
                </button>
                <button type="submit" className="btn btn-primary">
                  Apply Canary Rollout
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* 1-Click Rollback Guard Modal */}
      <ConfirmGuardModal
        open={Boolean(rollbackTarget)}
        title={`1-Click Rollback: ${rollbackTarget?.packId ?? ''}`}
        description={`Rollback ${rollbackTarget?.packId ?? ''} from v${rollbackTarget?.activeVersion ?? ''} back to v${rollbackTarget?.previousVersion ?? ''}. Existing version-pinned drafts and pending approvals remain pinned to their original version.`}
        severity="danger"
        confirmLabel="Confirm Rollback"
        submitting={rollingBack}
        onCancel={() => setRollbackTarget(null)}
        onConfirm={handleConfirmRollback}
      />
    </div>
  );
}
