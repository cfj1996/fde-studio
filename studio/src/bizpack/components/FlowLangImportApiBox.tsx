import { useState } from 'react';
import { importFlowLangAPI } from '../flowLangClient';
import type { FlowLangImportAPIResponse } from '../flowLangTypes';

export interface FlowLangImportApiBoxProps {
  onImported: (moduleName: string, apiSource: string, res: FlowLangImportAPIResponse) => void;
  onCancel: () => void;
  onImportApi?: typeof importFlowLangAPI;
}

export function FlowLangImportApiBox({
  onImported,
  onCancel,
  onImportApi = importFlowLangAPI,
}: FlowLangImportApiBoxProps) {
  const [format, setFormat] = useState<'auto' | 'openapi' | 'har' | 'curl'>('auto');
  const [moduleName, setModuleName] = useState('imported');
  const [rawContent, setRawContent] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function handleRunImport() {
    setError('');
    if (!rawContent.trim()) {
      setError('请粘贴 OpenAPI JSON/YAML、HAR 或 curl 命令');
      return;
    }
    const cleanModule = moduleName.trim().replace(/[^a-zA-Z0-9_-]/g, '') || 'imported';
    setBusy(true);
    try {
      const res = await onImportApi(format, rawContent, cleanModule);
      if (!res.ok || !res.api_source) {
        setError(res.error || '未能生成有效的 .api 接口契约');
        return;
      }
      onImported(cleanModule, res.api_source, res);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div
      data-testid="flowlang-import-api-box"
      className="sub-card small"
      style={{ display: 'flex', flexDirection: 'column', gap: 8 }}
    >
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <strong>导入 OpenAPI / HAR / curl → .api</strong>
        <button type="button" className="btn-ghost btn-sm" onClick={onCancel}>收起</button>
      </div>
      <div style={{ display: 'grid', gridTemplateColumns: '120px 1fr', gap: 8 }}>
        <select
          aria-label="导入格式"
          value={format}
          onChange={(e) => setFormat(e.target.value as 'auto' | 'openapi' | 'har' | 'curl')}
        >
          <option value="auto">自动识别</option>
          <option value="openapi">OpenAPI</option>
          <option value="har">HAR</option>
          <option value="curl">curl</option>
        </select>
        <input
          type="text"
          aria-label="目标模块名"
          placeholder="模块名（生成 apis/<module>.api）"
          value={moduleName}
          onChange={(e) => setModuleName(e.target.value)}
          className="mono"
        />
      </div>
      <textarea
        aria-label="导入源内容"
        className="mono"
        rows={4}
        placeholder="粘贴 OpenAPI Spec / HAR JSON / curl 命令（认证头会自动剥离）"
        value={rawContent}
        onChange={(e) => setRawContent(e.target.value)}
        spellCheck={false}
        style={{ fontSize: 12, padding: 6 }}
      />
      {error && <div className="notice-danger small" role="alert">{error}</div>}
      <div className="button-strip">
        <button type="button" className="btn-sm" disabled={busy} onClick={() => void handleRunImport()}>
          {busy ? '转译中...' : '生成并载入 .api'}
        </button>
      </div>
    </div>
  );
}
