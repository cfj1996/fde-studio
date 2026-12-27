import { useMemo, useState, type FormEvent } from 'react';
import {
  FileSearch,
  Grid2x2Check,
  Lock,
  PackagePlus,
  ShieldCheck,
} from 'lucide-react';
import type { PlatformApiClient } from '../api/platformClient';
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
      onNotify('error', `当前角色 (${role}) 无权发布官方能力包`);
      return;
    }
    if (!packId.trim() || !version.trim() || !sha256.trim()) {
      onNotify('error', '请填写 pack_id、版本号与 sha256 校验摘要');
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
        `已发布官方 FDE 能力包 ${released.pack_id} v${released.version}`,
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '发布官方能力包失败');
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
      onNotify('error', `当前角色 (${role}) 无权变更租户能力包分发授权`);
      return;
    }
    const key = `${tenantId}::${targetPackId}`;
    setTogglingKey(key);
    try {
      await client.setTenantPackEntitlement(tenantId, targetPackId, nextEnabled);
      await onRefresh();
      onNotify(
        'info',
        `${nextEnabled ? '已授权' : '已撤销'}租户 ${tenantId} 使用能力包 ${targetPackId}`,
      );
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '更新授权状态失败');
    } finally {
      setTogglingKey(null);
    }
  }

  return (
    <section aria-label="官方能力包分发与厂商审计">
      <div className="page-header">
        <div>
          <h2 className="page-title">官方能力包分发与厂商审计 (Distribution &amp; Audit)</h2>
          <p className="page-desc">
            统一发布带 SHA-256 签名校验的官方 FDE 行业能力包、管控租户级订阅授权矩阵，并留存不可篡改的厂商运维审计日志。
          </p>
        </div>
      </div>

      {!perms.canPublishPacks && (
        <div className="rbac-readonly-banner" role="alert" data-testid="distribution-rbac-guard">
          <Lock size={16} />
          <span>
            当前厂商角色为 <strong>{role}</strong>（只读受限）：仅可检索和审查厂商操作日志，禁止发布官方能力包或修改租户分发授权矩阵。
          </span>
        </div>
      )}

      <div className="card">
        <div className="card-header">
          <h3 className="card-title">
            <PackagePlus size={16} />
            <span>发布官方 FDE 能力包 (Publish Official Pack)</span>
          </h3>
          <span className="badge badge-indigo">共 {packs.length} 个官方包</span>
        </div>
        <form className="card-body" onSubmit={handlePublishPack}>
          <div className="form-grid">
            <div className="form-field">
              <label htmlFor="pack-id">Pack ID *</label>
              <input
                id="pack-id"
                type="text"
                required
                disabled={!perms.canPublishPacks}
                placeholder="例如：fde-supply-chain-ops"
                value={packId}
                onChange={(e) => setPackId(e.target.value)}
              />
            </div>
            <div className="form-field">
              <label htmlFor="pack-name">能力包名称</label>
              <input
                id="pack-name"
                type="text"
                disabled={!perms.canPublishPacks}
                placeholder="例如：供应链智能排产包"
                value={packName}
                onChange={(e) => setPackName(e.target.value)}
              />
            </div>
            <div className="form-field">
              <label htmlFor="pack-version">版本号 (Version) *</label>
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
              <label htmlFor="pack-min-hub">最低 Hub 版本 (min_hub_version) *</label>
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
              <label htmlFor="pack-sha256">制品 SHA-256 校验值 *</label>
              <input
                id="pack-sha256"
                type="text"
                required
                disabled={!perms.canPublishPacks}
                placeholder="64 位十六进制 SHA-256 摘要"
                value={sha256}
                onChange={(e) => setSha256(e.target.value)}
              />
            </div>
            <div className="form-field">
              <label htmlFor="pack-notes">发布说明 (Release Notes)</label>
              <input
                id="pack-notes"
                type="text"
                disabled={!perms.canPublishPacks}
                placeholder="变更摘要与兼容性说明"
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
              <span>{publishing ? '发布中...' : '发布官方能力包'}</span>
            </button>
          </div>
        </form>

        <div className="table-wrap">
          <table data-testid="packs-table">
            <thead>
              <tr>
                <th>Pack ID / 名称</th>
                <th>版本</th>
                <th>最低 Hub 版本</th>
                <th>SHA-256</th>
                <th>发布说明</th>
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
            <span>租户级能力包授权矩阵 (Tenant Pack Entitlements Matrix)</span>
          </h3>
          <span className="badge badge-green">
            <ShieldCheck size={13} />
            <span>严格租户隔离下发</span>
          </span>
        </div>
        <div className="table-wrap">
          <table data-testid="entitlements-matrix">
            <thead>
              <tr>
                <th>企业租户</th>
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
                            aria-label={`授权 ${tenant.id} 使用 ${pack.pack_id}`}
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
                            {checked ? '已授权' : '未授权'}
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
            <span>不可篡改厂商操作审计日志 (Immutable Vendor Operator Audit)</span>
          </h3>
          <div className="filter-row">
            <input
              type="search"
              aria-label="筛选审计日志"
              placeholder="搜索动作 / 资源 / 操作人..."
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
              aria-label="按厂商角色筛选审计"
              value={auditRoleFilter}
              onChange={(e) => setAuditRoleFilter(e.target.value as 'all' | VendorRole)}
              style={{
                border: '1px solid #cbd5e1',
                borderRadius: 6,
                padding: '5px 8px',
              }}
            >
              <option value="all">全部角色</option>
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
                <th>时间 (UTC)</th>
                <th>操作人 &amp; 角色</th>
                <th>动作 (Action)</th>
                <th>目标资源</th>
                <th>摘要</th>
                <th>结果</th>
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
                    暂无匹配的厂商审计记录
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
