import { RotateCcw, Search } from 'lucide-react';
import { useI18n } from '../i18n';

export interface FilterOption {
  label: string;
  value: string;
}

export interface FilterFacet {
  id: string;
  label: string;
  options: FilterOption[];
  value: string;
}

export interface FilterBarProps {
  searchQuery: string;
  searchPlaceholder?: string;
  onSearchChange: (query: string) => void;
  facets?: FilterFacet[];
  onFacetChange?: (facetId: string, value: string) => void;
  onReset?: () => void;
}

export function FilterBar({
  searchQuery,
  searchPlaceholder,
  onSearchChange,
  facets = [],
  onFacetChange,
  onReset,
}: FilterBarProps) {
  const { t } = useI18n();
  const resolvedPlaceholder = searchPlaceholder ?? t('filterBar.defaultPlaceholder');
  const hasFilters = Boolean(searchQuery) || facets.some((f) => f.value !== '' && f.value !== 'all');

  return (
    <div className="fde-card" style={{ padding: 10 }}>
      <div className="fde-row" style={{ width: '100%' }}>
        <div style={{ position: 'relative', flex: '1 1 220px', minWidth: 180 }}>
          <Search
            size={14}
            style={{
              position: 'absolute',
              left: 10,
              top: '50%',
              transform: 'translateY(-50%)',
              color: 'var(--fde-text-muted)',
              pointerEvents: 'none',
            }}
          />
          <input
            type="search"
            className="fde-input"
            style={{ paddingLeft: 30 }}
            aria-label={resolvedPlaceholder}
            placeholder={resolvedPlaceholder}
            value={searchQuery}
            onChange={(e) => onSearchChange(e.target.value)}
          />
        </div>

        {facets.map((facet) => (
          <label
            key={facet.id}
            style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12, color: 'var(--fde-text-secondary)' }}
          >
            <span>{facet.label}</span>
            <select
              className="fde-select"
              style={{ width: 'auto', minWidth: 120 }}
              aria-label={facet.label}
              value={facet.value}
              onChange={(e) => onFacetChange?.(facet.id, e.target.value)}
            >
              {facet.options.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </select>
          </label>
        ))}

        {onReset && hasFilters && (
          <button type="button" className="fde-btn fde-btn-ghost fde-btn-sm" onClick={onReset}>
            <RotateCcw size={13} />
            {t('common.reset')}
          </button>
        )}
      </div>
    </div>
  );
}
