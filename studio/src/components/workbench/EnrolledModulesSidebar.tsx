import React from 'react';
import type { EnrolledModuleView } from '../../types/workbench/enrollment';

export interface EnrolledModulesSidebarProps {
  modules: EnrolledModuleView[];
  coldUnitCount: number;
  coldCatalogCount: number;
  unresolvedCount: number;
  selectedModuleId: string | null;
  selectedCapabilityId: string | null;
  onSelectModule: (moduleId: string) => void;
  onSelectCapability: (moduleId: string, capabilityId: string) => void;
  onEnrollNewModule: () => void;
  onReEnrollModule: (moduleId: string) => void;
  onOpenColdCatalogDrawer: () => void;
}

function statusEmoji(light: string): string {
  if (light === 'green' || light === 'verified' || light === 'lit') return '🟢';
  if (light === 'yellow' || light === 'partial' || light === 'warm') return '🟡';
  return '⚪';
}

/**
 * Minimal 220px Left Sidebar for Agent-First Studio:
 * Shows ONLY enrolled modules & capabilities (clicking a capability opens the slide-over
 * technical detail drawer without hijacking center Agent chat) + quiet bottom Cold Catalog pill.
 */
export const EnrolledModulesSidebar: React.FC<EnrolledModulesSidebarProps> = ({
  modules,
  coldUnitCount,
  coldCatalogCount,
  unresolvedCount,
  selectedModuleId,
  selectedCapabilityId,
  onSelectModule,
  onSelectCapability,
  onEnrollNewModule,
  onReEnrollModule,
  onOpenColdCatalogDrawer,
}) => {
  return (
    <aside
      aria-label="已收编模块树"
      data-testid="enrolled-modules-sidebar"
      style={{
        width: 220,
        flexShrink: 0,
        borderRight: '1px solid #e2e8f0',
        background: '#ffffff',
        color: '#0f172a',
        display: 'flex',
        flexDirection: 'column',
        minHeight: 0,
      }}
    >
      <div
        style={{
          padding: '10px 12px',
          borderBottom: '1px solid #e2e8f0',
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
        }}
      >
        <strong style={{ fontSize: 12.5, color: '#0f172a' }}>已收编模块 ({modules.length})</strong>
        <button
          type="button"
          data-testid="enroll-new-module-btn"
          title="手动打开模块收录抽屉"
          onClick={onEnrollNewModule}
          style={{
            background: 'transparent',
            color: '#2563eb',
            border: 'none',
            padding: '2px 4px',
            fontSize: 11.5,
            cursor: 'pointer',
            fontWeight: 600,
          }}
        >
          + 收录
        </button>
      </div>

      <div
        style={{
          flex: 1,
          overflowY: 'auto',
          padding: 8,
          display: 'flex',
          flexDirection: 'column',
          gap: 8,
        }}
      >
        {modules.length === 0 ? (
          <div
            className="small"
            data-testid="enrolled-modules-empty"
            style={{ padding: 6, color: '#64748b', lineHeight: 1.5 }}
          >
            尚未收编业务模块。在中间直接对话告诉 Agent 想收录的模块即可。
          </div>
        ) : (
          modules.map((mod) => {
            const isModSelected = selectedModuleId === mod.moduleId;
            return (
              <div
                key={mod.moduleId}
                data-testid={`enrolled-module-card-${mod.moduleId}`}
                style={{
                  border: isModSelected ? '1px solid #93c5fd' : '1px solid #e2e8f0',
                  borderRadius: 8,
                  background: '#f8fafc',
                  padding: 7,
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 4,
                }}
              >
                <div
                  role="button"
                  tabIndex={0}
                  data-testid={`enrolled-module-item-${mod.moduleId}`}
                  onClick={() => onSelectModule(mod.moduleId)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') onSelectModule(mod.moduleId);
                  }}
                  style={{
                    display: 'flex',
                    justifyContent: 'space-between',
                    alignItems: 'center',
                    gap: 4,
                    cursor: 'pointer',
                  }}
                >
                  <span
                    style={{
                      fontWeight: 600,
                      fontSize: 12,
                      color: '#0f172a',
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                      whiteSpace: 'nowrap',
                    }}
                    title={mod.title}
                  >
                    📦 {mod.title}
                  </span>
                  <span style={{ fontSize: 11 }}>{statusEmoji(mod.statusLight)}</span>
                </div>

                {mod.driftCount > 0 && (
                  <span
                    data-testid={`module-drift-badge-${mod.moduleId}`}
                    style={{
                      alignSelf: 'flex-start',
                      fontSize: 10.5,
                      background: '#fef3c7',
                      color: '#b45309',
                      borderRadius: 999,
                      padding: '1px 6px',
                      fontWeight: 600,
                    }}
                  >
                    ⚠ 漂移 {mod.driftCount}
                  </span>
                )}

                <div style={{ display: 'flex', flexDirection: 'column', gap: 2, paddingLeft: 4 }}>
                  {mod.capabilities.map((cap) => {
                    const active = selectedCapabilityId === cap.capabilityId;
                    const capLight =
                      cap.evidenceTier === 'runtime_validated'
                        ? '🟢'
                        : cap.evidenceTier === 'stale'
                          ? '🟡'
                          : '⚪';
                    return (
                      <button
                        key={cap.capabilityId}
                        type="button"
                        data-testid={`enrolled-cap-item-${cap.capabilityId}`}
                        onClick={() => onSelectCapability(mod.moduleId, cap.capabilityId)}
                        style={{
                          textAlign: 'left',
                          border: active ? '1px solid #2563eb' : '1px solid transparent',
                          background: active ? '#dbeafe' : 'transparent',
                          color: '#1e293b',
                          borderRadius: 5,
                          padding: '3px 6px',
                          fontSize: 11.5,
                          cursor: 'pointer',
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap',
                        }}
                        title={`点击查看「${cap.name}」技术细节`}
                      >
                        {capLight} {cap.name}
                      </button>
                    );
                  })}
                </div>

                <button
                  type="button"
                  data-testid={`re-enroll-module-btn-${mod.moduleId}`}
                  onClick={() => onReEnrollModule(mod.moduleId)}
                  style={{
                    alignSelf: 'flex-end',
                    background: 'transparent',
                    border: 'none',
                    color: '#475569',
                    fontSize: 10.5,
                    padding: '1px 2px',
                    cursor: 'pointer',
                  }}
                >
                  + 补录动作
                </button>
              </div>
            );
          })
        )}
      </div>

      <footer
        data-testid="cold-catalog-quiet-stats"
        style={{
          borderTop: '1px solid #e2e8f0',
          padding: '8px 10px',
          background: '#f8fafc',
          fontSize: 11,
        }}
      >
        <button
          type="button"
          data-testid="open-cold-catalog-drawer-btn"
          onClick={onOpenColdCatalogDrawer}
          title={`未归属/动态接口 ${unresolvedCount} 个`}
          style={{
            width: '100%',
            textAlign: 'left',
            background: '#ffffff',
            border: '1px solid #e2e8f0',
            borderRadius: 6,
            padding: '5px 8px',
            color: '#475569',
            cursor: 'pointer',
            fontSize: 11,
          }}
        >
          冷底账: <strong>{coldUnitCount}</strong> 模块 · <strong>{coldCatalogCount}</strong> 接口
        </button>
      </footer>
    </aside>
  );
};
