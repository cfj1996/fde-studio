import { ArrowRight } from 'lucide-react';
import type { DataModel } from '../types/a2ui';
import { useI18n } from '../i18n';
import { Badge } from './Badge';
import { EmptyState } from './EmptyState';

export interface DiffEntry {
  path: string;
  kind: 'added' | 'removed' | 'modified';
  before: unknown;
  after: unknown;
}

function getStableEntityId(item: unknown): string | null {
  if (!item || typeof item !== 'object' || Array.isArray(item)) return null;
  const rec = item as Record<string, unknown>;
  const id = rec.skuId ?? rec.slotId ?? rec.assetId ?? rec.id;
  return typeof id === 'string' && id.length > 0 ? id : null;
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
}

function isEqual(a: unknown, b: unknown): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

/**
 * Computes semantic structured diffs between baseSnapshot and draftState,
 * pairing array entries by stable semantic ID (skuId/slotId/assetId/id) rather than array index.
 */
export function computeStructuredDiff(
  baseSnapshot: DataModel | undefined,
  draftState: DataModel | undefined,
  prefix = '',
): DiffEntry[] {
  const base = baseSnapshot ?? {};
  const draft = draftState ?? {};
  const entries: DiffEntry[] = [];
  const allKeys = new Set([...Object.keys(base), ...Object.keys(draft)]);

  for (const key of allKeys) {
    const path = prefix ? `${prefix}.${key}` : key;
    const before = base[key];
    const after = draft[key];

    if (isEqual(before, after)) continue;

    if (before === undefined) {
      entries.push({ path, kind: 'added', before, after });
      continue;
    }
    if (after === undefined) {
      entries.push({ path, kind: 'removed', before, after });
      continue;
    }

    if (Array.isArray(before) && Array.isArray(after)) {
      const beforeKeyed = before.every((item) => getStableEntityId(item) !== null);
      const afterKeyed = after.every((item) => getStableEntityId(item) !== null);

      if (beforeKeyed && afterKeyed && (before.length > 0 || after.length > 0)) {
        const beforeMap = new Map<string, Record<string, unknown>>();
        const afterMap = new Map<string, Record<string, unknown>>();
        for (const item of before) {
          beforeMap.set(getStableEntityId(item)!, item as Record<string, unknown>);
        }
        for (const item of after) {
          afterMap.set(getStableEntityId(item)!, item as Record<string, unknown>);
        }

        const ids = new Set([...beforeMap.keys(), ...afterMap.keys()]);
        for (const id of ids) {
          const bItem = beforeMap.get(id);
          const aItem = afterMap.get(id);
          const itemPath = `${path}[${id}]`;
          if (!bItem && aItem) {
            entries.push({ path: itemPath, kind: 'added', before: undefined, after: aItem });
          } else if (bItem && !aItem) {
            entries.push({ path: itemPath, kind: 'removed', before: bItem, after: undefined });
          } else if (bItem && aItem && !isEqual(bItem, aItem)) {
            entries.push(...computeStructuredDiff(bItem, aItem, itemPath));
          }
        }
        continue;
      }

      entries.push({ path, kind: 'modified', before, after });
      continue;
    }

    if (isPlainObject(before) && isPlainObject(after)) {
      entries.push(...computeStructuredDiff(before, after, path));
      continue;
    }

    entries.push({ path, kind: 'modified', before, after });
  }

  return entries;
}

function formatDiffValue(val: unknown): string {
  if (val === undefined) return '—';
  if (val === null) return 'null';
  if (typeof val === 'string') return val;
  if (typeof val === 'number' || typeof val === 'boolean') return String(val);
  return JSON.stringify(val);
}

export interface DiffViewerProps {
  baseSnapshot: DataModel;
  draftState: DataModel;
  title?: string;
  compact?: boolean;
}

export function DiffViewer({
  baseSnapshot,
  draftState,
  title,
  compact = false,
}: DiffViewerProps) {
  const { t } = useI18n();
  const diffs = computeStructuredDiff(baseSnapshot, draftState);

  if (diffs.length === 0) {
    return (
      <EmptyState
        title={t('diffViewer.emptyTitle')}
        description={t('diffViewer.emptyDesc')}
      />
    );
  }

  const addedCount = diffs.filter((d) => d.kind === 'added').length;
  const modifiedCount = diffs.filter((d) => d.kind === 'modified').length;
  const removedCount = diffs.filter((d) => d.kind === 'removed').length;

  return (
    <div className="fde-card" data-testid="diff-viewer" style={compact ? { padding: 12 } : undefined}>
      <div className="fde-card-header">
        <div className="fde-row">
          <h4 className="fde-card-title">{title ?? t('diffViewer.defaultTitle')}</h4>
          <Badge tone="info">{t('diffViewer.changesCount', { count: diffs.length })}</Badge>
        </div>
        <div className="fde-row">
          {modifiedCount > 0 && <Badge tone="warning">{t('diffViewer.modifiedCount', { count: modifiedCount })}</Badge>}
          {addedCount > 0 && <Badge tone="success">{t('diffViewer.addedCount', { count: addedCount })}</Badge>}
          {removedCount > 0 && <Badge tone="danger">{t('diffViewer.removedCount', { count: removedCount })}</Badge>}
        </div>
      </div>

      <div className="fde-table-wrap">
        <table className="fde-table">
          <thead>
            <tr>
              <th>{t('diffViewer.colPath')}</th>
              <th>{t('diffViewer.colKind')}</th>
              <th>{t('diffViewer.colBefore')}</th>
              <th aria-hidden="true" />
              <th>{t('diffViewer.colAfter')}</th>
            </tr>
          </thead>
          <tbody>
            {diffs.map((entry) => (
              <tr key={entry.path} data-diff-kind={entry.kind}>
                <td className="fde-mono">{entry.path}</td>
                <td>
                  <Badge
                    tone={
                      entry.kind === 'added'
                        ? 'success'
                        : entry.kind === 'removed'
                          ? 'danger'
                          : 'warning'
                    }
                  >
                    {t(`diffViewer.kind.${entry.kind}`)}
                  </Badge>
                </td>
                <td
                  className="fde-mono"
                  style={{
                    color: entry.kind === 'removed' || entry.kind === 'modified' ? 'var(--fde-danger)' : 'var(--fde-text-muted)',
                    textDecoration: entry.kind === 'removed' ? 'line-through' : 'none',
                  }}
                >
                  {formatDiffValue(entry.before)}
                </td>
                <td style={{ color: 'var(--fde-text-muted)', textAlign: 'center', width: 24 }}>
                  <ArrowRight size={13} />
                </td>
                <td
                  className="fde-mono"
                  style={{
                    color: entry.kind === 'added' || entry.kind === 'modified' ? 'var(--fde-success)' : 'var(--fde-text-muted)',
                    fontWeight: 600,
                  }}
                >
                  {formatDiffValue(entry.after)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
