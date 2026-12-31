import React from 'react';
import type { A2UIView, A2UIViewActionPayload, A2UIViewBlock } from '../types';
import { ChartBlock } from './ChartBlock';
import { ChoiceCardsBlock } from './ChoiceCardsBlock';
import { DataTableBlock } from './DataTableBlock';
import { DetailCardBlock } from './DetailCardBlock';
import { KpiGridBlock } from './KpiGridBlock';
import { StatusTimelineBlock } from './StatusTimelineBlock';

export interface A2UIViewRendererProps {
  view: A2UIView;
  onAction?: (payload: A2UIViewActionPayload) => void;
}

function renderBlock(
  block: A2UIViewBlock,
  onAction?: (payload: A2UIViewActionPayload) => void,
): React.ReactNode {
  switch (block.type) {
    case 'kpi_grid':
      return <KpiGridBlock key={block.id} block={block} />;
    case 'choice_cards':
      return <ChoiceCardsBlock key={block.id} block={block} onAction={onAction} />;
    case 'data_table':
      return <DataTableBlock key={block.id} block={block} onAction={onAction} />;
    case 'chart':
      return <ChartBlock key={block.id} block={block} />;
    case 'status_timeline':
    case 'alert_banner':
      return <StatusTimelineBlock key={block.id} block={block} />;
    case 'detail_card':
    case 'media_preview':
    case 'markdown_block':
    default:
      return <DetailCardBlock key={block.id} block={block} />;
  }
}

export const A2UIViewRenderer: React.FC<A2UIViewRendererProps> = ({ view, onAction }) => {
  return (
    <div
      className={`a2ui-view-root a2ui-surface-${view.preferred_surface || 'inline_card'}`}
      data-testid="a2ui-view-renderer"
      data-view-id={view.view_id}
    >
      {view.title && <h4 className="a2ui-view-title">{view.title}</h4>}
      <div className="a2ui-view-blocks">
        {(view.blocks ?? []).map((block) => renderBlock(block, onAction))}
      </div>
    </div>
  );
};
