import React, { useState } from 'react';
import {
  BENCHMARK_TEMPLATES,
  type BenchmarkTemplate,
  type BenchmarkTemplateId,
} from '../../data/benchmarkTemplates';
import type { PackEnvTarget } from '../../types/packContract';
import { LanguageSwitcher, useI18n } from '../../i18n';
import type { StudioAuthSession } from '../../auth/studioAuth';

export interface HubConnectionConfig {
  hubUrl: string;
  profile: PackEnvTarget;
  submitterToken: string;
}

export interface ProjectLauncherProps {
  templates?: BenchmarkTemplate[];
  hubConfig: HubConnectionConfig;
  recentLocalPaths?: string[];
  isLoading?: boolean;
  errorMessage?: string | null;
  authSession?: StudioAuthSession | null;
  onOpenAuth?: () => void;
  onLogout?: () => void;
  onHubConfigChange: (next: HubConnectionConfig) => void;
  onOpenLocalPack: (localPath: string) => void;
  onCreateFromTemplate: (templateId: BenchmarkTemplateId) => void;
  onTestHubCatalogSync?: (config: HubConnectionConfig) => void;
}

export const ProjectLauncher: React.FC<ProjectLauncherProps> = ({
  templates = BENCHMARK_TEMPLATES,
  hubConfig,
  recentLocalPaths = [],
  isLoading = false,
  errorMessage = null,
  authSession = null,
  onOpenAuth,
  onLogout,
  onHubConfigChange,
  onOpenLocalPack,
  onCreateFromTemplate,
  onTestHubCatalogSync,
}) => {
  const { t } = useI18n();
  const [localPath, setLocalPath] = useState(recentLocalPaths[0] ?? './packs/order-refund-pack');

  const profileOptions: Array<{ value: PackEnvTarget; label: string; hint: string }> = [
    { value: 'dev', label: t('launcher.hub.profile.dev'), hint: t('launcher.hub.profile.devHint') },
    { value: 'staging', label: t('launcher.hub.profile.staging'), hint: t('launcher.hub.profile.stagingHint') },
    { value: 'prod', label: t('launcher.hub.profile.prod'), hint: t('launcher.hub.profile.prodHint') },
  ];

  const handleOpenSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = localPath.trim();
    if (!trimmed) return;
    onOpenLocalPack(trimmed);
  };

  return (
    <div
      className="project-launcher"
      data-testid="project-launcher"
      style={{
        minHeight: '100vh',
        background: 'var(--bg)',
        color: 'var(--text)',
        padding: '32px 24px',
      }}
    >
      <div style={{ maxWidth: 1200, margin: '0 auto', display: 'flex', flexDirection: 'column', gap: 20 }}>
        {/* Header & Authoring Boundary Banner */}
        <header
          className="card"
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            gap: 16,
            flexWrap: 'wrap',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 14 }}>
            <img
              src={`${import.meta.env.BASE_URL}icon.svg`}
              alt="FDE Studio"
              width={44}
              height={44}
              style={{ display: 'block', borderRadius: 10, flexShrink: 0 }}
            />
            <div>
              <h1 style={{ margin: 0, fontSize: 22 }}>{t('launcher.title')}</h1>
              <p className="muted small" style={{ margin: '4px 0 0 0' }}>
                {t('launcher.subtitle')}
              </p>
            </div>
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <span className="pill pill-info">{t('launcher.badge.authoringOnly')}</span>
            <span className="pill">{t('launcher.badge.draftMode')}</span>
            <LanguageSwitcher />
          </div>
        </header>

        <div
          className="sub-card"
          role="note"
          data-testid="studio-boundary-notice"
          style={{
            borderColor: '#1e3a5f',
            background: '#111c30',
            fontSize: 12,
            color: '#bfdbfe',
          }}
        >
          <strong>{t('launcher.boundary.title')}</strong> {t('launcher.boundary.body')}
        </div>

        {errorMessage && (
          <div className="notice-danger" role="alert">
            {errorMessage}
          </div>
        )}

        {/* Top 2-column row: Local Git Pack + Read-Only Hub Catalog Config */}
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fit, minmax(340px, 1fr))',
            gap: 16,
          }}
        >
          {/* Open Local Git Pack */}
          <section className="card" aria-label={t('launcher.local.title')}>
            <div className="card-header-row">
              <h2 style={{ margin: 0, fontSize: 16 }}>{t('launcher.local.title')}</h2>
              <span className="pill">{t('launcher.local.badge')}</span>
            </div>
            <p className="muted small" style={{ marginTop: 0 }}>
              {t('launcher.local.descPrefix')}<span className="mono">pack.yaml</span> +{' '}
              <span className="mono">capabilities/</span>, <span className="mono">knowledge/</span>,{' '}
              <span className="mono">surfaces/</span>).
            </p>
            <form onSubmit={handleOpenSubmit} style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              <label>
                <span>{t('launcher.local.pathLabel')}</span>
                <input
                  type="text"
                  data-testid="launcher-local-path-input"
                  value={localPath}
                  onChange={(e) => setLocalPath(e.target.value)}
                  placeholder={t('launcher.local.pathPlaceholder')}
                />
              </label>
              <div className="button-strip">
                <button
                  type="submit"
                  data-testid="launcher-open-local-btn"
                  disabled={isLoading || !localPath.trim()}
                >
                  {t('launcher.local.openBtn')}
                </button>
              </div>
            </form>

            {recentLocalPaths.length > 0 && (
              <div style={{ marginTop: 12 }}>
                <div className="muted small" style={{ marginBottom: 6 }}>
                  {t('launcher.local.recent')}
                </div>
                <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                  {recentLocalPaths.map((path) => (
                    <button
                      key={path}
                      type="button"
                      className="btn-secondary btn-sm mono"
                      style={{ textAlign: 'left' }}
                      onClick={() => {
                        setLocalPath(path);
                        onOpenLocalPack(path);
                      }}
                    >
                      {path}
                    </button>
                  ))}
                </div>
              </div>
            )}
          </section>

          {/* Hub Read-Only Catalog & pack_submitter Token Config */}
          <section className="card" aria-label={t('launcher.hub.title')}>
            <div className="card-header-row">
              <h2 style={{ margin: 0, fontSize: 16 }}>{t('launcher.hub.title')}</h2>
              <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
                {authSession ? (
                  <>
                    <span className="pill pill-ok" data-testid="launcher-auth-status">
                      {authSession.mode === 'password' && authSession.user
                        ? `${authSession.user.display_name || authSession.user.email} (${authSession.user.role})`
                        : '令牌直连'}
                    </span>
                    {onLogout && (
                      <button type="button" className="btn-secondary btn-sm" onClick={onLogout}>
                        退出
                      </button>
                    )}
                  </>
                ) : (
                  onOpenAuth && (
                    <button
                      type="button"
                      className="btn-sm"
                      data-testid="launcher-login-btn"
                      onClick={onOpenAuth}
                    >
                      账号密码登录
                    </button>
                  )
                )}
                <span className="pill pill-ok">{t('launcher.hub.badge')}</span>
              </div>
            </div>
            <p className="muted small" style={{ marginTop: 0 }}>
              {t('launcher.hub.desc')}
            </p>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              <label>
                <span>{t('launcher.hub.urlLabel')}</span>
                <input
                  type="text"
                  data-testid="launcher-hub-url-input"
                  value={hubConfig.hubUrl}
                  onChange={(e) => onHubConfigChange({ ...hubConfig, hubUrl: e.target.value })}
                  placeholder="https://hub.internal.example.com"
                />
              </label>

              <div className="form-grid-2">
                <label>
                  <span>{t('launcher.hub.profileLabel')}</span>
                  <select
                    data-testid="launcher-hub-profile-select"
                    value={hubConfig.profile}
                    onChange={(e) =>
                      onHubConfigChange({ ...hubConfig, profile: e.target.value as PackEnvTarget })
                    }
                  >
                    {profileOptions.map((opt) => (
                      <option key={opt.value} value={opt.value}>
                        {opt.label}
                      </option>
                    ))}
                  </select>
                </label>

                <label>
                  <span>
                    <span className="mono">pack_submitter</span> {t('launcher.hub.tokenLabel')}
                  </span>
                  <input
                    type="password"
                    data-testid="launcher-submitter-token-input"
                    value={hubConfig.submitterToken}
                    onChange={(e) =>
                      onHubConfigChange({ ...hubConfig, submitterToken: e.target.value })
                    }
                    placeholder="pat_submitter_..."
                    autoComplete="off"
                  />
                </label>
              </div>

              <div className="inline-header" style={{ marginBottom: 0 }}>
                <span className="muted small">
                  {profileOptions.find((p) => p.value === hubConfig.profile)?.hint}
                </span>
                {onTestHubCatalogSync && (
                  <button
                    type="button"
                    className="btn-secondary btn-sm"
                    data-testid="launcher-test-hub-sync-btn"
                    disabled={isLoading || !hubConfig.hubUrl.trim()}
                    onClick={() => onTestHubCatalogSync(hubConfig)}
                  >
                    {t('launcher.hub.syncBtn')}
                  </button>
                )}
              </div>
            </div>
          </section>
        </div>

        {/* Benchmark Templates Grid */}
        <section className="card" aria-label={t('launcher.templates.title')}>
          <div className="card-header-row">
            <div>
              <h2 style={{ margin: 0, fontSize: 17 }}>{t('launcher.templates.title')}</h2>
              <p className="muted small" style={{ margin: '2px 0 0 0' }}>
                {t('launcher.templates.desc')}
              </p>
            </div>
            <span className="pill pill-info">{t('launcher.templates.count', { count: templates.length })}</span>
          </div>

          <div
            style={{
              display: 'grid',
              gridTemplateColumns: 'repeat(auto-fit, minmax(300px, 1fr))',
              gap: 14,
            }}
          >
            {templates.map((tpl) => (
              <article
                key={tpl.id}
                className="sub-card"
                data-testid={`template-card-${tpl.id}`}
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  justifyContent: 'space-between',
                  gap: 12,
                }}
              >
                <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                  <div className="card-header-row" style={{ marginBottom: 0 }}>
                    <div>
                      <div style={{ fontWeight: 700, fontSize: 15 }}>
                        {tpl.zhName}{' '}
                        <span className="muted small" style={{ fontWeight: 500 }}>
                          ({tpl.name})
                        </span>
                      </div>
                      <div className="mono muted small">{tpl.packId}</div>
                    </div>
                    <span className="pill pill-info mono">ns: {tpl.namespace}</span>
                  </div>

                  <p className="small" style={{ margin: 0, color: '#cbd5e1' }}>
                    {tpl.subtitle}
                  </p>

                  <div className="tag-list" style={{ marginBottom: 0 }}>
                    {tpl.capabilityIds.map((capId) => (
                      <span key={capId} className="tag mono">
                        {capId}
                      </span>
                    ))}
                  </div>

                  <ul
                    className="small muted"
                    style={{ margin: '4px 0 0 18px', padding: 0, display: 'flex', flexDirection: 'column', gap: 3 }}
                  >
                    {tpl.highlights.map((item) => (
                      <li key={item}>{item}</li>
                    ))}
                  </ul>
                </div>

                <button
                  type="button"
                  data-testid={`create-template-${tpl.id}`}
                  disabled={isLoading}
                  onClick={() => onCreateFromTemplate(tpl.id)}
                  style={{ width: '100%' }}
                >
                  {t('launcher.templates.createBtn', { packId: tpl.packId })}
                </button>
              </article>
            ))}
          </div>
        </section>
      </div>
    </div>
  );
};
