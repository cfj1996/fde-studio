import React from 'react';

export interface EmptyMapGuideProps {
  projectName: string;
  onAddSources: () => void;
  onCreateFirstNode: () => void;
}

export const EmptyMapGuide: React.FC<EmptyMapGuideProps> = ({
  projectName,
  onAddSources,
  onCreateFirstNode,
}) => (
  <div
    data-testid="empty-map-guide"
    style={{
      position: 'absolute',
      inset: 0,
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'center',
      pointerEvents: 'none',
      zIndex: 15,
    }}
  >
    <div
      className="card"
      style={{
        maxWidth: 500,
        textAlign: 'center',
        pointerEvents: 'auto',
        background: 'rgba(255, 255, 255, 0.96)',
        color: '#0f172a',
        border: '1px solid #cbd5e1',
        boxShadow: '0 20px 50px rgba(15, 23, 42, 0.12)',
        padding: 28,
      }}
    >
      <h2 style={{ margin: '0 0 8px 0', color: '#0f172a' }}>开始构建「{projectName}」能力地图</h2>
      <p className="small" style={{ margin: '0 0 18px 0', color: '#475569' }}>
        接入代码仓库、OpenAPI、MCP 服务或业务文档，自动梳理「业务域 → 模块 → 中文功能」可视化地图。
      </p>
      <div className="button-strip" style={{ justifyContent: 'center' }}>
        <button type="button" data-testid="empty-guide-add-sources-btn" onClick={onAddSources}>
          添加资料生成地图
        </button>
        <button
          type="button"
          className="btn-secondary"
          data-testid="empty-guide-create-node-btn"
          onClick={onCreateFirstNode}
        >
          手动新建第一个节点
        </button>
      </div>
    </div>
  </div>
);
