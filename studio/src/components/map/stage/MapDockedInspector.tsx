import React from 'react';
import type { JumpSection, ProjectCardSummary } from '../../../types/workbench';
import type { StudioEngineBridge } from '../../../ipc/studioEngineBridge';
import { InspectorPanel } from '../workbench/InspectorPanel';
import type { MapStageController } from './useMapStageController';

export interface MapDockedInspectorProps {
  project: ProjectCardSummary;
  ctrl: MapStageController;
  engineBridge: StudioEngineBridge;
  width: number;
  focusSection: JumpSection | null;
  focusRequestId: number;
  onClose: () => void;
  onJumpToSection: (nodeId: string, sec: JumpSection) => void;
  onRunInlineSimulate: () => void;
  onOpenInEditor: (req: { sourceId?: string; filePath: string; line?: number }) => Promise<void>;
  onBumpWorkbenchData: () => Promise<void>;
}

export const MapDockedInspector: React.FC<MapDockedInspectorProps> = ({
  project,
  ctrl,
  engineBridge,
  width,
  focusSection,
  focusRequestId,
  onClose,
  onJumpToSection,
  onRunInlineSimulate,
  onOpenInEditor,
  onBumpWorkbenchData,
}) => {
  if (!ctrl.selectedNode) return null;
  const node = ctrl.selectedNode;

  return (
    <InspectorPanel
      node={node}
      evaluation={ctrl.selectedEvaluation}
      readOnly={project.readOnly}
      width={width}
      focusSection={focusSection}
      focusRequestId={focusRequestId}
      onClose={onClose}
      onUpdateNode={async (patch, lockFields) => {
        await engineBridge.mapMutateNode({ packDir: project.packDir, nodeId: node.nodeId, patch, lockFields });
        await onBumpWorkbenchData();
      }}
      onMarkReviewedAndLight={async () => {
        await engineBridge.mapMutateNode({ packDir: project.packDir, nodeId: node.nodeId, patch: { excluded: false }, markReviewed: true });
        await onBumpWorkbenchData();
      }}
      onToggleExcluded={async (excluded) => {
        await engineBridge.mapMutateNode({ packDir: project.packDir, nodeId: node.nodeId, patch: { excluded } });
        await onBumpWorkbenchData();
      }}
      onJumpToFix={(sec) => onJumpToSection(node.nodeId, sec)}
      onEnterL3={() => ctrl.enterL3Editor(node.nodeId, 1)}
      onRunInlineSimulate={onRunInlineSimulate}
      onLoadCallChain={(nid) => engineBridge.codeGraphGetCallChain(project.packDir, nid, 3)}
      onLoadFeatureDetail={(nid) => engineBridge.featureGetDetail(project.packDir, nid)}
      onUpdatePermissionKey={async (nid, pk) => {
        const r = await engineBridge.featureUpdatePermissionKey(project.packDir, nid, pk);
        await onBumpWorkbenchData();
        return r;
      }}
      onSetOperationLight={async (nid, opKey, lit) => {
        const r = await engineBridge.operationSetLight(project.packDir, nid, opKey, lit);
        await onBumpWorkbenchData();
        return r;
      }}
      onOpenInEditor={(req) => void onOpenInEditor(req)}
      inlineSimResult={ctrl.inlineSimResult}
    />
  );
};
