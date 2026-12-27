import React, { useEffect, useMemo, useState } from 'react';
import {
  FdeSidecarUnavailableError,
  fdeCliV2Bridge,
  isProdBlocklistedUrl,
  type FdeCliV2Bridge,
} from '../../ipc/fdeCliBridge';
import type {
  BusinessPack,
  LocalOverrides,
  StepOverride,
  StepSpec,
} from '../../types/packContract';

export const DEFAULT_PROD_DOMAIN_BLOCKLIST = [
  '*.prod.internal',
  'prod.api.internal',
  'api.prod.example.com',
];

export interface LocalOverrideModalProps {
  pack: BusinessPack;
  capabilityId?: string | null;
  packDir?: string;
  overrides: LocalOverrides;
  onChangeOverrides: (next: LocalOverrides) => void;
  onClose: () => void;
  bridge?: Pick<FdeCliV2Bridge, 'readLocalOverrides' | 'writeLocalOverrides'>;
}

function collectStepIds(steps: StepSpec[] | undefined, acc: string[] = []): string[] {
  if (!steps) return acc;
  for (const step of steps) {
    if (step.id && !acc.includes(step.id)) {
      acc.push(step.id);
    }
    if (step.steps) collectStepIds(step.steps, acc);
    if (step.cases) {
      for (const c of step.cases) {
        collectStepIds(c.steps, acc);
      }
    }
    if (step.default) collectStepIds(step.default, acc);
  }
  return acc;
}

function collectSuggestedPermissions(pack: BusinessPack, capabilityId?: string | null): string[] {
  const perms = new Set<string>();
  const addReq = (connectorId?: string, keys?: string[]) => {
    if (!keys) return;
    for (const key of keys) {
      if (key.includes('::')) {
        perms.add(key);
      } else if (connectorId) {
        perms.add(`${connectorId}::${key}`);
      } else {
        perms.add(key);
      }
    }
  };

  const cap = capabilityId ? pack.capabilities[capabilityId] : undefined;
  if (cap) {
    addReq(cap.required_permissions?.connector_id, cap.required_permissions?.keys);
    addReq(cap.approval_permissions?.connector_id, cap.approval_permissions?.keys);
  }
  for (const c of Object.values(pack.capabilities ?? {})) {
    addReq(c.required_permissions?.connector_id, c.required_permissions?.keys);
    addReq(c.approval_permissions?.connector_id, c.approval_permissions?.keys);
  }
  for (const exp of Object.values(pack.exports ?? {})) {
    addReq(exp.required_permissions?.connector_id, exp.required_permissions?.keys);
  }
  // Include common cross-pack WMS permissions when pack_refs includes wms
  if ((pack.pack_refs ?? []).some((r) => r.pack_id.includes('wms') || r.alias === 'wms')) {
    perms.add('wms-api::stock:read');
    perms.add('wms-api::stock:write');
  }
  return Array.from(perms).sort();
}

export const LocalOverrideModal: React.FC<LocalOverrideModalProps> = ({
  pack,
  capabilityId,
  packDir = './pack',
  overrides,
  onChangeOverrides,
  onClose,
  bridge = fdeCliV2Bridge,
}) => {
  const [draft, setDraft] = useState<LocalOverrides>(() => ({
    connector_urls: { ...(overrides.connector_urls ?? {}) },
    connector_headers: structuredClone(overrides.connector_headers ?? {}),
    prod_domain_blocklist:
      overrides.prod_domain_blocklist && overrides.prod_domain_blocklist.length > 0
        ? [...overrides.prod_domain_blocklist]
        : [...DEFAULT_PROD_DOMAIN_BLOCKLIST],
    pack_mounts: { ...(overrides.pack_mounts ?? {}) },
    step_overrides: structuredClone(overrides.step_overrides ?? {}),
    simulated_permissions: [...(overrides.simulated_permissions ?? [])],
    simulated_data_scopes: structuredClone(overrides.simulated_data_scopes ?? {}),
    simulate_approver_confirm: Boolean(overrides.simulate_approver_confirm),
  }));

  const [blocklistText, setBlocklistText] = useState<string>(() =>
    (overrides.prod_domain_blocklist && overrides.prod_domain_blocklist.length > 0
      ? overrides.prod_domain_blocklist
      : DEFAULT_PROD_DOMAIN_BLOCKLIST
    ).join(', '),
  );
  const [dataScopesJson, setDataScopesJson] = useState<string>(() =>
    JSON.stringify(overrides.simulated_data_scopes ?? { store_ids: ['STORE-042'] }, null, 2),
  );
  const [dataScopesError, setDataScopesError] = useState<string | null>(null);
  const [customPermInput, setCustomPermInput] = useState('');
  const [headerKeyInputs, setHeaderKeyInputs] = useState<Record<string, string>>({});
  const [headerValInputs, setHeaderValInputs] = useState<Record<string, string>>({});
  const [stepJsonDrafts, setStepJsonDrafts] = useState<Record<string, string>>(() => {
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(overrides.step_overrides ?? {})) {
      if (v.response_json !== undefined) {
        out[k] = JSON.stringify(v.response_json, null, 2);
      }
    }
    return out;
  });
  const [stepJsonErrors, setStepJsonErrors] = useState<Record<string, string>>({});
  const [statusMessage, setStatusMessage] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const activeCap = capabilityId ? pack.capabilities[capabilityId] : undefined;
  const connectorIds = useMemo(() => Object.keys(pack.connectors ?? {}), [pack.connectors]);
  const packRefs = useMemo(() => pack.pack_refs ?? [], [pack.pack_refs]);
  const suggestedPerms = useMemo(
    () => collectSuggestedPermissions(pack, capabilityId),
    [pack, capabilityId],
  );
  const stepIds = useMemo(() => {
    const ids = collectStepIds(activeCap?.query_pipeline?.steps, []);
    if (activeCap?.save_endpoint && !ids.includes('save_endpoint')) {
      ids.push('save_endpoint');
    }
    return ids;
  }, [activeCap]);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const disk = await bridge.readLocalOverrides(packDir);
        if (cancelled || !disk || Object.keys(disk).length === 0) return;
        setDraft((prev) => ({
          ...prev,
          ...disk,
          connector_urls: { ...(prev.connector_urls ?? {}), ...(disk.connector_urls ?? {}) },
          connector_headers: {
            ...(prev.connector_headers ?? {}),
            ...(disk.connector_headers ?? {}),
          },
          prod_domain_blocklist:
            disk.prod_domain_blocklist && disk.prod_domain_blocklist.length > 0
              ? disk.prod_domain_blocklist
              : prev.prod_domain_blocklist,
          pack_mounts: { ...(prev.pack_mounts ?? {}), ...(disk.pack_mounts ?? {}) },
          step_overrides: { ...(prev.step_overrides ?? {}), ...(disk.step_overrides ?? {}) },
          simulated_permissions: disk.simulated_permissions ?? prev.simulated_permissions,
          simulated_data_scopes: disk.simulated_data_scopes ?? prev.simulated_data_scopes,
          simulate_approver_confirm:
            disk.simulate_approver_confirm ?? prev.simulate_approver_confirm,
        }));
        if (disk.prod_domain_blocklist && disk.prod_domain_blocklist.length > 0) {
          setBlocklistText(disk.prod_domain_blocklist.join(', '));
        }
        if (disk.simulated_data_scopes) {
          setDataScopesJson(JSON.stringify(disk.simulated_data_scopes, null, 2));
        }
      } catch (err) {
        if (!cancelled && !(err instanceof FdeSidecarUnavailableError)) {
          setStatusMessage(
            `Could not read .fde-local.json: ${err instanceof Error ? err.message : String(err)}`,
          );
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [bridge, packDir]);

  const parsedBlocklist = useMemo(
    () =>
      blocklistText
        .split(/[,\n]/)
        .map((s) => s.trim())
        .filter(Boolean),
    [blocklistText],
  );

  const setConnectorUrl = (connId: string, url: string) => {
    setDraft((prev) => {
      const nextUrls = { ...(prev.connector_urls ?? {}) };
      if (!url.trim()) {
        delete nextUrls[connId];
      } else {
        nextUrls[connId] = url;
      }
      return { ...prev, connector_urls: nextUrls };
    });
  };

  const addConnectorHeader = (connId: string) => {
    const key = (headerKeyInputs[connId] ?? '').trim();
    const val = (headerValInputs[connId] ?? '').trim();
    if (!key) return;
    setDraft((prev) => ({
      ...prev,
      connector_headers: {
        ...(prev.connector_headers ?? {}),
        [connId]: {
          ...(prev.connector_headers?.[connId] ?? {}),
          [key]: val,
        },
      },
    }));
    setHeaderKeyInputs((prev) => ({ ...prev, [connId]: '' }));
    setHeaderValInputs((prev) => ({ ...prev, [connId]: '' }));
  };

  const removeConnectorHeader = (connId: string, headerKey: string) => {
    setDraft((prev) => {
      const current = { ...(prev.connector_headers?.[connId] ?? {}) };
      delete current[headerKey];
      const nextHeaders = { ...(prev.connector_headers ?? {}) };
      if (Object.keys(current).length === 0) {
        delete nextHeaders[connId];
      } else {
        nextHeaders[connId] = current;
      }
      return { ...prev, connector_headers: nextHeaders };
    });
  };

  const setPackMount = (packId: string, mountPath: string) => {
    setDraft((prev) => {
      const nextMounts = { ...(prev.pack_mounts ?? {}) };
      if (!mountPath.trim()) {
        delete nextMounts[packId];
      } else {
        nextMounts[packId] = mountPath;
      }
      return { ...prev, pack_mounts: nextMounts };
    });
  };

  const updateStepOverride = (stepId: string, patch: Partial<StepOverride>) => {
    setDraft((prev) => {
      const existing = prev.step_overrides?.[stepId] ?? {};
      const merged: StepOverride = { ...existing, ...patch };
      const nextSteps = { ...(prev.step_overrides ?? {}), [stepId]: merged };
      return { ...prev, step_overrides: nextSteps };
    });
  };

  const clearStepOverride = (stepId: string) => {
    setDraft((prev) => {
      const nextSteps = { ...(prev.step_overrides ?? {}) };
      delete nextSteps[stepId];
      return { ...prev, step_overrides: nextSteps };
    });
    setStepJsonDrafts((prev) => {
      const next = { ...prev };
      delete next[stepId];
      return next;
    });
    setStepJsonErrors((prev) => {
      const next = { ...prev };
      delete next[stepId];
      return next;
    });
  };

  const togglePermission = (perm: string) => {
    setDraft((prev) => {
      const current = new Set(prev.simulated_permissions ?? []);
      if (current.has(perm)) {
        current.delete(perm);
      } else {
        current.add(perm);
      }
      return { ...prev, simulated_permissions: Array.from(current) };
    });
  };

  const addCustomPermission = () => {
    const perm = customPermInput.trim();
    if (!perm) return;
    setDraft((prev) => {
      const current = new Set(prev.simulated_permissions ?? []);
      current.add(perm);
      return { ...prev, simulated_permissions: Array.from(current) };
    });
    setCustomPermInput('');
  };

  const handleSave = async () => {
    let parsedScopes: Record<string, unknown> = {};
    if (dataScopesJson.trim()) {
      try {
        const raw = JSON.parse(dataScopesJson);
        if (raw && typeof raw === 'object' && !Array.isArray(raw)) {
          parsedScopes = raw as Record<string, unknown>;
          setDataScopesError(null);
        } else {
          setDataScopesError('data_scopes must be a JSON object');
          return;
        }
      } catch (err) {
        setDataScopesError(`Invalid JSON: ${err instanceof Error ? err.message : String(err)}`);
        return;
      }
    }

    const nextStepOverrides: Record<string, StepOverride> = {
      ...(draft.step_overrides ?? {}),
    };
    const nextStepErrors: Record<string, string> = {};
    for (const [stepId, rawJson] of Object.entries(stepJsonDrafts)) {
      const trimmed = rawJson.trim();
      if (!trimmed) {
        if (nextStepOverrides[stepId]) {
          delete nextStepOverrides[stepId].response_json;
        }
        continue;
      }
      try {
        nextStepOverrides[stepId] = {
          ...(nextStepOverrides[stepId] ?? {}),
          response_json: JSON.parse(trimmed),
        };
      } catch (err) {
        nextStepErrors[stepId] = `Invalid JSON: ${err instanceof Error ? err.message : String(err)}`;
      }
    }
    if (Object.keys(nextStepErrors).length > 0) {
      setStepJsonErrors(nextStepErrors);
      return;
    }
    setStepJsonErrors({});

    const finalOverrides: LocalOverrides = {
      connector_urls: draft.connector_urls,
      connector_headers: draft.connector_headers,
      prod_domain_blocklist: parsedBlocklist,
      pack_mounts: draft.pack_mounts,
      step_overrides: nextStepOverrides,
      simulated_permissions: draft.simulated_permissions,
      simulated_data_scopes: parsedScopes,
      simulate_approver_confirm: Boolean(draft.simulate_approver_confirm),
    };

    setSaving(true);
    try {
      const writtenPath = await bridge.writeLocalOverrides(packDir, finalOverrides);
      onChangeOverrides(finalOverrides);
      setStatusMessage(
        `Saved ${writtenPath} (auto-added to .gitignore; excluded from BusinessPack YAML and .fdepack.tar.gz).`,
      );
    } catch (err) {
      // Keep local overrides active in memory even when running outside Tauri desktop shell
      onChangeOverrides(finalOverrides);
      if (err instanceof FdeSidecarUnavailableError) {
        setStatusMessage(
          'Applied overrides in memory (.fde-local.json disk sync requires Tauri desktop shell; never written to BusinessPack YAML).',
        );
      } else {
        setStatusMessage(
          `Applied in memory; disk write warning: ${err instanceof Error ? err.message : String(err)}`,
        );
      }
    } finally {
      setSaving(false);
    }
  };

  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="Local Debug Overrides (.fde-local.json)"
      data-testid="local-override-modal"
    >
      <div className="modal-panel">
        <div className="card-header-row">
          <div>
            <h2 style={{ margin: 0, fontSize: 17 }}>
              Local Debug Overrides (<code className="mono">.fde-local.json</code>)
            </h2>
            <div className="small muted">
              Auto-maintained in <code className="mono">.gitignore</code> · Never written to
              BusinessPack YAML · Physically excluded from Git &amp; <code className="mono">.fdepack.tar.gz</code>
            </div>
          </div>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="close-local-overrides-btn"
            onClick={onClose}
          >
            Close
          </button>
        </div>

        {/* 1. Connector Base URL & Prod Domain Blocklist */}
        <section className="sub-card">
          <div className="inline-header">
            <strong>1. Connector Base URL Overrides &amp; Prod Domain Blocklist</strong>
            <span className="pill pill-warn">Prod Write Lock Enforced</span>
          </div>
          <label style={{ marginBottom: 10 }}>
            <span>Prod Domain Blocklist (comma-separated)</span>
            <input
              type="text"
              aria-label="Prod domain blocklist"
              data-testid="override-prod-blocklist-input"
              value={blocklistText}
              onChange={(e) => setBlocklistText(e.target.value)}
            />
          </label>

          {connectorIds.map((connId) => {
            const conn = pack.connectors?.[connId];
            const overrideUrl = draft.connector_urls?.[connId] ?? '';
            const blockedByDomain = Boolean(
              overrideUrl && isProdBlocklistedUrl(overrideUrl, parsedBlocklist),
            );
            const isProdConnector = conn?.env === 'prod';
            return (
              <div
                key={connId}
                className="bound-box"
                style={{ marginBottom: 8 }}
                data-testid={`override-connector-${connId}`}
              >
                <div className="inline-header" style={{ marginBottom: 6 }}>
                  <div>
                    <code className="mono">{connId}</code>{' '}
                    <span className={`env-lock-badge env-${conn?.env ?? 'dev'}`}>
                      {(conn?.env ?? 'dev').toUpperCase()}
                    </span>
                  </div>
                  <span className="small muted">Default: {conn?.base_url}</span>
                </div>
                <label>
                  <span>Local / Intranet Base URL Override</span>
                  <input
                    type="text"
                    aria-label={`Base URL override for ${connId}`}
                    data-testid={`override-url-${connId}`}
                    placeholder="http://localhost:8080"
                    value={overrideUrl}
                    onChange={(e) => setConnectorUrl(connId, e.target.value)}
                  />
                </label>
                {(blockedByDomain || isProdConnector) && (
                  <div
                    className="notice-danger top-gap"
                    role="alert"
                    data-testid={`override-prod-warning-${connId}`}
                  >
                    <strong>PROD WRITE LOCK ACTIVE:</strong>{' '}
                    {blockedByDomain
                      ? `Override URL "${overrideUrl}" matches prod_domain_blocklist — local mutations are physically blocked (ErrProdWriteForbiddenInLocalMode).`
                      : `Connector "${connId}" is declared env="prod" — local mutations are physically blocked.`}
                  </div>
                )}

                {/* 2. Dev Test Headers / Token */}
                <div className="top-gap">
                  <div className="small muted" style={{ marginBottom: 4 }}>
                    Dev Test Headers / Token (Outbound MCP <code className="mono">Authorization</code>{' '}
                    is still stripped)
                  </div>
                  <div className="tag-list">
                    {Object.entries(draft.connector_headers?.[connId] ?? {}).map(([k, v]) => (
                      <span key={k} className="tag mono">
                        {k}: {k.toLowerCase().includes('token') || k.toLowerCase().includes('auth') ? '•••' : v}
                        <button
                          type="button"
                          className="tag-remove"
                          aria-label={`Remove header ${k}`}
                          onClick={() => removeConnectorHeader(connId, k)}
                        >
                          ×
                        </button>
                      </span>
                    ))}
                  </div>
                  <div className="input-row">
                    <input
                      type="text"
                      placeholder="Header name (e.g. X-Act-As-User / X-Dev-Token)"
                      aria-label={`Header key for ${connId}`}
                      value={headerKeyInputs[connId] ?? ''}
                      onChange={(e) =>
                        setHeaderKeyInputs((prev) => ({ ...prev, [connId]: e.target.value }))
                      }
                    />
                    <input
                      type="text"
                      placeholder="Value"
                      aria-label={`Header value for ${connId}`}
                      value={headerValInputs[connId] ?? ''}
                      onChange={(e) =>
                        setHeaderValInputs((prev) => ({ ...prev, [connId]: e.target.value }))
                      }
                    />
                    <button
                      type="button"
                      className="btn-secondary btn-sm"
                      onClick={() => addConnectorHeader(connId)}
                    >
                      + Header
                    </button>
                  </div>
                </div>
              </div>
            );
          })}
        </section>

        {/* 3. Cross-Pack Local Mounts */}
        <section className="sub-card">
          <div className="inline-header">
            <strong>2. Cross-Pack Dependency Mounts (Sibling Dir vs Lockfile Sample)</strong>
            <span className="pill pill-info">{packRefs.length} pack_ref(s)</span>
          </div>
          {packRefs.length === 0 ? (
            <div className="small muted">This pack declares no cross-pack references.</div>
          ) : (
            packRefs.map((ref) => {
              const mountPath = draft.pack_mounts?.[ref.pack_id] ?? '';
              return (
                <div key={ref.pack_id} className="bound-box" style={{ marginBottom: 8 }}>
                  <div className="inline-header" style={{ marginBottom: 4 }}>
                    <span className="mono">
                      {ref.pack_id} ({ref.semver_range ?? ref.version ?? '*'})
                    </span>
                    <span className={`pill ${mountPath ? 'pill-ok' : 'pill-info'}`}>
                      {mountPath ? 'Local Sibling Mount' : 'pack-deps.lock.yaml Sample'}
                    </span>
                  </div>
                  <div className="input-row">
                    <input
                      type="text"
                      aria-label={`Local mount path for ${ref.pack_id}`}
                      data-testid={`override-mount-${ref.pack_id}`}
                      placeholder={`../${ref.pack_id} (leave blank to use lockfile sample)`}
                      value={mountPath}
                      onChange={(e) => setPackMount(ref.pack_id, e.target.value)}
                    />
                    <button
                      type="button"
                      className="btn-secondary btn-sm"
                      onClick={() => setPackMount(ref.pack_id, `../${ref.pack_id}`)}
                    >
                      Mount ../{ref.pack_id}
                    </button>
                    <button
                      type="button"
                      className="btn-secondary btn-sm"
                      onClick={() => setPackMount(ref.pack_id, '')}
                    >
                      Use Lock Sample
                    </button>
                  </div>
                </div>
              );
            })
          )}
        </section>

        {/* 4. Per-Step Response / Status / Delay / Timeout Overrides */}
        <section className="sub-card">
          <div className="inline-header">
            <strong>3. Per-Step Response, HTTP Status, Latency &amp; Timeout Injection</strong>
            <span className="small muted">Capability: {capabilityId ?? 'none'}</span>
          </div>
          {stepIds.length === 0 ? (
            <div className="small muted">No pipeline steps in current capability.</div>
          ) : (
            stepIds.map((stepId) => {
              const ov = draft.step_overrides?.[stepId] ?? {};
              return (
                <div
                  key={stepId}
                  className="bound-box"
                  style={{ marginBottom: 8 }}
                  data-testid={`override-step-${stepId}`}
                >
                  <div className="inline-header" style={{ marginBottom: 6 }}>
                    <strong className="mono">
                      {stepId}
                      {stepId === 'save_endpoint' ? ' (Single-Write Mutation)' : ''}
                    </strong>
                    <button
                      type="button"
                      className="btn-secondary btn-sm"
                      onClick={() => clearStepOverride(stepId)}
                    >
                      Reset
                    </button>
                  </div>
                  <div className="form-grid-3">
                    <label>
                      <span>Status Code</span>
                      <input
                        type="number"
                        aria-label={`Status code for ${stepId}`}
                        placeholder="200 / 503"
                        value={ov.status_code ?? ''}
                        onChange={(e) =>
                          updateStepOverride(stepId, {
                            status_code: e.target.value ? Number(e.target.value) : undefined,
                          })
                        }
                      />
                    </label>
                    <label>
                      <span>Delay (ms)</span>
                      <input
                        type="number"
                        aria-label={`Delay ms for ${stepId}`}
                        placeholder="0 / 3000"
                        value={ov.delay_ms ?? ''}
                        onChange={(e) =>
                          updateStepOverride(stepId, {
                            delay_ms: e.target.value ? Number(e.target.value) : undefined,
                          })
                        }
                      />
                    </label>
                    <label className="checkbox-row align-bottom">
                      <input
                        type="checkbox"
                        aria-label={`Simulate timeout for ${stepId}`}
                        data-testid={`override-timeout-${stepId}`}
                        checked={Boolean(ov.simulate_timeout)}
                        onChange={(e) =>
                          updateStepOverride(stepId, { simulate_timeout: e.target.checked })
                        }
                      />
                      <span>Simulate Timeout</span>
                    </label>
                  </div>
                  <label className="top-gap">
                    <span>Override Response JSON (optional)</span>
                    <textarea
                      rows={2}
                      className="mono"
                      aria-label={`Response JSON for ${stepId}`}
                      placeholder='{"balance": 800}'
                      value={stepJsonDrafts[stepId] ?? ''}
                      onChange={(e) =>
                        setStepJsonDrafts((prev) => ({ ...prev, [stepId]: e.target.value }))
                      }
                    />
                  </label>
                  {stepJsonErrors[stepId] && (
                    <div className="inline-error">{stepJsonErrors[stepId]}</div>
                  )}
                </div>
              );
            })
          )}
        </section>

        {/* 5. Simulated Permissions, Data Scopes & Approver Confirm */}
        <section className="sub-card">
          <div className="inline-header">
            <strong>4. Simulated Employee Permissions, Data Scopes &amp; Approval Perspective</strong>
          </div>
          <div className="tag-list">
            {suggestedPerms.map((perm) => {
              const checked = (draft.simulated_permissions ?? []).includes(perm);
              return (
                <label key={perm} className="tag checkbox-row" style={{ cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={checked}
                    onChange={() => togglePermission(perm)}
                  />
                  <span className="mono">{perm}</span>
                </label>
              );
            })}
          </div>
          <div className="input-row" style={{ marginBottom: 10 }}>
            <input
              type="text"
              aria-label="Add simulated permission key"
              placeholder="connector_id::perm_key"
              value={customPermInput}
              onChange={(e) => setCustomPermInput(e.target.value)}
            />
            <button
              type="button"
              className="btn-secondary btn-sm"
              onClick={addCustomPermission}
            >
              + Add Perm Key
            </button>
          </div>
          <label>
            <span>Simulated data_scopes (JSON)</span>
            <textarea
              rows={2}
              className="mono"
              aria-label="Simulated data scopes JSON"
              value={dataScopesJson}
              onChange={(e) => setDataScopesJson(e.target.value)}
            />
          </label>
          {dataScopesError && <div className="inline-error">{dataScopesError}</div>}

          <label className="checkbox-row top-gap">
            <input
              type="checkbox"
              aria-label="Simulate approver confirmation"
              data-testid="override-simulate-approver-checkbox"
              checked={Boolean(draft.simulate_approver_confirm)}
              onChange={(e) =>
                setDraft((prev) => ({
                  ...prev,
                  simulate_approver_confirm: e.target.checked,
                }))
              }
            />
            <span>
              <strong>simulate_approver_confirm</strong> — Simulate approver signing off frozen
              snapshot to trigger post-approval write
            </span>
          </label>
        </section>

        {statusMessage && (
          <div className="notice-ok" role="status" data-testid="local-override-status">
            {statusMessage}
          </div>
        )}

        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <span className="small muted">Target file: {packDir}/.fde-local.json</span>
          <div className="button-strip">
            <button type="button" className="btn-secondary" onClick={onClose}>
              Cancel
            </button>
            <button
              type="button"
              className="btn-primary"
              data-testid="save-local-overrides-btn"
              disabled={saving}
              onClick={handleSave}
            >
              {saving ? 'Saving...' : 'Save .fde-local.json'}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
