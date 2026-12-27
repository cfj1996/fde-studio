import React, { useMemo, useState } from 'react';
import {
  A2UISurfaceRenderer,
  NextNodesBanner,
  type A2UIComponentNode as UiComponentNode,
  type A2UICoreComponentType,
  type A2UISurfaceTemplate,
  type AtomicAction as UiAtomicAction,
  type DataModel,
  type SuggestedNextNode,
} from '@fde-studio/ui';
import type {
  A2UIComponentNode,
  A2UISurface,
  A2UISurfaceAction,
  BusinessPack,
  Capability,
} from '../../types/packContract';

export const OFFICIAL_CORE_CATALOG_COMPONENTS: readonly A2UICoreComponentType[] = [
  'Stack',
  'Grid',
  'Section',
  'FormRenderer',
  'FormField',
  'SkuDataTable',
  'DiffViewer',
  'ApprovalCard',
  'AssetUploader',
  'StatusTimeline',
  'FloorSlotBoard',
  'MetricKpiCard',
  'FilterBar',
  'AlertBanner',
  'ActionFooter',
  'Badge',
  'Tag',
  'DetailDrawer',
  'ConfirmModal',
  'EmptyState',
  'JsonFallbackView',
  'NextNodesBanner',
  'CustomWidgetSlot',
] as const;

export type SurfacePresetId =
  | 'refund_approval'
  | 'store_replenish'
  | 'mall_sku_merchandising'
  | 'ops_audit_timeline';

export interface SurfacePresetDefinition {
  id: SurfacePresetId;
  name: string;
  description: string;
  buildRoot: () => A2UIComponentNode;
  buildActions: (defaultActionType: string) => A2UISurfaceAction[];
}

export const ENTERPRISE_SURFACE_PRESETS: readonly SurfacePresetDefinition[] = [
  {
    id: 'refund_approval',
    name: 'Order Refund & Approval Workbench',
    description: 'KPI summary, refund form, evidence uploader, diff viewer, and NextNodesBanner.',
    buildRoot: () => ({
      id: 'root_stack',
      type: 'Stack',
      children: [
        {
          id: 'kpi_grid',
          type: 'Grid',
          props: { columns: 2 },
          children: [
            {
              id: 'kpi_balance',
              type: 'MetricKpiCard',
              bind: 'refundable_balance',
              props: { label: 'Refundable Balance', unit: 'CNY', tone: 'info' },
            },
            {
              id: 'kpi_amount',
              type: 'MetricKpiCard',
              bind: 'draft.refund_amount',
              props: { label: 'Requested Refund', unit: 'CNY', tone: 'warning' },
            },
          ],
        },
        {
          id: 'refund_form',
          type: 'FormRenderer',
          bind: 'draft',
          props: {
            title: 'Refund Parameters',
            fields: [
              { name: 'order_id', label: 'Order ID', kind: 'text', required: true },
              { name: 'refund_amount', label: 'Refund Amount (CNY)', kind: 'number', required: true },
              { name: 'reason', label: 'Refund Reason', kind: 'textarea' },
            ],
          },
        },
        {
          id: 'evidence_uploader',
          type: 'AssetUploader',
          bind: 'evidence_assets',
          props: { title: 'Supporting Evidence Photos' },
        },
        {
          id: 'diff_summary',
          type: 'DiffViewer',
          props: { title: 'Frozen Approval Diff' },
        },
        {
          id: 'next_nodes',
          type: 'NextNodesBanner',
          bind: 'suggested_next_nodes',
          props: { title: 'Recommended Follow-up Nodes' },
        },
      ],
    }),
    buildActions: (defaultActionType) => [
      {
        id: 'act_confirm_refund',
        label: 'Submit Refund',
        variant: 'primary',
        action_type: defaultActionType,
        requires_confirm: true,
        confirm_title: 'Confirm Refund',
        confirm_message: 'Submit validated refund request?',
      },
    ],
  },
  {
    id: 'store_replenish',
    name: 'Store Replenishment & Markdown Grid',
    description: 'KPI cards, SKU editable table, diff preview, and follow-up handoffs.',
    buildRoot: () => ({
      id: 'root_stack',
      type: 'Stack',
      children: [
        {
          id: 'kpi_row',
          type: 'Grid',
          props: { columns: 2 },
          children: [
            {
              id: 'kpi_skus',
              type: 'MetricKpiCard',
              bind: 'summary.skuCount',
              props: { label: 'Affected SKUs', tone: 'info' },
            },
            {
              id: 'kpi_discount',
              type: 'MetricKpiCard',
              bind: 'draft.discount_rate',
              props: { label: 'Discount Rate', tone: 'success' },
            },
          ],
        },
        {
          id: 'sku_table',
          type: 'SkuDataTable',
          bind: 'skus',
          props: { title: 'Expiring SKUs & Replenishment Quantities' },
        },
        {
          id: 'diff_view',
          type: 'DiffViewer',
          props: { title: 'Batch Changes Diff' },
        },
        {
          id: 'next_nodes',
          type: 'NextNodesBanner',
          bind: 'suggested_next_nodes',
          props: { title: 'Next Store Operations' },
        },
      ],
    }),
    buildActions: (defaultActionType) => [
      {
        id: 'act_submit_replenish',
        label: 'Commit Replenish Plan',
        variant: 'primary',
        action_type: defaultActionType,
        requires_confirm: true,
      },
    ],
  },
  {
    id: 'mall_sku_merchandising',
    name: 'Mall SKU Floor Merchandising',
    description: 'Floor slot board, SKU attributes form, image uploader, and cross-pack handoffs.',
    buildRoot: () => ({
      id: 'root_stack',
      type: 'Stack',
      children: [
        {
          id: 'floor_slots',
          type: 'FloorSlotBoard',
          bind: 'slots',
          props: { title: 'Campaign Floor Slots' },
        },
        {
          id: 'sku_form',
          type: 'FormRenderer',
          bind: 'draft',
          props: {
            title: 'SKU Listing Details',
            fields: [
              { name: 'sku_id', label: 'SKU ID', kind: 'text', required: true },
              { name: 'sale_price', label: 'Sale Price', kind: 'number', required: true },
            ],
          },
        },
        {
          id: 'sku_images',
          type: 'AssetUploader',
          bind: 'sku_images',
          props: { title: 'SKU Gallery Assets' },
        },
        {
          id: 'next_nodes',
          type: 'NextNodesBanner',
          bind: 'suggested_next_nodes',
          props: { title: 'Follow-up Merchandising Actions' },
        },
      ],
    }),
    buildActions: (defaultActionType) => [
      {
        id: 'act_save_sku',
        label: 'Save SKU Listing',
        variant: 'primary',
        action_type: defaultActionType,
        requires_confirm: false,
      },
    ],
  },
  {
    id: 'ops_audit_timeline',
    name: 'Ops Audit & Execution Timeline',
    description: 'Alert banner, execution status timeline, structured diff, and NextNodesBanner.',
    buildRoot: () => ({
      id: 'root_stack',
      type: 'Stack',
      children: [
        {
          id: 'ops_alert',
          type: 'AlertBanner',
          props: {
            tone: 'info',
            title: 'Governed Execution Snapshot',
            description: 'All changes are verified against deterministic CEL guardrails.',
          },
        },
        {
          id: 'exec_timeline',
          type: 'StatusTimeline',
          bind: 'timeline',
          props: { title: 'Execution & Approval Steps' },
        },
        {
          id: 'audit_diff',
          type: 'DiffViewer',
          props: { title: 'State Diff' },
        },
        {
          id: 'next_nodes',
          type: 'NextNodesBanner',
          bind: 'suggested_next_nodes',
          props: { title: 'Related Follow-up Capabilities' },
        },
      ],
    }),
    buildActions: (defaultActionType) => [
      {
        id: 'act_ack_audit',
        label: 'Confirm Execution',
        variant: 'primary',
        action_type: defaultActionType,
        requires_confirm: true,
      },
    ],
  },
] as const;

export interface A2UITemplateEditorProps {
  pack: BusinessPack;
  capabilityId: string;
  capability: Capability;
  surface: A2UISurface;
  sampleDataModel?: Record<string, unknown>;
  onChangeSurface: (nextSurface: A2UISurface) => void;
  onChangeCapability: (nextCapability: Capability) => void;
}

const CONTAINER_TYPES = new Set<string>(['Stack', 'Grid', 'Section']);

function ensureRootNode(surface: A2UISurface): A2UIComponentNode {
  if (surface.root && surface.root.id) {
    return surface.root;
  }
  return ENTERPRISE_SURFACE_PRESETS[0].buildRoot();
}

function findNodeById(root: A2UIComponentNode, id: string): A2UIComponentNode | undefined {
  if (root.id === id) return root;
  for (const child of root.children ?? []) {
    const found = findNodeById(child, id);
    if (found) return found;
  }
  return undefined;
}

function updateNodeInTree(
  root: A2UIComponentNode,
  targetId: string,
  updater: (node: A2UIComponentNode) => A2UIComponentNode,
): A2UIComponentNode {
  if (root.id === targetId) {
    return updater(root);
  }
  if (!root.children) return root;
  return {
    ...root,
    children: root.children.map((child) => updateNodeInTree(child, targetId, updater)),
  };
}

function removeNodeFromTree(root: A2UIComponentNode, targetId: string): A2UIComponentNode {
  if (!root.children) return root;
  return {
    ...root,
    children: root.children
      .filter((c) => c.id !== targetId)
      .map((c) => removeNodeFromTree(c, targetId)),
  };
}

function collectNodeIds(root: A2UIComponentNode, acc: Set<string> = new Set()): Set<string> {
  acc.add(root.id);
  for (const child of root.children ?? []) {
    collectNodeIds(child, acc);
  }
  return acc;
}

function createComponentNode(
  type: A2UICoreComponentType,
  existingIds: Set<string>,
): A2UIComponentNode {
  let idx = existingIds.size + 1;
  let id = `${type.toLowerCase()}_${idx}`;
  while (existingIds.has(id)) {
    idx += 1;
    id = `${type.toLowerCase()}_${idx}`;
  }

  switch (type) {
    case 'Grid':
      return { id, type, props: { columns: 2 }, children: [] };
    case 'Stack':
      return { id, type, children: [] };
    case 'Section':
      return { id, type, props: { title: 'Section' }, children: [] };
    case 'MetricKpiCard':
      return { id, type, bind: 'draft.refund_amount', props: { label: 'Metric', tone: 'info' } };
    case 'FormRenderer':
      return {
        id,
        type,
        bind: 'draft',
        props: {
          title: 'Form',
          fields: [{ name: 'refund_amount', label: 'Amount', kind: 'number' }],
        },
      };
    case 'SkuDataTable':
      return { id, type, bind: 'skus', props: { title: 'SKU Table' } };
    case 'FloorSlotBoard':
      return { id, type, bind: 'slots', props: { title: 'Floor Slots' } };
    case 'AssetUploader':
      return { id, type, bind: 'evidence_assets', props: { title: 'Attachments' } };
    case 'DiffViewer':
      return { id, type, props: { title: 'Structured Diff' } };
    case 'StatusTimeline':
      return { id, type, bind: 'timeline', props: { title: 'Status Timeline' } };
    case 'AlertBanner':
      return {
        id,
        type,
        props: { tone: 'info', title: 'Alert', description: 'Informational banner.' },
      };
    case 'NextNodesBanner':
      return {
        id,
        type,
        bind: 'suggested_next_nodes',
        props: { title: 'Recommended Next Nodes' },
      };
    case 'CustomWidgetSlot':
      return {
        id,
        type,
        props: {
          widgetId: 'custom_widget_slot',
          url: 'widget://custom_widget_slot/bundle.js',
        },
      };
    default:
      return { id, type, props: { title: type, label: type } };
  }
}

function buildDefaultSampleData(capability: Capability): {
  baseSnapshot: DataModel;
  draftState: DataModel;
  suggestedNodes: SuggestedNextNode[];
} {
  const suggestedNodes: SuggestedNextNode[] = (capability.handoff_edges ?? []).map((edge, idx) => ({
    capabilityId: edge.target || `next_action_${idx + 1}`,
    title: edge.title || edge.target || `Follow-up #${idx + 1}`,
    mappedParams: edge.param_mapping
      ? Object.fromEntries(Object.keys(edge.param_mapping).map((k) => [k, `SAMPLE_${k.toUpperCase()}`]))
      : undefined,
    intentHints: edge.intent_hints,
    preferenceWeight: edge.preference_weight,
    reason: edge.when_expr ? `when: ${edge.when_expr}` : 'Entity-linked follow-up capability',
  }));

  const fallbackNextNodes: SuggestedNextNode[] =
    suggestedNodes.length > 0
      ? suggestedNodes
      : [
          {
            capabilityId: 'wms::wms.release_stock',
            packId: 'wms-core',
            title: 'Release Reserved Stock',
            mappedParams: { sku_id: 'SKU-1001' },
            reason: 'Sample handoff preview',
          },
        ];

  const baseSnapshot: DataModel = {
    refundable_balance: 800,
    summary: { skuCount: 2 },
    draft: {
      order_id: 'ORD-1001',
      refund_amount: 120,
      discount_rate: 0.85,
      reason: 'Damaged outer box',
      sku_id: 'SKU-1001',
      sale_price: 49.9,
    },
    skus: [
      { skuId: 'SKU-1001', name: 'Fresh Milk 1L', currentStock: 4, costPrice: 12, salePrice: 18, suggestedQty: 40 },
      { skuId: 'SKU-1002', name: 'Organic Yogurt', currentStock: 6, costPrice: 15, salePrice: 22, suggestedQty: 30 },
    ],
    slots: [
      { slotId: 'slot-hero-01', label: 'Hero Banner', position: 1, skuId: 'SKU-1001', skuName: 'Fresh Milk 1L' },
      { slotId: 'slot-hero-02', label: 'Secondary Tile', position: 2, skuId: 'SKU-1002', skuName: 'Organic Yogurt' },
    ],
    timeline: [
      { id: 't1', label: 'Draft Staged', status: 'completed', actor: 'store_clerk' },
      { id: 't2', label: 'Guardrail Verified', status: 'active' },
    ],
    evidence_assets: [],
    suggested_next_nodes: fallbackNextNodes,
  };

  const draftState: DataModel = {
    ...baseSnapshot,
    draft: {
      ...(baseSnapshot.draft as Record<string, unknown>),
      refund_amount: 450,
    },
  };

  return { baseSnapshot, draftState, suggestedNodes: fallbackNextNodes };
}

function toUiSurfaceTemplate(
  surface: A2UISurface,
  root: A2UIComponentNode,
  pack: BusinessPack,
  readOnly: boolean,
): A2UISurfaceTemplate {
  return {
    surfaceId: surface.id || 'surface_preview',
    surfaceVersion: surface.version || '1.0.0',
    packVersion: pack.manifest.version || '0.0.0-draft',
    namespace: pack.manifest.namespace || 'default',
    title: surface.title || 'A2UI Surface Preview',
    readOnly,
    root: root as unknown as UiComponentNode,
    actions: (surface.actions ?? []).map((a) => ({
      id: a.id,
      label: a.label,
      variant: (a.variant as 'primary' | 'secondary' | 'danger' | 'ghost') ?? 'primary',
      actionType: a.action_type,
      requiresConfirm: a.requires_confirm,
      confirmTitle: a.confirm_title,
      confirmMessage: a.confirm_message,
    })),
  };
}

function setNestedValue(obj: DataModel, path: string, value: unknown): DataModel {
  const parts = path.split('.').filter(Boolean);
  if (parts.length === 0) return obj;
  const clone: Record<string, unknown> = { ...obj };
  let cur = clone;
  for (let i = 0; i < parts.length - 1; i += 1) {
    const key = parts[i];
    const existing = cur[key];
    cur[key] =
      existing && typeof existing === 'object' && !Array.isArray(existing)
        ? { ...(existing as Record<string, unknown>) }
        : {};
    cur = cur[key] as Record<string, unknown>;
  }
  cur[parts[parts.length - 1]] = value;
  return clone;
}

export const A2UITemplateEditor: React.FC<A2UITemplateEditorProps> = ({
  pack,
  capabilityId,
  capability,
  surface,
  sampleDataModel,
  onChangeSurface,
  onChangeCapability,
}) => {
  const rootNode = useMemo(() => ensureRootNode(surface), [surface]);
  const [selectedNodeId, setSelectedNodeId] = useState<string>(rootNode.id);
  const [newCompType, setNewCompType] = useState<A2UICoreComponentType>('MetricKpiCard');
  const [previewMode, setPreviewMode] = useState<'edit' | 'approval-readonly'>('edit');
  const [viewport, setViewport] = useState<'desktop-420' | 'mobile-375'>('desktop-420');
  const [lastPreviewEvent, setLastPreviewEvent] = useState<string>('');

  const defaultSamples = useMemo(() => buildDefaultSampleData(capability), [capability]);
  const [previewDraftState, setPreviewDraftState] = useState<DataModel>(
    () => sampleDataModel ?? defaultSamples.draftState,
  );

  // Keep suggested_next_nodes fresh from capability.handoff_edges
  const effectiveDraftState = useMemo<DataModel>(
    () => ({
      ...defaultSamples.draftState,
      ...previewDraftState,
      suggested_next_nodes: defaultSamples.suggestedNodes,
    }),
    [defaultSamples.draftState, defaultSamples.suggestedNodes, previewDraftState],
  );

  const declaredAtomicActions = capability.atomic_actions ?? [];
  const declaredActionIds = useMemo(
    () => new Set(declaredAtomicActions.map((a) => a.id)),
    [declaredAtomicActions],
  );

  // Schema-derived bind path options
  const bindPathOptions = useMemo(() => {
    const paths = new Set<string>([
      'draft',
      'draft.order_id',
      'draft.refund_amount',
      'draft.discount_rate',
      'refundable_balance',
      'skus',
      'slots',
      'evidence_assets',
      'timeline',
      'suggested_next_nodes',
    ]);
    for (const key of Object.keys(capability.query_pipeline?.output ?? {})) {
      paths.add(key);
      paths.add(`output.${key}`);
    }
    for (const act of declaredAtomicActions) {
      if (act.target_path) paths.add(act.target_path);
    }
    return Array.from(paths).sort();
  }, [capability.query_pipeline?.output, declaredAtomicActions]);

  const selectedNode = useMemo(
    () => findNodeById(rootNode, selectedNodeId) ?? rootNode,
    [rootNode, selectedNodeId],
  );

  const applyPreset = (preset: SurfacePresetDefinition) => {
    const defaultActionId = declaredAtomicActions[0]?.id ?? '';
    const nextRoot = preset.buildRoot();
    onChangeSurface({
      ...surface,
      title: surface.title || preset.name,
      catalog: 'fde-core-v1',
      root: nextRoot,
      actions: defaultActionId ? preset.buildActions(defaultActionId) : [],
    });
    setSelectedNodeId(nextRoot.id);
  };

  const addCatalogComponent = () => {
    const existingIds = collectNodeIds(rootNode);
    const created = createComponentNode(newCompType, existingIds);
    const targetParentId = CONTAINER_TYPES.has(selectedNode.type) ? selectedNode.id : rootNode.id;
    const nextRoot = updateNodeInTree(rootNode, targetParentId, (node) => ({
      ...node,
      children: [...(node.children ?? []), created],
    }));
    onChangeSurface({ ...surface, root: nextRoot });
    setSelectedNodeId(created.id);
  };

  const updateSelectedNode = (patch: Partial<A2UIComponentNode>) => {
    const nextRoot = updateNodeInTree(rootNode, selectedNode.id, (node) => ({
      ...node,
      ...patch,
    }));
    onChangeSurface({ ...surface, root: nextRoot });
  };

  const deleteSelectedNode = () => {
    if (selectedNode.id === rootNode.id) return;
    const nextRoot = removeNodeFromTree(rootNode, selectedNode.id);
    onChangeSurface({ ...surface, root: nextRoot });
    setSelectedNodeId(rootNode.id);
  };

  // Surface Actions CRUD (strictly bound to declared atomic_actions)
  const surfaceActions = surface.actions ?? [];

  const addSurfaceAction = () => {
    if (declaredAtomicActions.length === 0) return;
    const nextAct: A2UISurfaceAction = {
      id: `btn_${surfaceActions.length + 1}`,
      label: declaredAtomicActions[0].id,
      variant: 'primary',
      action_type: declaredAtomicActions[0].id,
      requires_confirm: true,
    };
    onChangeSurface({
      ...surface,
      actions: [...surfaceActions, nextAct],
    });
  };

  const updateSurfaceAction = (idx: number, patch: Partial<A2UISurfaceAction>) => {
    onChangeSurface({
      ...surface,
      actions: surfaceActions.map((a, i) => (i === idx ? { ...a, ...patch } : a)),
    });
  };

  const removeSurfaceAction = (idx: number) => {
    onChangeSurface({
      ...surface,
      actions: surfaceActions.filter((_, i) => i !== idx),
    });
  };

  const isReadOnly = previewMode === 'approval-readonly';
  const uiTemplate = useMemo(
    () => toUiSurfaceTemplate(surface, rootNode, pack, isReadOnly),
    [surface, rootNode, pack, isReadOnly],
  );

  const hasNextNodesComponent = useMemo(() => {
    const check = (node: A2UIComponentNode): boolean =>
      node.type === 'NextNodesBanner' || (node.children ?? []).some(check);
    return check(rootNode);
  }, [rootNode]);

  const handlePreviewDispatchAction = (action: Omit<UiAtomicAction, 'baseVersion'>) => {
    if (isReadOnly) return;
    if (action.type === 'update_field' && typeof action.payload.path === 'string') {
      setPreviewDraftState((prev) =>
        setNestedValue(prev, String(action.payload.path), action.payload.value),
      );
    }
    setLastPreviewEvent(`Dispatched atomic action: ${action.type} (${action.targetId ?? 'root'})`);
  };

  const renderTreeItem = (node: A2UIComponentNode, depth = 0): React.ReactNode => {
    const isSelected = node.id === selectedNode.id;
    return (
      <div key={node.id} style={{ marginLeft: depth * 12, marginBottom: 4 }}>
        <button
          type="button"
          className={`stepper-btn ${isSelected ? 'active' : ''}`}
          style={{ width: '100%', padding: '6px 8px' }}
          onClick={() => setSelectedNodeId(node.id)}
          data-testid={`tree-node-${node.id}`}
        >
          <span className="small">
            <strong>{node.type}</strong> <span className="muted mono">#{node.id}</span>
          </span>
          {node.bind && <span className="muted mono small">bind: {node.bind}</span>}
        </button>
        {(node.children ?? []).map((child) => renderTreeItem(child, depth + 1))}
      </div>
    );
  };

  return (
    <div className="card" data-testid="a2ui-template-editor">
      <div className="card-header-row">
        <div>
          <h3>A2UI Fixed Template Builder (Real @fde-studio/ui React 19 Renderer)</h3>
          <div className="muted small">
            Zero free-form pixel drag: compose from 23 official Core Catalog components and bind
            exclusively to declared <code>atomic_actions</code>.
          </div>
        </div>
        <span className="pill pill-ok">
          {OFFICIAL_CORE_CATALOG_COMPONENTS.length} Official Core Catalog Components
        </span>
      </div>

      {/* 4 Enterprise Presets Strip */}
      <div className="sub-card" style={{ marginBottom: 12 }}>
        <div className="inline-header">
          <strong className="small">Enterprise Scenario Presets (4)</strong>
          <div className="button-strip">
            {ENTERPRISE_SURFACE_PRESETS.map((preset) => (
              <button
                key={preset.id}
                type="button"
                className="btn-sm btn-secondary"
                onClick={() => applyPreset(preset)}
                data-testid={`preset-btn-${preset.id}`}
                title={preset.description}
              >
                {preset.name}
              </button>
            ))}
          </div>
        </div>
      </div>

      {/* 3-Column Cooperative Layout: Left Component Tree | Center Live Renderer | Right Inspector */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: '250px minmax(380px, 1fr) 300px',
          gap: 14,
          alignItems: 'start',
        }}
      >
        {/* Left: Official Core Catalog Component Tree */}
        <div className="sub-card" data-testid="a2ui-component-tree">
          <strong className="small">Component Tree (root)</strong>
          <div className="top-gap" style={{ marginBottom: 10 }}>
            {renderTreeItem(rootNode)}
          </div>

          <div className="bound-box">
            <label>
              <span className="small">Add Official Core Catalog Component (23)</span>
              <select
                aria-label="Core Catalog Component Selector"
                data-testid="catalog-component-select"
                value={newCompType}
                onChange={(e) => setNewCompType(e.target.value as A2UICoreComponentType)}
              >
                {OFFICIAL_CORE_CATALOG_COMPONENTS.map((comp) => (
                  <option key={comp} value={comp}>
                    {comp}
                  </option>
                ))}
              </select>
            </label>
            <button
              type="button"
              className="btn-sm top-gap"
              style={{ width: '100%' }}
              onClick={addCatalogComponent}
              data-testid="add-catalog-component-btn"
            >
              + Add to {CONTAINER_TYPES.has(selectedNode.type) ? selectedNode.id : rootNode.id}
            </button>
          </div>
        </div>

        {/* Center: Real Embedded A2UISurfaceRenderer Live Preview */}
        <div className="sub-card" data-testid="a2ui-live-preview-pane">
          <div className="inline-header">
            <div className="button-strip">
              <button
                type="button"
                className={`btn-sm ${previewMode === 'edit' ? '' : 'btn-secondary'}`}
                onClick={() => setPreviewMode('edit')}
                data-testid="preview-mode-edit-btn"
              >
                Employee Edit
              </button>
              <button
                type="button"
                className={`btn-sm ${previewMode === 'approval-readonly' ? '' : 'btn-secondary'}`}
                onClick={() => setPreviewMode('approval-readonly')}
                data-testid="preview-mode-readonly-btn"
              >
                Approval Read-Only
              </button>
            </div>

            <div className="button-strip">
              <button
                type="button"
                className={`btn-sm ${viewport === 'desktop-420' ? '' : 'btn-secondary'}`}
                onClick={() => setViewport('desktop-420')}
                data-testid="viewport-desktop-420-btn"
              >
                Desktop 420px
              </button>
              <button
                type="button"
                className={`btn-sm ${viewport === 'mobile-375' ? '' : 'btn-secondary'}`}
                onClick={() => setViewport('mobile-375')}
                data-testid="viewport-mobile-375-btn"
              >
                Mobile 375px
              </button>
            </div>
          </div>

          <div
            data-testid="a2ui-preview-viewport"
            data-viewport={viewport}
            data-preview-mode={previewMode}
            style={{
              width: viewport === 'mobile-375' ? 375 : 420,
              maxWidth: '100%',
              margin: '0 auto',
              background: '#f6f8fb',
              color: '#101828',
              borderRadius: 10,
              padding: 14,
              border: '1px solid #cbd5e1',
            }}
          >
            <A2UISurfaceRenderer
              surface={uiTemplate}
              baseSnapshot={defaultSamples.baseSnapshot}
              draftState={effectiveDraftState}
              workspaceId={`studio-preview-${capabilityId}`}
              ownerId="fde-preview-user"
              readOnly={isReadOnly}
              onDispatchAction={handlePreviewDispatchAction}
              onSelectNextNode={(node) =>
                setLastPreviewEvent(`Handoff selected: ${node.title} (${node.capabilityId})`)
              }
            />

            {!hasNextNodesComponent && (
              <div style={{ marginTop: 12 }}>
                <NextNodesBanner
                  title="Handoff Preview (NextNodesBanner)"
                  nodes={defaultSamples.suggestedNodes}
                  onSelectNode={(node) =>
                    setLastPreviewEvent(`Handoff selected: ${node.title} (${node.capabilityId})`)
                  }
                />
              </div>
            )}
          </div>

          {lastPreviewEvent && (
            <div className="muted small mono top-gap" data-testid="preview-event-log">
              {lastPreviewEvent}
            </div>
          )}
        </div>

        {/* Right: Schema Bind, Atomic Actions & Deep Link Inspector */}
        <div className="sub-card" data-testid="a2ui-inspector-pane">
          <div className="inline-header">
            <strong className="small">Component Inspector</strong>
            {selectedNode.id !== rootNode.id && (
              <button
                type="button"
                className="btn-sm btn-danger-ghost"
                onClick={deleteSelectedNode}
              >
                Delete
              </button>
            )}
          </div>

          <div className="bound-box" style={{ marginBottom: 10 }}>
            <div className="small">
              Selected: <span className="pill pill-info">{selectedNode.type}</span>{' '}
              <span className="mono">{selectedNode.id}</span>
            </div>

            <label className="top-gap">
              <span>DataModel Bind Path (Schema Dropdown)</span>
              <select
                aria-label="Component Bind Path"
                data-testid="inspector-bind-select"
                value={selectedNode.bind ?? ''}
                onChange={(e) =>
                  updateSelectedNode({ bind: e.target.value || undefined })
                }
              >
                <option value="">(Unbound)</option>
                {bindPathOptions.map((p) => (
                  <option key={p} value={p}>
                    {p}
                  </option>
                ))}
                {selectedNode.bind && !bindPathOptions.includes(selectedNode.bind) && (
                  <option value={selectedNode.bind}>{selectedNode.bind}</option>
                )}
              </select>
            </label>

            <label className="top-gap">
              <span>Title / Label Prop</span>
              <input
                type="text"
                aria-label="Component Title Prop"
                value={String(selectedNode.props?.title ?? selectedNode.props?.label ?? '')}
                onChange={(e) =>
                  updateSelectedNode({
                    props: {
                      ...(selectedNode.props ?? {}),
                      title: e.target.value,
                      label: e.target.value,
                    },
                  })
                }
              />
            </label>
          </div>

          {/* Declared Atomic Actions Binding */}
          <div className="bound-box" style={{ marginBottom: 10 }} data-testid="surface-actions-inspector">
            <div className="inline-header">
              <strong className="small">Surface Actions (Declared Atomic Only)</strong>
              <button
                type="button"
                className="btn-sm"
                disabled={declaredAtomicActions.length === 0}
                onClick={addSurfaceAction}
                data-testid="add-surface-action-btn"
              >
                + Action
              </button>
            </div>

            {declaredAtomicActions.length === 0 && (
              <div className="inline-error">
                Declare at least 1 <code>atomic_action</code> in Step 2 before binding surface
                actions.
              </div>
            )}

            {surfaceActions.map((act, idx) => {
              const undeclared = Boolean(act.action_type) && !declaredActionIds.has(act.action_type);
              return (
                <div key={act.id || `sact_${idx}`} className="sub-card" style={{ marginTop: 8 }}>
                  <div className="inline-header">
                    <span className="mono small">{act.id}</span>
                    <button
                      type="button"
                      className="btn-sm btn-danger-ghost"
                      onClick={() => removeSurfaceAction(idx)}
                    >
                      ×
                    </button>
                  </div>
                  <label>
                    <span>Label</span>
                    <input
                      type="text"
                      aria-label={`Surface Action ${idx + 1} Label`}
                      value={act.label}
                      onChange={(e) => updateSurfaceAction(idx, { label: e.target.value })}
                    />
                  </label>
                  <label className="top-gap">
                    <span>Bound Atomic Action (atomic_actions[])</span>
                    <select
                      aria-label={`Surface Action ${idx + 1} Atomic Action`}
                      data-testid={`surface-action-bind-${idx}`}
                      value={declaredActionIds.has(act.action_type) ? act.action_type : ''}
                      onChange={(e) => updateSurfaceAction(idx, { action_type: e.target.value })}
                    >
                      <option value="">-- Select declared atomic action --</option>
                      {declaredAtomicActions.map((da) => (
                        <option key={da.id} value={da.id}>
                          {da.id}
                          {da.target_path ? ` (${da.target_path})` : ''}
                        </option>
                      ))}
                    </select>
                  </label>
                  {undeclared && (
                    <div className="inline-error top-gap" role="alert">
                      Undeclared action "{act.action_type}" is forbidden. Pick a declared atomic
                      action.
                    </div>
                  )}
                </div>
              );
            })}
          </div>

          {/* Stateful Deep Link URL */}
          <div className="bound-box">
            <label>
              <span>Stateful Deep Link URL (deep_link_url)</span>
              <input
                type="text"
                className="mono"
                aria-label="Capability Deep Link URL"
                data-testid="deep-link-url-input"
                placeholder="https://mall.corp.internal/orders/${input.order_id}"
                value={capability.deep_link_url ?? ''}
                onChange={(e) =>
                  onChangeCapability({
                    ...capability,
                    deep_link_url: e.target.value,
                  })
                }
              />
            </label>
          </div>
        </div>
      </div>
    </div>
  );
};
