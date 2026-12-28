import { useI18n } from '../i18n';

export function Header() {
  const { t } = useI18n();

  return (
    <header className="vendor-header">
      <div className="vendor-header-top">
        <div className="vendor-brand">
          <img
            src={`${import.meta.env.BASE_URL}icon.svg`}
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
      </div>
    </header>
  );
}
