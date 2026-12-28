import React from 'react';
import type { MapNodeView, ProjectCardSummary, ViewportState } from '../../../types/workbench';
import type { StudioEngineBridge } from '../../../ipc/studioEngineBridge';
import { focusNodeInViewport, zoomAtScreenPoint } from '../../../state/mapViewportEngine';
import { PixiMapCanvas } from '../PixiMapCanvas';
import { MapNodeMicroOverlay } from '../MapNodeMicroOverlay';
import { EmptyMapGuide } from './EmptyMapGuide';
import { MapCornerControls } from './MapCornerControls';
import type { MapStageController } from './useMapStageController';

export interface MapCenterStageProps {
  project: ProjectCardSummary;
  ctrl: MapStageController;
  selectedNodeIds: string[];
  engineBridge: StudioEngineBridge;
  toastMessage: string | null;
  onShowToast: (msg: string) => void;
  onOpenInspector: () => void;
  onOpenGlobalSimulate: () => void;
  onOpenInEditor: (req: { sourceId?: string; filePath: string; line?: number }) => Promise<void>;
  onBumpWorkbenchData: () => Promise<void>;
}

export const MapCenterStage: React.FC<MapCenterStageProps> = ({
  project,
  ctrl,
  selectedNodeIds,
  engineBridge,
  toastMessage,
  onShowToast,
  onOpenInspector,
  onOpenGlobalSimulate,
  onOpenInEditor,
  onBumpWorkbenchData,
}) => {
  const isEmptyProject = ctrl.nodes.length === 0 && ctrl.stats.totalCount === 0;

  return (
    <div style={{ position: 'relative', flex: 1, width: '100%', height: '100%', minHeight: 0 }}>
      <PixiMapCanvas
        nodes={ctrl.nodes}
        edges={ctrl.edges}
        viewport={ctrl.viewport}
        selectedNodeIds={selectedNodeIds}
        hoveredNodeId={ctrl.hoveredNodeId}
        highlightedNodeIds={ctrl.highlightedNodeIds}
        highlightedEdgeIds={ctrl.highlightedEdgeIds}
        onViewportChange={ctrl.setViewport}
        onSelectNode={(node) => {
          ctrl.setSelectedNodeId(node?.nodeId ?? null);
          ctrl.setInlineSimResult(null);
        }}
        onDoubleClickNode={(node) => {
          if (node.level === 2) {
            ctrl.enterL3Editor(node.nodeId, 1);
          } else {
            const w = typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1440;
            const h = typeof window !== 'undefined' && window.innerHeight > 0 ? window.innerHeight : 900;
            ctrl.setViewport(focusNodeInViewport(node, w, h, node.level === 0 ? 0.35 : 0.9));
          }
        }}
        onHoverNode={(node) => ctrl.setHoveredNodeId(node?.nodeId ?? null)}
        onDropFact={async (factId) => {
          const created = await engineBridge.mapAddFactToMap(project.packDir, factId);
          ctrl.setSelectedNodeId(created.nodeId);
          await onBumpWorkbenchData();
          await ctrl.refreshUnmapped();
          onShowToast(`已添加「${created.title}」到地图`);
        }}
      />

      <MapNodeMicroOverlay
        nodes={ctrl.microOverlayNodes}
        viewport={ctrl.viewport}
        onInspect={(node) => {
          ctrl.setSelectedNodeId(node.nodeId);
          onOpenInspector();
        }}
        onEnterL3={(node) => ctrl.enterL3Editor(node.nodeId, 1)}
        onQuickSimulate={(node) => {
          ctrl.setSelectedNodeId(node.nodeId);
          ctrl.setHighlightedNodeIds([node.nodeId]);
          onOpenGlobalSimulate();
        }}
        onOpenInIde={async (node: MapNodeView) => {
          const chain = await engineBridge.codeGraphGetCallChain(project.packDir, node.nodeId, 1);
          const first = chain.entrySymbols[0] ?? chain.chain[0];
          if (first) {
            await onOpenInEditor({
              sourceId: first.sourceId,
              filePath: first.filePath,
              line: first.startLine,
            });
          } else {
            onShowToast('当前节点未绑定源码位置');
          }
        }}
      />

      {isEmptyProject && (
        <EmptyMapGuide
          projectName={project.name}
          onAddSources={() => {
            ctrl.setSourcesInitialTab('local');
            ctrl.setSourcesOpen(true);
          }}
          onCreateFirstNode={() => void ctrl.handleManualCreateFirstNode().then(() => onBumpWorkbenchData())}
        />
      )}

      <MapCornerControls
        viewport={ctrl.viewport}
        nodes={ctrl.nodes}
        onZoomOut={() =>
          ctrl.setViewport((vp: ViewportState) => zoomAtScreenPoint(vp, { x: 480, y: 300 }, vp.zoom * 0.75))
        }
        onZoomIn={() =>
          ctrl.setViewport((vp: ViewportState) => zoomAtScreenPoint(vp, { x: 480, y: 300 }, vp.zoom * 1.25))
        }
        onFitViewport={ctrl.handleFitViewport}
      />

      {toastMessage && (
        <div
          data-testid="workbench-toast"
          style={{
            position: 'absolute',
            left: '50%',
            bottom: 18,
            transform: 'translateX(-50%)',
            background: '#0f172a',
            color: '#ffffff',
            padding: '6px 14px',
            borderRadius: 999,
            fontSize: 12,
            zIndex: 40,
          }}
        >
          {toastMessage}
        </div>
      )}
    </div>
  );
};
