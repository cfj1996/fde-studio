import { ArrowRight, Compass } from 'lucide-react';
import type { SuggestedNextNode } from '../types/a2ui';
import { useI18n } from '../i18n';
import { Badge, Tag } from './Badge';

export interface NextNodesBannerProps {
  nodes: SuggestedNextNode[];
  onSelectNode?: (node: SuggestedNextNode) => void;
  title?: string;
  description?: string;
  emptyText?: string;
  disabled?: boolean;
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/**
 * Normalizes either camelCase UI objects or snake_case Hub MCP `suggested_next_nodes[]`
 * entries into a strongly typed `SuggestedNextNode`.
 */
export function normalizeSuggestedNextNode(raw: unknown): SuggestedNextNode | null {
  if (!isPlainRecord(raw)) return null;

  const capabilityId =
    typeof raw.capabilityId === 'string'
      ? raw.capabilityId.trim()
      : typeof raw.capability_id === 'string'
        ? raw.capability_id.trim()
        : '';

  if (!capabilityId) return null;

  const title =
    typeof raw.title === 'string' && raw.title.trim().length > 0 ? raw.title.trim() : capabilityId;

  const packId =
    typeof raw.packId === 'string'
      ? raw.packId
      : typeof raw.pack_id === 'string'
        ? raw.pack_id
        : undefined;

  const rawParams = isPlainRecord(raw.mappedParams)
    ? raw.mappedParams
    : isPlainRecord(raw.mapped_params)
      ? raw.mapped_params
      : undefined;

  const rawHints = Array.isArray(raw.intentHints)
    ? raw.intentHints
    : Array.isArray(raw.intent_hints)
      ? raw.intent_hints
      : undefined;
  const intentHints = rawHints?.filter((h): h is string => typeof h === 'string' && h.length > 0);

  const reason = typeof raw.reason === 'string' && raw.reason.length > 0 ? raw.reason : undefined;

  const preferenceWeight =
    typeof raw.preferenceWeight === 'number' && Number.isFinite(raw.preferenceWeight)
      ? raw.preferenceWeight
      : typeof raw.preference_weight === 'number' && Number.isFinite(raw.preference_weight)
        ? raw.preference_weight
        : undefined;

  const entityType =
    typeof raw.entityType === 'string'
      ? raw.entityType
      : typeof raw.entity_type === 'string'
        ? raw.entity_type
        : undefined;

  return {
    capabilityId,
    ...(packId ? { packId } : {}),
    title,
    ...(rawParams ? { mappedParams: rawParams } : {}),
    ...(intentHints && intentHints.length > 0 ? { intentHints } : {}),
    ...(reason ? { reason } : {}),
    ...(preferenceWeight !== undefined ? { preferenceWeight } : {}),
    ...(entityType ? { entityType } : {}),
  };
}

export function normalizeSuggestedNextNodes(rawList: unknown): SuggestedNextNode[] {
  if (!Array.isArray(rawList)) return [];
  const out: SuggestedNextNode[] = [];
  for (const item of rawList) {
    const normalized = normalizeSuggestedNextNode(item);
    if (normalized) out.push(normalized);
  }
  return out;
}

function formatParamValue(value: unknown): string {
  if (value === null) return 'null';
  if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') {
    return String(value);
  }
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

/**
 * Official A2UI Core Catalog component rendering permission-filtered, entity-linked
 * follow-up capabilities (`suggested_next_nodes[]`) with pre-mapped CEL parameters
 * for one-click handoff navigation (Spec §3.2, §5.1).
 */
export function NextNodesBanner({
  nodes,
  onSelectNode,
  title,
  description,
  emptyText,
  disabled = false,
}: NextNodesBannerProps) {
  const { t } = useI18n();
  const resolvedTitle = title ?? t('nextNodesBanner.defaultTitle');
  const resolvedEmpty = emptyText ?? t('nextNodesBanner.defaultEmpty');
  return (
    <section
      className="fde-card fde-stack"
      data-testid="next-nodes-banner"
      aria-label={resolvedTitle}
      style={{
        background: 'var(--fde-primary-soft)',
        borderColor: '#bfdbfe',
      }}
    >
      <div className="fde-row-between">
        <div className="fde-row">
          <Compass size={16} color="var(--fde-primary)" aria-hidden="true" />
          <div>
            <div style={{ fontWeight: 600, fontSize: 14, color: 'var(--fde-text)' }}>{resolvedTitle}</div>
            {description && <div className="fde-muted">{description}</div>}
          </div>
        </div>
        <Badge tone="info">{t('nextNodesBanner.readyCount', { count: nodes.length })}</Badge>
      </div>

      {nodes.length === 0 ? (
        <div className="fde-muted" style={{ fontSize: 12 }}>
          {resolvedEmpty}
        </div>
      ) : (
        <div className="fde-stack" style={{ gap: 8 }}>
          {nodes.map((node) => {
            const paramEntries = Object.entries(node.mappedParams ?? {});
            return (
              <button
                key={`${node.packId ?? 'local'}::${node.capabilityId}`}
                type="button"
                disabled={disabled}
                data-testid={`next-node-${node.capabilityId}`}
                onClick={() => onSelectNode?.(node)}
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 6,
                  width: '100%',
                  textAlign: 'left',
                  padding: '10px 12px',
                  borderRadius: 'var(--fde-radius-sm)',
                  border: '1px solid var(--fde-border-strong)',
                  background: 'var(--fde-surface)',
                  color: 'var(--fde-text)',
                  cursor: disabled ? 'not-allowed' : 'pointer',
                  opacity: disabled ? 0.6 : 1,
                }}
              >
                <div className="fde-row-between" style={{ width: '100%' }}>
                  <div className="fde-row">
                    <span style={{ fontWeight: 600, fontSize: 13 }}>{node.title}</span>
                    <span className="fde-mono fde-muted">{node.capabilityId}</span>
                    {node.packId && <Badge tone="purple">{node.packId}</Badge>}
                    {node.entityType && <Badge tone="neutral">{node.entityType}</Badge>}
                  </div>
                  <span
                    className="fde-row"
                    style={{
                      fontSize: 12,
                      fontWeight: 600,
                      color: 'var(--fde-primary)',
                      gap: 4,
                    }}
                  >
                    {t('common.open')}
                    <ArrowRight size={13} aria-hidden="true" />
                  </span>
                </div>

                {node.reason && (
                  <div className="fde-muted" style={{ fontSize: 12 }}>
                    {node.reason}
                  </div>
                )}

                {paramEntries.length > 0 && (
                  <div className="fde-row" style={{ gap: 6 }}>
                    {paramEntries.map(([key, val]) => (
                      <Tag key={key} tone="info">
                        <span className="fde-mono">
                          {key}={formatParamValue(val)}
                        </span>
                      </Tag>
                    ))}
                  </div>
                )}

                {node.intentHints && node.intentHints.length > 0 && (
                  <div className="fde-row" style={{ gap: 4 }}>
                    {node.intentHints.map((hint) => (
                      <Tag key={hint} tone="neutral">
                        #{hint}
                      </Tag>
                    ))}
                  </div>
                )}
              </button>
            );
          })}
        </div>
      )}
    </section>
  );
}
