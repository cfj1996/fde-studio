import React from 'react';
import type { FeatureKnowledgeView } from '../../../types/workbench';

export interface KnowledgeSectionProps {
  items: FeatureKnowledgeView[];
}

export const KnowledgeSection: React.FC<KnowledgeSectionProps> = ({ items }) => {
  if (items.length === 0) return null;

  return (
    <section
      className="sub-card"
      data-testid="feature-knowledge-section"
      style={{ display: 'flex', flexDirection: 'column', gap: 6 }}
    >
      <strong>关联文档（{items.length}）</strong>
      {items.map((item) => (
        <div
          key={item.factId}
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            gap: 8,
            fontSize: 12,
          }}
        >
          <span title={item.anchor ?? item.factId}>📄 {item.title}</span>
          <span className="pill">{Math.round(item.score * 100)}%</span>
        </div>
      ))}
    </section>
  );
};
