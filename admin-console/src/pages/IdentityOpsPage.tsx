import { useEffect, useState } from 'react';
import {
  Info,
  KeySquare,
  ShieldAlert,
  Trash2,
  UserCheck,
  UserX,
  Zap,
} from 'lucide-react';
import type { ControlPlaneClient } from '../api/controlClient';
import type {
  IdentityOpsSnapshotDTO,
  PlatformAdminRole,
  RevocationRecordDTO,
} from '../api/types';
import { ConfirmGuardModal } from '../components/ConfirmGuardModal';
import { useI18n } from '../i18n';

interface IdentityOpsPageProps {
  client: ControlPlaneClient;
  onDataMutated: () => void;
}

const ALLOWED_PLATFORM_ROLES: PlatformAdminRole[] = [
  'platform_admin',
  'operator',
  'auditor',
];

export function IdentityOpsPage({ client, onDataMutated }: IdentityOpsPageProps) {
  const { t } = useI18n();
  const [data, setData] = useState<IdentityOpsSnapshotDTO | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [revocationBanner, setRevocationBanner] = useState<RevocationRecordDTO | null>(null);

  // Add legacy user-ID mapping form (Mode 2)
  const [hubUserId, setHubUserId] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [connectorId, setConnectorId] = useState('wms-api');
  const [legacyEmployeeId, setLegacyEmployeeId] = useState('');
  const [siteId, setSiteId] = useState('');

  // 3-second pe emergency revocation state
  const [revokeUserInput, setRevokeUserInput] = useState('');
  const [pendingRevokeUser, setPendingRevokeUser] = useState<string | null>(null);
  const [revoking, setRevoking] = useState(false);

  const loadIdentity = async () => {
    setLoading(true);
    setError(null);
    try {
      const snapshot = await client.getIdentityOps();
      setData(snapshot);
    } catch (err) {
      setError(err instanceof Error ? err.message : t('identity.err.load'));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadIdentity();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client]);

  const handleAddMapping = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!hubUserId.trim() || !legacyEmployeeId.trim()) return;
    setError(null);
    try {
      await client.upsertLegacyMapping({
        hubUserId,
        displayName: displayName || hubUserId,
        connectorId,
        legacyEmployeeId,
        siteId,
      });
      setHubUserId('');
      setDisplayName('');
      setLegacyEmployeeId('');
      setSiteId('');
      await loadIdentity();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('identity.err.mapping'));
    }
  };

  const handleDeleteMapping = async (id: string) => {
    setError(null);
    try {
      await client.deleteLegacyMapping(id);
      await loadIdentity();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('identity.err.deleteMapping'));
    }
  };

  const handleRoleChange = async (userId: string, role: PlatformAdminRole) => {
    setError(null);
    try {
      await client.updatePlatformAdminRole(userId, role);
      await loadIdentity();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('identity.err.role'));
    }
  };

  const handleConfirmRevoke = async (reason: string) => {
    if (!pendingRevokeUser) return;
    setRevoking(true);
    setError(null);
    try {
      const result = await client.revokeUserEpoch(pendingRevokeUser, reason);
      setRevocationBanner(result);
      setPendingRevokeUser(null);
      setRevokeUserInput('');
      await loadIdentity();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('identity.err.revoke'));
    } finally {
      setRevoking(false);
    }
  };

  if (loading || !data) {
    return <div className="muted">{t('identity.loading')}</div>;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>{t('identity.title')}</h1>
          <p className="page-subtitle">
            {t('identity.subtitlePrefix')}
            <code>X-Act-As-User</code>
            {t('identity.subtitleMiddle')}
            <code>platform_admin</code> / <code>auditor</code> / <code>operator</code>
            {t('identity.subtitleSuffix')}
          </p>
        </div>
      </div>

      {/* Explicit Zero Business RBAC Notice */}
      <div className="callout callout-info" data-testid="zero-business-rbac-banner">
        <Info size={18} />
        <div>
          <strong>{t('identity.zeroRbac.title')}</strong> {t('identity.zeroRbac.bodyPrefix')}{' '}
          <code>getUserPermissions</code> {t('identity.zeroRbac.bodySuffix')}
        </div>
      </div>

      {error && (
        <div className="callout callout-danger" role="alert">
          <ShieldAlert size={16} />
          <div>{error}</div>
        </div>
      )}

      {revocationBanner && (
        <div className="callout callout-warn" role="status" data-testid="pe-revocation-banner">
          <Zap size={16} />
          <div>
            <strong>{t('identity.revoked.title')}</strong> {t('identity.revoked.user')}{' '}
            <code>{revocationBanner.userId}</code> {t('identity.revoked.bumped')}{' '}
            <code>
              pe {revocationBanner.previousPe} → {revocationBanner.newPe}
            </code>{' '}
            ({t('identity.revoked.effective', { sec: revocationBanner.effectiveWithinSeconds })}{' '}
            <code>{revocationBanner.traceId}</code>).
          </div>
        </div>
      )}

      {/* 3-Second Emergency User pe Revocation */}
      <section className="card" aria-label={t('identity.revoke.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <UserX size={16} color="#dc2626" />
            {t('identity.revoke.titlePrefix')} <code>pe</code> {t('identity.revoke.titleSuffix')}
          </h2>
          <span className="badge badge-danger">{t('identity.revoke.badge')}</span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div className="form-grid" style={{ gridTemplateColumns: '1fr auto', alignItems: 'end' }}>
            <div className="form-field">
              <label htmlFor="revoke-user-id-input">{t('identity.revoke.targetLabel')}</label>
              <input
                id="revoke-user-id-input"
                className="input mono"
                value={revokeUserInput}
                onChange={(e) => setRevokeUserInput(e.target.value)}
                placeholder={t('identity.revoke.targetPlaceholder')}
              />
            </div>
            <button
              type="button"
              className="btn btn-danger"
              disabled={!revokeUserInput.trim()}
              onClick={() => setPendingRevokeUser(revokeUserInput.trim())}
            >
              <Zap size={14} />
              {t('identity.revoke.btn')}
            </button>
          </div>

          {data.recentRevocations.length > 0 && (
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>{t('identity.revoke.colUser')}</th>
                    <th>{t('identity.revoke.colEpoch')}</th>
                    <th>{t('identity.revoke.colReason')}</th>
                    <th>{t('identity.revoke.colBy')}</th>
                    <th>{t('identity.revoke.colTrace')}</th>
                  </tr>
                </thead>
                <tbody>
                  {data.recentRevocations.map((rev) => (
                    <tr key={rev.id}>
                      <td className="mono">{rev.userId}</td>
                      <td className="mono">
                        {rev.previousPe} → <strong>{rev.newPe}</strong>
                      </td>
                      <td>{rev.reason}</td>
                      <td className="mono">{rev.revokedBy}</td>
                      <td className="mono">{rev.traceId}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </section>

      {/* Mode 2 Legacy User-ID Mapping Table */}
      <section className="card" aria-label={t('identity.legacy.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <KeySquare size={16} />
            {t('identity.legacy.title')} (<code>X-Hub-Sig</code> + <code>X-Act-As-User</code>)
          </h2>
          <span className="muted">
            {t('identity.legacy.activeCount', { count: data.legacyMappings.length })}
          </span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <form onSubmit={handleAddMapping} className="form-grid" style={{ gridTemplateColumns: 'repeat(5, 1fr) auto', alignItems: 'end' }}>
            <div className="form-field">
              <label htmlFor="map-hub-user">{t('identity.legacy.hubUser')}</label>
              <input
                id="map-hub-user"
                className="input mono"
                required
                value={hubUserId}
                onChange={(e) => setHubUserId(e.target.value)}
                placeholder="u-buyer-12"
              />
            </div>
            <div className="form-field">
              <label htmlFor="map-display-name">{t('identity.legacy.displayName')}</label>
              <input
                id="map-display-name"
                className="input"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                placeholder={t('identity.legacy.displayNamePlaceholder')}
              />
            </div>
            <div className="form-field">
              <label htmlFor="map-connector">{t('identity.legacy.connector')}</label>
              <input
                id="map-connector"
                className="input mono"
                required
                value={connectorId}
                onChange={(e) => setConnectorId(e.target.value)}
                placeholder="wms-api"
              />
            </div>
            <div className="form-field">
              <label htmlFor="map-legacy-id">{t('identity.legacy.legacyId')}</label>
              <input
                id="map-legacy-id"
                className="input mono"
                required
                value={legacyEmployeeId}
                onChange={(e) => setLegacyEmployeeId(e.target.value)}
                placeholder="WMS_EMP_9012"
              />
            </div>
            <div className="form-field">
              <label htmlFor="map-site-id">{t('identity.legacy.siteId')}</label>
              <input
                id="map-site-id"
                className="input mono"
                required
                value={siteId}
                onChange={(e) => setSiteId(e.target.value)}
                placeholder="STORE-SH-012"
              />
            </div>
            <button type="submit" className="btn btn-primary">
              {t('identity.legacy.addBtn')}
            </button>
          </form>

          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>{t('identity.legacy.colUser')}</th>
                  <th>{t('identity.legacy.colConnector')}</th>
                  <th>{t('identity.legacy.colLegacyId')}</th>
                  <th>{t('identity.legacy.colSiteId')}</th>
                  <th>{t('identity.legacy.colAction')}</th>
                </tr>
              </thead>
              <tbody>
                {data.legacyMappings.map((m) => (
                  <tr key={m.id}>
                    <td>
                      <div className="mono">
                        <strong>{m.hubUserId}</strong>
                      </div>
                      <div className="muted">{m.displayName}</div>
                    </td>
                    <td>
                      <span className="badge badge-info">{m.connectorId}</span>
                    </td>
                    <td className="mono">{m.legacyEmployeeId}</td>
                    <td className="mono">{m.siteId}</td>
                    <td>
                      <button
                        type="button"
                        className="btn btn-sm"
                        onClick={() => handleDeleteMapping(m.id)}
                        aria-label={t('identity.legacy.removeAria', { id: m.hubUserId })}
                      >
                        <Trash2 size={12} />
                        {t('common.remove')}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      </section>

      {/* Minimal Platform Admin Roles */}
      <section className="card" aria-label={t('identity.admins.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <UserCheck size={16} />
            {t('identity.admins.title')}
          </h2>
          <span className="badge badge-neutral">{t('identity.admins.badge')}</span>
        </div>
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>{t('identity.admins.colAccount')}</th>
                <th>{t('identity.admins.colRole')}</th>
                <th>{t('identity.admins.colEpoch')}</th>
                <th>{t('identity.admins.colOps')}</th>
              </tr>
            </thead>
            <tbody>
              {data.platformAdmins.map((admin) => (
                <tr key={admin.userId}>
                  <td>
                    <div>
                      <strong>{admin.displayName}</strong>{' '}
                      <span className="mono muted">({admin.userId})</span>
                    </div>
                    <div className="muted">{admin.email}</div>
                  </td>
                  <td>
                    <select
                      aria-label={t('identity.admins.roleAria', { id: admin.userId })}
                      className="select"
                      style={{ maxWidth: 200 }}
                      value={admin.role}
                      onChange={(e) =>
                        handleRoleChange(admin.userId, e.target.value as PlatformAdminRole)
                      }
                    >
                      {ALLOWED_PLATFORM_ROLES.map((r) => (
                        <option key={r} value={r}>
                          {r}
                        </option>
                      ))}
                    </select>
                  </td>
                  <td className="mono">pe={admin.pe}</td>
                  <td>
                    <button
                      type="button"
                      className="btn btn-sm btn-danger"
                      onClick={() => setPendingRevokeUser(admin.userId)}
                    >
                      {t('identity.admins.revokeSession')}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      {/* Emergency pe Revocation Confirmation Guard */}
      <ConfirmGuardModal
        open={Boolean(pendingRevokeUser)}
        title={t('identity.revokeModal.title', { id: pendingRevokeUser ?? '' })}
        description={t('identity.revokeModal.desc', { id: pendingRevokeUser ?? '' })}
        severity="danger"
        confirmLabel={t('identity.revokeModal.confirm')}
        requireReason
        reasonLabel={t('identity.revokeModal.reasonLabel')}
        reasonPlaceholder={t('identity.revokeModal.reasonPlaceholder')}
        submitting={revoking}
        onCancel={() => setPendingRevokeUser(null)}
        onConfirm={handleConfirmRevoke}
      />
    </div>
  );
}
