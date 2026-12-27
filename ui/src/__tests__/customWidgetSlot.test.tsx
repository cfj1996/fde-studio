import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import {
  CustomWidgetSlot,
  MAX_WIDGET_BUNDLE_BYTES,
  StateBusClient,
  WIDGET_CSP_POLICY,
  computeSha256Sri,
  createDemoWorkspaces,
  type CustomWidgetProps,
} from '../index';

function HealthyWidget({ sdk }: CustomWidgetProps) {
  const snap = sdk.getSnapshot();
  const hasFetchProp = 'fetch' in (sdk as unknown as Record<string, unknown>);
  const hasTokenProp = 'authToken' in (sdk as unknown as Record<string, unknown>);

  return (
    <div data-testid="healthy-widget">
      <span>Healthy Widget v{snap.version}</span>
      <span data-testid="sdk-escape-check">
        {hasFetchProp || hasTokenProp ? 'LEAKED' : 'ISOLATED'}
      </span>
      <button
        type="button"
        onClick={() =>
          void sdk.dispatchAtomicAction({
            type: 'update_field',
            targetId: 'note',
            payload: { path: 'note', value: 'Updated via restricted SDK' },
          })
        }
      >
        Dispatch Widget Action
      </button>
    </div>
  );
}

function CrashingWidget(): never {
  throw new Error('Simulated third-party widget TypeError');
}

describe('CustomWidgetSlot Sandbox (SRI, 300KB Budget, Restricted SDK, ErrorBoundary)', () => {
  it('verifies SHA-256 SRI, enforces CSP metadata, and injects frozen restricted SDK', async () => {
    const user = userEvent.setup();
    const bus = new StateBusClient({ transportMode: 'local' });
    const [ws] = createDemoWorkspaces();
    bus.seedWorkspaces([ws]);
    const sdk = bus.createRestrictedWidgetSDK(ws.workspaceId);

    const bundleSource = 'export const widget = () => "mall-custom-picker-v1";';
    const validSri = await computeSha256Sri(bundleSource);

    render(
      <CustomWidgetSlot
        widgetId="mall-floor-preview"
        packId="mall-listing"
        expectedIntegrity={validSri}
        bundleSource={bundleSource}
        sdk={sdk}
        WidgetComponent={HealthyWidget}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('healthy-widget')).toBeInTheDocument();
    });

    const container = screen.getByTestId('custom-widget-slot-mall-floor-preview');
    expect(container).toHaveAttribute('data-csp', WIDGET_CSP_POLICY);
    expect(container).toHaveAttribute('data-sri-status', 'verified');
    expect(screen.getByTestId('sdk-escape-check')).toHaveTextContent('ISOLATED');

    await user.click(screen.getByRole('button', { name: 'Dispatch Widget Action' }));
    expect(bus.getWorkspace(ws.workspaceId)?.draftState.note).toBe('Updated via restricted SDK');
  });

  it('rejects tampered SRI hash and degrades cleanly to DiffViewer + JsonFallbackView', async () => {
    const bus = new StateBusClient({ transportMode: 'local' });
    const [ws] = createDemoWorkspaces();
    bus.seedWorkspaces([ws]);
    const sdk = bus.createRestrictedWidgetSDK(ws.workspaceId);

    render(
      <CustomWidgetSlot
        widgetId="tampered-widget"
        packId="mall-listing"
        expectedIntegrity="sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
        bundleSource="console.log('tampered bundle');"
        sdk={sdk}
        WidgetComponent={HealthyWidget}
      />,
    );

    await waitFor(() => {
      expect(screen.getByTestId('widget-blocked-tampered-widget')).toBeInTheDocument();
    });
    expect(screen.queryByTestId('healthy-widget')).not.toBeInTheDocument();
    expect(screen.getAllByText(/SRI SHA-256 integrity mismatch/i).length).toBeGreaterThan(0);
    expect(screen.getByTestId('diff-viewer')).toBeInTheDocument();
    expect(screen.getByTestId('json-fallback-view')).toBeInTheDocument();
  });

  it('rejects widget bundles exceeding the 300KB size budget', async () => {
    const bus = new StateBusClient({ transportMode: 'local' });
    const [ws] = createDemoWorkspaces();
    bus.seedWorkspaces([ws]);
    const sdk = bus.createRestrictedWidgetSDK(ws.workspaceId);

    const bundleSource = 'export default 1;';
    const validSri = await computeSha256Sri(bundleSource);

    render(
      <CustomWidgetSlot
        widgetId="oversized-widget"
        packId="mall-listing"
        expectedIntegrity={validSri}
        bundleSource={bundleSource}
        bundleSizeBytes={MAX_WIDGET_BUNDLE_BYTES + 1024}
        sdk={sdk}
        WidgetComponent={HealthyWidget}
      />,
    );

    expect(screen.getByTestId('widget-blocked-oversized-widget')).toBeInTheDocument();
    expect(screen.getAllByText(/exceeds 300 KB budget/i).length).toBeGreaterThan(0);
    expect(screen.queryByTestId('healthy-widget')).not.toBeInTheDocument();
  });

  it('catches runtime widget crashes via ErrorBoundary and degrades to DiffViewer + JsonFallbackView without white-screening', async () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      const bus = new StateBusClient({ transportMode: 'local' });
      const [ws] = createDemoWorkspaces();
      bus.seedWorkspaces([ws]);
      const sdk = bus.createRestrictedWidgetSDK(ws.workspaceId);

      const bundleSource = 'export const crash = true;';
      const validSri = await computeSha256Sri(bundleSource);

      render(
        <CustomWidgetSlot
          widgetId="crashing-widget"
          packId="store-replenish"
          expectedIntegrity={validSri}
          bundleSource={bundleSource}
          sdk={sdk}
          WidgetComponent={CrashingWidget}
        />,
      );

      await waitFor(() => {
        expect(screen.getByTestId('widget-fallback-crashing-widget')).toBeInTheDocument();
      });
      expect(screen.getByText(/Simulated third-party widget TypeError/)).toBeInTheDocument();
      expect(screen.getByTestId('diff-viewer')).toBeInTheDocument();
      expect(screen.getByTestId('json-fallback-view')).toBeInTheDocument();
    } finally {
      errorSpy.mockRestore();
    }
  });
});
