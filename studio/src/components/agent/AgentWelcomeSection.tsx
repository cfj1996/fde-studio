import React from 'react';
import type {
  ColdCatalogSummary,
  ColdCatalogUnitView,
} from '../../types/workbench/enrollment';

export interface AgentWelcomeSectionProps {
  projectTitle: string;
  catalogSummary: ColdCatalogSummary | null;
  candidateUnits: ColdCatalogUnitView[];
  busy: boolean;
  onSelectStarter: (prompt: string) => void;
}

/**
 * Clean empty-chat welcome card with 4 context-aware starter chips (Agent-First Studio).
 */
export const AgentWelcomeSection: React.FC<AgentWelcomeSectionProps> = ({
  projectTitle,
  catalogSummary,
  candidateUnits,
  busy,
  onSelectStarter,
}) => {
  const primaryTitle = candidateUnits[0]?.title || '商品管理';
  const starterChips = [
    `帮我收录${primaryTitle}的核心功能：查商品列表、查详情合并等级价、编辑商品、商品上下架，跳过 test 接口，编辑和上下架需要审批`,
    '帮我检查上游源码是否有接口变更或字段漂移',
    '连测试站试跑已收编的查询能力',
    '运行发布前 7 道门禁预检并准备发布',
  ];

  return (
    <section
      data-testid="agent-welcome-state"
      style={{
        marginTop: 28,
        padding: 24,
        background: '#ffffff',
        border: '1px solid #e2e8f0',
        borderRadius: 14,
        display: 'flex',
        flexDirection: 'column',
        gap: 14,
      }}
    >
      <div>
        <h2 style={{ margin: '0 0 6px', fontSize: 19, color: '#0f172a' }}>
          你好，我是 {projectTitle} 的 FDE 收录助手
        </h2>
        <div style={{ fontSize: 13.5, color: '#475569' }}>
          用自然语言告诉我你想接入哪些业务功能、审批红线或联调目标，我会从冷底账自动完成去重、合并、字段映射并生成可一键确认的行动卡片。
        </div>
        {catalogSummary && catalogSummary.totalOpsCount > 0 && (
          <div
            data-testid="agent-welcome-catalog-pill"
            style={{
              marginTop: 10,
              display: 'inline-block',
              fontSize: 12,
              color: '#334155',
              background: '#f1f5f9',
              borderRadius: 999,
              padding: '3px 10px',
            }}
          >
            冷底账就绪：{catalogSummary.codeRepoCount} 源码 · {catalogSummary.openapiCount} OpenAPI ·{' '}
            {catalogSummary.candidateUnitCount} 候选模块 · {catalogSummary.totalOpsCount} 接口
          </div>
        )}
      </div>

      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 8 }}>
        {starterChips.map((chip, idx) => (
          <button
            key={idx}
            type="button"
            data-testid={`agent-starter-chip-${idx}`}
            disabled={busy}
            onClick={() => onSelectStarter(chip)}
            style={{
              textAlign: 'left',
              padding: '10px 12px',
              borderRadius: 10,
              border: '1px solid #cbd5e1',
              background: '#f8fafc',
              color: '#1e293b',
              fontSize: 12.5,
              lineHeight: 1.45,
              cursor: 'pointer',
            }}
          >
            💬 {chip}
          </button>
        ))}
      </div>
    </section>
  );
};
