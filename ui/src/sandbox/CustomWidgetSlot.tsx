import React, { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import type { DataModel, RestrictedWidgetSDK, SuggestedNextNode } from '../types/a2ui';
import { AlertBanner } from '../catalog/AlertBanner';
import { Badge } from '../catalog/Badge';
import { DiffViewer } from '../catalog/DiffViewer';
import { JsonFallbackView } from '../catalog/JsonFallbackView';
import {
  WIDGET_BRIDGE_PROTOCOL,
  createWidgetInitEnvelope,
  createWidgetStateEnvelope,
  validateWidgetMessageEvent,
  type WidgetBridgeMessageType,
} from './bridge';
import {
  MAX_WIDGET_BUNDLE_BYTES,
  WIDGET_CSP_POLICY,
  checkWidgetSizeBudget,
  scanWidgetBundleForbiddenApis,
  verifySriIntegrity,
} from './sri';

export interface CustomWidgetProps {
  widgetId: string;
  sdk: RestrictedWidgetSDK;
  config?: Record<string, unknown>;
}

export type CustomWidgetComponent = React.ComponentType<CustomWidgetProps>;

export type ResolveWidgetUrlFn = (
  logicalUrl: string,
  context: { widgetId: string; packId: string },
) => string;

export interface CustomWidgetSlotProps {
  widgetId: string;
  packId: string;
  /** Expected SRI digest (`sha256-<base64>`). */
  expectedIntegrity: string;
  /** Precompiled bundle source or serialized artifact used for SRI SHA-256 verification. */
  bundleSource?: string | Uint8Array;
  /** Logical widget bundle URL (`widget://<slot_id>/bundle.js`) or hosted asset URL. */
  bundleUrl?: string;
  /** Resolves logical `widget://<slot_id>/bundle.js` URLs to Studio (Tauri) or Hub asset URLs. */
  resolveWidgetUrl?: ResolveWidgetUrlFn;
  /** Optional custom fetch implementation when loading `bundleUrl`. */
  fetchBundle?: typeof fetch;
  /** Optional explicit gzipped byte size; defaults to byte length of bundleSource. */
  bundleSizeBytes?: number;
  /** Maximum allowed bundle size in bytes (default: 300KB per Spec §5.2). */
  maxBundleBytes?: number;
  /** Restricted State Bus SDK injected into the custom widget (no fetch / no auth token). */
  sdk: RestrictedWidgetSDK;
  /** Optional widget component implementation (backward-compatible in-process mode). */
  WidgetComponent?: CustomWidgetComponent;
  /** Optional static config props passed to widget. */
  config?: Record<string, unknown>;
  /** Baseline and draft snapshot used by ErrorBoundary & security fallback. */
  baseSnapshot?: DataModel;
  draftState?: DataModel;
  /** Invoked when the sandboxed widget posts a validated `fde:widget:handoff` envelope. */
  onHandoff?: (node: SuggestedNextNode) => void;
  /** Init handshake timeout in ms (default: 5000; 0 disables timeout). */
  initTimeoutMs?: number;
  /** Sandboxed iframe height in pixels (default: 320). */
  iframeHeight?: number;
  /** Simulates a widget crash to verify mandatory ErrorBoundary degradation in Studio. */
  simulateCrash?: boolean;
}

export interface ParsedLogicalWidgetUrl {
  slotId: string;
  assetPath: string;
}

const LOGICAL_WIDGET_URL_RE = /^widget:\/\/([a-zA-Z0-9._-]+)\/(.+)$/;
const INBOUND_WIDGET_MESSAGE_TYPES: readonly WidgetBridgeMessageType[] = [
  'fde:widget:init',
  'fde:widget:action',
  'fde:widget:handoff',
  'fde:widget:error',
];

/**
 * Parses a pack-relative logical widget URL (`widget://<slot_id>/bundle.js`)
 * while blocking directory traversal (`..`).
 */
export function parseLogicalWidgetUrl(url: string): ParsedLogicalWidgetUrl | null {
  const match = LOGICAL_WIDGET_URL_RE.exec(url.trim());
  if (!match) return null;
  const [, slotId, assetPath] = match;
  if (
    slotId === '.' ||
    slotId === '..' ||
    assetPath.includes('..') ||
    assetPath.startsWith('/') ||
    assetPath.includes('\\')
  ) {
    return null;
  }
  return { slotId, assetPath };
}

function isSafeResolvedBundleUrl(url: string): boolean {
  const trimmed = url.trim();
  if (!trimmed) return false;
  const lower = trimmed.toLowerCase();
  if (
    lower.startsWith('javascript:') ||
    lower.startsWith('data:') ||
    lower.startsWith('vbscript:')
  ) {
    return false;
  }
  return true;
}

function escapeHtml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

function escapeHtmlAttr(value: string): string {
  return escapeHtml(value).replace(/"/g, '&quot;');
}

function escapeInlineScript(source: string): string {
  return source.replace(/<\/script/gi, '<\\/script');
}

export interface BuildSandboxSrcDocOptions {
  widgetId: string;
  packId: string;
  channelId: string;
  expectedIntegrity: string;
  resolvedBundleUrl?: string;
  bundleSourceText?: string;
}

/**
 * Builds the isolated `srcDoc` HTML hosted inside `<iframe sandbox="allow-scripts">`
 * with strict CSP meta `default-src 'none'; script-src 'self'; connect-src 'none'`
 * and SHA-256 SRI metadata.
 */
export function buildWidgetSandboxSrcDoc({
  widgetId,
  packId,
  channelId,
  expectedIntegrity,
  resolvedBundleUrl,
  bundleSourceText,
}: BuildSandboxSrcDocOptions): string {
  const safeWidgetId = escapeHtmlAttr(widgetId);
  const safePackId = escapeHtmlAttr(packId);
  const safeChannelId = escapeHtmlAttr(channelId);
  const safeIntegrity = escapeHtmlAttr(expectedIntegrity);
  const safeCsp = escapeHtmlAttr(WIDGET_CSP_POLICY);

  const scriptSection = resolvedBundleUrl
    ? `<script defer src="${escapeHtmlAttr(resolvedBundleUrl)}" integrity="${safeIntegrity}" crossorigin="anonymous"></script>`
    : `<script type="application/javascript" data-fde-protocol="${escapeHtmlAttr(WIDGET_BRIDGE_PROTOCOL)}" data-fde-sri="${safeIntegrity}">
(function(){
  var widgetId = ${JSON.stringify(widgetId)};
  var channelId = ${JSON.stringify(channelId)};
  var protocol = ${JSON.stringify(WIDGET_BRIDGE_PROTOCOL)};
  function postToHost(type, payload) {
    window.parent.postMessage({ protocol: protocol, type: type, widgetId: widgetId, channelId: channelId, payload: payload }, '*');
  }
  window.addEventListener('error', function(ev) {
    postToHost('fde:widget:error', { message: ev.message || 'Widget runtime error', code: 'UNCAUGHT_ERROR', fatal: true });
  });
  window.addEventListener('unhandledrejection', function(ev) {
    var msg = ev.reason && ev.reason.message ? ev.reason.message : String(ev.reason || 'Unhandled promise rejection');
    postToHost('fde:widget:error', { message: msg, code: 'UNHANDLED_REJECTION', fatal: true });
  });
  window.__FDE_WIDGET_BRIDGE__ = {
    widgetId: widgetId,
    channelId: channelId,
    dispatchAtomicAction: function(action) { postToHost('fde:widget:action', action); },
    navigateHandoff: function(handoff) { postToHost('fde:widget:handoff', handoff); },
    reportError: function(message, code) { postToHost('fde:widget:error', { message: message, code: code, fatal: true }); }
  };
  postToHost('fde:widget:init', { ready: true });
})();
${escapeInlineScript(bundleSourceText ?? '')}
</script>`;

  return `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta http-equiv="Content-Security-Policy" content="${safeCsp}" />
  <title>FDE Widget Sandbox · ${escapeHtml(widgetId)}</title>
</head>
<body>
  <div id="fde-widget-root" data-widget-id="${safeWidgetId}" data-pack-id="${safePackId}" data-channel-id="${safeChannelId}"></div>
  ${scriptSection}
</body>
</html>`;
}

interface ErrorBoundaryProps {
  widgetId: string;
  resetKey?: string;
  baseSnapshot: DataModel;
  draftState: DataModel;
  onError?: (error: Error) => void;
  children: React.ReactNode;
}

interface ErrorBoundaryState {
  error: Error | null;
}

function WidgetCrashFallback({
  widgetId,
  message,
  baseSnapshot,
  draftState,
}: {
  widgetId: string;
  message: string;
  baseSnapshot: DataModel;
  draftState: DataModel;
}) {
  return (
    <div className="fde-stack" data-testid={`widget-fallback-${widgetId}`}>
      <AlertBanner
        tone="warning"
        title={`Custom widget "${widgetId}" crashed — degraded safely`}
        description={`Runtime error: ${message}. Showing structured Diff & DataModel fallback so you can still review and submit.`}
      />
      <DiffViewer
        title="Fallback Diff Summary"
        baseSnapshot={baseSnapshot}
        draftState={draftState}
        compact
      />
      <JsonFallbackView
        title={`Structured Fallback (${widgetId})`}
        reason="Widget ErrorBoundary fallback active"
        data={draftState}
      />
    </div>
  );
}

/**
 * Mandatory React ErrorBoundary around every CustomWidgetSlot (Spec §5.2):
 * catches any runtime crash and degrades to DiffViewer + JsonFallbackView so
 * submission is never blocked by a white screen.
 */
export class WidgetErrorBoundary extends React.Component<ErrorBoundaryProps, ErrorBoundaryState> {
  state: ErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return { error };
  }

  componentDidCatch(error: Error): void {
    this.props.onError?.(error);
  }

  componentDidUpdate(prevProps: ErrorBoundaryProps): void {
    if (
      (prevProps.widgetId !== this.props.widgetId || prevProps.resetKey !== this.props.resetKey) &&
      this.state.error
    ) {
      this.setState({ error: null });
    }
  }

  render(): React.ReactNode {
    if (this.state.error) {
      return (
        <WidgetCrashFallback
          widgetId={this.props.widgetId}
          message={this.state.error.message}
          baseSnapshot={this.props.baseSnapshot}
          draftState={this.props.draftState}
        />
      );
    }
    return this.props.children;
  }
}

function SimulatedCrashTrigger(): never {
  throw new Error('Simulated widget runtime crash');
}

/**
 * Strips any accidental non-SDK properties and returns a frozen restricted SDK
 * guaranteeing zero direct fetch/network escape hatches.
 */
function sanitizeRestrictedSdk(sdk: RestrictedWidgetSDK): RestrictedWidgetSDK {
  const safeSdk: RestrictedWidgetSDK = {
    workspaceId: sdk.workspaceId,
    namespace: sdk.namespace,
    readOnly: Boolean(sdk.readOnly),
    getSnapshot: () => sdk.getSnapshot(),
    dispatchAtomicAction: (action) => sdk.dispatchAtomicAction(action),
    subscribe: (listener) => sdk.subscribe(listener),
  };
  return Object.freeze(safeSdk);
}

function measureBytes(source: string | Uint8Array): number {
  if (typeof source === 'string') {
    return new TextEncoder().encode(source).byteLength;
  }
  return source.byteLength;
}

function decodeSourceText(source: string | Uint8Array): string {
  if (typeof source === 'string') return source;
  return new TextDecoder().decode(source);
}

function createChannelId(widgetId: string): string {
  const rand = Math.random().toString(36).slice(2, 10);
  return `fde-ch-${widgetId}-${rand}`;
}

interface VerificationState {
  status: 'verifying' | 'verified' | 'rejected';
  reason?: string;
  actualIntegrity?: string;
  actualSizeBytes?: number;
  resolvedBundleUrl?: string;
  bundleSourceText?: string;
}

export function CustomWidgetSlot({
  widgetId,
  packId,
  expectedIntegrity,
  bundleSource,
  bundleUrl,
  resolveWidgetUrl,
  fetchBundle,
  bundleSizeBytes,
  maxBundleBytes = MAX_WIDGET_BUNDLE_BYTES,
  sdk,
  WidgetComponent,
  config,
  baseSnapshot,
  draftState,
  onHandoff,
  initTimeoutMs = 5000,
  iframeHeight = 320,
  simulateCrash = false,
}: CustomWidgetSlotProps) {
  const snapshot = sdk.getSnapshot();
  const effectiveBase = baseSnapshot ?? snapshot.baseSnapshot;
  const effectiveDraft = draftState ?? snapshot.draftState;

  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const channelId = useMemo(() => createChannelId(widgetId), [widgetId]);

  const initialSizeBytes =
    bundleSizeBytes !== undefined
      ? bundleSizeBytes
      : bundleSource !== undefined
        ? measureBytes(bundleSource)
        : undefined;

  const initialSizeCheck = useMemo(
    () =>
      initialSizeBytes !== undefined
        ? checkWidgetSizeBudget(initialSizeBytes, maxBundleBytes)
        : { ok: true, sizeBytes: 0, maxBytes: maxBundleBytes },
    [initialSizeBytes, maxBundleBytes],
  );

  const [sriState, setSriState] = useState<VerificationState>({ status: 'verifying' });
  const [runtimeError, setRuntimeError] = useState<Error | null>(null);
  const [bridgeReady, setBridgeReady] = useState(false);

  const restrictedSdk = useMemo(() => sanitizeRestrictedSdk(sdk), [sdk]);

  // Reset runtime crash state when widget identity or bundle changes
  useEffect(() => {
    setRuntimeError(null);
    setBridgeReady(false);
  }, [widgetId, bundleSource, bundleUrl, expectedIntegrity, simulateCrash]);

  // Step 1: Resolve bundle URL (if any), fetch bundle bytes if needed, check 300KB budget,
  // scan forbidden APIs, and verify real SHA-256 SRI digest.
  useEffect(() => {
    let cancelled = false;

    if (!initialSizeCheck.ok) {
      setSriState({
        status: 'rejected',
        reason: initialSizeCheck.reason,
        actualSizeBytes: initialSizeCheck.sizeBytes,
      });
      return () => {
        cancelled = true;
      };
    }

    async function loadAndVerify() {
      setSriState({ status: 'verifying' });

      let resolvedUrl: string | undefined;
      if (bundleUrl && bundleUrl.trim().length > 0) {
        const trimmedUrl = bundleUrl.trim();
        if (trimmedUrl.startsWith('widget://')) {
          const parsed = parseLogicalWidgetUrl(trimmedUrl);
          if (!parsed) {
            setSriState({
              status: 'rejected',
              reason: `Invalid logical widget URL "${trimmedUrl}" (must match widget://<slot_id>/<asset_path> without traversal)`,
            });
            return;
          }
          if (!resolveWidgetUrl) {
            setSriState({
              status: 'rejected',
              reason: `Logical widget URL "${trimmedUrl}" requires a resolveWidgetUrl resolver`,
            });
            return;
          }
          resolvedUrl = resolveWidgetUrl(trimmedUrl, { widgetId, packId });
        } else {
          resolvedUrl = resolveWidgetUrl
            ? resolveWidgetUrl(trimmedUrl, { widgetId, packId })
            : trimmedUrl;
        }

        if (!isSafeResolvedBundleUrl(resolvedUrl)) {
          setSriState({
            status: 'rejected',
            reason: `Disallowed resolved widget bundle URL "${resolvedUrl}"`,
          });
          return;
        }
      }

      let contentToVerify: string | Uint8Array | undefined = bundleSource;

      if (
        (contentToVerify === undefined ||
          (typeof contentToVerify === 'string' && contentToVerify.length === 0)) &&
        resolvedUrl
      ) {
        const fetcher = fetchBundle ?? globalThis.fetch;
        if (typeof fetcher !== 'function') {
          setSriState({
            status: 'rejected',
            reason: 'No fetch implementation available to load widget bundle URL',
          });
          return;
        }
        const response = await fetcher(resolvedUrl);
        if (!response.ok) {
          setSriState({
            status: 'rejected',
            reason: `Failed to fetch widget bundle (${response.status} ${response.statusText || 'error'})`,
          });
          return;
        }
        if (typeof response.arrayBuffer === 'function') {
          const buf = await response.arrayBuffer();
          contentToVerify = new Uint8Array(buf);
        } else {
          contentToVerify = await response.text();
        }
      }

      if (cancelled) return;

      if (contentToVerify === undefined) {
        setSriState({
          status: 'rejected',
          reason: 'CustomWidgetSlot requires either bundleSource or bundleUrl',
        });
        return;
      }

      const measuredBytes = bundleSizeBytes ?? measureBytes(contentToVerify);
      const sizeRes = checkWidgetSizeBudget(measuredBytes, maxBundleBytes);
      if (!sizeRes.ok) {
        setSriState({
          status: 'rejected',
          reason: sizeRes.reason,
          actualSizeBytes: measuredBytes,
        });
        return;
      }

      const apiScan = scanWidgetBundleForbiddenApis(contentToVerify);
      if (!apiScan.ok) {
        setSriState({
          status: 'rejected',
          reason: apiScan.reason,
          actualSizeBytes: measuredBytes,
        });
        return;
      }

      const sriRes = await verifySriIntegrity(contentToVerify, expectedIntegrity);
      if (cancelled) return;

      if (!sriRes.valid) {
        setSriState({
          status: 'rejected',
          reason: sriRes.reason,
          actualIntegrity: sriRes.actualIntegrity,
          actualSizeBytes: measuredBytes,
        });
        return;
      }

      setSriState({
        status: 'verified',
        actualIntegrity: sriRes.actualIntegrity,
        actualSizeBytes: measuredBytes,
        resolvedBundleUrl: resolvedUrl,
        bundleSourceText: decodeSourceText(contentToVerify),
      });
    }

    loadAndVerify().catch((err) => {
      if (cancelled) return;
      setSriState({
        status: 'rejected',
        reason: err instanceof Error ? err.message : 'Widget bundle load/SRI verification failed',
      });
    });

    return () => {
      cancelled = true;
    };
  }, [
    bundleSource,
    bundleUrl,
    bundleSizeBytes,
    expectedIntegrity,
    fetchBundle,
    initialSizeCheck.ok,
    initialSizeCheck.reason,
    initialSizeCheck.sizeBytes,
    maxBundleBytes,
    packId,
    resolveWidgetUrl,
    widgetId,
  ]);

  const isIframeMode = !WidgetComponent && sriState.status === 'verified' && !runtimeError && !simulateCrash;

  const sandboxSrcDoc = useMemo(() => {
    if (!isIframeMode) return '';
    return buildWidgetSandboxSrcDoc({
      widgetId,
      packId,
      channelId,
      expectedIntegrity: sriState.actualIntegrity ?? expectedIntegrity,
      resolvedBundleUrl: sriState.resolvedBundleUrl,
      bundleSourceText: sriState.bundleSourceText,
    });
  }, [
    channelId,
    expectedIntegrity,
    isIframeMode,
    packId,
    sriState.actualIntegrity,
    sriState.bundleSourceText,
    sriState.resolvedBundleUrl,
    widgetId,
  ]);

  // Step 2: Async postMessage StateBus bridge + init timeout watchdog for sandboxed iframe
  useLayoutEffect(() => {
    if (!isIframeMode) return;

    let handshakeReceived = false;
    let timeoutHandle: ReturnType<typeof setTimeout> | undefined;

    const clearWatchdog = () => {
      if (timeoutHandle !== undefined) {
        clearTimeout(timeoutHandle);
        timeoutHandle = undefined;
      }
    };

    const postInitState = () => {
      const targetWin = iframeRef.current?.contentWindow;
      if (!targetWin || typeof targetWin.postMessage !== 'function') return;
      const snap = restrictedSdk.getSnapshot();
      const envelope = createWidgetInitEnvelope(
        widgetId,
        {
          workspaceId: restrictedSdk.workspaceId,
          namespace: restrictedSdk.namespace,
          readOnly: restrictedSdk.readOnly,
          version: snap.version,
          baseSnapshot: snap.baseSnapshot,
          draftState: snap.draftState,
          config,
        },
        { channelId },
      );
      targetWin.postMessage(envelope, '*');
    };

    if (initTimeoutMs > 0) {
      timeoutHandle = setTimeout(() => {
        if (!handshakeReceived) {
          setRuntimeError(
            new Error(
              `Custom widget "${widgetId}" init handshake timed out after ${initTimeoutMs}ms`,
            ),
          );
        }
      }, initTimeoutMs);
    }

    const handleMessage = (event: MessageEvent) => {
      const expectedSource = iframeRef.current?.contentWindow;
      const validation = validateWidgetMessageEvent(event, {
        expectedWidgetId: widgetId,
        expectedChannelId: channelId,
        expectedSource,
        allowedTypes: INBOUND_WIDGET_MESSAGE_TYPES,
      });

      if (!validation.ok) {
        return;
      }

      const { envelope } = validation;
      handshakeReceived = true;
      clearWatchdog();

      switch (envelope.type) {
        case 'fde:widget:init':
          setBridgeReady(true);
          postInitState();
          break;

        case 'fde:widget:action':
          setBridgeReady(true);
          if (!restrictedSdk.readOnly) {
            void Promise.resolve(restrictedSdk.dispatchAtomicAction(envelope.payload)).catch(
              (err) => {
                setRuntimeError(
                  err instanceof Error ? err : new Error('Widget atomic action rejected'),
                );
              },
            );
          }
          break;

        case 'fde:widget:handoff':
          setBridgeReady(true);
          onHandoff?.({
            capabilityId: envelope.payload.capabilityId,
            packId: envelope.payload.packId,
            title: envelope.payload.title ?? envelope.payload.capabilityId,
            mappedParams: envelope.payload.mappedParams,
            reason: envelope.payload.reason,
          });
          break;

        case 'fde:widget:error':
          setRuntimeError(new Error(envelope.payload.message));
          break;
      }
    };

    window.addEventListener('message', handleMessage);

    const unsubscribe = restrictedSdk.subscribe((nextSnap) => {
      const targetWin = iframeRef.current?.contentWindow;
      if (!targetWin || typeof targetWin.postMessage !== 'function') return;
      const stateEnvelope = createWidgetStateEnvelope(
        widgetId,
        {
          version: nextSnap.version,
          draftState: nextSnap.draftState,
          readOnly: restrictedSdk.readOnly,
        },
        { channelId },
      );
      targetWin.postMessage(stateEnvelope, '*');
    });

    return () => {
      clearWatchdog();
      window.removeEventListener('message', handleMessage);
      unsubscribe();
    };
  }, [channelId, config, initTimeoutMs, isIframeMode, onHandoff, restrictedSdk, widgetId]);

  if (!initialSizeCheck.ok || sriState.status === 'rejected') {
    return (
      <div
        className="fde-stack"
        data-testid={`widget-blocked-${widgetId}`}
        data-csp={WIDGET_CSP_POLICY}
      >
        <AlertBanner
          tone="danger"
          title={`CustomWidgetSlot "${widgetId}" blocked by sandbox policy`}
          description={sriState.reason ?? initialSizeCheck.reason ?? 'Sandbox integrity check failed.'}
        />
        <DiffViewer
          title="Safe Fallback Diff"
          baseSnapshot={effectiveBase}
          draftState={effectiveDraft}
          compact
        />
        <JsonFallbackView
          title={`Sandboxed Fallback (${widgetId})`}
          reason={sriState.reason ?? initialSizeCheck.reason}
          data={effectiveDraft}
        />
      </div>
    );
  }

  if (runtimeError) {
    return (
      <WidgetCrashFallback
        widgetId={widgetId}
        message={runtimeError.message}
        baseSnapshot={effectiveBase}
        draftState={effectiveDraft}
      />
    );
  }

  const displayedSizeBytes = sriState.actualSizeBytes ?? initialSizeBytes ?? 0;

  return (
    <div
      className="fde-card fde-stack"
      data-testid={`custom-widget-slot-${widgetId}`}
      data-pack-id={packId}
      data-csp={WIDGET_CSP_POLICY}
      data-sri-status={sriState.status}
      data-channel-id={channelId}
      data-resolved-bundle-url={sriState.resolvedBundleUrl ?? ''}
    >
      <div className="fde-row-between">
        <div className="fde-row">
          <ShieldCheck size={15} color="var(--fde-success)" />
          <span style={{ fontWeight: 600, fontSize: 13 }}>CustomWidgetSlot · {widgetId}</span>
          <Badge tone="info">CSP connect-src: none</Badge>
          {sriState.status === 'verified' && (
            <Badge tone="success">
              SRI Verified ({(displayedSizeBytes / 1024).toFixed(1)}KB / {(maxBundleBytes / 1024).toFixed(0)}KB)
            </Badge>
          )}
          {isIframeMode && (
            <Badge tone={bridgeReady ? 'success' : 'neutral'}>
              {bridgeReady ? 'Sandbox Bridge Ready' : 'iframe sandbox'}
            </Badge>
          )}
        </div>
        <Badge tone="neutral">Pack: {packId}</Badge>
      </div>

      {sriState.status === 'verifying' ? (
        <div className="fde-muted">Verifying widget SHA-256 SRI integrity...</div>
      ) : (
        <WidgetErrorBoundary
          widgetId={widgetId}
          resetKey={`${widgetId}:${simulateCrash ? 'crash' : 'ok'}`}
          baseSnapshot={effectiveBase}
          draftState={effectiveDraft}
        >
          {simulateCrash ? (
            <SimulatedCrashTrigger />
          ) : WidgetComponent ? (
            <WidgetComponent widgetId={widgetId} sdk={restrictedSdk} config={config} />
          ) : (
            <iframe
              ref={iframeRef}
              title={`CustomWidgetSlot ${widgetId}`}
              data-testid={`custom-widget-iframe-${widgetId}`}
              data-channel-id={channelId}
              sandbox="allow-scripts"
              referrerPolicy="no-referrer"
              srcDoc={sandboxSrcDoc}
              onLoad={() => {
                const targetWin = iframeRef.current?.contentWindow;
                if (!targetWin || typeof targetWin.postMessage !== 'function') return;
                const snap = restrictedSdk.getSnapshot();
                targetWin.postMessage(
                  createWidgetInitEnvelope(
                    widgetId,
                    {
                      workspaceId: restrictedSdk.workspaceId,
                      namespace: restrictedSdk.namespace,
                      readOnly: restrictedSdk.readOnly,
                      version: snap.version,
                      baseSnapshot: snap.baseSnapshot,
                      draftState: snap.draftState,
                      config,
                    },
                    { channelId },
                  ),
                  '*',
                );
              }}
              style={{
                width: '100%',
                height: iframeHeight,
                border: '1px solid var(--fde-border)',
                borderRadius: 'var(--fde-radius-sm)',
                background: 'var(--fde-surface)',
              }}
            />
          )}
        </WidgetErrorBoundary>
      )}
    </div>
  );
}
