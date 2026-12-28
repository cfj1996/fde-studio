import React, { useMemo } from 'react';
import type {
  BusinessPack,
  PackValidationError,
  StepSpec,
} from '../../types/packContract';
import type { SelectedNodeRef } from '../shell/RightDynamicDrawer';
import { useI18n } from '../../i18n';

export type TopologyEdgeKind = 'read_dataflow' | 'rule_citation' | 'handoff';

export interface TopologyEdge {
  id: string;
  kind: TopologyEdgeKind;
  fromLane: 1 | 2 | 3;
  toLane: 2 | 3 | 4;
  fromNodeId: string;
  toNodeId: string;
  label: string;
  selectRef: SelectedNodeRef;
}

export interface TopologyGraphModel {
  connectors: Array<{ id: string; env: string; endpointCount: number }>;
  crossPackReads: Array<{ id: string; packId: string; semverRange: string; exportIds: string[] }>;
  knowledgeDocs: Array<{ id: string; title: string; rev: number; missingPerms: boolean }>;
  capabilities: Array<{
    id: string;
    name: string;
    entities: string[];
    stepCount: number;
    hasErrors: boolean;
  }>;
  triggers: Array<{ id: string; type: string; capabilityId?: string; schedule?: string }>;
  exports: Array<{ id: string; name: string }>;
  surfaces: Array<{ id: string; title: string; capabilityIds: string[]; hasNextNodesBanner: boolean }>;
  guardrails: Array<{
    id: string;
    capabilityId: string;
    expr: string;
    sourceDocRef?: string;
    approvalRouteExpr?: string;
  }>;
  saveEndpoints: Array<{
    id: string;
    capabilityId: string;
    connectorId: string;
    endpointId: string;
    env: string;
    idempotent: boolean;
  }>;
  handoffEdges: Array<{
    id: string;
    capabilityId: string;
    target: string;
    title: string;
    whenExpr?: string;
    mappedKeys: string[];
  }>;
  edges: TopologyEdge[];
}

function collectStepRefs(
  steps: StepSpec[] | undefined,
  connectors: Set<string>,
  crossPackCalls: Map<string, Set<string>>,
): void {
  if (!steps) return;
  for (const step of steps) {
    if (step.connector_id) {
      connectors.add(step.connector_id);
    } else if (step.call && !step.call.includes('::') && step.call.includes('.')) {
      connectors.add(step.call.split('.')[0]);
    }
    if (step.pack_ref && step.export_id) {
      if (!crossPackCalls.has(step.pack_ref)) crossPackCalls.set(step.pack_ref, new Set());
      crossPackCalls.get(step.pack_ref)!.add(step.export_id);
    } else if (step.call && step.call.includes('::')) {
      const [pr, exp] = step.call.split('::');
      if (!crossPackCalls.has(pr)) crossPackCalls.set(pr, new Set());
      crossPackCalls.get(pr)!.add(exp);
    }
    if (step.steps) collectStepRefs(step.steps, connectors, crossPackCalls);
    if (step.cases) {
      for (const c of step.cases) collectStepRefs(c.steps, connectors, crossPackCalls);
    }
    if (step.default) collectStepRefs(step.default, connectors, crossPackCalls);
  }
}

function surfaceHasNextNodesBanner(node: { type?: string; children?: Array<{ type?: string; children?: unknown[] }> } | undefined): boolean {
  if (!node) return false;
  if (node.type === 'NextNodesBanner') return true;
  if (Array.isArray(node.children)) {
    return node.children.some((c) =>
      surfaceHasNextNodesBanner(c as { type?: string; children?: Array<{ type?: string; children?: unknown[] }> }),
    );
  }
  return false;
}

export function buildTopologyGraphModel(
  pack: BusinessPack,
  diagnostics: PackValidationError[] = [],
): TopologyGraphModel {
  const connectors = Array.from(
    new Set([...Object.keys(pack.connectors ?? {}), ...(pack.connector_refs ?? [])]),
  ).map((id) => {
    const conn = pack.connectors?.[id];
    return {
      id,
      env: conn?.env ?? 'dev',
      endpointCount: Object.keys(conn?.endpoints ?? {}).length,
    };
  });

  const aliasToPackId = new Map<string, string>();
  for (const ref of pack.pack_refs ?? []) {
    aliasToPackId.set(ref.pack_id, ref.pack_id);
    if (ref.alias) aliasToPackId.set(ref.alias, ref.pack_id);
  }

  const crossPackExportsMap = new Map<string, Set<string>>();
  for (const ref of pack.pack_refs ?? []) {
    crossPackExportsMap.set(ref.pack_id, new Set());
  }

  const edges: TopologyEdge[] = [];
  const capIds = Object.keys(pack.capabilities ?? {});

  const capabilities = capIds.map((capId) => {
    const cap = pack.capabilities[capId];
    const usedConnectors = new Set<string>();
    const usedCrossPack = new Map<string, Set<string>>();
    collectStepRefs(cap.query_pipeline?.steps, usedConnectors, usedCrossPack);

    for (const connId of usedConnectors) {
      edges.push({
        id: `read:${connId}->${capId}`,
        kind: 'read_dataflow',
        fromLane: 1,
        toLane: 2,
        fromNodeId: `connector:${connId}`,
        toNodeId: `capability:${capId}`,
        label: `${connId} → ${capId}`,
        selectRef: { kind: 'connector', id: connId },
      });
    }

    for (const [refKey, expSet] of usedCrossPack.entries()) {
      const packId = aliasToPackId.get(refKey) ?? refKey;
      if (!crossPackExportsMap.has(packId)) crossPackExportsMap.set(packId, new Set());
      for (const expId of expSet) {
        crossPackExportsMap.get(packId)!.add(expId);
        edges.push({
          id: `crossread:${packId}::${expId}->${capId}`,
          kind: 'read_dataflow',
          fromLane: 1,
          toLane: 2,
          fromNodeId: `pack_ref:${packId}`,
          toNodeId: `capability:${capId}`,
          label: `${packId}::${expId} → ${capId}`,
          selectRef: { kind: 'pack_ref', id: packId, exportId: expId },
        });
      }
    }

    const hasErrors = diagnostics.some(
      (e) => e.path === `capabilities.${capId}` || e.path.startsWith(`capabilities.${capId}.`),
    );

    return {
      id: capId,
      name: cap.name || capId,
      entities: cap.entities ?? [],
      stepCount: cap.query_pipeline?.steps.length ?? 0,
      hasErrors,
    };
  });

  const crossPackReads = (pack.pack_refs ?? []).map((ref) => ({
    id: ref.pack_id,
    packId: ref.pack_id,
    semverRange: ref.semver_range || ref.version || '*',
    exportIds: Array.from(crossPackExportsMap.get(ref.pack_id) ?? []),
  }));

  const knowledgeDocs = Object.entries(pack.knowledge_docs ?? {}).map(([id, doc]) => ({
    id: doc.doc_id || id,
    title: doc.title || doc.doc_id || id,
    rev: doc.base_revision ?? 0,
    missingPerms: (doc.required_permissions?.keys?.length ?? 0) === 0,
  }));

  // Rule citations from knowledge docs -> capabilities
  for (const doc of Object.values(pack.knowledge_docs ?? {})) {
    for (const linkedCap of doc.linked_capabilities ?? []) {
      if (pack.capabilities[linkedCap]) {
        edges.push({
          id: `doclink:${doc.doc_id}->${linkedCap}`,
          kind: 'rule_citation',
          fromLane: 1,
          toLane: 2,
          fromNodeId: `knowledge_doc:${doc.doc_id}`,
          toNodeId: `capability:${linkedCap}`,
          label: `${doc.doc_id} ⇢ ${linkedCap}`,
          selectRef: { kind: 'knowledge_doc', id: doc.doc_id },
        });
      }
    }
  }

  const triggers = (pack.triggers ?? []).map((t) => ({
    id: t.id,
    type: t.type,
    capabilityId: t.capability_id,
    schedule: t.schedule,
  }));

  const exports = Object.entries(pack.exports ?? {}).map(([id, exp]) => ({
    id: exp.id || id,
    name: exp.name || id,
  }));

  const surfaceCapsMap = new Map<string, string[]>();
  const guardrails: TopologyGraphModel['guardrails'] = [];
  const saveEndpoints: TopologyGraphModel['saveEndpoints'] = [];
  const handoffEdges: TopologyGraphModel['handoffEdges'] = [];

  for (const capId of capIds) {
    const cap = pack.capabilities[capId];
    if (cap.surface_id) {
      if (!surfaceCapsMap.has(cap.surface_id)) surfaceCapsMap.set(cap.surface_id, []);
      surfaceCapsMap.get(cap.surface_id)!.push(capId);
      edges.push({
        id: `surf:${capId}->${cap.surface_id}`,
        kind: 'read_dataflow',
        fromLane: 2,
        toLane: 3,
        fromNodeId: `capability:${capId}`,
        toNodeId: `surface:${cap.surface_id}`,
        label: `${capId} → ${cap.surface_id}`,
        selectRef: { kind: 'surface', id: cap.surface_id, capabilityId: capId },
      });
    }

    for (const rule of cap.guardrails ?? []) {
      guardrails.push({
        id: rule.id,
        capabilityId: capId,
        expr: rule.expr,
        sourceDocRef: rule.source_doc_ref,
        approvalRouteExpr: cap.approval_route_expr,
      });
      edges.push({
        id: `guard:${capId}->${rule.id}`,
        kind: 'rule_citation',
        fromLane: 2,
        toLane: 3,
        fromNodeId: `capability:${capId}`,
        toNodeId: `guardrail:${capId}:${rule.id}`,
        label: rule.source_doc_ref ? `${rule.id} (${rule.source_doc_ref})` : rule.id,
        selectRef: { kind: 'guardrail', id: rule.id, capabilityId: capId },
      });
    }

    if (cap.save_endpoint) {
      const connId =
        cap.save_endpoint.connector_id ??
        (cap.save_endpoint.call?.includes('.') ? cap.save_endpoint.call.split('.')[0] : '');
      const epId =
        cap.save_endpoint.endpoint_id ??
        (cap.save_endpoint.call?.includes('.') ? cap.save_endpoint.call.split('.')[1] : '');
      const saveId = `${connId}.${epId}`;
      const connEnv = pack.connectors?.[connId]?.env ?? 'dev';
      saveEndpoints.push({
        id: saveId,
        capabilityId: capId,
        connectorId: connId,
        endpointId: epId,
        env: connEnv,
        idempotent: Boolean(cap.idempotent),
      });
      edges.push({
        id: `write:${capId}->${saveId}`,
        kind: 'read_dataflow',
        fromLane: 3,
        toLane: 4,
        fromNodeId: cap.surface_id ? `surface:${cap.surface_id}` : `capability:${capId}`,
        toNodeId: `save_endpoint:${capId}:${saveId}`,
        label: `Single-Write → ${saveId}`,
        selectRef: { kind: 'save_endpoint', id: saveId, capabilityId: capId },
      });
    }

    (cap.handoff_edges ?? []).forEach((edge, idx) => {
      const edgeId = edge.id ?? `edge_${idx}`;
      handoffEdges.push({
        id: edgeId,
        capabilityId: capId,
        target: edge.target,
        title: edge.title || edge.target,
        whenExpr: edge.when_expr,
        mappedKeys: Object.keys(edge.param_mapping ?? {}),
      });
      edges.push({
        id: `handoff:${capId}->${edge.target}:${edgeId}`,
        kind: 'handoff',
        fromLane: 3,
        toLane: 4,
        fromNodeId: `capability:${capId}`,
        toNodeId: `handoff_edge:${capId}:${edgeId}`,
        label: `${capId} ⟹ ${edge.target}`,
        selectRef: { kind: 'handoff_edge', id: edgeId, capabilityId: capId },
      });
    });
  }

  const surfaces = Object.entries(pack.surfaces ?? {}).map(([id, surf]) => ({
    id: surf.id || id,
    title: surf.title || id,
    capabilityIds: surfaceCapsMap.get(id) ?? [],
    hasNextNodesBanner: surfaceHasNextNodesBanner(surf.root),
  }));

  return {
    connectors,
    crossPackReads,
    knowledgeDocs,
    capabilities,
    triggers,
    exports,
    surfaces,
    guardrails,
    saveEndpoints,
    handoffEdges,
    edges,
  };
}

export interface PackTopologyGraphProps {
  pack: BusinessPack;
  diagnostics?: PackValidationError[];
  selectedNodeRef: SelectedNodeRef | null;
  onSelectNode: (ref: SelectedNodeRef) => void;
  onDrillDownCapability: (capId: string) => void;
}

function isNodeSelected(selected: SelectedNodeRef | null, target: SelectedNodeRef): boolean {
  if (!selected || selected.kind !== target.kind || selected.id !== target.id) return false;
  if ('capabilityId' in selected && 'capabilityId' in target) {
    return selected.capabilityId === target.capabilityId;
  }
  return true;
}

export const PackTopologyGraph: React.FC<PackTopologyGraphProps> = ({
  pack,
  diagnostics = [],
  selectedNodeRef,
  onSelectNode,
  onDrillDownCapability,
}) => {
  const { t } = useI18n();
  const model = useMemo(() => buildTopologyGraphModel(pack, diagnostics), [pack, diagnostics]);

  const cardStyle = (selected: boolean, accentColor?: string): React.CSSProperties => ({
    width: '100%',
    textAlign: 'left',
    background: selected ? '#1d2d4a' : '#0f172a',
    color: 'var(--text)',
    border: selected
      ? '2px solid var(--primary)'
      : `1px solid ${accentColor ?? 'var(--border)'}`,
    borderRadius: 8,
    padding: '10px 11px',
    cursor: 'pointer',
    display: 'flex',
    flexDirection: 'column',
    gap: 5,
    boxShadow: selected ? '0 0 0 2px rgba(59,130,246,0.28)' : 'none',
  });

  const laneStyle: React.CSSProperties = {
    background: 'var(--surface-alt)',
    border: '1px solid var(--border)',
    borderRadius: 10,
    padding: 12,
    display: 'flex',
    flexDirection: 'column',
    gap: 10,
    minHeight: 360,
  };

  const laneHeaderStyle: React.CSSProperties = {
    fontSize: 12,
    fontWeight: 700,
    color: '#cbd5e1',
    borderBottom: '1px solid var(--border)',
    paddingBottom: 8,
    marginBottom: 2,
    display: 'flex',
    justifyContent: 'space-between',
    alignItems: 'center',
    gap: 6,
  };

  const edgeColor = (kind: TopologyEdgeKind) => {
    if (kind === 'rule_citation') return '#a78bfa';
    if (kind === 'handoff') return '#f59e0b';
    return '#38bdf8';
  };

  return (
    <div
      className="pack-topology-graph"
      data-testid="pack-topology-graph"
      style={{ display: 'flex', flexDirection: 'column', gap: 14 }}
    >
      {/* Top Bar: Title + Visual Edge Legend */}
      <div
        className="card"
        style={{
          padding: '10px 14px',
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          gap: 12,
          flexWrap: 'wrap',
        }}
      >
        <div>
          <div style={{ fontWeight: 700, fontSize: 14 }}>
            {t('graph.title')}
          </div>
          <div className="muted small">
            {t('graph.subtitle')}
          </div>
        </div>

        {/* Visual Edge Legend */}
        <div
          data-testid="topology-edge-legend"
          style={{ display: 'flex', alignItems: 'center', gap: 14, flexWrap: 'wrap', fontSize: 12 }}
        >
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
            <svg width="28" height="10" aria-hidden="true">
              <line x1="0" y1="5" x2="28" y2="5" stroke="#38bdf8" strokeWidth="2.5" />
            </svg>
            <span>{t('graph.legend.readDataflow')}</span>
          </span>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
            <svg width="28" height="10" aria-hidden="true">
              <line
                x1="0"
                y1="5"
                x2="28"
                y2="5"
                stroke="#a78bfa"
                strokeWidth="2.5"
                strokeDasharray="5 3"
              />
            </svg>
            <span>{t('graph.legend.ruleCitation')}</span>
          </span>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
            <svg width="28" height="10" aria-hidden="true">
              <line x1="0" y1="5" x2="28" y2="5" stroke="#f59e0b" strokeWidth="2.5" />
            </svg>
            <span>{t('graph.legend.handoffEdge')}</span>
          </span>
        </div>
      </div>

      {/* 4-Lane Layered Directed Graph Grid */}
      <div
        data-testid="topology-four-lanes"
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(4, minmax(210px, 1fr))',
          gap: 12,
          alignItems: 'stretch',
        }}
      >
        {/* Lane ①: Context / Connectors / Cross-Pack Read / Rule KB */}
        <div style={laneStyle} data-testid="topology-lane-1">
          <div style={laneHeaderStyle}>
            <span>{t('graph.lane1')}</span>
          </div>

          {model.connectors.map((conn) => {
            const ref: SelectedNodeRef = { kind: 'connector', id: conn.id };
            return (
              <button
                key={`conn-${conn.id}`}
                type="button"
                data-testid={`graph-node-connector-${conn.id}`}
                style={cardStyle(isNodeSelected(selectedNodeRef, ref), '#1d4ed8')}
                onClick={() => onSelectNode(ref)}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="pill pill-info" style={{ fontSize: 10 }}>
                    {t('graph.node.connector')}
                  </span>
                  <span className="mono muted" style={{ fontSize: 10 }}>
                    {conn.env.toUpperCase()} · {conn.endpointCount} eps
                  </span>
                </div>
                <div className="mono" style={{ fontWeight: 700, fontSize: 13 }}>
                  {conn.id}
                </div>
              </button>
            );
          })}

          {model.crossPackReads.map((pr) => {
            const ref: SelectedNodeRef = { kind: 'pack_ref', id: pr.packId };
            return (
              <button
                key={`pr-${pr.packId}`}
                type="button"
                data-testid={`graph-node-pack-ref-${pr.packId}`}
                style={cardStyle(isNodeSelected(selectedNodeRef, ref), '#0284c7')}
                onClick={() => onSelectNode(ref)}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="pill pill-info" style={{ fontSize: 10 }}>
                    {t('graph.node.crossPackRead')}
                  </span>
                  <span className="mono muted" style={{ fontSize: 10 }}>
                    {pr.semverRange}
                  </span>
                </div>
                <div className="mono" style={{ fontWeight: 700, fontSize: 13 }}>
                  {pr.packId}
                </div>
                {pr.exportIds.length > 0 && (
                  <div className="mono muted" style={{ fontSize: 11 }}>
                    {pr.exportIds.join(', ')}
                  </div>
                )}
              </button>
            );
          })}

          {model.knowledgeDocs.map((doc) => {
            const ref: SelectedNodeRef = { kind: 'knowledge_doc', id: doc.id };
            return (
              <button
                key={`doc-${doc.id}`}
                type="button"
                data-testid={`graph-node-knowledge-${doc.id}`}
                style={cardStyle(isNodeSelected(selectedNodeRef, ref), '#7c3aed')}
                onClick={() => onSelectNode(ref)}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="pill" style={{ background: '#3b0764', color: '#e9d5ff', fontSize: 10 }}>
                    {t('graph.node.ruleKb')}
                  </span>
                  <span className="mono muted" style={{ fontSize: 10 }}>
                    rev {doc.rev}
                  </span>
                </div>
                <div className="mono" style={{ fontWeight: 700, fontSize: 12 }}>
                  {doc.id}
                </div>
                <div className="muted" style={{ fontSize: 11 }}>
                  {doc.title}
                </div>
              </button>
            );
          })}
        </div>

        {/* Lane ②: Capabilities & Entities / Triggers */}
        <div style={laneStyle} data-testid="topology-lane-2">
          <div style={laneHeaderStyle}>
            <span>{t('graph.lane2')}</span>
          </div>

          {model.capabilities.map((cap) => {
            const ref: SelectedNodeRef = { kind: 'capability', id: cap.id };
            return (
              <div
                key={`cap-${cap.id}`}
                role="button"
                tabIndex={0}
                data-testid={`graph-node-capability-${cap.id}`}
                style={cardStyle(isNodeSelected(selectedNodeRef, ref), '#2563eb')}
                onClick={() => onSelectNode(ref)}
                onDoubleClick={() => onDrillDownCapability(cap.id)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') onDrillDownCapability(cap.id);
                }}
                title={t('graph.node.capabilityTitle')}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
                  <span className="pill pill-info" style={{ fontSize: 10 }}>
                    {t('graph.node.capability')}
                  </span>
                  <span
                    style={{
                      width: 8,
                      height: 8,
                      borderRadius: '50%',
                      background: cap.hasErrors ? 'var(--danger)' : 'var(--ok)',
                      display: 'inline-block',
                    }}
                    title={cap.hasErrors ? 'Has static lint errors' : 'Lint OK'}
                  />
                </div>
                <div className="mono" style={{ fontWeight: 700, fontSize: 13 }}>
                  {cap.id}
                </div>
                <div style={{ fontSize: 12, color: '#cbd5e1' }}>{cap.name}</div>
                {cap.entities.length > 0 && (
                  <div className="tag-list" style={{ marginBottom: 0, marginTop: 2 }}>
                    {cap.entities.map((ent) => (
                      <span key={ent} className="tag mono" style={{ fontSize: 10, padding: '1px 5px' }}>
                        @{ent}
                      </span>
                    ))}
                  </div>
                )}
                <div className="muted" style={{ fontSize: 10, marginTop: 2 }}>
                  {t('graph.node.pipelineSteps', { count: cap.stepCount })}
                </div>
              </div>
            );
          })}

          {model.triggers.map((trig) => {
            const ref: SelectedNodeRef = { kind: 'trigger', id: trig.id };
            return (
              <button
                key={`trig-${trig.id}`}
                type="button"
                data-testid={`graph-node-trigger-${trig.id}`}
                style={cardStyle(isNodeSelected(selectedNodeRef, ref), '#0ea5e9')}
                onClick={() => onSelectNode(ref)}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between' }}>
                  <span className="pill pill-info" style={{ fontSize: 10 }}>
                    {t('graph.node.trigger', { type: trig.type })}
                  </span>
                  {trig.schedule && (
                    <span className="mono muted" style={{ fontSize: 10 }}>
                      {trig.schedule}
                    </span>
                  )}
                </div>
                <div className="mono" style={{ fontWeight: 700, fontSize: 12 }}>
                  {trig.id}
                </div>
                {trig.capabilityId && (
                  <div className="mono muted" style={{ fontSize: 11 }}>
                    → {trig.capabilityId}
                  </div>
                )}
              </button>
            );
          })}

          {model.exports.map((exp) => {
            const ref: SelectedNodeRef = { kind: 'export', id: exp.id };
            return (
              <button
                key={`exp-${exp.id}`}
                type="button"
                data-testid={`graph-node-export-${exp.id}`}
                style={cardStyle(isNodeSelected(selectedNodeRef, ref), '#10b981')}
                onClick={() => onSelectNode(ref)}
              >
                <span className="pill pill-ok" style={{ fontSize: 10, alignSelf: 'flex-start' }}>
                  {t('graph.node.packExportRo')}
                </span>
                <div className="mono" style={{ fontWeight: 700, fontSize: 12 }}>
                  {exp.id}
                </div>
                <div className="muted" style={{ fontSize: 11 }}>
                  {exp.name}
                </div>
              </button>
            );
          })}
        </div>

        {/* Lane ③: A2UI Surfaces & CEL Guardrails */}
        <div style={laneStyle} data-testid="topology-lane-3">
          <div style={laneHeaderStyle}>
            <span>{t('graph.lane3')}</span>
          </div>

          {model.surfaces.map((surf) => {
            const ref: SelectedNodeRef = {
              kind: 'surface',
              id: surf.id,
              capabilityId: surf.capabilityIds[0],
            };
            return (
              <button
                key={`surf-${surf.id}`}
                type="button"
                data-testid={`graph-node-surface-${surf.id}`}
                style={cardStyle(isNodeSelected(selectedNodeRef, ref), '#06b6d4')}
                onClick={() => onSelectNode(ref)}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="pill pill-info" style={{ fontSize: 10 }}>
                    {t('graph.node.a2uiSurface')}
                  </span>
                  {surf.hasNextNodesBanner && (
                    <span className="pill pill-warn" style={{ fontSize: 9 }}>
                      NextNodes
                    </span>
                  )}
                </div>
                <div className="mono" style={{ fontWeight: 700, fontSize: 12 }}>
                  {surf.id}
                </div>
                <div className="muted" style={{ fontSize: 11 }}>
                  {surf.title}
                </div>
              </button>
            );
          })}

          {model.guardrails.map((g) => {
            const ref: SelectedNodeRef = {
              kind: 'guardrail',
              id: g.id,
              capabilityId: g.capabilityId,
            };
            return (
              <button
                key={`guard-${g.capabilityId}-${g.id}`}
                type="button"
                data-testid={`graph-node-guardrail-${g.id}`}
                style={cardStyle(isNodeSelected(selectedNodeRef, ref), '#a78bfa')}
                onClick={() => onSelectNode(ref)}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="pill pill-danger" style={{ fontSize: 10 }}>
                    {t('graph.node.celGuardrail')}
                  </span>
                  <span className="mono muted" style={{ fontSize: 10 }}>
                    {g.capabilityId}
                  </span>
                </div>
                <div className="mono" style={{ fontWeight: 700, fontSize: 12 }}>
                  {g.id}
                </div>
                <div
                  className="mono muted"
                  style={{ fontSize: 10, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}
                >
                  {g.expr}
                </div>
                {g.sourceDocRef && (
                  <div className="mono" style={{ fontSize: 10, color: '#c4b5fd' }}>
                    ⇢ {g.sourceDocRef}
                  </div>
                )}
              </button>
            );
          })}
        </div>

        {/* Lane ④: Single-Write & Handoff Edges */}
        <div style={laneStyle} data-testid="topology-lane-4">
          <div style={laneHeaderStyle}>
            <span>{t('graph.lane4')}</span>
          </div>

          {model.saveEndpoints.map((sw) => {
            const ref: SelectedNodeRef = {
              kind: 'save_endpoint',
              id: sw.id,
              capabilityId: sw.capabilityId,
            };
            return (
              <button
                key={`sw-${sw.capabilityId}-${sw.id}`}
                type="button"
                data-testid={`graph-node-save-${sw.capabilityId}`}
                style={cardStyle(
                  isNodeSelected(selectedNodeRef, ref),
                  sw.env === 'prod' ? '#ef4444' : '#10b981',
                )}
                onClick={() => onSelectNode(ref)}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="pill pill-ok" style={{ fontSize: 10 }}>
                    {t('graph.node.singleWrite')}
                  </span>
                  <span className="mono muted" style={{ fontSize: 10 }}>
                    {sw.idempotent ? 'idempotent' : 'manual_lock'}
                  </span>
                </div>
                <div className="mono" style={{ fontWeight: 700, fontSize: 12 }}>
                  {sw.id}
                </div>
                <div className="mono muted" style={{ fontSize: 10 }}>
                  {t('graph.node.from', { capId: sw.capabilityId })}
                </div>
              </button>
            );
          })}

          {model.handoffEdges.map((edge) => {
            const ref: SelectedNodeRef = {
              kind: 'handoff_edge',
              id: edge.id,
              capabilityId: edge.capabilityId,
            };
            return (
              <button
                key={`ho-${edge.capabilityId}-${edge.id}`}
                type="button"
                data-testid={`graph-edge-handoff-${edge.id}`}
                style={cardStyle(isNodeSelected(selectedNodeRef, ref), '#f59e0b')}
                onClick={() => onSelectNode(ref)}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <span className="pill pill-warn" style={{ fontSize: 10 }}>
                    {t('graph.node.handoffEdge')}
                  </span>
                  <span className="mono muted" style={{ fontSize: 10 }}>
                    {edge.capabilityId}
                  </span>
                </div>
                <div className="mono" style={{ fontWeight: 700, fontSize: 12, color: '#fde68a' }}>
                  ⟹ {edge.target}
                </div>
                <div style={{ fontSize: 11 }}>{edge.title}</div>
                {edge.mappedKeys.length > 0 && (
                  <div className="mono muted" style={{ fontSize: 10 }}>
                    params: {edge.mappedKeys.join(', ')}
                  </div>
                )}
              </button>
            );
          })}
        </div>
      </div>

      {/* Interactive Directed Edges Strip (Clickable SVG + Badges) */}
      <section className="card" style={{ padding: '10px 14px' }} aria-label="Directed Graph Edges">
        <div className="card-header-row" style={{ marginBottom: 8 }}>
          <div style={{ fontWeight: 700, fontSize: 13 }}>
            {t('graph.edges.title', { count: model.edges.length })}
          </div>
          <span className="muted small">{t('graph.edges.hint')}</span>
        </div>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
          {model.edges.map((edge) => {
            const color = edgeColor(edge.kind);
            return (
              <button
                key={edge.id}
                type="button"
                data-testid={`graph-edge-item-${edge.id}`}
                data-edge-kind={edge.kind}
                onClick={() => onSelectNode(edge.selectRef)}
                className="btn-secondary btn-sm mono"
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 6,
                  borderColor: color,
                  fontSize: 11,
                }}
              >
                <svg width="20" height="8" aria-hidden="true">
                  <line
                    x1="0"
                    y1="4"
                    x2="20"
                    y2="4"
                    stroke={color}
                    strokeWidth="2"
                    strokeDasharray={edge.kind === 'rule_citation' ? '4 3' : undefined}
                  />
                </svg>
                <span>{edge.label}</span>
              </button>
            );
          })}
        </div>
      </section>
    </div>
  );
};
