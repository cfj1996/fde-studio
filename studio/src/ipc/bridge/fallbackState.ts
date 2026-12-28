/**
 * Shared state, pack seeding, and stats rollup helpers for the in-memory
 * browser-preview / Vitest StudioEngineBridge adapter.
 */

import type { BusinessPack } from '../../types/packContract';
import type {
  ChangeProposalView,
  DraftSnapshotRecord,
  IngestionProgressEvent,
  LightState,
  MapEdgeView,
  MapNodeView,
  ProjectCardSummary,
  ReleaseRecord,
  SourceFactView,
  SourceRecord,
} from '../../types/workbench';

export const NAMESPACE_PATTERN = /^[a-z][a-z0-9_-]*$/;

export interface InMemoryProjectWorkspace {
  summary: ProjectCardSummary;
  pack: BusinessPack;
  nodes: Map<string, MapNodeView>;
  edges: MapEdgeView[];
  sources: Map<string, SourceRecord>;
  facts: Map<string, SourceFactView>;
  proposals: Map<string, ChangeProposalView>;
  releases: ReleaseRecord[];
  drafts: DraftSnapshotRecord[];
  jobs: Map<string, IngestionProgressEvent>;
}

export interface InMemoryBridgeSeed {
  projects?: Array<{
    summary: ProjectCardSummary;
    pack?: BusinessPack;
    nodes?: MapNodeView[];
    edges?: MapEdgeView[];
    sources?: SourceRecord[];
    facts?: SourceFactView[];
    proposals?: ChangeProposalView[];
    releases?: ReleaseRecord[];
    drafts?: DraftSnapshotRecord[];
  }>;
}

export interface InMemoryStoreContext {
  workspacesByDir: Map<string, InMemoryProjectWorkspace>;
  listeners: Set<(evt: IngestionProgressEvent) => void>;
  emitProgress: (evt: IngestionProgressEvent) => void;
  requireWorkspace: (packDir: string) => InMemoryProjectWorkspace;
}

export function createEmptyPack(name: string, namespace: string, description?: string): BusinessPack {
  return {
    manifest: {
      id: `${namespace}-pack`,
      name,
      namespace,
      version: '0.0.0-draft',
      description: description ?? '',
    },
    connectors: {},
    capabilities: {},
    surfaces: {},
    knowledge_docs: {},
    global_kb_refs: [],
  };
}

export function buildNodesFromPack(
  pack: BusinessPack,
  now: string,
): { nodes: Map<string, MapNodeView>; edges: MapEdgeView[] } {
  const nodes = new Map<string, MapNodeView>();
  const edges: MapEdgeView[] = [];
  const capEntries = Object.entries(pack.capabilities ?? {});
  if (capEntries.length === 0) return { nodes, edges };

  const domainId = `dom.${pack.manifest.namespace || 'core'}`;
  const moduleId = `mod.${pack.manifest.namespace || 'core'}.primary`;
  let litCount = 0;

  capEntries.forEach(([capId, cap], idx) => {
    const hasPerms = (cap.required_permissions?.keys?.length ?? 0) > 0;
    const isLit = hasPerms && !cap.save_endpoint;
    const lightState: LightState = isLit ? 'lit' : 'warm';
    if (isLit) litCount += 1;

    const missing = [];
    if (!hasPerms) {
      missing.push({
        code: 'MISSING_PERMISSIONS' as const,
        passed: false,
        label: '权限声明完备',
        detail: '缺少 required_permissions.keys',
        jumpSection: 'permissions' as const,
      });
    }
    if (cap.save_endpoint && !cap.readback_endpoint) {
      missing.push({
        code: 'WRITE_SAFETY_INCOMPLETE' as const,
        passed: false,
        label: '写操作安全闭环（单写 + 回读 + 托管页）',
        detail: '写能力必须强制绑定 readback_endpoint 回读接口',
        jumpSection: 'surface_guardrails' as const,
      });
    }
    if (!isLit) {
      missing.push({
        code: 'UNREVIEWED_CHANGES' as const,
        passed: false,
        label: '人工复核签字确认',
        detail: '需点击「标记已复核」后点亮',
        jumpSection: 'review' as const,
      });
    }

    nodes.set(capId, {
      nodeId: capId,
      parentId: moduleId,
      level: 2,
      domainId,
      title: cap.name || capId,
      subtitle: cap.description ?? '',
      lightState,
      excluded: false,
      origin: 'extracted',
      reviewStatus: isLit ? 'reviewed' : 'unreviewed',
      lockedFields: [],
      missing,
      missingCount: missing.length,
      factCount: 2,
      litChildCount: 0,
      totalChildCount: 0,
      x: 120 + (idx % 3) * 320,
      y: 120 + Math.floor(idx / 3) * 180,
      w: 240,
      h: 112,
      updatedAt: now,
    });

    for (const edge of cap.handoff_edges ?? []) {
      edges.push({
        edgeId: `edge_${capId}_${edge.target}`,
        sourceNodeId: capId,
        targetNodeId: edge.target,
        edgeKind: 'handoff',
        level: 2,
        weight: 1,
        label: edge.title || edge.target,
      });
    }
  });

  nodes.set(domainId, {
    nodeId: domainId,
    parentId: null,
    level: 0,
    domainId,
    title: `${pack.manifest.name || pack.manifest.namespace} 业务域`,
    subtitle: `命名空间 ${pack.manifest.namespace}`,
    lightState: litCount === capEntries.length && capEntries.length > 0 ? 'lit' : 'warm',
    excluded: false,
    origin: 'extracted',
    reviewStatus: 'reviewed',
    lockedFields: [],
    missing: [],
    missingCount: 0,
    factCount: capEntries.length * 2,
    litChildCount: litCount,
    totalChildCount: capEntries.length,
    x: 40,
    y: 40,
    w: 980,
    h: 520,
    updatedAt: now,
  });

  nodes.set(moduleId, {
    nodeId: moduleId,
    parentId: domainId,
    level: 1,
    domainId,
    title: '核心业务模块',
    subtitle: `${capEntries.length} 个能力节点`,
    lightState: litCount === capEntries.length && capEntries.length > 0 ? 'lit' : 'warm',
    excluded: false,
    origin: 'extracted',
    reviewStatus: 'reviewed',
    lockedFields: [],
    missing: [],
    missingCount: 0,
    factCount: capEntries.length * 2,
    litChildCount: litCount,
    totalChildCount: capEntries.length,
    x: 80,
    y: 80,
    w: 880,
    h: 420,
    updatedAt: now,
  });

  return { nodes, edges };
}

export function recomputeStats(ws: InMemoryProjectWorkspace): void {
  const l2Nodes = Array.from(ws.nodes.values()).filter((n) => n.level === 2);
  const activeNodes = l2Nodes.filter((n) => !n.excluded && n.lightState !== 'dark');
  const litOrReleased = activeNodes.filter(
    (n) => n.lightState === 'lit' || n.lightState === 'released',
  );
  const pendingProposals = Array.from(ws.proposals.values()).filter(
    (p) => p.status === 'pending',
  ).length;

  ws.summary.totalCount = activeNodes.length;
  ws.summary.litCount = litOrReleased.length;
  ws.summary.sourceCount = ws.sources.size;
  ws.summary.pendingProposalCount = pendingProposals;

  for (const node of ws.nodes.values()) {
    if (node.level === 0) {
      const domainL2 = activeNodes.filter((n) => n.domainId === node.domainId);
      node.totalChildCount = domainL2.length;
      node.litChildCount = domainL2.filter(
        (n) => n.lightState === 'lit' || n.lightState === 'released',
      ).length;
    } else if (node.level === 1) {
      const modL2 = activeNodes.filter((n) => n.parentId === node.nodeId);
      node.totalChildCount = modL2.length;
      node.litChildCount = modL2.filter(
        (n) => n.lightState === 'lit' || n.lightState === 'released',
      ).length;
    }
  }
}

export function createInMemoryStoreContext(seed?: InMemoryBridgeSeed): InMemoryStoreContext {
  const workspacesByDir = new Map<string, InMemoryProjectWorkspace>();
  const listeners = new Set<(evt: IngestionProgressEvent) => void>();

  const emitProgress = (evt: IngestionProgressEvent) => {
    for (const fn of listeners) fn(evt);
  };

  for (const item of seed?.projects ?? []) {
    const now = item.summary.updatedAt || new Date().toISOString();
    const pack =
      item.pack ?? createEmptyPack(item.summary.name, item.summary.namespace, item.summary.description);
    const generated = buildNodesFromPack(pack, now);
    const nodes = new Map<string, MapNodeView>();
    if (item.nodes) {
      for (const n of item.nodes) nodes.set(n.nodeId, { ...n });
    } else {
      for (const [k, v] of generated.nodes) nodes.set(k, v);
    }
    const sources = new Map<string, SourceRecord>();
    for (const s of item.sources ?? []) sources.set(s.sourceId, { ...s });
    const facts = new Map<string, SourceFactView>();
    for (const f of item.facts ?? []) facts.set(f.factId, { ...f });
    const proposals = new Map<string, ChangeProposalView>();
    for (const p of item.proposals ?? []) proposals.set(p.proposalId, { ...p });

    const ws: InMemoryProjectWorkspace = {
      summary: { ...item.summary },
      pack,
      nodes,
      edges: item.edges ? [...item.edges] : generated.edges,
      sources,
      facts,
      proposals,
      releases: item.releases ? [...item.releases] : [],
      drafts: item.drafts
        ? [...item.drafts]
        : [
            {
              snapshotId: 'snap_init',
              commitHash: 'a1b2c3d',
              message: 'chore: 初始化项目能力地图草稿',
              createdAt: now,
              author: 'FDE Developer',
              changedFiles: ['pack.yaml', '.fde/workspace.json'],
            },
          ],
      jobs: new Map(),
    };
    if (ws.nodes.size > 0) recomputeStats(ws);
    workspacesByDir.set(item.summary.packDir, ws);
  }

  function requireWorkspace(packDir: string): InMemoryProjectWorkspace {
    let ws = workspacesByDir.get(packDir);
    if (!ws) {
      const now = new Date().toISOString();
      const slug = packDir.split('/').filter(Boolean).pop() || 'demo';
      const ns = slug.toLowerCase().replace(/[^a-z0-9_-]/g, '-');
      ws = {
        summary: {
          projectId: `proj_${ns}`,
          tenantId: 'default',
          name: slug,
          namespace: ns,
          packDir,
          sourceCount: 0,
          litCount: 0,
          totalCount: 0,
          pendingProposalCount: 0,
          latestReleaseVersion: null,
          updatedAt: now,
        },
        pack: createEmptyPack(slug, ns),
        nodes: new Map(),
        edges: [],
        sources: new Map(),
        facts: new Map(),
        proposals: new Map(),
        releases: [],
        drafts: [],
        jobs: new Map(),
      };
      workspacesByDir.set(packDir, ws);
    }
    return ws;
  }

  return { workspacesByDir, listeners, emitProgress, requireWorkspace };
}
