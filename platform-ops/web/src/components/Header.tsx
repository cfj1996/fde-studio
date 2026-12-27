import { ShieldAlert, Terminal } from 'lucide-react';
import type { ApiMode, VendorRole } from '../types/platform';
import { ALL_VENDOR_ROLES, getRolePermissions } from '../utils/rbac';

interface HeaderProps {
  role: VendorRole;
  onRoleChange: (role: VendorRole) => void;
  apiMode: ApiMode;
  onApiModeChange: (mode: ApiMode) => void;
}

export function Header({
  role,
  onRoleChange,
  apiMode,
  onApiModeChange,
}: HeaderProps) {
  const perms = getRolePermissions(role);

  return (
    <header className="vendor-header">
      <div className="vendor-header-top">
        <div className="vendor-brand">
          <div className="vendor-brand-icon" aria-hidden="true">
            <Terminal size={20} />
          </div>
          <div>
            <h1 className="vendor-brand-title">平台厂商运营总控台 · VENDOR OPS</h1>
            <div className="vendor-brand-subtitle">
              Multi-Tenant Control Plane &amp; Unified Multi-Model LLM Gateway
            </div>
          </div>
        </div>

        <div className="vendor-header-controls">
          <div className="role-pill-wrap">
            <span
              className={`role-badge ${perms.badgeTone}`}
              data-testid="vendor-role-badge"
            >
              {perms.label}
            </span>
            <label htmlFor="vendor-role-select" className="sr-only" style={{ display: 'none' }}>
              Vendor Role
            </label>
            <select
              id="vendor-role-select"
              aria-label="切换厂商角色"
              className="header-select"
              value={role}
              onChange={(e) => onRoleChange(e.target.value as VendorRole)}
            >
              {ALL_VENDOR_ROLES.map((r) => (
                <option key={r} value={r}>
                  {r}
                </option>
              ))}
            </select>
          </div>

          <div className="mode-toggle" role="group" aria-label="API 运行模式">
            <button
              type="button"
              className={apiMode === 'demo' ? 'active' : ''}
              onClick={() => onApiModeChange('demo')}
              aria-pressed={apiMode === 'demo'}
            >
              Demo 模式
            </button>
            <button
              type="button"
              className={apiMode === 'live' ? 'active' : ''}
              onClick={() => onApiModeChange('live')}
              aria-pressed={apiMode === 'live'}
            >
              Live API
            </button>
          </div>
        </div>
      </div>

      <div className="privacy-boundary-bar" role="note" data-testid="privacy-boundary-notice">
        <div className="privacy-boundary-left">
          <ShieldAlert size={16} aria-hidden="true" />
          <span>严禁查看客户业务明文与内网私钥 · 仅汇总计量与健康指标</span>
        </div>
        <span className="privacy-isolation-tag">
          ISOLATED FROM CUSTOMER admin-console · ZERO PROMPT STORAGE
        </span>
      </div>
    </header>
  );
}
