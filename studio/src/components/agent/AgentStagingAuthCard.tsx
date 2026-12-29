import React, { useState } from 'react';
import type { AgentStagingAuthPromptData } from '../../types/workbench/agentChat';
import type { StagingAuthProfile } from '../../types/workbench/enrollment';

export interface AgentStagingAuthCardProps {
  prompt: AgentStagingAuthPromptData;
  currentProfile: StagingAuthProfile | null;
  busy?: boolean;
  onSaveAndRetry: (profile: StagingAuthProfile) => Promise<void> | void;
}

/**
 * Compact 2-line Inline Staging Auth Card inside Agent Chat (Agent-First Studio):
 * Lets the user enter staging base URL + auth header (e.g. `x-c3-token`) once and continue verify.
 */
export const AgentStagingAuthCard: React.FC<AgentStagingAuthCardProps> = ({
  prompt,
  currentProfile,
  busy = false,
  onSaveAndRetry,
}) => {
  const connectorKey = prompt.connectorIds[0] || 'default';
  const [baseUrl, setBaseUrl] = useState(currentProfile?.connectorUrls?.[connectorKey] ?? '');
  const [headerName, setHeaderName] = useState('x-c3-token');
  const [headerValue, setHeaderValue] = useState('');
  const [saving, setSaving] = useState(false);

  const handleSubmit = async () => {
    if (!baseUrl.trim()) return;
    setSaving(true);
    try {
      const hosts = [...(currentProfile?.allowedTestHosts ?? [])];
      try {
        const host = new URL(baseUrl.trim()).hostname;
        if (host && !hosts.includes(host)) hosts.push(host);
      } catch {
        // Keep entered pattern
      }
      const nextProfile: StagingAuthProfile = {
        env: currentProfile?.env ?? 'staging',
        actor: currentProfile?.actor,
        role: currentProfile?.role,
        tenantId: currentProfile?.tenantId,
        allowedTestHosts: hosts,
        connectorUrls: {
          ...(currentProfile?.connectorUrls ?? {}),
          [connectorKey]: baseUrl.trim(),
        },
        connectorHeaders: {
          ...(currentProfile?.connectorHeaders ?? {}),
          [connectorKey]: headerValue.trim()
            ? { [headerName.trim() || 'x-c3-token']: headerValue.trim() }
            : {},
        },
      };
      await onSaveAndRetry(nextProfile);
    } finally {
      setSaving(false);
    }
  };

  return (
    <section
      aria-label="测试站鉴权快捷配置卡"
      data-testid="agent-staging-auth-card"
      style={{
        background: '#ffffff',
        color: '#0f172a',
        border: '1px solid #f59e0b',
        borderRadius: 12,
        padding: 14,
        display: 'flex',
        flexDirection: 'column',
        gap: 8,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
        <strong style={{ fontSize: 13.5 }}>🔑 需要本机测试站鉴权档案</strong>
        <span style={{ fontSize: 11, color: '#92400e', background: '#fffbeb', padding: '2px 8px', borderRadius: 999 }}>
          仅存本机，不入 Git
        </span>
      </div>
      <div className="small" style={{ color: '#475569' }}>
        {prompt.reason}
      </div>

      <div style={{ display: 'grid', gridTemplateColumns: '1fr 140px 1fr', gap: 8 }}>
        <input
          type="text"
          data-testid="agent-staging-baseurl-input"
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
          placeholder="测试站地址 (如 https://staging.internal)"
          style={{ background: '#ffffff', color: '#0f172a', border: '1px solid #cbd5e1', borderRadius: 6, padding: '6px 8px' }}
        />
        <input
          type="text"
          data-testid="agent-staging-header-name"
          value={headerName}
          onChange={(e) => setHeaderName(e.target.value)}
          placeholder="x-c3-token"
          style={{ background: '#ffffff', color: '#0f172a', border: '1px solid #cbd5e1', borderRadius: 6, padding: '6px 8px' }}
        />
        <input
          type="password"
          data-testid="agent-staging-header-value"
          value={headerValue}
          onChange={(e) => setHeaderValue(e.target.value)}
          placeholder="鉴权 Token 值"
          style={{ background: '#ffffff', color: '#0f172a', border: '1px solid #cbd5e1', borderRadius: 6, padding: '6px 8px' }}
        />
      </div>

      <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
        <button
          type="button"
          className="btn-sm"
          data-testid="agent-staging-auth-submit-btn"
          disabled={saving || busy || !baseUrl.trim()}
          onClick={() => void handleSubmit()}
        >
          {saving ? '保存并试跑中...' : '保存并继续试跑'}
        </button>
      </div>
    </section>
  );
};
