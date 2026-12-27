import { useState, type FormEvent } from 'react';
import {
  Building2,
  Check,
  Copy,
  KeyRound,
  Lock,
  MailPlus,
  PauseCircle,
  PlayCircle,
  Plus,
  ShieldCheck,
} from 'lucide-react';
import type { PlatformApiClient } from '../api/platformClient';
import { ConfirmModal } from '../components/ConfirmModal';
import type {
  KeyMode,
  ProvisionTenantResponse,
  Tenant,
  TenantAdminInvite,
  TenantPlan,
  VendorRole,
} from '../types/platform';
import { getRolePermissions } from '../utils/rbac';

interface TenantsPageProps {
  client: PlatformApiClient;
  role: VendorRole;
  tenants: Tenant[];
  onRefresh: () => Promise<void>;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

export function TenantsPage({
  client,
  role,
  tenants,
  onRefresh,
  onNotify,
}: TenantsPageProps) {
  const perms = getRolePermissions(role);

  const [showForm, setShowForm] = useState(false);
  const [name, setName] = useState('');
  const [plan, setPlan] = useState<TenantPlan>('enterprise');
  const [seatLimit, setSeatLimit] = useState(100);
  const [keyMode, setKeyMode] = useState<KeyMode>('platform_managed');
  const [dailyBudget, setDailyBudget] = useState(120);
  const [monthlyBudget, setMonthlyBudget] = useState(3000);
  const [dailyTokenLimit, setDailyTokenLimit] = useState(3_000_000);
  const [adminEmail, setAdminEmail] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const [oneTimeProvision, setOneTimeProvision] =
    useState<ProvisionTenantResponse | null>(null);
  const [latestInvite, setLatestInvite] = useState<TenantAdminInvite | null>(null);
  const [copiedField, setCopiedField] = useState<string | null>(null);

  const [confirmTarget, setConfirmTarget] = useState<{
    tenant: Tenant;
    action: 'suspend' | 'resume';
  } | null>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);

  const activeCount = tenants.filter((t) => t.status === 'active').length;
  const suspendedCount = tenants.filter((t) => t.status === 'suspended').length;
  const byoCount = tenants.filter((t) => t.key_mode === 'byo_key').length;

  async function handleCopy(label: string, value: string) {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(value);
      }
      setCopiedField(label);
      setTimeout(() => setCopiedField((prev) => (prev === label ? null : prev)), 2000);
    } catch {
      onNotify('error', '复制失败，请手动选中复制');
    }
  }

  async function handleProvision(e: FormEvent) {
    e.preventDefault();
    if (!perms.canProvisionTenant) {
      onNotify('error', `当前角色 (${role}) 无权开通新企业租户`);
      return;
    }
    if (!name.trim()) {
      onNotify('error', '请输入企业/子公司租户名称');
      return;
    }

    setSubmitting(true);
    try {
      const result = await client.provisionTenant({
        name: name.trim(),
        plan,
        seat_limit: Number(seatLimit),
        key_mode: keyMode,
        daily_budget_usd: Number(dailyBudget),
        monthly_budget_usd: Number(monthlyBudget),
        daily_token_limit: Number(dailyTokenLimit),
        admin_email: adminEmail.trim() || `admin@${name.trim().toLowerCase().replace(/\s+/g, '')}.com`,
      });
      setOneTimeProvision(result);
      setShowForm(false);
      setName('');
      setAdminEmail('');
      await onRefresh();
      onNotify(
        'info',
        `已成功开通租户 "${result.tenant.name}" (${result.tenant.id})，请立即保存一次性网关密钥`,
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '开通租户失败');
    } finally {
      setSubmitting(false);
    }
  }

  async function handleConfirmStatusChange() {
    if (!confirmTarget) return;
    setConfirmBusy(true);
    try {
      if (confirmTarget.action === 'suspend') {
        await client.suspendTenant(
          confirmTarget.tenant.id,
          'Vendor operator confirmed suspension',
        );
        onNotify('info', `已冻结租户 "${confirmTarget.tenant.name}" 的模型网关权限`);
      } else {
        await client.resumeTenant(confirmTarget.tenant.id);
        onNotify('info', `已恢复租户 "${confirmTarget.tenant.name}" 的正常服务`);
      }
      setConfirmTarget(null);
      await onRefresh();
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '租户状态变更失败');
    } finally {
      setConfirmBusy(false);
    }
  }

  async function handleIssueInvite(tenant: Tenant) {
    if (!perms.canIssueAdminInvite) {
      onNotify('error', `当前角色 (${role}) 无权签发企业管理员邀请链接`);
      return;
    }
    try {
      const invite = await client.issueAdminInvite(
        tenant.id,
        `it-admin@${tenant.id}.enterprise.local`,
      );
      setLatestInvite(invite);
      await onRefresh();
      onNotify('info', `已为 ${tenant.name} 生成新的企业管理员初始化邀请链接`);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '生成邀请失败');
    }
  }

  return (
    <section aria-label="租户与开通管理">
      <div className="page-header">
        <div>
          <h2 className="page-title">企业租户与开通管理 (Tenants &amp; Provisioning)</h2>
          <p className="page-desc">
            管理 B2B 客户租户及子公司生命周期、套餐席位、模型密钥托管模式（平台代管 / BYO-Key）与紧急停服熔断。
          </p>
        </div>
        <button
          type="button"
          className="btn btn-primary"
          disabled={!perms.canProvisionTenant}
          onClick={() => setShowForm((v) => !v)}
          data-testid="toggle-provision-btn"
        >
          <Plus size={15} />
          <span>{showForm ? '收起开通表单' : '开通新企业租户'}</span>
        </button>
      </div>

      {!perms.canProvisionTenant && (
        <div className="rbac-readonly-banner" role="alert" data-testid="tenants-rbac-guard">
          <Lock size={16} />
          <span>
            当前厂商角色为 <strong>{role}</strong>（计费只读限制）：禁止开通新租户、冻结/恢复租户或签发客户管理员邀请。如需调整预算上限，请前往「Token 计量与熔断」页。
          </span>
        </div>
      )}

      <div className="kpi-grid">
        <div className="kpi-card">
          <div className="kpi-label">已纳管企业租户</div>
          <div className="kpi-value">{tenants.length}</div>
          <div className="kpi-sub">跨行业 B2B / 子公司实体</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">正常运行中 (Active)</div>
          <div className="kpi-value" style={{ color: '#059669' }}>
            {activeCount}
          </div>
          <div className="kpi-sub">允许通过模型网关鉴权</div>
        </div>
        <div className="kpi-card warning">
          <div className="kpi-label">已冻结停服 (Suspended)</div>
          <div className="kpi-value" style={{ color: '#b45309' }}>
            {suspendedCount}
          </div>
          <div className="kpi-sub">网关请求实时拦截</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">企业自带密钥 (BYO-Key)</div>
          <div className="kpi-value">{byoCount}</div>
          <div className="kpi-sub">使用专属 KMS 信封加密上游密钥</div>
        </div>
      </div>

      {oneTimeProvision && (
        <div className="secret-reveal-box" data-testid="one-time-provision-panel">
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 12,
              flexWrap: 'wrap',
            }}
          >
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontWeight: 700 }}>
              <KeyRound size={18} color="#fbbf24" />
              <span>
                新租户「{oneTimeProvision.tenant.name}」一次性凭证（关闭后永不再展示明文）
              </span>
            </div>
            <button
              type="button"
              className="btn btn-secondary btn-sm"
              onClick={() => setOneTimeProvision(null)}
            >
              我已安全保存，立即销毁展示
            </button>
          </div>
          <div style={{ fontSize: 12, color: '#cbd5e1' }}>
            系统仅持久化网关密钥的 SHA-256 哈希；此明文仅用于交付给客户侧企业 Hub 首次配置。
          </div>

          <div>
            <div style={{ fontSize: 11, color: '#94a3b8', marginBottom: 4 }}>
              One-Time Tenant Gateway Key (X-Tenant-ID: {oneTimeProvision.tenant.id})
            </div>
            <div className="secret-code-line">
              <code data-testid="one-time-gateway-key">{oneTimeProvision.gateway_key}</code>
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                onClick={() => handleCopy('gw', oneTimeProvision.gateway_key)}
              >
                {copiedField === 'gw' ? <Check size={13} /> : <Copy size={13} />}
                <span>{copiedField === 'gw' ? '已复制' : '复制密钥'}</span>
              </button>
            </div>
          </div>

          <div>
            <div style={{ fontSize: 11, color: '#94a3b8', marginBottom: 4 }}>
              Initial Enterprise Admin Invite Link ({oneTimeProvision.admin_invite.email})
            </div>
            <div className="secret-code-line">
              <code data-testid="one-time-invite-link">
                {oneTimeProvision.admin_invite.invite_url}
              </code>
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                onClick={() => handleCopy('inv', oneTimeProvision.admin_invite.invite_url)}
              >
                {copiedField === 'inv' ? <Check size={13} /> : <Copy size={13} />}
                <span>{copiedField === 'inv' ? '已复制' : '复制邀请链接'}</span>
              </button>
            </div>
          </div>
        </div>
      )}

      {latestInvite && (
        <div className="card" data-testid="reissued-invite-panel">
          <div className="card-header">
            <h3 className="card-title">
              <ShieldCheck size={16} color="#059669" />
              <span>已签发企业管理员初始化邀请 ({latestInvite.tenant_id})</span>
            </h3>
            <button
              type="button"
              className="btn btn-secondary btn-sm"
              onClick={() => setLatestInvite(null)}
            >
              关闭
            </button>
          </div>
          <div className="card-body">
            <div className="mono" style={{ wordBreak: 'break-all' }}>
              {latestInvite.invite_url}
            </div>
          </div>
        </div>
      )}

      {showForm && (
        <div className="card">
          <div className="card-header">
            <h3 className="card-title">
              <Building2 size={16} />
              <span>开通新企业 / 子公司租户</span>
            </h3>
          </div>
          <form className="card-body" onSubmit={handleProvision}>
            <div className="form-grid">
              <div className="form-field">
                <label htmlFor="tenant-name">企业 / 子公司名称 *</label>
                <input
                  id="tenant-name"
                  type="text"
                  required
                  placeholder="例如：华南新能源事业部"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="form-field">
                <label htmlFor="tenant-plan">订阅套餐 (Plan)</label>
                <select
                  id="tenant-plan"
                  value={plan}
                  onChange={(e) => setPlan(e.target.value as TenantPlan)}
                >
                  <option value="starter">starter</option>
                  <option value="pro">pro</option>
                  <option value="enterprise">enterprise</option>
                </select>
              </div>
              <div className="form-field">
                <label htmlFor="tenant-seats">席位上限 (Seat Limit)</label>
                <input
                  id="tenant-seats"
                  type="number"
                  min={1}
                  value={seatLimit}
                  onChange={(e) => setSeatLimit(Number(e.target.value))}
                />
              </div>
              <div className="form-field">
                <label htmlFor="tenant-key-mode">模型密钥模式 (Key Mode)</label>
                <select
                  id="tenant-key-mode"
                  value={keyMode}
                  onChange={(e) => setKeyMode(e.target.value as KeyMode)}
                >
                  <option value="platform_managed">platform_managed (厂商代管密钥池)</option>
                  <option value="byo_key">byo_key (企业自带上游密钥)</option>
                </select>
              </div>
              <div className="form-field">
                <label htmlFor="tenant-daily-usd">日预算熔断上限 (USD)</label>
                <input
                  id="tenant-daily-usd"
                  type="number"
                  min={1}
                  step="1"
                  value={dailyBudget}
                  onChange={(e) => setDailyBudget(Number(e.target.value))}
                />
              </div>
              <div className="form-field">
                <label htmlFor="tenant-monthly-usd">月预算熔断上限 (USD)</label>
                <input
                  id="tenant-monthly-usd"
                  type="number"
                  min={1}
                  step="1"
                  value={monthlyBudget}
                  onChange={(e) => setMonthlyBudget(Number(e.target.value))}
                />
              </div>
              <div className="form-field">
                <label htmlFor="tenant-daily-tokens">日 Token 硬上限</label>
                <input
                  id="tenant-daily-tokens"
                  type="number"
                  min={10000}
                  step="10000"
                  value={dailyTokenLimit}
                  onChange={(e) => setDailyTokenLimit(Number(e.target.value))}
                />
              </div>
              <div className="form-field">
                <label htmlFor="tenant-admin-email">初始企业管理员邮箱</label>
                <input
                  id="tenant-admin-email"
                  type="email"
                  placeholder="it-admin@customer.com"
                  value={adminEmail}
                  onChange={(e) => setAdminEmail(e.target.value)}
                />
              </div>
            </div>
            <div className="form-actions">
              <button
                type="button"
                className="btn btn-secondary"
                onClick={() => setShowForm(false)}
              >
                取消
              </button>
              <button
                type="submit"
                className="btn btn-primary"
                disabled={submitting || !perms.canProvisionTenant}
              >
                {submitting ? '开通中...' : '确认开通并生成一次性密钥'}
              </button>
            </div>
          </form>
        </div>
      )}

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">企业租户目录</h3>
          <span className="badge badge-slate">共 {tenants.length} 个租户</span>
        </div>
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>租户名称 / ID</th>
                <th>套餐</th>
                <th>席位使用</th>
                <th>密钥模式</th>
                <th>日 / 月预算上限 (USD)</th>
                <th>状态</th>
                <th>运维操作</th>
              </tr>
            </thead>
            <tbody>
              {tenants.map((tenant) => (
                <tr key={tenant.id} data-testid={`tenant-row-${tenant.id}`}>
                  <td>
                    <div style={{ fontWeight: 600 }}>{tenant.name}</div>
                    <div className="mono" style={{ color: '#64748b', fontSize: 11 }}>
                      {tenant.id}
                    </div>
                  </td>
                  <td>
                    <span className="badge badge-indigo">{tenant.plan}</span>
                  </td>
                  <td className="mono">
                    {tenant.active_seats} / {tenant.seat_limit}
                  </td>
                  <td>
                    <span
                      className={`badge ${
                        tenant.key_mode === 'byo_key' ? 'badge-amber' : 'badge-slate'
                      }`}
                    >
                      {tenant.key_mode}
                    </span>
                  </td>
                  <td className="mono">
                    ${tenant.daily_budget_usd.toFixed(0)} / ${tenant.monthly_budget_usd.toFixed(0)}
                  </td>
                  <td>
                    <span
                      className={`badge ${
                        tenant.status === 'active'
                          ? 'badge-green'
                          : tenant.status === 'suspended'
                            ? 'badge-red'
                            : 'badge-amber'
                      }`}
                      data-testid={`tenant-status-${tenant.id}`}
                    >
                      {tenant.status}
                    </span>
                  </td>
                  <td>
                    <div className="inline-actions">
                      <button
                        type="button"
                        className="btn btn-secondary btn-sm"
                        disabled={!perms.canIssueAdminInvite}
                        onClick={() => handleIssueInvite(tenant)}
                        title="签发企业管理员初始化邀请链接"
                      >
                        <MailPlus size={13} />
                        <span>管理员邀请</span>
                      </button>

                      {tenant.status === 'active' ? (
                        <button
                          type="button"
                          className="btn btn-danger btn-sm"
                          disabled={!perms.canSuspendTenant}
                          onClick={() =>
                            setConfirmTarget({ tenant, action: 'suspend' })
                          }
                          data-testid={`suspend-btn-${tenant.id}`}
                        >
                          <PauseCircle size={13} />
                          <span>冻结租户</span>
                        </button>
                      ) : (
                        <button
                          type="button"
                          className="btn btn-primary btn-sm"
                          disabled={!perms.canSuspendTenant}
                          onClick={() =>
                            setConfirmTarget({ tenant, action: 'resume' })
                          }
                          data-testid={`resume-btn-${tenant.id}`}
                        >
                          <PlayCircle size={13} />
                          <span>恢复服务</span>
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <ConfirmModal
        open={Boolean(confirmTarget)}
        title={
          confirmTarget?.action === 'suspend'
            ? '确认冻结企业租户网关访问？'
            : '确认恢复企业租户正常服务？'
        }
        description={
          confirmTarget?.action === 'suspend'
            ? `冻结后，租户「${confirmTarget.tenant.name}」(${confirmTarget.tenant.id}) 的所有模型网关调用将立即被拒绝（HTTP 403 TENANT_SUSPENDED）。此操作会记录至不可篡改厂商审计日志。`
            : `恢复后，租户「${confirmTarget?.tenant.name}」(${confirmTarget?.tenant.id}) 将重新获得统一模型网关调用权限（仍受日/月预算硬熔断保护）。`
        }
        confirmLabel={confirmTarget?.action === 'suspend' ? '确认冻结停服' : '确认恢复服务'}
        tone={confirmTarget?.action === 'suspend' ? 'danger' : 'primary'}
        busy={confirmBusy}
        onConfirm={handleConfirmStatusChange}
        onCancel={() => setConfirmTarget(null)}
      />
    </section>
  );
}
