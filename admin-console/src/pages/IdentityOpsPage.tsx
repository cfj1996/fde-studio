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
      setError(err instanceof Error ? err.message : 'Failed to load identity ops');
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
      setError(err instanceof Error ? err.message : 'Failed to save legacy mapping');
    }
  };

  const handleDeleteMapping = async (id: string) => {
    setError(null);
    try {
      await client.deleteLegacyMapping(id);
      await loadIdentity();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to delete mapping');
    }
  };

  const handleRoleChange = async (userId: string, role: PlatformAdminRole) => {
    setError(null);
    try {
      await client.updatePlatformAdminRole(userId, role);
      await loadIdentity();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to update platform role');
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
      setError(err instanceof Error ? err.message : 'Emergency pe revocation failed');
    } finally {
      setRevoking(false);
    }
  };

  if (loading || !data) {
    return <div className="muted">Loading identity &amp; platform ops...</div>;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>Identity Mapping &amp; Platform Ops</h1>
          <p className="page-subtitle">
            Legacy user-ID mappings for Mode 2 signed delegation (<code>X-Act-As-User</code>),
            minimal platform console roles (<code>platform_admin</code> / <code>auditor</code> /{' '}
            <code>operator</code>), and 3-second Redis <code>pe</code> emergency token revocation.
          </p>
        </div>
      </div>

      {/* Explicit Zero Business RBAC Notice */}
      <div className="callout callout-info" data-testid="zero-business-rbac-banner">
        <Info size={18} />
        <div>
          <strong>Zero Business Role Table by Design (§3.5):</strong> Enterprise Hub never stores
          or duplicates business RBAC roles (e.g., Store Manager, Buyer, Finance Clerk). All business
          capabilities bind directly to federated <code>getUserPermissions</code> keys queried from
          the 10 downstream systems. Only minimal platform console roles exist below.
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
            <strong>3-Second Emergency Revocation Triggered:</strong> User{' '}
            <code>{revocationBanner.userId}</code> policy epoch bumped{' '}
            <code>
              pe {revocationBanner.previousPe} → {revocationBanner.newPe}
            </code>{' '}
            (enforced across all Hub replicas within ≤{revocationBanner.effectiveWithinSeconds}s,
            trace <code>{revocationBanner.traceId}</code>).
          </div>
        </div>
      )}

      {/* 3-Second Emergency User pe Revocation */}
      <section className="card" aria-label="3-Second Emergency User Revocation">
        <div className="card-header">
          <h2 className="card-title">
            <UserX size={16} color="#dc2626" />
            3-Second Emergency User <code>pe</code> Revocation
          </h2>
          <span className="badge badge-danger">Invalidates MCP + Approval JWTs ≤ 3s</span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div className="form-grid" style={{ gridTemplateColumns: '1fr auto', alignItems: 'end' }}>
            <div className="form-field">
              <label htmlFor="revoke-user-id-input">Target Hub User ID</label>
              <input
                id="revoke-user-id-input"
                className="input mono"
                value={revokeUserInput}
                onChange={(e) => setRevokeUserInput(e.target.value)}
                placeholder="e.g. u-store-mgr-08"
              />
            </div>
            <button
              type="button"
              className="btn btn-danger"
              disabled={!revokeUserInput.trim()}
              onClick={() => setPendingRevokeUser(revokeUserInput.trim())}
            >
              <Zap size={14} />
              Revoke User Tokens (pe++)
            </button>
          </div>

          {data.recentRevocations.length > 0 && (
            <div className="table-wrap">
              <table className="data-table">
                <thead>
                  <tr>
                    <th>User ID</th>
                    <th>Policy Epoch (pe)</th>
                    <th>Reason</th>
                    <th>Revoked By</th>
                    <th>Trace ID</th>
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
      <section className="card" aria-label="Mode 2 Legacy User-ID Mappings">
        <div className="card-header">
          <h2 className="card-title">
            <KeySquare size={16} />
            Mode 2 Legacy User-ID Mappings (<code>X-Hub-Sig</code> + <code>X-Act-As-User</code>)
          </h2>
          <span className="muted">{data.legacyMappings.length} mappings active</span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <form onSubmit={handleAddMapping} className="form-grid" style={{ gridTemplateColumns: 'repeat(5, 1fr) auto', alignItems: 'end' }}>
            <div className="form-field">
              <label htmlFor="map-hub-user">Hub User ID</label>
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
              <label htmlFor="map-display-name">Display Name</label>
              <input
                id="map-display-name"
                className="input"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                placeholder="Zhang Min"
              />
            </div>
            <div className="form-field">
              <label htmlFor="map-connector">Connector</label>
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
              <label htmlFor="map-legacy-id">Legacy Employee ID</label>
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
              <label htmlFor="map-site-id">X-Site-Id</label>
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
              Add Mapping
            </button>
          </form>

          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Hub User</th>
                  <th>Connector</th>
                  <th>Legacy Employee ID (X-Act-As-User)</th>
                  <th>Site ID (X-Site-Id)</th>
                  <th>Action</th>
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
                        aria-label={`Remove mapping ${m.hubUserId}`}
                      >
                        <Trash2 size={12} />
                        Remove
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
      <section className="card" aria-label="Minimal Platform Admin Roles">
        <div className="card-header">
          <h2 className="card-title">
            <UserCheck size={16} />
            Minimal Platform Console Roles (Zero Business Overlap)
          </h2>
          <span className="badge badge-neutral">
            Only: platform_admin · operator · auditor
          </span>
        </div>
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>Admin Account</th>
                <th>Platform Role</th>
                <th>Policy Epoch (pe)</th>
                <th>Quick Ops</th>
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
                      aria-label={`Platform role for ${admin.userId}`}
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
                      Revoke Session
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
        title={`Emergency 3-Second Revocation: ${pendingRevokeUser ?? ''}`}
        description={`Incrementing Redis policy epoch (pe) for ${pendingRevokeUser ?? ''} immediately invalidates all active MCP Bearer tokens and approval session JWTs within 3 seconds across all Hub replicas.`}
        severity="danger"
        confirmLabel="Confirm pe Revocation"
        requireReason
        reasonLabel="Security Revocation Reason"
        reasonPlaceholder="e.g. Compromised laptop / immediate offboarding"
        submitting={revoking}
        onCancel={() => setPendingRevokeUser(null)}
        onConfirm={handleConfirmRevoke}
      />
    </div>
  );
}
