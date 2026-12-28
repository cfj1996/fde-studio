import React, { useEffect, useMemo, useState } from 'react';
import ReactDOM from 'react-dom/client';
import './styles/tokens.css';
import type { AtomicAction, WorkspaceState } from './types/a2ui';
import { StateBusClient, type TransportMode } from './bus/stateBusClient';
import { I18nProvider, useI18n } from './i18n';
import { CollaborativeWorkspaceView } from './views/CollaborativeWorkspaceView';
import { Badge } from './catalog';
import { createDemoWorkspaces } from './data/demoFixtures';

export interface McpAppBootstrapConfig {
  /** MCP Apps ui:// resource URI, e.g. ui://fde-hub/a2ui/ws-store-018 */
  resourceUri: string;
  workspaceId: string;
  hubBaseUrl?: string;
  transportMode?: TransportMode;
  authToken?: string;
  initialWorkspace?: WorkspaceState;
}

declare global {
  interface Window {
    __FDE_MCP_APP_BOOTSTRAP__?: Partial<McpAppBootstrapConfig>;
  }
}

export function resolveMcpAppConfig(override?: Partial<McpAppBootstrapConfig>): McpAppBootstrapConfig {
  const injected = typeof window !== 'undefined' ? window.__FDE_MCP_APP_BOOTSTRAP__ : undefined;
  const params =
    typeof window !== 'undefined' ? new URLSearchParams(window.location.search) : new URLSearchParams();

  const workspaceId =
    override?.workspaceId ??
    injected?.workspaceId ??
    params.get('workspaceId') ??
    'ws-store-018';

  const resourceUri =
    override?.resourceUri ??
    injected?.resourceUri ??
    params.get('resourceUri') ??
    `ui://fde-hub/a2ui/${workspaceId}`;

  return {
    resourceUri,
    workspaceId,
    hubBaseUrl: override?.hubBaseUrl ?? injected?.hubBaseUrl ?? params.get('hubBaseUrl') ?? '',
    transportMode:
      override?.transportMode ??
      injected?.transportMode ??
      ((params.get('transport') as TransportMode | null) ?? 'local'),
    authToken: override?.authToken ?? injected?.authToken ?? params.get('token') ?? undefined,
    initialWorkspace: override?.initialWorkspace ?? injected?.initialWorkspace,
  };
}

export interface McpAppRootProps {
  config?: Partial<McpAppBootstrapConfig>;
  stateBus?: StateBusClient;
}

/**
 * Dedicated MCP Apps (SEP-1865 `ui://`) standalone host component.
 * Shares the exact same React 19 A2UI renderer & StateBusClient as Hosted H5 and Studio.
 */
export function McpAppRoot({ config, stateBus }: McpAppRootProps) {
  const { t } = useI18n();
  const resolved = useMemo(() => resolveMcpAppConfig(config), [config]);

  const bus = useMemo(() => {
    if (stateBus) return stateBus;
    const client = new StateBusClient({
      baseUrl: resolved.hubBaseUrl,
      transportMode: resolved.transportMode,
      authToken: resolved.authToken,
    });
    const seed = resolved.initialWorkspace
      ? [resolved.initialWorkspace]
      : createDemoWorkspaces().filter((w) => w.workspaceId === resolved.workspaceId);
    client.seedWorkspaces(seed.length > 0 ? seed : [createDemoWorkspaces()[0]]);
    return client;
  }, [stateBus, resolved]);

  const [workspaces, setWorkspaces] = useState<WorkspaceState[]>(() => bus.getWorkspaces());
  const [hostConnected, setHostConnected] = useState(false);

  useEffect(() => {
    bus.connect(resolved.workspaceId);
    const unsub = bus.onStateChange((next) => setWorkspaces(next));

    // Announce readiness to MCP Apps host via standard JSON-RPC postMessage handshake
    if (typeof window !== 'undefined' && window.parent && window.parent !== window) {
      window.parent.postMessage(
        {
          jsonrpc: '2.0',
          method: 'ui/notifications/initialized',
          params: {
            resourceUri: resolved.resourceUri,
            workspaceId: resolved.workspaceId,
            protocolVersion: '2026-07-28',
          },
        },
        '*',
      );
    }

    const onHostMessage = (event: MessageEvent) => {
      const msg = event.data as
        | { jsonrpc?: string; method?: string; params?: { workspace?: WorkspaceState } }
        | undefined;
      if (!msg || msg.jsonrpc !== '2.0') return;
      if (msg.method === 'ui/initialize') {
        setHostConnected(true);
      } else if (msg.method === 'ui/notifications/tool-result' && msg.params?.workspace) {
        bus.openWorkspace(msg.params.workspace);
      }
    };

    window.addEventListener('message', onHostMessage);
    return () => {
      unsub();
      window.removeEventListener('message', onHostMessage);
      bus.disconnect();
    };
  }, [bus, resolved.resourceUri, resolved.workspaceId]);

  const active = workspaces.find((w) => w.isActive) ?? workspaces[0];
  const undoRedo = active ? bus.getUndoRedoCounts(active.workspaceId) : { undoCount: 0, redoCount: 0 };

  return (
    <div
      style={{ padding: 14, maxWidth: 1120, margin: '0 auto' }}
      className="fde-stack"
      data-testid="mcp-app-root"
      data-resource-uri={resolved.resourceUri}
    >
      <div className="fde-row-between">
        <div className="fde-row">
          <Badge tone="purple">MCP Apps (ui://)</Badge>
          <span className="fde-mono fde-muted">{resolved.resourceUri}</span>
        </div>
        <Badge tone={hostConnected ? 'success' : 'info'}>
          {hostConnected ? t('mcpApp.hostActive') : t('mcpApp.standaloneReady')}
        </Badge>
      </div>

      <CollaborativeWorkspaceView
        workspaces={workspaces}
        connectionStatus={bus.getConnectionStatus()}
        conflict={active ? bus.getConflict(active.workspaceId) : undefined}
        undoCount={undoRedo.undoCount}
        redoCount={undoRedo.redoCount}
        getWidgetSdk={(wsId) => bus.createRestrictedWidgetSDK(wsId)}
        onSelectTab={(wsId) => void bus.setActiveTab(wsId)}
        onDispatchAction={async (wsId: string, action: Omit<AtomicAction, 'baseVersion'>) => {
          await bus.applyAction(wsId, action);
        }}
        onUndo={(wsId) => bus.undo(wsId)}
        onRedo={(wsId) => bus.redo(wsId)}
        onResolveConflict={(wsId, strategy) => bus.resolveConflict(wsId, strategy)}
      />
    </div>
  );
}

export function bootstrapMcpApp(
  container: HTMLElement,
  config?: Partial<McpAppBootstrapConfig>,
): ReactDOM.Root {
  const root = ReactDOM.createRoot(container);
  root.render(
    <React.StrictMode>
      <I18nProvider>
        <McpAppRoot config={config} />
      </I18nProvider>
    </React.StrictMode>,
  );
  return root;
}

if (typeof document !== 'undefined') {
  const mountNode = document.getElementById('mcp-app-root');
  if (mountNode) {
    bootstrapMcpApp(mountNode);
  }
}
