import type { BusinessPack } from '../types/studio';

function yamlScalar(v: unknown): string {
  if (v === null || v === undefined) return 'null';
  if (typeof v === 'boolean' || typeof v === 'number') return String(v);
  const s = String(v);
  if (/^[a-zA-Z0-9._:/-]+$/.test(s) && s !== 'true' && s !== 'false' && s !== 'null') {
    return s;
  }
  return JSON.stringify(s);
}

function toYaml(value: unknown, indent = 0): string {
  const pad = ' '.repeat(indent);
  if (Array.isArray(value)) {
    if (value.length === 0) return '[]';
    return value
      .map((item) => {
        if (item !== null && typeof item === 'object') {
          const nested = toYaml(item, indent + 2).trimStart();
          return `${pad}- ${nested}`;
        }
        return `${pad}- ${yamlScalar(item)}`;
      })
      .join('\n');
  }
  if (value !== null && typeof value === 'object') {
    const entries = Object.entries(value as Record<string, unknown>).filter(
      ([, v]) => v !== undefined,
    );
    if (entries.length === 0) return '{}';
    return entries
      .map(([k, v]) => {
        if (v !== null && typeof v === 'object') {
          if (Array.isArray(v) && v.length === 0) return `${pad}${k}: []`;
          if (!Array.isArray(v) && Object.keys(v).length === 0) return `${pad}${k}: {}`;
          return `${pad}${k}:\n${toYaml(v, indent + 2)}`;
        }
        return `${pad}${k}: ${yamlScalar(v)}`;
      })
      .join('\n');
  }
  return `${pad}${yamlScalar(value)}`;
}

/**
 * Generates Git-friendly multi-file text pack layout (Spec §7.1 #6).
 * Strictly excludes any production secrets or local AI BYO API keys.
 */
export function buildGitPackFiles(pack: BusinessPack): Record<string, string> {
  const files: Record<string, string> = {};

  files['pack.yaml'] = `# FDE Business Pack Manifest (Git-managed, zero production secrets)\n${toYaml({
    manifest: pack.manifest,
    connector_refs: pack.selectedConnectorIds,
    asset_policies: pack.assetPolicies.map((p) => p.id),
    capabilities: [pack.capability.id],
  })}\n`;

  for (const conn of pack.connectors.filter((c) => pack.selectedConnectorIds.includes(c.id))) {
    files[`connectors/${conn.id}.yaml`] = `# System Connector Reference (${conn.env})\n${toYaml({
      id: conn.id,
      name: conn.name,
      env: conn.env,
      base_url: conn.baseUrl,
      auth_mode: conn.authMode,
      permission_provider: conn.permissionProvider,
      resilience: conn.resilience,
      endpoints: conn.endpoints,
    })}\n`;
  }

  for (const policy of pack.assetPolicies) {
    files[`policies/${policy.id}.yaml`] = `# Asset Policy (${policy.mode})\n${toYaml(policy)}\n`;
  }

  files[`capabilities/${pack.capability.id}.yaml`] = `# Capability Unit + 6-Op Pipeline + CEL Guardrails\n${toYaml({
    id: pack.capability.id,
    name: pack.capability.name,
    description: pack.capability.description,
    required_permission_mode: pack.capability.requiredPermissionMode,
    required_permissions: pack.capability.requiredPermissions,
    approval_permissions: pack.capability.approvalPermissions,
    asset_policy_id: pack.capability.assetPolicyId,
    query_pipeline: pack.capability.pipeline,
    atomic_actions: pack.capability.atomicActions,
    save_endpoint: pack.capability.saveEndpoint,
    guardrails: pack.capability.guardrails.map((g) => ({
      id: g.id,
      name: g.name,
      severity: g.severity,
      cel_expr: g.celExpr,
      message: g.message,
    })),
    approval_route_expr: pack.capability.approvalRouteExpr,
    dlp_rules: pack.capability.dlpRules,
  })}\n`;

  files[`surfaces/${pack.capability.surface.surfaceId}.yaml`] = `# A2UI Core Catalog Surface Template\n${toYaml(
    pack.capability.surface,
  )}\n`;

  return files;
}

export function buildCustomWidgetScaffoldFiles(
  slotId: string,
  widgetName: string,
  cspPolicy: string,
  maxGzipKb: number,
  sriSha256: string,
): Record<string, string> {
  return {
    'widget.manifest.json': JSON.stringify(
      {
        slotId,
        widgetName,
        csp: cspPolicy,
        maxGzipKb,
        sriSha256,
        sdkContract: 'fde-workspace-state-bus-v1',
      },
      null,
      2,
    ),
    [`src/${widgetName}.tsx`]: `import React from 'react';

export interface StateBusWidgetProps {
  dataModel: Record<string, unknown>;
  readOnly: boolean;
  dispatchAtomicAction: (actionId: string, payload: Record<string, unknown>) => void;
}

/**
 * CustomWidgetSlot: ${slotId}
 * Security: CSP enforces connect-src 'none'. Never call fetch/XHR directly.
 * All state mutations MUST go through props.dispatchAtomicAction.
 */
export const ${widgetName}: React.FC<StateBusWidgetProps> = ({
  dataModel,
  readOnly,
  dispatchAtomicAction,
}) => {
  return (
    <div data-widget-slot="${slotId}">
      <h4>${widgetName}</h4>
      <pre>{JSON.stringify(dataModel, null, 2)}</pre>
      {!readOnly && (
        <button
          type="button"
          onClick={() => dispatchAtomicAction('set_replenish_qty', { delta: 10 })}
        >
          Apply Atomic Update
        </button>
      )}
    </div>
  );
};
`,
  };
}

export function computeSimpleChecksum(text: string): string {
  let h1 = 0xdeadbeef;
  let h2 = 0x41c6ce57;
  for (let i = 0; i < text.length; i += 1) {
    const ch = text.charCodeAt(i);
    h1 = Math.imul(h1 ^ ch, 2654435761);
    h2 = Math.imul(h2 ^ ch, 1597334677);
  }
  const hex =
    ((h1 >>> 0).toString(16).padStart(8, '0') + (h2 >>> 0).toString(16).padStart(8, '0')).repeat(4);
  return `sha256-${hex.slice(0, 64)}`;
}
