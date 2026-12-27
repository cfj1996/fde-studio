import React, { useState } from 'react';
import type {
  AtomicAction,
  BusinessPack,
  PipelineOperator,
  PipelineStep,
} from '../types/studio';

interface Step2Props {
  pack: BusinessPack;
  onChange: (next: BusinessPack) => void;
}

const OPERATORS: Array<{ value: PipelineOperator; label: string; hint: string }> = [
  { value: 'sequence', label: 'sequence', hint: 'Serial mapping step' },
  { value: 'parallel', label: 'parallel', hint: 'Bounded concurrent fan-out' },
  { value: 'for_each', label: 'for_each', hint: 'Bounded loop (max_items <= 50, concurrency <= 5)' },
  { value: 'paginate', label: 'paginate', hint: 'Bounded pagination (max_pages <= 10)' },
  { value: 'switch', label: 'switch', hint: 'CEL branch / filter / transform' },
  { value: 'timeout_fallback', label: 'timeout / fallback', hint: 'Timeout <= 30s with safe fallback' },
];

export const Step2BusinessFlow: React.FC<Step2Props> = ({ pack, onChange }) => {
  const [newActionLabel, setNewActionLabel] = useState('');
  const [newActionField, setNewActionField] = useState('items[skuId].note');

  const selectedConnectors = pack.connectors.filter((c) =>
    pack.selectedConnectorIds.includes(c.id),
  );
  const allConnectors = selectedConnectors.length > 0 ? selectedConnectors : pack.connectors;

  const updateStep = (stepId: string, patch: Partial<PipelineStep>) => {
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        pipeline: pack.capability.pipeline.map((s) => (s.id === stepId ? { ...s, ...patch } : s)),
      },
    });
  };

  const addStep = (operator: PipelineOperator) => {
    const firstConn = allConnectors[0];
    const firstReadEp =
      firstConn?.endpoints.find((e) => !e.isMutation) ?? firstConn?.endpoints[0];
    const nextIdx = pack.capability.pipeline.length + 1;
    const newStep: PipelineStep = {
      id: `step_${operator}_${nextIdx}`,
      name: `New ${operator} step`,
      operator,
      connectorId: firstConn?.id ?? 'wms-api',
      endpointId: firstReadEp?.id ?? 'list_low_stock',
      dependsOn:
        pack.capability.pipeline.length > 0
          ? [pack.capability.pipeline[pack.capability.pipeline.length - 1].id]
          : [],
      ...(operator === 'for_each' ? { maxItems: 20, concurrency: 3 } : {}),
      ...(operator === 'paginate' ? { maxPages: 5 } : {}),
      ...(operator === 'switch' ? { conditionExpr: 'draft.total_qty <= 500' } : {}),
      ...(operator === 'timeout_fallback'
        ? { timeoutMs: 2500, fallbackValue: '{"degraded": true}' }
        : { timeoutMs: 3000 }),
      isMutation: false,
    };
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        pipeline: [...pack.capability.pipeline, newStep],
      },
    });
  };

  const removeStep = (stepId: string) => {
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        pipeline: pack.capability.pipeline
          .filter((s) => s.id !== stepId)
          .map((s) => ({
            ...s,
            dependsOn: s.dependsOn.filter((d) => d !== stepId),
          })),
      },
    });
  };

  const addAtomicAction = () => {
    const label = newActionLabel.trim();
    if (!label) return;
    const id = label
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '_')
      .replace(/^_|_$/g, '');
    const action: AtomicAction = {
      id: id || `action_${pack.capability.atomicActions.length + 1}`,
      label,
      targetField: newActionField.trim() || 'items[skuId].value',
      semanticIdField: 'skuId',
      description: 'Domain atomic mutation bound to stable semantic ID.',
    };
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        atomicActions: [...pack.capability.atomicActions, action],
      },
    });
    setNewActionLabel('');
  };

  const removeAtomicAction = (actionId: string) => {
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        atomicActions: pack.capability.atomicActions.filter((a) => a.id !== actionId),
      },
    });
  };

  const totalTimeoutMs = pack.capability.pipeline.reduce(
    (sum, s) => sum + (s.timeoutMs ?? 0),
    0,
  );

  const saveConnector = pack.connectors.find(
    (c) => c.id === pack.capability.saveEndpoint.connectorId,
  );
  const mutationEndpoints =
    saveConnector?.endpoints.filter((e) => e.isMutation) ?? [];
  const readbackEndpoints =
    saveConnector?.endpoints.filter((e) => !e.isMutation) ?? [];

  return (
    <section className="step-panel" aria-label="Step 2: Business Flow and 6-Op Pipeline">
      <div className="panel-header">
        <div>
          <h2>Step 2 · 6-Operator Bounded Pipeline &amp; Single-Write-Endpoint</h2>
          <p className="muted">
            Compose a static DAG from the 6 deterministic operators (zero arbitrary loops, zero raw
            URLs), declare domain atomic actions, and bind strictly ONE atomic save endpoint.
          </p>
        </div>
        <div className="budget-pill" data-testid="pipeline-timeout-budget">
          Timeout Budget: <strong>{totalTimeoutMs}ms / 30,000ms</strong>
        </div>
      </div>

      {/* Add 6-Op Toolbar */}
      <div className="card">
        <div className="card-header-row">
          <h3>Query Pipeline Builder (6 Bounded Operators)</h3>
          <div className="button-strip">
            {OPERATORS.map((op) => (
              <button
                key={op.value}
                type="button"
                className="btn-secondary btn-sm"
                title={op.hint}
                onClick={() => addStep(op.value)}
              >
                + {op.label}
              </button>
            ))}
          </div>
        </div>

        <div className="pipeline-list">
          {pack.capability.pipeline.map((step, idx) => {
            const stepConn = pack.connectors.find((c) => c.id === step.connectorId);
            const forEachItemsInvalid =
              step.operator === 'for_each' && ((step.maxItems ?? 0) > 50 || (step.maxItems ?? 0) <= 0);
            const forEachConcInvalid =
              step.operator === 'for_each' &&
              ((step.concurrency ?? 0) > 5 || (step.concurrency ?? 0) <= 0);
            const paginateInvalid =
              step.operator === 'paginate' &&
              ((step.maxPages ?? 0) > 10 || (step.maxPages ?? 0) <= 0);

            return (
              <div
                key={step.id}
                className="pipeline-step-card"
                data-testid={`pipeline-step-${step.id}`}
              >
                <div className="step-card-header">
                  <div>
                    <span className="step-index">#{idx + 1}</span>
                    <span className="op-badge">{step.operator}</span>
                    <strong>{step.name}</strong>
                  </div>
                  <button
                    type="button"
                    className="btn-danger-ghost btn-sm"
                    onClick={() => removeStep(step.id)}
                  >
                    Remove
                  </button>
                </div>

                <div className="form-grid-4">
                  <label>
                    <span>Operator</span>
                    <select
                      aria-label={`Operator for ${step.id}`}
                      value={step.operator}
                      onChange={(e) =>
                        updateStep(step.id, {
                          operator: e.target.value as PipelineOperator,
                        })
                      }
                    >
                      {OPERATORS.map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label>
                    <span>Connector</span>
                    <select
                      aria-label={`Connector for ${step.id}`}
                      value={step.connectorId}
                      onChange={(e) => {
                        const nextConn = pack.connectors.find((c) => c.id === e.target.value);
                        const nextEp =
                          nextConn?.endpoints.find((ep) => !ep.isMutation) ??
                          nextConn?.endpoints[0];
                        updateStep(step.id, {
                          connectorId: e.target.value,
                          endpointId: nextEp?.id ?? '',
                        });
                      }}
                    >
                      {pack.connectors.map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.id} ({c.env})
                        </option>
                      ))}
                    </select>
                  </label>
                  <label>
                    <span>Declared Read Endpoint</span>
                    <select
                      aria-label={`Endpoint for ${step.id}`}
                      value={step.endpointId}
                      onChange={(e) => updateStep(step.id, { endpointId: e.target.value })}
                    >
                      {(stepConn?.endpoints ?? []).map((ep) => (
                        <option key={ep.id} value={ep.id}>
                          {ep.method} {ep.id} {ep.isMutation ? '(MUTATION!)' : ''}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label>
                    <span>Timeout (ms &lt;= 30000)</span>
                    <input
                      type="number"
                      aria-label={`Timeout ms for ${step.id}`}
                      value={step.timeoutMs ?? 3000}
                      onChange={(e) =>
                        updateStep(step.id, { timeoutMs: Number(e.target.value) })
                      }
                    />
                  </label>
                </div>

                {/* Operator-specific bounded controls */}
                {step.operator === 'for_each' && (
                  <div className="form-grid-2 bound-box">
                    <label>
                      <span>max_items (hard cap &lt;= 50)</span>
                      <input
                        type="number"
                        aria-label={`max_items for ${step.id}`}
                        value={step.maxItems ?? 20}
                        onChange={(e) =>
                          updateStep(step.id, { maxItems: Number(e.target.value) })
                        }
                      />
                      {forEachItemsInvalid && (
                        <span className="inline-error" role="alert">
                          for_each max_items must be 1..50 (currently {step.maxItems})
                        </span>
                      )}
                    </label>
                    <label>
                      <span>concurrency (hard cap &lt;= 5)</span>
                      <input
                        type="number"
                        aria-label={`concurrency for ${step.id}`}
                        value={step.concurrency ?? 4}
                        onChange={(e) =>
                          updateStep(step.id, { concurrency: Number(e.target.value) })
                        }
                      />
                      {forEachConcInvalid && (
                        <span className="inline-error" role="alert">
                          for_each concurrency must be 1..5 (currently {step.concurrency})
                        </span>
                      )}
                    </label>
                  </div>
                )}

                {step.operator === 'paginate' && (
                  <div className="form-grid-2 bound-box">
                    <label>
                      <span>max_pages (hard cap &lt;= 10)</span>
                      <input
                        type="number"
                        aria-label={`max_pages for ${step.id}`}
                        value={step.maxPages ?? 5}
                        onChange={(e) =>
                          updateStep(step.id, { maxPages: Number(e.target.value) })
                        }
                      />
                      {paginateInvalid && (
                        <span className="inline-error" role="alert">
                          paginate max_pages must be 1..10 (currently {step.maxPages})
                        </span>
                      )}
                    </label>
                    <div className="small muted align-bottom">
                      Cursor pagination stops automatically at <code>max_pages</code>.
                    </div>
                  </div>
                )}

                {step.operator === 'switch' && (
                  <div className="bound-box">
                    <label>
                      <span>CEL Branch Condition</span>
                      <input
                        type="text"
                        className="mono"
                        aria-label={`CEL condition for ${step.id}`}
                        value={step.conditionExpr ?? ''}
                        onChange={(e) =>
                          updateStep(step.id, { conditionExpr: e.target.value })
                        }
                      />
                    </label>
                  </div>
                )}

                {step.operator === 'timeout_fallback' && (
                  <div className="bound-box">
                    <label>
                      <span>Fallback JSON Payload (used on upstream timeout/circuit-open)</span>
                      <input
                        type="text"
                        className="mono"
                        aria-label={`Fallback JSON for ${step.id}`}
                        value={step.fallbackValue ?? ''}
                        onChange={(e) =>
                          updateStep(step.id, { fallbackValue: e.target.value })
                        }
                      />
                    </label>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>

      {/* Domain Atomic Actions */}
      <div className="card">
        <div className="card-header-row">
          <h3>Domain Atomic Actions (Stable Semantic IDs Only)</h3>
          <span className="pill pill-info">Array-Index JSON Patch Forbidden</span>
        </div>
        <div className="action-list">
          {pack.capability.atomicActions.map((act) => (
            <div key={act.id} className="action-row">
              <div>
                <strong>{act.label}</strong> (<code>{act.id}</code>) →{' '}
                <code>{act.targetField}</code> · key: <code>{act.semanticIdField}</code>
              </div>
              <button
                type="button"
                className="btn-danger-ghost btn-sm"
                onClick={() => removeAtomicAction(act.id)}
              >
                Remove
              </button>
            </div>
          ))}
        </div>
        <div className="form-grid-3">
          <input
            type="text"
            aria-label="New atomic action label"
            placeholder="Action label (e.g. Set Promo Tag)"
            value={newActionLabel}
            onChange={(e) => setNewActionLabel(e.target.value)}
          />
          <input
            type="text"
            aria-label="New atomic action target field"
            placeholder="items[skuId].promoTag"
            value={newActionField}
            onChange={(e) => setNewActionField(e.target.value)}
          />
          <button type="button" onClick={addAtomicAction}>
            + Add Atomic Action
          </button>
        </div>
      </div>

      {/* Strict Single-Write-Endpoint Binding */}
      <div className="card single-write-card" data-testid="single-write-endpoint-card">
        <div className="card-header-row">
          <h3>Strict Single-Write-Endpoint Binding (No Hub Saga / 2PC)</h3>
          <span className="pill pill-warn">Exactly 1 Atomic Target Write Endpoint</span>
        </div>
        <p className="small muted">
          Cross-system strong-consistency writes must be aggregated in a Java BFF endpoint. Non-idempotent
          endpoints lock <code>business_object_key</code> into <code>manual_review</code> on network timeout.
        </p>
        <div className="form-grid-3">
          <label>
            <span>Save Connector</span>
            <select
              aria-label="Single write save connector"
              value={pack.capability.saveEndpoint.connectorId}
              onChange={(e) => {
                const nextConn = pack.connectors.find((c) => c.id === e.target.value);
                const mutEp = nextConn?.endpoints.find((ep) => ep.isMutation);
                onChange({
                  ...pack,
                  capability: {
                    ...pack.capability,
                    saveEndpoint: {
                      ...pack.capability.saveEndpoint,
                      connectorId: e.target.value,
                      endpointId: mutEp?.id ?? nextConn?.endpoints[0]?.id ?? '',
                    },
                  },
                });
              }}
            >
              {pack.connectors.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.id} ({c.env})
                </option>
              ))}
            </select>
          </label>

          <label>
            <span>Single Atomic Mutation Endpoint</span>
            <select
              aria-label="Single write mutation endpoint"
              value={pack.capability.saveEndpoint.endpointId}
              onChange={(e) =>
                onChange({
                  ...pack,
                  capability: {
                    ...pack.capability,
                    saveEndpoint: {
                      ...pack.capability.saveEndpoint,
                      endpointId: e.target.value,
                    },
                  },
                })
              }
            >
              {(mutationEndpoints.length > 0
                ? mutationEndpoints
                : saveConnector?.endpoints ?? []
              ).map((ep) => (
                <option key={ep.id} value={ep.id}>
                  {ep.method} {ep.path}
                </option>
              ))}
            </select>
          </label>

          <label>
            <span>Optional Post-Commit Readback Endpoint</span>
            <select
              aria-label="Readback endpoint"
              value={pack.capability.saveEndpoint.readbackEndpointId ?? ''}
              onChange={(e) =>
                onChange({
                  ...pack,
                  capability: {
                    ...pack.capability,
                    saveEndpoint: {
                      ...pack.capability.saveEndpoint,
                      readbackEndpointId: e.target.value || undefined,
                    },
                  },
                })
              }
            >
              <option value="">(None)</option>
              {readbackEndpoints.map((ep) => (
                <option key={ep.id} value={ep.id}>
                  {ep.method} {ep.id}
                </option>
              ))}
            </select>
          </label>
        </div>

        <div className="form-grid-2">
          <label>
            <span>business_object_key CEL Expression (Non-Idempotent Lock Key)</span>
            <input
              type="text"
              className="mono"
              value={pack.capability.saveEndpoint.businessObjectKeyExpr}
              onChange={(e) =>
                onChange({
                  ...pack,
                  capability: {
                    ...pack.capability,
                    saveEndpoint: {
                      ...pack.capability.saveEndpoint,
                      businessObjectKeyExpr: e.target.value,
                    },
                  },
                })
              }
            />
          </label>
          <label className="checkbox-row align-bottom">
            <input
              type="checkbox"
              checked={pack.capability.saveEndpoint.idempotent}
              onChange={(e) =>
                onChange({
                  ...pack,
                  capability: {
                    ...pack.capability,
                    saveEndpoint: {
                      ...pack.capability.saveEndpoint,
                      idempotent: e.target.checked,
                    },
                  },
                })
              }
            />
            <span>
              Endpoint supports idempotency key (unchecked ⇒ timeout transitions to{' '}
              <code>manual_review</code> lock)
            </span>
          </label>
        </div>
      </div>
    </section>
  );
};
