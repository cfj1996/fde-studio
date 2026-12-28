import React, { useState } from 'react';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { setLocale } from '../i18n';

beforeAll(() => {
  setLocale('en-US');
});

afterAll(() => {
  setLocale('zh-CN');
});
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { computeSha256Sri } from '@fde-studio/ui';
import {
  DRAFT_VERSION_SENTINEL,
  MAX_WIDGET_GZIP_BYTES,
  type A2UISurface,
  type BusinessPack,
  type WidgetBuildResult,
} from '../types/packContract';
import {
  A2UITemplateEditor,
  ENTERPRISE_SURFACE_PRESETS,
  OFFICIAL_CORE_CATALOG_COMPONENTS,
} from '../components/surface/A2UITemplateEditor';
import { CustomWidgetPanel } from '../components/surface/CustomWidgetPanel';

function createSurfaceTestPack(): BusinessPack {
  return {
    manifest: {
      id: 'mall-refund-ops',
      name: 'Mall Refund Ops',
      namespace: 'mall',
      version: DRAFT_VERSION_SENTINEL,
    },
    connectors: {},
    capabilities: {
      'mall.order_refund': {
        id: 'mall.order_refund',
        name: 'Order Refund',
        entities: ['order'],
        query_pipeline: {
          timeout: '10s',
          steps: [],
          output: { refundable_balance: 'steps.fetch_order.balance' },
        },
        atomic_actions: [
          {
            id: 'set_refund_amount',
            description: 'Update refund amount by semantic order_id',
            target_path: 'draft.refund_amount',
          },
          {
            id: 'attach_refund_evidence',
            description: 'Attach evidence photo ref',
            target_path: 'evidence_assets',
          },
        ],
        handoff_edges: [
          {
            id: 'edge_release_stock',
            target: 'wms::wms.release_stock',
            title: 'Release Reserved Stock',
            when_expr: 'output.refundable_balance >= 0',
            param_mapping: { sku_id: 'output.sku_id' },
          },
        ],
        deep_link_url: 'https://mall.corp.internal/orders/${input.order_id}',
        surface_id: 'refund_surface',
      },
    },
    surfaces: {
      refund_surface: {
        id: 'refund_surface',
        version: '1.0.0',
        title: 'Order Refund Workbench',
        catalog: 'fde-core-v1',
        root: ENTERPRISE_SURFACE_PRESETS[0].buildRoot(),
        actions: [
          {
            id: 'btn_submit_refund',
            label: 'Confirm Refund',
            variant: 'primary',
            action_type: 'set_refund_amount',
            requires_confirm: true,
          },
        ],
        custom_widget: {
          url: 'widget://refund_heatmap/bundle.js',
          sri_hash: '',
          max_gzip_bytes: MAX_WIDGET_GZIP_BYTES,
        },
      },
    },
  };
}

describe('A2UITemplateEditor with real @fde-studio/ui A2UISurfaceRenderer & NextNodesBanner', () => {
  it('renders real A2UISurfaceRenderer from ui/, toggles Approval Read-Only & Mobile 375px, restricts actions to declared atomic_actions, and renders NextNodesBanner', () => {
    const Wrapper: React.FC = () => {
      const [pack, setPack] = useState<BusinessPack>(() => createSurfaceTestPack());
      const cap = pack.capabilities['mall.order_refund'];
      const surface = pack.surfaces!.refund_surface;
      return (
        <A2UITemplateEditor
          pack={pack}
          capabilityId="mall.order_refund"
          capability={cap}
          surface={surface}
          onChangeSurface={(nextSurface) =>
            setPack((prev) => ({
              ...prev,
              surfaces: { ...(prev.surfaces ?? {}), refund_surface: nextSurface },
            }))
          }
          onChangeCapability={(nextCap) =>
            setPack((prev) => ({
              ...prev,
              capabilities: { ...prev.capabilities, 'mall.order_refund': nextCap },
            }))
          }
        />
      );
    };

    render(<Wrapper />);

    // 1. All 23 official Core Catalog components and 4 enterprise presets are available
    expect(OFFICIAL_CORE_CATALOG_COMPONENTS).toHaveLength(23);
    expect(OFFICIAL_CORE_CATALOG_COMPONENTS).toContain('NextNodesBanner');
    expect(ENTERPRISE_SURFACE_PRESETS).toHaveLength(4);
    const catalogSelect = screen.getByTestId('catalog-component-select');
    expect(within(catalogSelect).getAllByRole('option')).toHaveLength(23);

    // 2. Real A2UISurfaceRenderer from @fde-studio/ui is mounted
    const realSurface = screen.getByTestId('a2ui-surface-refund_surface');
    expect(realSurface).toBeInTheDocument();
    expect(realSurface.getAttribute('data-readonly')).toBe('false');

    // 3. Real NextNodesBanner from @fde-studio/ui renders handoff candidate card
    expect(screen.getByText('Release Reserved Stock')).toBeInTheDocument();

    // 4. Toggle Approval Read-Only mode -> sets readOnly=true on real A2UISurfaceRenderer
    fireEvent.click(screen.getByTestId('preview-mode-readonly-btn'));
    expect(realSurface.getAttribute('data-readonly')).toBe('true');
    expect(screen.getByText('Read-Only Snapshot')).toBeInTheDocument();

    // 5. Toggle Mobile 375px viewport
    const viewportEl = screen.getByTestId('a2ui-preview-viewport');
    expect(viewportEl.getAttribute('data-viewport')).toBe('desktop-420');
    fireEvent.click(screen.getByTestId('viewport-mobile-375-btn'));
    expect(viewportEl.getAttribute('data-viewport')).toBe('mobile-375');
    expect(viewportEl.style.width).toBe('375px');

    // 6. Surface actions inspector ONLY exposes declared atomic_actions
    const actionBindSelect = screen.getByTestId('surface-action-bind-0') as HTMLSelectElement;
    const optionValues = within(actionBindSelect)
      .getAllByRole('option')
      .map((o) => (o as HTMLOptionElement).value)
      .filter(Boolean);
    expect(optionValues).toEqual(['set_refund_amount', 'attach_refund_evidence']);

    // Switch bound atomic action
    fireEvent.change(actionBindSelect, { target: { value: 'attach_refund_evidence' } });
    expect(actionBindSelect.value).toBe('attach_refund_evidence');

    // 7. Update deep_link_url
    const deepLinkInput = screen.getByTestId('deep-link-url-input') as HTMLInputElement;
    fireEvent.change(deepLinkInput, {
      target: { value: 'https://mall.corp.internal/refunds/${input.order_id}' },
    });
    expect(deepLinkInput.value).toBe('https://mall.corp.internal/refunds/${input.order_id}');

    // 8. Applying another enterprise preset updates the live rendered tree
    fireEvent.click(screen.getByTestId('preset-btn-store_replenish'));
    expect(screen.getByText('Expiring SKUs & Replenishment Quantities')).toBeInTheDocument();
  });
});

describe('CustomWidgetPanel scaffold, precompile SRI/AST/size gates, real iframe sandbox & Simulate Crash ErrorBoundary (Review Focus #5)', () => {
  it('scaffolds IDE workspace, precompiles via buildCustomWidget updating real sha256 SRI, and verifies Simulate Crash ErrorBoundary fallback to DiffViewer', async () => {
    const cleanBundle = '(function(){console.log("safe widget");})();';
    const realSri = await computeSha256Sri(cleanBundle);

    const launchExternalIde = vi.fn(async () => ({
      launched: true,
      engine: 'tauri-fde-cli' as const,
      ide: 'code' as const,
      workspacePath: '/packs/mall/widgets/refund_heatmap',
      filesWritten: ['package.json', 'vite.config.ts', 'src/Widget.tsx'],
      message: 'Launched VS Code',
    }));

    const watchWidgetDir = vi.fn(async () => ({
      watching: true,
      widgetDir: '/packs/mall/widgets/refund_heatmap',
      slotId: 'refund_heatmap',
      eventName: 'fde://widget-changed/refund_heatmap',
      initialFingerprint: 'fp-123',
    }));

    const buildCustomWidget = vi.fn(async (): Promise<WidgetBuildResult> => ({
      ok: true,
      slotId: 'refund_heatmap',
      bundlePath: '/packs/mall/widgets/refund_heatmap/dist/bundle.js',
      logicalUrl: 'widget://refund_heatmap/bundle.js',
      sriHash: realSri,
      rawBytes: 4200,
      gzipBytes: 1850,
      maxGzipBytes: MAX_WIDGET_GZIP_BYTES,
      forbiddenApis: [],
      buildStdout: 'vite build ok',
      buildStderr: '',
      errors: [],
    }));

    let latestSurface: A2UISurface = createSurfaceTestPack().surfaces!.refund_surface;

    const Wrapper: React.FC = () => {
      const [surface, setSurface] = useState<A2UISurface>(() => latestSurface);
      return (
        <CustomWidgetPanel
          packId="mall-refund-ops"
          namespace="mall"
          packDir="/packs/mall"
          surface={surface}
          previewBundleSource={cleanBundle}
          onChangeSurface={(next) => {
            latestSurface = next;
            setSurface(next);
          }}
          bridge={{ launchExternalIde, buildCustomWidget, watchWidgetDir }}
        />
      );
    };

    render(<Wrapper />);

    // 1. Scaffold & Launch External IDE
    await act(async () => {
      fireEvent.click(screen.getByTestId('scaffold-launch-ide-btn'));
    });
    expect(launchExternalIde).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('ide-launch-status')).toHaveTextContent('Launched VS Code');

    // 2. Start Watch & Hot-Reload
    await act(async () => {
      fireEvent.click(screen.getByTestId('watch-widget-dir-btn'));
    });
    expect(watchWidgetDir).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('widget-watch-status')).toHaveTextContent('Watching');

    // 3. Precompile via buildCustomWidget -> writes real sha256-... SRI into surface.custom_widget.sri_hash
    await act(async () => {
      fireEvent.click(screen.getByTestId('precompile-widget-btn'));
    });
    expect(buildCustomWidget).toHaveBeenCalledWith(
      '/packs/mall',
      'refund_heatmap',
      MAX_WIDGET_GZIP_BYTES,
    );
    expect(latestSurface.custom_widget?.sri_hash).toBe(realSri);
    expect(latestSurface.custom_widget?.url).toBe('widget://refund_heatmap/bundle.js');
    expect(screen.getByTestId('widget-build-overall-badge')).toHaveTextContent('PASSED');
    expect(screen.getByTestId('widget-sri-hash')).toHaveTextContent(realSri);

    // 4. Real <iframe sandbox="allow-scripts"> mounts after SHA-256 SRI verification
    await waitFor(() => {
      const iframe = screen.getByTestId('custom-widget-iframe-refund_heatmap');
      expect(iframe.tagName.toLowerCase()).toBe('iframe');
      expect(iframe.getAttribute('sandbox')).toBe('allow-scripts');
    });

    // 5. Simulate Crash toggles WidgetErrorBoundary -> degrades safely to DiffViewer + JsonFallbackView
    const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      fireEvent.click(screen.getByTestId('simulate-widget-crash-btn'));
      await waitFor(() => {
        expect(screen.getByTestId('widget-fallback-refund_heatmap')).toBeInTheDocument();
      });
      expect(screen.getByText('Fallback Diff Summary')).toBeInTheDocument();
    } finally {
      consoleErrorSpy.mockRestore();
    }
  });

  it('blocks updating surface.custom_widget when buildCustomWidget fails AST forbidden-API or gzip > 300KB gate', async () => {
    const onChangeSurface = vi.fn();
    const buildCustomWidget = vi.fn(async (): Promise<WidgetBuildResult> => ({
      ok: false,
      slotId: 'refund_heatmap',
      bundlePath: '/packs/mall/widgets/refund_heatmap/dist/bundle.js',
      logicalUrl: 'widget://refund_heatmap/bundle.js',
      sriHash: 'sha256-bad',
      rawBytes: 900_000,
      gzipBytes: 340 * 1024,
      maxGzipBytes: MAX_WIDGET_GZIP_BYTES,
      forbiddenApis: ['fetch(', 'eval('],
      buildStdout: '',
      buildStderr: '',
      errors: ['Bundle rejected by security scanner'],
    }));

    render(
      <CustomWidgetPanel
        packId="mall-refund-ops"
        namespace="mall"
        packDir="/packs/mall"
        surface={createSurfaceTestPack().surfaces!.refund_surface}
        onChangeSurface={onChangeSurface}
        bridge={{
          launchExternalIde: vi.fn(),
          watchWidgetDir: vi.fn(),
          buildCustomWidget,
        }}
      />,
    );

    await act(async () => {
      fireEvent.click(screen.getByTestId('precompile-widget-btn'));
    });

    expect(onChangeSurface).not.toHaveBeenCalled();
    expect(screen.getByTestId('widget-build-overall-badge')).toHaveTextContent('BLOCKED');
    expect(screen.getByTestId('widget-gate-ast')).toHaveTextContent('fetch(');
    expect(screen.getByTestId('widget-build-blocked-alert')).toHaveTextContent('exceeds 300KB');
  });
});
