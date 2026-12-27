/**
 * Core protocol & UI types for the unified FDE Workspace Renderer (A2UI v1.0 +
 * Workspace State Bus + Dual-Mode R1/R2 Assets + MCP Apps ui://).
 */

export type DataModel = Record<string, unknown>;

export type HostLevel =
  | 'L0_TEXT'
  | 'L1_LINK'
  | 'L2_WECOM'
  | 'L2_5_H5'
  | 'L3_MCP_APP';

export type AssetMode = 'r1_direct_oss' | 'r2_hub_staging';

export interface AssetPolicy {
  id: string;
  mode: AssetMode;
  connectorId?: string;
  allowedMimes: string[];
  maxSizeBytes: number;
  maxCount: number;
  ttlSeconds?: number;
  stagingPrefix?: string;
  /**
   * True when a legacy system cannot promote from a staging prefix and writes
   * directly to the final bucket; UI surfaces an explicit orphan-file warning.
   */
  directFinalBucket?: boolean;
}

export interface AssetRef {
  assetId: string;
  mode: AssetMode;
  provider?: string;
  bucket?: string;
  objectKey: string;
  mime: string;
  sizeBytes: number;
  sha256: string;
  workspaceId: string;
  namespace: string;
  ownerId: string;
  expiresAt?: string;
  directFinalBucket?: boolean;
  fileName?: string;
}

export interface PresignResponse {
  assetId: string;
  mode: 'r1_direct_oss';
  uploadUrl: string;
  method: 'PUT' | 'POST';
  headers?: Record<string, string>;
  objectKey: string;
  expiresAt: string;
  directFinalBucket?: boolean;
}

export interface AtomicAction {
  /** Stable domain action type (e.g. 'update_field', 'replace_slot_sku', 'reorder_floor_slot'). */
  type: string;
  /** Semantic stable entity ID (never a raw array index). */
  targetId?: string;
  /** Structured payload — must NEVER contain raw data:*;base64,... media blobs. */
  payload: Record<string, unknown>;
  /** Optimistic concurrency version expected by the client. */
  baseVersion?: number;
  /** Idempotency / correlation identifier for optimistic reconciliation. */
  clientRequestId?: string;
}

export type A2UICoreComponentType =
  | 'Stack'
  | 'Grid'
  | 'Section'
  | 'FormRenderer'
  | 'FormField'
  | 'SkuDataTable'
  | 'DiffViewer'
  | 'ApprovalCard'
  | 'AssetUploader'
  | 'StatusTimeline'
  | 'FloorSlotBoard'
  | 'MetricKpiCard'
  | 'FilterBar'
  | 'AlertBanner'
  | 'ActionFooter'
  | 'Badge'
  | 'Tag'
  | 'DetailDrawer'
  | 'ConfirmModal'
  | 'EmptyState'
  | 'JsonFallbackView'
  | 'NextNodesBanner'
  | 'CustomWidgetSlot';

export interface SuggestedNextNode {
  /** Target capability ID or cross-pack export ID (e.g. 'wms.set_stock' or 'wms-core::wms.set_stock'). */
  capabilityId: string;
  /** Owning Business Pack ID (e.g. 'wms-core'). */
  packId?: string;
  /** Human-readable display title of the recommended next action. */
  title: string;
  /** Pre-mapped entity parameters computed via CEL param_mapping (e.g. { sku_id: 'SKU-1001' }). */
  mappedParams?: Record<string, unknown>;
  /** Semantic hints for upper-layer AI personalization / role context. */
  intentHints?: string[];
  /** Human-readable explanation of why this follow-up node is recommended. */
  reason?: string;
  /** Optional caller historical frequency / preference weight. */
  preferenceWeight?: number;
  /** Optional business entity label (e.g. 'sku', 'order'). */
  entityType?: string;
}

export interface A2UIComponentNode {
  /** Stable semantic component ID inside the fixed Surface template. */
  id: string;
  type: A2UICoreComponentType | (string & {});
  props?: Record<string, unknown>;
  /** Optional dotted path into DataModel (e.g. 'items' or 'form.discountRate'). */
  bind?: string;
  children?: A2UIComponentNode[];
}

export interface A2UISurfaceAction {
  id: string;
  label: string;
  variant?: 'primary' | 'secondary' | 'danger' | 'ghost';
  actionType: string;
  requiresConfirm?: boolean;
  confirmTitle?: string;
  confirmMessage?: string;
}

export interface A2UISurfaceTemplate {
  surfaceId: string;
  surfaceVersion: string;
  packVersion: string;
  namespace: string;
  title: string;
  description?: string;
  readOnly?: boolean;
  root: A2UIComponentNode;
  actions?: A2UISurfaceAction[];
}

export type WorkspaceStatus =
  | 'draft'
  | 'staged'
  | 'pending_approval'
  | 'submitted'
  | 'archived'
  | 'conflict';

export interface WorkspaceState {
  workspaceId: string;
  conversationId: string;
  namespace: string;
  ownerId: string;
  packId: string;
  packVersion: string;
  surfaceVersion: string;
  version: number;
  isActive: boolean;
  title: string;
  status: WorkspaceStatus;
  surface: A2UISurfaceTemplate;
  baseSnapshot: DataModel;
  draftState: DataModel;
  guardrails?: GuardrailResult[];
  updatedAt: string;
}

export interface GuardrailResult {
  ruleId: string;
  name: string;
  passed: boolean;
  severity: 'hard_block' | 'warning';
  message: string;
  celExpr?: string;
  sourceDocRef?: string;
}

export type ApprovalStatus =
  | 'pending'
  | 'approved'
  | 'rejected'
  | 'guardrail_blocked'
  | 'expired';

export interface ApprovalItem {
  changeId: string;
  workspaceId: string;
  title: string;
  namespace: string;
  packVersion: string;
  surfaceVersion: string;
  requester: string;
  approverRoute: string;
  status: ApprovalStatus;
  guardrails: GuardrailResult[];
  baseSnapshot: DataModel;
  /** Immutable frozen snapshot captured at staging time; strictly read-only for approver. */
  frozenSnapshot: DataModel;
  surface: A2UISurfaceTemplate;
  createdAt: string;
  summary?: string;
  /** Human approval requires separate out-of-band / human confirmation session (not LLM). */
  requiresHumanConfirm: boolean;
}

export interface AlertItem {
  alertId: string;
  packId: string;
  triggerId: string;
  namespace: string;
  title: string;
  summary: string;
  severity: 'critical' | 'warning' | 'info';
  workspaceId: string;
  suggestedAction: string;
  createdAt: string;
  acknowledged?: boolean;
}

export type ExecutionStatus =
  | 'pending_approval'
  | 'executing'
  | 'succeeded'
  | 'failed'
  | 'manual_review'
  | 'rejected';

export type ReadbackStatus =
  | 'pending'
  | 'verified'
  | 'mismatch'
  | 'not_applicable';

export interface TimelineStep {
  id: string;
  label: string;
  status: 'completed' | 'active' | 'pending' | 'blocked' | 'manual_review' | 'failed';
  actor?: string;
  timestamp?: string;
  detail?: string;
}

export interface ExecutionRecord {
  executionId: string;
  changeId: string;
  workspaceId: string;
  title: string;
  namespace: string;
  packVersion: string;
  status: ExecutionStatus;
  readbackStatus: ReadbackStatus;
  approvalSteps: TimelineStep[];
  manualReviewReason?: string;
  businessObjectKey?: string;
  traceId: string;
  diffCount: number;
  baseSnapshot?: DataModel;
  finalSnapshot?: DataModel;
  createdAt: string;
  updatedAt: string;
}

export interface MultimodalHandoff {
  kind: 'text' | 'voice' | 'photo' | 'barcode';
  rawText?: string;
  transcript?: string;
  barcodeValue?: string;
  extractedFields?: Record<string, unknown>;
  assetRef?: AssetRef;
  timestamp: string;
}

export interface ChatIntentMessage {
  id: string;
  role: 'user' | 'assistant' | 'system';
  text: string;
  handoff?: MultimodalHandoff;
  linkedWorkspaceId?: string;
  linkedWorkspaceTitle?: string;
  timestamp: string;
}

export interface SkuRow {
  /** Stable semantic SKU identifier (never array index). */
  skuId: string;
  name: string;
  category?: string;
  currentStock?: number;
  costPrice?: number;
  salePrice?: number;
  suggestedQty?: number;
  status?: string;
  [key: string]: unknown;
}

export interface FloorSlot {
  /** Stable semantic slot identifier (e.g. 'slot-hero-01'). */
  slotId: string;
  label: string;
  position: number;
  skuId?: string;
  skuName?: string;
  imageAssetRef?: AssetRef;
  badgeText?: string;
  locked?: boolean;
}

/**
 * Restricted SDK injected into CustomWidgetSlot widgets.
 * Intentionally omits fetch, auth tokens, and arbitrary network access.
 */
export interface RestrictedWidgetSDK {
  readonly workspaceId: string;
  readonly namespace: string;
  readonly readOnly: boolean;
  getSnapshot: () => {
    version: number;
    baseSnapshot: DataModel;
    draftState: DataModel;
  };
  dispatchAtomicAction: (action: Omit<AtomicAction, 'baseVersion'>) => Promise<void>;
  subscribe: (
    listener: (snapshot: { version: number; draftState: DataModel }) => void,
  ) => () => void;
}
