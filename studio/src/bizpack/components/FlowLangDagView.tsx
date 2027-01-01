import type { FlowLangExecutionPlan, FlowLangPlanCall } from '../flowLangTypes';

export interface FlowLangDagViewProps {
  plan: FlowLangExecutionPlan;
  digest?: string;
}

function dispositionPillClass(disposition: string): string {
  if (disposition === 'exposed') return 'pill-danger';
  if (disposition === 'masked') return 'pill-warn';
  return 'pill-ok';
}

function effectPillClass(call: FlowLangPlanCall): string {
  if (call.kind === 'commit' || call.effect === 'destructive') return 'pill-danger';
  if (call.effect === 'write') return 'pill-warn';
  return 'pill-info';
}

function StageArrowSvg() {
  return (
    <svg
      width="26"
      height="24"
      viewBox="0 0 26 24"
      aria-hidden="true"
      style={{ flexShrink: 0, alignSelf: 'center', color: 'var(--muted)' }}
    >
      <line x1="2" y1="12" x2="20" y2="12" stroke="currentColor" strokeWidth="1.6" />
      <polyline points="15,7 21,12 15,17" fill="none" stroke="currentColor" strokeWidth="1.6" />
    </svg>
  );
}

export function FlowLangDagView({ plan, digest }: FlowLangDagViewProps) {
  const effectiveDigest = digest || plan.ir_digest;

  return (
    <div data-testid="flowlang-dag-view" className="small" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div className="sub-card" style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <div className="inline-header" style={{ marginBottom: 0 }}>
          <strong>Flow: <code className="mono">{plan.flow_name}</code></strong>
          {plan.has_commit ? <span className="pill pill-warn">含写提交 Commit</span> : <span className="pill pill-ok">只读编排</span>}
        </div>
        {plan.title && <div className="muted">{plan.title}</div>}
        <div className="button-strip">
          <span className="pill pill-info">最坏读调用: {plan.worst_case_read_calls} 次</span>
          <span className={`pill ${plan.worst_case_write_calls > 0 ? 'pill-warn' : 'pill-ok'}`}>
            最坏写调用: {plan.worst_case_write_calls} 次
          </span>
          <span className="pill pill-info">DAG 阶段: {plan.stages.length}</span>
        </div>
        {effectiveDigest && (
          <div style={{ wordBreak: 'break-all', fontSize: 11 }} className="muted">
            <strong>Closure Digest:</strong> <code className="mono">{effectiveDigest}</code>
          </div>
        )}
      </div>

      {plan.stages.length > 0 ? (
        <div
          aria-label="FlowLang 执行计划 DAG"
          style={{
            display: 'flex',
            alignItems: 'stretch',
            gap: 6,
            overflowX: 'auto',
            padding: '8px 4px',
            background: 'var(--surface-alt)',
            border: '1px solid var(--border)',
            borderRadius: 'var(--radius, 8px)',
          }}
        >
          {plan.stages.map((calls, stageIdx) => (
            <div key={`stage-${stageIdx}`} style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              {stageIdx > 0 && <StageArrowSvg />}
              <div
                data-testid={`flowlang-dag-stage-${stageIdx}`}
                style={{
                  minWidth: 158,
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 6,
                  padding: 8,
                  background: 'var(--surface)',
                  border: '1px solid var(--border-strong)',
                  borderRadius: 'var(--radius, 8px)',
                }}
              >
                <div className="inline-header" style={{ marginBottom: 0 }}>
                  <strong className="mono" style={{ fontSize: 11 }}>Stage {stageIdx}</strong>
                  {calls.length > 1 && <span className="pill pill-info">并发 ×{calls.length}</span>}
                </div>
                {calls.map((call, callIdx) => (
                  <div
                    key={`${call.node_id}-${callIdx}`}
                    data-testid={`flowlang-dag-node-${call.node_id}`}
                    style={{
                      padding: '6px 8px',
                      borderRadius: 6,
                      border: '1px solid var(--border)',
                      background: 'var(--surface-alt)',
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 4,
                    }}
                  >
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 4 }}>
                      <strong className="mono" style={{ fontSize: 11.5 }}>{call.node_id}</strong>
                      <span className={`pill ${effectPillClass(call)}`} style={{ fontSize: 10 }}>
                        {call.kind === 'commit' ? 'commit' : call.effect}
                      </span>
                    </div>
                    <code className="mono muted" style={{ fontSize: 11, wordBreak: 'break-all' }}>
                      {call.endpoint_id}
                    </code>
                    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4 }}>
                      {call.worst_case_calls > 1 && (
                        <span className="pill pill-warn" style={{ fontSize: 10 }}>
                          批次上限 ×{call.worst_case_calls}
                        </span>
                      )}
                      {call.concurrency > 1 && (
                        <span className="pill pill-info" style={{ fontSize: 10 }}>
                          并发度 {call.concurrency}
                        </span>
                      )}
                      {call.degradable && (
                        <span className="pill pill-ok" style={{ fontSize: 10 }}>可降级</span>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      ) : (
        <div className="muted">该 Flow 无外部调用阶段（纯内存计算）。</div>
      )}

      {plan.sensitive_lineage && plan.sensitive_lineage.length > 0 && (
        <div className="sub-card" data-testid="flowlang-taint-lineage" style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          <strong>敏感字段污点谱系（Sensitive Lineage）</strong>
          {plan.sensitive_lineage.map((tr, i) => (
            <div key={`${tr.field_path}-${i}`} style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 6 }}>
              <code className="mono">{tr.field_path}{tr.sensitivity ? ` (@${tr.sensitivity})` : ''}</code>
              <span className={`pill ${dispositionPillClass(tr.disposition)}`}>{tr.disposition}</span>
            </div>
          ))}
        </div>
      )}

      {plan.dependencies && plan.dependencies.endpoints.length > 0 && (
        <div className="muted" style={{ fontSize: 11 }}>
          <strong>依赖接口：</strong>
          <span className="mono">{plan.dependencies.endpoints.join(', ')}</span>
        </div>
      )}
    </div>
  );
}
