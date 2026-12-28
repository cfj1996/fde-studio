import React, { useEffect, useState } from 'react';

export interface PermissionKeyFieldProps {
  permissionKey?: string;
  lockedFields: string[];
  readOnly?: boolean;
  onSave: (permissionKey: string) => Promise<{ permissionKey: string; lockedFields: string[] }>;
}

const VALID_KEY_RE = /^[A-Za-z0-9_.:-]{0,128}$/;

export const PermissionKeyField: React.FC<PermissionKeyFieldProps> = ({
  permissionKey,
  lockedFields,
  readOnly = false,
  onSave,
}) => {
  const [draft, setDraft] = useState(permissionKey ?? '');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const isLocked = lockedFields.includes('permissionKey');

  useEffect(() => {
    setDraft(permissionKey ?? '');
    setError(null);
  }, [permissionKey]);

  const handleSave = async () => {
    const trimmed = draft.trim();
    if (!VALID_KEY_RE.test(trimmed)) {
      setError('权限 Key 仅允许 [A-Za-z0-9_.:-]，长度不超过 128');
      return;
    }
    setError(null);
    setSaving(true);
    try {
      await onSave(trimmed);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <section className="sub-card" data-testid="permission-key-section" style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <strong>菜单权限 Key</strong>
        {isLocked && <span className="pill pill-warn">🔒 已锁定</span>}
      </div>
      <div style={{ display: 'flex', gap: 6 }}>
        <input
          type="text"
          className="mono"
          data-testid="permission-key-input"
          placeholder="如 marketing:coupon:view"
          disabled={readOnly || saving}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          style={{ flex: 1 }}
        />
        <button
          type="button"
          className="btn-secondary btn-sm"
          data-testid="permission-key-save-btn"
          disabled={readOnly || saving}
          onClick={() => void handleSave()}
        >
          {saving ? '保存…' : '保存'}
        </button>
      </div>
      {error && (
        <div className="notice-danger small" role="alert">
          {error}
        </div>
      )}
    </section>
  );
};
