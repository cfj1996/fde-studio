import React from 'react';
import type { CardDisplayMode, MapNodeView } from '../../../types/workbench';
import { STATE_COLORS } from './pixiDrawHelpers';

const DOMAIN_TINTS = [
  { bg: 'rgba(239, 246, 255, 0.72)', border: '#bfdbfe', headerBg: '#dbeafe', headerText: '#1e40af' },
  { bg: 'rgba(236, 253, 245, 0.72)', border: '#a7f3d0', headerBg: '#d1fae5', headerText: '#065f46' },
  { bg: 'rgba(255, 251, 235, 0.72)', border: '#fde68a', headerBg: '#fef3c7', headerText: '#92400e' },
  { bg: 'rgba(245, 243, 255, 0.72)', border: '#ddd6fe', headerBg: '#ede9fe', headerText: '#5b21b6' },
];

function pickDomainTint(domainId: string) {
  let hash = 0;
  for (let i = 0; i < domainId.length; i += 1) {
    hash = (hash * 31 + domainId.charCodeAt(i)) >>> 0;
  }
  return DOMAIN_TINTS[hash % DOMAIN_TINTS.length];
}

function inferRoleBadge(node: MapNodeView) {
  const txt = `${node.title} ${node.subtitle ?? ''}`;
  if (/规则|规范|风控|红线/.test(txt)) {
    return { icon: '📜', label: '规则', bg: '#f3e8ff', color: '#6b21a8' };
  }
  if (/退款|创建|新增|提交|更新|保存|删除|审核|修改|变更|POST|PUT|PATCH|DELETE/.test(txt)) {
    return { icon: '✏️', label: '变更', bg: '#ffedd5', color: '#c2410c' };
  }
  return { icon: '🔍', label: '查询', bg: '#e0f2fe', color: '#0369a1' };
}

export interface MapNodeCardProps {
  node: MapNodeView;
  displayMode: CardDisplayMode;
  isSelected: boolean;
  isHovered: boolean;
  isHighlighted: boolean;
  onSelect: (node: MapNodeView) => void;
  onDoubleClick: (node: MapNodeView) => void;
  onHover: (node: MapNodeView | null) => void;
}

export const MapNodeCard: React.FC<MapNodeCardProps> = ({
  node,
  displayMode,
  isSelected,
  isHovered,
  isHighlighted,
  onSelect,
  onDoubleClick,
  onHover,
}) => {
  const palette = STATE_COLORS[node.lightState] ?? STATE_COLORS.warm;

  if (node.level === 0) {
    const tint = pickDomainTint(node.domainId);
    return (
      <div
        role="button"
        tabIndex={0}
        data-map-node-id={node.nodeId}
        data-testid={`map-node-${node.nodeId}`}
        data-light-state={node.lightState}
        data-highlighted={isHighlighted ? 'true' : 'false'}
        data-hovered={isHovered ? 'true' : 'false'}
        onClick={(e) => {
          e.stopPropagation();
          onSelect(node);
        }}
        onDoubleClick={(e) => {
          e.stopPropagation();
          onDoubleClick(node);
        }}
        style={{
          position: 'absolute',
          left: node.x,
          top: node.y,
          width: node.w,
          height: node.h,
          borderRadius: 18,
          background: tint.bg,
          border: `${isSelected ? 2 : 1.5}px solid ${isSelected ? '#2563eb' : tint.border}`,
          boxShadow: '0 4px 16px rgba(15, 23, 42, 0.04)',
          zIndex: 1,
          overflow: 'hidden',
          pointerEvents: 'auto',
        }}
      >
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            padding: '10px 14px',
            background: tint.headerBg,
            borderBottom: `1px solid ${tint.border}`,
            cursor: 'pointer',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
            <span style={{ fontSize: 15 }}>🗂️</span>
            <strong
              style={{
                fontSize: 14,
                color: tint.headerText,
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
            >
              {node.title}
            </strong>
          </div>
          <span
            style={{
              fontSize: 11,
              fontWeight: 600,
              padding: '2px 8px',
              borderRadius: 999,
              background: 'rgba(255,255,255,0.88)',
              color: '#334155',
              whiteSpace: 'nowrap',
            }}
          >
            {node.litChildCount} / {node.totalChildCount}
          </span>
        </div>
      </div>
    );
  }

  if (node.level === 1) {
    return (
      <div
        role="button"
        tabIndex={0}
        data-map-node-id={node.nodeId}
        data-testid={`map-node-${node.nodeId}`}
        data-light-state={node.lightState}
        data-highlighted={isHighlighted ? 'true' : 'false'}
        data-hovered={isHovered ? 'true' : 'false'}
        onClick={(e) => {
          e.stopPropagation();
          onSelect(node);
        }}
        onDoubleClick={(e) => {
          e.stopPropagation();
          onDoubleClick(node);
        }}
        style={{
          position: 'absolute',
          left: node.x,
          top: node.y,
          width: node.w,
          height: node.h,
          borderRadius: 14,
          background: 'rgba(255, 255, 255, 0.72)',
          border: `${isSelected ? 2 : 1}px dashed ${isSelected ? '#2563eb' : '#94a3b8'}`,
          zIndex: 2,
          overflow: 'hidden',
          pointerEvents: 'auto',
        }}
      >
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            padding: '8px 12px',
            cursor: 'pointer',
          }}
        >
          <span
            style={{
              fontSize: 12.5,
              fontWeight: 600,
              color: '#334155',
              whiteSpace: 'nowrap',
              overflow: 'hidden',
              textOverflow: 'ellipsis',
            }}
          >
            📦 {node.title}
          </span>
          <span style={{ fontSize: 11, color: '#64748b' }}>{node.totalChildCount} 项功能</span>
        </div>
      </div>
    );
  }

  if (displayMode === 'hidden_in_parent') return null;

  const baseCardStyle: React.CSSProperties = {
    position: 'absolute',
    left: node.x,
    top: node.y,
    width: node.w,
    height: node.h,
    borderRadius: 12,
    background: displayMode === 'chip' ? palette.accent : palette.cssBg,
    borderTop: `1px solid ${
      isHighlighted ? '#2563eb' : isSelected || isHovered ? '#3b82f6' : palette.cssBorder
    }`,
    borderRight: `1px solid ${
      isHighlighted ? '#2563eb' : isSelected || isHovered ? '#3b82f6' : palette.cssBorder
    }`,
    borderBottom: `1px solid ${
      isHighlighted ? '#2563eb' : isSelected || isHovered ? '#3b82f6' : palette.cssBorder
    }`,
    borderLeft: `4px solid ${palette.accent}`,
    boxShadow: isHighlighted
      ? '0 0 0 3px rgba(37, 99, 235, 0.22), 0 8px 20px rgba(37, 99, 235, 0.16)'
      : isSelected
        ? '0 0 0 2px rgba(59, 130, 246, 0.25), 0 6px 16px rgba(15, 23, 42, 0.1)'
        : isHovered
          ? '0 6px 16px rgba(15, 23, 42, 0.09)'
          : '0 2px 8px rgba(15, 23, 42, 0.05)',
    cursor: 'pointer',
    overflow: 'hidden',
    zIndex: isSelected || isHovered ? 8 : 5,
    pointerEvents: 'auto',
    opacity: node.lightState === 'dark' ? 0.72 : 1,
  };

  if (displayMode === 'chip') {
    return (
      <div
        role="button"
        tabIndex={0}
        title={node.title}
        data-map-node-id={node.nodeId}
        data-testid={`map-node-${node.nodeId}`}
        data-light-state={node.lightState}
        data-display-mode="chip"
        data-hovered={isHovered ? 'true' : 'false'}
        onClick={(e) => {
          e.stopPropagation();
          onSelect(node);
        }}
        onDoubleClick={(e) => {
          e.stopPropagation();
          onDoubleClick(node);
        }}
        onMouseEnter={() => onHover(node)}
        onMouseLeave={() => onHover(null)}
        style={baseCardStyle}
      />
    );
  }

  const roleBadge = inferRoleBadge(node);
  return (
    <div
      role="button"
      tabIndex={0}
      data-map-node-id={node.nodeId}
      data-testid={`map-node-${node.nodeId}`}
      data-light-state={node.lightState}
      data-display-mode={displayMode}
      data-highlighted={isHighlighted ? 'true' : 'false'}
      data-hovered={isHovered ? 'true' : 'false'}
      onClick={(e) => {
        e.stopPropagation();
        onSelect(node);
      }}
      onDoubleClick={(e) => {
        e.stopPropagation();
        onDoubleClick(node);
      }}
      onMouseEnter={() => onHover(node)}
      onMouseLeave={() => onHover(null)}
      onKeyDown={(e) => {
        if (e.key === 'Enter') onSelect(node);
      }}
      style={{
        ...baseCardStyle,
        padding: displayMode === 'compact' ? '8px 10px' : '10px 12px',
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'space-between',
        gap: 4,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
          <span style={{ fontSize: 13 }}>{roleBadge.icon}</span>
          <strong
            style={{
              fontSize: 13,
              color: '#0f172a',
              whiteSpace: 'nowrap',
              overflow: 'hidden',
              textOverflow: 'ellipsis',
            }}
          >
            {node.title}
          </strong>
        </div>
        <span
          style={{
            fontSize: 10,
            fontWeight: 600,
            padding: '2px 7px',
            borderRadius: 999,
            background: palette.badgeBg,
            color: palette.badgeText,
            whiteSpace: 'nowrap',
          }}
        >
          {node.lastReleasedVersion
            ? `v${node.lastReleasedVersion.replace(/^v/, '')}`
            : palette.label}
        </span>
      </div>

      {displayMode === 'compact' ? (
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <span style={{ fontSize: 11, color: '#64748b' }}>
            {node.missingCount > 0 ? `⚠ ${node.missingCount} 项待处理` : palette.label}
          </span>
        </div>
      ) : (
        <>
          <div
            style={{
              fontSize: 11.5,
              color: '#475569',
              lineHeight: 1.35,
              overflow: 'hidden',
              display: '-webkit-box',
              WebkitLineClamp: 2,
              WebkitBoxOrient: 'vertical',
            }}
          >
            {node.subtitle || '点击查看底层接口与源码调用链'}
          </div>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
            <span
              style={{
                fontSize: 10.5,
                fontWeight: 600,
                padding: '1px 6px',
                borderRadius: 6,
                background: roleBadge.bg,
                color: roleBadge.color,
              }}
            >
              {node.operationCount !== undefined
                ? `⚡ ${node.litOperationCount ?? 0}/${node.operationCount} 接口${node.confirmedContractCount ? ` · ✓${node.confirmedContractCount}` : ''}${node.knowledgeCount ? ` · 📄${node.knowledgeCount}` : ''}`
                : `${roleBadge.label} · ${node.factCount || 0} 资料`}
            </span>
            {node.permissionKey ? (
              <span className="mono" style={{ fontSize: 10, color: '#475569' }} title={node.permissionKey}>
                🔑 {node.permissionKey.slice(0, 16)}
              </span>
            ) : node.sourceRemovedWarning ? (
              <span style={{ fontSize: 10, fontWeight: 600, color: '#dc2626' }}>⚠ 源资料消失</span>
            ) : node.missingCount > 0 && node.lightState === 'warm' ? (
              <span style={{ fontSize: 10.5, fontWeight: 600, color: '#b45309' }}>
                待补 {node.missingCount} 项
              </span>
            ) : (
              <span style={{ fontSize: 10.5, color: '#64748b' }}>双击详细配置</span>
            )}
          </div>
        </>
      )}
    </div>
  );
};
