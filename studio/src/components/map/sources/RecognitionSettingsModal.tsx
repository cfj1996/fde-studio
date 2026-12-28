import React, { useEffect, useState } from 'react';
import type { RecognitionSettings } from '../../../types/workbench';

export interface RecognitionSettingsModalProps {
  open: boolean;
  packDir: string;
  onClose: () => void;
  onLoad: (packDir: string) => Promise<RecognitionSettings>;
  onSave: (packDir: string, settings: RecognitionSettings) => Promise<RecognitionSettings>;
}

export const RecognitionSettingsModal: React.FC<RecognitionSettingsModalProps> = ({
  open,
  packDir,
  onClose,
  onLoad,
  onSave,
}) => {
  const [globsText, setGlobsText] = useState('');
  const [aliasesText, setAliasesText] = useState('');
  const [entriesText, setEntriesText] = useState('');
  const [langRulesJson, setLangRulesJson] = useState('[]');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [savedMsg, setSavedMsg] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setError(null);
    setSavedMsg(null);
    void onLoad(packDir)
      .then((s) => {
        setGlobsText((s.docExcludeGlobs ?? []).join('\n'));
        setAliasesText(
          Object.entries(s.aliases ?? {})
            .map(([k, v]) => `${k}=${v}`)
            .join('\n'),
        );
        setEntriesText((s.entryFiles ?? []).join('\n'));
        setLangRulesJson(JSON.stringify(s.langRules ?? [], null, 2));
      })
      .catch((e) => setError(e instanceof Error ? e.message : String(e)));
  }, [open, packDir, onLoad]);

  if (!open) return null;

  const handleSave = async () => {
    setError(null);
    setSavedMsg(null);
    setSaving(true);
    try {
      const aliases: Record<string, string> = {};
      for (const line of aliasesText.split('\n')) {
        const trimmed = line.trim();
        if (!trimmed || !trimmed.includes('=')) continue;
        const [k, ...rest] = trimmed.split('=');
        if (k.trim() && rest.join('=').trim()) {
          aliases[k.trim()] = rest.join('=').trim();
        }
      }
      const langRules = JSON.parse(langRulesJson || '[]');
      const next: RecognitionSettings = {
        langRules: Array.isArray(langRules) ? langRules : [],
        aliases,
        entryFiles: entriesText
          .split('\n')
          .map((s) => s.trim())
          .filter(Boolean),
        docExcludeGlobs: globsText
          .split('\n')
          .map((s) => s.trim())
          .filter(Boolean),
      };
      await onSave(packDir, next);
      setSavedMsg('已保存到 .fde/recognition.json');
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div
      className="ai-drawer-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="识别规则配置"
      data-testid="recognition-settings-modal"
      onClick={onClose}
    >
      <div
        className="card"
        style={{ width: 'min(560px, 94vw)', maxHeight: '88vh', overflowY: 'auto' }}
        onClick={(e) => e.stopPropagation()}
      >
        <div className="inline-header">
          <strong>识别规则配置（.fde/recognition.json）</strong>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            关闭
          </button>
        </div>

        <label>
          <span>排除的开发过程文档 Glob（每行一条）</span>
          <textarea
            rows={4}
            data-testid="settings-doc-exclude-input"
            value={globsText}
            onChange={(e) => setGlobsText(e.target.value)}
          />
        </label>

        <label className="top-gap">
          <span>路径别名映射（每行 `alias=相对路径`，如 `@=src`）</span>
          <textarea
            rows={3}
            data-testid="settings-aliases-input"
            value={aliasesText}
            onChange={(e) => setAliasesText(e.target.value)}
          />
        </label>

        <label className="top-gap">
          <span>入口文件覆盖（每行一条相对路径，如 `src/main.js`）</span>
          <textarea
            rows={2}
            data-testid="settings-entries-input"
            value={entriesText}
            onChange={(e) => setEntriesText(e.target.value)}
          />
        </label>

        <label className="top-gap">
          <span>自定义语言解析规则（JSON 数组）</span>
          <textarea
            rows={3}
            className="mono"
            data-testid="settings-lang-rules-input"
            value={langRulesJson}
            onChange={(e) => setLangRulesJson(e.target.value)}
          />
        </label>

        {error && (
          <div className="notice-danger top-gap" role="alert">
            {error}
          </div>
        )}
        {savedMsg && <div className="notice-ok top-gap">{savedMsg}</div>}

        <div className="button-strip top-gap" style={{ justifyContent: 'flex-end' }}>
          <button
            type="button"
            className="btn-primary btn-sm"
            data-testid="settings-save-btn"
            disabled={saving}
            onClick={() => void handleSave()}
          >
            {saving ? '保存中…' : '保存配置'}
          </button>
        </div>
      </div>
    </div>
  );
};
