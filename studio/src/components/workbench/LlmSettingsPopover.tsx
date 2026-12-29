import React, { useEffect, useState } from 'react';
import type {
  LocalLlmMode,
  LocalLlmSettingsInput,
  LocalLlmSettingsView,
} from '../../types/workbench/agentChat';

export interface LlmSettingsPopoverProps {
  settings: LocalLlmSettingsView | null;
  onSave: (input: LocalLlmSettingsInput) => Promise<LocalLlmSettingsView>;
}

const MODE_LABELS: Record<LocalLlmMode, string> = {
  hub_gateway: 'Hub 网关',
  openai_compatible: 'OpenAI 兼容 API',
  ollama_local: '本地 Ollama',
  deterministic_only: '离线智能兜底',
};

/**
 * Compact TopBar LLM Settings Popover (Agent-First Studio):
 * Persists model settings strictly in local `.fde-local.json` (NEVER Git).
 */
export const LlmSettingsPopover: React.FC<LlmSettingsPopoverProps> = ({
  settings,
  onSave,
}) => {
  const [open, setOpen] = useState(false);
  const [mode, setMode] = useState<LocalLlmMode>(settings?.mode ?? 'deterministic_only');
  const [baseUrl, setBaseUrl] = useState(settings?.baseUrl ?? '');
  const [model, setModel] = useState(settings?.model ?? '');
  const [apiKey, setApiKey] = useState('');
  const [thinkingLevel, setThinkingLevel] = useState(settings?.thinkingLevel ?? 'medium');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!settings) return;
    setMode(settings.mode);
    setBaseUrl(settings.baseUrl ?? '');
    setModel(settings.model ?? '');
    setThinkingLevel(settings.thinkingLevel || 'medium');
  }, [settings]);

  const handleSave = async () => {
    setSaving(true);
    try {
      await onSave({
        mode,
        baseUrl: baseUrl.trim() || undefined,
        model: model.trim() || undefined,
        apiKey: apiKey.trim() || undefined,
        thinkingLevel,
      });
      setApiKey('');
      setOpen(false);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div style={{ position: 'relative' }} data-testid="llm-settings-control">
      <button
        type="button"
        className="btn-secondary btn-sm"
        data-testid="llm-settings-btn"
        onClick={() => setOpen((v) => !v)}
        style={{ fontSize: 12 }}
      >
        🤖 {MODE_LABELS[settings?.mode ?? mode]}
      </button>

      {open && (
        <div
          role="dialog"
          aria-label="模型设置"
          data-testid="llm-settings-popover"
          style={{
            position: 'absolute',
            top: 'calc(100% + 6px)',
            right: 0,
            zIndex: 55,
            width: 340,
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
            <strong>🤖 Agent 模型设置</strong>
            <button type="button" className="btn-secondary btn-sm" onClick={() => setOpen(false)}>
              关闭
            </button>
          </div>
          <div
            style={{
              background: '#fffbeb',
              border: '1px solid #fde68a',
              color: '#92400e',
              borderRadius: 6,
              padding: '5px 8px',
              fontSize: 11,
            }}
          >
            🔒 仅存本机（.fde-local.json），绝不写入 Git。
          </div>

          <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
            <span>推理后端</span>
            <select
              data-testid="llm-mode-select"
              value={mode}
              onChange={(e) => setMode(e.target.value as LocalLlmMode)}
            >
              <option value="deterministic_only">离线智能兜底（免 Key 即用）</option>
              <option value="hub_gateway">Hub 企业统一网关</option>
              <option value="openai_compatible">OpenAI 兼容 API</option>
              <option value="ollama_local">本地 Ollama</option>
            </select>
          </label>

          {mode !== 'deterministic_only' && (
            <>
              <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
                <span>接口地址 (Base URL)</span>
                <input
                  data-testid="llm-baseurl-input"
                  value={baseUrl}
                  onChange={(e) => setBaseUrl(e.target.value)}
                  placeholder={mode === 'ollama_local' ? 'http://127.0.0.1:11434' : 'https://api.openai.com/v1'}
                />
              </label>
              <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
                <span>模型名称</span>
                <input
                  data-testid="llm-model-input"
                  value={model}
                  onChange={(e) => setModel(e.target.value)}
                  placeholder="如 gpt-4o-mini / qwen2.5-coder:14b"
                />
              </label>
              {mode !== 'ollama_local' && (
                <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
                  <span>
                    API Key {settings?.hasApiKey ? `(${settings.apiKeyMasked ?? '已配置'})` : ''}
                  </span>
                  <input
                    type="password"
                    data-testid="llm-apikey-input"
                    value={apiKey}
                    onChange={(e) => setApiKey(e.target.value)}
                    placeholder={settings?.hasApiKey ? '留空保持当前密钥' : '粘贴 API Key'}
                  />
                </label>
              )}
            </>
          )}

          <label style={{ display: 'flex', flexDirection: 'column', gap: 3 }}>
            <span>思考深度</span>
            <select value={thinkingLevel} onChange={(e) => setThinkingLevel(e.target.value)}>
              <option value="low">快速 (low)</option>
              <option value="medium">均衡 (medium)</option>
              <option value="high">深度 (high)</option>
            </select>
          </label>

          <div style={{ display: 'flex', justifyContent: 'flex-end', marginTop: 4 }}>
            <button
              type="button"
              className="btn-sm"
              data-testid="llm-settings-save-btn"
              disabled={saving}
              onClick={() => void handleSave()}
            >
              {saving ? '保存中...' : '保存本机模型配置'}
            </button>
          </div>
        </div>
      )}
    </div>
  );
};
