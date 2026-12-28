import React from 'react';
import {
  DRAFT_VERSION_SENTINEL,
  type BusinessPack,
  type PackEnvTarget,
  type PackValidationError,
} from '../../types/packContract';
import { LanguageSwitcher, useI18n } from '../../i18n';
import type { StudioAuthSession } from '../../auth/studioAuth';

export interface GlobalHeaderProps {
  pack: BusinessPack;
  gitBranch?: string;
  targetEnv?: PackEnvTarget;
  diagnostics: PackValidationError[];
  isSyncingHub?: boolean;
  aiDrawerOpen?: boolean;
  authSession?: StudioAuthSession | null;
  onOpenAuth?: () => void;
  onLogout?: () => void;
  onOpenLauncher?: () => void;
  onOpenDiagnostics: () => void;
  onSyncHubCatalog: () => void;
  onToggleAiCopilot: () => void;
  onOpenLocalOverrides: () => void;
  onOpenPreSubmitCheck: () => void;
}

export function resolveEffectivePackEnv(
  pack: BusinessPack,
  overrideEnv?: PackEnvTarget,
): PackEnvTarget {
  const connectorEnvs = Object.values(pack.connectors ?? {}).map((c) => c.env);
  if (overrideEnv === 'prod' || connectorEnvs.includes('prod')) {
    return 'prod';
  }
  if (overrideEnv === 'staging' || connectorEnvs.includes('staging')) {
    return 'staging';
  }
  return overrideEnv ?? 'dev';
}

export const GlobalHeader: React.FC<GlobalHeaderProps> = ({
  pack,
  gitBranch = 'main',
  targetEnv,
  diagnostics,
  isSyncingHub = false,
  aiDrawerOpen = false,
  authSession = null,
  onOpenAuth,
  onLogout,
  onOpenLauncher,
  onOpenDiagnostics,
  onSyncHubCatalog,
  onToggleAiCopilot,
  onOpenLocalOverrides,
  onOpenPreSubmitCheck,
}) => {
  const { t } = useI18n();
  const effectiveEnv = resolveEffectivePackEnv(pack, targetEnv);
  const errorCount = diagnostics.length;
  const draftVersion = pack.manifest.version?.trim() || DRAFT_VERSION_SENTINEL;

  const envBadgeLabel =
    effectiveEnv === 'prod'
      ? t('header.env.prod')
      : effectiveEnv === 'staging'
        ? t('header.env.staging')
        : t('header.env.dev');

  const envBadgeClass =
    effectiveEnv === 'prod'
      ? 'env-lock-badge env-prod'
      : effectiveEnv === 'staging'
        ? 'env-lock-badge env-staging'
        : 'env-lock-badge env-dev';

  return (
    <header
      className="topbar"
      data-testid="global-header"
      style={{
        padding: '10px 18px',
        position: 'sticky',
        top: 0,
        zIndex: 20,
      }}
    >
      {/* Left: Brand + Pack Name + Git Branch + Draft Indicator */}
      <div className="topbar-brand" style={{ flexWrap: 'wrap', gap: 10 }}>
        {onOpenLauncher ? (
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="header-open-launcher-btn"
            onClick={onOpenLauncher}
            title={t('header.openLauncherTitle')}
            style={{
              padding: 0,
              border: 'none',
              background: 'transparent',
              display: 'inline-flex',
              alignItems: 'center',
              justifyContent: 'center',
              borderRadius: 8,
            }}
          >
            <img
              src={`${import.meta.env.BASE_URL}icon.svg`}
              alt="FDE Studio"
              width={32}
              height={32}
              style={{ display: 'block', borderRadius: 8 }}
            />
          </button>
        ) : (
          <img
            src={`${import.meta.env.BASE_URL}icon.svg`}
            alt="FDE Studio"
            width={32}
            height={32}
            style={{ display: 'block', borderRadius: 8, flexShrink: 0 }}
          />
        )}

        <div style={{ display: 'flex', flexDirection: 'column', gap: 1 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
            <h1 style={{ margin: 0, fontSize: 15 }} data-testid="header-pack-name">
              {pack.manifest.name || pack.manifest.id}
            </h1>
            <span className="pill mono" data-testid="header-pack-id">
              {pack.manifest.id}
            </span>
            <span className="pill pill-info mono" data-testid="header-git-branch">
              git:{gitBranch}
            </span>
            <span
              className="pill pill-warn mono"
              data-testid="header-draft-indicator"
              title={t('header.draftTooltip')}
            >
              draft · {draftVersion === DRAFT_VERSION_SENTINEL ? DRAFT_VERSION_SENTINEL : `${draftVersion} (draft)`}
            </span>
          </div>
        </div>
      </div>

      {/* Right: Env Physical Lock Badge + Static Lint Status Pill + Quick Actions */}
      <div className="topbar-actions" style={{ gap: 8 }}>
        <span
          className={envBadgeClass}
          data-testid="header-env-lock-badge"
          title={
            effectiveEnv === 'prod'
              ? t('header.env.prodTitle')
              : t('header.env.otherTitle', { env: effectiveEnv })
          }
        >
          {envBadgeLabel}
        </span>

        <button
          type="button"
          data-testid="header-lint-status-pill"
          onClick={onOpenDiagnostics}
          className={errorCount === 0 ? 'pill pill-ok' : 'pill pill-danger'}
          style={{
            border: '1px solid transparent',
            cursor: 'pointer',
            gap: 6,
            padding: '5px 11px',
          }}
          title={t('header.lint.tooltip')}
        >
          <span
            aria-hidden="true"
            style={{
              width: 7,
              height: 7,
              borderRadius: '50%',
              background: errorCount === 0 ? '#34d399' : '#f87171',
              display: 'inline-block',
            }}
          />
          {errorCount === 0 ? t('header.lint.ok') : t('header.lint.errors', { count: errorCount })}
        </button>

        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="header-sync-hub-btn"
          disabled={isSyncingHub}
          onClick={onSyncHubCatalog}
        >
          {isSyncingHub ? t('header.syncingHub') : t('header.syncHub')}
        </button>

        <button
          type="button"
          className={aiDrawerOpen ? 'btn-sm' : 'btn-secondary btn-sm'}
          data-testid="header-ai-copilot-btn"
          onClick={onToggleAiCopilot}
        >
          {t('header.aiCopilot')}
        </button>

        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="header-local-overrides-btn"
          onClick={onOpenLocalOverrides}
        >
          {t('header.localOverrides')}
        </button>

        <button
          type="button"
          className="btn-sm"
          data-testid="header-pre-submit-btn"
          onClick={onOpenPreSubmitCheck}
        >
          {t('header.preSubmit')}
        </button>

        {authSession ? (
          <div style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
            <span
              className={authSession.mode === 'password' ? 'pill pill-ok' : 'pill pill-info'}
              data-testid="header-auth-badge"
              title={
                authSession.mode === 'password' && authSession.user
                  ? `${authSession.user.email} (${authSession.user.tenant_id})`
                  : `令牌直连 · ${authSession.hubUrl}`
              }
            >
              {authSession.mode === 'password' && authSession.user
                ? `${authSession.user.display_name || authSession.user.email} · ${authSession.user.role}`
                : '令牌直连'}
            </span>
            {onLogout && (
              <button
                type="button"
                className="btn-secondary btn-sm"
                data-testid="header-logout-btn"
                onClick={onLogout}
              >
                退出
              </button>
            )}
          </div>
        ) : (
          onOpenAuth && (
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="header-login-btn"
              onClick={onOpenAuth}
            >
              登录 Hub
            </button>
          )
        )}

        <LanguageSwitcher />
      </div>
    </header>
  );
};
