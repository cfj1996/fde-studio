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

const TIER_META: Record<ModelTier, { label: string; desc: string; badge: string }> = {
  strong: {
    label: 'strong · 主力强脑',
    desc: '复杂推理、代码生成与高价值业务分析',
    badge: 'badge-indigo',
  },
  fast: {
    label: 'fast · 极速小脑',
    desc: '低延迟摘要、分类、意图路由与高频交互',
    badge: 'badge-green',
  },
  private: {
    label: 'private · 内网隐私脑',
    desc: '私有化 vLLM 集群，敏感数据不出专属 VPC',
    badge: 'badge-amber',
  },
};

const VENDOR_LABELS: Record<LLMVendor, string> = {
  openai: 'OpenAI',
  gemini: 'Google Gemini',
  qwen: '通义千问 Qwen',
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
  const perms = getRolePermissions(role);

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
      onNotify('error', `当前角色 (${role}) 无权新增或修改上游模型密钥`);
      return;
    }
    if (!name.trim() || !apiKey.trim()) {
      onNotify('error', '请填写提供商名称与上游 API 密钥');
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
        `已接入上游模型「${created.name}」，密钥已通过 KMS v${created.key_version} 信封加密并脱敏展示 (${created.masked_api_key})`,
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '接入上游模型失败');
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
        `KMS 主密钥已轮换：v${res.previous_version} → v${res.current_version}，成功重封装 ${res.rewrapped_count} 组上游加密密钥`,
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : 'KMS 密钥轮换失败');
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
      onNotify('error', `当前角色 (${role}) 无权修改模型故障切换路由策略`);
      return;
    }
    setSavingTier(policy.tier);
    try {
      await client.updateRoutingPolicy(policy);
      await onRefresh();
      onNotify('info', `已保存 ${policy.tier} 层故障切换路由策略`);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '保存路由策略失败');
    } finally {
      setSavingTier(null);
    }
  }

  return (
    <section aria-label="模型密钥池与分级路由">
      <div className="page-header">
        <div>
          <h2 className="page-title">LLM 密钥池与分级路由 (Model Gateway)</h2>
          <p className="page-desc">
            集中管控 OpenAI / Gemini / Qwen / DeepSeek / Private vLLM 上游通道，支持三层大脑路由与 429/5xx 自动故障切换。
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
          <span>{showAddForm ? '收起接入表单' : '接入上游模型密钥'}</span>
        </button>
      </div>

      {!perms.canRotateKeys && (
        <div className="rbac-readonly-banner" role="alert" data-testid="gateway-rbac-guard">
          <Lock size={16} />
          <span>
            当前厂商角色为 <strong>{role}</strong>（只读受限）：禁止执行 KMS 主密钥轮换、新增上游模型密钥或修改故障切换路由策略。
          </span>
        </div>
      )}

      <div className="kms-bar">
        <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
          <Shield size={22} color="#fbbf24" />
          <div>
            <div style={{ fontWeight: 700, fontSize: 14 }}>
              AES-256-GCM 信封加密密钥池 · 当前 KMS 版本{' '}
              <span className="badge badge-amber" data-testid="kms-key-version">
                v{currentKeyVersion}
              </span>
            </div>
            <div style={{ fontSize: 12, color: '#cbd5e1', marginTop: 2 }}>
              所有上游 LLM API Key 均以密文落库，控制面与前端列表永不回显明文（仅展示脱敏尾号如 <code>sk-...9a2f</code>）。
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
          <span>轮换 KMS 主密钥 (Rotate Key)</span>
        </button>
      </div>

      {showAddForm && (
        <div className="card">
          <div className="card-header">
            <h3 className="card-title">
              <KeyRound size={16} />
              <span>新增上游 LLM 提供商（API Key 提交后立即信封加密脱敏）</span>
            </h3>
          </div>
          <form className="card-body" onSubmit={handleCreateProvider}>
            <div className="form-grid">
              <div className="form-field">
                <label htmlFor="prov-name">通道名称 *</label>
                <input
                  id="prov-name"
                  type="text"
                  required
                  placeholder="例如：DeepSeek-R1 主力备份"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-vendor">上游厂商 (Vendor)</label>
                <select
                  id="prov-vendor"
                  value={vendor}
                  onChange={(e) => setVendor(e.target.value as LLMVendor)}
                >
                  <option value="openai">OpenAI</option>
                  <option value="gemini">Google Gemini</option>
                  <option value="qwen">通义千问 Qwen</option>
                  <option value="deepseek">DeepSeek</option>
                  <option value="vllm_private">Private vLLM</option>
                </select>
              </div>
              <div className="form-field">
                <label htmlFor="prov-tier">模型层级 (Tier)</label>
                <select
                  id="prov-tier"
                  value={tier}
                  onChange={(e) => setTier(e.target.value as ModelTier)}
                >
                  <option value="strong">strong (主力强脑)</option>
                  <option value="fast">fast (极速小脑)</option>
                  <option value="private">private (内网隐私脑)</option>
                </select>
              </div>
              <div className="form-field">
                <label htmlFor="prov-model">模型标识 (Model) *</label>
                <input
                  id="prov-model"
                  type="text"
                  required
                  value={model}
                  onChange={(e) => setModel(e.target.value)}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-baseurl">Base URL *</label>
                <input
                  id="prov-baseurl"
                  type="url"
                  required
                  value={baseUrl}
                  onChange={(e) => setBaseUrl(e.target.value)}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-apikey">上游 API Key（仅写入加密，永不回显）*</label>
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
                <label htmlFor="prov-input-cost">输入单价 (USD / 1K tokens)</label>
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
                <label htmlFor="prov-output-cost">输出单价 (USD / 1K tokens)</label>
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
                <label htmlFor="prov-priority">优先级 (数字越小越优先)</label>
                <input
                  id="prov-priority"
                  type="number"
                  min={1}
                  value={priority}
                  onChange={(e) => setPriority(Number(e.target.value))}
                />
              </div>
              <div className="form-field">
                <label htmlFor="prov-tenant-owner">归属范围（留空=平台共享池 / 选择=BYO-Key）</label>
                <select
                  id="prov-tenant-owner"
                  value={tenantOwnerId}
                  onChange={(e) => setTenantOwnerId(e.target.value)}
                >
                  <option value="">平台共享密钥池 (Platform Pool)</option>
                  {tenants.map((t) => (
                    <option key={t.id} value={t.id}>
                      BYO-Key 专属：{t.name} ({t.id})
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
                取消
              </button>
              <button
                type="submit"
                className="btn btn-primary"
                disabled={creating || !perms.canManageProviders}
              >
                {creating ? '加密入库中...' : '加密保存上游密钥'}
              </button>
            </div>
          </form>
        </div>
      )}

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <Cpu size={16} />
            <span>上游模型密钥池与实时健康监控</span>
          </h3>
          <div className="filter-row" role="group" aria-label="按模型层级筛选">
            {(['all', 'strong', 'fast', 'private'] as const).map((t) => (
              <button
                key={t}
                type="button"
                className={`chip-btn ${tierFilter === t ? 'active' : ''}`}
                onClick={() => setTierFilter(t)}
              >
                {t === 'all' ? '全部层级' : TIER_META[t].label}
              </button>
            ))}
          </div>
        </div>
        <div className="table-wrap">
          <table data-testid="providers-table">
            <thead>
              <tr>
                <th>提供商 / 模型</th>
                <th>层级 (Tier)</th>
                <th>脱敏密钥 (Masked Only)</th>
                <th>KMS 版本</th>
                <th>归属</th>
                <th>实时健康 &amp; 延迟</th>
                <th>429 / 5xx / 切换次数</th>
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
                        {VENDOR_LABELS[prov.vendor]} · {prov.model}
                      </div>
                    </td>
                    <td>
                      <span className={`badge ${TIER_META[prov.tier].badge}`}>
                        {TIER_META[prov.tier].label}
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
                        <span className="badge badge-slate">Platform Pool</span>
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
            <span>三层模型自动故障切换路由策略 (Failover / Fallback Policies)</span>
          </h3>
          <span className="badge badge-slate">429 / 5xx 自动沿序切换</span>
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
                  <span className={`badge ${TIER_META[policy.tier].badge}`}>
                    {TIER_META[policy.tier].label}
                  </span>
                  <span className="mono" style={{ color: '#64748b', fontSize: 11 }}>
                    {policy.id}
                  </span>
                </div>
                <div style={{ fontSize: 12, color: '#475569' }}>
                  {TIER_META[policy.tier].desc}
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  <div style={{ fontSize: 11, fontWeight: 700, color: '#64748b' }}>
                    有序调度链路（主 → 备）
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
                            aria-label={`上移 ${pid}`}
                            disabled={!perms.canEditRoutingPolicies || idx === 0}
                            onClick={() => moveProvider(policy.tier, idx, -1)}
                          >
                            <ArrowUp size={12} />
                          </button>
                          <button
                            type="button"
                            className="btn btn-secondary btn-sm"
                            aria-label={`下移 ${pid}`}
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
                  <label htmlFor={`timeout-${policy.tier}`}>上游超时阈值 (ms)</label>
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
                    <span>遇到 HTTP 429 限流时自动切换至下一顺位</span>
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
                    <span>遇到 HTTP 5xx / 网络异常时自动故障转移</span>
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
                    {savingTier === policy.tier ? '保存中...' : `保存 ${policy.tier} 路由策略`}
                  </span>
                </button>
              </div>
            ))}
          </div>
        </div>
      </div>

      <ConfirmModal
        open={showRotateConfirm}
        title="确认执行 KMS 信封主密钥轮换？"
        description={`将把当前 AES-256-GCM 主密钥从 v${currentKeyVersion} 升级至 v${currentKeyVersion + 1}，并立即重封装全部 ${providers.length} 个上游 LLM 密文密钥。整个过程业务无中断，并写入不可篡改审计日志。`}
        confirmLabel="立即轮换主密钥"
        tone="warning"
        busy={rotating}
        onConfirm={handleRotateKey}
        onCancel={() => setShowRotateConfirm(false)}
      />
    </section>
  );
}
