import { useEffect, useState } from 'react';
import { Check, Search, X } from 'lucide-react';
import type { A2UIField, A2UIOption, RemoteOptionFetcher } from '../../../api/bizSessionTypes';

export interface RemoteSelectWidgetProps {
  field: A2UIField;
  value: unknown;
  onChange: (nextValue: string | string[]) => void;
  disabled?: boolean;
  onSearchRemote?: RemoteOptionFetcher;
  debounceMs?: number;
}

const DEFAULT_VALUE_SETS: Record<string, A2UIOption[]> = {
  'mall.product_tags': [
    { value: 'spring_new', label: '春季新品' },
    { value: 'hot_sale', label: '爆款推荐' },
    { value: 'member_exclusive', label: '会员专享' },
    { value: 'flash_deal', label: '限时秒杀' },
  ],
};

function getSelectedList(value: unknown, multiple: boolean): string[] {
  if (multiple) return Array.isArray(value) ? value.map(String) : [];
  return typeof value === 'string' && value ? [value] : [];
}

function fallbackSearch(field: A2UIField, query: string): A2UIOption[] {
  const source = field.options?.length ? field.options : (DEFAULT_VALUE_SETS[field.value_set ?? ''] ?? []);
  const q = query.trim().toLowerCase();
  return q ? source.filter((o) => o.label.toLowerCase().includes(q) || o.value.toLowerCase().includes(q)) : source;
}

function useRemoteSearch(field: A2UIField, query: string, debounceMs: number, onSearchRemote?: RemoteOptionFetcher) {
  const [loading, setLoading] = useState(false);
  const [options, setOptions] = useState<A2UIOption[]>(() => fallbackSearch(field, ''));
  const [labels, setLabels] = useState<Record<string, string>>(() =>
    Object.fromEntries(fallbackSearch(field, '').map((o) => [o.value, o.label])),
  );

  useEffect(() => {
    let active = true;
    const run = async () => {
      if (!onSearchRemote) {
        setOptions(fallbackSearch(field, query));
        return;
      }
      setLoading(true);
      try {
        const res = await onSearchRemote(field.value_set ?? field.name, query);
        if (!active) return;
        setOptions(res);
        setLabels((prev) => ({ ...prev, ...Object.fromEntries(res.map((o) => [o.value, o.label])) }));
      } finally {
        if (active) setLoading(false);
      }
    };
    const timer = setTimeout(() => void run(), debounceMs);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [debounceMs, field, onSearchRemote, query]);

  return { loading, options, labels };
}

export function RemoteSelectWidget({
  field,
  value,
  onChange,
  disabled,
  onSearchRemote,
  debounceMs = 250,
}: RemoteSelectWidgetProps) {
  const multiple = field.multiple ?? field.type === 'array';
  const selected = getSelectedList(value, multiple);
  const [query, setQuery] = useState('');
  const { loading, options, labels } = useRemoteSearch(field, query, debounceMs, onSearchRemote);

  const toggleOption = (optValue: string) => {
    if (!multiple) {
      onChange(selected[0] === optValue ? '' : optValue);
      return;
    }
    onChange(selected.includes(optValue) ? selected.filter((v) => v !== optValue) : [...selected, optValue]);
  };

  return (
    <div className="a2ui-remote-select">
      {selected.length > 0 && (
        <div className="a2ui-chip-row">
          {selected.map((val) => {
            const label = labels[val] ?? val;
            return (
              <span key={val} className="a2ui-chip">
                {label}
                {!disabled && (
                  <button type="button" aria-label={`移除 ${label}`} onClick={() => toggleOption(val)}>
                    <X size={12} />
                  </button>
                )}
              </span>
            );
          })}
        </div>
      )}
      <div className="a2ui-search-input">
        <Search size={14} aria-hidden="true" />
        <input
          type="text"
          placeholder={`搜索${field.label}...`}
          disabled={disabled}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </div>
      <div className="a2ui-remote-options">
        {loading ? (
          <div className="a2ui-empty-hint">搜索中...</div>
        ) : options.length === 0 ? (
          <div className="a2ui-empty-hint">暂无匹配项</div>
        ) : (
          options.map((opt) => {
            const checked = selected.includes(opt.value);
            return (
              <button
                key={opt.value}
                type="button"
                className={`a2ui-remote-option${checked ? ' is-selected' : ''}`}
                disabled={disabled}
                onClick={() => toggleOption(opt.value)}
              >
                <span>{opt.label}</span>
                {checked && <Check size={14} aria-hidden="true" />}
              </button>
            );
          })
        )}
      </div>
    </div>
  );
}
