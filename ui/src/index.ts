/**
 * @fde-studio/ui — FDE View (/h5/) Ultra-Lightweight IM & Approval Landing Micro-App.
 * Powered exclusively by @fde/a2ui-kit v2 protocol cards and unified SDK.
 */

export { HostedA2UIPage, type HostedA2UIPageProps } from './hosted/HostedA2UIPage';
export { H5ApprovalView, type H5ApprovalViewProps } from './hosted/H5ApprovalView';
export { H5DraftSheetView, type H5DraftSheetViewProps } from './hosted/H5DraftSheetView';
export { H5HomeView, type H5HomeViewProps } from './hosted/H5HomeView';
export { H5ImBindView, type H5ImBindViewProps } from './hosted/H5ImBindView';
export { H5FollowUpBar, type H5FollowUpBarProps } from './hosted/H5FollowUpBar';
export { parseH5Route, detectImEnvironment, type ParsedH5Route, type H5RouteKind } from './hosted/h5Route';
export {
  ApprovalClient,
  ConfirmDiffCard,
  createApprovalClient,
  createTimelineClient,
  ExecutionReceiptCard,
  MobileBottomSheet,
  ProtocolApiError,
  TimelineClient,
} from '@fde/a2ui-kit';
