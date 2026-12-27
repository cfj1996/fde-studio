import { Building2, Cpu, Gauge, PackageCheck } from 'lucide-react';
import type { NavTab } from '../types/platform';

interface SidebarProps {
  activeTab: NavTab;
  onSelectTab: (tab: NavTab) => void;
  tenantCount: number;
  providerCount: number;
  trippedCount: number;
  packCount: number;
}

export function Sidebar({
  activeTab,
  onSelectTab,
  tenantCount,
  providerCount,
  trippedCount,
  packCount,
}: SidebarProps) {
  const items: Array<{
    id: NavTab;
    label: string;
    sub: string;
    icon: typeof Building2;
    badge: number;
    alert?: boolean;
  }> = [
    {
      id: 'tenants',
      label: '租户与开通管理',
      sub: 'Tenants & Provisioning',
      icon: Building2,
      badge: tenantCount,
    },
    {
      id: 'gateway',
      label: '模型密钥池与路由',
      sub: 'LLM Pool & Failover',
      icon: Cpu,
      badge: providerCount,
    },
    {
      id: 'billing',
      label: 'Token 计量与熔断',
      sub: 'Metering & Circuit-Breaker',
      icon: Gauge,
      badge: trippedCount,
      alert: trippedCount > 0,
    },
    {
      id: 'distribution',
      label: '能力包分发与审计',
      sub: 'Packs & Vendor Audit',
      icon: PackageCheck,
      badge: packCount,
    },
  ];

  return (
    <nav className="vendor-sidebar" aria-label="平台运维导航">
      <div className="sidebar-section-label">Vendor Control Plane</div>
      {items.map((item) => {
        const Icon = item.icon;
        return (
          <button
            key={item.id}
            type="button"
            className={`nav-item ${activeTab === item.id ? 'active' : ''}`}
            onClick={() => onSelectTab(item.id)}
            aria-current={activeTab === item.id ? 'page' : undefined}
          >
            <span className="nav-item-main">
              <Icon size={17} aria-hidden="true" />
              <span className="nav-item-text">
                <span>{item.label}</span>
                <span className="nav-item-sub">{item.sub}</span>
              </span>
            </span>
            <span className={`nav-counter ${item.alert ? 'alert' : ''}`}>
              {item.badge}
            </span>
          </button>
        );
      })}

      <div className="sidebar-footer">
        <div style={{ fontWeight: 700, color: '#e2e8f0', marginBottom: 4 }}>
          边界隔离声明
        </div>
        独立运行于 <code>platform-ops</code> 控制面，与客户侧 <code>admin-console</code> 物理隔离，无客户业务库连接权限。
      </div>
    </nav>
  );
}
