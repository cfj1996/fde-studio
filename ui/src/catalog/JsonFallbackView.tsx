import { useState } from 'react';
import { Code2, List } from 'lucide-react';
import { useI18n } from '../i18n';
import { Badge } from './Badge';

export interface JsonFallbackViewProps {
  title?: string;
  reason?: string;
  data: unknown;
  defaultMode?: 'fields' | 'json';
}

function flattenEntries(data: unknown, prefix = ''): Array<{ path: string; value: string }> {
  if (data === null || data === undefined) {
    return [{ path: prefix || 'value', value: String(data) }];
  }
  if (typeof data !== 'object') {
    return [{ path: prefix || 'value', value: String(data) }];
  }
  if (Array.isArray(data)) {
    if (data.length === 0) return [{ path: prefix || 'items', value: '[]' }];
    return data.flatMap((item, idx) => {
      const stableKey =
        item && typeof item === 'object'
          ? ((item as Record<string, unknown>).skuId ??
              (item as Record<string, unknown>).slotId ??
              (item as Record<string, unknown>).assetId ??
              (item as Record<string, unknown>).id)
          : undefined;
      const keyLabel = stableKey ? `[${String(stableKey)}]` : `[${idx}]`;
      return flattenEntries(item, `${prefix}${keyLabel}`);
    });
  }
  const obj = data as Record<string, unknown>;
  const keys = Object.keys(obj);
  if (keys.length === 0) return [{ path: prefix || 'object', value: '{}' }];
  return keys.flatMap((key) => flattenEntries(obj[key], prefix ? `${prefix}.${key}` : key));
}

export function JsonFallbackView({
  title,
  reason,
  data,
  defaultMode = 'fields',
}: JsonFallbackViewProps) {
  const { t } = useI18n();
  const [mode, setMode] = useState<'fields' | 'json'>(defaultMode);
  const rows = flattenEntries(data);

  return (
    <div className="fde-card" data-testid="json-fallback-view">
      <div className="fde-card-header">
        <div>
          <div className="fde-row">
            <h4 className="fde-card-title">{title ?? t('jsonFallback.defaultTitle')}</h4>
            <Badge tone="warning">{t('common.fallback')}</Badge>
          </div>
          {reason && <div className="fde-muted" style={{ marginTop: 2 }}>{reason}</div>}
        </div>
        <div className="fde-row">
          <button
            type="button"
            className={`fde-btn fde-btn-sm ${mode === 'fields' ? 'fde-btn-primary' : ''}`}
            onClick={() => setMode('fields')}
          >
            <List size={12} />
            {t('jsonFallback.fields')}
          </button>
          <button
            type="button"
            className={`fde-btn fde-btn-sm ${mode === 'json' ? 'fde-btn-primary' : ''}`}
            onClick={() => setMode('json')}
          >
            <Code2 size={12} />
            {t('jsonFallback.json')}
          </button>
        </div>
      </div>

      {mode === 'fields' ? (
        <div className="fde-table-wrap">
          <table className="fde-table">
            <thead>
              <tr>
                <th>{t('jsonFallback.colPath')}</th>
                <th>{t('jsonFallback.colValue')}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.path}>
                  <td className="fde-mono">{row.path}</td>
                  <td className="fde-mono">{row.value}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <pre
          className="fde-mono"
          style={{
            margin: 0,
            padding: 12,
            background: 'var(--fde-surface-subtle)',
            borderRadius: 'var(--fde-radius-sm)',
            overflowX: 'auto',
            maxHeight: 320,
          }}
        >
          {JSON.stringify(data, null, 2)}
        </pre>
      )}
    </div>
  );
}
