/**
 * @fde-studio/ui — FDE View (/h5/) Hosted A2UI mobile & IM deep-link shell.
 * Powered exclusively by @fde/a2ui-kit (core-v1).
 */

export { HostedA2UIPage, type HostedA2UIPageProps } from './hosted/HostedA2UIPage';
export { HostedConfirmCard, type HostedConfirmCardProps } from './hosted/HostedConfirmCard';
export { useHostedSession, parseHostedQuery, type ParsedHostedParams } from './hosted/useHostedSession';
export {
  HostedApiError,
  HostedSessionApi,
  type HostedSessionApiOptions,
} from './hosted/hostedSessionApi';
export * from './hosted/hostedTypes';
