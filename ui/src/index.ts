/**
 * @fde-studio/ui — Unified React 19 A2UI Core Catalog, Workspace State Bus Client,
 * CustomWidgetSlot Sandbox, Hosted H5 4-View App, and MCP Apps (ui://) Renderer.
 *
 * Shared across FDE Studio simulation, Enterprise Hub Hosted H5, MCP Apps (ui://),
 * and Phase-2 offline WebView mobile shells.
 */

export * from './types/a2ui';
export {
  I18nProvider,
  useI18n,
  t,
  type Locale,
  type MessageKey,
  type I18nProviderProps,
  type I18nContextValue,
} from './i18n';
export * from './catalog';
export {
  A2UISurfaceRenderer,
  type A2UISurfaceRendererProps,
} from './renderer/A2UISurfaceRenderer';
export {
  CustomWidgetSlot,
  WidgetErrorBoundary,
  buildWidgetSandboxSrcDoc,
  parseLogicalWidgetUrl,
  type BuildSandboxSrcDocOptions,
  type CustomWidgetComponent,
  type CustomWidgetProps,
  type CustomWidgetSlotProps,
  type ParsedLogicalWidgetUrl,
  type ResolveWidgetUrlFn,
} from './sandbox/CustomWidgetSlot';
export {
  MAX_WIDGET_BUNDLE_BYTES,
  WIDGET_CSP_POLICY,
  checkWidgetSizeBudget,
  computeSha256Bytes,
  computeSha256Hex,
  computeSha256Sri,
  scanWidgetBundleForbiddenApis,
  verifySriIntegrity,
  type ForbiddenApiScanResult,
  type SizeBudgetResult,
  type SriVerificationResult,
} from './sandbox/sri';
export {
  WIDGET_BRIDGE_PROTOCOL,
  WIDGET_MESSAGE_TYPES,
  createWidgetActionEnvelope,
  createWidgetErrorEnvelope,
  createWidgetHandoffEnvelope,
  createWidgetInitEnvelope,
  createWidgetStateEnvelope,
  isWidgetPostMessageEnvelope,
  validateWidgetMessage,
  validateWidgetMessageEvent,
  type WidgetActionEnvelope,
  type WidgetActionPayload,
  type WidgetBridgeMessageType,
  type WidgetErrorEnvelope,
  type WidgetErrorPayload,
  type WidgetHandoffEnvelope,
  type WidgetHandoffPayload,
  type WidgetInitEnvelope,
  type WidgetInitPayload,
  type WidgetMessageValidationOptions,
  type WidgetMessageValidationResult,
  type WidgetPostMessageEnvelope,
  type WidgetStateEnvelope,
  type WidgetStatePayload,
} from './sandbox/bridge';
export {
  RawMediaBlobForbiddenError,
  assertNoRawBase64Media,
  containsRawBase64Media,
  findBase64Paths,
  isBase64DataUri,
} from './bus/base64Guard';
export {
  StateBusClient,
  applyAtomicActionToDraft,
  type ConnectionStatus,
  type EventSourceLike,
  type StateBusClientOptions,
  type StateBusResponse,
  type StateBusServerEvent,
  type StateBusTransportAdapter,
  type TransportMode,
  type VersionConflictEvent,
  type WebSocketLike,
} from './bus/stateBusClient';
export {
  AssetClient,
  assertValidAssetRef,
  validateFileAgainstPolicy,
  type AssetClientLike,
  type AssetClientOptions,
  type AssetUploadContext,
  type PreviewUrlResult,
} from './bus/assetClient';
export {
  ChatIntentView,
  type ChatIntentViewProps,
} from './views/ChatIntentView';
export {
  CollaborativeWorkspaceView,
  type CollaborativeWorkspaceViewProps,
} from './views/CollaborativeWorkspaceView';
export {
  ActionableInboxView,
  type ActionableInboxViewProps,
  type InboxTab,
} from './views/ActionableInboxView';
export {
  ExecutionAuditView,
  type ExecutionAuditViewProps,
} from './views/ExecutionAuditView';
export {
  FdeWorkspaceApp,
  type EndUserViewId,
  type FdeWorkspaceAppProps,
} from './app/FdeWorkspaceApp';
export {
  McpAppRoot,
  bootstrapMcpApp,
  resolveMcpAppConfig,
  type McpAppBootstrapConfig,
  type McpAppRootProps,
} from './mcpAppEntry';
export {
  createDemoAlerts,
  createDemoApprovals,
  createDemoExecutions,
  createDemoMessages,
  createDemoWorkspaces,
} from './data/demoFixtures';
