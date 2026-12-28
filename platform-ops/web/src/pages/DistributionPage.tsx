import { useMemo, useState, type FormEvent } from 'react';
import {
  FileSearch,
  Grid2x2Check,
  Lock,
  PackagePlus,
  ShieldCheck,
} from 'lucide-react';
import type { PlatformApiClient } from '../api/platformClient';
import { useI18n } from '../i18n';
import type {
  OfficialPackRelease,
  Tenant,
  TenantPackEntitlement,
  VendorAuditLog,
  VendorRole,
} from '../types/platform';
import { getRolePermissions } from '../utils/rbac';

interface DistributionPageProps {
  client: PlatformApiClient;
  role: VendorRole;
  tenants: Tenant[];
  packs: OfficialPackRelease[];
  entitlements: TenantPackEntitlement[];
  auditLogs: VendorAuditLog[];
  onRefresh: () => Promise<void>;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

export function DistributionPage({
  client,
  role,
  tenants,
  packs,
  entitlements,
  auditLogs,
  onRefresh,
  onNotify,
}: DistributionPageProps) {
  const { t } = useI18n();
  const perms = getRolePermissions(role);

  // Publish pack form state
  const [packId, setPackId] = useState('');
  const [packName, setPackName] = useState('');
  const [version, setVersion] = useState('1.0.0');
  const [sha256, setSha256] = useState('');
  const [minHubVersion, setMinHubVersion] = useState('1.8.0');
  const [releaseNotes, setReleaseNotes] = useState('');
  const [publishing, setPublishing] = useState(false);

  // Audit filter state
  const [auditQuery, setAuditQuery] = useState('');
  const [auditRoleFilter, setAuditRoleFilter] = useState<'all' | VendorRole>('all');
  const [togglingKey, setTogglingKey] = useState<string | null>(null);

  const entitlementMap = useMemo(() => {
    const map = new Map<string, boolean>();
    for (const e of entitlements) {
      map.set(`${e.tenant_id}::${e.pack_id}`, e.enabled);
    }
    return map;
  }, [entitlements]);

  const filteredAuditLogs = useMemo(() => {
    const q = auditQuery.trim().toLowerCase();
    return auditLogs.filter((log) => {
      if (auditRoleFilter !== 'all' && log.role !== auditRoleFilter) {
        return false;
      }
      if (!q) return true;
      return (
        log.action.toLowerCase().includes(q) ||
        log.operator.toLowerCase().includes(q) ||
        log.resource_id.toLowerCase().includes(q) ||
        log.summary.toLowerCase().includes(q)
      );
    });
  }, [auditLogs, auditQuery, auditRoleFilter]);

  async function handlePublishPack(e: FormEvent) {
    e.preventDefault();
    if (!perms.canPublishPacks) {
      onNotify('error', t('distribution.msg.noPublishPerm', { role }));
      return;
    }
    if (!packId.trim() || !version.trim() || !sha256.trim()) {
      onNotify('error', t('distribution.msg.publishRequired'));
      return;
    }

    setPublishing(true);
    try {
      const released = await client.publishPack({
        pack_id: packId.trim(),
        name: packName.trim() || packId.trim(),
        version: version.trim(),
        sha256: sha256.trim(),
        min_hub_version: minHubVersion.trim() || '1.8.0',
        release_notes: releaseNotes.trim() || 'Official vendor pack release',
      });
      setPackId('');
      setPackName('');
      setVersion('1.0.0');
      setSha256('');
      setReleaseNotes('');
      await onRefresh();
      onNotify(
        'info',
        t('distribution.msg.published', {
          packId: released.pack_id,
          version: released.version,
        }),
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : t('distribution.msg.publishFailed'));
    } finally {
      setPublishing(false);
    }
  }

  async function handleToggleEntitlement(
    tenantId: string,
    targetPackId: string,
    nextEnabled: boolean,
  ) {
    if (!perms.canManageEntitlements) {
      onNotify('error', t('distribution.msg.noEntitlementPerm', { role }));
      return;
    }
    const key = `${tenantId}::${targetPackId}`;
    setTogglingKey(key);
    try {
      await client.setTenantPackEntitlement(tenantId, targetPackId, nextEnabled);
      await onRefresh();
      onNotify(
        'info',
        nextEnabled
          ? t('distribution.msg.entitlementGranted', { tenantId, packId: targetPackId })
          : t('distribution.msg.entitlementRevoked', { tenantId, packId: targetPackId }),
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : t('distribution.msg.entitlementFailed'));
    } finally {
      setTogglingKey(null);
    }
  }

  return (
    <section aria-label={t('distribution.sectionAria')}>
      <div className="page-header">
        <div>
          <h2 className="page-title">{t('distribution.title')}</h2>
          <p className="page-desc">
            {t('distribution.desc')}
          </p>
        </div>
      </div>

      {!perms.canPublishPacks && (
        <div className="rbac-readonly-banner" role="alert" data-testid="distribution-rbac-guard">
          <Lock size={16} />
          <span>
            {t('distribution.rbacGuardPrefix')}<strong>{role}</strong>{t('distribution.rbacGuardSuffix')}
          </span>
        </div>
      )}

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <PackagePlus size={16} />
            <span>{t('distribution.publish.title')}</span>
          </h3>
          <span className="badge badge-indigo">{t('distribution.publish.count', { count: packs.length })}</span>
        </div>
        <form className="card-body" onSubmit={handlePublishPack}>
          <div className="form-grid">
            <div className="form-field">
              <label htmlFor="pack-id">{t('distribution.publish.packId')}</label>
              <input
                id="pack-id"
                type="text"
                required
                disabled={!perms.canPublishPacks}
                placeholder={t('distribution.publish.packIdPlaceholder')}
                value={packId}
                onChange={(e) => setPackId(e.target.value)}
              />
            </div>
            <div className="form-field">
              <label htmlFor="pack-name">{t('distribution.publish.name')}</label>
              <input
                id="pack-name"
                type="text"
                disabled={!perms.canPublishPacks}
                placeholder={t('distribution.publish.namePlaceholder')}
                value={packName}
                onChange={(e) => setPackName(e.target.value)}
              />
            </div>
            <div className="form-field">
              <label htmlFor="pack-version">{t('distribution.publish.version')}</label>
              <input
                id="pack-version"
                type="text"
                required
                disabled={!perms.canPublishPacks}
                placeholder="1.0.0"
                value={version}
                onChange={(e) => setVersion(e.target.value)}
              />
            </div>
            <div className="form-field">
              <label htmlFor="pack-min-hub">{t('distribution.publish.minHub')}</label>
              <input
                id="pack-min-hub"
                type="text"
                required
                disabled={!perms.canPublishPacks}
                placeholder="1.8.0"
                value={minHubVersion}
                onChange={(e) => setMinHubVersion(e.target.value)}
              />
            </div>
            <div className="form-field">
              <label htmlFor="pack-sha256">{t('distribution.publish.sha256')}</label>
              <input
                id="pack-sha256"
                type="text"
                required
                disabled={!perms.canPublishPacks}
                placeholder={t('distribution.publish.sha256Placeholder')}
                value={sha256}
                onChange={(e) => setSha256(e.target.value)}
              />
            </div>
            <div className="form-field">
              <label htmlFor="pack-notes">{t('distribution.publish.notes')}</label>
              <input
                id="pack-notes"
                type="text"
                disabled={!perms.canPublishPacks}
                placeholder={t('distribution.publish.notesPlaceholder')}
                value={releaseNotes}
                onChange={(e) => setReleaseNotes(e.target.value)}
              />
            </div>
          </div>
          <div className="form-actions">
            <button
              type="submit"
              className="btn btn-primary"
              disabled={!perms.canPublishPacks || publishing}
              data-testid="publish-pack-btn"
            >
              <PackagePlus size={14} />
              <span>{publishing ? t('distribution.publish.submitting') : t('distribution.publish.submit')}</span>
            </button>
          </div>
        </form>

        <div className="table-wrap">
          <table data-testid="packs-table">
            <thead>
              <tr>
                <th>{t('distribution.packs.colName')}</th>
                <th>{t('distribution.packs.colVersion')}</th>
                <th>{t('distribution.packs.colMinHub')}</th>
                <th>{t('distribution.packs.colSha256')}</th>
                <th>{t('distribution.packs.colNotes')}</th>
              </tr>
            </thead>
            <tbody>
              {packs.map((pack) => (
                <tr key={pack.pack_id} data-testid={`pack-row-${pack.pack_id}`}>
                  <td>
                    <div className="mono" style={{ fontWeight: 700 }}>
                      {pack.pack_id}
                    </div>
                    <div style={{ fontSize: 12, color: '#475569' }}>{pack.name}</div>
                  </td>
                  <td>
                    <span className="badge badge-indigo">v{pack.version}</span>
                  </td>
                  <td className="mono">&gt;= {pack.min_hub_version}</td>
                  <td className="mono" title={pack.sha256}>
                    {pack.sha256.slice(0, 16)}...
                  </td>
                  <td style={{ color: '#475569' }}>{pack.release_notes}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <Grid2x2Check size={16} />
            <span>{t('distribution.matrix.title')}</span>
          </h3>
          <span className="badge badge-green">
            <ShieldCheck size={13} />
            <span>{t('distribution.matrix.badge')}</span>
          </span>
        </div>
        <div className="table-wrap">
          <table data-testid="entitlements-matrix">
            <thead>
              <tr>
                <th>{t('distribution.matrix.colTenant')}</th>
                {packs.map((pack) => (
                  <th key={pack.pack_id} className="mono">
                    {pack.pack_id}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {tenants.map((tenant) => (
                <tr key={tenant.id}>
                  <td>
                    <div style={{ fontWeight: 600 }}>{tenant.name}</div>
                    <div className="mono" style={{ fontSize: 11, color: '#64748b' }}>
                      {tenant.id}
                    </div>
                  </td>
                  {packs.map((pack) => {
                    const key = `${tenant.id}::${pack.pack_id}`;
                    const checked = Boolean(entitlementMap.get(key));
                    return (
                      <td key={pack.pack_id}>
                        <label
                          style={{
                            display: 'inline-flex',
                            alignItems: 'center',
                            gap: 6,
                            cursor: perms.canManageEntitlements ? 'pointer' : 'not-allowed',
                          }}
                        >
                          <input
                            type="checkbox"
                            checked={checked}
                            disabled={!perms.canManageEntitlements || togglingKey === key}
                            aria-label={t('distribution.matrix.toggleAria', {
                              tenantId: tenant.id,
                              packId: pack.pack_id,
                            })}
                            data-testid={`entitlement-${tenant.id}-${pack.pack_id}`}
                            onChange={(e) =>
                              handleToggleEntitlement(
                                tenant.id,
                                pack.pack_id,
                                e.target.checked,
                              )
                            }
                          />
                          <span
                            className={`badge ${checked ? 'badge-green' : 'badge-slate'}`}
                          >
                            {checked ? t('distribution.matrix.granted') : t('distribution.matrix.revoked')}
                          </span>
                        </label>
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <FileSearch size={16} />
            <span>{t('distribution.audit.title')}</span>
          </h3>
          <div className="filter-row">
            <input
              type="search"
              aria-label={t('distribution.audit.searchAria')}
              placeholder={t('distribution.audit.searchPlaceholder')}
              value={auditQuery}
              onChange={(e) => setAuditQuery(e.target.value)}
              style={{
                border: '1px solid #cbd5e1',
                borderRadius: 6,
                padding: '5px 10px',
                minWidth: 200,
              }}
            />
            <select
              aria-label={t('distribution.audit.roleAria')}
              value={auditRoleFilter}
              onChange={(e) => setAuditRoleFilter(e.target.value as 'all' | VendorRole)}
              style={{
                border: '1px solid #cbd5e1',
                borderRadius: 6,
                padding: '5px 8px',
              }}
            >
              <option value="all">{t('distribution.audit.roleAll')}</option>
              <option value="vendor_super_admin">vendor_super_admin</option>
              <option value="vendor_ops">vendor_ops</option>
              <option value="vendor_billing">vendor_billing</option>
            </select>
          </div>
        </div>
        <div className="table-wrap">
          <table data-testid="vendor-audit-table">
            <thead>
              <tr>
                <th>{t('distribution.audit.colTime')}</th>
                <th>{t('distribution.audit.colOperator')}</th>
                <th>{t('distribution.audit.colAction')}</th>
                <th>{t('distribution.audit.colResource')}</th>
                <th>{t('distribution.audit.colSummary')}</th>
                <th>{t('distribution.audit.colResult')}</th>
              </tr>
            </thead>
            <tbody>
              {filteredAuditLogs.map((log) => (
                <tr key={log.id}>
                  <td className="mono" style={{ whiteSpace: 'nowrap', color: '#64748b' }}>
                    {log.timestamp.replace('T', ' ').slice(0, 19)}
                  </td>
                  <td>
                    <div className="mono">{log.operator}</div>
                    <span className="badge badge-slate">{log.role}</span>
                  </td>
                  <td className="mono" style={{ fontWeight: 600 }}>
                    {log.action}
                  </td>
                  <td className="mono">{log.resource_id}</td>
                  <td>{log.summary}</td>
                  <td>
                    <span
                      className={`badge ${
                        log.result === 'success' ? 'badge-green' : 'badge-red'
                      }`}
                    >
                      {log.result}
                    </span>
                  </td>
                </tr>
              ))}
              {filteredAuditLogs.length === 0 && (
                <tr>
                  <td colSpan={6} style={{ textAlign: 'center', color: '#64748b', padding: 20 }}>
                    {t('distribution.audit.empty')}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </div>
    </section>
  );
}
