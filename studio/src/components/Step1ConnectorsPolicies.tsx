import React, { useState } from 'react';
import type {
  AssetPolicy,
  AssetPolicyMode,
  BusinessPack,
  EnvTarget,
  PermissionMatchMode,
  SystemConnector,
} from '../types/studio';

interface Step1Props {
  pack: BusinessPack;
  onChange: (next: BusinessPack) => void;
}

const ENV_BADGE_LABELS: Record<EnvTarget, string> = {
  dev: 'DEV · Local Write Allowed',
  staging: 'STAGING · Safe Pre-Prod',
  prod: 'PROD · LOCAL WRITE LOCKED',
};

export const Step1ConnectorsPolicies: React.FC<Step1Props> = ({ pack, onChange }) => {
  const [newReqPerm, setNewReqPerm] = useState('');
  const [newApprovalPerm, setNewApprovalPerm] = useState('');

  const toggleConnector = (connectorId: string) => {
    const selected = pack.selectedConnectorIds.includes(connectorId)
      ? pack.selectedConnectorIds.filter((id) => id !== connectorId)
      : [...pack.selectedConnectorIds, connectorId];
    onChange({ ...pack, selectedConnectorIds: selected });
  };

  const updateConnector = (connectorId: string, patch: Partial<SystemConnector>) => {
    onChange({
      ...pack,
      connectors: pack.connectors.map((c) => (c.id === connectorId ? { ...c, ...patch } : c)),
    });
  };

  const updateAssetPolicy = (policyId: string, patch: Partial<AssetPolicy>) => {
    onChange({
      ...pack,
      assetPolicies: pack.assetPolicies.map((p) => (p.id === policyId ? { ...p, ...patch } : p)),
    });
  };

  const addRequiredPerm = () => {
    const trimmed = newReqPerm.trim();
    if (!trimmed) return;
    if (pack.capability.requiredPermissions.includes(trimmed)) return;
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        requiredPermissions: [...pack.capability.requiredPermissions, trimmed],
      },
    });
    setNewReqPerm('');
  };

  const removeRequiredPerm = (perm: string) => {
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        requiredPermissions: pack.capability.requiredPermissions.filter((p) => p !== perm),
      },
    });
  };

  const addApprovalPerm = () => {
    const trimmed = newApprovalPerm.trim();
    if (!trimmed) return;
    if (pack.capability.approvalPermissions.includes(trimmed)) return;
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        approvalPermissions: [...pack.capability.approvalPermissions, trimmed],
      },
    });
    setNewApprovalPerm('');
  };

  const removeApprovalPerm = (perm: string) => {
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        approvalPermissions: pack.capability.approvalPermissions.filter((p) => p !== perm),
      },
    });
  };

  const activePolicy =
    pack.assetPolicies.find((p) => p.id === pack.capability.assetPolicyId) ??
    pack.assetPolicies[0];

  return (
    <section className="step-panel" aria-label="Step 1: Connectors and Policies">
      <div className="panel-header">
        <div>
          <h2>Step 1 · Connectors, Env Physical Lock &amp; Policies</h2>
          <p className="muted">
            Reference shared System Connectors (10 legacy Java systems modeled once), enforce{' '}
            <code>dev/staging/prod</code> physical env isolation, bind federated{' '}
            <code>getUserPermissions</code> keys, and configure R1/R2 <code>asset_policy</code>.
          </p>
        </div>
      </div>

      {/* Pack Manifest Metadata */}
      <div className="card">
        <h3>Business Pack Manifest &amp; Namespace Isolation</h3>
        <div className="form-grid-3">
          <label>
            <span>Pack ID</span>
            <input
              type="text"
              value={pack.manifest.packId}
              onChange={(e) =>
                onChange({
                  ...pack,
                  manifest: { ...pack.manifest, packId: e.target.value },
                })
              }
            />
          </label>
          <label>
            <span>Namespace</span>
            <input
              type="text"
              value={pack.manifest.namespace}
              onChange={(e) =>
                onChange({
                  ...pack,
                  manifest: { ...pack.manifest, namespace: e.target.value },
                })
              }
            />
          </label>
          <label>
            <span>Version (In-Flight Pinning)</span>
            <input
              type="text"
              value={pack.manifest.version}
              onChange={(e) =>
                onChange({
                  ...pack,
                  manifest: { ...pack.manifest, version: e.target.value },
                })
              }
            />
          </label>
        </div>
      </div>

      {/* System Connectors + Physical Env Lock */}
      <div className="card">
        <div className="card-header-row">
          <h3>Reusable System Connectors &amp; Physical Env Lock</h3>
          <span className="pill pill-info">Zero Production Secrets Stored Locally</span>
        </div>
        <div className="connector-grid">
          {pack.connectors.map((conn) => {
            const selected = pack.selectedConnectorIds.includes(conn.id);
            return (
              <div
                key={conn.id}
                className={`connector-card ${selected ? 'selected' : ''}`}
                data-testid={`connector-card-${conn.id}`}
              >
                <div className="connector-card-top">
                  <label className="checkbox-row">
                    <input
                      type="checkbox"
                      checked={selected}
                      onChange={() => toggleConnector(conn.id)}
                    />
                    <strong>{conn.id}</strong>
                  </label>
                  <span
                    className={`env-lock-badge env-${conn.env}`}
                    data-testid={`env-badge-${conn.id}`}
                  >
                    {ENV_BADGE_LABELS[conn.env]}
                  </span>
                </div>
                <p className="small muted">{conn.name}</p>
                <div className="form-grid-2">
                  <label>
                    <span>Target Env Lock</span>
                    <select
                      aria-label={`Target env for ${conn.id}`}
                      value={conn.env}
                      onChange={(e) =>
                        updateConnector(conn.id, { env: e.target.value as EnvTarget })
                      }
                    >
                      <option value="dev">dev</option>
                      <option value="staging">staging</option>
                      <option value="prod">prod (local write locked)</option>
                    </select>
                  </label>
                  <label>
                    <span>Downstream Auth Mode</span>
                    <select
                      aria-label={`Auth mode for ${conn.id}`}
                      value={conn.authMode}
                      onChange={(e) =>
                        updateConnector(conn.id, {
                          authMode: e.target.value as SystemConnector['authMode'],
                        })
                      }
                    >
                      <option value="oauth_obo">oauth_obo</option>
                      <option value="hub_signed_header">hub_signed_header (X-Hub-Sig)</option>
                      <option value="service_account">service_account</option>
                    </select>
                  </label>
                </div>
                <div className="permission-provider-box">
                  <div className="small">
                    <strong>getUserPermissions:</strong>{' '}
                    <code>{conn.permissionProvider.endpoint}</code>
                  </div>
                  <div className="small muted">
                    CEL extractor: <code>{conn.permissionProvider.celExtractor}</code> ·{' '}
                    {conn.permissionProvider.supportsDataScopes
                      ? `data_scopes: ${conn.permissionProvider.dataScopesExtractor}`
                      : 'data_scopes: optional (delegated to Java API)'}
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      </div>

      {/* Federated Permission-Key Binding */}
      <div className="card">
        <div className="card-header-row">
          <h3>Federated Permission-Key Binding (Zero Business RBAC Roles)</h3>
          <span className="pill pill-warn">Fail-Closed · High-Risk Write Live Re-Check</span>
        </div>
        <div className="form-grid-2">
          <div>
            <div className="inline-header">
              <strong>required_permissions</strong>
              <select
                aria-label="Required permission match mode"
                value={pack.capability.requiredPermissionMode}
                onChange={(e) =>
                  onChange({
                    ...pack,
                    capability: {
                      ...pack.capability,
                      requiredPermissionMode: e.target.value as PermissionMatchMode,
                    },
                  })
                }
              >
                <option value="ALL">Match ALL</option>
                <option value="ANY">Match ANY</option>
              </select>
            </div>
            <div className="tag-list" data-testid="required-permissions-list">
              {pack.capability.requiredPermissions.map((perm) => (
                <span key={perm} className="tag">
                  <code>{perm}</code>
                  <button
                    type="button"
                    className="tag-remove"
                    aria-label={`Remove required permission ${perm}`}
                    onClick={() => removeRequiredPerm(perm)}
                  >
                    ×
                  </button>
                </span>
              ))}
            </div>
            <div className="input-row">
              <input
                type="text"
                aria-label="Add required permission key"
                placeholder="connector_id::domain:action"
                value={newReqPerm}
                onChange={(e) => setNewReqPerm(e.target.value)}
              />
              <button type="button" onClick={addRequiredPerm}>
                Add Key
              </button>
            </div>
          </div>

          <div>
            <div className="inline-header">
              <strong>approval_permissions</strong>
              <span className="small muted">Human confirmation session only</span>
            </div>
            <div className="tag-list" data-testid="approval-permissions-list">
              {pack.capability.approvalPermissions.map((perm) => (
                <span key={perm} className="tag tag-approval">
                  <code>{perm}</code>
                  <button
                    type="button"
                    className="tag-remove"
                    aria-label={`Remove approval permission ${perm}`}
                    onClick={() => removeApprovalPerm(perm)}
                  >
                    ×
                  </button>
                </span>
              ))}
            </div>
            <div className="input-row">
              <input
                type="text"
                aria-label="Add approval permission key"
                placeholder="wms-api::wms:replenish:approve"
                value={newApprovalPerm}
                onChange={(e) => setNewApprovalPerm(e.target.value)}
              />
              <button type="button" onClick={addApprovalPerm}>
                Add Approver Key
              </button>
            </div>
          </div>
        </div>
      </div>

      {/* R1 / R2 Asset Policy Editor */}
      {activePolicy && (
        <div className="card" data-testid="asset-policy-editor">
          <div className="card-header-row">
            <h3>R1 / R2 Asset Policy Editor (Base64 Forbidden in State Bus)</h3>
            <select
              aria-label="Select active asset policy"
              value={pack.capability.assetPolicyId}
              onChange={(e) =>
                onChange({
                  ...pack,
                  capability: { ...pack.capability, assetPolicyId: e.target.value },
                })
              }
            >
              {pack.assetPolicies.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.id} ({p.mode})
                </option>
              ))}
            </select>
          </div>
          <div className="form-grid-3">
            <label>
              <span>Asset Channel Mode</span>
              <select
                aria-label="Asset policy mode"
                value={activePolicy.mode}
                onChange={(e) =>
                  updateAssetPolicy(activePolicy.id, {
                    mode: e.target.value as AssetPolicyMode,
                  })
                }
              >
                <option value="r1_direct_oss">R1 · Direct-to-OSS Presigned PUT (&lt;=5m)</option>
                <option value="r2_hub_staging">R2 · Hub Ephemeral Staging Bucket (60s preview)</option>
              </select>
            </label>
            <label>
              <span>Staging Prefix</span>
              <input
                type="text"
                aria-label="Asset staging prefix"
                value={activePolicy.stagingPrefix}
                onChange={(e) =>
                  updateAssetPolicy(activePolicy.id, { stagingPrefix: e.target.value })
                }
              />
            </label>
            <label>
              <span>Max Size (MB)</span>
              <input
                type="number"
                min={1}
                max={200}
                aria-label="Asset max size MB"
                value={Math.round(activePolicy.maxSizeBytes / (1024 * 1024))}
                onChange={(e) =>
                  updateAssetPolicy(activePolicy.id, {
                    maxSizeBytes: Math.max(1, Number(e.target.value)) * 1024 * 1024,
                  })
                }
              />
            </label>
          </div>
          <div className="form-grid-3">
            <label>
              <span>Allowed MIME Types (comma-separated)</span>
              <input
                type="text"
                aria-label="Allowed MIME types"
                value={activePolicy.allowedMimes.join(', ')}
                onChange={(e) =>
                  updateAssetPolicy(activePolicy.id, {
                    allowedMimes: e.target.value
                      .split(',')
                      .map((s) => s.trim())
                      .filter(Boolean),
                  })
                }
              />
            </label>
            <label>
              <span>TTL (seconds)</span>
              <input
                type="number"
                min={60}
                aria-label="Asset TTL seconds"
                value={activePolicy.ttlSeconds}
                onChange={(e) =>
                  updateAssetPolicy(activePolicy.id, {
                    ttlSeconds: Math.max(60, Number(e.target.value)),
                  })
                }
              />
            </label>
            {activePolicy.mode === 'r1_direct_oss' ? (
              <label className="checkbox-row align-bottom">
                <input
                  type="checkbox"
                  checked={activePolicy.directFinalBucket}
                  onChange={(e) =>
                    updateAssetPolicy(activePolicy.id, {
                      directFinalBucket: e.target.checked,
                    })
                  }
                />
                <span>direct_final_bucket (expose orphan risk)</span>
              </label>
            ) : (
              <div className="small muted align-bottom">
                R2 enforces ownerId+namespace ACL &amp; <code>io.Pipe</code> multipart streaming.
              </div>
            )}
          </div>
        </div>
      )}
    </section>
  );
};
