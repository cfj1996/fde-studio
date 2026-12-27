import {
  DRAFT_VERSION_SENTINEL,
  type BusinessPack,
  type PackDepsLock,
} from '../types/packContract';

export type BusinessPackV2 = BusinessPack;

export type BenchmarkTemplateId =
  | 'order-refund-pack'
  | 'store-replenish-pack'
  | 'mall-listing-pack';

export interface BenchmarkTemplate {
  id: BenchmarkTemplateId;
  name: string;
  zhName: string;
  subtitle: string;
  packId: string;
  namespace: string;
  capabilityIds: string[];
  highlights: string[];
  createPack: () => BusinessPack;
  createDepsLock: () => PackDepsLock;
}

const ORDER_REFUND_PACK: BusinessPack = {
  manifest: {
    id: 'order-refund-pack',
    name: '售后订单退款审批包',
    namespace: 'order',
    version: DRAFT_VERSION_SENTINEL,
    description:
      '围绕订单与库存实体的售后退款工作台：内置 ¥1000 余额硬护栏、>¥500 财务审批路由、跨包 WMS 库存查询与释放承接边。',
    owner: 'after-sales-fde-team',
  },
  connector_refs: ['order-api'],
  pack_refs: [
    {
      pack_id: 'wms-core',
      semver_range: '^1.2.0',
      alias: 'wms',
    },
  ],
  connectors: {
    'order-api': {
      id: 'order-api',
      name: 'Order & Settlement API',
      env: 'dev',
      base_url: 'https://order-api.dev.internal',
      auth_mode: 'hub_signed_header',
      auth_config: {
        header_prefix: 'X-Order-Hub',
      },
      permission_provider: {
        endpoint_id: 'get_user_perms',
        permissions_expr: 'resp.permissions',
        data_scopes_expr: 'resp.store_ids',
        cache_ttl_seconds: 120,
      },
      resilience: {
        circuit_breaker: {
          failure_threshold: 5,
          open_timeout_seconds: 30,
          half_open_max_requests: 2,
        },
        bulkhead: {
          max_concurrent: 20,
        },
        rate_limit: {
          requests_per_second: 60,
          burst: 15,
        },
      },
      endpoints: {
        get_user_perms: {
          id: 'get_user_perms',
          method: 'GET',
          path: '/api/v1/auth/permissions',
          kind: 'query',
          timeout: '3s',
          description: 'Fetch caller federated permission keys and store data scopes',
        },
        get_order: {
          id: 'get_order',
          method: 'GET',
          path: '/api/v1/orders/{order_id}',
          kind: 'query',
          timeout: '5s',
          description: 'Fetch order detail and refundable balance',
        },
        list_refund_history: {
          id: 'list_refund_history',
          method: 'GET',
          path: '/api/v1/orders/{order_id}/refunds',
          kind: 'query',
          timeout: '5s',
          description: 'List historical refund records for the order',
        },
        submit_refund: {
          id: 'submit_refund',
          method: 'POST',
          path: '/api/v1/orders/{order_id}/refund',
          kind: 'mutation',
          idempotent: false,
          timeout: '10s',
          description: 'Execute single-write order refund disbursement',
        },
        get_refund_receipt: {
          id: 'get_refund_receipt',
          method: 'GET',
          path: '/api/v1/orders/{order_id}/refund/receipt',
          kind: 'query',
          timeout: '4s',
          description: 'Read back refund settlement receipt after commit',
        },
      },
    },
  },
  asset_policies: {
    'refund-evidence': {
      id: 'refund-evidence',
      mode: 'r2_hub_staging',
      staging_prefix: 'refund-evidence/',
      allowed_mimes: ['image/png', 'image/jpeg', 'application/pdf'],
      max_size_bytes: 5 * 1024 * 1024,
      max_count: 4,
      ttl_seconds: 3600,
    },
  },
  capabilities: {
    'order.refund': {
      id: 'order.refund',
      name: '售后订单退款审批',
      description:
        '查询订单余额与跨包仓库预占状态，执行 ¥1000 余额硬护栏校验与 >¥500 财务审批分流，完成后承接 WMS 释放库存。',
      domain: 'after_sales',
      entities: ['order', 'refund', 'sku'],
      required_permissions: {
        connector_id: 'order-api',
        match: 'ALL',
        keys: ['order:read', 'order:refund'],
      },
      approval_permissions: {
        connector_id: 'order-api',
        match: 'ANY',
        keys: ['finance:approve'],
      },
      input_schema: {
        type: 'object',
        required: ['order_id'],
        properties: {
          order_id: { type: 'string', description: '业务订单号' },
          refund_amount: { type: 'number', description: '本次申请退款金额（元）' },
          reason: { type: 'string', description: '退款原因说明' },
        },
      },
      query_pipeline: {
        timeout: '15s',
        steps: [
          {
            id: 'fetch_refund_context',
            op: 'parallel',
            steps: [
              {
                id: 'fetch_order',
                op: 'call',
                connector_id: 'order-api',
                endpoint_id: 'get_order',
                params: { order_id: 'input.order_id' },
                timeout: '4s',
                retry: 1,
              },
              {
                id: 'fetch_history',
                op: 'call',
                connector_id: 'order-api',
                endpoint_id: 'list_refund_history',
                params: { order_id: 'input.order_id' },
                timeout: '4s',
                retry: 1,
                on_error: 'fallback',
                fallback: { records: [] },
              },
              {
                id: 'fetch_wms_stock',
                op: 'call',
                pack_ref: 'wms',
                export_id: 'wms.avail_stock',
                params: { sku_id: 'input.sku_id' },
                timeout: '4s',
                on_error: 'fallback',
                fallback: { avail_qty: 0, reserved_qty: 0 },
              },
            ],
          },
        ],
        output: {
          order_id: 'steps.fetch_order.order_id',
          sku_id: 'steps.fetch_order.primary_sku_id',
          refundable_balance: 'steps.fetch_order.balance',
          refund_history: 'steps.fetch_history.records',
          wms_reserved_qty: 'steps.fetch_wms_stock.reserved_qty',
        },
      },
      surface_id: 'refund_workbench',
      asset_policy: 'refund-evidence',
      atomic_actions: [
        {
          id: 'set_refund_amount',
          description: '按稳定订单主键更新退款金额',
          target_path: 'draft.refund_amount',
          update_expr: 'input.refund_amount',
        },
        {
          id: 'set_refund_reason',
          description: '更新售后退款原因与凭证备注',
          target_path: 'draft.reason',
          update_expr: 'input.reason',
        },
      ],
      guardrails: [
        {
          id: 'refund_balance_and_1000_ceiling',
          expr: 'draft.refund_amount > 0 && draft.refund_amount <= steps.fetch_order.balance && draft.refund_amount <= 1000',
          message: '退款金额必须大于 0，不得超过订单可退余额，且单笔硬上限为 ¥1000',
          source_doc_ref: 'rule-refund-2026#section-2',
        },
      ],
      approval_route_expr:
        'draft.refund_amount > 500 ? "finance_approver" : "after_sales_self_confirm"',
      handoff_edges: [
        {
          id: 'edge_wms_release_stock',
          target: 'wms::wms.release_stock',
          title: '释放预占库存 (WMS)',
          when_expr: 'output.refundable_balance >= 0 && draft.refund_amount > 0',
          param_mapping: {
            order_id: 'output.order_id',
            sku_id: 'output.sku_id',
          },
          intent_hints: ['after_sales_clerk', 'warehouse_ops'],
          preference_weight: 0.92,
        },
      ],
      save_endpoint: {
        connector_id: 'order-api',
        endpoint_id: 'submit_refund',
      },
      readback_endpoint: {
        connector_id: 'order-api',
        endpoint_id: 'get_refund_receipt',
      },
      business_object_key_expr: '"order-refund:" + input.order_id',
      idempotent: false,
      dlp_rules: [
        {
          id: 'mask_buyer_phone',
          condition: 'true',
          path: 'buyer.phone',
          action: 'mask',
          mask_value: '***-****-****',
        },
      ],
      workspace_ttl_seconds: 1800,
      deep_link_url: 'https://merchant.internal/orders/${input.order_id}/refund',
    },
  },
  exports: {
    'order.refund_summary': {
      id: 'order.refund_summary',
      name: '订单可退余额只读摘要',
      description: '供其他能力包只读查询订单可退余额与历史退款记录',
      input_schema: {
        type: 'object',
        required: ['order_id'],
        properties: {
          order_id: { type: 'string' },
        },
      },
      output_schema: {
        type: 'object',
        properties: {
          order_id: { type: 'string' },
          balance: { type: 'number' },
          status: { type: 'string' },
        },
      },
      required_permissions: {
        connector_id: 'order-api',
        match: 'ALL',
        keys: ['order:read'],
      },
      pipeline: {
        timeout: '8s',
        steps: [
          {
            id: 'query_order_balance',
            op: 'call',
            connector_id: 'order-api',
            endpoint_id: 'get_order',
            params: { order_id: 'input.order_id' },
            timeout: '4s',
            retry: 1,
          },
        ],
        output: {
          order_id: 'steps.query_order_balance.order_id',
          balance: 'steps.query_order_balance.balance',
          status: 'steps.query_order_balance.status',
        },
      },
      sample_response: {
        order_id: 'ORD-20261227-001',
        balance: 680,
        status: 'paid',
      },
    },
  },
  surfaces: {
    refund_workbench: {
      id: 'refund_workbench',
      version: '1.0.0',
      title: '售后退款工作台',
      catalog: 'core-v1',
      root: {
        id: 'refund_root',
        type: 'Stack',
        props: { gap: 'md' },
        children: [
          {
            id: 'kpi_refundable_balance',
            type: 'MetricKpiCard',
            bind: 'refundable_balance',
            props: { label: '订单可退余额 (¥)', currency: 'CNY' },
          },
          {
            id: 'refund_form',
            type: 'FormRenderer',
            bind: 'draft',
            props: {
              fields: [
                { name: 'refund_amount', label: '退款金额 (¥)', type: 'number', max: 1000 },
                { name: 'reason', label: '退款原因', type: 'text' },
              ],
            },
          },
          {
            id: 'refund_evidence_upload',
            type: 'AssetUploader',
            bind: 'draft.evidence_assets',
            props: { policyId: 'refund-evidence', label: '售后凭证图片/PDF' },
          },
          {
            id: 'refund_diff',
            type: 'DiffViewer',
            bind: 'draft',
            props: { title: '退款变更核对' },
          },
          {
            id: 'refund_approval_card',
            type: 'ApprovalCard',
            bind: 'approval',
            props: { title: '财务审批快照 (>¥500 触发)' },
          },
          {
            id: 'refund_next_nodes',
            type: 'NextNodesBanner',
            bind: 'suggested_next_nodes',
            props: { title: '提交后推荐承接动作' },
          },
        ],
      },
      actions: [
        {
          id: 'act_submit_refund',
          label: '提交退款申请',
          variant: 'primary',
          action_type: 'commit',
          requires_confirm: true,
          confirm_title: '确认执行退款提交',
          confirm_message: '非幂等资金写操作，若金额 > ¥500 将自动路由财务审批。',
        },
      ],
    },
  },
  knowledge_docs: {
    'rule-refund-2026': {
      doc_id: 'rule-refund-2026',
      title: '2026 商家平台售后退款与财务审批红线规范',
      base_revision: 1,
      required_permissions: {
        connector_id: 'order-api',
        match: 'ALL',
        keys: ['order:read', 'order:refund'],
      },
      data_scopes: ['store_id'],
      linked_entities: ['order', 'refund'],
      linked_capabilities: ['order.refund'],
      anchors: ['section-1', 'section-2', 'section-3'],
      source_path: 'knowledge/rule-refund-2026.md',
      content: [
        '# 2026 商家平台售后退款与财务审批红线规范',
        '',
        '## section-1 适用范围与前置核验',
        '所有门店与客服售后退款必须先核验订单实付可退余额与仓库发货预占状态，严禁绕过余额核对直接打款。',
        '',
        '## section-2 单笔退款硬红线与余额约束',
        '1. 单笔退款金额 `refund_amount` 必须严格大于 0 且小于等于当前订单可退余额 `balance`。',
        '2. 一线工作台单笔退款硬上限为 **¥1000**；超过 ¥1000 须走线下异常财务工单，系统硬护栏直接拦截。',
        '',
        '## section-3 分级财务审批路由',
        '- 退款金额 `<= ¥500`：售后专员自确认后提交。',
        '- 退款金额 `> ¥500` 且 `<= ¥1000`：强制路由 `finance_approver` 财务审批，审批通过后释放 WMS 预占库存。',
      ].join('\n'),
    },
  },
};

const STORE_REPLENISH_PACK: BusinessPack = {
  manifest: {
    id: 'store-replenish-pack',
    name: '门店智能补货与临期调价包',
    namespace: 'store',
    version: DRAFT_VERSION_SENTINEL,
    description:
      '多能力门店运营包：覆盖低库存分页拉取与批量成本价核验（paginate + for_each）、临期商品折扣审批、跨包共享导出与定时/Webhook 主动巡检。',
    owner: 'store-ops-fde-team',
  },
  connector_refs: ['store-erp'],
  pack_refs: [
    {
      pack_id: 'wms-core',
      semver_range: '^1.2.0',
      alias: 'wms',
    },
  ],
  connectors: {
    'store-erp': {
      id: 'store-erp',
      name: 'Store ERP & Pricing System',
      env: 'dev',
      base_url: 'https://store-erp.dev.internal',
      auth_mode: 'oauth_obo',
      permission_provider: {
        endpoint_id: 'get_user_perms',
        permissions_expr: 'resp.permissions',
        data_scopes_expr: 'resp.store_ids',
        cache_ttl_seconds: 180,
      },
      resilience: {
        circuit_breaker: {
          failure_threshold: 5,
          open_timeout_seconds: 25,
          half_open_max_requests: 2,
        },
        bulkhead: {
          max_concurrent: 15,
        },
        rate_limit: {
          requests_per_second: 40,
          burst: 10,
        },
      },
      endpoints: {
        get_user_perms: {
          id: 'get_user_perms',
          method: 'GET',
          path: '/api/v1/perms',
          kind: 'query',
          timeout: '3s',
        },
        list_low_stock_skus: {
          id: 'list_low_stock_skus',
          method: 'GET',
          path: '/api/v1/stores/{store_id}/low-stock',
          kind: 'query',
          timeout: '5s',
          description: 'Paginated list of low-stock store SKUs',
        },
        get_sku_cost_floor: {
          id: 'get_sku_cost_floor',
          method: 'GET',
          path: '/api/v1/skus/{sku_id}/cost-floor',
          kind: 'query',
          timeout: '4s',
          description: 'Query SKU cost floor and margin threshold',
        },
        submit_replenish_order: {
          id: 'submit_replenish_order',
          method: 'POST',
          path: '/api/v1/stores/{store_id}/replenish-orders',
          kind: 'mutation',
          idempotent: true,
          timeout: '10s',
          description: 'Submit store replenishment batch order',
        },
        list_near_expiry_skus: {
          id: 'list_near_expiry_skus',
          method: 'GET',
          path: '/api/v1/stores/{store_id}/near-expiry',
          kind: 'query',
          timeout: '5s',
          description: 'Paginated list of near-expiry store SKUs',
        },
        submit_expiry_discount: {
          id: 'submit_expiry_discount',
          method: 'POST',
          path: '/api/v1/stores/{store_id}/expiry-discounts',
          kind: 'mutation',
          idempotent: true,
          timeout: '10s',
          description: 'Commit near-expiry promotional discount batch',
        },
      },
    },
  },
  capabilities: {
    'store.replenish': {
      id: 'store.replenish',
      name: '门店低库存批量补货',
      description: '分页拉取门店低库存清单，并发检查大仓可用量与成本底线，提交补货单。',
      domain: 'store_operations',
      entities: ['store', 'sku', 'replenish_order'],
      required_permissions: {
        connector_id: 'store-erp',
        match: 'ALL',
        keys: ['store:read', 'replenish:write'],
      },
      approval_permissions: {
        connector_id: 'store-erp',
        match: 'ANY',
        keys: ['store:ops_approve', 'regional:director'],
      },
      query_pipeline: {
        timeout: '20s',
        steps: [
          {
            id: 'fetch_low_stock_pages',
            op: 'paginate',
            connector_id: 'store-erp',
            endpoint_id: 'list_low_stock_skus',
            params: { store_id: 'input.store_id' },
            max_pages: 5,
            cursor_expr: 'resp.next_cursor',
            cursor_param: 'cursor',
            items_path: 'items',
            timeout: '6s',
          },
          {
            id: 'enrich_sku_inventory',
            op: 'for_each',
            items_expr: 'steps.fetch_low_stock_pages.items',
            item_var: 'sku',
            max_items: 30,
            concurrency: 4,
            steps: [
              {
                id: 'lookup_cost_floor',
                op: 'call',
                connector_id: 'store-erp',
                endpoint_id: 'get_sku_cost_floor',
                params: { sku_id: 'item.sku_id' },
                timeout: '3s',
                retry: 1,
              },
              {
                id: 'lookup_dc_stock',
                op: 'call',
                pack_ref: 'wms',
                export_id: 'wms.avail_stock',
                params: { sku_id: 'item.sku_id' },
                timeout: '3s',
                on_error: 'fallback',
                fallback: { avail_qty: 0 },
              },
            ],
          },
        ],
        output: {
          store_id: 'input.store_id',
          items: 'steps.fetch_low_stock_pages.items',
          enriched: 'steps.enrich_sku_inventory',
        },
      },
      surface_id: 'replenish_workbench',
      atomic_actions: [
        {
          id: 'update_replenish_qty',
          description: '按语义 sku_id 调整补货数量',
          target_path: 'draft.items',
          update_expr: 'input.qty',
        },
      ],
      guardrails: [
        {
          id: 'replenish_qty_bounds',
          expr: 'draft.total_qty > 0 && draft.total_qty <= 500',
          message: '单次门店补货总件数必须在 1..500 之间',
          source_doc_ref: 'rule-store-replenish-2026#section-1',
        },
      ],
      approval_route_expr:
        'draft.total_amount > 20000 ? "regional_director" : "store_ops_manager"',
      handoff_edges: [
        {
          id: 'edge_to_expiry_discount',
          target: 'store.expiry_discount',
          title: '处理同门店临期调价',
          when_expr: 'output.near_expiry_count > 0',
          param_mapping: {
            store_id: 'output.store_id',
          },
          intent_hints: ['store_manager', 'fresh_ops'],
          preference_weight: 0.85,
        },
      ],
      save_endpoint: {
        connector_id: 'store-erp',
        endpoint_id: 'submit_replenish_order',
      },
      business_object_key_expr: '"replenish:" + input.store_id + ":" + input.batch_date',
      idempotent: true,
    },
    'store.expiry_discount': {
      id: 'store.expiry_discount',
      name: '门店临期商品折扣调价',
      description: '分页拉取临期商品并按成本底线校验折扣率，提交临期促销批次。',
      domain: 'store_operations',
      entities: ['store', 'sku', 'promo_batch'],
      required_permissions: {
        connector_id: 'store-erp',
        match: 'ALL',
        keys: ['store:read', 'pricing:discount'],
      },
      approval_permissions: {
        connector_id: 'store-erp',
        match: 'ANY',
        keys: ['pricing:approve'],
      },
      query_pipeline: {
        timeout: '18s',
        steps: [
          {
            id: 'fetch_near_expiry',
            op: 'paginate',
            connector_id: 'store-erp',
            endpoint_id: 'list_near_expiry_skus',
            params: { store_id: 'input.store_id' },
            max_pages: 4,
            cursor_expr: 'resp.next_cursor',
            cursor_param: 'cursor',
            items_path: 'items',
            timeout: '5s',
          },
          {
            id: 'check_cost_floor_batch',
            op: 'for_each',
            items_expr: 'steps.fetch_near_expiry.items',
            item_var: 'sku',
            max_items: 25,
            concurrency: 3,
            steps: [
              {
                id: 'fetch_floor_price',
                op: 'call',
                connector_id: 'store-erp',
                endpoint_id: 'get_sku_cost_floor',
                params: { sku_id: 'item.sku_id' },
                timeout: '3s',
                retry: 1,
              },
            ],
          },
        ],
        output: {
          store_id: 'input.store_id',
          expiry_items: 'steps.fetch_near_expiry.items',
          floor_checks: 'steps.check_cost_floor_batch',
        },
      },
      surface_id: 'expiry_discount_workbench',
      atomic_actions: [
        {
          id: 'set_discount_rate',
          description: '按稳定 sku_id 设置临期折扣率',
          target_path: 'draft.discount_rate',
          update_expr: 'input.discount_rate',
        },
      ],
      guardrails: [
        {
          id: 'discount_floor_guardrail',
          expr: 'draft.discount_rate >= 0.5 && draft.discount_rate <= 0.95',
          message: '临期折扣率须控制在 5.0 折至 9.5 折之间，严禁低于底价红线',
          source_doc_ref: 'rule-store-replenish-2026#section-2',
        },
      ],
      approval_route_expr:
        'draft.discount_rate < 0.7 ? "pricing_controller" : "store_manager"',
      handoff_edges: [
        {
          id: 'edge_back_to_replenish',
          target: 'store.replenish',
          title: '核对关联补货需求',
          when_expr: 'output.store_id != ""',
          param_mapping: {
            store_id: 'output.store_id',
          },
          intent_hints: ['store_manager'],
          preference_weight: 0.78,
        },
      ],
      save_endpoint: {
        connector_id: 'store-erp',
        endpoint_id: 'submit_expiry_discount',
      },
      business_object_key_expr: '"expiry-discount:" + input.store_id + ":" + input.batch_date',
      idempotent: true,
    },
  },
  exports: {
    'store.low_stock_snapshot': {
      id: 'store.low_stock_snapshot',
      name: '门店低库存只读快照',
      description: '向供应链或选品包暴露门店低库存只读列表',
      input_schema: {
        type: 'object',
        required: ['store_id'],
        properties: {
          store_id: { type: 'string' },
        },
      },
      output_schema: {
        type: 'object',
        properties: {
          items: { type: 'array' },
        },
      },
      required_permissions: {
        connector_id: 'store-erp',
        match: 'ALL',
        keys: ['store:read'],
      },
      pipeline: {
        timeout: '10s',
        steps: [
          {
            id: 'scan_store_low_stock',
            op: 'paginate',
            connector_id: 'store-erp',
            endpoint_id: 'list_low_stock_skus',
            params: { store_id: 'input.store_id' },
            max_pages: 3,
            cursor_expr: 'resp.next_cursor',
            cursor_param: 'cursor',
            items_path: 'items',
          },
        ],
        output: {
          items: 'steps.scan_store_low_stock.items',
        },
      },
      sample_response: {
        items: [
          { sku_id: 'SKU-1001', name: 'Fresh Milk 1L', current_stock: 4 },
          { sku_id: 'SKU-1002', name: 'Organic Yogurt', current_stock: 6 },
        ],
      },
    },
  },
  surfaces: {
    replenish_workbench: {
      id: 'replenish_workbench',
      version: '1.0.0',
      title: '门店补货工作台',
      catalog: 'core-v1',
      root: {
        id: 'replenish_root',
        type: 'Stack',
        props: { gap: 'md' },
        children: [
          {
            id: 'replenish_sku_table',
            type: 'SkuDataTable',
            bind: 'items',
            props: { title: '低库存待补货清单', rowKey: 'sku_id' },
          },
          {
            id: 'replenish_diff',
            type: 'DiffViewer',
            bind: 'draft',
            props: { title: '补货变更预览' },
          },
          {
            id: 'replenish_next_nodes',
            type: 'NextNodesBanner',
            bind: 'suggested_next_nodes',
            props: { title: '补货完成后承接动作' },
          },
        ],
      },
      actions: [
        {
          id: 'act_submit_replenish',
          label: '提交门店补货单',
          variant: 'primary',
          action_type: 'commit',
          requires_confirm: true,
        },
      ],
    },
    expiry_discount_workbench: {
      id: 'expiry_discount_workbench',
      version: '1.0.0',
      title: '临期商品折扣工作台',
      catalog: 'core-v1',
      root: {
        id: 'expiry_root',
        type: 'Stack',
        props: { gap: 'md' },
        children: [
          {
            id: 'expiry_sku_table',
            type: 'SkuDataTable',
            bind: 'expiry_items',
            props: { title: '临期商品清单', rowKey: 'sku_id' },
          },
          {
            id: 'expiry_form',
            type: 'FormRenderer',
            bind: 'draft',
            props: {
              fields: [
                { name: 'discount_rate', label: '临期折扣率 (0.50-0.95)', type: 'number' },
              ],
            },
          },
          {
            id: 'expiry_next_nodes',
            type: 'NextNodesBanner',
            bind: 'suggested_next_nodes',
            props: { title: '调价完成后承接动作' },
          },
        ],
      },
      actions: [
        {
          id: 'act_submit_expiry_discount',
          label: '提交临期调价',
          variant: 'primary',
          action_type: 'commit',
          requires_confirm: true,
        },
      ],
    },
  },
  triggers: [
    {
      id: 'trig_low_stock_morning',
      type: 'cron',
      schedule: '0 8 * * *',
      pipeline: {
        timeout: '10s',
        steps: [
          {
            id: 'scan_low_stock',
            op: 'call',
            connector_id: 'store-erp',
            endpoint_id: 'list_low_stock_skus',
            params: { store_id: 'input.store_id' },
            timeout: '5s',
            retry: 1,
          },
        ],
        output: {
          count: 'size(steps.scan_low_stock.items)',
        },
      },
      alert_condition: 'steps.scan_low_stock.count > 0',
      capability_id: 'store.replenish',
      channel: 'wecom',
      card_title_expr: '"早班低库存补货预警 (" + string(steps.scan_low_stock.count) + " 个 SKU)"',
      card_summary_expr: '"点击进入门店补货工作台核对补货量"',
      recipients: ['role:store_manager'],
    },
    {
      id: 'trig_near_expiry_webhook',
      type: 'webhook',
      pipeline: {
        timeout: '10s',
        steps: [
          {
            id: 'scan_expiry',
            op: 'call',
            connector_id: 'store-erp',
            endpoint_id: 'list_near_expiry_skus',
            params: { store_id: 'input.store_id' },
            timeout: '5s',
          },
        ],
        output: {
          urgent_count: 'size(steps.scan_expiry.items)',
        },
      },
      alert_condition: 'steps.scan_expiry.urgent_count > 0',
      capability_id: 'store.expiry_discount',
      channel: 'wecom',
      card_title_expr: '"临期商品调价提醒"',
      card_summary_expr: '"检测到 48 小时内到期生鲜商品，请及时折扣出清"',
      recipients: ['role:fresh_ops'],
    },
  ],
  knowledge_docs: {
    'rule-store-replenish-2026': {
      doc_id: 'rule-store-replenish-2026',
      title: '2026 门店补货配额与临期折扣管控规则',
      base_revision: 1,
      required_permissions: {
        connector_id: 'store-erp',
        match: 'ALL',
        keys: ['store:read'],
      },
      data_scopes: ['store_id'],
      linked_entities: ['store', 'sku'],
      linked_capabilities: ['store.replenish', 'store.expiry_discount'],
      anchors: ['section-1', 'section-2'],
      source_path: 'knowledge/rule-store-replenish-2026.md',
      content: [
        '# 2026 门店补货配额与临期折扣管控规则',
        '',
        '## section-1 门店补货单笔上限',
        '单次门店补货总件数上限 500 件；单笔补货总金额超过 ¥20,000 须由大区总监审批。',
        '',
        '## section-2 临期商品折扣底线',
        '生鲜与乳制品临期折扣率区间为 0.50 ~ 0.95；低于 0.70 须由定价风控审批。',
      ].join('\n'),
    },
  },
};

const MALL_LISTING_PACK: BusinessPack = {
  manifest: {
    id: 'mall-listing-pack',
    name: '商城选品上架与实体承接包',
    namespace: 'mall',
    version: DRAFT_VERSION_SENTINEL,
    description:
      '围绕 sku 业务实体构建的选品上架工作台：跨包只读查询 WMS 可售库存，上架完成后按条件推荐 3 条跨包承上启下边。',
    owner: 'merchandising-fde-team',
  },
  connector_refs: ['mall-api'],
  pack_refs: [
    {
      pack_id: 'wms-core',
      semver_range: '^1.2.0',
      alias: 'wms',
    },
    {
      pack_id: 'promo-engine',
      semver_range: '^1.0.0',
      alias: 'promo',
    },
    {
      pack_id: 'store-ops',
      semver_range: '^1.0.0',
      alias: 'storeops',
    },
  ],
  connectors: {
    'mall-api': {
      id: 'mall-api',
      name: 'Mall Catalog & Listing API',
      env: 'dev',
      base_url: 'https://mall-api.dev.internal',
      auth_mode: 'hub_signed_header',
      permission_provider: {
        endpoint_id: 'get_user_perms',
        permissions_expr: 'resp.permissions',
        data_scopes_expr: 'resp.category_ids',
        cache_ttl_seconds: 120,
      },
      resilience: {
        circuit_breaker: {
          failure_threshold: 5,
          open_timeout_seconds: 30,
          half_open_max_requests: 2,
        },
        bulkhead: {
          max_concurrent: 25,
        },
        rate_limit: {
          requests_per_second: 80,
          burst: 20,
        },
      },
      endpoints: {
        get_user_perms: {
          id: 'get_user_perms',
          method: 'GET',
          path: '/api/v1/auth/perms',
          kind: 'query',
          timeout: '3s',
        },
        get_sku_detail: {
          id: 'get_sku_detail',
          method: 'GET',
          path: '/api/v1/skus/{sku_id}',
          kind: 'query',
          timeout: '5s',
          description: 'Fetch catalog SKU attributes and pricing baseline',
        },
        presign_sku_image: {
          id: 'presign_sku_image',
          method: 'POST',
          path: '/api/v1/assets/sku-images/presign',
          kind: 'query',
          timeout: '4s',
          description: 'Issue R1 direct OSS presigned upload token for SKU images',
        },
        upsert_sku: {
          id: 'upsert_sku',
          method: 'PUT',
          path: '/api/v1/skus/{sku_id}',
          kind: 'mutation',
          idempotent: true,
          timeout: '10s',
          description: 'Single-write SKU catalog upsert and listing publication',
        },
        get_sku_readback: {
          id: 'get_sku_readback',
          method: 'GET',
          path: '/api/v1/skus/{sku_id}/status',
          kind: 'query',
          timeout: '4s',
          description: 'Read back published SKU listing status',
        },
      },
    },
  },
  asset_policies: {
    'sku-gallery': {
      id: 'sku-gallery',
      mode: 'r1_direct_oss',
      connector_id: 'mall-api',
      presign_endpoint_id: 'presign_sku_image',
      allowed_mimes: ['image/png', 'image/jpeg', 'image/webp'],
      max_size_bytes: 10 * 1024 * 1024,
      max_count: 8,
      ttl_seconds: 1800,
    },
  },
  capabilities: {
    'mall.upsert_sku': {
      id: 'mall.upsert_sku',
      name: '商品 SKU 选品与上架',
      description:
        '围绕 sku 实体聚合商品档案与 WMS 跨包可售库存，校验毛利护栏后单写落库，并承接库存设置、大促报名与楼层坑位同步。',
      domain: 'merchandising',
      entities: ['sku'],
      required_permissions: {
        connector_id: 'mall-api',
        match: 'ALL',
        keys: ['sku:read', 'sku:write'],
      },
      approval_permissions: {
        connector_id: 'mall-api',
        match: 'ANY',
        keys: ['category:approve'],
      },
      input_schema: {
        type: 'object',
        required: ['sku_id'],
        properties: {
          sku_id: { type: 'string', description: '商品 SKU 编码' },
          sale_price: { type: 'number', description: '商城售价' },
          category: { type: 'string', description: '商品类目' },
        },
      },
      query_pipeline: {
        timeout: '12s',
        steps: [
          {
            id: 'load_sku_and_stock',
            op: 'parallel',
            steps: [
              {
                id: 'fetch_sku_detail',
                op: 'call',
                connector_id: 'mall-api',
                endpoint_id: 'get_sku_detail',
                params: { sku_id: 'input.sku_id' },
                timeout: '4s',
                retry: 1,
              },
              {
                id: 'fetch_wms_avail_stock',
                op: 'call',
                pack_ref: 'wms',
                export_id: 'wms.avail_stock',
                params: { sku_id: 'input.sku_id' },
                timeout: '4s',
                on_error: 'fallback',
                fallback: { avail_qty: 0 },
              },
            ],
          },
        ],
        output: {
          sku_id: 'steps.fetch_sku_detail.sku_id',
          cost_price: 'steps.fetch_sku_detail.cost_price',
          sale_price: 'steps.fetch_sku_detail.sale_price',
          category: 'steps.fetch_sku_detail.category',
          avail_qty: 'steps.fetch_wms_avail_stock.avail_qty',
          listing_status: 'steps.fetch_sku_detail.status',
        },
      },
      surface_id: 'sku_listing_workbench',
      asset_policy: 'sku-gallery',
      atomic_actions: [
        {
          id: 'update_sku_price',
          description: '按语义 sku_id 更新商品售价',
          target_path: 'draft.sale_price',
          update_expr: 'input.sale_price',
        },
        {
          id: 'assign_floor_slot',
          description: '按语义 slot_id 绑定楼层坑位',
          target_path: 'draft.floor_slot_id',
          update_expr: 'input.slot_id',
        },
      ],
      guardrails: [
        {
          id: 'sku_margin_floor',
          expr: 'draft.sale_price >= steps.fetch_sku_detail.cost_price * 1.05',
          message: '商品售价不得低于成本价 105%（毛利保护红线）',
          source_doc_ref: 'rule-mall-listing-2026#section-1',
        },
      ],
      approval_route_expr:
        'draft.sale_price < steps.fetch_sku_detail.cost_price * 1.15 ? "category_manager" : "auto_approve"',
      handoff_edges: [
        {
          id: 'edge_wms_set_stock',
          target: 'wms::wms.set_stock',
          title: '设置商品可售库存 (WMS)',
          when_expr: 'output.avail_qty == 0',
          param_mapping: {
            sku_id: 'output.sku_id',
          },
          intent_hints: ['merchandising', 'warehouse_ops'],
          preference_weight: 0.95,
        },
        {
          id: 'edge_promo_bind_campaign',
          target: 'promo::promo.bind_sku_campaign',
          title: '提报大促/生鲜活动价',
          when_expr: 'output.category == "fresh" || output.sale_price > 0',
          param_mapping: {
            sku_id: 'output.sku_id',
            sale_price: 'output.sale_price',
          },
          intent_hints: ['marketing_ops', 'merchandising'],
          preference_weight: 0.88,
        },
        {
          id: 'edge_store_sync_shelf',
          target: 'storeops::store.sync_floor_slot',
          title: '同步商城楼层陈列坑位',
          when_expr: 'output.listing_status == "active"',
          param_mapping: {
            sku_id: 'output.sku_id',
            category: 'output.category',
          },
          intent_hints: ['display_ops', 'store_manager'],
          preference_weight: 0.82,
        },
      ],
      save_endpoint: {
        connector_id: 'mall-api',
        endpoint_id: 'upsert_sku',
      },
      readback_endpoint: {
        connector_id: 'mall-api',
        endpoint_id: 'get_sku_readback',
      },
      business_object_key_expr: '"sku-listing:" + input.sku_id',
      idempotent: true,
      deep_link_url: 'https://merchant.internal/mall/skus/${input.sku_id}',
    },
  },
  exports: {
    'mall.sku_catalog_read': {
      id: 'mall.sku_catalog_read',
      name: '商品基础档案只读节点',
      description: '供其他业务包按 sku_id 只读查询商品价格与类目',
      input_schema: {
        type: 'object',
        required: ['sku_id'],
        properties: {
          sku_id: { type: 'string' },
        },
      },
      output_schema: {
        type: 'object',
        properties: {
          sku_id: { type: 'string' },
          sale_price: { type: 'number' },
          category: { type: 'string' },
        },
      },
      required_permissions: {
        connector_id: 'mall-api',
        match: 'ALL',
        keys: ['sku:read'],
      },
      pipeline: {
        timeout: '6s',
        steps: [
          {
            id: 'read_sku',
            op: 'call',
            connector_id: 'mall-api',
            endpoint_id: 'get_sku_detail',
            params: { sku_id: 'input.sku_id' },
            timeout: '4s',
            retry: 1,
          },
        ],
        output: {
          sku_id: 'steps.read_sku.sku_id',
          sale_price: 'steps.read_sku.sale_price',
          category: 'steps.read_sku.category',
        },
      },
      sample_response: {
        sku_id: 'SKU-1001',
        sale_price: 29.9,
        category: 'fresh',
      },
    },
  },
  surfaces: {
    sku_listing_workbench: {
      id: 'sku_listing_workbench',
      version: '1.0.0',
      title: '商品选品上架工作台',
      catalog: 'core-v1',
      root: {
        id: 'sku_listing_root',
        type: 'Stack',
        props: { gap: 'md' },
        children: [
          {
            id: 'sku_stock_kpi',
            type: 'MetricKpiCard',
            bind: 'avail_qty',
            props: { label: 'WMS 可售库存 (跨包只读)' },
          },
          {
            id: 'sku_form',
            type: 'FormRenderer',
            bind: 'draft',
            props: {
              fields: [
                { name: 'sale_price', label: '商城售价 (¥)', type: 'number' },
                { name: 'category', label: '类目', type: 'text' },
              ],
            },
          },
          {
            id: 'sku_gallery_uploader',
            type: 'AssetUploader',
            bind: 'draft.images',
            props: { policyId: 'sku-gallery', label: '商品主图 (R1 直传 OSS)' },
          },
          {
            id: 'sku_floor_board',
            type: 'FloorSlotBoard',
            bind: 'floor_slots',
            props: { title: '楼层陈列坑位预览' },
          },
          {
            id: 'sku_next_nodes',
            type: 'NextNodesBanner',
            bind: 'suggested_next_nodes',
            props: { title: '上架后推荐承接节点 (按权限实时过滤)' },
          },
        ],
      },
      actions: [
        {
          id: 'act_upsert_sku',
          label: '保存并上架 SKU',
          variant: 'primary',
          action_type: 'commit',
          requires_confirm: true,
        },
      ],
    },
  },
  knowledge_docs: {
    'rule-mall-listing-2026': {
      doc_id: 'rule-mall-listing-2026',
      title: '2026 商城选品上架与价格毛利合规规范',
      base_revision: 1,
      required_permissions: {
        connector_id: 'mall-api',
        match: 'ALL',
        keys: ['sku:read'],
      },
      data_scopes: ['category_ids'],
      linked_entities: ['sku'],
      linked_capabilities: ['mall.upsert_sku'],
      anchors: ['section-1', 'section-2'],
      source_path: 'knowledge/rule-mall-listing-2026.md',
      content: [
        '# 2026 商城选品上架与价格毛利合规规范',
        '',
        '## section-1 最低毛利护栏',
        '所有上架 SKU 售价必须不低于成本价的 105%；毛利率低于 15% 须提交类目经理审批。',
        '',
        '## section-2 上架后实体承接规范',
        '当 WMS 可售库存为 0 时引导设置库存；生鲜类目引导绑定大促活动；已生效商品引导同步陈列坑位。',
      ].join('\n'),
    },
  },
};

const DEFAULT_LOCK_ORDER_REFUND: PackDepsLock = {
  lock_version: 1,
  generated_at: '2026-12-27T00:00:00Z',
  packs: {
    'wms-core': {
      pack_id: 'wms-core',
      version: '1.4.0',
      exports: {
        'wms.avail_stock': {
          pack_id: 'wms-core',
          export_id: 'wms.avail_stock',
          version: '1.4.0',
          name: 'WMS 可售与预占库存只读查询',
          required_permissions: {
            connector_id: 'wms-api',
            match: 'ALL',
            keys: ['stock:read'],
          },
          sample_response: {
            sku_id: 'SKU-1001',
            avail_qty: 42,
            reserved_qty: 3,
          },
        },
        'wms.release_stock': {
          pack_id: 'wms-core',
          export_id: 'wms.release_stock',
          version: '1.4.0',
          name: '释放预占库存 (Handoff Target)',
          required_permissions: {
            connector_id: 'wms-api',
            match: 'ALL',
            keys: ['stock:write'],
          },
          sample_response: {
            released: true,
          },
        },
      },
    },
  },
};

const DEFAULT_LOCK_STORE_REPLENISH: PackDepsLock = {
  lock_version: 1,
  generated_at: '2026-12-27T00:00:00Z',
  packs: {
    'wms-core': {
      pack_id: 'wms-core',
      version: '1.4.0',
      exports: {
        'wms.avail_stock': {
          pack_id: 'wms-core',
          export_id: 'wms.avail_stock',
          version: '1.4.0',
          name: '大仓可售库存只读查询',
          required_permissions: {
            connector_id: 'wms-api',
            match: 'ALL',
            keys: ['stock:read'],
          },
          sample_response: {
            sku_id: 'SKU-1001',
            avail_qty: 320,
          },
        },
      },
    },
  },
};

const DEFAULT_LOCK_MALL_LISTING: PackDepsLock = {
  lock_version: 1,
  generated_at: '2026-12-27T00:00:00Z',
  packs: {
    'wms-core': {
      pack_id: 'wms-core',
      version: '1.4.0',
      exports: {
        'wms.avail_stock': {
          pack_id: 'wms-core',
          export_id: 'wms.avail_stock',
          version: '1.4.0',
          name: 'WMS 可售库存只读查询',
          required_permissions: {
            connector_id: 'wms-api',
            match: 'ALL',
            keys: ['stock:read'],
          },
          sample_response: {
            sku_id: 'SKU-1001',
            avail_qty: 0,
          },
        },
        'wms.set_stock': {
          pack_id: 'wms-core',
          export_id: 'wms.set_stock',
          version: '1.4.0',
          name: '设置可售库存 (Handoff Target)',
          required_permissions: {
            connector_id: 'wms-api',
            match: 'ALL',
            keys: ['stock:write'],
          },
        },
      },
    },
    'promo-engine': {
      pack_id: 'promo-engine',
      version: '1.1.0',
      exports: {
        'promo.bind_sku_campaign': {
          pack_id: 'promo-engine',
          export_id: 'promo.bind_sku_campaign',
          version: '1.1.0',
          name: '绑定大促活动 (Handoff Target)',
          required_permissions: {
            connector_id: 'promo-api',
            match: 'ALL',
            keys: ['campaign:write'],
          },
        },
      },
    },
    'store-ops': {
      pack_id: 'store-ops',
      version: '1.0.2',
      exports: {
        'store.sync_floor_slot': {
          pack_id: 'store-ops',
          export_id: 'store.sync_floor_slot',
          version: '1.0.2',
          name: '同步楼层陈列坑位 (Handoff Target)',
          required_permissions: {
            connector_id: 'store-api',
            match: 'ALL',
            keys: ['slot:write'],
          },
        },
      },
    },
  },
};

function deepClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

export const BENCHMARK_TEMPLATES: BenchmarkTemplate[] = [
  {
    id: 'order-refund-pack',
    name: 'Order Refund & Finance Approval',
    zhName: '售后退款审批',
    subtitle: 'order.refund · ¥1000 硬护栏 · >¥500 财务审批 · WMS 跨包承接',
    packId: ORDER_REFUND_PACK.manifest.id,
    namespace: ORDER_REFUND_PACK.manifest.namespace,
    capabilityIds: ['order.refund'],
    highlights: [
      '¥1000 余额硬护栏（溯源 rule-refund-2026#section-2）',
      '>¥500 自动路由财务审批',
      'wms-core@^1.2.0 跨包只读 + wms.release_stock 承接边',
      '树形 A2UI 工作台含 NextNodesBanner 与规则知识库权限隔离',
    ],
    createPack: () => deepClone(ORDER_REFUND_PACK),
    createDepsLock: () => deepClone(DEFAULT_LOCK_ORDER_REFUND),
  },
  {
    id: 'store-replenish-pack',
    name: 'Store Replenish & Expiry Discount',
    zhName: '门店补货调价',
    subtitle: 'store.replenish + store.expiry_discount · paginate/for_each · 主动巡检',
    packId: STORE_REPLENISH_PACK.manifest.id,
    namespace: STORE_REPLENISH_PACK.manifest.namespace,
    capabilityIds: ['store.replenish', 'store.expiry_discount'],
    highlights: [
      '单包双能力（补货 + 临期调价）互相承接',
      'paginate + for_each 硬限并发管道',
      'Cron + Webhook 主动巡检 Triggers',
      '对外暴露 store.low_stock_snapshot 只读节点',
    ],
    createPack: () => deepClone(STORE_REPLENISH_PACK),
    createDepsLock: () => deepClone(DEFAULT_LOCK_STORE_REPLENISH),
  },
  {
    id: 'mall-listing-pack',
    name: 'Mall SKU Listing & Entity Handoffs',
    zhName: '商城选品上架',
    subtitle: 'mall.upsert_sku · sku 实体 · wms.avail_stock 跨包只读 · 3 条承接边',
    packId: MALL_LISTING_PACK.manifest.id,
    namespace: MALL_LISTING_PACK.manifest.namespace,
    capabilityIds: ['mall.upsert_sku'],
    highlights: [
      '围绕 sku 实体的 R1 直传主图与楼层陈列工作台',
      '跨包只读引用 wms.avail_stock（带降级回退）',
      '3 条带条件与参数映射的跨包承上启下边',
      '对外暴露 mall.sku_catalog_read 只读节点',
    ],
    createPack: () => deepClone(MALL_LISTING_PACK),
    createDepsLock: () => deepClone(DEFAULT_LOCK_MALL_LISTING),
  },
];

export function createPackFromTemplate(templateId: BenchmarkTemplateId): BusinessPack {
  const tpl = BENCHMARK_TEMPLATES.find((t) => t.id === templateId);
  if (!tpl) {
    throw new Error(`Unknown benchmark template: ${templateId}`);
  }
  return tpl.createPack();
}

export function createDepsLockFromTemplate(templateId: BenchmarkTemplateId): PackDepsLock {
  const tpl = BENCHMARK_TEMPLATES.find((t) => t.id === templateId);
  if (!tpl) {
    throw new Error(`Unknown benchmark template: ${templateId}`);
  }
  return tpl.createDepsLock();
}
