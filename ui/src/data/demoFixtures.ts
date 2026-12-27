import type {
  AlertItem,
  ApprovalItem,
  ChatIntentMessage,
  ExecutionRecord,
  WorkspaceState,
} from '../types/a2ui';

export function createDemoWorkspaces(): WorkspaceState[] {
  const storeReplenishSurface = {
    surfaceId: 'store.replenish.surface.v1',
    surfaceVersion: '1.2.0',
    packVersion: '1.4.0',
    namespace: 'store',
    title: 'Store Morning Replenishment & Near-Expiry Discount',
    description: 'Store SH-018 · Parallel POS + WMS stock snapshot · CEL hard floor >= 80% cost',
    root: {
      id: 'root-stack',
      type: 'Stack' as const,
      children: [
        {
          id: 'kpi-grid',
          type: 'Grid' as const,
          props: { columns: 3 },
          children: [
            {
              id: 'kpi-low-stock',
              type: 'MetricKpiCard' as const,
              props: {
                label: 'Low Stock SKUs',
                value: 2,
                unit: 'items',
                delta: 'Urgent',
                trend: 'down',
                tone: 'warning',
              },
            },
            {
              id: 'kpi-cost-floor',
              type: 'MetricKpiCard' as const,
              props: {
                label: 'CEL Margin Floor',
                value: '80%',
                delta: 'Hard Rule',
                tone: 'info',
              },
            },
            {
              id: 'kpi-store',
              type: 'MetricKpiCard' as const,
              props: {
                label: 'Active Store Scope',
                value: 'STORE-SH-018',
                delta: 'Scoped',
                tone: 'success',
              },
            },
          ],
        },
        {
          id: 'replenish-form',
          type: 'FormRenderer' as const,
          props: {
            title: 'Replenishment Header',
            fields: [
              { name: 'storeId', label: 'Store ID', readOnly: true },
              {
                name: 'deliveryWindow',
                label: 'Delivery Slot',
                kind: 'select',
                options: [
                  { label: 'Morning Cold-Chain (06:00)', value: 'morning_06' },
                  { label: 'Afternoon Replenish (14:00)', value: 'afternoon_14' },
                ],
              },
              { name: 'note', label: 'Manager Remark', kind: 'textarea' },
            ],
          },
        },
        {
          id: 'replenish-skus',
          type: 'SkuDataTable' as const,
          bind: 'skus',
          props: {
            title: 'Near-Expiry & Low-Stock SKUs (Stable ID Selection)',
          },
        },
        {
          id: 'evidence-photos',
          type: 'AssetUploader' as const,
          bind: 'evidenceAssets',
          props: {
            title: 'Near-Expiry / Damaged Evidence Photos',
            policy: {
              id: 'store-evidence-r2',
              mode: 'r2_hub_staging',
              allowedMimes: ['image/jpeg', 'image/png', 'image/webp'],
              maxSizeBytes: 10 * 1024 * 1024,
              maxCount: 5,
              ttlSeconds: 86400,
            },
          },
        },
      ],
    },
  };

  const mallFloorSurface = {
    surfaceId: 'mall.floor.surface.v1',
    surfaceVersion: '2.0.1',
    packVersion: '2.1.0',
    namespace: 'mall',
    title: 'Mall Product Listing & Floor Slot Board',
    description: 'Home Channel Floor #3 · R1 Direct-to-OSS Main Images · Stable-ID Slot Reorder',
    root: {
      id: 'mall-root',
      type: 'Stack' as const,
      children: [
        {
          id: 'mall-header-form',
          type: 'FormRenderer' as const,
          props: {
            title: 'Floor Metadata',
            fields: [
              { name: 'floorTitle', label: 'Floor Display Title', required: true },
              { name: 'campaignTag', label: 'Campaign Tag' },
            ],
          },
        },
        {
          id: 'mall-slot-board',
          type: 'FloorSlotBoard' as const,
          bind: 'slots',
          props: {
            title: 'Floor Slot Layout (Stable slotId Focus & Reorder)',
          },
        },
        {
          id: 'mall-main-images',
          type: 'AssetUploader' as const,
          bind: 'productImages',
          props: {
            title: 'Product Main Images (Direct-to-OSS)',
            policy: {
              id: 'mall-oss-r1',
              mode: 'r1_direct_oss',
              allowedMimes: ['image/jpeg', 'image/png', 'image/webp'],
              maxSizeBytes: 5 * 1024 * 1024,
              maxCount: 4,
              directFinalBucket: false,
            },
          },
        },
      ],
    },
  };

  const storeBase = {
    storeId: 'STORE-SH-018',
    deliveryWindow: 'morning_06',
    note: 'Routine morning stock check',
    skus: [
      {
        skuId: 'SKU-MILK-001',
        name: 'Organic Fresh Milk 1L',
        currentStock: 3,
        costPrice: 15,
        salePrice: 22,
        suggestedQty: 24,
      },
      {
        skuId: 'SKU-YOGURT-009',
        name: 'Greek Yogurt 4-Pack',
        currentStock: 5,
        costPrice: 20,
        salePrice: 28,
        suggestedQty: 16,
      },
    ],
    selectedSkuIds: ['SKU-MILK-001'],
    evidenceAssets: [],
  };

  const storeDraft = {
    ...storeBase,
    note: 'Near-expiry batch marked down to 75% for morning clearance',
    skus: [
      {
        skuId: 'SKU-MILK-001',
        name: 'Organic Fresh Milk 1L',
        currentStock: 3,
        costPrice: 15,
        salePrice: 16.5,
        suggestedQty: 30,
      },
      {
        skuId: 'SKU-YOGURT-009',
        name: 'Greek Yogurt 4-Pack',
        currentStock: 5,
        costPrice: 20,
        salePrice: 28,
        suggestedQty: 16,
      },
    ],
  };

  const mallBase = {
    floorTitle: 'Winter Fresh Picks',
    campaignTag: 'NEW_YEAR_2027',
    focusedSlotId: 'slot-hero-01',
    slots: [
      {
        slotId: 'slot-hero-01',
        label: 'Hero Banner Slot A',
        position: 1,
        skuId: 'SKU-CHERRY-88',
        skuName: 'Chilean Cherries 2.5kg',
        badgeText: 'HERO',
      },
      {
        slotId: 'slot-grid-02',
        label: 'Featured Grid Slot B',
        position: 2,
        skuId: 'SKU-MILK-001',
        skuName: 'Organic Fresh Milk 1L',
      },
      {
        slotId: 'slot-grid-03',
        label: 'Featured Grid Slot C',
        position: 3,
        skuId: 'SKU-BERRY-12',
        skuName: 'Dandong Strawberries 500g',
      },
    ],
    productImages: [],
  };

  return [
    {
      workspaceId: 'ws-store-018',
      conversationId: 'conv-demo-1',
      namespace: 'store',
      ownerId: 'u-store-mgr-01',
      packId: 'store-replenish',
      packVersion: '1.4.0',
      surfaceVersion: '1.2.0',
      version: 3,
      isActive: true,
      title: 'Store SH-018 Replenishment',
      status: 'draft',
      surface: storeReplenishSurface,
      baseSnapshot: storeBase,
      draftState: storeDraft,
      guardrails: [
        {
          ruleId: 'cel-margin-floor',
          name: 'Minimum Margin Floor',
          passed: true,
          severity: 'hard_block',
          message: 'All SKU sale_price >= cost_price * 0.80',
          celExpr: 'draft.skus.all(s, s.salePrice >= s.costPrice * 0.8)',
        },
      ],
      updatedAt: '2026-12-27T02:40:00Z',
    },
    {
      workspaceId: 'ws-mall-floor-03',
      conversationId: 'conv-demo-1',
      namespace: 'mall',
      ownerId: 'u-store-mgr-01',
      packId: 'mall-listing',
      packVersion: '2.1.0',
      surfaceVersion: '2.0.1',
      version: 2,
      isActive: false,
      title: 'Mall Floor #3 Listing',
      status: 'draft',
      surface: mallFloorSurface,
      baseSnapshot: mallBase,
      draftState: JSON.parse(JSON.stringify(mallBase)),
      guardrails: [],
      updatedAt: '2026-12-27T02:35:00Z',
    },
  ];
}

export function createDemoApprovals(): ApprovalItem[] {
  const workspaces = createDemoWorkspaces();
  const storeWs = workspaces[0];

  return [
    {
      changeId: 'chg-20261227-001',
      workspaceId: storeWs.workspaceId,
      title: 'Store SH-018 Near-Expiry 75% Markdown',
      namespace: 'store',
      packVersion: '1.4.0',
      surfaceVersion: '1.2.0',
      requester: 'Lin Wei (Store Manager)',
      approverRoute: 'ROUTE_FINANCE_MANAGER',
      status: 'pending',
      requiresHumanConfirm: true,
      summary: 'Discounting SKU-MILK-001 from 22 to 16.5 (75% of retail, above 80% cost floor of 12.0).',
      guardrails: [
        {
          ruleId: 'cel-cost-floor',
          name: 'Cost Floor Guardrail (80%)',
          passed: true,
          severity: 'hard_block',
          message: 'sale_price (16.5) >= cost_price * 0.80 (12.0)',
        },
        {
          ruleId: 'cel-max-qty',
          name: 'Single Replenish Qty Cap',
          passed: true,
          severity: 'hard_block',
          message: 'suggestedQty (30) <= 200',
        },
      ],
      baseSnapshot: storeWs.baseSnapshot,
      frozenSnapshot: storeWs.draftState,
      surface: { ...storeWs.surface, readOnly: true },
      createdAt: '2026-12-27T02:41:00Z',
    },
    {
      changeId: 'chg-20261227-blocked',
      workspaceId: 'ws-store-blocked',
      title: 'Illegal 50% Clearance Below Cost Floor',
      namespace: 'store',
      packVersion: '1.4.0',
      surfaceVersion: '1.2.0',
      requester: 'Chen Yu (Shift Lead)',
      approverRoute: 'ROUTE_FINANCE_MANAGER',
      status: 'pending',
      requiresHumanConfirm: true,
      summary: 'Attempted sale_price 9.5 violates deterministic CEL cost floor (cost 15.0 * 0.8 = 12.0).',
      guardrails: [
        {
          ruleId: 'cel-cost-floor',
          name: 'Cost Floor Guardrail (80%)',
          passed: false,
          severity: 'hard_block',
          message: 'Blocked: SKU-MILK-001 sale_price (9.5) < cost_price * 0.80 (12.0)',
        },
      ],
      baseSnapshot: { skuId: 'SKU-MILK-001', salePrice: 22, costPrice: 15 },
      frozenSnapshot: { skuId: 'SKU-MILK-001', salePrice: 9.5, costPrice: 15 },
      surface: {
        surfaceId: 'store.discount.frozen.v1',
        surfaceVersion: '1.2.0',
        packVersion: '1.4.0',
        namespace: 'store',
        title: 'Frozen Discount Snapshot',
        readOnly: true,
        root: {
          id: 'frozen-form',
          type: 'FormRenderer',
          props: {
            title: 'Frozen Price Fields',
            fields: [
              { name: 'skuId', label: 'SKU ID' },
              { name: 'costPrice', label: 'Cost Price', kind: 'currency' },
              { name: 'salePrice', label: 'Proposed Sale Price', kind: 'currency' },
            ],
          },
        },
      },
      createdAt: '2026-12-27T02:38:00Z',
    },
  ];
}

export function createDemoAlerts(): AlertItem[] {
  return [
    {
      alertId: 'alert-stock-018',
      packId: 'store-replenish',
      triggerId: 'cron.morning_stock_patrol',
      namespace: 'store',
      title: 'Store SH-018 Critical Low Stock: Organic Fresh Milk 1L (3 left)',
      summary: 'Automated 06:00 patrol detected stock 3 < safety threshold 10 and pre-opened draft ws-store-018 with suggested qty 30.',
      severity: 'critical',
      workspaceId: 'ws-store-018',
      suggestedAction: 'Open Pre-filled Draft',
      createdAt: '2026-12-27T02:00:00Z',
    },
  ];
}

export function createDemoExecutions(): ExecutionRecord[] {
  return [
    {
      executionId: 'exec-9001',
      changeId: 'chg-20261226-088',
      workspaceId: 'ws-mall-floor-02',
      title: 'Mall Floor #2 Hero SKU Refresh',
      namespace: 'mall',
      packVersion: '2.1.0',
      status: 'succeeded',
      readbackStatus: 'verified',
      traceId: 'hub-tr-8a91c04f22e1',
      diffCount: 3,
      baseSnapshot: { floorTitle: 'Autumn Specials', heroSku: 'SKU-APPLE-05' },
      finalSnapshot: { floorTitle: 'Winter Fresh Picks', heroSku: 'SKU-CHERRY-88' },
      approvalSteps: [
        {
          id: 's1',
          label: 'CEL Guardrail Evaluation',
          status: 'completed',
          actor: 'cel-go engine',
          timestamp: '2026-12-26 17:10:02',
          detail: 'All 3 deterministic checks passed',
        },
        {
          id: 's2',
          label: 'Human Approval (Merchandising Lead)',
          status: 'completed',
          actor: 'Wang Min',
          timestamp: '2026-12-26 17:12:41',
        },
        {
          id: 's3',
          label: 'Single Write Endpoint + Readback Verify',
          status: 'completed',
          actor: 'mall-api/saveFloor',
          timestamp: '2026-12-26 17:12:43',
          detail: 'Readback matched frozen snapshot hash',
        },
      ],
      createdAt: '2026-12-26T17:10:00Z',
      updatedAt: '2026-12-26T17:12:43Z',
    },
    {
      executionId: 'exec-9002',
      changeId: 'chg-20261227-004',
      workspaceId: 'ws-wms-adj-77',
      title: 'WMS Cold-Chain Stock Write-Off (Batch #2026-12)',
      namespace: 'store',
      packVersion: '1.4.0',
      status: 'manual_review',
      readbackStatus: 'pending',
      businessObjectKey: 'wms:batch:2026-12:STORE-SH-018',
      manualReviewReason:
        'Legacy non-idempotent Java save endpoint timed out after 15s and readback did not observe commit. Object locked against duplicate submission until reconciled in Hub Admin Console.',
      traceId: 'hub-tr-9f30d771ba08',
      diffCount: 2,
      baseSnapshot: { batchQty: 40, writeOffReason: '' },
      finalSnapshot: { batchQty: 32, writeOffReason: 'Cold chain sensor alert' },
      approvalSteps: [
        {
          id: 'm1',
          label: 'CEL Guardrail Evaluation',
          status: 'completed',
          actor: 'cel-go engine',
          timestamp: '2026-12-27 01:40:10',
        },
        {
          id: 'm2',
          label: 'Finance Approval Confirmed',
          status: 'completed',
          actor: 'Zhao Lei',
          timestamp: '2026-12-27 01:42:05',
        },
        {
          id: 'm3',
          label: 'Non-Idempotent Write Timeout → Manual Review Lock',
          status: 'manual_review',
          actor: 'wms-api/adjustStock',
          timestamp: '2026-12-27 01:42:20',
          detail: 'Locked wms:batch:2026-12:STORE-SH-018 — zero automatic retry issued',
        },
      ],
      createdAt: '2026-12-27T01:40:00Z',
      updatedAt: '2026-12-27T01:42:20Z',
    },
  ];
}

export function createDemoMessages(): ChatIntentMessage[] {
  return [
    {
      id: 'msg-1',
      role: 'assistant',
      text: 'Morning patrol flagged 2 low-stock SKUs in Store SH-018. Draft workspace ws-store-018 is ready for review.',
      linkedWorkspaceId: 'ws-store-018',
      linkedWorkspaceTitle: 'Store SH-018 Replenishment',
      timestamp: '02:01',
    },
  ];
}
