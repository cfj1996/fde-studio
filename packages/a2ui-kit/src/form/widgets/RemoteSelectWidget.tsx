import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { A2UIField, ValueSetItem, ValueSetQueryParams, ValueSetQueryResult } from '../../types';

export interface RemoteSelectWidgetProps {
  field: A2UIField;
  value: unknown;
  sectionValues?: Record<string, unknown>;
  disabled?: boolean;
  onChange: (value: unknown, immediate?: boolean) => void;
  onQueryValueSet?: (params: ValueSetQueryParams) => Promise<ValueSetQueryResult>;
}

function normalizeSelected(value: unknown, multiple: boolean): string[] {
  if (multiple) {
    return Array.isArray(value) ? value.map(String).filter(Boolean) : [];
  }
  if (value === undefined || value === null || value === '') return [];
  return [String(value)];
}

export const RemoteSelectWidget: React.FC<RemoteSelectWidgetProps> = ({
  field,
  value,
  sectionValues,
  disabled = false,
  onChange,
  onQueryValueSet,
}) => {
  const isDisabled = disabled || field.disabled || field.read_only;
  const multiple = Boolean(field.multiple || field.type === 'array');
  const valueSetId = field.value_set ?? '';
  const selectedIds = useMemo(() => normalizeSelected(value, multiple), [value, multiple]);

  const [query, setQuery] = useState('');
  const [page, setPage] = useState(1);
  const [items, setItems] = useState<ValueSetItem[]>([]);
  const [resolvedLabels, setResolvedLabels] = useState<Record<string, string>>({});
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const reqSeqRef = useRef(0);

  const depsKey = useMemo(() => {
    const deps: Record<string, string> = {};
    for (const dep of field.depends_on ?? []) {
      const v = sectionValues?.[dep];
      if (v !== undefined && v !== null && String(v) !== '') {
        deps[dep] = String(v);
      }
    }
    return JSON.stringify(deps);
  }, [field.depends_on, sectionValues]);

  // Resolve labels for pre-selected IDs via server `ids[]` query.
  useEffect(() => {
    if (!onQueryValueSet || !valueSetId || selectedIds.length === 0) return;
    const missing = selectedIds.filter((id) => !resolvedLabels[id]);
    if (missing.length === 0) return;
    let cancelled = false;
    onQueryValueSet({ valueSetId, ids: missing })
      .then((res) => {
        if (cancelled) return;
        setResolvedLabels((prev) => {
          const next = { ...prev };
          for (const it of res.items ?? []) {
            next[it.value] = it.label;
          }
          return next;
        });
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [onQueryValueSet, valueSetId, selectedIds, resolvedLabels]);

  const fetchOptions = async (searchText: string, nextPage: number, append: boolean) => {
    if (!onQueryValueSet || !valueSetId) {
      setError('未连接实时远程数据源（value_set 查询接口不可用）');
      return;
    }
    const seq = ++reqSeqRef.current;
    setLoading(true);
    setError(null);
    try {
      const deps = JSON.parse(depsKey) as Record<string, string>;
      const res = await onQueryValueSet({
        valueSetId,
        q: searchText.trim() || undefined,
        deps: Object.keys(deps).length > 0 ? deps : undefined,
        page: nextPage,
        pageSize: 20,
      });
      if (seq !== reqSeqRef.current) return;
      const fetched = res.items ?? [];
      setItems((prev) => (append ? [...prev, ...fetched] : fetched));
      setHasMore(Boolean(res.has_more));
      setPage(nextPage);
      setResolvedLabels((prev) => {
        const next = { ...prev };
        for (const it of fetched) next[it.value] = it.label;
        return next;
      });
    } catch (err) {
      if (seq !== reqSeqRef.current) return;
      setError(err instanceof Error ? err.message : '加载远程选项失败');
    } finally {
      if (seq === reqSeqRef.current) setLoading(false);
    }
  };

  useEffect(() => {
    if (!open) return;
    const handle = setTimeout(() => {
      void fetchOptions(query, 1, false);
    }, 150);
    return () => clearTimeout(handle);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, query, depsKey]);

  const toggleSelect = (item: ValueSetItem) => {
    setResolvedLabels((prev) => ({ ...prev, [item.value]: item.label }));
    if (multiple) {
      const exists = selectedIds.includes(item.value);
      const next = exists
        ? selectedIds.filter((id) => id !== item.value)
        : [...selectedIds, item.value];
      onChange(next, true);
    } else {
      onChange(item.value, true);
      setOpen(false);
    }
  };

  return (
    <div className="a2ui-remote-select" data-testid={`a2ui-remote-select-${field.name}`}>
      {selectedIds.length > 0 && (
        <div className="a2ui-selected-chips">
          {selectedIds.map((id) => (
            <span key={id} className="a2ui-tag-chip">
              {resolvedLabels[id] ?? id}
              {!isDisabled && (
                <button
                  type="button"
                  className="a2ui-tag-remove"
                  aria-label={`清除 ${resolvedLabels[id] ?? id}`}
                  onClick={() =>
                    onChange(multiple ? selectedIds.filter((x) => x !== id) : '', true)
                  }
                >
                  ×
                </button>
              )}
            </span>
          ))}
        </div>
      )}

      <div className="a2ui-remote-search-row">
        <input
          type="text"
          className="a2ui-input"
          aria-label={`搜索${field.label}`}
          placeholder={field.placeholder ?? `输入关键字搜索${field.label}`}
          value={query}
          disabled={isDisabled}
          onFocus={() => setOpen(true)}
          onChange={(e) => {
            setQuery(e.target.value);
            setOpen(true);
          }}
        />
        <button
          type="button"
          className="a2ui-btn-secondary"
          disabled={isDisabled}
          onClick={() => {
            setOpen(true);
            void fetchOptions(query, 1, false);
          }}
        >
          搜索
        </button>
      </div>

      {error && (
        <div className="a2ui-inline-error" role="alert">
          {error}
        </div>
      )}

      {open && !isDisabled && (
        <div className="a2ui-dropdown-list" role="listbox" aria-label={field.label}>
          {loading && items.length === 0 && <div className="a2ui-empty-hint">加载中…</div>}
          {!loading && items.length === 0 && !error && (
            <div className="a2ui-empty-hint">未找到匹配选项</div>
          )}
          {items.map((item) => {
            const active = selectedIds.includes(item.value);
            return (
              <button
                key={item.value}
                type="button"
                role="option"
                aria-selected={active}
                className={`a2ui-dropdown-option${active ? ' is-selected' : ''}`}
                onClick={() => toggleSelect(item)}
              >
                <span>{item.label}</span>
                <span className="a2ui-option-meta">{item.path ?? item.value}</span>
              </button>
            );
          })}
          {hasMore && (
            <button
              type="button"
              className="a2ui-btn-link"
              disabled={loading}
              onClick={() => void fetchOptions(query, page + 1, true)}
            >
              {loading ? '加载中…' : '加载更多'}
            </button>
          )}
        </div>
      )}
    </div>
  );
};
