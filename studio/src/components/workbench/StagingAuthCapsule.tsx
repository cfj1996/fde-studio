import React, { useState } from 'react';
import type { StagingAuthProfile } from '../../types/workbench/enrollment';
import { extractPrimaryAuth, StagingAuthPopover } from './StagingAuthPopover';

export interface StagingAuthCapsuleProps {
  packDir: string;
  profile: StagingAuthProfile | null;
  onSaveProfile: (profile: StagingAuthProfile) => Promise<StagingAuthProfile>;
}

/**
 * TopBar Staging Auth Capsule pill (Spec 008):
 * Displays staging env, auth status, and "仅存本机，不入 Git" badge; opens StagingAuthPopover.
 */
export const StagingAuthCapsule: React.FC<StagingAuthCapsuleProps> = ({
  profile,
  onSaveProfile,
}) => {
  const [open, setOpen] = useState(false);
  const info = extractPrimaryAuth(profile);
  const env = profile?.env ?? 'staging';
  const hasAuth = Boolean(info.authHeaderValue || info.cookieHeader || info.baseUrl);

  return (
    <div style={{ position: 'relative' }} data-testid="staging-auth-capsule">
      <button
        type="button"
        data-testid="staging-auth-capsule-btn"
        onClick={() => setOpen((v) => !v)}
        style={{
          display: 'inline-flex',
          alignItems: 'center',
          gap: 6,
          padding: '4px 10px',
          borderRadius: 999,
          border: hasAuth ? '1px solid #86efac' : '1px solid #cbd5e1',
          background: hasAuth ? '#f0fdf4' : '#f8fafc',
          color: hasAuth ? '#15803d' : '#334155',
          fontSize: 12,
          cursor: 'pointer',
        }}
      >
        <span>
          测试站: <strong>{env}</strong> {hasAuth ? '✅ 已配置鉴权' : '未配置鉴权'}
        </span>
        <span
          style={{
            fontSize: 10.5,
            background: '#ffffff',
            border: '1px solid #e2e8f0',
            borderRadius: 999,
            padding: '0 6px',
            color: '#475569',
          }}
        >
          仅存本机，不入 Git
        </span>
      </button>

      {open && (
        <StagingAuthPopover
          profile={profile}
          onSaveProfile={onSaveProfile}
          onClose={() => setOpen(false)}
        />
      )}
    </div>
  );
};
