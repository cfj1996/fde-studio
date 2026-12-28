import { Building2, Cpu, Gauge, LogOut, PackageCheck, ShieldCheck, UserCircle2 } from 'lucide-react';
import { useI18n } from '../i18n';
import type { NavTab, VendorRole } from '../types/platform';

interface SidebarProps {
  activeTab: NavTab;
  onSelectTab: (tab: NavTab) => void;
  tenantCount: number;
  providerCount: number;
  trippedCount: number;
  packCount: number;
  username: string;
  role: VendorRole;
  onLogout: () => void;
}

const ROLE_LABELS: Record<VendorRole, { zh: string; en: string }> = {
  vendor_super_admin: { zh: '超级管理员', en: 'Super Admin' },
  vendor_ops: { zh: '运维人员', en: 'Ops' },
  vendor_billing: { zh: '计费专员', en: 'Billing' },
};

export function Sidebar({
  activeTab,
  onSelectTab,
  tenantCount,
  providerCount,
  trippedCount,
  packCount,
  username,
  role,
  onLogout,
}: SidebarProps) {
  const { locale, setLocale, t } = useI18n();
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
    ...(role === 'vendor_super_admin'
      ? [
          {
            id: 'operators' as NavTab,
            label: locale === 'zh-CN' ? '操作员管理' : 'Operators',
            sub: locale === 'zh-CN' ? '厂商账号与权限' : 'Vendor accounts',
            icon: ShieldCheck,
            badge: 0,
          },
        ]
      : []),
  ];

  const roleText = locale === 'zh-CN' ? ROLE_LABELS[role].zh : ROLE_LABELS[role].en;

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

      <div className="sidebar-footer" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <UserCircle2 size={20} color="#cbd5e1" aria-hidden="true" />
          <div style={{ minWidth: 0, flex: 1 }}>
            <div
              style={{
                fontWeight: 600,
                color: '#f8fafc',
                fontSize: 13,
                overflow: 'hidden',
                textOverflow: 'ellipsis',
                whiteSpace: 'nowrap',
              }}
              data-testid="sidebar-username"
            >
              {username || 'admin'}
            </div>
            <div style={{ fontSize: 11, color: '#94a3b8' }}>{roleText}</div>
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <div
            className="mode-toggle"
            role="group"
            aria-label={t('header.langSwitchAria')}
            data-testid="locale-switcher"
          >
            <button
              type="button"
              className={locale === 'zh-CN' ? 'active' : ''}
              onClick={() => setLocale('zh-CN')}
              aria-pressed={locale === 'zh-CN'}
            >
              中文
            </button>
            <button
              type="button"
              className={locale === 'en-US' ? 'active' : ''}
              onClick={() => setLocale('en-US')}
              aria-pressed={locale === 'en-US'}
            >
              EN
            </button>
          </div>

          <button
            type="button"
            onClick={onLogout}
            data-testid="logout-btn"
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 4,
              padding: '5px 10px',
              borderRadius: 6,
              border: '1px solid rgba(148, 163, 184, 0.35)',
              background: 'transparent',
              color: '#e2e8f0',
              fontSize: 12,
              cursor: 'pointer',
            }}
          >
            <LogOut size={13} aria-hidden="true" />
            <span>{locale === 'zh-CN' ? '登出' : 'Logout'}</span>
          </button>
        </div>
      </div>
    </nav>
  );
}
