import React, { useEffect, useMemo, useState } from 'react';
import { ShieldCheck } from 'lucide-react';
import type { DataModel, RestrictedWidgetSDK } from '../types/a2ui';
import { AlertBanner } from '../catalog/AlertBanner';
import { Badge } from '../catalog/Badge';
import { DiffViewer } from '../catalog/DiffViewer';
import { JsonFallbackView } from '../catalog/JsonFallbackView';
import {
  checkWidgetSizeBudget,
  MAX_WIDGET_BUNDLE_BYTES,
  verifySriIntegrity,
  WIDGET_CSP_POLICY,
} from './sri';

export interface CustomWidgetProps {
  widgetId: string;
  sdk: RestrictedWidgetSDK;
  config?: Record<string, unknown>;
}

export type CustomWidgetComponent = React.ComponentType<CustomWidgetProps>;

export interface CustomWidgetSlotProps {
  widgetId: string;
  packId: string;
  /** Expected SRI digest (`sha256-<base64>`). */
  expectedIntegrity: string;
  /** Precompiled bundle source or serialized artifact used for SRI SHA-256 verification. */
  bundleSource: string | Uint8Array;
  /** Optional explicit gzipped byte size; defaults to byte length of bundleSource. */
  bundleSizeBytes?: number;
  /** Maximum allowed bundle size in bytes (default: 300KB per Spec §6.4). */
  maxBundleBytes?: number;
  /** Restricted State Bus SDK injected into the custom widget (no fetch / no auth token). */
  sdk: RestrictedWidgetSDK;
  /** Optional widget component implementation (registered by pack bundle). */
  WidgetComponent?: CustomWidgetComponent;
  /** Optional static config props passed to widget. */
  config?: Record<string, unknown>;
  /** Baseline and draft snapshot used by ErrorBoundary & security fallback. */
  baseSnapshot?: DataModel;
  draftState?: DataModel;
}

interface ErrorBoundaryProps {
  widgetId: string;
  baseSnapshot: DataModel;
  draftState: DataModel;
  onError?: (error: Error) => void;
  children: React.ReactNode;
}

interface ErrorBoundaryState {
  error: Error | null;
}

/**
 * Mandatory React ErrorBoundary around every CustomWidgetSlot (Spec §6.4):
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
    if (prevProps.widgetId !== this.props.widgetId && this.state.error) {
      this.setState({ error: null });
    }
  }

  render(): React.ReactNode {
    if (this.state.error) {
      return (
        <div className="fde-stack" data-testid={`widget-fallback-${this.props.widgetId}`}>
          <AlertBanner
            tone="warning"
            title={`Custom widget "${this.props.widgetId}" crashed — degraded safely`}
            description={`Runtime error: ${this.state.error.message}. Showing structured Diff & DataModel fallback so you can still review and submit.`}
          />
          <DiffViewer
            title="Fallback Diff Summary"
            baseSnapshot={this.props.baseSnapshot}
            draftState={this.props.draftState}
            compact
          />
          <JsonFallbackView
            title={`Structured Fallback (${this.props.widgetId})`}
            reason="Widget ErrorBoundary fallback active"
            data={this.props.draftState}
          />
        </div>
      );
    }
    return this.props.children;
  }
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

export function CustomWidgetSlot({
  widgetId,
  packId,
  expectedIntegrity,
  bundleSource,
  bundleSizeBytes,
  maxBundleBytes = MAX_WIDGET_BUNDLE_BYTES,
  sdk,
  WidgetComponent,
  config,
  baseSnapshot,
  draftState,
}: CustomWidgetSlotProps) {
  const snapshot = sdk.getSnapshot();
  const effectiveBase = baseSnapshot ?? snapshot.baseSnapshot;
  const effectiveDraft = draftState ?? snapshot.draftState;

  const actualSizeBytes = bundleSizeBytes ?? measureBytes(bundleSource);
  const sizeCheck = useMemo(
    () => checkWidgetSizeBudget(actualSizeBytes, maxBundleBytes),
    [actualSizeBytes, maxBundleBytes],
  );

  const [sriState, setSriState] = useState<{
    status: 'verifying' | 'verified' | 'rejected';
    reason?: string;
    actualIntegrity?: string;
  }>({ status: 'verifying' });

  const restrictedSdk = useMemo(() => sanitizeRestrictedSdk(sdk), [sdk]);

  useEffect(() => {
    let cancelled = false;
    if (!sizeCheck.ok) {
      setSriState({ status: 'rejected', reason: sizeCheck.reason });
      return () => {
        cancelled = true;
      };
    }

    setSriState({ status: 'verifying' });
    verifySriIntegrity(bundleSource, expectedIntegrity)
      .then((res) => {
        if (cancelled) return;
        if (res.valid) {
          setSriState({ status: 'verified', actualIntegrity: res.actualIntegrity });
        } else {
          setSriState({
            status: 'rejected',
            reason: res.reason,
            actualIntegrity: res.actualIntegrity,
          });
        }
      })
      .catch((err) => {
        if (cancelled) return;
        setSriState({
          status: 'rejected',
          reason: err instanceof Error ? err.message : 'SRI verification failed',
        });
      });

    return () => {
      cancelled = true;
    };
  }, [bundleSource, expectedIntegrity, sizeCheck.ok, sizeCheck.reason]);

  if (!sizeCheck.ok || sriState.status === 'rejected') {
    return (
      <div
        className="fde-stack"
        data-testid={`widget-blocked-${widgetId}`}
        data-csp={WIDGET_CSP_POLICY}
      >
        <AlertBanner
          tone="danger"
          title={`CustomWidgetSlot "${widgetId}" blocked by sandbox policy`}
          description={sriState.reason ?? sizeCheck.reason ?? 'Sandbox integrity check failed.'}
        />
        <DiffViewer
          title="Safe Fallback Diff"
          baseSnapshot={effectiveBase}
          draftState={effectiveDraft}
          compact
        />
        <JsonFallbackView
          title={`Sandboxed Fallback (${widgetId})`}
          reason={sriState.reason ?? sizeCheck.reason}
          data={effectiveDraft}
        />
      </div>
    );
  }

  return (
    <div
      className="fde-card fde-stack"
      data-testid={`custom-widget-slot-${widgetId}`}
      data-pack-id={packId}
      data-csp={WIDGET_CSP_POLICY}
      data-sri-status={sriState.status}
    >
      <div className="fde-row-between">
        <div className="fde-row">
          <ShieldCheck size={15} color="var(--fde-success)" />
          <span style={{ fontWeight: 600, fontSize: 13 }}>CustomWidgetSlot · {widgetId}</span>
          <Badge tone="info">CSP connect-src: none</Badge>
          <Badge tone="success">
            SRI Verified ({(actualSizeBytes / 1024).toFixed(1)}KB / {(maxBundleBytes / 1024).toFixed(0)}KB)
          </Badge>
        </div>
        <Badge tone="neutral">Pack: {packId}</Badge>
      </div>

      {sriState.status === 'verifying' ? (
        <div className="fde-muted">Verifying widget SHA-256 SRI integrity...</div>
      ) : WidgetComponent ? (
        <WidgetErrorBoundary
          widgetId={widgetId}
          baseSnapshot={effectiveBase}
          draftState={effectiveDraft}
        >
          <WidgetComponent widgetId={widgetId} sdk={restrictedSdk} config={config} />
        </WidgetErrorBoundary>
      ) : (
        <JsonFallbackView
          title={`Widget "${widgetId}" (no bundle component registered)`}
          reason="Rendering structured fallback view"
          data={effectiveDraft}
        />
      )}
    </div>
  );
}
