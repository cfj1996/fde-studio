import React, { useEffect, useState } from 'react';
import type { StagingAuthProfile } from '../../types/workbench/enrollment';
import type { VerifyEnv } from '../../types/workbench/ir';

export interface StagingAuthPopoverProps {
  profile: StagingAuthProfile | null;
  onSaveProfile: (profile: StagingAuthProfile) => Promise<StagingAuthProfile>;
  onClose: () => void;
}

const DEFAULT_CONNECTOR_KEY = 'default';

export function extractPrimaryAuth(profile: StagingAuthProfile | null) {
  const connectorId = Object.keys(profile?.connectorUrls ?? {})[0] ?? DEFAULT_CONNECTOR_KEY;
  const baseUrl = profile?.connectorUrls?.[connectorId] ?? '';
  const headers = profile?.connectorHeaders?.[connectorId] ?? {};
  const cookieHeader = headers.Cookie ?? headers.cookie ?? '';
  const authEntry = Object.entries(headers).find(([k]) => k.toLowerCase() !== 'cookie');
  return {
    connectorId,
    baseUrl,
    authHeaderName: authEntry?.[0] ?? 'x-c3-token',
    authHeaderValue: authEntry?.[1] ?? '',
    cookieHeader,
  };
}

/**
 * Local-only Staging Auth Capsule form popover (Spec 008).
 * Writes strictly to `.fde-local.json` via IPC — never committed to Git or receipts.
 */
export const StagingAuthPopover: React.FC<StagingAuthPopoverProps> = ({
  profile,
  onSaveProfile,
  onClose,
}) => {
  const initial = extractPrimaryAuth(profile);
  const [env, setEnv] = useState<VerifyEnv>(profile?.env ?? 'staging');
  const [connectorId, setConnectorId] = useState(initial.connectorId);
  const [baseUrl, setBaseUrl] = useState(initial.baseUrl);
  const [authHeaderName, setAuthHeaderName] = useState(initial.authHeaderName);
  const [authHeaderValue, setAuthHeaderValue] = useState(initial.authHeaderValue);
  const [cookieHeader, setCookieHeader] = useState(initial.cookieHeader);
  const [allowedHosts, setAllowedHosts] = useState((profile?.allowedTestHosts ?? []).join(', '));
  const [actor, setActor] = useState(profile?.actor ?? '');
  const [role, setRole] = useState(profile?.role ?? '');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    const next = extractPrimaryAuth(profile);
    setEnv(profile?.env ?? 'staging');
    setConnectorId(next.connectorId);
    setBaseUrl(next.baseUrl);
    setAuthHeaderName(next.authHeaderName);
    setAuthHeaderValue(next.authHeaderValue);
    setCookieHeader(next.cookieHeader);
    setAllowedHosts((profile?.allowedTestHosts ?? []).join(', '));
    setActor(profile?.actor ?? '');
    setRole(profile?.role ?? '');
  }, [profile]);

  const handleSave = async () => {
    setSaving(true);
    try {
      const connKey = connectorId.trim() || DEFAULT_CONNECTOR_KEY;
      const nextHeaders: Record<string, string> = {};
      if (authHeaderName.trim() && authHeaderValue.trim()) {
        nextHeaders[authHeaderName.trim()] = authHeaderValue.trim();
      }
      if (cookieHeader.trim()) nextHeaders.Cookie = cookieHeader.trim();
      const nextHosts = allowedHosts
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      if (baseUrl.trim()) {
        try {
          const host = new URL(baseUrl.trim()).hostname;
          if (host && !nextHosts.includes(host)) nextHosts.push(host);
        } catch {
          // Keep user-supplied host pattern
        }
      }

      await onSaveProfile({
        env,
        actor: actor.trim() || undefined,
        role: role.trim() || undefined,
        tenantId: profile?.tenantId,
        allowedTestHosts: nextHosts,
        connectorUrls: {
          ...(profile?.connectorUrls ?? {}),
          ...(baseUrl.trim() ? { [connKey]: baseUrl.trim() } : {}),
        },
        connectorHeaders: {
          ...(profile?.connectorHeaders ?? {}),
          [connKey]: nextHeaders,
        },
      });
      onClose();
    } finally {
      setSaving(false);
    }
  };

  return (
    <div
      role="dialog"
      aria-label="测试站鉴权胶囊配置"
      data-testid="staging-auth-popover"
      style={{
        position: 'absolute',
        top: 'calc(100% + 6px)',
        left: 0,
        zIndex: 50,
        width: 380,
        background: '#ffffff',
        color: '#0f172a',
        border: '1px solid #cbd5e1',
        borderRadius: 10,
        padding: 12,
        boxShadow: '0 12px 32px rgba(15, 23, 42, 0.16)',
        display: 'flex',
        flexDirection: 'column',
        gap: 8,
        fontSize: 12,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <strong>测试站环境与本机鉴权胶囊</strong>
        <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
          关闭
        </button>
      </div>

      <div
        data-testid="staging-auth-local-only-notice"
        style={{
          background: '#fffbeb',
          border: '1px solid #fde68a',
          color: '#92400e',
          borderRadius: 6,
          padding: '5px 8px',
          fontSize: 11,
        }}
      >
        🔒 凭据仅存本机，不入 Git（写入 .fde-local.json，绝不进入验真回执或能力包）。
      </div>

      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
        <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          <span>测试环境</span>
          <select
            data-testid="staging-auth-env-select"
            value={env}
            onChange={(e) => setEnv(e.target.value as VerifyEnv)}
          >
            <option value="staging">staging</option>
            <option value="dev">dev</option>
          </select>
        </label>
        <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          <span>连接器标识</span>
          <input
            data-testid="staging-auth-connector-input"
            value={connectorId}
            onChange={(e) => setConnectorId(e.target.value)}
            placeholder="如 goods-api"
          />
        </label>
      </div>

      <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
        <span>测试站 Base URL</span>
        <input
          data-testid="staging-auth-baseurl-input"
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
          placeholder="https://staging-goods.internal"
        />
      </label>

      <div style={{ display: 'grid', gridTemplateColumns: '130px 1fr', gap: 6 }}>
        <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          <span>鉴权 Header 名</span>
          <input
            data-testid="staging-auth-header-name"
            value={authHeaderName}
            onChange={(e) => setAuthHeaderName(e.target.value)}
            placeholder="x-c3-token"
          />
        </label>
        <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          <span>鉴权 Token 值</span>
          <input
            type="password"
            data-testid="staging-auth-header-value"
            value={authHeaderValue}
            onChange={(e) => setAuthHeaderValue(e.target.value)}
            placeholder="粘贴测试站 Token"
          />
        </label>
      </div>

      <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
        <span>Cookie（可选）</span>
        <input
          type="password"
          data-testid="staging-auth-cookie-input"
          value={cookieHeader}
          onChange={(e) => setCookieHeader(e.target.value)}
          placeholder="SESSION=...; sid=..."
        />
      </label>

      <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
        <span>允许测试主机白名单（逗号分隔）</span>
        <input
          data-testid="staging-auth-hosts-input"
          value={allowedHosts}
          onChange={(e) => setAllowedHosts(e.target.value)}
          placeholder="staging-goods.internal, test.internal"
        />
      </label>

      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
        <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          <span>测试账号 (actor)</span>
          <input
            data-testid="staging-auth-actor-input"
            value={actor}
            onChange={(e) => setActor(e.target.value)}
            placeholder="qa_store_mgr"
          />
        </label>
        <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
          <span>测试角色 (role)</span>
          <input
            data-testid="staging-auth-role-input"
            value={role}
            onChange={(e) => setRole(e.target.value)}
            placeholder="store_admin"
          />
        </label>
      </div>

      <div style={{ display: 'flex', justifyContent: 'flex-end', marginTop: 4 }}>
        <button
          type="button"
          className="btn-sm"
          data-testid="staging-auth-save-btn"
          disabled={saving}
          onClick={() => void handleSave()}
        >
          {saving ? '保存中...' : '保存本机测试档案'}
        </button>
      </div>
    </div>
  );
};
