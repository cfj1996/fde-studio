import { useMemo, useState } from 'react';
import { ChevronDown, ChevronRight, FolderTree, Search } from 'lucide-react';
import type { A2UIField, TreeSelectNode } from '../../../api/bizSessionTypes';

export interface TreeSelectWidgetProps {
  field: A2UIField;
  value: unknown;
  onChange: (nextValue: string) => void;
  disabled?: boolean;
}

const DEFAULT_CATEGORY_TREE: TreeSelectNode[] = [
  {
    id: 'cat_apparel',
    label: '服饰鞋包',
    children: [
      {
        id: 'cat_men',
        label: '男装',
        children: [
          { id: 'cat_coat', label: '外套' },
          { id: 'cat_shirt', label: '衬衫' },
        ],
      },
      { id: 'cat_women', label: '女装', children: [{ id: 'cat_dress', label: '连衣裙' }] },
    ],
  },
  { id: 'cat_home', label: '家居生活', children: [{ id: 'cat_kitchen', label: '厨具' }] },
];

function resolveTree(field: A2UIField): TreeSelectNode[] {
  if (Array.isArray(field.tree_nodes) && field.tree_nodes.length > 0) return field.tree_nodes;
  if (Array.isArray(field.rows) && field.rows.length > 0) return field.rows as TreeSelectNode[];
  return DEFAULT_CATEGORY_TREE;
}

function findBreadcrumb(nodes: TreeSelectNode[], targetId: string, trail: string[] = []): string[] | null {
  for (const node of nodes) {
    const nextTrail = [...trail, node.label];
    if (node.id === targetId) return nextTrail;
    if (node.children?.length) {
      const found = findBreadcrumb(node.children, targetId, nextTrail);
      if (found) return found;
    }
  }
  return null;
}

function filterTree(nodes: TreeSelectNode[], query: string): TreeSelectNode[] {
  if (!query) return nodes;
  const q = query.toLowerCase();
  const out: TreeSelectNode[] = [];
  for (const node of nodes) {
    const childMatches = node.children ? filterTree(node.children, query) : [];
    if (node.label.toLowerCase().includes(q) || childMatches.length > 0) {
      out.push({ ...node, children: childMatches });
    }
  }
  return out;
}

interface TreeBranchProps {
  nodes: TreeSelectNode[];
  selectedId: string;
  collapsed: Record<string, boolean>;
  disabled?: boolean;
  onToggle: (id: string) => void;
  onSelect: (id: string) => void;
}

function TreeBranch({ nodes, selectedId, collapsed, disabled, onToggle, onSelect }: TreeBranchProps) {
  return (
    <ul className="a2ui-tree-list">
      {nodes.map((node) => {
        const hasChildren = Boolean(node.children && node.children.length > 0);
        const isClosed = Boolean(collapsed[node.id]);
        const isSelected = node.id === selectedId;
        return (
          <li key={node.id} className="a2ui-tree-item">
            <div className={`a2ui-tree-row${isSelected ? ' is-selected' : ''}`}>
              {hasChildren ? (
                <button type="button" className="a2ui-tree-toggle" aria-label={`展开或折叠 ${node.label}`} onClick={() => onToggle(node.id)}>
                  {isClosed ? <ChevronRight size={14} /> : <ChevronDown size={14} />}
                </button>
              ) : (
                <span className="a2ui-tree-spacer" />
              )}
              <button
                type="button"
                className="a2ui-tree-label"
                aria-label={`选择 ${node.label}`}
                disabled={disabled}
                onClick={() => onSelect(node.id)}
              >
                {node.label}
              </button>
            </div>
            {hasChildren && !isClosed && (
              <TreeBranch
                nodes={node.children!}
                selectedId={selectedId}
                collapsed={collapsed}
                disabled={disabled}
                onToggle={onToggle}
                onSelect={onSelect}
              />
            )}
          </li>
        );
      })}
    </ul>
  );
}

export function TreeSelectWidget({ field, value, onChange, disabled }: TreeSelectWidgetProps) {
  const [query, setQuery] = useState('');
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  const tree = useMemo(() => resolveTree(field), [field]);
  const selectedId = typeof value === 'string' ? value : '';
  const breadcrumb = useMemo(() => (selectedId ? findBreadcrumb(tree, selectedId) : null), [tree, selectedId]);
  const visibleTree = useMemo(() => filterTree(tree, query.trim()), [tree, query]);

  return (
    <div className="a2ui-tree-select">
      <div className="a2ui-tree-breadcrumb" data-testid="tree-select-breadcrumb">
        <FolderTree size={14} aria-hidden="true" />
        <span>{breadcrumb ? breadcrumb.join(' / ') : '未选择分类'}</span>
      </div>
      <div className="a2ui-search-input">
        <Search size={14} aria-hidden="true" />
        <input
          type="text"
          placeholder="搜索分类名称..."
          disabled={disabled}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </div>
      <div className="a2ui-tree-box">
        {visibleTree.length === 0 ? (
          <div className="a2ui-empty-hint">无匹配分类</div>
        ) : (
          <TreeBranch
            nodes={visibleTree}
            selectedId={selectedId}
            collapsed={collapsed}
            disabled={disabled}
            onToggle={(id) => setCollapsed((p) => ({ ...p, [id]: !p[id] }))}
            onSelect={onChange}
          />
        )}
      </div>
    </div>
  );
}
