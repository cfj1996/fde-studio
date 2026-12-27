import React, { useEffect, useMemo, useState } from 'react';
import {
  CustomWidgetSlot,
  MAX_WIDGET_BUNDLE_BYTES,
  WIDGET_CSP_POLICY,
  computeSha256Sri,
  type DataModel,
  type RestrictedWidgetSDK,
} from '@fde-studio/ui';
import type {
  A2UISurface,
  WidgetBuildResult,
  WidgetWatchStatus,
} from '../../types/packContract';
import type { ExternalIde } from '../../types/studio';
import {
  fdeCliV2Bridge,
  type FdeCliV2Bridge,
  type IdeLaunchResponse,
} from '../../ipc/fdeCliBridge';

export interface CustomWidgetPanelProps {
  packId: string;
  namespace: string;
  packDir: string;
  surface: A2UISurface;
  sampleBaseSnapshot?: DataModel;
  sampleDraftState?: DataModel;
  onChangeSurface: (nextSurface: A2UISurface) => void;
  bridge?: Pick<FdeCliV2Bridge, 'launchExternalIde' | 'buildCustomWidget' | 'watchWidgetDir'>;
  previewBundleSource?: string;
}

const DEFAULT_PREVIEW_BUNDLE_SOURCE =
  '(function(){var r=document.getElementById("fde-widget-root");if(r){r.textContent="FDE Sandboxed CustomWidget Preview Ready";}})();';

function extractSlotIdFromLogicalUrl(url?: string): string {
  if (!url) return 'custom_widget_slot';
  const match = /^widget:\/\/([a-zA-Z0-9._-]+)\//.exec(url.trim());
  return match ? match[1] : 'custom_widget_slot';
}

export function buildViteWidgetScaffoldFiles(slotId: string, widgetName: string): Record<string, string> {
  return {
    'package.json': JSON.stringify(
      {
        name: `fde-widget-${slotId}`,
        private: true,
        version: '0.1.0',
        type: 'module',
        scripts: {
          dev: 'vite',
          build: 'vite build',
        },
        dependencies: {
          react: '^19.0.0',
          'react-dom': '^19.0.0',
        },
        devDependencies: {
          '@vitejs/plugin-react': '^4.3.4',
          typescript: '^5.8.0',
          vite: '^6.1.0',
        },
      },
      null,
      2,
    ),
    'vite.config.ts': `import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  build: {
    outDir: 'dist',
    lib: {
      entry: 'src/main.tsx',
      formats: ['iife'],
      name: 'FdeCustomWidget',
      fileName: () => 'bundle.js',
    },
  },
});
`,
    'tsconfig.json': JSON.stringify(
      {
        compilerOptions: {
          target: 'ES2022',
          module: 'ESNext',
          moduleResolution: 'bundler',
          jsx: 'react-jsx',
          strict: true,
          noEmit: true,
        },
        include: ['src'],
      },
      null,
      2,
    ),
    'eslint.config.js': `export default [
  {
    rules: {
      'no-restricted-globals': ['error', 'fetch', 'XMLHttpRequest', 'WebSocket'],
      'no-eval': 'error',
      'no-implied-eval': 'error',
      'no-new-func': 'error',
    },
  },
];
`,
    'widget.manifest.json': JSON.stringify(
      {
        slotId,
        widgetName,
        logicalUrl: `widget://${slotId}/bundle.js`,
        csp: WIDGET_CSP_POLICY,
        maxGzipBytes: MAX_WIDGET_BUNDLE_BYTES,
        sdkContract: 'fde-widget-postmessage-v1',
      },
      null,
      2,
    ),
    'src/main.tsx': `import React from 'react';
import { createRoot } from 'react-dom/client';
import { ${widgetName} } from './Widget';

const rootEl = document.getElementById('fde-widget-root');
if (rootEl) {
  createRoot(rootEl).render(<${widgetName} />);
}
`,
    'src/Widget.tsx': `import React, { useEffect, useState } from 'react';

interface StateBusSnapshot {
  draftState?: Record<string, unknown>;
  readOnly?: boolean;
}

/**
 * CustomWidgetSlot: ${slotId}
 * Security: CSP enforces connect-src 'none'. Never call fetch / XMLHttpRequest / WebSocket / eval.
 */
export const ${widgetName}: React.FC = () => {
  const [snapshot, setSnapshot] = useState<StateBusSnapshot>({});

  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      if (event.data?.type === 'fde:widget:init' || event.data?.type === 'fde:widget:state') {
        setSnapshot(event.data.payload ?? {});
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, []);

  return (
    <div data-widget-slot="${slotId}">
      <h4>${widgetName}</h4>
      <pre>{JSON.stringify(snapshot.draftState ?? {}, null, 2)}</pre>
    </div>
  );
};
`,
  };
}

export const CustomWidgetPanel: React.FC<CustomWidgetPanelProps> = ({
  packId,
  namespace,
  packDir,
  surface,
  sampleBaseSnapshot = { refund_amount: 120, order_id: 'ORD-1001' },
  sampleDraftState = { refund_amount: 450, order_id: 'ORD-1001' },
  onChangeSurface,
  bridge = fdeCliV2Bridge,
  previewBundleSource,
}) => {
  const initialSlotId = extractSlotIdFromLogicalUrl(surface.custom_widget?.url);
  const [slotId, setSlotId] = useState(initialSlotId);
  const [widgetName, setWidgetName] = useState('CustomExtensionWidget');
  const [ide, setIde] = useState<ExternalIde>('code');

  const [ideResult, setIdeResult] = useState<IdeLaunchResponse | null>(null);
  const [ideError, setIdeError] = useState<string | null>(null);

  const [watchStatus, setWatchStatus] = useState<WidgetWatchStatus | null>(null);
  const [watchError, setWatchError] = useState<string | null>(null);

  const [buildResult, setBuildResult] = useState<WidgetBuildResult | null>(null);
  const [buildError, setBuildError] = useState<string | null>(null);
  const [building, setBuilding] = useState(false);

  const [simulateCrash, setSimulateCrash] = useState(false);
  const [computedPreviewSri, setComputedPreviewSri] = useState<string>('');

  const activeSource = previewBundleSource ?? DEFAULT_PREVIEW_BUNDLE_SOURCE;
  const logicalUrl = `widget://${slotId}/bundle.js`;
  const widgetDir = `${packDir.replace(/\/$/, '')}/widgets/${slotId}`;

  useEffect(() => {
    let cancelled = false;
    void computeSha256Sri(activeSource).then((hash) => {
      if (!cancelled) setComputedPreviewSri(hash);
    });
    return () => {
      cancelled = true;
    };
  }, [activeSource]);

  const previewSdk = useMemo<RestrictedWidgetSDK>(
    () => ({
      workspaceId: `studio-widget-preview-${slotId}`,
      namespace,
      readOnly: false,
      getSnapshot: () => ({
        version: 1,
        baseSnapshot: sampleBaseSnapshot,
        draftState: sampleDraftState,
      }),
      dispatchAtomicAction: async () => undefined,
      subscribe: () => () => undefined,
    }),
    [slotId, namespace, sampleBaseSnapshot, sampleDraftState],
  );

  const handleScaffoldAndLaunchIde = async () => {
    setIdeError(null);
    const scaffoldFiles = buildViteWidgetScaffoldFiles(slotId, widgetName);
    try {
      const res = await bridge.launchExternalIde({
        ide,
        workspacePath: widgetDir,
        scaffoldFiles,
      });
      setIdeResult(res);
    } catch (err) {
      setIdeError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleStartWatch = async () => {
    setWatchError(null);
    try {
      const status = await bridge.watchWidgetDir(widgetDir, slotId, 1000);
      setWatchStatus(status);
    } catch (err) {
      setWatchError(err instanceof Error ? err.message : String(err));
    }
  };

  const handlePrecompileWidget = async () => {
    setBuilding(true);
    setBuildError(null);
    try {
      const res = await bridge.buildCustomWidget(packDir, slotId, MAX_WIDGET_BUNDLE_BYTES);
      setBuildResult(res);

      const gzipExceeded = res.gzipBytes > (res.maxGzipBytes || MAX_WIDGET_BUNDLE_BYTES);
      const hasForbiddenApis = res.forbiddenApis.length > 0;
      const validSri = res.sriHash.startsWith('sha256-');

      if (res.ok && !gzipExceeded && !hasForbiddenApis && validSri) {
        onChangeSurface({
          ...surface,
          custom_widget: {
            url: res.logicalUrl || logicalUrl,
            sri_hash: res.sriHash,
            max_gzip_bytes: res.maxGzipBytes || MAX_WIDGET_BUNDLE_BYTES,
          },
        });
      }
    } catch (err) {
      setBuildError(err instanceof Error ? err.message : String(err));
    } finally {
      setBuilding(false);
    }
  };

  const buildBlockedReasons = useMemo(() => {
    if (!buildResult) return [];
    const reasons: string[] = [];
    if (buildResult.forbiddenApis.length > 0) {
      reasons.push(`Forbidden APIs detected: ${buildResult.forbiddenApis.join(', ')}`);
    }
    const maxBytes = buildResult.maxGzipBytes || MAX_WIDGET_BUNDLE_BYTES;
    if (buildResult.gzipBytes > maxBytes) {
      reasons.push(
        `Gzip size ${(buildResult.gzipBytes / 1024).toFixed(1)}KB exceeds ${(maxBytes / 1024).toFixed(0)}KB hard budget`,
      );
    }
    if (!buildResult.ok && buildResult.errors.length > 0) {
      reasons.push(...buildResult.errors);
    }
    return reasons;
  }, [buildResult]);

  // For the real iframe CustomWidgetSlot preview:
  // If previewBundleSource was explicitly provided and surface has a sri_hash, verify against surface.custom_widget.sri_hash;
  // otherwise use computedPreviewSri for the clean local preview bundle.
  const effectivePreviewIntegrity =
    previewBundleSource !== undefined && surface.custom_widget?.sri_hash
      ? surface.custom_widget.sri_hash
      : computedPreviewSri || surface.custom_widget?.sri_hash || '';

  return (
    <div className="card" data-testid="custom-widget-panel">
      <div className="card-header-row">
        <div>
          <h3>CustomWidgetSlot — External IDE, CSP Iframe Sandbox &amp; Precompile</h3>
          <div className="muted small">
            Logical path <code>{logicalUrl}</code> · CSP{' '}
            <code>{WIDGET_CSP_POLICY}</code> · Budget gzip ≤ 300KB.
          </div>
        </div>
        <div className="button-strip">
          <span className="pill pill-info mono" data-testid="widget-logical-url">
            {surface.custom_widget?.url || logicalUrl}
          </span>
          <span className="pill pill-ok mono" data-testid="widget-sri-hash">
            {surface.custom_widget?.sri_hash || 'SRI pending precompile'}
          </span>
        </div>
      </div>

      {/* Step 1: Scaffold & External IDE Launch */}
      <div className="sub-card">
        <div className="form-grid-3">
          <label>
            <span>Slot ID (widget://&lt;slot_id&gt;/bundle.js)</span>
            <input
              type="text"
              className="mono"
              aria-label="Custom Widget Slot ID"
              value={slotId}
              onChange={(e) => setSlotId(e.target.value.trim() || 'custom_widget_slot')}
            />
          </label>
          <label>
            <span>React Widget Component Name</span>
            <input
              type="text"
              className="mono"
              aria-label="Custom Widget Component Name"
              value={widgetName}
              onChange={(e) => setWidgetName(e.target.value.trim() || 'CustomExtensionWidget')}
            />
          </label>
          <label>
            <span>External IDE (guard.rs allowlist)</span>
            <select
              aria-label="External IDE Selector"
              value={ide}
              onChange={(e) => setIde(e.target.value as ExternalIde)}
            >
              <option value="code">VS Code (code)</option>
              <option value="cursor">Cursor (cursor)</option>
            </select>
          </label>
        </div>

        <div className="button-strip top-gap">
          <button
            type="button"
            className="btn-sm"
            onClick={() => void handleScaffoldAndLaunchIde()}
            data-testid="scaffold-launch-ide-btn"
          >
            1-Click Vite+React19 Scaffold &amp; Open {ide}
          </button>
          <button
            type="button"
            className="btn-sm btn-secondary"
            onClick={() => void handleStartWatch()}
            data-testid="watch-widget-dir-btn"
          >
            Watch &amp; Hot-Reload Preview
          </button>
          <button
            type="button"
            className="btn-sm"
            disabled={building}
            onClick={() => void handlePrecompileWidget()}
            data-testid="precompile-widget-btn"
          >
            {building ? 'Precompiling Vite Bundle...' : 'Precompile & Compute SHA-256 SRI'}
          </button>
          <button
            type="button"
            className={`btn-sm ${simulateCrash ? 'btn-danger' : 'btn-secondary'}`}
            onClick={() => setSimulateCrash((v) => !v)}
            data-testid="simulate-widget-crash-btn"
          >
            {simulateCrash ? 'Restore Widget (Exit Crash)' : 'Simulate Crash (Test ErrorBoundary)'}
          </button>
        </div>

        {ideResult && (
          <div className="notice-ok top-gap small" data-testid="ide-launch-status">
            {ideResult.message} ({ideResult.filesWritten.length} files at{' '}
            <code>{ideResult.workspacePath}</code>)
          </div>
        )}
        {ideError && (
          <div className="notice-danger top-gap small" role="alert">
            IDE launch error: {ideError}
          </div>
        )}

        {watchStatus && (
          <div className="notice-ok top-gap small" data-testid="widget-watch-status">
            Watching <code>{watchStatus.widgetDir}</code> (event: {watchStatus.eventName})
          </div>
        )}
        {watchError && (
          <div className="notice-warn top-gap small" role="alert">
            Watch status: {watchError}
          </div>
        )}

        {buildError && (
          <div className="notice-danger top-gap small" role="alert">
            Precompile failed: {buildError}
          </div>
        )}

        {/* Security Gates: Gzip <= 300KB + AST Scan + Real SHA-256 SRI */}
        {buildResult && (
          <div className="bound-box top-gap" data-testid="widget-build-gates">
            <div className="inline-header">
              <strong className="small">Precompile Security Gates</strong>
              <span
                className={`pill ${buildBlockedReasons.length === 0 && buildResult.ok ? 'pill-ok' : 'pill-danger'}`}
                data-testid="widget-build-overall-badge"
              >
                {buildBlockedReasons.length === 0 && buildResult.ok
                  ? 'PASSED · SRI Updated'
                  : 'BLOCKED · Security Gate Failed'}
              </span>
            </div>

            <div className="button-strip small">
              <span
                className={`pill ${
                  buildResult.gzipBytes <= (buildResult.maxGzipBytes || MAX_WIDGET_BUNDLE_BYTES)
                    ? 'pill-ok'
                    : 'pill-danger'
                }`}
                data-testid="widget-gate-size"
              >
                Gzip: {(buildResult.gzipBytes / 1024).toFixed(1)}KB /{' '}
                {((buildResult.maxGzipBytes || MAX_WIDGET_BUNDLE_BYTES) / 1024).toFixed(0)}KB
              </span>
              <span
                className={`pill ${buildResult.forbiddenApis.length === 0 ? 'pill-ok' : 'pill-danger'}`}
                data-testid="widget-gate-ast"
              >
                AST Scan:{' '}
                {buildResult.forbiddenApis.length === 0
                  ? '0 forbidden APIs'
                  : `BLOCKED (${buildResult.forbiddenApis.join(', ')})`}
              </span>
              <span className="pill pill-info mono" data-testid="widget-gate-sri">
                SRI: {buildResult.sriHash || 'none'}
              </span>
            </div>

            {buildBlockedReasons.length > 0 && (
              <div className="notice-danger top-gap small" role="alert" data-testid="widget-build-blocked-alert">
                <strong>CustomWidgetSlot Blocked:</strong>
                <ul className="issue-list">
                  {buildBlockedReasons.map((reason, i) => (
                    <li key={i}>{reason}</li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        )}
      </div>

      {/* Step 2: Real Embedded <iframe sandbox="allow-scripts"> CustomWidgetSlot Preview */}
      <div
        className="top-gap"
        style={{
          background: '#f6f8fb',
          color: '#101828',
          borderRadius: 10,
          padding: 14,
          border: '1px solid #cbd5e1',
        }}
        data-testid="custom-widget-sandbox-preview"
      >
        {effectivePreviewIntegrity ? (
          <CustomWidgetSlot
            widgetId={slotId}
            packId={packId}
            expectedIntegrity={effectivePreviewIntegrity}
            bundleSource={activeSource}
            bundleUrl={logicalUrl}
            resolveWidgetUrl={(u) => u.replace(/^widget:\/\//, '/assets/widgets/')}
            maxBundleBytes={MAX_WIDGET_BUNDLE_BYTES}
            sdk={previewSdk}
            baseSnapshot={sampleBaseSnapshot}
            draftState={sampleDraftState}
            initTimeoutMs={0}
            iframeHeight={220}
            simulateCrash={simulateCrash}
          />
        ) : (
          <div className="muted small">Initializing SHA-256 SRI sandbox preview...</div>
        )}
      </div>
    </div>
  );
};
