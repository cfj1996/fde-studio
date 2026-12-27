import type {
  ActivateKillSwitchInput,
  ApproveSubmissionPayload,
  AuditQueryFilter,
  AuditRecordDTO,
  CanaryStrategy,
  ConnectorDTO,
  HubEnvironment,
  IdentityOpsSnapshotDTO,
  InstalledPackDTO,
  KeyRotationResultDTO,
  KillSwitchDTO,
  KnowledgeConflictDTO,
  KnowledgeResolutionAction,
  LegacyUserMappingDTO,
  ManualReviewDecision,
  ManualReviewLockDTO,
  PackGovernanceSnapshotDTO,
  PackSubmissionDTO,
  PendingPackReleaseDTO,
  PermissionProbeResultDTO,
  PinnedWorkspaceDTO,
  PlatformAdminDTO,
  PlatformAdminRole,
  RevocationRecordDTO,
  RuleDocumentDTO,
  RuleDocumentRevisionDTO,
  UpsertConnectorInput,
  UpsertKnowledgeDocPayload,
  UpsertLegacyMappingInput,
} from './types';
import { ControlApiError, evaluateEnvMatch, isValidFormalSemver } from './controlErrors';

export interface MockControlState {
  hubEnv: HubEnvironment;
  hubVersion: string;
  replicaCount: number;
  connectors: ConnectorDTO[];
  pendingReleases: PendingPackReleaseDTO[];
  installedPacks: InstalledPackDTO[];
  pinnedWorkspaces: PinnedWorkspaceDTO[];
  legacyMappings: LegacyUserMappingDTO[];
  platformAdmins: PlatformAdminDTO[];
  recentRevocations: RevocationRecordDTO[];
  userEpochs: Record<string, number>;
  auditLogs: AuditRecordDTO[];
  manualReviewLocks: ManualReviewLockDTO[];
  killSwitches: KillSwitchDTO[];
  submissions: PackSubmissionDTO[];
  knowledgeDocs: RuleDocumentDTO[];
  knowledgeRevisions: Record<string, RuleDocumentRevisionDTO[]>;
  traceCounter: number;
}

function createInitialState(hubEnv: HubEnvironment = 'prod'): MockControlState {
  return {
    hubEnv,
    hubVersion: 'hub-1.4.2-rc1',
    replicaCount: 3,
    traceCounter: 100,
    connectors: [
      {
        id: 'mall-api',
        name: 'Mall Commerce Core (Java)',
        systemDomain: 'ecommerce',
        env: 'prod',
        baseUrl: 'https://mall-core.internal.corp/api',
        authMode: 'oauth_obo',
        assetPolicy: 'r1_direct_oss',
        secretEnvelope: {
          cipher: 'AES-256-GCM',
          kmsKeyAlias: 'kms/hub-prod-connectors',
          keyVersion: 4,
          encryptedAt: '2026-12-20T03:15:00Z',
          lastRotatedBy: 'sec-admin-01',
          plaintextStored: false,
        },
        permissionProvider: {
          endpoint: '/internal/v1/auth/getUserPermissions',
          celExtractor: 'resp.data.permKeys',
          cacheTtlSeconds: 180,
          failClosed: true,
          status: 'healthy',
          lastProbeAt: '2026-12-27T02:40:00Z',
          lastProbeLatencyMs: 28,
        },
        resilience: {
          circuitBreakerState: 'closed',
          failureThreshold: 5,
          cooldownSeconds: 30,
          bulkheadMaxConcurrent: 40,
          rateLimitRps: 120,
          rateLimitBurst: 200,
        },
        updatedAt: '2026-12-25T10:00:00Z',
      },
      {
        id: 'wms-api',
        name: 'WMS Warehouse & Dispatch (Java)',
        systemDomain: 'supply-chain',
        env: 'prod',
        baseUrl: 'https://wms.internal.corp/v2',
        authMode: 'hub_signed_header',
        assetPolicy: 'r2_hub_staging',
        secretEnvelope: {
          cipher: 'AES-256-GCM',
          kmsKeyAlias: 'kms/hub-prod-connectors',
          keyVersion: 3,
          encryptedAt: '2026-12-18T08:00:00Z',
          lastRotatedBy: 'sec-admin-01',
          plaintextStored: false,
        },
        permissionProvider: {
          endpoint: '/wms/auth/user-permissions',
          celExtractor: 'resp.permissions',
          cacheTtlSeconds: 120,
          failClosed: true,
          status: 'healthy',
          lastProbeAt: '2026-12-27T02:41:00Z',
          lastProbeLatencyMs: 41,
        },
        resilience: {
          circuitBreakerState: 'closed',
          failureThreshold: 4,
          cooldownSeconds: 45,
          bulkheadMaxConcurrent: 25,
          rateLimitRps: 60,
          rateLimitBurst: 100,
        },
        updatedAt: '2026-12-24T14:22:00Z',
      },
      {
        id: 'finance-api',
        name: 'Finance Pricing & Settlement (Java)',
        systemDomain: 'finance',
        env: 'prod',
        baseUrl: 'https://fin-ledger.internal.corp/api',
        authMode: 'service_account',
        assetPolicy: 'r2_hub_staging',
        secretEnvelope: {
          cipher: 'AES-256-GCM',
          kmsKeyAlias: 'kms/hub-prod-connectors',
          keyVersion: 6,
          encryptedAt: '2026-12-22T01:05:00Z',
          lastRotatedBy: 'sec-admin-01',
          plaintextStored: false,
        },
        permissionProvider: {
          endpoint: '/fin/v1/iam/getUserPermissions',
          celExtractor: 'resp.result.keys',
          cacheTtlSeconds: 120,
          failClosed: true,
          status: 'healthy',
          lastProbeAt: '2026-12-27T02:42:00Z',
          lastProbeLatencyMs: 34,
        },
        resilience: {
          circuitBreakerState: 'half_open',
          failureThreshold: 3,
          cooldownSeconds: 60,
          bulkheadMaxConcurrent: 15,
          rateLimitRps: 30,
          rateLimitBurst: 45,
        },
        updatedAt: '2026-12-26T07:10:00Z',
      },
      {
        id: 'pos-legacy-api',
        name: 'Store POS Legacy Gateway (Java 8)',
        systemDomain: 'store-ops',
        env: 'prod',
        baseUrl: 'https://pos-gw.internal.corp/legacy',
        authMode: 'hub_signed_header',
        assetPolicy: 'r2_hub_staging',
        secretEnvelope: {
          cipher: 'AES-256-GCM',
          kmsKeyAlias: 'kms/hub-prod-connectors',
          keyVersion: 2,
          encryptedAt: '2026-12-10T04:00:00Z',
          lastRotatedBy: 'ops-lead-02',
          plaintextStored: false,
        },
        permissionProvider: {
          endpoint: '/pos/perm/list',
          celExtractor: 'resp.keys',
          cacheTtlSeconds: 120,
          failClosed: true,
          status: 'degraded_fail_closed',
          lastProbeAt: '2026-12-27T02:44:00Z',
          lastProbeLatencyMs: 3012,
        },
        resilience: {
          circuitBreakerState: 'open',
          failureThreshold: 3,
          cooldownSeconds: 60,
          bulkheadMaxConcurrent: 10,
          rateLimitRps: 20,
          rateLimitBurst: 30,
        },
        updatedAt: '2026-12-27T02:44:00Z',
      },
    ],
    pendingReleases: [
      {
        releaseId: 'rel-20261227-01',
        packId: 'store-replenish',
        namespace: 'store-replenish',
        version: '2.2.0',
        surfaceVersion: '2.2.0',
        submittedBy: 'fde-zhang',
        submittedAt: '2026-12-27T01:20:00Z',
        changeSummary:
          'Add expiry-date markdown CEL floor guardrail (>= 80% cost) and batch SKU preview.',
        capabilitiesCount: 4,
        celGuardrailsCount: 3,
        staticCheckPassed: true,
        connectorBindings: [
          { connectorId: 'wms-api', requiredEnv: 'prod' },
          { connectorId: 'finance-api', requiredEnv: 'prod' },
        ],
      },
      {
        releaseId: 'rel-20261227-02',
        packId: 'mall-promo-flash',
        namespace: 'mall-promo-flash',
        version: '1.0.0-rc1',
        surfaceVersion: '1.0.0',
        submittedBy: 'fde-lin',
        submittedAt: '2026-12-27T02:05:00Z',
        changeSummary:
          'Flash-sale floor layout quick-swap (accidentally bound to dev mall-api endpoint).',
        capabilitiesCount: 2,
        celGuardrailsCount: 2,
        staticCheckPassed: true,
        connectorBindings: [
          { connectorId: 'mall-api', requiredEnv: 'dev' },
          { connectorId: 'wms-api', requiredEnv: 'prod' },
        ],
      },
    ],
    installedPacks: [
      {
        packId: 'store-replenish',
        namespace: 'store-replenish',
        env: 'prod',
        activeVersion: '2.1.0',
        previousVersion: '2.0.3',
        canaryVersion: null,
        canaryStrategy: null,
        status: 'active',
        connectorSlots: ['wms-api', 'finance-api'],
        installedAt: '2026-12-21T09:30:00Z',
        installedBy: 'sec-admin-01',
      },
      {
        packId: 'mall-listing',
        namespace: 'mall-listing',
        env: 'prod',
        activeVersion: '1.5.2',
        previousVersion: '1.5.1',
        canaryVersion: '1.6.0-beta',
        canaryStrategy: {
          mode: 'stores',
          targets: ['STORE-SH-001', 'STORE-SH-014'],
          percentage: 15,
        },
        status: 'canary',
        connectorSlots: ['mall-api', 'wms-api'],
        installedAt: '2026-12-24T11:00:00Z',
        installedBy: 'ops-lead-02',
      },
      {
        packId: 'order-aftersales',
        namespace: 'order-aftersales',
        env: 'prod',
        activeVersion: '1.0.0',
        previousVersion: null,
        canaryVersion: null,
        canaryStrategy: null,
        status: 'active',
        connectorSlots: ['mall-api', 'finance-api'],
        installedAt: '2026-12-19T10:00:00Z',
        installedBy: 'sec-admin-01',
      },
    ],
    pinnedWorkspaces: [
      {
        workspaceId: 'ws-90418a',
        ownerId: 'u-store-mgr-08',
        ownerName: 'Chen Wei (Store #008)',
        packId: 'store-replenish',
        pinnedPackVersion: '2.1.0',
        pinnedSurfaceVersion: '2.1.0',
        status: 'pending_approval',
        updatedAt: '2026-12-27T02:18:00Z',
        compatibleWithActive: true,
      },
      {
        workspaceId: 'ws-90402b',
        ownerId: 'u-merch-19',
        ownerName: 'Liu Yang (Merch Ops)',
        packId: 'mall-listing',
        pinnedPackVersion: '1.5.1',
        pinnedSurfaceVersion: '1.5.0',
        status: 'draft',
        updatedAt: '2026-12-26T22:45:00Z',
        compatibleWithActive: true,
      },
      {
        workspaceId: 'ws-90425c',
        ownerId: 'u-store-mgr-01',
        ownerName: 'Sun Min (Store #001)',
        packId: 'mall-listing',
        pinnedPackVersion: '1.6.0-beta',
        pinnedSurfaceVersion: '1.6.0',
        status: 'draft',
        updatedAt: '2026-12-27T02:35:00Z',
        compatibleWithActive: true,
      },
    ],
    legacyMappings: [
      {
        id: 'map-001',
        hubUserId: 'u-store-mgr-08',
        displayName: 'Chen Wei',
        connectorId: 'wms-api',
        legacyEmployeeId: 'WMS_EMP_88012',
        siteId: 'STORE-HZ-008',
        updatedAt: '2026-12-20T08:15:00Z',
      },
      {
        id: 'map-002',
        hubUserId: 'u-warehouse-04',
        displayName: 'Zhao Lei',
        connectorId: 'wms-api',
        legacyEmployeeId: 'WMS_EMP_44109',
        siteId: 'WH-EAST-02',
        updatedAt: '2026-12-22T12:00:00Z',
      },
      {
        id: 'map-003',
        hubUserId: 'u-store-mgr-01',
        displayName: 'Sun Min',
        connectorId: 'pos-legacy-api',
        legacyEmployeeId: 'POS_OP_1001',
        siteId: 'STORE-SH-001',
        updatedAt: '2026-12-23T09:45:00Z',
      },
    ],
    platformAdmins: [
      {
        userId: 'sec-admin-01',
        displayName: 'Wang Security',
        email: 'wang.sec@enterprise.corp',
        role: 'platform_admin',
        pe: 1,
        lastActiveAt: '2026-12-27T02:45:00Z',
      },
      {
        userId: 'ops-lead-02',
        displayName: 'Li PlatformOps',
        email: 'li.ops@enterprise.corp',
        role: 'operator',
        pe: 2,
        lastActiveAt: '2026-12-27T01:55:00Z',
      },
      {
        userId: 'audit-compliance-01',
        displayName: 'Zhou Compliance',
        email: 'zhou.audit@enterprise.corp',
        role: 'auditor',
        pe: 1,
        lastActiveAt: '2026-12-26T18:10:00Z',
      },
    ],
    userEpochs: {
      'u-store-mgr-08': 3,
      'u-merch-19': 1,
      'u-warehouse-04': 2,
      'sec-admin-01': 1,
      'ops-lead-02': 2,
      'audit-compliance-01': 1,
    },
    recentRevocations: [
      {
        id: 'rev-001',
        userId: 'u-former-ops-99',
        previousPe: 4,
        newPe: 5,
        revokedBy: 'sec-admin-01',
        revokedAt: '2026-12-26T16:12:00Z',
        reason: 'Offboarding immediate token invalidation',
        effectiveWithinSeconds: 3,
        traceId: 'hub-tr-991042',
      },
    ],
    manualReviewLocks: [
      {
        changeId: 'chg-77210',
        businessObjectKey: 'wms:replenish_order:PO-20261227-0088',
        packId: 'store-replenish',
        capabilityId: 'submit_replenish_order',
        connectorId: 'wms-api',
        actorId: 'u-store-mgr-08',
        traceId: 'hub-tr-882410',
        lockedAt: '2026-12-27T02:11:09Z',
        timeoutReason:
          'Downstream Java save API timed out after 12000ms on non-idempotent endpoint (idempotent: false).',
        readbackResult:
          'Inconclusive: readback GET /wms/orders/PO-20261227-0088 returned 404 while DB commit lock was active.',
        frozenDiff: {
          before: { orderStatus: 'DRAFT', totalQty: 0, warehouseId: 'WH-EAST-02' },
          after: {
            orderStatus: 'SUBMITTED',
            totalQty: 180,
            warehouseId: 'WH-EAST-02',
            skuCount: 6,
          },
        },
        status: 'locked',
      },
      {
        changeId: 'chg-77188',
        businessObjectKey: 'finance:markdown_batch:MK-20261226-041',
        packId: 'store-replenish',
        capabilityId: 'adjust_expiry_price',
        connectorId: 'finance-api',
        actorId: 'u-store-mgr-01',
        traceId: 'hub-tr-881905',
        lockedAt: '2026-12-26T20:40:12Z',
        timeoutReason:
          'Connection reset during finance-api settlement commit (idempotent: false).',
        readbackResult:
          'Verified with Finance DBA: transaction rolled back cleanly in Oracle ledger.',
        frozenDiff: {
          before: { sku: 'SKU-4019', priceCents: 2990, discountRate: 1.0 },
          after: { sku: 'SKU-4019', priceCents: 2450, discountRate: 0.82 },
        },
        status: 'resolved_aborted',
        resolvedBy: 'sec-admin-01',
        resolvedAt: '2026-12-26T21:05:44Z',
        resolutionNote: 'INC-4092 confirmed no ledger row persisted; unlocked for re-stage.',
      },
    ],
    killSwitches: [
      {
        id: 'ks-global',
        scope: 'global',
        targetId: '*',
        targetLabel: 'Global Enterprise Hub (All Packs & Capabilities)',
        mode: 'readonly',
        active: false,
        reason: '',
        activatedBy: '',
        activatedAt: null,
      },
      {
        id: 'ks-pack-store-replenish',
        scope: 'pack',
        targetId: 'store-replenish',
        targetLabel: 'Pack: store-replenish',
        mode: 'readonly',
        active: false,
        reason: '',
        activatedBy: '',
        activatedAt: null,
      },
      {
        id: 'ks-pack-mall-listing',
        scope: 'pack',
        targetId: 'mall-listing',
        targetLabel: 'Pack: mall-listing',
        mode: 'disabled',
        active: false,
        reason: '',
        activatedBy: '',
        activatedAt: null,
      },
      {
        id: 'ks-cap-adjust-price',
        scope: 'capability',
        targetId: 'store-replenish::adjust_expiry_price',
        targetLabel: 'Capability: store-replenish::adjust_expiry_price',
        mode: 'disabled',
        active: false,
        reason: '',
        activatedBy: '',
        activatedAt: null,
      },
      {
        id: 'ks-cap-publish-sku',
        scope: 'capability',
        targetId: 'mall-listing::publish_sku_floor',
        targetLabel: 'Capability: mall-listing::publish_sku_floor',
        mode: 'readonly',
        active: false,
        reason: '',
        activatedBy: '',
        activatedAt: null,
      },
    ],
    auditLogs: [
      {
        id: 'aud-5001',
        timestamp: '2026-12-27T02:11:10Z',
        traceId: 'hub-tr-882410',
        traceparent: '00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01',
        actorId: 'u-store-mgr-08',
        packId: 'store-replenish',
        capabilityId: 'submit_replenish_order',
        connectorId: 'wms-api',
        actionType: 'APPROVAL_EXECUTE_TIMEOUT',
        outcome: 'manual_review',
        piiMasked: true,
        summary:
          'Non-idempotent write timed out; locked business_object_key wms:replenish_order:PO-20261227-0088.',
        diffSnapshot: {
          before: {
            orderStatus: 'DRAFT',
            contactPhone: '138****9021',
            totalQty: 0,
          },
          after: {
            orderStatus: 'PENDING_MANUAL_REVIEW',
            contactPhone: '138****9021',
            totalQty: 180,
          },
          maskedFields: ['contactPhone', 'supplierBankAccount'],
          strippedHeaders: ['Authorization', 'X-Hub-Sig', 'Cookie'],
        },
      },
      {
        id: 'aud-5002',
        timestamp: '2026-12-27T01:48:22Z',
        traceId: 'hub-tr-882301',
        traceparent: '00-8ac12f3577b34da6a3ce929d0e0e9112-00f067aa0ba911c3-01',
        actorId: 'u-store-mgr-01',
        packId: 'store-replenish',
        capabilityId: 'adjust_expiry_price',
        connectorId: 'finance-api',
        actionType: 'CEL_GUARDRAIL_BLOCK',
        outcome: 'blocked_cel',
        piiMasked: true,
        summary:
          'Deterministic cel-go guardrail rejected discount 0.72 < 0.80 cost floor before approval stage.',
        diffSnapshot: {
          before: { sku: 'SKU-9910', priceCents: 5000, floorCents: 4000 },
          after: { sku: 'SKU-9910', attemptedPriceCents: 3600, floorCents: 4000 },
          maskedFields: ['operatorIdCard'],
          strippedHeaders: ['Authorization', 'Cookie'],
        },
      },
      {
        id: 'aud-5003',
        timestamp: '2026-12-27T01:12:04Z',
        traceId: 'hub-tr-882115',
        traceparent: '00-3ef82a1901b34da6a3ce929d0e0e7740-00f067aa0ba955a1-01',
        actorId: 'u-merch-19',
        packId: 'mall-listing',
        capabilityId: 'publish_sku_floor',
        connectorId: 'mall-api',
        actionType: 'APPROVAL_COMMIT_READBACK',
        outcome: 'committed',
        piiMasked: true,
        summary:
          'Single-write-endpoint committed floor slot update and readback matched version 14.',
        diffSnapshot: {
          before: { floorId: 'FL-HOME-02', slotIds: ['SKU-101', 'SKU-102'] },
          after: { floorId: 'FL-HOME-02', slotIds: ['SKU-102', 'SKU-101'] },
          maskedFields: ['approverPhone'],
          strippedHeaders: ['Authorization', 'X-Hub-Sig'],
        },
      },
      {
        id: 'aud-5004',
        timestamp: '2026-12-27T00:55:19Z',
        traceId: 'hub-tr-882002',
        traceparent: '00-9de01f3577b34da6a3ce929d0e0e1299-00f067aa0ba988d0-01',
        actorId: 'u-store-mgr-08',
        packId: 'store-pos',
        capabilityId: 'sync_pos_price',
        connectorId: 'pos-legacy-api',
        actionType: 'PERMISSION_FAIL_CLOSED',
        outcome: 'denied_permission',
        piiMasked: true,
        summary:
          'pos-legacy-api permission provider timed out; Fail-Closed denied execution without degrading other connectors.',
        diffSnapshot: {
          before: { permissionCheck: 'pos-legacy-api::pos:price:write' },
          after: { decision: 'DENY_FAIL_CLOSED', circuitBreaker: 'open' },
          maskedFields: ['employeeMobile'],
          strippedHeaders: ['Authorization', 'X-Hub-Sig'],
        },
      },
    ],
    knowledgeDocs: [
      {
        doc_id: 'rule-refund-2026',
        title: '2026 After-Sales Refund Policy (order.refund)',
        content_md:
          '# 2026 After-Sales Refund Policy\n\n## Section 1: Refundable Balance Floor\nRefund amount MUST NEVER exceed `order.refundable_balance` (hard CEL guardrail).\n\n## Section 2: Finance Approval Threshold\n**Live Online Hot-Edit (v2):** Any refund exceeding **¥300** requires Finance Director dual-signoff before execution.',
        revision: 2,
        required_permissions: ['mall-api::order:refund:read', 'finance-api::refund:policy:read'],
        data_scopes: ['store_ids', 'legal_entities'],
        linked_entities: ['order', 'refund_ticket'],
        linked_capabilities: ['order.refund'],
        source: 'admin_hot_edit',
        updated_by: 'ops-lead-02',
        updated_at: '2026-12-26T14:20:00Z',
        pack_id: 'order-aftersales',
      },
      {
        doc_id: 'rule-promo-2026',
        title: '2026 Mega Promo Pricing & Floor Policy',
        content_md:
          '# 2026 Mega Promo Pricing Policy\n\n## Section 1: Margin Floor\nPromotional markdown price must stay >= 80% of SKU landed cost (`sku.price >= sku.cost * 0.80`).',
        revision: 1,
        required_permissions: ['mall-api::pricing:rule'],
        data_scopes: ['store_ids'],
        linked_entities: ['sku', 'promo_floor'],
        linked_capabilities: ['mall.upsert_sku', 'store.replenish'],
        source: 'pack_import',
        updated_by: 'sec-admin-01',
        updated_at: '2026-12-21T09:30:00Z',
        pack_id: 'mall-listing',
      },
      {
        doc_id: 'rule-replenish-expiry',
        title: 'Store Fresh Expiry Markdown SOP',
        content_md:
          '# Fresh Expiry Markdown SOP\n\n## Section 1: Near-Expiry Window\nFresh SKUs within 48h of expiry may be marked down up to 20% with store manager approval.',
        revision: 1,
        required_permissions: ['wms-api::stock:read', 'finance-api::fin:markdown:stage'],
        data_scopes: ['store_ids', 'warehouse_ids'],
        linked_entities: ['sku', 'replenish_order'],
        linked_capabilities: ['store.replenish'],
        source: 'pack_import',
        updated_by: 'sec-admin-01',
        updated_at: '2026-12-21T09:30:00Z',
        pack_id: 'store-replenish',
      },
    ],
    knowledgeRevisions: {
      'rule-refund-2026': [
        {
          doc_id: 'rule-refund-2026',
          revision: 2,
          title: '2026 After-Sales Refund Policy (order.refund)',
          content_md:
            '# 2026 After-Sales Refund Policy\n\n## Section 1: Refundable Balance Floor\nRefund amount MUST NEVER exceed `order.refundable_balance` (hard CEL guardrail).\n\n## Section 2: Finance Approval Threshold\n**Live Online Hot-Edit (v2):** Any refund exceeding **¥300** requires Finance Director dual-signoff before execution.',
          required_permissions: ['mall-api::order:refund:read', 'finance-api::refund:policy:read'],
          data_scopes: ['store_ids', 'legal_entities'],
          linked_entities: ['order', 'refund_ticket'],
          source: 'admin_hot_edit',
          changed_by: 'ops-lead-02',
          changed_at: '2026-12-26T14:20:00Z',
          change_note: 'Holiday risk hot-edit: lowered finance approval threshold from ¥500 to ¥300.',
        },
        {
          doc_id: 'rule-refund-2026',
          revision: 1,
          title: '2026 After-Sales Refund Policy (order.refund)',
          content_md:
            '# 2026 After-Sales Refund Policy\n\n## Section 1: Refundable Balance Floor\nRefund amount MUST NEVER exceed `order.refundable_balance` (hard CEL guardrail).\n\n## Section 2: Finance Approval Threshold\nAny refund exceeding **¥500** requires Finance Director dual-signoff before execution.',
          required_permissions: ['mall-api::order:refund:read', 'finance-api::refund:policy:read'],
          data_scopes: ['store_ids', 'legal_entities'],
          linked_entities: ['order', 'refund_ticket'],
          source: 'pack_import',
          changed_by: 'sec-admin-01',
          changed_at: '2026-12-19T10:00:00Z',
          change_note: 'Initial import from order-aftersales v1.0.0.',
        },
      ],
      'rule-promo-2026': [
        {
          doc_id: 'rule-promo-2026',
          revision: 1,
          title: '2026 Mega Promo Pricing & Floor Policy',
          content_md:
            '# 2026 Mega Promo Pricing Policy\n\n## Section 1: Margin Floor\nPromotional markdown price must stay >= 80% of SKU landed cost (`sku.price >= sku.cost * 0.80`).',
          required_permissions: ['mall-api::pricing:rule'],
          data_scopes: ['store_ids'],
          linked_entities: ['sku', 'promo_floor'],
          source: 'pack_import',
          changed_by: 'sec-admin-01',
          changed_at: '2026-12-21T09:30:00Z',
          change_note: 'Initial import from mall-listing v1.5.0.',
        },
      ],
      'rule-replenish-expiry': [
        {
          doc_id: 'rule-replenish-expiry',
          revision: 1,
          title: 'Store Fresh Expiry Markdown SOP',
          content_md:
            '# Fresh Expiry Markdown SOP\n\n## Section 1: Near-Expiry Window\nFresh SKUs within 48h of expiry may be marked down up to 20% with store manager approval.',
          required_permissions: ['wms-api::stock:read', 'finance-api::fin:markdown:stage'],
          data_scopes: ['store_ids', 'warehouse_ids'],
          linked_entities: ['sku', 'replenish_order'],
          source: 'pack_import',
          changed_by: 'sec-admin-01',
          changed_at: '2026-12-21T09:30:00Z',
          change_note: 'Initial import from store-replenish v2.1.0.',
        },
      ],
    },
    submissions: [
      {
        id: 'sub-20261227-001',
        pack_id: 'order-aftersales',
        namespace: 'order-aftersales',
        draft_version: '0.0.0-draft',
        formal_version: null,
        target_env: null,
        status: 'pending_review',
        submitted_by: 'fde-chen',
        submitted_at: '2026-12-27T03:15:00Z',
        change_summary:
          'Add order.refund capability with refundable-balance CEL guardrail, finance approval routing, cross-pack wms.release_stock handoff, and precompiled refund-evidence widget.',
        archive_sha256: 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855',
        archive_size_bytes: 184320,
        validation_checks: [
          {
            id: 'gate-1-validate',
            name: '1. fde-cli validate Static Compile',
            passed: true,
            detail: '0 errors · DAG acyclic, read-only exports verified, CEL types valid, single-write enforced.',
          },
          {
            id: 'gate-2-widget',
            name: '2. CustomWidgetSlot Vite Precompile & SRI',
            passed: true,
            detail: '1 widget (refund-evidence): gzip 42.6 KB <= 300 KB, real SHA-256 SRI, AST 0 forbidden APIs.',
          },
          {
            id: 'gate-3-secrets',
            name: '3. Secret & Dirty-File Scan',
            passed: true,
            detail: '0 hits · .fde-local.json, tokens, private keys, and AI keys excluded from archive.',
          },
          {
            id: 'gate-4-kb-perms',
            name: '4. Rule KB required_permissions Mandate',
            passed: true,
            detail: 'All 1 knowledge/*.md docs declare non-empty federated permission keys.',
          },
          {
            id: 'gate-5-sim',
            name: '5. Local Simulation Fixtures Summary',
            passed: true,
            detail: '4/4 regression scenarios passed (normal refund, CEL block, approval route, non-idempotent timeout lock).',
          },
        ],
        simulation_summary: {
          total_cases: 4,
          passed_cases: 4,
          failed_cases: 0,
          last_run_at: '2026-12-27T03:10:00Z',
          scenarios: [
            {
              name: '¥120 standard refund',
              capability_id: 'order.refund',
              status: 'passed',
              note: 'Readback matched + NextNodesBanner emitted wms.release_stock',
            },
            {
              name: '¥1500 exceeds balance CEL guardrail',
              capability_id: 'order.refund',
              status: 'passed',
              note: 'Blocked before downstream write with citation rule-refund-2026#section-1',
            },
            {
              name: '¥600 finance approval route',
              capability_id: 'order.refund',
              status: 'passed',
              note: 'Routed to finance_director_approval queue',
            },
            {
              name: 'Non-idempotent save timeout lock',
              capability_id: 'order.refund',
              status: 'passed',
              note: 'retry=0 enforced; business_object_key locked to manual_review',
            },
          ],
        },
        pack_diff: {
          previous_version: '1.0.0',
          capabilities_added: ['order.refund'],
          capabilities_modified: ['order.query_detail'],
          capabilities_removed: [],
          guardrails_summary: [
            'refund_amount <= order.refundable_balance (source: rule-refund-2026#section-1)',
            'refund_amount > 500 -> finance_director_approval (source: rule-refund-2026#section-2)',
          ],
          connector_refs: ['mall-api', 'finance-api'],
          pack_refs: ['wms-core@^1.2.0'],
          widgets_bundled: [
            {
              slot_id: 'refund-evidence',
              sri_hash: 'sha256-9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08',
              gzip_kb: 42.6,
            },
          ],
        },
        knowledge_docs: [
          {
            doc_id: 'rule-refund-2026',
            title: '2026 After-Sales Refund Policy (order.refund)',
            base_revision: 1,
            content_md:
              '# 2026 After-Sales Refund Policy\n\n## Section 1: Refundable Balance Floor\nRefund amount MUST NEVER exceed `order.refundable_balance` (hard CEL guardrail).\n\n## Section 2: Finance Approval Threshold\nAny refund exceeding **¥500** requires Finance Director dual-signoff before execution.',
            required_permissions: ['mall-api::order:refund:read', 'finance-api::refund:policy:read'],
            data_scopes: ['store_ids', 'legal_entities'],
            linked_entities: ['order', 'refund_ticket'],
            linked_capabilities: ['order.refund'],
          },
        ],
        knowledge_conflicts: [],
        reviewed_by: null,
        reviewed_at: null,
        rejection_reason: null,
      },
      {
        id: 'sub-20261227-002',
        pack_id: 'mall-listing',
        namespace: 'mall-listing',
        draft_version: '0.0.0-draft',
        formal_version: null,
        target_env: null,
        status: 'pending_review',
        submitted_by: 'fde-lin',
        submitted_at: '2026-12-27T03:42:00Z',
        change_summary:
          'Add entity-driven handoff edge from mall.upsert_sku to wms.set_stock when output.stock == 0.',
        archive_sha256: '4b227777d4dd1fc61c6f884f48641d02b4d121d3fd328cb08b5531fcacdabf8a',
        archive_size_bytes: 96256,
        validation_checks: [
          {
            id: 'gate-1-validate',
            name: '1. fde-cli validate Static Compile',
            passed: true,
            detail: '0 errors · Handoff edges & CEL param_mapping verified.',
          },
          {
            id: 'gate-2-widget',
            name: '2. CustomWidgetSlot Vite Precompile & SRI',
            passed: true,
            detail: '0 custom widgets enabled (official Core Catalog only).',
          },
          {
            id: 'gate-3-secrets',
            name: '3. Secret & Dirty-File Scan',
            passed: true,
            detail: '0 hits · .fde-local.json excluded.',
          },
          {
            id: 'gate-4-kb-perms',
            name: '4. Rule KB required_permissions Mandate',
            passed: true,
            detail: 'All 1 knowledge/*.md docs declare required_permissions.',
          },
          {
            id: 'gate-5-sim',
            name: '5. Local Simulation Fixtures Summary',
            passed: true,
            detail: '3/3 regression scenarios passed.',
          },
        ],
        simulation_summary: {
          total_cases: 3,
          passed_cases: 3,
          failed_cases: 0,
          last_run_at: '2026-12-27T03:38:00Z',
          scenarios: [
            {
              name: 'Zero-stock SKU triggers wms.set_stock handoff',
              capability_id: 'mall.upsert_sku',
              status: 'passed',
              note: 'mapped_params.sku_id == SKU-1001 for ops user',
            },
            {
              name: 'Store clerk without wms-api::stock:write hides handoff',
              capability_id: 'mall.upsert_sku',
              status: 'passed',
              note: 'Fail-Closed permission filter removed unauthorized edge',
            },
            {
              name: 'Margin floor guardrail >= 80% cost',
              capability_id: 'mall.upsert_sku',
              status: 'passed',
            },
          ],
        },
        pack_diff: {
          previous_version: '1.5.2',
          capabilities_added: [],
          capabilities_modified: ['mall.upsert_sku'],
          capabilities_removed: [],
          guardrails_summary: ['sku.price >= sku.cost * 0.80 (source: rule-promo-2026#section-1)'],
          connector_refs: ['mall-api', 'wms-api'],
          pack_refs: ['wms-core@^1.2.0'],
          widgets_bundled: [],
        },
        knowledge_docs: [
          {
            doc_id: 'rule-promo-2026',
            title: '2026 Mega Promo Pricing & Floor Policy',
            base_revision: 1,
            content_md:
              '# 2026 Mega Promo Pricing Policy\n\n## Section 1: Margin Floor\nPromotional markdown price must stay >= 80% of SKU landed cost (`sku.price >= sku.cost * 0.80`).',
            required_permissions: ['mall-api::pricing:rule'],
            data_scopes: ['store_ids'],
            linked_entities: ['sku', 'promo_floor'],
            linked_capabilities: ['mall.upsert_sku', 'store.replenish'],
          },
        ],
        knowledge_conflicts: [],
        reviewed_by: null,
        reviewed_at: null,
        rejection_reason: null,
      },
    ],
  };
}

export class MockControlStore {
  private state: MockControlState;

  constructor(initialHubEnv: HubEnvironment = 'prod') {
    this.state = createInitialState(initialHubEnv);
  }

  private nextTraceId(): string {
    this.state.traceCounter += 1;
    return `hub-tr-90${this.state.traceCounter}`;
  }

  private nowIso(): string {
    return new Date().toISOString();
  }

  getHubEnv(): HubEnvironment {
    return this.state.hubEnv;
  }

  setHubEnv(env: HubEnvironment): void {
    this.state.hubEnv = env;
  }

  getStatusSummary() {
    const healthyPermissionProviders = this.state.connectors.filter(
      (c) => c.permissionProvider.status === 'healthy',
    ).length;
    const openCircuitBreakers = this.state.connectors.filter(
      (c) => c.resilience.circuitBreakerState === 'open',
    ).length;
    const lockedManualReviews = this.state.manualReviewLocks.filter(
      (l) => l.status === 'locked',
    ).length;
    const activeKillSwitches = this.state.killSwitches.filter((k) => k.active).length;
    const pendingSubmissions = this.state.submissions.filter(
      (s) => s.status === 'pending_review',
    ).length;

    return {
      hubEnv: this.state.hubEnv,
      hubVersion: this.state.hubVersion,
      replicaCount: this.state.replicaCount,
      connectionMode: 'demo' as const,
      healthyPermissionProviders,
      totalPermissionProviders: this.state.connectors.length,
      openCircuitBreakers,
      lockedManualReviews,
      activeKillSwitches,
      pendingSubmissions,
    };
  }

  listConnectors(): ConnectorDTO[] {
    return structuredClone(this.state.connectors);
  }

  upsertConnector(input: UpsertConnectorInput): ConnectorDTO {
    const existing = this.state.connectors.find((c) => c.id === input.id);
    const now = this.nowIso();
    const updated: ConnectorDTO = {
      id: input.id.trim(),
      name: input.name.trim(),
      systemDomain: input.systemDomain.trim(),
      env: input.env,
      baseUrl: input.baseUrl.trim(),
      authMode: input.authMode,
      assetPolicy: input.assetPolicy,
      secretEnvelope: existing
        ? {
            ...existing.secretEnvelope,
            encryptedAt: input.secretMaterial ? now : existing.secretEnvelope.encryptedAt,
          }
        : {
            cipher: 'AES-256-GCM',
            kmsKeyAlias: `kms/hub-${input.env}-connectors`,
            keyVersion: 1,
            encryptedAt: now,
            lastRotatedBy: 'sec-admin-01',
            plaintextStored: false,
          },
      permissionProvider: {
        endpoint: input.permissionEndpoint.trim(),
        celExtractor: input.permissionCelExtractor.trim() || 'resp.permissions',
        cacheTtlSeconds: input.permissionCacheTtlSeconds,
        failClosed: true,
        status: existing?.permissionProvider.status ?? 'healthy',
        lastProbeAt: existing?.permissionProvider.lastProbeAt ?? now,
        lastProbeLatencyMs: existing?.permissionProvider.lastProbeLatencyMs ?? 32,
      },
      resilience: {
        circuitBreakerState: existing?.resilience.circuitBreakerState ?? 'closed',
        failureThreshold: input.failureThreshold,
        cooldownSeconds: input.cooldownSeconds,
        bulkheadMaxConcurrent: input.bulkheadMaxConcurrent,
        rateLimitRps: input.rateLimitRps,
        rateLimitBurst: input.rateLimitBurst,
      },
      updatedAt: now,
    };

    if (existing) {
      this.state.connectors = this.state.connectors.map((c) =>
        c.id === updated.id ? updated : c,
      );
    } else {
      this.state.connectors = [...this.state.connectors, updated];
    }

    return structuredClone(updated);
  }

  rotateConnectorKey(connectorId: string): KeyRotationResultDTO {
    const connector = this.state.connectors.find((c) => c.id === connectorId);
    if (!connector) {
      throw new ControlApiError(404, 'ErrConnectorNotFound', `Connector ${connectorId} not found`);
    }
    const previousKeyVersion = connector.secretEnvelope.keyVersion;
    const newKeyVersion = previousKeyVersion + 1;
    const now = this.nowIso();
    const traceId = this.nextTraceId();

    connector.secretEnvelope = {
      ...connector.secretEnvelope,
      keyVersion: newKeyVersion,
      encryptedAt: now,
      lastRotatedBy: 'sec-admin-01',
    };
    connector.updatedAt = now;

    this.state.auditLogs.unshift({
      id: `aud-${Date.now()}`,
      timestamp: now,
      traceId,
      traceparent: `00-kms${traceId.replace(/[^a-z0-9]/gi, '').padEnd(29, '0')}-00f067aa0ba902b7-01`,
      actorId: 'sec-admin-01',
      packId: 'platform-control',
      capabilityId: 'kms_key_rotation',
      connectorId,
      actionType: 'KMS_ENVELOPE_KEY_ROTATED',
      outcome: 'key_rotated',
      piiMasked: true,
      summary: `Rotated AES-256-GCM envelope key for ${connectorId} from v${previousKeyVersion} to v${newKeyVersion}.`,
      diffSnapshot: {
        before: { keyVersion: previousKeyVersion, cipher: 'AES-256-GCM' },
        after: { keyVersion: newKeyVersion, cipher: 'AES-256-GCM' },
        maskedFields: ['encryptedDek', 'wrappedSecret'],
        strippedHeaders: ['Authorization'],
      },
    });

    return {
      connectorId,
      previousKeyVersion,
      newKeyVersion,
      rotatedAt: now,
      rotatedBy: 'sec-admin-01',
      cipher: 'AES-256-GCM',
      traceId,
    };
  }

  probeUserPermissions(connectorId: string, userId: string): PermissionProbeResultDTO {
    const connector = this.state.connectors.find((c) => c.id === connectorId);
    if (!connector) {
      throw new ControlApiError(404, 'ErrConnectorNotFound', `Connector ${connectorId} not found`);
    }
    const now = this.nowIso();

    if (
      connector.permissionProvider.status === 'degraded_fail_closed' ||
      connector.resilience.circuitBreakerState === 'open'
    ) {
      return {
        connectorId,
        userId,
        status: 'denied_fail_closed',
        failClosedEnforced: true,
        bypassedCache: true,
        latencyMs: 3005,
        namespacedPermissions: [],
        dataScopes: {},
        errorCode: 'UPSTREAM_DOWN',
        errorMessage:
          'Permission provider unavailable or circuit open; Fail-Closed enforced (zero permissions granted).',
        probedAt: now,
      };
    }

    const permissionCatalog: Record<
      string,
      { keys: string[]; scopes: Record<string, string[]> }
    > = {
      'mall-api': {
        keys: ['mall:sku:read', 'mall:sku:publish', 'mall:floor:edit'],
        scopes: { store_ids: ['STORE-SH-001', 'STORE-HZ-008'] },
      },
      'wms-api': {
        keys: ['wms:stock:read', 'wms:replenish:stage', 'wms:replenish:approve'],
        scopes: { warehouse_ids: ['WH-EAST-02'] },
      },
      'finance-api': {
        keys: ['fin:cost:read', 'fin:markdown:stage', 'fin:markdown:approve'],
        scopes: { legal_entities: ['CORP-CN-EAST'] },
      },
    };

    const match = permissionCatalog[connectorId] ?? {
      keys: ['resource:read', 'resource:stage'],
      scopes: {},
    };

    const latencyMs = 24 + (userId.length % 19);
    connector.permissionProvider.lastProbeAt = now;
    connector.permissionProvider.lastProbeLatencyMs = latencyMs;

    return {
      connectorId,
      userId,
      status: 'ok',
      failClosedEnforced: true,
      bypassedCache: true,
      latencyMs,
      namespacedPermissions: match.keys.map((k) => `${connectorId}::${k}`),
      dataScopes: match.scopes,
      probedAt: now,
    };
  }

  getPackGovernance(): PackGovernanceSnapshotDTO {
    return structuredClone({
      hubEnv: this.state.hubEnv,
      pendingReleases: this.state.pendingReleases,
      installedPacks: this.state.installedPacks,
      pinnedWorkspaces: this.state.pinnedWorkspaces,
    });
  }

  installPack(releaseId: string): InstalledPackDTO {
    const release = this.state.pendingReleases.find((r) => r.releaseId === releaseId);
    if (!release) {
      throw new ControlApiError(404, 'ErrReleaseNotFound', `Release ${releaseId} not found`);
    }

    const check = evaluateEnvMatch(release, this.state.hubEnv);
    if (!check.matched) {
      const detailText = check.mismatches
        .map((m) => `${m.connectorId} (connector.env=${m.connectorEnv} != hub.env=${m.hubEnv})`)
        .join(', ');
      throw new ControlApiError(
        400,
        'ErrEnvMismatch',
        `Physical environment lock blocked install: ${detailText}`,
      );
    }

    const now = this.nowIso();
    const existing = this.state.installedPacks.find((p) => p.packId === release.packId);
    let installed: InstalledPackDTO;
    if (existing) {
      installed = {
        ...existing,
        previousVersion: existing.activeVersion,
        activeVersion: release.version,
        canaryVersion: null,
        canaryStrategy: null,
        status: 'active',
        connectorSlots: release.connectorBindings.map((b) => b.connectorId),
        installedAt: now,
        installedBy: 'sec-admin-01',
      };
      this.state.installedPacks = this.state.installedPacks.map((p) =>
        p.packId === installed.packId ? installed : p,
      );
    } else {
      installed = {
        packId: release.packId,
        namespace: release.namespace,
        env: this.state.hubEnv,
        activeVersion: release.version,
        previousVersion: null,
        canaryVersion: null,
        canaryStrategy: null,
        status: 'active',
        connectorSlots: release.connectorBindings.map((b) => b.connectorId),
        installedAt: now,
        installedBy: 'sec-admin-01',
      };
      this.state.installedPacks = [...this.state.installedPacks, installed];
    }

    this.state.pendingReleases = this.state.pendingReleases.filter(
      (r) => r.releaseId !== releaseId,
    );

    return structuredClone(installed);
  }

  updateCanaryRollout(packId: string, canaryVersion: string, strategy: CanaryStrategy): InstalledPackDTO {
    const pack = this.state.installedPacks.find((p) => p.packId === packId);
    if (!pack) {
      throw new ControlApiError(404, 'ErrPackNotFound', `Pack ${packId} not found`);
    }
    pack.canaryVersion = canaryVersion;
    pack.canaryStrategy = { ...strategy };
    pack.status = 'canary';
    return structuredClone(pack);
  }

  rollbackPack(packId: string): InstalledPackDTO {
    const pack = this.state.installedPacks.find((p) => p.packId === packId);
    if (!pack) {
      throw new ControlApiError(404, 'ErrPackNotFound', `Pack ${packId} not found`);
    }
    if (!pack.previousVersion) {
      throw new ControlApiError(
        400,
        'ErrNoRollbackTarget',
        `Pack ${packId} has no previous version available for rollback`,
      );
    }
    const rolledBackFrom = pack.activeVersion;
    pack.activeVersion = pack.previousVersion;
    pack.previousVersion = rolledBackFrom;
    pack.canaryVersion = null;
    pack.canaryStrategy = null;
    pack.status = 'rolled_back';
    pack.installedAt = this.nowIso();
    return structuredClone(pack);
  }

  getIdentityOps(): IdentityOpsSnapshotDTO {
    return structuredClone({
      legacyMappings: this.state.legacyMappings,
      platformAdmins: this.state.platformAdmins,
      recentRevocations: this.state.recentRevocations,
    });
  }

  upsertLegacyMapping(input: UpsertLegacyMappingInput): LegacyUserMappingDTO {
    const now = this.nowIso();
    const id = input.id ?? `map-${Date.now()}`;
    const record: LegacyUserMappingDTO = {
      id,
      hubUserId: input.hubUserId.trim(),
      displayName: input.displayName.trim(),
      connectorId: input.connectorId.trim(),
      legacyEmployeeId: input.legacyEmployeeId.trim(),
      siteId: input.siteId.trim(),
      updatedAt: now,
    };

    const exists = this.state.legacyMappings.some((m) => m.id === id);
    if (exists) {
      this.state.legacyMappings = this.state.legacyMappings.map((m) =>
        m.id === id ? record : m,
      );
    } else {
      this.state.legacyMappings = [record, ...this.state.legacyMappings];
    }
    return structuredClone(record);
  }

  deleteLegacyMapping(id: string): void {
    this.state.legacyMappings = this.state.legacyMappings.filter((m) => m.id !== id);
  }

  updatePlatformAdminRole(userId: string, role: PlatformAdminRole): PlatformAdminDTO {
    const admin = this.state.platformAdmins.find((a) => a.userId === userId);
    if (!admin) {
      throw new ControlApiError(404, 'ErrAdminNotFound', `Platform admin ${userId} not found`);
    }
    admin.role = role;
    return structuredClone(admin);
  }

  revokeUserEpoch(userId: string, reason: string): RevocationRecordDTO {
    const normalizedUser = userId.trim();
    if (!normalizedUser) {
      throw new ControlApiError(400, 'ErrInvalidUser', 'User ID is required for pe revocation');
    }
    const previousPe = this.state.userEpochs[normalizedUser] ?? 1;
    const newPe = previousPe + 1;
    this.state.userEpochs[normalizedUser] = newPe;

    const matchingAdmin = this.state.platformAdmins.find((a) => a.userId === normalizedUser);
    if (matchingAdmin) {
      matchingAdmin.pe = newPe;
    }

    const now = this.nowIso();
    const traceId = this.nextTraceId();
    const rec: RevocationRecordDTO = {
      id: `rev-${Date.now()}`,
      userId: normalizedUser,
      previousPe,
      newPe,
      revokedBy: 'sec-admin-01',
      revokedAt: now,
      reason: reason.trim() || 'Emergency policy epoch bump',
      effectiveWithinSeconds: 3,
      traceId,
    };

    this.state.recentRevocations = [rec, ...this.state.recentRevocations];
    this.state.auditLogs.unshift({
      id: `aud-${Date.now()}`,
      timestamp: now,
      traceId,
      traceparent: `00-rev${traceId.replace(/[^a-z0-9]/gi, '').padEnd(29, '0')}-00f067aa0ba902b7-01`,
      actorId: 'sec-admin-01',
      packId: 'platform-control',
      capabilityId: 'pe_emergency_revoke',
      connectorId: 'hub-auth',
      actionType: 'USER_PE_REVOKED',
      outcome: 'revoked',
      piiMasked: true,
      summary: `Bumped Redis pe for ${normalizedUser} (${previousPe} -> ${newPe}); active MCP & approval tokens invalidated <=3s.`,
      diffSnapshot: {
        before: { userId: normalizedUser, pe: previousPe },
        after: { userId: normalizedUser, pe: newPe, reason: rec.reason },
        maskedFields: [],
        strippedHeaders: ['Authorization'],
      },
    });

    return structuredClone(rec);
  }

  listAuditLogs(filter?: AuditQueryFilter): AuditRecordDTO[] {
    let list = this.state.auditLogs;
    if (filter?.traceId && filter.traceId.trim()) {
      const q = filter.traceId.trim().toLowerCase();
      list = list.filter(
        (item) =>
          item.traceId.toLowerCase().includes(q) ||
          item.traceparent.toLowerCase().includes(q),
      );
    }
    if (filter?.outcome && filter.outcome !== 'all') {
      list = list.filter((item) => item.outcome === filter.outcome);
    }
    if (filter?.packId && filter.packId.trim()) {
      const p = filter.packId.trim().toLowerCase();
      list = list.filter((item) => item.packId.toLowerCase().includes(p));
    }
    return structuredClone(list);
  }

  listManualReviewLocks(): ManualReviewLockDTO[] {
    return structuredClone(this.state.manualReviewLocks);
  }

  resolveManualReview(
    changeId: string,
    decision: ManualReviewDecision,
    note: string,
  ): ManualReviewLockDTO {
    const lock = this.state.manualReviewLocks.find((l) => l.changeId === changeId);
    if (!lock) {
      throw new ControlApiError(404, 'ErrChangeNotFound', `Change ${changeId} not found`);
    }
    if (lock.status !== 'locked') {
      throw new ControlApiError(409, 'ErrAlreadyResolved', `Change ${changeId} is already resolved`);
    }

    const now = this.nowIso();
    const traceId = this.nextTraceId();
    lock.status =
      decision === 'confirm_downstream_committed'
        ? 'resolved_confirmed'
        : 'resolved_aborted';
    lock.resolvedBy = 'sec-admin-01';
    lock.resolvedAt = now;
    lock.resolutionNote = note.trim();

    this.state.auditLogs.unshift({
      id: `aud-${Date.now()}`,
      timestamp: now,
      traceId,
      traceparent: `00-unl${traceId.replace(/[^a-z0-9]/gi, '').padEnd(29, '0')}-00f067aa0ba902b7-01`,
      actorId: 'sec-admin-01',
      packId: lock.packId,
      capabilityId: lock.capabilityId,
      connectorId: lock.connectorId,
      actionType: 'MANUAL_REVIEW_UNLOCKED',
      outcome: 'unlocked',
      piiMasked: true,
      summary: `Reconciled & unlocked ${lock.businessObjectKey} (${decision}): ${lock.resolutionNote}`,
      diffSnapshot: {
        before: { status: 'locked', businessObjectKey: lock.businessObjectKey },
        after: {
          status: lock.status,
          decision,
          resolutionNote: lock.resolutionNote,
        },
        maskedFields: [],
        strippedHeaders: ['Authorization'],
      },
    });

    return structuredClone(lock);
  }

  listKillSwitches(): KillSwitchDTO[] {
    return structuredClone(this.state.killSwitches);
  }

  activateKillSwitch(input: ActivateKillSwitchInput): KillSwitchDTO {
    const now = this.nowIso();
    const traceId = this.nextTraceId();
    const existing = this.state.killSwitches.find(
      (k) => (input.id && k.id === input.id) || (k.scope === input.scope && k.targetId === input.targetId),
    );

    let updated: KillSwitchDTO;
    if (existing) {
      existing.mode = input.mode;
      existing.active = true;
      existing.reason = input.reason.trim();
      existing.activatedBy = 'sec-admin-01';
      existing.activatedAt = now;
      updated = existing;
    } else {
      updated = {
        id: input.id ?? `ks-${input.scope}-${Date.now()}`,
        scope: input.scope,
        targetId: input.targetId,
        targetLabel: input.targetLabel,
        mode: input.mode,
        active: true,
        reason: input.reason.trim(),
        activatedBy: 'sec-admin-01',
        activatedAt: now,
      };
      this.state.killSwitches = [...this.state.killSwitches, updated];
    }

    this.state.auditLogs.unshift({
      id: `aud-${Date.now()}`,
      timestamp: now,
      traceId,
      traceparent: `00-ksw${traceId.replace(/[^a-z0-9]/gi, '').padEnd(29, '0')}-00f067aa0ba902b7-01`,
      actorId: 'sec-admin-01',
      packId: updated.scope === 'global' ? '*' : updated.targetId.split('::')[0],
      capabilityId:
        updated.scope === 'capability' ? updated.targetId.split('::')[1] ?? '*' : '*',
      connectorId: 'hub-control',
      actionType: 'KILL_SWITCH_ACTIVATED',
      outcome: 'kill_switched',
      piiMasked: true,
      summary: `Activated ${updated.scope.toUpperCase()} kill-switch on ${updated.targetId} (${updated.mode}): ${updated.reason}`,
      diffSnapshot: {
        before: { active: false },
        after: { active: true, scope: updated.scope, mode: updated.mode, reason: updated.reason },
        maskedFields: [],
        strippedHeaders: ['Authorization'],
      },
    });

    return structuredClone(updated);
  }

  deactivateKillSwitch(id: string): KillSwitchDTO {
    const existing = this.state.killSwitches.find((k) => k.id === id);
    if (!existing) {
      throw new ControlApiError(404, 'ErrKillSwitchNotFound', `Kill-switch ${id} not found`);
    }
    const previousMode = existing.mode;
    const now = this.nowIso();
    const traceId = this.nextTraceId();

    existing.active = false;
    existing.activatedAt = null;
    existing.reason = '';
    existing.activatedBy = '';

    this.state.auditLogs.unshift({
      id: `aud-${Date.now()}`,
      timestamp: now,
      traceId,
      traceparent: `00-ksd${traceId.replace(/[^a-z0-9]/gi, '').padEnd(29, '0')}-00f067aa0ba902b7-01`,
      actorId: 'sec-admin-01',
      packId: existing.scope === 'global' ? '*' : existing.targetId.split('::')[0],
      capabilityId:
        existing.scope === 'capability' ? existing.targetId.split('::')[1] ?? '*' : '*',
      connectorId: 'hub-control',
      actionType: 'KILL_SWITCH_CLEARED',
      outcome: 'unlocked',
      piiMasked: true,
      summary: `Cleared ${existing.scope.toUpperCase()} kill-switch on ${existing.targetId} (was ${previousMode}).`,
      diffSnapshot: {
        before: { active: true, mode: previousMode },
        after: { active: false },
        maskedFields: [],
        strippedHeaders: ['Authorization'],
      },
    });

    return structuredClone(existing);
  }

  // --- Submissions Review & Governed Rule KB (Task 7 / Review Focus #1) ---

  private computeKnowledgeConflicts(submission: PackSubmissionDTO): KnowledgeConflictDTO[] {
    if (submission.status !== 'pending_review') {
      return structuredClone(submission.knowledge_conflicts);
    }
    const conflicts: KnowledgeConflictDTO[] = [];
    for (const draft of submission.knowledge_docs) {
      const live = this.state.knowledgeDocs.find((d) => d.doc_id === draft.doc_id);
      if (live && draft.base_revision < live.revision) {
        conflicts.push({
          doc_id: draft.doc_id,
          title: live.title || draft.title,
          base_revision: draft.base_revision,
          live_revision: live.revision,
          submitted_content_md: draft.content_md,
          live_content_md: live.content_md,
          live_updated_by: live.updated_by,
          live_updated_at: live.updated_at,
          default_resolution: 'keep_live',
        });
      }
    }
    return conflicts;
  }

  private hydrateSubmission(submission: PackSubmissionDTO): PackSubmissionDTO {
    return {
      ...structuredClone(submission),
      knowledge_conflicts: this.computeKnowledgeConflicts(submission),
    };
  }

  listSubmissions(): PackSubmissionDTO[] {
    return this.state.submissions.map((sub) => this.hydrateSubmission(sub));
  }

  getSubmission(id: string): PackSubmissionDTO {
    const sub = this.state.submissions.find((s) => s.id === id);
    if (!sub) {
      throw new ControlApiError(404, 'ErrSubmissionNotFound', `Submission ${id} not found`);
    }
    return this.hydrateSubmission(sub);
  }

  approveSubmission(id: string, payload: ApproveSubmissionPayload): PackSubmissionDTO {
    const sub = this.state.submissions.find((s) => s.id === id);
    if (!sub) {
      throw new ControlApiError(404, 'ErrSubmissionNotFound', `Submission ${id} not found`);
    }
    if (sub.status !== 'pending_review') {
      throw new ControlApiError(
        409,
        'ErrSubmissionAlreadyReviewed',
        `Submission ${id} is already ${sub.status}`,
      );
    }

    const formalVersion = payload.formal_version.trim();
    if (!isValidFormalSemver(formalVersion)) {
      throw new ControlApiError(
        400,
        'ErrInvalidSemver',
        `Formal Semver version (e.g. 1.2.0) is required; "${payload.formal_version}" is invalid or draft.`,
      );
    }

    const failedChecks = sub.validation_checks.filter((c) => !c.passed);
    if (failedChecks.length > 0) {
      throw new ControlApiError(
        400,
        'ErrValidationGateFailed',
        `Cannot approve submission with failed pre-submission check(s): ${failedChecks.map((c) => c.name).join(', ')}`,
      );
    }

    const now = this.nowIso();
    const traceId = this.nextTraceId();
    const conflictsSnapshot = this.computeKnowledgeConflicts(sub);
    const appliedResolutions: Record<string, KnowledgeResolutionAction> = {};

    for (const draft of sub.knowledge_docs) {
      const liveIdx = this.state.knowledgeDocs.findIndex((d) => d.doc_id === draft.doc_id);
      const live = liveIdx >= 0 ? this.state.knowledgeDocs[liveIdx] : undefined;

      if (live && draft.base_revision < live.revision) {
        const chosen: KnowledgeResolutionAction =
          payload.knowledge_resolutions?.[draft.doc_id] === 'overwrite' ? 'overwrite' : 'keep_live';
        appliedResolutions[draft.doc_id] = chosen;

        if (chosen === 'overwrite') {
          const nextRev = live.revision + 1;
          const overwritten: RuleDocumentDTO = {
            ...live,
            title: draft.title.trim() || live.title,
            content_md: draft.content_md,
            revision: nextRev,
            required_permissions:
              draft.required_permissions.length > 0
                ? [...draft.required_permissions]
                : [...live.required_permissions],
            data_scopes: draft.data_scopes ? [...draft.data_scopes] : [...live.data_scopes],
            linked_entities: draft.linked_entities
              ? [...draft.linked_entities]
              : [...live.linked_entities],
            linked_capabilities: draft.linked_capabilities
              ? [...draft.linked_capabilities]
              : [...live.linked_capabilities],
            source: 'pack_import',
            updated_by: 'sec-admin-01',
            updated_at: now,
            pack_id: sub.pack_id,
          };
          this.state.knowledgeDocs[liveIdx] = overwritten;
          const prevHistory = this.state.knowledgeRevisions[draft.doc_id] ?? [];
          this.state.knowledgeRevisions[draft.doc_id] = [
            {
              doc_id: overwritten.doc_id,
              revision: nextRev,
              title: overwritten.title,
              content_md: overwritten.content_md,
              required_permissions: [...overwritten.required_permissions],
              data_scopes: [...overwritten.data_scopes],
              linked_entities: [...overwritten.linked_entities],
              source: 'pack_import',
              changed_by: 'sec-admin-01',
              changed_at: now,
              change_note: `Explicitly overwritten during approval of ${sub.pack_id} v${formalVersion} (submission ${sub.id}).`,
            },
            ...prevHistory,
          ];
        }
        // When chosen === 'keep_live', live hot-edited Rule KB doc stays untouched.
      } else if (!live) {
        const created: RuleDocumentDTO = {
          doc_id: draft.doc_id,
          title: draft.title,
          content_md: draft.content_md,
          revision: 1,
          required_permissions: [...draft.required_permissions],
          data_scopes: [...(draft.data_scopes ?? [])],
          linked_entities: [...(draft.linked_entities ?? [])],
          linked_capabilities: [...(draft.linked_capabilities ?? [])],
          source: 'pack_import',
          updated_by: 'sec-admin-01',
          updated_at: now,
          pack_id: sub.pack_id,
        };
        this.state.knowledgeDocs.push(created);
        this.state.knowledgeRevisions[created.doc_id] = [
          {
            doc_id: created.doc_id,
            revision: 1,
            title: created.title,
            content_md: created.content_md,
            required_permissions: [...created.required_permissions],
            data_scopes: [...created.data_scopes],
            linked_entities: [...created.linked_entities],
            source: 'pack_import',
            changed_by: 'sec-admin-01',
            changed_at: now,
            change_note: `Imported from ${sub.pack_id} v${formalVersion} (submission ${sub.id}).`,
          },
        ];
      } else if (live.content_md !== draft.content_md || live.title !== draft.title) {
        const nextRev = live.revision + 1;
        const updated: RuleDocumentDTO = {
          ...live,
          title: draft.title.trim() || live.title,
          content_md: draft.content_md,
          revision: nextRev,
          required_permissions:
            draft.required_permissions.length > 0
              ? [...draft.required_permissions]
              : [...live.required_permissions],
          data_scopes: draft.data_scopes ? [...draft.data_scopes] : [...live.data_scopes],
          linked_entities: draft.linked_entities
            ? [...draft.linked_entities]
            : [...live.linked_entities],
          linked_capabilities: draft.linked_capabilities
            ? [...draft.linked_capabilities]
            : [...live.linked_capabilities],
          source: 'pack_import',
          updated_by: 'sec-admin-01',
          updated_at: now,
          pack_id: sub.pack_id,
        };
        this.state.knowledgeDocs[liveIdx] = updated;
        const prevHistory = this.state.knowledgeRevisions[draft.doc_id] ?? [];
        this.state.knowledgeRevisions[draft.doc_id] = [
          {
            doc_id: updated.doc_id,
            revision: nextRev,
            title: updated.title,
            content_md: updated.content_md,
            required_permissions: [...updated.required_permissions],
            data_scopes: [...updated.data_scopes],
            linked_entities: [...updated.linked_entities],
            source: 'pack_import',
            changed_by: 'sec-admin-01',
            changed_at: now,
            change_note: `Updated from ${sub.pack_id} v${formalVersion} (submission ${sub.id}).`,
          },
          ...prevHistory,
        ];
      }
    }

    // Install or upgrade pack in installedPacks (decoupled from Rule KB lifecycle)
    const existingPack = this.state.installedPacks.find((p) => p.packId === sub.pack_id);
    if (existingPack) {
      const upgraded: InstalledPackDTO = {
        ...existingPack,
        env: payload.env,
        previousVersion: existingPack.activeVersion,
        activeVersion: formalVersion,
        canaryVersion: null,
        canaryStrategy: null,
        status: 'active',
        connectorSlots: [...sub.pack_diff.connector_refs],
        installedAt: now,
        installedBy: 'sec-admin-01',
      };
      this.state.installedPacks = this.state.installedPacks.map((p) =>
        p.packId === upgraded.packId ? upgraded : p,
      );
    } else {
      this.state.installedPacks.push({
        packId: sub.pack_id,
        namespace: sub.namespace,
        env: payload.env,
        activeVersion: formalVersion,
        previousVersion: sub.pack_diff.previous_version,
        canaryVersion: null,
        canaryStrategy: null,
        status: 'active',
        connectorSlots: [...sub.pack_diff.connector_refs],
        installedAt: now,
        installedBy: 'sec-admin-01',
      });
    }

    sub.status = 'approved';
    sub.formal_version = formalVersion;
    sub.target_env = payload.env;
    sub.reviewed_by = 'sec-admin-01';
    sub.reviewed_at = now;
    sub.knowledge_conflicts = conflictsSnapshot;
    sub.applied_knowledge_resolutions = appliedResolutions;

    this.state.auditLogs.unshift({
      id: `aud-${Date.now()}`,
      timestamp: now,
      traceId,
      traceparent: `00-sub${traceId.replace(/[^a-z0-9]/gi, '').padEnd(29, '0')}-00f067aa0ba902b7-01`,
      actorId: 'sec-admin-01',
      packId: sub.pack_id,
      capabilityId: '*',
      connectorId: 'hub-control',
      actionType: 'SUBMISSION_APPROVED_AND_PUBLISHED',
      outcome: 'submission_approved',
      piiMasked: true,
      summary: `Approved submission ${sub.id} as ${sub.pack_id} v${formalVersion} (${payload.env.toUpperCase()}).`,
      diffSnapshot: {
        before: { status: 'pending_review', draft_version: sub.draft_version },
        after: {
          status: 'approved',
          formal_version: formalVersion,
          env: payload.env,
          knowledge_resolutions: appliedResolutions,
        },
        maskedFields: [],
        strippedHeaders: ['Authorization'],
      },
    });

    return structuredClone(sub);
  }

  rejectSubmission(id: string, reason: string): PackSubmissionDTO {
    const sub = this.state.submissions.find((s) => s.id === id);
    if (!sub) {
      throw new ControlApiError(404, 'ErrSubmissionNotFound', `Submission ${id} not found`);
    }
    if (sub.status !== 'pending_review') {
      throw new ControlApiError(
        409,
        'ErrSubmissionAlreadyReviewed',
        `Submission ${id} is already ${sub.status}`,
      );
    }
    const trimmedReason = reason.trim();
    if (!trimmedReason) {
      throw new ControlApiError(400, 'ErrReasonRequired', 'Rejection reason is required');
    }

    const now = this.nowIso();
    const traceId = this.nextTraceId();
    sub.status = 'rejected';
    sub.rejection_reason = trimmedReason;
    sub.reviewed_by = 'sec-admin-01';
    sub.reviewed_at = now;
    sub.knowledge_conflicts = this.computeKnowledgeConflicts(sub);

    this.state.auditLogs.unshift({
      id: `aud-${Date.now()}`,
      timestamp: now,
      traceId,
      traceparent: `00-rej${traceId.replace(/[^a-z0-9]/gi, '').padEnd(29, '0')}-00f067aa0ba902b7-01`,
      actorId: 'sec-admin-01',
      packId: sub.pack_id,
      capabilityId: '*',
      connectorId: 'hub-control',
      actionType: 'SUBMISSION_REJECTED',
      outcome: 'submission_rejected',
      piiMasked: true,
      summary: `Rejected submission ${sub.id} (${sub.pack_id}): ${trimmedReason}`,
      diffSnapshot: {
        before: { status: 'pending_review' },
        after: { status: 'rejected', reason: trimmedReason },
        maskedFields: [],
        strippedHeaders: ['Authorization'],
      },
    });

    return structuredClone(sub);
  }

  listKnowledgeDocs(): RuleDocumentDTO[] {
    return structuredClone(this.state.knowledgeDocs);
  }

  upsertKnowledgeDoc(docId: string, payload: UpsertKnowledgeDocPayload): RuleDocumentDTO {
    const normalizedId = docId.trim();
    if (!normalizedId) {
      throw new ControlApiError(400, 'ErrInvalidDocId', 'Document ID is required');
    }
    const title = payload.title.trim();
    if (!title) {
      throw new ControlApiError(400, 'ErrInvalidTitle', 'Document title is required');
    }
    const contentMd = payload.content_md.trim();
    if (!contentMd) {
      throw new ControlApiError(400, 'ErrEmptyContent', 'Rule Markdown content is required');
    }
    const perms = Array.from(
      new Set(payload.required_permissions.map((p) => p.trim()).filter(Boolean)),
    );
    if (perms.length === 0) {
      throw new ControlApiError(
        400,
        'ErrKnowledgeMissingPermissions',
        'At least one required_permissions key (<connector_id>::<perm_key>) is mandatory (Fail-Closed).',
      );
    }

    const dataScopes = Array.from(
      new Set((payload.data_scopes ?? []).map((s) => s.trim()).filter(Boolean)),
    );
    const linkedEntities = Array.from(
      new Set((payload.linked_entities ?? []).map((e) => e.trim()).filter(Boolean)),
    );
    const linkedCapabilities = Array.from(
      new Set((payload.linked_capabilities ?? []).map((c) => c.trim()).filter(Boolean)),
    );

    const now = this.nowIso();
    const traceId = this.nextTraceId();
    const existingIdx = this.state.knowledgeDocs.findIndex((d) => d.doc_id === normalizedId);
    const existing = existingIdx >= 0 ? this.state.knowledgeDocs[existingIdx] : undefined;
    const nextRevision = existing ? existing.revision + 1 : 1;
    const changeNote =
      payload.change_note?.trim() ||
      (existing ? `Online hot-edit revision v${nextRevision}` : 'Created via Admin Console');

    const updated: RuleDocumentDTO = {
      doc_id: normalizedId,
      title,
      content_md: payload.content_md,
      revision: nextRevision,
      required_permissions: perms,
      data_scopes: dataScopes,
      linked_entities: linkedEntities,
      linked_capabilities: linkedCapabilities,
      source: 'admin_hot_edit',
      updated_by: 'sec-admin-01',
      updated_at: now,
      pack_id: existing?.pack_id ?? null,
    };

    if (existingIdx >= 0) {
      this.state.knowledgeDocs[existingIdx] = updated;
    } else {
      this.state.knowledgeDocs = [updated, ...this.state.knowledgeDocs];
    }

    const revisionRecord: RuleDocumentRevisionDTO = {
      doc_id: normalizedId,
      revision: nextRevision,
      title,
      content_md: payload.content_md,
      required_permissions: [...perms],
      data_scopes: [...dataScopes],
      linked_entities: [...linkedEntities],
      source: 'admin_hot_edit',
      changed_by: 'sec-admin-01',
      changed_at: now,
      change_note: changeNote,
    };
    const prevRevs = this.state.knowledgeRevisions[normalizedId] ?? [];
    this.state.knowledgeRevisions[normalizedId] = [revisionRecord, ...prevRevs];

    this.state.auditLogs.unshift({
      id: `aud-${Date.now()}`,
      timestamp: now,
      traceId,
      traceparent: `00-kbe${traceId.replace(/[^a-z0-9]/gi, '').padEnd(29, '0')}-00f067aa0ba902b7-01`,
      actorId: 'sec-admin-01',
      packId: updated.pack_id ?? 'rule-kb',
      capabilityId: 'knowledge.hot_edit',
      connectorId: 'hub-control',
      actionType: 'RULE_KB_HOT_EDITED',
      outcome: 'knowledge_hot_edited',
      piiMasked: true,
      summary: `Hot-edited Rule KB doc ${normalizedId} to v${nextRevision}: ${changeNote}`,
      diffSnapshot: {
        before: existing
          ? { revision: existing.revision, required_permissions: existing.required_permissions }
          : { revision: 0 },
        after: {
          revision: nextRevision,
          required_permissions: perms,
          change_note: changeNote,
        },
        maskedFields: [],
        strippedHeaders: ['Authorization'],
      },
    });

    return structuredClone(updated);
  }

  listKnowledgeRevisions(docId: string): RuleDocumentRevisionDTO[] {
    const normalizedId = docId.trim();
    const revisions = this.state.knowledgeRevisions[normalizedId];
    if (!revisions) {
      throw new ControlApiError(
        404,
        'ErrKnowledgeDocNotFound',
        `Rule document ${normalizedId} not found`,
      );
    }
    return structuredClone(revisions);
  }
}

