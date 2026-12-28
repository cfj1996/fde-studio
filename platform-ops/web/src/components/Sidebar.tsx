import { Building2, Cpu, Gauge, PackageCheck } from 'lucide-react';
import { useI18n } from '../i18n';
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
  const { t } = useI18n();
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
      label: t('sidebar.tenants.label'),
      sub: t('sidebar.tenants.sub'),
      icon: Building2,
      badge: tenantCount,
    },
    {
      id: 'gateway',
      label: t('sidebar.gateway.label'),
      sub: t('sidebar.gateway.sub'),
      icon: Cpu,
      badge: providerCount,
    },
    {
      id: 'billing',
      label: t('sidebar.billing.label'),
      sub: t('sidebar.billing.sub'),
      icon: Gauge,
      badge: trippedCount,
      alert: trippedCount > 0,
    },
    {
      id: 'distribution',
      label: t('sidebar.distribution.label'),
      sub: t('sidebar.distribution.sub'),
      icon: PackageCheck,
      badge: packCount,
    },
  ];

  return (
    <nav className="vendor-sidebar" aria-label={t('sidebar.navAria')}>
      <div className="sidebar-section-label">{t('sidebar.sectionLabel')}</div>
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
          {t('sidebar.footerTitle')}
        </div>
        {t('sidebar.footerBodyPrefix')}<code>platform-ops</code>{t('sidebar.footerBodyMid')}<code>admin-console</code>{t('sidebar.footerBodySuffix')}
      </div>
    </nav>
  );
}
