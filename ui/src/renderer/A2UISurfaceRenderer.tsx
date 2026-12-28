import React from 'react';
import type {
  A2UIComponentNode,
  A2UISurfaceTemplate,
  AssetPolicy,
  AssetRef,
  AtomicAction,
  DataModel,
  FloorSlot,
  GuardrailResult,
  RestrictedWidgetSDK,
  SkuRow,
  SuggestedNextNode,
  TimelineStep,
} from '../types/a2ui';
import type { AssetClientLike } from '../bus/assetClient';
import { useI18n } from '../i18n';
import {
  AlertBanner,
  AssetUploader,
  Badge,
  DiffViewer,
  EmptyState,
  FloorSlotBoard,
  FormRenderer,
  JsonFallbackView,
  MetricKpiCard,
  NextNodesBanner,
  SkuDataTable,
  StatusTimeline,
  Tag,
  normalizeSuggestedNextNodes,
  type AlertBannerTone,
  type BadgeTone,
  type FormFieldSchema,
  type SkuColumnDef,
} from '../catalog';
import {
  CustomWidgetSlot,
  type CustomWidgetComponent,
  type ResolveWidgetUrlFn,
} from '../sandbox/CustomWidgetSlot';

export interface A2UISurfaceRendererProps {
  surface: A2UISurfaceTemplate;
  baseSnapshot: DataModel;
  draftState: DataModel;
  workspaceId: string;
  ownerId: string;
  readOnly?: boolean;
  guardrails?: GuardrailResult[];
  assetClient?: AssetClientLike;
  customWidgets?: Record<string, CustomWidgetComponent>;
  widgetSdk?: RestrictedWidgetSDK;
  resolveWidgetUrl?: ResolveWidgetUrlFn;
  fetchWidgetBundle?: typeof fetch;
  onSelectNextNode?: (node: SuggestedNextNode) => void;
  onDispatchAction?: (action: Omit<AtomicAction, 'baseVersion'>) => void | Promise<void>;
}

function getByPath(data: DataModel, path?: string): unknown {
  if (!path) return data;
  const segments = path.split('.').filter(Boolean);
  let current: unknown = data;
  for (const seg of segments) {
    if (current === null || current === undefined || typeof current !== 'object') {
      return undefined;
    }
    current = (current as Record<string, unknown>)[seg];
  }
  return current;
}

export function A2UISurfaceRenderer({
  surface,
  baseSnapshot,
  draftState,
  workspaceId,
  ownerId,
  readOnly,
  guardrails = [],
  assetClient,
  customWidgets = {},
  widgetSdk,
  resolveWidgetUrl,
  fetchWidgetBundle,
  onSelectNextNode,
  onDispatchAction,
}: A2UISurfaceRendererProps) {
  const { t } = useI18n();
  const isReadOnly = Boolean(readOnly ?? surface.readOnly);

  const handleSelectNextNode = (selected: SuggestedNextNode) => {
    if (onSelectNextNode) {
      onSelectNextNode(selected);
      return;
    }
    void onDispatchAction?.({
      type: 'navigate_handoff',
      targetId: selected.capabilityId,
      payload: {
        capabilityId: selected.capabilityId,
        ...(selected.packId ? { packId: selected.packId } : {}),
        title: selected.title,
        mappedParams: selected.mappedParams ?? {},
      },
    });
  };

  const fallbackSdk: RestrictedWidgetSDK = widgetSdk ?? {
    workspaceId,
    namespace: surface.namespace,
    readOnly: isReadOnly,
    getSnapshot: () => ({ version: 1, baseSnapshot, draftState }),
    dispatchAtomicAction: async (action) => {
      if (!isReadOnly) {
        await onDispatchAction?.(action);
      }
    },
    subscribe: () => () => undefined,
  };

  const renderNode = (node: A2UIComponentNode): React.ReactNode => {
    const props = node.props ?? {};
    const boundValue = node.bind ? getByPath(draftState, node.bind) : undefined;

    switch (node.type) {
      case 'Stack':
        return (
          <div key={node.id} className="fde-stack" data-node-id={node.id}>
            {(node.children ?? []).map(renderNode)}
          </div>
        );

      case 'Grid': {
        const columns = Number(props.columns ?? 2);
        const cls = columns >= 3 ? 'fde-grid-3' : 'fde-grid-2';
        return (
          <div key={node.id} className={cls} data-node-id={node.id}>
            {(node.children ?? []).map(renderNode)}
          </div>
        );
      }

      case 'Section':
        return (
          <section key={node.id} className="fde-stack" data-node-id={node.id}>
            {typeof props.title === 'string' && (
              <h4 style={{ margin: 0, fontSize: 14, fontWeight: 600 }}>{props.title}</h4>
            )}
            {(node.children ?? []).map(renderNode)}
          </section>
        );

      case 'MetricKpiCard':
        return (
          <MetricKpiCard
            key={node.id}
            label={String(props.label ?? node.id)}
            value={
              boundValue !== undefined
                ? (boundValue as string | number)
                : ((props.value as string | number) ?? '—')
            }
            unit={typeof props.unit === 'string' ? props.unit : undefined}
            delta={typeof props.delta === 'string' ? props.delta : undefined}
            trend={(props.trend as 'up' | 'down' | 'flat') ?? 'flat'}
            tone={(props.tone as BadgeTone) ?? 'neutral'}
            subtitle={typeof props.subtitle === 'string' ? props.subtitle : undefined}
          />
        );

      case 'AlertBanner':
        return (
          <AlertBanner
            key={node.id}
            tone={(props.tone as AlertBannerTone) ?? 'info'}
            title={String(props.title ?? t('common.notice'))}
            description={typeof props.description === 'string' ? props.description : undefined}
          />
        );

      case 'Badge':
        return (
          <Badge key={node.id} tone={(props.tone as BadgeTone) ?? 'neutral'}>
            {String(boundValue ?? props.label ?? node.id)}
          </Badge>
        );

      case 'Tag':
        return (
          <Tag key={node.id} tone={(props.tone as BadgeTone) ?? 'neutral'}>
            {String(boundValue ?? props.label ?? node.id)}
          </Tag>
        );

      case 'FormRenderer': {
        const fields = (props.fields as FormFieldSchema[]) ?? [];
        const formValues =
          boundValue && typeof boundValue === 'object' && !Array.isArray(boundValue)
            ? (boundValue as DataModel)
            : draftState;
        return (
          <FormRenderer
            key={node.id}
            title={typeof props.title === 'string' ? props.title : undefined}
            description={typeof props.description === 'string' ? props.description : undefined}
            fields={fields}
            values={formValues}
            columns={props.columns === 1 ? 1 : 2}
            readOnly={isReadOnly}
            onFieldChange={(fieldName, val) => {
              const path = node.bind ? `${node.bind}.${fieldName}` : fieldName;
              void onDispatchAction?.({
                type: 'update_field',
                targetId: path,
                payload: { path, value: val },
              });
            }}
          />
        );
      }

      case 'SkuDataTable': {
        const collectionKey = node.bind ?? 'skus';
        const rows = Array.isArray(boundValue) ? (boundValue as SkuRow[]) : [];
        const selectedIds = Array.isArray(draftState.selectedSkuIds)
          ? (draftState.selectedSkuIds as string[])
          : [];
        return (
          <SkuDataTable
            key={node.id}
            title={typeof props.title === 'string' ? props.title : undefined}
            rows={rows}
            columns={props.columns as SkuColumnDef[] | undefined}
            selectedIds={selectedIds}
            readOnly={isReadOnly}
            onSelectionChange={(nextSelected) => {
              void onDispatchAction?.({
                type: 'select_sku_rows',
                payload: { selectedIds: nextSelected },
              });
            }}
            onRowEdit={(skuId, field, value) => {
              void onDispatchAction?.({
                type: 'update_sku_row',
                targetId: skuId,
                payload: {
                  skuId,
                  collectionKey,
                  patch: { [field]: value },
                },
              });
            }}
          />
        );
      }

      case 'FloorSlotBoard': {
        const collectionKey = node.bind ?? 'slots';
        const slots = Array.isArray(boundValue) ? (boundValue as FloorSlot[]) : [];
        const focusedSlotId =
          typeof draftState.focusedSlotId === 'string' ? draftState.focusedSlotId : undefined;
        return (
          <FloorSlotBoard
            key={node.id}
            title={typeof props.title === 'string' ? props.title : undefined}
            slots={slots}
            focusedSlotId={focusedSlotId}
            readOnly={isReadOnly}
            onFocusSlot={(slotId) => {
              void onDispatchAction?.({
                type: 'update_field',
                targetId: 'focusedSlotId',
                payload: { path: 'focusedSlotId', value: slotId },
              });
            }}
            onReorderSlot={(slotId, targetSlotId) => {
              void onDispatchAction?.({
                type: 'reorder_floor_slot',
                targetId: slotId,
                payload: { slotId, targetSlotId, collectionKey },
              });
            }}
          />
        );
      }

      case 'AssetUploader': {
        const fieldKey = node.bind ?? 'assets';
        const assets = Array.isArray(boundValue) ? (boundValue as AssetRef[]) : [];
        const policy: AssetPolicy = (props.policy as AssetPolicy) ?? {
          id: `${node.id}-policy`,
          mode: 'r2_hub_staging',
          allowedMimes: ['image/jpeg', 'image/png', 'image/webp'],
          maxSizeBytes: 5 * 1024 * 1024,
          maxCount: 5,
        };
        return (
          <AssetUploader
            key={node.id}
            title={typeof props.title === 'string' ? props.title : undefined}
            policy={policy}
            workspaceId={workspaceId}
            namespace={surface.namespace}
            ownerId={ownerId}
            assets={assets}
            readOnly={isReadOnly}
            assetClient={assetClient}
            onChange={(nextAssets) => {
              void onDispatchAction?.({
                type: 'update_field',
                targetId: fieldKey,
                payload: { path: fieldKey, value: nextAssets },
              });
            }}
          />
        );
      }

      case 'DiffViewer':
        return (
          <DiffViewer
            key={node.id}
            title={typeof props.title === 'string' ? props.title : undefined}
            baseSnapshot={baseSnapshot}
            draftState={draftState}
          />
        );

      case 'StatusTimeline': {
        const steps = Array.isArray(boundValue)
          ? (boundValue as TimelineStep[])
          : ((props.steps as TimelineStep[]) ?? []);
        return (
          <StatusTimeline
            key={node.id}
            title={typeof props.title === 'string' ? props.title : undefined}
            steps={steps}
          />
        );
      }

      case 'EmptyState':
        return (
          <EmptyState
            key={node.id}
            title={String(props.title ?? t('common.empty'))}
            description={typeof props.description === 'string' ? props.description : undefined}
          />
        );

      case 'JsonFallbackView':
        return (
          <JsonFallbackView
            key={node.id}
            title={typeof props.title === 'string' ? props.title : undefined}
            data={boundValue ?? draftState}
          />
        );

      case 'NextNodesBanner': {
        const rawNodes = Array.isArray(boundValue)
          ? boundValue
          : Array.isArray(props.nodes)
            ? props.nodes
            : Array.isArray(draftState.suggestedNextNodes)
              ? draftState.suggestedNextNodes
              : Array.isArray(draftState.suggested_next_nodes)
                ? draftState.suggested_next_nodes
                : [];
        const nodes = normalizeSuggestedNextNodes(rawNodes);
        return (
          <NextNodesBanner
            key={node.id}
            title={typeof props.title === 'string' ? props.title : undefined}
            description={typeof props.description === 'string' ? props.description : undefined}
            emptyText={typeof props.emptyText === 'string' ? props.emptyText : undefined}
            nodes={nodes}
            onSelectNode={handleSelectNextNode}
          />
        );
      }

      case 'CustomWidgetSlot': {
        const widgetId = String(props.widgetId ?? node.id);
        const bundleUrl =
          typeof props.bundleUrl === 'string'
            ? props.bundleUrl
            : typeof props.url === 'string'
              ? props.url
              : undefined;
        const bundleSource =
          typeof props.bundleSource === 'string' ? props.bundleSource : undefined;
        const expectedIntegrity = String(
          props.expectedIntegrity ?? props.sriHash ?? props.sri_hash ?? '',
        );
        return (
          <CustomWidgetSlot
            key={node.id}
            widgetId={widgetId}
            packId={String(props.packId ?? surface.namespace)}
            expectedIntegrity={expectedIntegrity}
            bundleSource={bundleSource}
            bundleUrl={bundleUrl}
            resolveWidgetUrl={resolveWidgetUrl}
            fetchBundle={fetchWidgetBundle}
            bundleSizeBytes={typeof props.bundleSizeBytes === 'number' ? props.bundleSizeBytes : undefined}
            sdk={fallbackSdk}
            WidgetComponent={customWidgets[widgetId]}
            config={props.config as Record<string, unknown> | undefined}
            baseSnapshot={baseSnapshot}
            draftState={draftState}
            onHandoff={handleSelectNextNode}
            simulateCrash={Boolean(props.simulateCrash)}
          />
        );
      }

      default:
        // Strictly reject unknown/LLM-fabricated dynamic component types via deterministic fallback.
        return (
          <JsonFallbackView
            key={node.id}
            title={t('renderer.unsupportedTitle', { type: node.type })}
            reason={t('renderer.unsupportedReason')}
            data={boundValue ?? props}
          />
        );
    }
  };

  const failedGuardrails = guardrails.filter((g) => !g.passed && g.severity === 'hard_block');

  return (
    <div
      className="fde-stack"
      data-testid={`a2ui-surface-${surface.surfaceId}`}
      data-pack-version={surface.packVersion}
      data-surface-version={surface.surfaceVersion}
      data-readonly={isReadOnly}
    >
      <div className="fde-row-between">
        <div>
          <div className="fde-row">
            <h3 style={{ margin: 0, fontSize: 16 }}>{surface.title}</h3>
            <Badge tone="neutral">
              {surface.namespace} · {surface.packVersion} / {surface.surfaceVersion}
            </Badge>
            {isReadOnly && <Badge tone="purple">{t('common.readOnlySnapshot')}</Badge>}
          </div>
          {surface.description && <div className="fde-muted">{surface.description}</div>}
        </div>
      </div>

      {failedGuardrails.length > 0 && (
        <AlertBanner
          tone="danger"
          title={t('renderer.guardrailAlertTitle', { count: failedGuardrails.length })}
          description={failedGuardrails.map((g) => `${g.name}: ${g.message}`).join(' · ')}
        />
      )}

      {renderNode(surface.root)}
    </div>
  );
}
