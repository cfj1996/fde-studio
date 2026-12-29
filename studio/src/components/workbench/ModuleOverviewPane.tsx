import React from 'react';
import type { EnrolledModuleView } from '../../types/workbench/enrollment';

export interface ModuleOverviewPaneProps {
  module: EnrolledModuleView;
  onSelectCapability: (capabilityId: string) => void;
  onReEnrollModule: (moduleId: string) => void;
}

/**
 * Center Pane Module Overview when an enrolled module is selected (Spec 008):
 * Displays source globs, bound connectors, enrolled capabilities list,
 * Object Links, and shared/external dependencies.
 */
export const ModuleOverviewPane: React.FC<ModuleOverviewPaneProps> = ({
  module,
  onSelectCapability,
  onReEnrollModule,
}) => {
  return (
    <section
      aria-label="已收编模块总览"
      data-testid="module-overview-pane"
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 14,
        padding: 16,
        color: '#0f172a',
      }}
    >
      <header
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          background: '#ffffff',
          border: '1px solid #e2e8f0',
          borderRadius: 10,
          padding: 14,
        }}
      >
        <div>
          <h2 style={{ margin: 0, fontSize: 17 }}>{module.title}</h2>
          <div className="small muted mono" style={{ marginTop: 2 }}>
            module: {module.moduleId} · object: {module.objectId} · drift: {module.driftStatus}
          </div>
        </div>
        <button
          type="button"
          className="btn-sm"
          data-testid="overview-re-enroll-btn"
          onClick={() => onReEnrollModule(module.moduleId)}
        >
          + 补录动作到此模块
        </button>
      </header>

      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
        <div style={{ background: '#ffffff', border: '1px solid #e2e8f0', borderRadius: 10, padding: 12 }}>
          <strong style={{ fontSize: 13 }}>源码边界 (source_globs)</strong>
          <div style={{ marginTop: 6, display: 'flex', flexDirection: 'column', gap: 4 }}>
            {module.sourceGlobs.length === 0 ? (
              <span className="small muted">纯契约/离线 Git SSOT 模块（无本地源码路径）</span>
            ) : (
              module.sourceGlobs.map((g) => (
                <code key={g} className="mono" style={{ fontSize: 11.5, color: '#334155' }}>
                  {g}
                </code>
              ))
            )}
          </div>
        </div>

        <div style={{ background: '#ffffff', border: '1px solid #e2e8f0', borderRadius: 10, padding: 12 }}>
          <strong style={{ fontSize: 13 }}>已绑定连接器 ({module.connectors.length})</strong>
          <div style={{ marginTop: 6, display: 'flex', gap: 6, flexWrap: 'wrap' }}>
            {module.connectors.length === 0 ? (
              <span className="small muted">尚未绑定连接器</span>
            ) : (
              module.connectors.map((c) => (
                <span
                  key={c}
                  className="mono"
                  style={{
                    fontSize: 11.5,
                    background: '#f1f5f9',
                    padding: '2px 8px',
                    borderRadius: 6,
                  }}
                >
                  {c}
                </span>
              ))
            )}
          </div>
        </div>
      </div>

      <div style={{ background: '#ffffff', border: '1px solid #e2e8f0', borderRadius: 10, padding: 12 }}>
        <strong style={{ fontSize: 13 }}>已收编能力 ({module.capabilities.length})</strong>
        <div style={{ marginTop: 8, display: 'flex', flexDirection: 'column', gap: 6 }}>
          {module.capabilities.map((cap) => (
            <button
              key={cap.capabilityId}
              type="button"
              data-testid={`overview-cap-btn-${cap.capabilityId}`}
              onClick={() => onSelectCapability(cap.capabilityId)}
              style={{
                textAlign: 'left',
                border: '1px solid #e2e8f0',
                borderRadius: 8,
                padding: '8px 10px',
                background: '#f8fafc',
                color: '#0f172a',
                cursor: 'pointer',
                display: 'flex',
                justifyContent: 'space-between',
                alignItems: 'center',
              }}
            >
              <div>
                <div style={{ fontWeight: 600, fontSize: 13 }}>{cap.name}</div>
                <div className="small muted mono">
                  {cap.capabilityId} · {cap.actionKind} · {cap.executionMode}
                </div>
              </div>
              <span style={{ fontSize: 11.5, color: cap.evidenceTier === 'runtime_validated' ? '#15803d' : '#64748b' }}>
                {cap.evidenceTier}
              </span>
            </button>
          ))}
        </div>
      </div>

      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
        <div style={{ background: '#ffffff', border: '1px solid #e2e8f0', borderRadius: 10, padding: 12 }}>
          <strong style={{ fontSize: 13 }}>对象语义关联 (Object Links · {module.objectLinks.length})</strong>
          <div style={{ marginTop: 6, display: 'flex', flexDirection: 'column', gap: 4, fontSize: 12 }}>
            {module.objectLinks.length === 0 ? (
              <span className="muted">暂无跨对象关联。</span>
            ) : (
              module.objectLinks.map((lk) => (
                <div key={`${lk.name}-${lk.targetObject}`} className="mono">
                  {lk.name}: {lk.joinKey} → {lk.targetObject} ({lk.cardinality})
                </div>
              ))
            )}
          </div>
        </div>

        <div style={{ background: '#ffffff', border: '1px solid #e2e8f0', borderRadius: 10, padding: 12 }}>
          <strong style={{ fontSize: 13 }}>
            共享与外链依赖 (shared_ref: {module.sharedDependencies.length} · external_dep:{' '}
            {module.externalDependencies.length})
          </strong>
          <div style={{ marginTop: 6, display: 'flex', flexDirection: 'column', gap: 4, fontSize: 11.5 }}>
            {module.sharedDependencies.map((d) => (
              <div key={d.opId} className="mono" style={{ color: '#0369a1' }}>
                [shared_ref → {d.targetModuleId}] {d.method} {d.normPath}
              </div>
            ))}
            {module.externalDependencies.map((d) => (
              <div key={d.opId} className="mono" style={{ color: '#7c3aed' }}>
                [external_dep → {d.targetModuleId}] {d.method} {d.normPath}
              </div>
            ))}
            {module.sharedDependencies.length === 0 && module.externalDependencies.length === 0 && (
              <span className="muted">无外部或公共基础设施接口依赖。</span>
            )}
          </div>
        </div>
      </div>
    </section>
  );
};
