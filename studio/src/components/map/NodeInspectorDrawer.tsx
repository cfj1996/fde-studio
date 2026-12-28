import React from 'react';
import { InspectorPanel, type InspectorPanelProps } from './workbench/InspectorPanel';

export type NodeInspectorDrawerProps = InspectorPanelProps;

export const NodeInspectorDrawer: React.FC<NodeInspectorDrawerProps> = (props) => {
  if (!props.node) return null;
  return (
    <div style={{ position: 'absolute', top: 60, right: 14, bottom: 62, zIndex: 34 }}>
      <InspectorPanel {...props} />
    </div>
  );
};
