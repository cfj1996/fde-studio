import React from 'react';
import type { EditorPreset } from '../../../types/workbench';
import { useI18n } from '../../../i18n';

export interface ProjectSettingsModalProps {
  open: boolean;
  namespace: string;
  preferredEditor: EditorPreset;
  onChangePreferredEditor: (editor: EditorPreset) => void;
  onOpenSources: () => void;
  onOpenMcp: () => void;
  onOpenOverrides: () => void;
  onOpenRecognitionSettings: () => void;
  onClose: () => void;
}

const EDITOR_OPTIONS: Array<{ value: EditorPreset; label: string }> = [
  { value: 'vscode', label: 'VS Code (code -g)' },
  { value: 'cursor', label: 'Cursor (cursor -g)' },
  { value: 'jetbrains', label: 'JetBrains IDE' },
  { value: 'system', label: '系统默认打开方式' },
];

export const ProjectSettingsModal: React.FC<ProjectSettingsModalProps> = ({
  open,
  namespace,
  preferredEditor,
  onChangePreferredEditor,
  onOpenSources,
  onOpenMcp,
  onOpenOverrides,
  onOpenRecognitionSettings,
  onClose,
}) => {
  const { t } = useI18n();
  if (!open) return null;

  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label={t('ide.cmd.settings')}
      data-testid="project-settings-modal"
      onClick={onClose}
    >
      <div className="modal-panel" style={{ maxWidth: 460 }} onClick={(e) => e.stopPropagation()}>
        <div className="inline-header">
          <strong>⚙ {t('ide.cmd.settings')}</strong>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            ×
          </button>
        </div>

        <div className="small muted mono">
          {t('ide.namespaceLabel')}: {namespace}
        </div>

        <label style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          <span className="small" style={{ fontWeight: 600 }}>
            {t('ide.cmd.editorPref')}
          </span>
          <select
            data-testid="settings-editor-select"
            value={preferredEditor}
            onChange={(e) => onChangePreferredEditor(e.target.value as EditorPreset)}
          >
            {EDITOR_OPTIONS.map((opt) => (
              <option key={opt.value} value={opt.value}>
                {opt.label}
              </option>
            ))}
          </select>
        </label>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 6, marginTop: 8 }}>
          <button
            type="button"
            className="btn-secondary"
            data-testid="settings-open-sources"
            style={{ textAlign: 'left' }}
            onClick={() => {
              onClose();
              onOpenSources();
            }}
          >
            📂 {t('ide.cmd.sources')}
          </button>
          <button
            type="button"
            className="btn-secondary"
            data-testid="settings-open-mcp"
            style={{ textAlign: 'left' }}
            onClick={() => {
              onClose();
              onOpenMcp();
            }}
          >
            🔌 {t('ide.cmd.mcp')}
          </button>
          <button
            type="button"
            className="btn-secondary"
            data-testid="settings-open-overrides"
            style={{ textAlign: 'left' }}
            onClick={() => {
              onClose();
              onOpenOverrides();
            }}
          >
            🛠 {t('ide.cmd.localOverrides')}
          </button>
          <button
            type="button"
            className="btn-secondary"
            data-testid="settings-open-recognition"
            style={{ textAlign: 'left' }}
            onClick={() => {
              onClose();
              onOpenRecognitionSettings();
            }}
          >
            🧭 {t('ide.cmd.recognition')}
          </button>
        </div>
      </div>
    </div>
  );
};
