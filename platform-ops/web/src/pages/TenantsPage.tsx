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
import { useI18n } from '../i18n';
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
  const { t } = useI18n();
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
      onNotify('error', t('tenants.secret.copyFailed'));
    }
  }

  async function handleProvision(e: FormEvent) {
    e.preventDefault();
    if (!perms.canProvisionTenant) {
      onNotify('error', t('tenants.msg.noProvisionPerm', { role }));
      return;
    }
    if (!name.trim()) {
      onNotify('error', t('tenants.msg.nameRequired'));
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
        t('tenants.msg.provisioned', {
          name: result.tenant.name,
          id: result.tenant.id,
        }),
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : t('tenants.msg.provisionFailed'));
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
        onNotify('info', t('tenants.msg.suspended', { name: confirmTarget.tenant.name }));
      } else {
        await client.resumeTenant(confirmTarget.tenant.id);
        onNotify('info', t('tenants.msg.resumed', { name: confirmTarget.tenant.name }));
      }
      setConfirmTarget(null);
      await onRefresh();
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : t('tenants.msg.statusFailed'));
    } finally {
      setConfirmBusy(false);
    }
  }

  async function handleIssueInvite(tenant: Tenant) {
    if (!perms.canIssueAdminInvite) {
      onNotify('error', t('tenants.msg.noInvitePerm', { role }));
      return;
    }
    try {
      const invite = await client.issueAdminInvite(
        tenant.id,
        `it-admin@${tenant.id}.enterprise.local`,
      );
      setLatestInvite(invite);
      await onRefresh();
      onNotify('info', t('tenants.msg.inviteIssued', { name: tenant.name }));
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : t('tenants.msg.inviteFailed'));
    }
  }

  return (
    <section aria-label={t('tenants.sectionAria')}>
      <div className="page-header">
        <div>
          <h2 className="page-title">{t('tenants.title')}</h2>
          <p className="page-desc">
            {t('tenants.desc')}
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
          <span>{showForm ? t('tenants.toggleFormOpen') : t('tenants.toggleFormClose')}</span>
        </button>
      </div>

      {!perms.canProvisionTenant && (
        <div className="rbac-readonly-banner" role="alert" data-testid="tenants-rbac-guard">
          <Lock size={16} />
          <span>
            {t('tenants.rbacGuardPrefix')}<strong>{role}</strong>{t('tenants.rbacGuardSuffix')}
          </span>
        </div>
      )}

      <div className="kpi-grid">
        <div className="kpi-card">
          <div className="kpi-label">{t('tenants.kpi.total')}</div>
          <div className="kpi-value">{tenants.length}</div>
          <div className="kpi-sub">{t('tenants.kpi.totalSub')}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">{t('tenants.kpi.active')}</div>
          <div className="kpi-value" style={{ color: '#059669' }}>
            {activeCount}
          </div>
          <div className="kpi-sub">{t('tenants.kpi.activeSub')}</div>
        </div>
        <div className="kpi-card warning">
          <div className="kpi-label">{t('tenants.kpi.suspended')}</div>
          <div className="kpi-value" style={{ color: '#b45309' }}>
            {suspendedCount}
          </div>
          <div className="kpi-sub">{t('tenants.kpi.suspendedSub')}</div>
        </div>
        <div className="kpi-card">
          <div className="kpi-label">{t('tenants.kpi.byo')}</div>
          <div className="kpi-value">{byoCount}</div>
          <div className="kpi-sub">{t('tenants.kpi.byoSub')}</div>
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
                {t('tenants.secret.title', { name: oneTimeProvision.tenant.name })}
              </span>
            </div>
            <button
              type="button"
              className="btn btn-secondary btn-sm"
              onClick={() => setOneTimeProvision(null)}
            >
              {t('tenants.secret.dismiss')}
            </button>
          </div>
          <div style={{ fontSize: 12, color: '#cbd5e1' }}>
            {t('tenants.secret.hint')}
          </div>

          <div>
            <div style={{ fontSize: 11, color: '#94a3b8', marginBottom: 4 }}>
              {t('tenants.secret.gatewayKeyLabel', { id: oneTimeProvision.tenant.id })}
            </div>
            <div className="secret-code-line">
              <code data-testid="one-time-gateway-key">{oneTimeProvision.gateway_key}</code>
              <button
                type="button"
                className="btn btn-secondary btn-sm"
                onClick={() => handleCopy('gw', oneTimeProvision.gateway_key)}
              >
                {copiedField === 'gw' ? <Check size={13} /> : <Copy size={13} />}
                <span>{copiedField === 'gw' ? t('tenants.secret.copied') : t('tenants.secret.copyKey')}</span>
              </button>
            </div>
          </div>

          <div>
            <div style={{ fontSize: 11, color: '#94a3b8', marginBottom: 4 }}>
              {t('tenants.secret.inviteLabel', { email: oneTimeProvision.admin_invite.email })}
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
                <span>{copiedField === 'inv' ? t('tenants.secret.copied') : t('tenants.secret.copyInvite')}</span>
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
              <span>{t('tenants.reissued.title', { tenantId: latestInvite.tenant_id })}</span>
            </h3>
            <button
              type="button"
              className="btn btn-secondary btn-sm"
              onClick={() => setLatestInvite(null)}
            >
              {t('common.close')}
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
              <span>{t('tenants.form.title')}</span>
            </h3>
          </div>
          <form className="card-body" onSubmit={handleProvision}>
            <div className="form-grid">
              <div className="form-field">
                <label htmlFor="tenant-name">{t('tenants.form.name')}</label>
                <input
                  id="tenant-name"
                  type="text"
                  required
                  placeholder={t('tenants.form.namePlaceholder')}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="form-field">
                <label htmlFor="tenant-plan">{t('tenants.form.plan')}</label>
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
                <label htmlFor="tenant-seats">{t('tenants.form.seats')}</label>
                <input
                  id="tenant-seats"
                  type="number"
                  min={1}
                  value={seatLimit}
                  onChange={(e) => setSeatLimit(Number(e.target.value))}
                />
              </div>
              <div className="form-field">
                <label htmlFor="tenant-key-mode">{t('tenants.form.keyMode')}</label>
                <select
                  id="tenant-key-mode"
                  value={keyMode}
                  onChange={(e) => setKeyMode(e.target.value as KeyMode)}
                >
                  <option value="platform_managed">{t('tenants.form.keyModeManaged')}</option>
                  <option value="byo_key">{t('tenants.form.keyModeByo')}</option>
                </select>
              </div>
              <div className="form-field">
                <label htmlFor="tenant-daily-usd">{t('tenants.form.dailyUsd')}</label>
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
                <label htmlFor="tenant-monthly-usd">{t('tenants.form.monthlyUsd')}</label>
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
                <label htmlFor="tenant-daily-tokens">{t('tenants.form.dailyTokens')}</label>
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
                <label htmlFor="tenant-admin-email">{t('tenants.form.adminEmail')}</label>
                <input
                  id="tenant-admin-email"
                  type="email"
                  placeholder={t('tenants.form.adminEmailPlaceholder')}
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
                {t('common.cancel')}
              </button>
              <button
                type="submit"
                className="btn btn-primary"
                disabled={submitting || !perms.canProvisionTenant}
              >
                {submitting ? t('tenants.form.submitting') : t('tenants.form.submit')}
              </button>
            </div>
          </form>
        </div>
      )}

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">{t('tenants.table.title')}</h3>
          <span className="badge badge-slate">{t('tenants.table.count', { count: tenants.length })}</span>
        </div>
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('tenants.table.colName')}</th>
                <th>{t('tenants.table.colPlan')}</th>
                <th>{t('tenants.table.colSeats')}</th>
                <th>{t('tenants.table.colKeyMode')}</th>
                <th>{t('tenants.table.colBudget')}</th>
                <th>{t('tenants.table.colStatus')}</th>
                <th>{t('tenants.table.colActions')}</th>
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
                        title={t('tenants.action.inviteTitle')}
                      >
                        <MailPlus size={13} />
                        <span>{t('tenants.action.invite')}</span>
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
                          <span>{t('tenants.action.suspend')}</span>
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
                          <span>{t('tenants.action.resume')}</span>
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
            ? t('tenants.modal.suspendTitle')
            : t('tenants.modal.resumeTitle')
        }
        description={
          confirmTarget?.action === 'suspend'
            ? t('tenants.modal.suspendDesc', {
                name: confirmTarget.tenant.name,
                id: confirmTarget.tenant.id,
              })
            : t('tenants.modal.resumeDesc', {
                name: confirmTarget?.tenant.name ?? '',
                id: confirmTarget?.tenant.id ?? '',
              })
        }
        confirmLabel={
          confirmTarget?.action === 'suspend'
            ? t('tenants.modal.suspendConfirm')
            : t('tenants.modal.resumeConfirm')
        }
        tone={confirmTarget?.action === 'suspend' ? 'danger' : 'primary'}
        busy={confirmBusy}
        onConfirm={handleConfirmStatusChange}
        onCancel={() => setConfirmTarget(null)}
      />
    </section>
  );
}
