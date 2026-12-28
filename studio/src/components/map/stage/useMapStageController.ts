import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { BusinessPack } from '../../../types/packContract';
import type {
  ApplyPlanResult,
  ChangeProposalView,
  GlobalKnowledgeDoc,
  IngestionProgressEvent,
  LightingCheckItem,
  LightState,
  MapEdgeView,
  MapNodeView,
  MapPlanPreview,
  MapSearchHit,
  MapStatsSummary,
  ProjectCardSummary,
  ReleaseHardGate,
  ReleaseHistoryResult,
  SourceFactView,
  SourceRecord,
  SourcesDrawerTab,
  ViewportState,
} from '../../../types/workbench';
import type { StudioEngineBridge } from '../../../ipc/studioEngineBridge';
import {
  computeVisibleWorldBounds,
  focusNodeInViewport,
} from '../../../state/mapViewportEngine';
import { computeFitViewportForNodes } from '../pixi/bezierEdgeHelpers';
import { evaluateReleaseHardGates, mergeMapNodesIntoPack } from './mapPackSync';
import { ALL_LIGHT_STATES } from '../../../state/mapViewportStore';
import { evaluateCapabilityLighting } from '../../../utils/lightingEvaluator';
import type { L2EditorStep } from '../../editor/CapabilityNodeEditor';

export interface UseMapStageControllerParams {
  project: ProjectCardSummary;
  pack: BusinessPack;
  globalDocs: GlobalKnowledgeDoc[];
  initialViewport: ViewportState;
  engineBridge: StudioEngineBridge;
  onPackChange: (nextPack: BusinessPack) => void;
  onL3DirtyChange?: (dirty: boolean) => void;
  onProjectStatsUpdated?: (stats: MapStatsSummary) => void;
}

export function useMapStageController({
  project,
  pack,
  globalDocs,
  initialViewport,
  engineBridge,
  onPackChange,
  onL3DirtyChange,
  onProjectStatsUpdated,
}: UseMapStageControllerParams) {
  const [viewport, setViewport] = useState<ViewportState>(initialViewport);
  const viewportRef = useRef<ViewportState>(viewport);
  viewportRef.current = viewport;
  const viewportReqSeqRef = useRef(0);
  const didMountViewportRef = useRef(false);
  const savedViewportBeforeL3 = useRef<ViewportState | null>(null);
  const onProjectStatsUpdatedRef = useRef(onProjectStatsUpdated);
  onProjectStatsUpdatedRef.current = onProjectStatsUpdated;

  const [nodes, setNodes] = useState<MapNodeView[]>([]);
  const [edges, setEdges] = useState<MapEdgeView[]>([]);
  const [stats, setStats] = useState<MapStatsSummary>({
    totalCount: project.totalCount,
    litCount: project.litCount,
    releasedCount: 0,
    pendingProposals: project.pendingProposalCount,
  });

  const [stateFilter, setStateFilter] = useState<LightState[]>([...ALL_LIGHT_STATES]);
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const [hoveredNodeId, setHoveredNodeId] = useState<string | null>(null);
  const [highlightedNodeIds, setHighlightedNodeIds] = useState<string[]>([]);
  const [highlightedEdgeIds, setHighlightedEdgeIds] = useState<string[]>([]);

  const [sideMenuOpen, setSideMenuOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [sourcesOpen, setSourcesOpen] = useState(false);
  const [sourcesInitialTab, setSourcesInitialTab] = useState<SourcesDrawerTab>('local');
  const [unmappedOpen, setUnmappedOpen] = useState(false);
  const [proposalsOpen, setProposalsOpen] = useState(false);
  const [packKbOpen, setPackKbOpen] = useState(false);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [releaseOpen, setReleaseOpen] = useState(false);
  const [overridesOpen, setOverridesOpen] = useState(false);
  const [aiDrawerOpen, setAiDrawerOpen] = useState(false);
  const [simulatorOpen, setSimulatorOpen] = useState(false);
  const [l3CapId, setL3CapId] = useState<string | null>(null);
  const [l3Step, setL3Step] = useState<L2EditorStep>(1);

  const [sources, setSources] = useState<SourceRecord[]>([]);
  const [activeJobs, setActiveJobs] = useState<Record<string, IngestionProgressEvent>>({});
  const [unmappedItems, setUnmappedItems] = useState<SourceFactView[]>([]);
  const [unmappedTotal, setUnmappedTotal] = useState(0);
  const [unmappedPage, setUnmappedPage] = useState(1);
  const [unmappedQuery, setUnmappedQuery] = useState('');
  const [proposals, setProposals] = useState<ChangeProposalView[]>([]);
  const [historyData, setHistoryData] = useState<ReleaseHistoryResult>({ drafts: [], releases: [] });
  const [inlineSimResult, setInlineSimResult] = useState<{ ok: boolean; summary: string } | null>(null);
  const [aiDraftedNodes, setAiDraftedNodes] = useState<string[]>([]);
  const [sourcesBusy, setSourcesBusy] = useState(false);

  const syncPackCapabilitiesWithNodes = useCallback(
    (latestNodes: MapNodeView[]) => {
      const { nextPack, changed } = mergeMapNodesIntoPack(pack, latestNodes);
      if (changed) {
        onPackChange(nextPack);
        if (engineBridge.saveProjectPack) {
          void engineBridge.saveProjectPack(project.packDir, nextPack);
        }
      }
    },
    [pack, onPackChange, engineBridge, project.packDir],
  );

  const fitCameraToNodes = useCallback((targetNodes: MapNodeView[]) => {
    const screenW = typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1440;
    const screenH = typeof window !== 'undefined' && window.innerHeight > 0 ? window.innerHeight : 900;
    setViewport(computeFitViewportForNodes(targetNodes, screenW, screenH));
  }, []);

  const handleFitViewport = useCallback(() => {
    fitCameraToNodes(nodes);
  }, [fitCameraToNodes, nodes]);

  const refreshViewport = useCallback(
    async (explicitViewport?: ViewportState) => {
      const vp = explicitViewport ?? viewportRef.current;
      const seq = ++viewportReqSeqRef.current;
      const screenW = typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1440;
      const screenH = typeof window !== 'undefined' && window.innerHeight > 0 ? window.innerHeight : 900;
      const bounds = computeVisibleWorldBounds(vp, screenW, screenH, 240);
      const res = await engineBridge.mapQueryViewport({
        packDir: project.packDir,
        bounds,
        zoom: vp.zoom,
        stateFilter,
        maxNodes: 1500,
      });
      if (seq !== viewportReqSeqRef.current) return res;
      setNodes(res.nodes);
      setEdges(res.edges);
      setStats(res.stats);
      onProjectStatsUpdatedRef.current?.(res.stats);
      return res;
    },
    [engineBridge, project.packDir, stateFilter],
  );

  const refreshSources = useCallback(async () => {
    if (engineBridge.listSources) {
      setSources(await engineBridge.listSources(project.packDir));
    }
  }, [engineBridge, project.packDir]);

  const refreshUnmapped = useCallback(async () => {
    const res = await engineBridge.sourceListUnmappedFacts({
      packDir: project.packDir,
      query: unmappedQuery || undefined,
      page: unmappedPage,
      pageSize: 10,
    });
    setUnmappedItems(res.items);
    setUnmappedTotal(res.total);
  }, [engineBridge, project.packDir, unmappedPage, unmappedQuery]);

  const refreshProposals = useCallback(async () => {
    const res = await engineBridge.proposalsList({
      packDir: project.packDir,
      status: 'pending',
      page: 1,
      pageSize: 100,
    });
    setProposals(res.items);
  }, [engineBridge, project.packDir]);

  const refreshHistory = useCallback(async () => {
    setHistoryData(await engineBridge.releaseListHistory({ packDir: project.packDir }));
  }, [engineBridge, project.packDir]);

  useEffect(() => {
    void refreshViewport();
  }, [refreshViewport]);

  useEffect(() => {
    if (!didMountViewportRef.current) {
      didMountViewportRef.current = true;
      return;
    }
    const timer = window.setTimeout(() => {
      void refreshViewport(viewport);
    }, 150);
    return () => window.clearTimeout(timer);
  }, [viewport, refreshViewport]);

  useEffect(() => {
    void refreshSources();
    void refreshProposals();
  }, [refreshSources, refreshProposals]);

  useEffect(() => {
    if (unmappedOpen) void refreshUnmapped();
  }, [unmappedOpen, refreshUnmapped]);

  useEffect(() => {
    if (historyOpen) void refreshHistory();
  }, [historyOpen, refreshHistory]);

  useEffect(() => {
    if (!engineBridge.subscribeIngestionProgress) return;
    return engineBridge.subscribeIngestionProgress((evt) => {
      setActiveJobs((prev) => ({ ...prev, [evt.jobId]: evt }));
    });
  }, [engineBridge]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setSearchOpen(true);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  const selectedNode = useMemo(
    () => nodes.find((n) => n.nodeId === selectedNodeId) ?? null,
    [nodes, selectedNodeId],
  );

  const selectedEvaluation = useMemo(() => {
    if (!selectedNode || selectedNode.level !== 2) return null;
    const cap = pack.capabilities[selectedNode.nodeId] ?? {
      id: selectedNode.nodeId,
      name: selectedNode.title,
      domain: selectedNode.domainId,
    };
    return evaluateCapabilityLighting({
      pack,
      capabilityId: selectedNode.nodeId,
      capability: cap,
      domainId: selectedNode.domainId,
      reviewStatus: selectedNode.reviewStatus,
      excluded: selectedNode.excluded,
      globalDocs,
    });
  }, [selectedNode, pack, globalDocs]);

  const microOverlayNodes = useMemo(() => {
    const list: MapNodeView[] = [];
    if (selectedNode) list.push(selectedNode);
    if (hoveredNodeId && hoveredNodeId !== selectedNodeId) {
      const hovered = nodes.find((n) => n.nodeId === hoveredNodeId);
      if (hovered) list.push(hovered);
    }
    return list.slice(0, 3);
  }, [nodes, selectedNode, hoveredNodeId, selectedNodeId]);

  const releaseGates: ReleaseHardGate[] = useMemo(
    () => evaluateReleaseHardGates(nodes, pack, globalDocs),
    [nodes, pack, globalDocs],
  );

  const enterL3Editor = (nodeId: string, step: L2EditorStep = 1) => {
    savedViewportBeforeL3.current = { ...viewport };
    if (!pack.capabilities[nodeId]) {
      const node = nodes.find((n) => n.nodeId === nodeId);
      onPackChange({
        ...pack,
        capabilities: {
          ...pack.capabilities,
          [nodeId]: {
            id: nodeId,
            name: node?.title || nodeId,
            domain: node?.domainId || `dom.${project.namespace}`,
            description: node?.subtitle ?? '',
          },
        },
      });
    }
    setL3Step(step);
    setL3CapId(nodeId);
  };

  const exitL3Editor = () => {
    setL3CapId(null);
    onL3DirtyChange?.(false);
    if (savedViewportBeforeL3.current) {
      setViewport(savedViewportBeforeL3.current);
      savedViewportBeforeL3.current = null;
    }
  };

  const handleManualCreateFirstNode = async () => {
    const created = await engineBridge.mapCreateManualNode(
      project.packDir,
      '首个业务能力',
      project.namespace,
    );
    const nextPack: BusinessPack = {
      ...pack,
      capabilities: {
        ...pack.capabilities,
        [created.nodeId]: {
          id: created.nodeId,
          name: created.title,
          domain: created.domainId,
          description: created.subtitle || '手动创建的能力节点，请在右侧抽屉或双击进入 L3 精编完善',
          required_permissions: { match: 'ALL', keys: [] },
        },
      },
    };
    onPackChange(nextPack);
    if (engineBridge.saveProjectPack) {
      await engineBridge.saveProjectPack(project.packDir, nextPack);
    }
    const screenW = typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1440;
    const screenH = typeof window !== 'undefined' && window.innerHeight > 0 ? window.innerHeight : 900;
    setViewport(focusNodeInViewport(created, screenW, screenH, 0.9));
    setSelectedNodeId(created.nodeId);
    await refreshViewport();
  };

  const handleApplyAiPlanPreview = async (preview: MapPlanPreview): Promise<ApplyPlanResult> => {
    setSourcesBusy(true);
    try {
      const res = await engineBridge.mapApplyPlanPreview(project.packDir, preview);
      const wideQuery = await engineBridge.mapQueryViewport({
        packDir: project.packDir,
        bounds: { minX: -5000, minY: -5000, maxX: 50000, maxY: 50000 },
        zoom: 0.85,
        stateFilter,
        maxNodes: 1500,
      });
      setNodes(wideQuery.nodes);
      setEdges(wideQuery.edges);
      setStats(wideQuery.stats);
      onProjectStatsUpdated?.(wideQuery.stats);
      syncPackCapabilitiesWithNodes(wideQuery.nodes);
      fitCameraToNodes(wideQuery.nodes);
      await refreshProposals();
      await refreshUnmapped();
      setSourcesOpen(false);
      if (res.proposalsCreated > 0) {
        setProposalsOpen(true);
      }
      return res;
    } finally {
      setSourcesBusy(false);
    }
  };

  const handleSelectSearchHit = (hit: MapSearchHit) => {
    const screenW = typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1440;
    const screenH = typeof window !== 'undefined' && window.innerHeight > 0 ? window.innerHeight : 900;
    const existing = nodes.find((n) => n.nodeId === hit.entityId);
    if (existing) {
      setViewport(focusNodeInViewport(existing, screenW, screenH, 1.0));
      setSelectedNodeId(existing.nodeId);
      setHighlightedNodeIds([existing.nodeId]);
    } else if (hit.position) {
      setViewport(focusNodeInViewport({ x: hit.position.x, y: hit.position.y, w: 240, h: 112 }, screenW, screenH, 1.0));
      setSelectedNodeId(hit.entityId);
      setHighlightedNodeIds([hit.entityId]);
    }
  };

  const toggleFilter = (st: LightState) => {
    setStateFilter((prev) => {
      const next = prev.includes(st) ? prev.filter((s) => s !== st) : [...prev, st];
      return next.length > 0 ? next : [...ALL_LIGHT_STATES];
    });
  };

  const handleJumpToFix = (section: NonNullable<LightingCheckItem['jumpSection']>) => {
    if (!selectedNode) return;
    enterL3Editor(selectedNode.nodeId, section === 'pipeline' ? 2 : section === 'surface_guardrails' ? 3 : 1);
  };

  return {
    viewport, setViewport, nodes, edges, stats, stateFilter, toggleFilter,
    selectedNodeId, setSelectedNodeId, selectedNode, selectedEvaluation,
    hoveredNodeId, setHoveredNodeId, highlightedNodeIds, setHighlightedNodeIds,
    highlightedEdgeIds, setHighlightedEdgeIds, microOverlayNodes, releaseGates,
    sideMenuOpen, setSideMenuOpen, searchOpen, setSearchOpen,
    sourcesOpen, setSourcesOpen, sourcesInitialTab, setSourcesInitialTab,
    unmappedOpen, setUnmappedOpen, proposalsOpen, setProposalsOpen,
    packKbOpen, setPackKbOpen, historyOpen, setHistoryOpen,
    releaseOpen, setReleaseOpen, overridesOpen, setOverridesOpen,
    aiDrawerOpen, setAiDrawerOpen, simulatorOpen, setSimulatorOpen,
    l3CapId, l3Step, setL3Step, enterL3Editor, exitL3Editor,
    sources, activeJobs, sourcesBusy, setSourcesBusy,
    unmappedItems, unmappedTotal, unmappedPage, setUnmappedPage, unmappedQuery, setUnmappedQuery,
    proposals, historyData, inlineSimResult, setInlineSimResult, aiDraftedNodes, setAiDraftedNodes,
    refreshViewport, refreshSources, refreshUnmapped, refreshProposals, refreshHistory,
    syncPackCapabilitiesWithNodes, fitCameraToNodes, handleFitViewport,
    handleManualCreateFirstNode, handleApplyAiPlanPreview, handleSelectSearchHit, handleJumpToFix,
  };
}

export type MapStageController = ReturnType<typeof useMapStageController>;
