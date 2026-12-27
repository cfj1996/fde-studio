import { useEffect, useState } from 'react';
import {
  Activity,
  KeyRound,
  Plus,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  Sliders,
  X,
} from 'lucide-react';
import type { ControlPlaneClient } from '../api/controlClient';
import type {
  AssetPolicyMode,
  ConnectorDTO,
  DownstreamAuthMode,
  HubEnvironment,
  KeyRotationResultDTO,
  PermissionProbeResultDTO,
  UpsertConnectorInput,
} from '../api/types';
import {
  AuthModeBadge,
  CircuitBreakerBadge,
  EnvBadge,
  PermissionHealthBadge,
} from '../components/StatusBadges';
import { ConfirmGuardModal } from '../components/ConfirmGuardModal';

interface ConnectorsPageProps {
  client: ControlPlaneClient;
  onDataMutated: () => void;
}

const EMPTY_FORM: UpsertConnectorInput = {
  id: '',
  name: '',
  systemDomain: 'ecommerce',
  env: 'prod',
  baseUrl: 'https://',
  authMode: 'hub_signed_header',
  assetPolicy: 'r2_hub_staging',
  permissionEndpoint: '/internal/auth/getUserPermissions',
  permissionCelExtractor: 'resp.permissions',
  permissionCacheTtlSeconds: 180,
  failureThreshold: 5,
  cooldownSeconds: 30,
  bulkheadMaxConcurrent: 25,
  rateLimitRps: 60,
  rateLimitBurst: 100,
  secretMaterial: '',
};

export function ConnectorsPage({ client, onDataMutated }: ConnectorsPageProps) {
  const [connectors, setConnectors] = useState<ConnectorDTO[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [rotationResult, setRotationResult] = useState<KeyRotationResultDTO | null>(null);
  const [rotateTarget, setRotateTarget] = useState<ConnectorDTO | null>(null);
  const [rotating, setRotating] = useState(false);

  // Live getUserPermissions probe state
  const [probeConnectorId, setProbeConnectorId] = useState<string>('mall-api');
  const [probeUserId, setProbeUserId] = useState<string>('u-store-mgr-08');
  const [probing, setProbing] = useState(false);
  const [probeResult, setProbeResult] = useState<PermissionProbeResultDTO | null>(null);

  // Upsert modal state
  const [showForm, setShowForm] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [formState, setFormState] = useState<UpsertConnectorInput>(EMPTY_FORM);
  const [saving, setSaving] = useState(false);

  const loadConnectors = async () => {
    setLoading(true);
    setError(null);
    try {
      const list = await client.listConnectors();
      setConnectors(list);
      if (list.length > 0 && !list.some((c) => c.id === probeConnectorId)) {
        setProbeConnectorId(list[0].id);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load connectors');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadConnectors();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client]);

  const openCreateModal = () => {
    setEditingId(null);
    setFormState(EMPTY_FORM);
    setShowForm(true);
  };

  const openEditModal = (connector: ConnectorDTO) => {
    setEditingId(connector.id);
    setFormState({
      id: connector.id,
      name: connector.name,
      systemDomain: connector.systemDomain,
      env: connector.env,
      baseUrl: connector.baseUrl,
      authMode: connector.authMode,
      assetPolicy: connector.assetPolicy,
      permissionEndpoint: connector.permissionProvider.endpoint,
      permissionCelExtractor: connector.permissionProvider.celExtractor,
      permissionCacheTtlSeconds: connector.permissionProvider.cacheTtlSeconds,
      failureThreshold: connector.resilience.failureThreshold,
      cooldownSeconds: connector.resilience.cooldownSeconds,
      bulkheadMaxConcurrent: connector.resilience.bulkheadMaxConcurrent,
      rateLimitRps: connector.resilience.rateLimitRps,
      rateLimitBurst: connector.resilience.rateLimitBurst,
      secretMaterial: '',
    });
    setShowForm(true);
  };

  const handleSaveConnector = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!formState.id.trim() || !formState.name.trim()) return;
    setSaving(true);
    setError(null);
    try {
      await client.upsertConnector(formState);
      setShowForm(false);
      await loadConnectors();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save connector');
    } finally {
      setSaving(false);
    }
  };

  const handleConfirmRotate = async () => {
    if (!rotateTarget) return;
    setRotating(true);
    setError(null);
    try {
      const res = await client.rotateConnectorKey(rotateTarget.id);
      setRotationResult(res);
      setRotateTarget(null);
      await loadConnectors();
      onDataMutated();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'KMS key rotation failed');
    } finally {
      setRotating(false);
    }
  };

  const handleRunProbe = async () => {
    if (!probeConnectorId || !probeUserId.trim()) return;
    setProbing(true);
    setError(null);
    try {
      const res = await client.probeUserPermissions(probeConnectorId, probeUserId.trim());
      setProbeResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Permission probe failed');
    } finally {
      setProbing(false);
    }
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>System Connectors &amp; KMS Secrets</h1>
          <p className="page-subtitle">
            Reusable 10-system connector layer: physical <code>dev|staging|prod</code> env lock,
            3-mode downstream auth (No Token Passthrough), AES-256-GCM envelope encryption,
            Fail-Closed permission providers, and per-connector circuit breaker / bulkhead / rate limits.
          </p>
        </div>
        <button type="button" className="btn btn-primary" onClick={openCreateModal}>
          <Plus size={15} />
          Register Connector
        </button>
      </div>

      {error && (
        <div className="callout callout-danger" role="alert">
          <ShieldAlert size={16} />
          <div>{error}</div>
        </div>
      )}

      {rotationResult && (
        <div className="callout callout-ok" role="status" data-testid="kms-rotation-banner">
          <KeyRound size={16} />
          <div>
            <strong>KMS Envelope Key Rotated:</strong> <code>{rotationResult.connectorId}</code>{' '}
            re-wrapped with <code>{rotationResult.cipher}</code> from{' '}
            <code>v{rotationResult.previousKeyVersion}</code> to{' '}
            <code>v{rotationResult.newKeyVersion}</code> (trace{' '}
            <code>{rotationResult.traceId}</code>). Zero plaintext persisted.
          </div>
        </div>
      )}

      {/* Connectors Table */}
      <section className="card" aria-label="System Connectors">
        <div className="card-header">
          <h2 className="card-title">
            <Sliders size={16} />
            Registered Downstream Connectors ({connectors.length})
          </h2>
          <span className="muted">Secrets wrapped via external KMS (AES-256-GCM)</span>
        </div>

        <div className="table-wrap">
          {loading ? (
            <div className="card-body muted">Loading connectors...</div>
          ) : (
            <table className="data-table">
              <thead>
                <tr>
                  <th>Connector &amp; Env Lock</th>
                  <th>Downstream Auth &amp; Policy</th>
                  <th>KMS Envelope Secret</th>
                  <th>Permission Provider (Fail-Closed)</th>
                  <th>Resilience (CB / Bulkhead / Rate)</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {connectors.map((c) => (
                  <tr key={c.id} data-testid={`connector-row-${c.id}`}>
                    <td>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                        <strong>{c.id}</strong>
                        <EnvBadge env={c.env} />
                      </div>
                      <div className="muted">{c.name}</div>
                      <div className="mono muted">{c.baseUrl}</div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 5, alignItems: 'flex-start' }}>
                        <AuthModeBadge mode={c.authMode} />
                        <span className="badge badge-neutral">{c.assetPolicy}</span>
                      </div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                        <span className="mono" data-testid={`key-version-${c.id}`}>
                          key_version: <strong>v{c.secretEnvelope.keyVersion}</strong>
                        </span>
                        <span className="muted">{c.secretEnvelope.cipher} · zero plaintext</span>
                        <span className="muted">{c.secretEnvelope.kmsKeyAlias}</span>
                      </div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 4, alignItems: 'flex-start' }}>
                        <PermissionHealthBadge status={c.permissionProvider.status} />
                        <span className="mono muted">{c.permissionProvider.endpoint}</span>
                        <span className="muted">
                          TTL {c.permissionProvider.cacheTtlSeconds}s · {c.permissionProvider.lastProbeLatencyMs}ms
                        </span>
                      </div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 4, alignItems: 'flex-start' }}>
                        <CircuitBreakerBadge state={c.resilience.circuitBreakerState} />
                        <span className="muted">
                          Fail ≥ {c.resilience.failureThreshold} / {c.resilience.cooldownSeconds}s
                        </span>
                        <span className="muted">
                          Bulkhead {c.resilience.bulkheadMaxConcurrent} · {c.resilience.rateLimitRps} rps (burst {c.resilience.rateLimitBurst})
                        </span>
                      </div>
                    </td>
                    <td>
                      <div className="btn-row">
                        <button
                          type="button"
                          className="btn btn-sm"
                          onClick={() => openEditModal(c)}
                        >
                          Configure
                        </button>
                        <button
                          type="button"
                          className="btn btn-sm btn-warn"
                          onClick={() => setRotateTarget(c)}
                          aria-label={`Rotate KMS key for ${c.id}`}
                        >
                          <RefreshCw size={12} />
                          Rotate Key
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </section>

      {/* Live getUserPermissions Probe Panel */}
      <section className="card" aria-label="Live getUserPermissions Probe">
        <div className="card-header">
          <h2 className="card-title">
            <Activity size={16} />
            Live <code>getUserPermissions</code> Probe (Bypass Cache · Fail-Closed Check)
          </h2>
          <span className="badge badge-info">Namespace Isolation: &lt;connector_id&gt;::&lt;perm_key&gt;</span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div className="form-grid" style={{ gridTemplateColumns: '1fr 1fr auto', alignItems: 'end' }}>
            <div className="form-field">
              <label htmlFor="probe-connector-select">Target Connector</label>
              <select
                id="probe-connector-select"
                className="select"
                value={probeConnectorId}
                onChange={(e) => setProbeConnectorId(e.target.value)}
              >
                {connectors.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.id} ({c.permissionProvider.status})
                  </option>
                ))}
              </select>
            </div>
            <div className="form-field">
              <label htmlFor="probe-user-input">Hub User ID</label>
              <input
                id="probe-user-input"
                className="input mono"
                value={probeUserId}
                onChange={(e) => setProbeUserId(e.target.value)}
                placeholder="e.g. u-store-mgr-08"
              />
            </div>
            <button
              type="button"
              className="btn btn-primary"
              onClick={handleRunProbe}
              disabled={probing || !probeConnectorId}
            >
              {probing ? 'Probing...' : 'Run Permission Probe'}
            </button>
          </div>

          {probeResult && (
            <div
              className={`callout ${
                probeResult.status === 'ok' ? 'callout-ok' : 'callout-danger'
              }`}
              data-testid="permission-probe-result"
            >
              {probeResult.status === 'ok' ? (
                <ShieldCheck size={18} />
              ) : (
                <ShieldAlert size={18} />
              )}
              <div style={{ width: '100%' }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                  <strong>
                    Probe {probeResult.connectorId} for <code>{probeResult.userId}</code>:
                  </strong>
                  <span className={`badge ${probeResult.status === 'ok' ? 'badge-ok' : 'badge-danger'}`}>
                    {probeResult.status === 'ok' ? 'OK (Cache Bypassed)' : 'DENIED · FAIL-CLOSED'}
                  </span>
                  <span className="muted">{probeResult.latencyMs}ms</span>
                </div>

                {probeResult.status === 'ok' ? (
                  <>
                    <div className="key-chip-list">
                      {probeResult.namespacedPermissions.map((perm) => (
                        <span key={perm} className="key-chip">
                          {perm}
                        </span>
                      ))}
                    </div>
                    <div className="muted" style={{ marginTop: 8 }}>
                      Optional <code>data_scopes</code>:{' '}
                      <code>{JSON.stringify(probeResult.dataScopes)}</code>
                    </div>
                  </>
                ) : (
                  <div style={{ marginTop: 6 }}>
                    <strong>{probeResult.errorCode}:</strong> {probeResult.errorMessage}
                  </div>
                )}
              </div>
            </div>
          )}
        </div>
      </section>

      {/* Upsert Connector Modal */}
      {showForm && (
        <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label="Configure Connector">
          <div className="modal-panel" style={{ maxWidth: 660 }}>
            <div className="modal-header">
              <h2>{editingId ? `Configure Connector: ${editingId}` : 'Register System Connector'}</h2>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setShowForm(false)}
                aria-label="Close connector form"
              >
                <X size={14} />
              </button>
            </div>
            <form onSubmit={handleSaveConnector}>
              <div className="modal-body">
                <div className="form-grid">
                  <div className="form-field">
                    <label htmlFor="conn-id">Connector ID</label>
                    <input
                      id="conn-id"
                      className="input mono"
                      required
                      disabled={Boolean(editingId)}
                      value={formState.id}
                      onChange={(e) => setFormState({ ...formState, id: e.target.value })}
                      placeholder="e.g. erp-api"
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-env">Physical Env Lock</label>
                    <select
                      id="conn-env"
                      className="select"
                      value={formState.env}
                      onChange={(e) =>
                        setFormState({ ...formState, env: e.target.value as HubEnvironment })
                      }
                    >
                      <option value="dev">dev</option>
                      <option value="staging">staging</option>
                      <option value="prod">prod</option>
                    </select>
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-name">Display Name</label>
                    <input
                      id="conn-name"
                      className="input"
                      required
                      value={formState.name}
                      onChange={(e) => setFormState({ ...formState, name: e.target.value })}
                      placeholder="ERP Inventory Service (Java)"
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-domain">System Domain</label>
                    <input
                      id="conn-domain"
                      className="input"
                      value={formState.systemDomain}
                      onChange={(e) => setFormState({ ...formState, systemDomain: e.target.value })}
                    />
                  </div>
                  <div className="form-field full">
                    <label htmlFor="conn-url">Internal Base URL (Zero Public Exposure)</label>
                    <input
                      id="conn-url"
                      className="input mono"
                      required
                      value={formState.baseUrl}
                      onChange={(e) => setFormState({ ...formState, baseUrl: e.target.value })}
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-auth-mode">Downstream Auth Mode</label>
                    <select
                      id="conn-auth-mode"
                      className="select"
                      value={formState.authMode}
                      onChange={(e) =>
                        setFormState({
                          ...formState,
                          authMode: e.target.value as DownstreamAuthMode,
                        })
                      }
                    >
                      <option value="oauth_obo">oauth_obo (Mode 1 · OAuth 2.1 OBO)</option>
                      <option value="hub_signed_header">
                        hub_signed_header (Mode 2 · X-Hub-Sig + X-Act-As-User)
                      </option>
                      <option value="service_account">
                        service_account (Mode 3 · Managed Service Account)
                      </option>
                    </select>
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-asset-policy">Asset Upload Policy</label>
                    <select
                      id="conn-asset-policy"
                      className="select"
                      value={formState.assetPolicy}
                      onChange={(e) =>
                        setFormState({
                          ...formState,
                          assetPolicy: e.target.value as AssetPolicyMode,
                        })
                      }
                    >
                      <option value="r1_direct_oss">r1_direct_oss (Direct OSS Presigned PUT)</option>
                      <option value="r2_hub_staging">r2_hub_staging (Hub Ephemeral Staging Bucket)</option>
                    </select>
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-perm-endpoint">Permission Provider Endpoint</label>
                    <input
                      id="conn-perm-endpoint"
                      className="input mono"
                      required
                      value={formState.permissionEndpoint}
                      onChange={(e) =>
                        setFormState({ ...formState, permissionEndpoint: e.target.value })
                      }
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-perm-cel">CEL Key Extractor</label>
                    <input
                      id="conn-perm-cel"
                      className="input mono"
                      value={formState.permissionCelExtractor}
                      onChange={(e) =>
                        setFormState({ ...formState, permissionCelExtractor: e.target.value })
                      }
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-cb-threshold">Circuit Breaker Failure Threshold</label>
                    <input
                      id="conn-cb-threshold"
                      type="number"
                      min={1}
                      className="input"
                      value={formState.failureThreshold}
                      onChange={(e) =>
                        setFormState({ ...formState, failureThreshold: Number(e.target.value) })
                      }
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-bulkhead">Bulkhead Max Concurrent</label>
                    <input
                      id="conn-bulkhead"
                      type="number"
                      min={1}
                      className="input"
                      value={formState.bulkheadMaxConcurrent}
                      onChange={(e) =>
                        setFormState({
                          ...formState,
                          bulkheadMaxConcurrent: Number(e.target.value),
                        })
                      }
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-rps">Rate Limit (RPS)</label>
                    <input
                      id="conn-rps"
                      type="number"
                      min={1}
                      className="input"
                      value={formState.rateLimitRps}
                      onChange={(e) =>
                        setFormState({ ...formState, rateLimitRps: Number(e.target.value) })
                      }
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-burst">Rate Limit Burst</label>
                    <input
                      id="conn-burst"
                      type="number"
                      min={1}
                      className="input"
                      value={formState.rateLimitBurst}
                      onChange={(e) =>
                        setFormState({ ...formState, rateLimitBurst: Number(e.target.value) })
                      }
                    />
                  </div>
                  <div className="form-field full">
                    <label htmlFor="conn-secret">
                      Update Downstream Secret (Write-Only · KMS AES-256-GCM Encrypted)
                    </label>
                    <input
                      id="conn-secret"
                      type="password"
                      className="input mono"
                      value={formState.secretMaterial ?? ''}
                      onChange={(e) =>
                        setFormState({ ...formState, secretMaterial: e.target.value })
                      }
                      placeholder="Leave blank to retain existing encrypted envelope"
                    />
                  </div>
                </div>
              </div>
              <div className="modal-footer">
                <button type="button" className="btn" onClick={() => setShowForm(false)}>
                  Cancel
                </button>
                <button type="submit" className="btn btn-primary" disabled={saving}>
                  {saving ? 'Saving...' : 'Save Connector'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* KMS Key Rotation Guard Modal */}
      <ConfirmGuardModal
        open={Boolean(rotateTarget)}
        title={`Rotate KMS Envelope Key (${rotateTarget?.id ?? ''})`}
        description={`This will re-wrap downstream credentials for ${rotateTarget?.id ?? ''} using AES-256-GCM and increment key_version from v${rotateTarget?.secretEnvelope.keyVersion ?? 0} to v${(rotateTarget?.secretEnvelope.keyVersion ?? 0) + 1}. Existing in-flight requests continue seamlessly.`}
        severity="warn"
        confirmLabel="Confirm KMS Key Rotation"
        submitting={rotating}
        onCancel={() => setRotateTarget(null)}
        onConfirm={handleConfirmRotate}
      />
    </div>
  );
}
