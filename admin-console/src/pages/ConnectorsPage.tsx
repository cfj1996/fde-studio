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
import { useI18n } from '../i18n';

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
  const { t } = useI18n();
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
      setError(err instanceof Error ? err.message : t('connectors.err.load'));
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
      setError(err instanceof Error ? err.message : t('connectors.err.save'));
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
      setError(err instanceof Error ? err.message : t('connectors.err.rotate'));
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
      setError(err instanceof Error ? err.message : t('connectors.err.probe'));
    } finally {
      setProbing(false);
    }
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div className="page-header">
        <div>
          <h1>{t('connectors.title')}</h1>
          <p className="page-subtitle">
            {t('connectors.subtitlePrefix')} <code>dev|staging|prod</code>{' '}
            {t('connectors.subtitleSuffix')}
          </p>
        </div>
        <button type="button" className="btn btn-primary" onClick={openCreateModal}>
          <Plus size={15} />
          {t('connectors.registerBtn')}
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
            <strong>{t('connectors.rotation.bannerTitle')}</strong>{' '}
            <code>{rotationResult.connectorId}</code> {t('connectors.rotation.bannerRewrapped')}{' '}
            <code>{rotationResult.cipher}</code> {t('connectors.rotation.bannerFrom')}{' '}
            <code>v{rotationResult.previousKeyVersion}</code> {t('connectors.rotation.bannerTo')}{' '}
            <code>v{rotationResult.newKeyVersion}</code> ({t('connectors.rotation.bannerTrace')}{' '}
            <code>{rotationResult.traceId}</code>). {t('connectors.rotation.bannerZeroPlaintext')}
          </div>
        </div>
      )}

      {/* Connectors Table */}
      <section className="card" aria-label={t('connectors.table.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <Sliders size={16} />
            {t('connectors.table.title', { count: connectors.length })}
          </h2>
          <span className="muted">{t('connectors.table.subtitle')}</span>
        </div>

        <div className="table-wrap">
          {loading ? (
            <div className="card-body muted">{t('connectors.table.loading')}</div>
          ) : (
            <table className="data-table">
              <thead>
                <tr>
                  <th>{t('connectors.table.colConnector')}</th>
                  <th>{t('connectors.table.colAuth')}</th>
                  <th>{t('connectors.table.colSecret')}</th>
                  <th>{t('connectors.table.colPerm')}</th>
                  <th>{t('connectors.table.colResilience')}</th>
                  <th>{t('connectors.table.colActions')}</th>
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
                        <span className="muted">
                          {t('connectors.table.zeroPlaintext', { cipher: c.secretEnvelope.cipher })}
                        </span>
                        <span className="muted">{c.secretEnvelope.kmsKeyAlias}</span>
                      </div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 4, alignItems: 'flex-start' }}>
                        <PermissionHealthBadge status={c.permissionProvider.status} />
                        <span className="mono muted">{c.permissionProvider.endpoint}</span>
                        <span className="muted">
                          {t('connectors.table.ttl', {
                            ttl: c.permissionProvider.cacheTtlSeconds,
                            latency: c.permissionProvider.lastProbeLatencyMs,
                          })}
                        </span>
                      </div>
                    </td>
                    <td>
                      <div style={{ display: 'flex', flexDirection: 'column', gap: 4, alignItems: 'flex-start' }}>
                        <CircuitBreakerBadge state={c.resilience.circuitBreakerState} />
                        <span className="muted">
                          {t('connectors.table.failThreshold', {
                            threshold: c.resilience.failureThreshold,
                            cooldown: c.resilience.cooldownSeconds,
                          })}
                        </span>
                        <span className="muted">
                          {t('connectors.table.bulkhead', {
                            max: c.resilience.bulkheadMaxConcurrent,
                            rps: c.resilience.rateLimitRps,
                            burst: c.resilience.rateLimitBurst,
                          })}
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
                          {t('connectors.table.configure')}
                        </button>
                        <button
                          type="button"
                          className="btn btn-sm btn-warn"
                          onClick={() => setRotateTarget(c)}
                          aria-label={t('connectors.table.rotateAria', { id: c.id })}
                        >
                          <RefreshCw size={12} />
                          {t('connectors.table.rotateKey')}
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
      <section className="card" aria-label={t('connectors.probe.aria')}>
        <div className="card-header">
          <h2 className="card-title">
            <Activity size={16} />
            {t('connectors.probe.titlePrefix')} <code>getUserPermissions</code>{' '}
            {t('connectors.probe.titleSuffix')}
          </h2>
          <span className="badge badge-info">{t('connectors.probe.nsBadge')}</span>
        </div>
        <div className="card-body" style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div className="form-grid" style={{ gridTemplateColumns: '1fr 1fr auto', alignItems: 'end' }}>
            <div className="form-field">
              <label htmlFor="probe-connector-select">{t('connectors.probe.targetLabel')}</label>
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
              <label htmlFor="probe-user-input">{t('connectors.probe.userLabel')}</label>
              <input
                id="probe-user-input"
                className="input mono"
                value={probeUserId}
                onChange={(e) => setProbeUserId(e.target.value)}
                placeholder={t('connectors.probe.userPlaceholder')}
              />
            </div>
            <button
              type="button"
              className="btn btn-primary"
              onClick={handleRunProbe}
              disabled={probing || !probeConnectorId}
            >
              {probing ? t('connectors.probe.running') : t('connectors.probe.runBtn')}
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
                    {t('connectors.probe.resultTitle', { connectorId: probeResult.connectorId })}{' '}
                    <code>{probeResult.userId}</code>:
                  </strong>
                  <span className={`badge ${probeResult.status === 'ok' ? 'badge-ok' : 'badge-danger'}`}>
                    {probeResult.status === 'ok'
                      ? t('connectors.probe.statusOk')
                      : t('connectors.probe.statusDenied')}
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
                      {t('connectors.probe.optionalDataScopes')} <code>data_scopes</code>:{' '}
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
        <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label={t('connectors.form.aria')}>
          <div className="modal-panel" style={{ maxWidth: 660 }}>
            <div className="modal-header">
              <h2>
                {editingId
                  ? t('connectors.form.titleEdit', { id: editingId })
                  : t('connectors.form.titleNew')}
              </h2>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setShowForm(false)}
                aria-label={t('connectors.form.closeAria')}
              >
                <X size={14} />
              </button>
            </div>
            <form onSubmit={handleSaveConnector}>
              <div className="modal-body">
                <div className="form-grid">
                  <div className="form-field">
                    <label htmlFor="conn-id">{t('connectors.form.id')}</label>
                    <input
                      id="conn-id"
                      className="input mono"
                      required
                      disabled={Boolean(editingId)}
                      value={formState.id}
                      onChange={(e) => setFormState({ ...formState, id: e.target.value })}
                      placeholder={t('connectors.form.idPlaceholder')}
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-env">{t('connectors.form.env')}</label>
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
                    <label htmlFor="conn-name">{t('connectors.form.name')}</label>
                    <input
                      id="conn-name"
                      className="input"
                      required
                      value={formState.name}
                      onChange={(e) => setFormState({ ...formState, name: e.target.value })}
                      placeholder={t('connectors.form.namePlaceholder')}
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-domain">{t('connectors.form.domain')}</label>
                    <input
                      id="conn-domain"
                      className="input"
                      value={formState.systemDomain}
                      onChange={(e) => setFormState({ ...formState, systemDomain: e.target.value })}
                    />
                  </div>
                  <div className="form-field full">
                    <label htmlFor="conn-url">{t('connectors.form.url')}</label>
                    <input
                      id="conn-url"
                      className="input mono"
                      required
                      value={formState.baseUrl}
                      onChange={(e) => setFormState({ ...formState, baseUrl: e.target.value })}
                    />
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-auth-mode">{t('connectors.form.authMode')}</label>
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
                      <option value="oauth_obo">{t('connectors.form.authMode.oauthObo')}</option>
                      <option value="hub_signed_header">
                        {t('connectors.form.authMode.signedHeader')}
                      </option>
                      <option value="service_account">
                        {t('connectors.form.authMode.serviceAccount')}
                      </option>
                    </select>
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-asset-policy">{t('connectors.form.assetPolicy')}</label>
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
                      <option value="r1_direct_oss">{t('connectors.form.assetPolicy.r1')}</option>
                      <option value="r2_hub_staging">{t('connectors.form.assetPolicy.r2')}</option>
                    </select>
                  </div>
                  <div className="form-field">
                    <label htmlFor="conn-perm-endpoint">{t('connectors.form.permEndpoint')}</label>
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
                    <label htmlFor="conn-perm-cel">{t('connectors.form.permCel')}</label>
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
                    <label htmlFor="conn-cb-threshold">{t('connectors.form.cbThreshold')}</label>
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
                    <label htmlFor="conn-bulkhead">{t('connectors.form.bulkhead')}</label>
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
                    <label htmlFor="conn-rps">{t('connectors.form.rps')}</label>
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
                    <label htmlFor="conn-burst">{t('connectors.form.burst')}</label>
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
                    <label htmlFor="conn-secret">{t('connectors.form.secret')}</label>
                    <input
                      id="conn-secret"
                      type="password"
                      className="input mono"
                      value={formState.secretMaterial ?? ''}
                      onChange={(e) =>
                        setFormState({ ...formState, secretMaterial: e.target.value })
                      }
                      placeholder={t('connectors.form.secretPlaceholder')}
                    />
                  </div>
                </div>
              </div>
              <div className="modal-footer">
                <button type="button" className="btn" onClick={() => setShowForm(false)}>
                  {t('common.cancel')}
                </button>
                <button type="submit" className="btn btn-primary" disabled={saving}>
                  {saving ? t('connectors.form.savingBtn') : t('connectors.form.saveBtn')}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {/* KMS Key Rotation Guard Modal */}
      <ConfirmGuardModal
        open={Boolean(rotateTarget)}
        title={t('connectors.rotateModal.title', { id: rotateTarget?.id ?? '' })}
        description={t('connectors.rotateModal.desc', {
          id: rotateTarget?.id ?? '',
          from: rotateTarget?.secretEnvelope.keyVersion ?? 0,
          to: (rotateTarget?.secretEnvelope.keyVersion ?? 0) + 1,
        })}
        severity="warn"
        confirmLabel={t('connectors.rotateModal.confirm')}
        submitting={rotating}
        onCancel={() => setRotateTarget(null)}
        onConfirm={handleConfirmRotate}
      />
    </div>
  );
}
