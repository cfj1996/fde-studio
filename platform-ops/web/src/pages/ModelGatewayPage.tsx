import { useEffect, useState, type FormEvent } from 'react';
import {
  ArrowDown,
  ArrowUp,
  Cpu,
  KeyRound,
  Lock,
  Plus,
  RefreshCw,
  Route,
  Save,
  Shield,
} from 'lucide-react';
import type { PlatformApiClient } from '../api/platformClient';
import { ConfirmModal } from '../components/ConfirmModal';
import { useI18n } from '../i18n';
import type {
  LLMProvider,
  LLMVendor,
  ModelTier,
  ProviderHealth,
  RoutingPolicy,
  Tenant,
  VendorRole,
} from '../types/platform';
import { getRolePermissions } from '../utils/rbac';

interface ModelGatewayPageProps {
  client: PlatformApiClient;
  role: VendorRole;
  providers: LLMProvider[];
  healthList: ProviderHealth[];
  policies: RoutingPolicy[];
  tenants: Tenant[];
  onRefresh: () => Promise<void>;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

const TIER_BADGE: Record<ModelTier, string> = {
  strong: 'badge-indigo',
  fast: 'badge-green',
  private: 'badge-amber',
};

const VENDOR_KEYS: Record<LLMVendor, string> = {
  openai: 'OpenAI',
  gemini: 'Google Gemini',
  qwen: 'Qwen',
  deepseek: 'DeepSeek',
  vllm_private: 'Private vLLM',
};

export function ModelGatewayPage({
  client,
  role,
  providers,
  healthList,
  policies,
  tenants,
  onRefresh,
  onNotify,
}: ModelGatewayPageProps) {
  const { t } = useI18n();
  const perms = getRolePermissions(role);

  const tierMeta: Record<ModelTier, { label: string; desc: string; badge: string }> = {
    strong: {
      label: t('gateway.tier.strong.label'),
      desc: t('gateway.tier.strong.desc'),
      badge: TIER_BADGE.strong,
    },
    fast: {
      label: t('gateway.tier.fast.label'),
      desc: t('gateway.tier.fast.desc'),
      badge: TIER_BADGE.fast,
    },
    private: {
      label: t('gateway.tier.private.label'),
      desc: t('gateway.tier.private.desc'),
      badge: TIER_BADGE.private,
    },
  };

  const vendorLabel = (v: LLMVendor) =>
    v === 'qwen' ? t('gateway.vendor.qwen') : VENDOR_KEYS[v];

  const [tierFilter, setTierFilter] = useState<'all' | ModelTier>('all');
  const [showAddForm, setShowAddForm] = useState(false);

  // Add Provider form state (apiKey is strictly cleared immediately on submit)
  const [name, setName] = useState('');
  const [vendor, setVendor] = useState<LLMVendor>('openai');
  const [model, setModel] = useState('gpt-4.1-mini');
  const [baseUrl, setBaseUrl] = useState('https://api.openai.com/v1');
  const [tier, setTier] = useState<ModelTier>('strong');
  const [priority, setPriority] = useState(2);
  const [apiKey, setApiKey] = useState('');
  const [inputCost, setInputCost] = useState(0.001);
  const [outputCost, setOutputCost] = useState(0.004);
  const [tenantOwnerId, setTenantOwnerId] = useState('');
  const [creating, setCreating] = useState(false);

  // KMS rotation modal
  const [showRotateConfirm, setShowRotateConfirm] = useState(false);
  const [rotating, setRotating] = useState(false);

  // Editable routing policies draft
  const [policyDrafts, setPolicyDrafts] = useState<RoutingPolicy[]>(policies);
  const [savingTier, setSavingTier] = useState<ModelTier | null>(null);

  useEffect(() => {
    setPolicyDrafts(
      policies.map((p) => ({
        ...p,
        provider_order: [...p.provider_order],
      })),
    );
  }, [policies]);

  const currentKeyVersion = providers.reduce(
    (max, p) => Math.max(max, p.key_version),
    1,
  );
  const healthById = new Map(healthList.map((h) => [h.provider_id, h]));
  const providerById = new Map(providers.map((p) => [p.id, p]));

  const filteredProviders =
    tierFilter === 'all'
      ? providers
      : providers.filter((p) => p.tier === tierFilter);

  async function handleCreateProvider(e: FormEvent) {
    e.preventDefault();
    if (!perms.canManageProviders) {
      onNotify('error', t('gateway.msg.noProviderPerm', { role }));
      return;
    }
    if (!name.trim() || !apiKey.trim()) {
      onNotify('error', t('gateway.msg.providerRequired'));
      return;
    }

    setCreating(true);
    const rawKey = apiKey;
    // Immediately wipe raw key from React input state so it never lingers in DOM/state
    setApiKey('');

    try {
      const created = await client.createProvider({
        name: name.trim(),
        vendor,
        model: model.trim(),
        base_url: baseUrl.trim(),
        tier,
        priority: Number(priority),
        api_key: rawKey,
        input_cost_per_1k: Number(inputCost),
        output_cost_per_1k: Number(outputCost),
        tenant_owner_id: tenantOwnerId || undefined,
      });
      setShowAddForm(false);
      setName('');
      setTenantOwnerId('');
      await onRefresh();
      onNotify(
        'info',
        t('gateway.msg.providerCreated', {
          name: created.name,
          version: created.key_version,
          masked: created.masked_api_key,
        }),
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : t('gateway.msg.providerFailed'));
    } finally {
      setCreating(false);
    }
  }

  async function handleRotateKey() {
    setRotating(true);
    try {
      const res = await client.rotateKmsKey();
      setShowRotateConfirm(false);
      await onRefresh();
      onNotify(
        'info',
        t('gateway.msg.rotated', {
          prev: res.previous_version,
          curr: res.current_version,
          count: res.rewrapped_count,
        }),
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : t('gateway.msg.rotateFailed'));
    } finally {
      setRotating(false);
    }
  }

  function moveProvider(targetTier: ModelTier, index: number, delta: -1 | 1) {
    setPolicyDrafts((prev) =>
      prev.map((pol) => {
        if (pol.tier !== targetTier) return pol;
        const nextIdx = index + delta;
        if (nextIdx < 0 || nextIdx >= pol.provider_order.length) return pol;
        const order = [...pol.provider_order];
        const tmp = order[index];
        order[index] = order[nextIdx];
        order[nextIdx] = tmp;
        return { ...pol, provider_order: order };
      }),
    );
  }

  function updatePolicyField(
    targetTier: ModelTier,
    patch: Partial<Pick<RoutingPolicy, 'timeout_ms' | 'failover_on_429' | 'failover_on_5xx'>>,
  ) {
    setPolicyDrafts((prev) =>
      prev.map((pol) => (pol.tier === targetTier ? { ...pol, ...patch } : pol)),
    );
  }

  async function handleSavePolicy(policy: RoutingPolicy) {
    if (!perms.canEditRoutingPolicies) {
      onNotify('error', t('gateway.msg.noPolicyPerm', { role }));
      return;
    }
    setSavingTier(policy.tier);
    try {
      await client.updateRoutingPolicy(policy);
      await onRefresh();
      onNotify('info', t('gateway.msg.policySaved', { tier: policy.tier }));
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : t('gateway.msg.policyFailed'));
    } finally {
      setSavingTier(null);
    }
  }

  return (
    <section aria-label={t('gateway.sectionAria')}>
      <div className="page-header">
        <div>
          <h2 className="page-title">{t('gateway.title')}</h2>
          <p className="page-desc">
            {t('gateway.desc')}
          </p>
        </div>
        <button
          type="button"
          className="btn btn-primary"
          disabled={!perms.canManageProviders}
          onClick={() => setShowAddForm((v) => !v)}
          data-testid="toggle-add-provider-btn"
        >
          <Plus size={15} />
          <span>{showAddForm ? t('gateway.toggleFormOpen') : t('gateway.toggleFormClose')}</span>
        </button>
      </div>

      {!perms.canRotateKeys && (
        <div className="rbac-readonly-banner" role="alert" data-testid="gateway-rbac-guard">
          <Lock size={16} />
          <span>
            {t('gateway.rbacGuardPrefix')}<strong>{role}</strong>{t('gateway.rbacGuardSuffix')}
          </span>
        </div>
      )}

      <div className="kms-bar">
        <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
          <Shield size={22} color="#fbbf24" />
          <div>
            <div style={{ fontWeight: 700, fontSize: 14 }}>
              {t('gateway.kms.title')}
              <span className="badge badge-amber" data-testid="kms-key-version">
                v{currentKeyVersion}
              </span>
            </div>
            <div style={{ fontSize: 12, color: '#cbd5e1', marginTop: 2 }}>
              {t('gateway.kms.descPrefix')}<code>sk-...9a2f</code>{t('gateway.kms.descSuffix')}
            </div>
          </div>
        </div>
        <button
          type="button"
          className="btn btn-warning"
          disabled={!perms.canRotateKeys}
          onClick={() => setShowRotateConfirm(true)}
          data-testid="rotate-kms-btn"
        >
          <RefreshCw size={15} />
          <span>{t('gateway.kms.rotateBtn')}</span>
        </button>
      </div>

      {showAddForm && (
        <div className="card">
          <div className="card-header">
            <h3 className="card-title">
              <KeyRound size={16} />
              <span>{t('gateway.form.title')}</span>
            </h3>
          </div>
          <form className="card-body" onSubmit={handleCreateProvider}>
            <div className="form-grid">
              <div className="form-field">
                <label htmlFor="prov-name">{t('gateway.form.name')}</label>
                <input
                  id="prov-name"
                  type="text"
                  required
                  placeholder={t('gateway.form.namePlaceholder')}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-vendor">{t('gateway.form.vendor')}</label>
                <select
                  id="prov-vendor"
                  value={vendor}
                  onChange={(e) => setVendor(e.target.value as LLMVendor)}
                >
                  <option value="openai">OpenAI</option>
                  <option value="gemini">Google Gemini</option>
                  <option value="qwen">{t('gateway.vendor.qwen')}</option>
                  <option value="deepseek">DeepSeek</option>
                  <option value="vllm_private">Private vLLM</option>
                </select>
              </div>
              <div className="form-field">
                <label htmlFor="prov-tier">{t('gateway.form.tier')}</label>
                <select
                  id="prov-tier"
                  value={tier}
                  onChange={(e) => setTier(e.target.value as ModelTier)}
                >
                  <option value="strong">{t('gateway.form.tierStrong')}</option>
                  <option value="fast">{t('gateway.form.tierFast')}</option>
                  <option value="private">{t('gateway.form.tierPrivate')}</option>
                </select>
              </div>
              <div className="form-field">
                <label htmlFor="prov-model">{t('gateway.form.model')}</label>
                <input
                  id="prov-model"
                  type="text"
                  required
                  value={model}
                  onChange={(e) => setModel(e.target.value)}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-baseurl">{t('gateway.form.baseUrl')}</label>
                <input
                  id="prov-baseurl"
                  type="url"
                  required
                  value={baseUrl}
                  onChange={(e) => setBaseUrl(e.target.value)}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-apikey">{t('gateway.form.apiKey')}</label>
                <input
                  id="prov-apikey"
                  type="password"
                  required
                  autoComplete="new-password"
                  placeholder="sk-..."
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-input-cost">{t('gateway.form.inputCost')}</label>
                <input
                  id="prov-input-cost"
                  type="number"
                  step="0.0001"
                  min={0}
                  value={inputCost}
                  onChange={(e) => setInputCost(Number(e.target.value))}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-output-cost">{t('gateway.form.outputCost')}</label>
                <input
                  id="prov-output-cost"
                  type="number"
                  step="0.0001"
                  min={0}
                  value={outputCost}
                  onChange={(e) => setOutputCost(Number(e.target.value))}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-priority">{t('gateway.form.priority')}</label>
                <input
                  id="prov-priority"
                  type="number"
                  min={1}
                  value={priority}
                  onChange={(e) => setPriority(Number(e.target.value))}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-tenant-owner">{t('gateway.form.tenantOwner')}</label>
                <select
                  id="prov-tenant-owner"
                  value={tenantOwnerId}
                  onChange={(e) => setTenantOwnerId(e.target.value)}
                >
                  <option value="">{t('gateway.form.platformPool')}</option>
                  {tenants.map((ten) => (
                    <option key={ten.id} value={ten.id}>
                      {t('gateway.form.byoOption', { name: ten.name, id: ten.id })}
                    </option>
                  ))}
                </select>
              </div>
            </div>
            <div className="form-actions">
              <button
                type="button"
                className="btn btn-secondary"
                onClick={() => {
                  setApiKey('');
                  setShowAddForm(false);
                }}
              >
                {t('common.cancel')}
              </button>
              <button
                type="submit"
                className="btn btn-primary"
                disabled={creating || !perms.canManageProviders}
              >
                {creating ? t('gateway.form.submitting') : t('gateway.form.submit')}
              </button>
            </div>
          </form>
        </div>
      )}

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <Cpu size={16} />
            <span>{t('gateway.providers.title')}</span>
          </h3>
          <div className="filter-row" role="group" aria-label={t('gateway.providers.filterAria')}>
            {(['all', 'strong', 'fast', 'private'] as const).map((tierKey) => (
              <button
                key={tierKey}
                type="button"
                className={`chip-btn ${tierFilter === tierKey ? 'active' : ''}`}
                onClick={() => setTierFilter(tierKey)}
              >
                {tierKey === 'all' ? t('gateway.providers.filterAll') : tierMeta[tierKey].label}
              </button>
            ))}
          </div>
        </div>
        <div className="table-wrap">
          <table data-testid="providers-table">
            <thead>
              <tr>
                <th>{t('gateway.providers.colProvider')}</th>
                <th>{t('gateway.providers.colTier')}</th>
                <th>{t('gateway.providers.colMasked')}</th>
                <th>{t('gateway.providers.colKmsVersion')}</th>
                <th>{t('gateway.providers.colOwner')}</th>
                <th>{t('gateway.providers.colHealth')}</th>
                <th>{t('gateway.providers.colErrors')}</th>
              </tr>
            </thead>
            <tbody>
              {filteredProviders.map((prov) => {
                const h = healthById.get(prov.id);
                return (
                  <tr key={prov.id} data-testid={`provider-row-${prov.id}`}>
                    <td>
                      <div style={{ fontWeight: 600 }}>{prov.name}</div>
                      <div className="mono" style={{ color: '#64748b', fontSize: 11 }}>
                        {vendorLabel(prov.vendor)} · {prov.model}
                      </div>
                    </td>
                    <td>
                      <span className={`badge ${tierMeta[prov.tier].badge}`}>
                        {tierMeta[prov.tier].label}
                      </span>
                    </td>
                    <td>
                      <code className="mono" data-testid={`masked-key-${prov.id}`}>
                        {prov.masked_api_key}
                      </code>
                    </td>
                    <td className="mono" data-testid={`key-version-${prov.id}`}>
                      v{prov.key_version}
                    </td>
                    <td>
                      {prov.tenant_owner_id ? (
                        <span className="badge badge-amber">
                          BYO: {prov.tenant_owner_id}
                        </span>
                      ) : (
                        <span className="badge badge-slate">{t('gateway.providers.ownerPool')}</span>
                      )}
                    </td>
                    <td>
                      <span
                        className={`badge ${
                          h?.status === 'healthy'
                            ? 'badge-green'
                            : h?.status === 'degraded'
                              ? 'badge-amber'
                              : 'badge-red'
                        }`}
                      >
                        {h?.status ?? 'healthy'}
                      </span>{' '}
                      <span className="mono" style={{ color: '#475569', marginLeft: 4 }}>
                        {h ? `${h.latency_ms}ms` : '-'}
                      </span>
                    </td>
                    <td className="mono">
                      429: {h?.error_429_count ?? 0} · 5xx: {h?.error_5xx_count ?? 0} ·{' '}
                      <strong>failover: {h?.failover_count ?? 0}</strong>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </div>

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <Route size={16} />
            <span>{t('gateway.policy.title')}</span>
          </h3>
          <span className="badge badge-slate">{t('gateway.policy.badge')}</span>
        </div>
        <div className="card-body">
          <div className="policy-grid">
            {policyDrafts.map((policy) => (
              <div
                key={policy.tier}
                className="policy-card"
                data-testid={`policy-card-${policy.tier}`}
              >
                <div
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 8,
                  }}
                >
                  <span className={`badge ${tierMeta[policy.tier].badge}`}>
                    {tierMeta[policy.tier].label}
                  </span>
                  <span className="mono" style={{ color: '#64748b', fontSize: 11 }}>
                    {policy.id}
                  </span>
                </div>
                <div style={{ fontSize: 12, color: '#475569' }}>
                  {tierMeta[policy.tier].desc}
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  <div style={{ fontSize: 11, fontWeight: 700, color: '#64748b' }}>
                    {t('gateway.policy.orderLabel')}
                  </div>
                  {policy.provider_order.map((pid, idx) => {
                    const p = providerById.get(pid);
                    return (
                      <div key={pid} className="policy-order-item">
                        <div>
                          <span className="mono" style={{ fontWeight: 700, marginRight: 6 }}>
                            #{idx + 1}
                          </span>
                          <span>{p ? p.name : pid}</span>
                        </div>
                        <div className="inline-actions">
                          <button
                            type="button"
                            className="btn btn-secondary btn-sm"
                            aria-label={t('gateway.policy.moveUpAria', { id: pid })}
                            disabled={!perms.canEditRoutingPolicies || idx === 0}
                            onClick={() => moveProvider(policy.tier, idx, -1)}
                          >
                            <ArrowUp size={12} />
                          </button>
                          <button
                            type="button"
                            className="btn btn-secondary btn-sm"
                            aria-label={t('gateway.policy.moveDownAria', { id: pid })}
                            disabled={
                              !perms.canEditRoutingPolicies ||
                              idx === policy.provider_order.length - 1
                            }
                            onClick={() => moveProvider(policy.tier, idx, 1)}
                          >
                            <ArrowDown size={12} />
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>

                <div className="form-field">
                  <label htmlFor={`timeout-${policy.tier}`}>{t('gateway.policy.timeoutLabel')}</label>
                  <input
                    id={`timeout-${policy.tier}`}
                    type="number"
                    min={1000}
                    step={500}
                    disabled={!perms.canEditRoutingPolicies}
                    value={policy.timeout_ms}
                    onChange={(e) =>
                      updatePolicyField(policy.tier, {
                        timeout_ms: Number(e.target.value),
                      })
                    }
                  />
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', gap: 6, fontSize: 12 }}>
                  <label style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <input
                      type="checkbox"
                      disabled={!perms.canEditRoutingPolicies}
                      checked={policy.failover_on_429}
                      onChange={(e) =>
                        updatePolicyField(policy.tier, {
                          failover_on_429: e.target.checked,
                        })
                      }
                    />
                    <span>{t('gateway.policy.failover429')}</span>
                  </label>
                  <label style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <input
                      type="checkbox"
                      disabled={!perms.canEditRoutingPolicies}
                      checked={policy.failover_on_5xx}
                      onChange={(e) =>
                        updatePolicyField(policy.tier, {
                          failover_on_5xx: e.target.checked,
                        })
                      }
                    />
                    <span>{t('gateway.policy.failover5xx')}</span>
                  </label>
                </div>

                <button
                  type="button"
                  className="btn btn-primary btn-sm"
                  disabled={!perms.canEditRoutingPolicies || savingTier === policy.tier}
                  onClick={() => handleSavePolicy(policy)}
                  data-testid={`save-policy-${policy.tier}`}
                >
                  <Save size={13} />
                  <span>
                    {savingTier === policy.tier
                      ? t('gateway.policy.saving')
                      : t('gateway.policy.save', { tier: policy.tier })}
                  </span>
                </button>
              </div>
            ))}
          </div>
        </div>
      </div>

      <ConfirmModal
        open={showRotateConfirm}
        title={t('gateway.modal.rotateTitle')}
        description={t('gateway.modal.rotateDesc', {
          current: currentKeyVersion,
          next: currentKeyVersion + 1,
          count: providers.length,
        })}
        confirmLabel={t('gateway.modal.rotateConfirm')}
        tone="warning"
        busy={rotating}
        onConfirm={handleRotateKey}
        onCancel={() => setShowRotateConfirm(false)}
      />
    </section>
  );
}
