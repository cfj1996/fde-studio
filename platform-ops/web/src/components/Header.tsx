import { ShieldAlert } from 'lucide-react';
import { useI18n } from '../i18n';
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
  const { locale, setLocale, t } = useI18n();
  const perms = getRolePermissions(role);

  return (
    <header className="vendor-header">
      <div className="vendor-header-top">
        <div className="vendor-brand">
          <img
            src="/icon.svg"
            alt=""
            width={36}
            height={36}
            style={{
              display: 'block',
              borderRadius: 8,
              flexShrink: 0,
              boxShadow: '0 2px 10px rgba(245, 158, 11, 0.3)',
            }}
          />
          <div>
            <h1 className="vendor-brand-title">{t('header.title')}</h1>
            <div className="vendor-brand-subtitle">
              {t('header.subtitle')}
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
              {t('header.roleLabel')}
            </label>
            <select
              id="vendor-role-select"
              aria-label={t('header.roleSelectAria')}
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

          <div className="mode-toggle" role="group" aria-label={t('header.modeGroupAria')}>
            <button
              type="button"
              className={apiMode === 'demo' ? 'active' : ''}
              onClick={() => onApiModeChange('demo')}
              aria-pressed={apiMode === 'demo'}
            >
              {t('header.modeDemo')}
            </button>
            <button
              type="button"
              className={apiMode === 'live' ? 'active' : ''}
              onClick={() => onApiModeChange('live')}
              aria-pressed={apiMode === 'live'}
            >
              {t('header.modeLive')}
            </button>
          </div>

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
        </div>
      </div>

      <div className="privacy-boundary-bar" role="note" data-testid="privacy-boundary-notice">
        <div className="privacy-boundary-left">
          <ShieldAlert size={16} aria-hidden="true" />
          <span>{t('header.privacyNotice')}</span>
        </div>
        <span className="privacy-isolation-tag">
          {t('header.isolationTag')}
        </span>
      </div>
    </header>
  );
}
