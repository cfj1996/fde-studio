import React, { useMemo } from 'react';
import type { EnrolledModuleView } from '../../types/workbench/enrollment';

export interface EnrolledRelationsViewProps {
  modules: EnrolledModuleView[];
  onSelectModule: (moduleId: string) => void;
}

interface RelationEdge {
  id: string;
  from: string;
  to: string;
  kind: 'object_link' | 'external_dep';
  label: string;
}

/**
 * Optional Enrolled Relations Graph tab (Spec 008):
 * Renders STRICTLY enrolled modules/objects (5-50 nodes) and their `Object Links` + `external_dep` edges.
 * NEVER renders raw cold catalog nodes.
 */
export const EnrolledRelationsView: React.FC<EnrolledRelationsViewProps> = ({
  modules,
  onSelectModule,
}) => {
  const positioned = useMemo(() => {
    const capped = modules.slice(0, 50);
    return capped.map((m, idx) => ({
      module: m,
      x: 40 + (idx % 3) * 260,
      y: 40 + Math.floor(idx / 3) * 140,
    }));
  }, [modules]);

  const edges = useMemo(() => {
    const out: RelationEdge[] = [];
    for (const m of modules.slice(0, 50)) {
      for (const lk of m.objectLinks) {
        out.push({
          id: `link:${m.moduleId}->${lk.targetObject}:${lk.name}`,
          from: m.objectId,
          to: lk.targetObject,
          kind: 'object_link',
          label: `${lk.name} (${lk.joinKey})`,
        });
      }
      for (const dep of m.externalDependencies) {
        out.push({
          id: `ext:${m.moduleId}->${dep.targetModuleId}:${dep.opId}`,
          from: m.moduleId,
          to: dep.targetModuleId,
          kind: 'external_dep',
          label: `${dep.method} ${dep.normPath}`,
        });
      }
    }
    return out;
  }, [modules]);

  const posById = useMemo(() => {
    const map = new Map<string, { x: number; y: number }>();
    for (const p of positioned) {
      map.set(p.module.moduleId, { x: p.x + 100, y: p.y + 42 });
      map.set(p.module.objectId, { x: p.x + 100, y: p.y + 42 });
    }
    return map;
  }, [positioned]);

  return (
    <section
      aria-label="已收编模块关系图"
      data-testid="enrolled-relations-view"
      style={{
        padding: 16,
        display: 'flex',
        flexDirection: 'column',
        gap: 12,
        height: '100%',
        color: '#0f172a',
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <div>
          <strong style={{ fontSize: 15 }}>已收编模块关系图 ({positioned.length} 个模块)</strong>
          <div className="small muted">
            仅展示已收编业务对象与其 Object Links / external_dep 依赖，绝不倾倒冷底账节点。
          </div>
        </div>
        <div className="small muted">
          蓝实线: Object Link · 紫虚线: external_dep ({edges.length} 条)
        </div>
      </div>

      {positioned.length === 0 ? (
        <div className="sub-card small muted" data-testid="enrolled-relations-empty">
          暂无已收编模块。请先在工作台收编至少一个业务模块。
        </div>
      ) : (
        <div
          style={{
            position: 'relative',
            flex: 1,
            minHeight: 380,
            background: '#ffffff',
            border: '1px solid #e2e8f0',
            borderRadius: 10,
            overflow: 'auto',
          }}
        >
          <svg
            width="860"
            height={Math.max(380, Math.ceil(positioned.length / 3) * 150 + 60)}
            style={{ position: 'absolute', inset: 0, pointerEvents: 'none' }}
          >
            {edges.map((e) => {
              const a = posById.get(e.from);
              const b = posById.get(e.to);
              if (!a || !b) return null;
              return (
                <g key={e.id} data-testid={`relation-edge-${e.kind}`}>
                  <line
                    x1={a.x}
                    y1={a.y}
                    x2={b.x}
                    y2={b.y}
                    stroke={e.kind === 'object_link' ? '#2563eb' : '#7c3aed'}
                    strokeWidth={2}
                    strokeDasharray={e.kind === 'external_dep' ? '6 4' : undefined}
                  />
                  <text
                    x={(a.x + b.x) / 2}
                    y={(a.y + b.y) / 2 - 4}
                    fontSize="10"
                    fill="#475569"
                    textAnchor="middle"
                  >
                    {e.label}
                  </text>
                </g>
              );
            })}
          </svg>

          {positioned.map(({ module, x, y }) => (
            <button
              key={module.moduleId}
              type="button"
              data-testid={`relation-node-${module.moduleId}`}
              onClick={() => onSelectModule(module.moduleId)}
              style={{
                position: 'absolute',
                left: x,
                top: y,
                width: 210,
                textAlign: 'left',
                padding: '10px 12px',
                borderRadius: 10,
                border: module.driftCount > 0 ? '1.5px solid #d97706' : '1.5px solid #2563eb',
                background: '#f8fafc',
                color: '#0f172a',
                cursor: 'pointer',
                boxShadow: '0 2px 6px rgba(15, 23, 42, 0.06)',
              }}
            >
              <div style={{ fontWeight: 700, fontSize: 13 }}>{module.title}</div>
              <div className="mono" style={{ fontSize: 10.5, color: '#64748b' }}>
                {module.objectId}
              </div>
              <div style={{ fontSize: 11, marginTop: 4, color: '#334155' }}>
                能力 {module.capabilities.length} · 关联 {module.objectLinks.length} · 外链{' '}
                {module.externalDependencies.length}
              </div>
            </button>
          ))}
        </div>
      )}
    </section>
  );
};
