import React, { useEffect, useState } from 'react';
import type { A2UIField, ValueSetItem, ValueSetQueryParams, ValueSetQueryResult } from '../../types';

export interface TreeSelectWidgetProps {
  field: A2UIField;
  value: unknown;
  disabled?: boolean;
  onChange: (value: unknown, immediate?: boolean) => void;
  onQueryValueSet?: (params: ValueSetQueryParams) => Promise<ValueSetQueryResult>;
}

export const TreeSelectWidget: React.FC<TreeSelectWidgetProps> = ({
  field,
  value,
  disabled = false,
  onChange,
  onQueryValueSet,
}) => {
  const isDisabled = disabled || field.disabled || field.read_only;
  const valueSetId = field.value_set ?? '';
  const selectedId = value === undefined || value === null ? '' : String(value);

  const [roots, setRoots] = useState<ValueSetItem[]>([]);
  const [childrenByParent, setChildrenByParent] = useState<Record<string, ValueSetItem[]>>({});
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [searchQuery, setSearchQuery] = useState('');
  const [searchResults, setSearchResults] = useState<ValueSetItem[] | null>(null);
  const [resolvedPath, setResolvedPath] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState(false);

  useEffect(() => {
    if (!onQueryValueSet || !valueSetId || !selectedId) return;
    let cancelled = false;
    onQueryValueSet({ valueSetId, ids: [selectedId] })
      .then((res) => {
        if (cancelled) return;
        const found = res.items?.[0];
        if (found) setResolvedPath(found.path ?? found.label);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [onQueryValueSet, valueSetId, selectedId]);

  const loadChildren = async (parentId?: string) => {
    if (!onQueryValueSet || !valueSetId) {
      setError('未连接实时树形数据源（value_set 查询接口不可用）');
      return;
    }
    setLoading(true);
    setError(null);
    try {
      const res = await onQueryValueSet({ valueSetId, parentId: parentId ?? '' });
      const list = res.items ?? [];
      if (!parentId) {
        setRoots(list);
      } else {
        setChildrenByParent((prev) => ({ ...prev, [parentId]: list }));
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载树节点失败');
    } finally {
      setLoading(false);
    }
  };

  const runPathSearch = async () => {
    const q = searchQuery.trim();
    if (!q) {
      setSearchResults(null);
      return;
    }
    if (!onQueryValueSet || !valueSetId) {
      setError('未连接实时树形数据源（value_set 查询接口不可用）');
      return;
    }
    setLoading(true);
    setError(null);
    try {
      const res = await onQueryValueSet({ valueSetId, q });
      setSearchResults(res.items ?? []);
    } catch (err) {
      setError(err instanceof Error ? err.message : '搜索树节点失败');
    } finally {
      setLoading(false);
    }
  };

  const toggleExpand = (node: ValueSetItem) => {
    const nextOpen = !expanded[node.value];
    setExpanded((prev) => ({ ...prev, [node.value]: nextOpen }));
    if (nextOpen && !childrenByParent[node.value]) {
      void loadChildren(node.value);
    }
  };

  const pickNode = (node: ValueSetItem) => {
    setResolvedPath(node.path ?? node.label);
    onChange(node.value, true);
    setOpen(false);
  };

  const renderNodes = (nodes: ValueSetItem[], depth = 0): React.ReactNode =>
    nodes.map((node) => {
      const isExp = Boolean(expanded[node.value]);
      const kids = childrenByParent[node.value] ?? [];
      const active = selectedId === node.value;
      return (
        <div key={node.value} className="a2ui-tree-node" style={{ paddingLeft: depth * 14 }}>
          <div className="a2ui-tree-node-row">
            {node.has_children ? (
              <button
                type="button"
                className="a2ui-tree-expand-btn"
                aria-label={`展开 ${node.label}`}
                onClick={() => toggleExpand(node)}
              >
                {isExp ? '▾' : '▸'}
              </button>
            ) : (
              <span className="a2ui-tree-leaf-dot">•</span>
            )}
            <button
              type="button"
              className={`a2ui-tree-label-btn${active ? ' is-selected' : ''}`}
              onClick={() => pickNode(node)}
            >
              {node.label}
            </button>
          </div>
          {isExp && kids.length > 0 && renderNodes(kids, depth + 1)}
        </div>
      );
    });

  return (
    <div className="a2ui-tree-select" data-testid={`a2ui-tree-select-${field.name}`}>
      <div className="a2ui-tree-trigger-row">
        <button
          type="button"
          className="a2ui-input a2ui-tree-trigger"
          disabled={isDisabled}
          onClick={() => {
            const next = !open;
            setOpen(next);
            if (next && roots.length === 0) void loadChildren('');
          }}
        >
          <span>{resolvedPath || selectedId || field.placeholder || `选择${field.label}`}</span>
          <span>{open ? '▴' : '▾'}</span>
        </button>
        {selectedId && !isDisabled && (
          <button
            type="button"
            className="a2ui-btn-secondary"
            onClick={() => {
              setResolvedPath('');
              onChange('', true);
            }}
          >
            清空
          </button>
        )}
      </div>

      {error && (
        <div className="a2ui-inline-error" role="alert">
          {error}
        </div>
      )}

      {open && !isDisabled && (
        <div className="a2ui-tree-popover">
          <div className="a2ui-remote-search-row">
            <input
              type="text"
              className="a2ui-input"
              aria-label={`按路径搜索${field.label}`}
              placeholder="按关键字搜索层级路径"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void runPathSearch();
                }
              }}
            />
            <button type="button" className="a2ui-btn-secondary" onClick={() => void runPathSearch()}>
              搜索
            </button>
          </div>

          {loading && <div className="a2ui-empty-hint">加载中…</div>}

          {searchResults !== null ? (
            <div className="a2ui-dropdown-list">
              {searchResults.length === 0 && <div className="a2ui-empty-hint">无匹配路径</div>}
              {searchResults.map((node) => (
                <button
                  key={node.value}
                  type="button"
                  className={`a2ui-dropdown-option${selectedId === node.value ? ' is-selected' : ''}`}
                  onClick={() => pickNode(node)}
                >
                  <span>{node.path ?? node.label}</span>
                </button>
              ))}
            </div>
          ) : (
            <div className="a2ui-tree-list">{renderNodes(roots)}</div>
          )}
        </div>
      )}
    </div>
  );
};
