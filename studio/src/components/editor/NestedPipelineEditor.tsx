import React, { useMemo } from 'react';
import {
  MAX_FOR_EACH_CONCURRENCY,
  MAX_FOR_EACH_ITEMS,
  MAX_PAGINATE_PAGES,
  MAX_READ_ONLY_RETRIES,
  type AtomicActionSpec,
  type BusinessPack,
  type Capability,
  type EndpointRef,
  type PackDepsLock,
  type PipelineSpec,
  type StepOp,
  type StepSpec,
} from '../../types/packContract';
import { serializeYaml } from '../../utils/packSerializer';

export interface NestedPipelineEditorProps {
  pack: BusinessPack;
  capabilityId: string;
  capability: Capability;
  packDepsLock?: PackDepsLock;
  onChangeCapability: (next: Capability) => void;
}

interface DeclaredEndpointOption {
  key: string; // "connector_id::endpoint_id"
  connectorId: string;
  endpointId: string;
  method: string;
  path: string;
  kind: 'query' | 'mutation';
  idempotent?: boolean;
  label: string;
}

interface DeclaredExportOption {
  key: string; // "export::pack_ref::export_id"
  packRef: string;
  exportId: string;
  label: string;
  sampleFields: string[];
}

const ALL_STEP_OPS: StepOp[] = ['call', 'sequence', 'parallel', 'for_each', 'paginate', 'switch'];
const ARRAY_INDEX_PATCH_RE = /\[\d+\]|\.\d+(?:\.|$)/;

function clampInt(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min;
  return Math.max(min, Math.min(max, Math.round(value)));
}

function collectStepIds(steps: StepSpec[]): string[] {
  const ids: string[] = [];
  for (const step of steps) {
    if (step.id) ids.push(step.id);
    if (step.steps) ids.push(...collectStepIds(step.steps));
    if (step.cases) {
      for (const c of step.cases) {
        ids.push(...collectStepIds(c.steps ?? []));
      }
    }
    if (step.default) {
      ids.push(...collectStepIds(step.default));
    }
  }
  return ids;
}

function createDefaultStep(
  op: StepOp,
  existingIds: Set<string>,
  firstQueryEndpoint?: DeclaredEndpointOption,
): StepSpec {
  let idx = existingIds.size + 1;
  let id = `${op}_${idx}`;
  while (existingIds.has(id)) {
    idx += 1;
    id = `${op}_${idx}`;
  }

  switch (op) {
    case 'call':
      return {
        id,
        op: 'call',
        connector_id: firstQueryEndpoint?.connectorId ?? '',
        endpoint_id: firstQueryEndpoint?.endpointId ?? '',
        params: {},
        timeout: '5s',
        retry: 0,
        on_error: 'fail',
      };
    case 'sequence':
      return {
        id,
        op: 'sequence',
        steps: [],
      };
    case 'parallel':
      return {
        id,
        op: 'parallel',
        steps: [],
      };
    case 'for_each':
      return {
        id,
        op: 'for_each',
        items_expr: 'steps.fetch_items.items',
        item_var: 'item',
        max_items: 20,
        concurrency: 3,
        steps: [],
      };
    case 'paginate':
      return {
        id,
        op: 'paginate',
        connector_id: firstQueryEndpoint?.connectorId ?? '',
        endpoint_id: firstQueryEndpoint?.endpointId ?? '',
        max_pages: 5,
        cursor_expr: 'resp.next_cursor',
        cursor_param: 'cursor',
        items_path: 'items',
      };
    case 'switch':
      return {
        id,
        op: 'switch',
        cases: [
          {
            when: 'steps.fetch_order.amount > 500',
            steps: [],
          },
        ],
        default: [],
      };
  }
}

function resolveCallSelectionValue(step: StepSpec): string {
  if (step.pack_ref && step.export_id) {
    return `export::${step.pack_ref}::${step.export_id}`;
  }
  if (step.connector_id && step.endpoint_id) {
    return `ep::${step.connector_id}::${step.endpoint_id}`;
  }
  if (step.call && step.call.includes('.')) {
    const [cid, eid] = step.call.split('.', 2);
    return `ep::${cid}::${eid}`;
  }
  return '';
}

function resolveEndpointRefKey(ref?: EndpointRef): string {
  if (!ref) return '';
  if (ref.connector_id && ref.endpoint_id) {
    return `${ref.connector_id}::${ref.endpoint_id}`;
  }
  if (ref.call && ref.call.includes('.')) {
    const [cid, eid] = ref.call.split('.', 2);
    return `${cid}::${eid}`;
  }
  return '';
}

interface StepBlockProps {
  step: StepSpec;
  depth: number;
  insideLoop: boolean;
  endpointOptions: DeclaredEndpointOption[];
  exportOptions: DeclaredExportOption[];
  autocompleteId: string;
  allStepIds: Set<string>;
  onChange: (next: StepSpec) => void;
  onDelete: () => void;
  onMoveUp?: () => void;
  onMoveDown?: () => void;
}

const StepBlockNode: React.FC<StepBlockProps> = ({
  step,
  depth,
  insideLoop,
  endpointOptions,
  exportOptions,
  autocompleteId,
  allStepIds,
  onChange,
  onDelete,
  onMoveUp,
  onMoveDown,
}) => {
  const firstQueryEp = endpointOptions.find((e) => e.kind === 'query');
  const effectiveInsideLoop = insideLoop || step.op === 'for_each' || step.op === 'paginate';

  const updateChildList = (children: StepSpec[]) => {
    onChange({ ...step, steps: children });
  };

  const addChildStep = (op: StepOp) => {
    const created = createDefaultStep(op, allStepIds, firstQueryEp);
    updateChildList([...(step.steps ?? []), created]);
  };

  const handleCallTargetChange = (encoded: string) => {
    if (!encoded) {
      onChange({
        ...step,
        connector_id: undefined,
        endpoint_id: undefined,
        call: undefined,
        pack_ref: undefined,
        export_id: undefined,
      });
      return;
    }
    if (encoded.startsWith('export::')) {
      const [, packRef, exportId] = encoded.split('::');
      onChange({
        ...step,
        connector_id: undefined,
        endpoint_id: undefined,
        call: undefined,
        pack_ref: packRef,
        export_id: exportId,
      });
      return;
    }
    if (encoded.startsWith('ep::')) {
      const [, connectorId, endpointId] = encoded.split('::');
      // Guard: refuse selecting a mutation endpoint inside loops or query pipeline
      const targetEp = endpointOptions.find(
        (e) => e.connectorId === connectorId && e.endpointId === endpointId,
      );
      if (targetEp?.kind === 'mutation') {
        return;
      }
      onChange({
        ...step,
        connector_id: connectorId,
        endpoint_id: endpointId,
        call: undefined,
        pack_ref: undefined,
        export_id: undefined,
      });
    }
  };

  const selectedCallValue = resolveCallSelectionValue(step);
  const selectedEpForWarning = endpointOptions.find(
    (e) => `ep::${e.connectorId}::${e.endpointId}` === selectedCallValue,
  );
  const mutationViolation = selectedEpForWarning?.kind === 'mutation';

  const paramEntries = Object.entries(step.params ?? {});

  return (
    <div
      className="pipeline-step-card"
      data-testid={`step-block-${step.id}`}
      data-step-op={step.op}
      data-inside-loop={effectiveInsideLoop ? 'true' : 'false'}
      style={{
        marginLeft: depth > 0 ? 12 : 0,
        borderLeft:
          step.op === 'for_each' || step.op === 'paginate'
            ? '3px solid #f59e0b'
            : step.op === 'parallel'
              ? '3px solid #3b82f6'
              : step.op === 'switch'
                ? '3px solid #a855f7'
                : '3px solid #10b981',
      }}
    >
      {/* Block Header */}
      <div className="step-card-header">
        <div className="button-strip">
          <span className="op-badge">{step.op}</span>
          <input
            type="text"
            className="mono"
            style={{ width: 170 }}
            aria-label={`Step ID for ${step.id}`}
            value={step.id}
            onChange={(e) => onChange({ ...step, id: e.target.value.trim() || step.id })}
          />
          {effectiveInsideLoop && (
            <span className="pill pill-warn" title="Mutations are physically disabled inside loops">
              Read-Only Loop Scope
            </span>
          )}
        </div>
        <div className="button-strip">
          {onMoveUp && (
            <button type="button" className="btn-sm btn-secondary" onClick={onMoveUp} title="Move Up">
              ↑
            </button>
          )}
          {onMoveDown && (
            <button type="button" className="btn-sm btn-secondary" onClick={onMoveDown} title="Move Down">
              ↓
            </button>
          )}
          <button
            type="button"
            className="btn-sm btn-danger-ghost"
            onClick={onDelete}
            aria-label={`Delete step ${step.id}`}
          >
            Remove
          </button>
        </div>
      </div>

      {/* Operator-specific Body */}
      {step.op === 'call' && (
        <div className="bound-box">
          <div className="form-grid-2">
            <label>
              <span>Declared Endpoint or Cross-Pack Read-Only Export (Zero Raw URLs)</span>
              <select
                aria-label={`Call Target for ${step.id}`}
                data-testid={`call-target-${step.id}`}
                value={selectedCallValue}
                onChange={(e) => handleCallTargetChange(e.target.value)}
              >
                <option value="">-- Select declared target --</option>
                <optgroup label="Connector Endpoints (Read-Only Query Allowed)">
                  {endpointOptions.map((ep) => (
                    <option
                      key={ep.key}
                      value={`ep::${ep.connectorId}::${ep.endpointId}`}
                      disabled={ep.kind === 'mutation'}
                    >
                      {ep.label}
                      {ep.kind === 'mutation'
                        ? insideLoop
                          ? ' [MUTATION DISABLED IN LOOP]'
                          : ' [MUTATION — USE SINGLE-WRITE SECTION]'
                        : ''}
                    </option>
                  ))}
                </optgroup>
                {exportOptions.length > 0 && (
                  <optgroup label="Cross-Pack Read-Only Exports (pack_refs)">
                    {exportOptions.map((exp) => (
                      <option key={exp.key} value={exp.key}>
                        {exp.label}
                      </option>
                    ))}
                  </optgroup>
                )}
              </select>
            </label>

            <div className="form-grid-3">
              <label>
                <span>Timeout (≤30s)</span>
                <input
                  type="text"
                  className="mono"
                  aria-label={`Timeout for ${step.id}`}
                  value={step.timeout ?? '5s'}
                  onChange={(e) => onChange({ ...step, timeout: e.target.value })}
                />
              </label>
              <label>
                <span>Retry (0..{MAX_READ_ONLY_RETRIES})</span>
                <input
                  type="number"
                  min={0}
                  max={MAX_READ_ONLY_RETRIES}
                  aria-label={`Retry for ${step.id}`}
                  value={step.retry ?? 0}
                  onChange={(e) =>
                    onChange({
                      ...step,
                      retry: clampInt(Number(e.target.value), 0, MAX_READ_ONLY_RETRIES),
                    })
                  }
                />
              </label>
              <label>
                <span>On Error</span>
                <select
                  aria-label={`On Error for ${step.id}`}
                  value={step.on_error || 'fail'}
                  onChange={(e) =>
                    onChange({
                      ...step,
                      on_error: e.target.value as 'fail' | 'fallback',
                      ...(e.target.value === 'fallback' && step.fallback === undefined
                        ? { fallback: { degraded: true } }
                        : {}),
                    })
                  }
                >
                  <option value="fail">fail</option>
                  <option value="fallback">fallback</option>
                </select>
              </label>
            </div>
          </div>

          {mutationViolation && (
            <div className="inline-error top-gap" role="alert">
              Mutation endpoint is forbidden inside query pipeline / loop. Select a read-only query endpoint.
            </div>
          )}

          {/* Params mapping with upstream autocomplete */}
          <div className="top-gap">
            <div className="inline-header">
              <span className="small muted">Params (CEL expressions with upstream autocomplete)</span>
              <button
                type="button"
                className="btn-sm btn-secondary"
                onClick={() =>
                  onChange({
                    ...step,
                    params: {
                      ...(step.params ?? {}),
                      [`param_${paramEntries.length + 1}`]: 'input.id',
                    },
                  })
                }
              >
                + Param
              </button>
            </div>
            {paramEntries.map(([k, v]) => (
              <div key={k} className="input-row" style={{ marginBottom: 6 }}>
                <input
                  type="text"
                  className="mono"
                  aria-label={`Step ${step.id} Param Key ${k}`}
                  value={k}
                  onChange={(e) => {
                    const nextParams: Record<string, string> = {};
                    for (const [pk, pv] of paramEntries) {
                      nextParams[pk === k ? e.target.value : pk] = pv;
                    }
                    onChange({ ...step, params: nextParams });
                  }}
                />
                <span className="muted">=</span>
                <input
                  type="text"
                  className="mono"
                  list={autocompleteId}
                  aria-label={`Step ${step.id} Param Expr ${k}`}
                  value={v}
                  onChange={(e) =>
                    onChange({
                      ...step,
                      params: { ...(step.params ?? {}), [k]: e.target.value },
                    })
                  }
                />
                <button
                  type="button"
                  className="btn-sm btn-danger-ghost"
                  onClick={() => {
                    const nextParams = { ...(step.params ?? {}) };
                    delete nextParams[k];
                    onChange({ ...step, params: nextParams });
                  }}
                >
                  ×
                </button>
              </div>
            ))}
          </div>

          {step.on_error === 'fallback' && (
            <label className="top-gap">
              <span>Fallback JSON Value</span>
              <textarea
                rows={2}
                className="mono code-area"
                aria-label={`Fallback JSON for ${step.id}`}
                value={
                  typeof step.fallback === 'string'
                    ? step.fallback
                    : JSON.stringify(step.fallback ?? {}, null, 2)
                }
                onChange={(e) => {
                  const raw = e.target.value;
                  try {
                    onChange({ ...step, fallback: JSON.parse(raw) });
                  } catch {
                    onChange({ ...step, fallback: raw });
                  }
                }}
              />
            </label>
          )}
        </div>
      )}

      {step.op === 'for_each' && (
        <div className="bound-box">
          <div className="form-grid-2">
            <label>
              <span>Items Expression (CEL list)</span>
              <input
                type="text"
                className="mono"
                list={autocompleteId}
                aria-label={`For Each Items Expr ${step.id}`}
                value={step.items_expr ?? ''}
                onChange={(e) => onChange({ ...step, items_expr: e.target.value })}
              />
            </label>
            <label>
              <span>Item Variable Name</span>
              <input
                type="text"
                className="mono"
                aria-label={`For Each Item Var ${step.id}`}
                value={step.item_var ?? 'item'}
                onChange={(e) => onChange({ ...step, item_var: e.target.value })}
              />
            </label>
          </div>

          <div className="form-grid-2 top-gap">
            <label>
              <span>
                Max Items Hard Cap (1..{MAX_FOR_EACH_ITEMS}):{' '}
                <strong data-testid={`for-each-max-items-val-${step.id}`}>
                  {clampInt(step.max_items ?? 20, 1, MAX_FOR_EACH_ITEMS)}
                </strong>
              </span>
              <input
                type="range"
                min={1}
                max={MAX_FOR_EACH_ITEMS}
                aria-label={`Max Items for ${step.id}`}
                data-testid={`for-each-max-items-${step.id}`}
                value={clampInt(step.max_items ?? 20, 1, MAX_FOR_EACH_ITEMS)}
                onChange={(e) =>
                  onChange({
                    ...step,
                    max_items: clampInt(Number(e.target.value), 1, MAX_FOR_EACH_ITEMS),
                  })
                }
              />
            </label>
            <label>
              <span>
                Concurrency Hard Cap (1..{MAX_FOR_EACH_CONCURRENCY}):{' '}
                <strong data-testid={`for-each-concurrency-val-${step.id}`}>
                  {clampInt(step.concurrency ?? 3, 1, MAX_FOR_EACH_CONCURRENCY)}
                </strong>
              </span>
              <input
                type="range"
                min={1}
                max={MAX_FOR_EACH_CONCURRENCY}
                aria-label={`Concurrency for ${step.id}`}
                data-testid={`for-each-concurrency-${step.id}`}
                value={clampInt(step.concurrency ?? 3, 1, MAX_FOR_EACH_CONCURRENCY)}
                onChange={(e) =>
                  onChange({
                    ...step,
                    concurrency: clampInt(Number(e.target.value), 1, MAX_FOR_EACH_CONCURRENCY),
                  })
                }
              />
            </label>
          </div>

          <div className="top-gap">
            <div className="inline-header">
              <span className="small muted">Loop Body Steps (mutations disabled)</span>
              <div className="button-strip">
                {(['call', 'sequence', 'switch'] as StepOp[]).map((op) => (
                  <button
                    key={op}
                    type="button"
                    className="btn-sm btn-secondary"
                    onClick={() => addChildStep(op)}
                    data-testid={`add-child-${step.id}-${op}`}
                  >
                    + {op}
                  </button>
                ))}
              </div>
            </div>
            <div className="pipeline-list">
              {(step.steps ?? []).map((child, idx) => (
                <StepBlockNode
                  key={`${child.id}_${idx}`}
                  step={child}
                  depth={depth + 1}
                  insideLoop={true}
                  endpointOptions={endpointOptions}
                  exportOptions={exportOptions}
                  autocompleteId={autocompleteId}
                  allStepIds={allStepIds}
                  onChange={(nextChild) =>
                    updateChildList(
                      (step.steps ?? []).map((s, i) => (i === idx ? nextChild : s)),
                    )
                  }
                  onDelete={() =>
                    updateChildList((step.steps ?? []).filter((_, i) => i !== idx))
                  }
                />
              ))}
            </div>
          </div>
        </div>
      )}

      {step.op === 'paginate' && (
        <div className="bound-box">
          <div className="form-grid-2">
            <label>
              <span>Paginate Read-Only Endpoint (mutations disabled)</span>
              <select
                aria-label={`Paginate Target for ${step.id}`}
                data-testid={`paginate-target-${step.id}`}
                value={
                  step.connector_id && step.endpoint_id
                    ? `ep::${step.connector_id}::${step.endpoint_id}`
                    : ''
                }
                onChange={(e) => handleCallTargetChange(e.target.value)}
              >
                <option value="">-- Select query endpoint --</option>
                {endpointOptions.map((ep) => (
                  <option
                    key={ep.key}
                    value={`ep::${ep.connectorId}::${ep.endpointId}`}
                    disabled={ep.kind === 'mutation'}
                  >
                    {ep.label}
                    {ep.kind === 'mutation' ? ' [MUTATION DISABLED IN PAGINATE]' : ''}
                  </option>
                ))}
              </select>
            </label>
            <label>
              <span>
                Max Pages Hard Cap (1..{MAX_PAGINATE_PAGES}):{' '}
                <strong data-testid={`paginate-max-pages-val-${step.id}`}>
                  {clampInt(step.max_pages ?? 5, 1, MAX_PAGINATE_PAGES)}
                </strong>
              </span>
              <input
                type="range"
                min={1}
                max={MAX_PAGINATE_PAGES}
                aria-label={`Max Pages for ${step.id}`}
                data-testid={`paginate-max-pages-${step.id}`}
                value={clampInt(step.max_pages ?? 5, 1, MAX_PAGINATE_PAGES)}
                onChange={(e) =>
                  onChange({
                    ...step,
                    max_pages: clampInt(Number(e.target.value), 1, MAX_PAGINATE_PAGES),
                  })
                }
              />
            </label>
          </div>
          <div className="form-grid-3 top-gap">
            <label>
              <span>Cursor Expr</span>
              <input
                type="text"
                className="mono"
                aria-label={`Cursor Expr ${step.id}`}
                value={step.cursor_expr ?? 'resp.next_cursor'}
                onChange={(e) => onChange({ ...step, cursor_expr: e.target.value })}
              />
            </label>
            <label>
              <span>Cursor Param</span>
              <input
                type="text"
                className="mono"
                aria-label={`Cursor Param ${step.id}`}
                value={step.cursor_param ?? 'cursor'}
                onChange={(e) => onChange({ ...step, cursor_param: e.target.value })}
              />
            </label>
            <label>
              <span>Items Path</span>
              <input
                type="text"
                className="mono"
                aria-label={`Items Path ${step.id}`}
                value={step.items_path ?? 'items'}
                onChange={(e) => onChange({ ...step, items_path: e.target.value })}
              />
            </label>
          </div>
        </div>
      )}

      {(step.op === 'sequence' || step.op === 'parallel') && (
        <div className="bound-box">
          <div className="inline-header">
            <span className="small muted">
              {step.op === 'parallel'
                ? 'Concurrent Parallel Branches'
                : 'Sequential Child Steps'}
            </span>
            <div className="button-strip">
              {ALL_STEP_OPS.map((op) => (
                <button
                  key={op}
                  type="button"
                  className="btn-sm btn-secondary"
                  onClick={() => addChildStep(op)}
                >
                  + {op}
                </button>
              ))}
            </div>
          </div>
          <div
            className={step.op === 'parallel' ? 'dual-view-grid' : 'pipeline-list'}
            data-testid={`children-container-${step.id}`}
          >
            {(step.steps ?? []).map((child, idx) => (
              <StepBlockNode
                key={`${child.id}_${idx}`}
                step={child}
                depth={depth + 1}
                insideLoop={insideLoop}
                endpointOptions={endpointOptions}
                exportOptions={exportOptions}
                autocompleteId={autocompleteId}
                allStepIds={allStepIds}
                onChange={(nextChild) =>
                  updateChildList(
                    (step.steps ?? []).map((s, i) => (i === idx ? nextChild : s)),
                  )
                }
                onDelete={() =>
                  updateChildList((step.steps ?? []).filter((_, i) => i !== idx))
                }
              />
            ))}
          </div>
        </div>
      )}

      {step.op === 'switch' && (
        <div className="bound-box">
          <div className="inline-header">
            <span className="small muted">Switch CEL Cases &amp; Default Slot</span>
            <button
              type="button"
              className="btn-sm btn-secondary"
              onClick={() =>
                onChange({
                  ...step,
                  cases: [...(step.cases ?? []), { when: 'true', steps: [] }],
                })
              }
            >
              + Add Case
            </button>
          </div>

          <div className="pipeline-list">
            {(step.cases ?? []).map((swCase, cIdx) => (
              <div key={`case_${cIdx}`} className="sub-card">
                <div className="inline-header">
                  <label style={{ flex: 1 }}>
                    <span>Case #{cIdx + 1} When (CEL bool)</span>
                    <input
                      type="text"
                      className="mono"
                      list={autocompleteId}
                      aria-label={`Switch ${step.id} Case ${cIdx + 1} When`}
                      value={swCase.when}
                      onChange={(e) => {
                        const nextCases = (step.cases ?? []).map((c, i) =>
                          i === cIdx ? { ...c, when: e.target.value } : c,
                        );
                        onChange({ ...step, cases: nextCases });
                      }}
                    />
                  </label>
                  <button
                    type="button"
                    className="btn-sm btn-secondary"
                    onClick={() => {
                      const created = createDefaultStep('call', allStepIds, firstQueryEp);
                      const nextCases = (step.cases ?? []).map((c, i) =>
                        i === cIdx ? { ...c, steps: [...c.steps, created] } : c,
                      );
                      onChange({ ...step, cases: nextCases });
                    }}
                  >
                    + Call Step
                  </button>
                  <button
                    type="button"
                    className="btn-sm btn-danger-ghost"
                    onClick={() =>
                      onChange({
                        ...step,
                        cases: (step.cases ?? []).filter((_, i) => i !== cIdx),
                      })
                    }
                  >
                    ×
                  </button>
                </div>
                {(swCase.steps ?? []).map((child, sIdx) => (
                  <StepBlockNode
                    key={`${child.id}_${sIdx}`}
                    step={child}
                    depth={depth + 1}
                    insideLoop={insideLoop}
                    endpointOptions={endpointOptions}
                    exportOptions={exportOptions}
                    autocompleteId={autocompleteId}
                    allStepIds={allStepIds}
                    onChange={(nextChild) => {
                      const nextCases = (step.cases ?? []).map((c, i) =>
                        i === cIdx
                          ? {
                              ...c,
                              steps: c.steps.map((st, si) => (si === sIdx ? nextChild : st)),
                            }
                          : c,
                      );
                      onChange({ ...step, cases: nextCases });
                    }}
                    onDelete={() => {
                      const nextCases = (step.cases ?? []).map((c, i) =>
                        i === cIdx
                          ? { ...c, steps: c.steps.filter((_, si) => si !== sIdx) }
                          : c,
                      );
                      onChange({ ...step, cases: nextCases });
                    }}
                  />
                ))}
              </div>
            ))}

            {/* Default slot */}
            <div className="sub-card">
              <div className="inline-header">
                <span className="pill">default</span>
                <button
                  type="button"
                  className="btn-sm btn-secondary"
                  onClick={() => {
                    const created = createDefaultStep('call', allStepIds, firstQueryEp);
                    onChange({
                      ...step,
                      default: [...(step.default ?? []), created],
                    });
                  }}
                >
                  + Default Call
                </button>
              </div>
              {(step.default ?? []).map((child, dIdx) => (
                <StepBlockNode
                  key={`${child.id}_${dIdx}`}
                  step={child}
                  depth={depth + 1}
                  insideLoop={insideLoop}
                  endpointOptions={endpointOptions}
                  exportOptions={exportOptions}
                  autocompleteId={autocompleteId}
                  allStepIds={allStepIds}
                  onChange={(nextChild) =>
                    onChange({
                      ...step,
                      default: (step.default ?? []).map((st, si) =>
                        si === dIdx ? nextChild : st,
                      ),
                    })
                  }
                  onDelete={() =>
                    onChange({
                      ...step,
                      default: (step.default ?? []).filter((_, si) => si !== dIdx),
                    })
                  }
                />
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  );
};

export const NestedPipelineEditor: React.FC<NestedPipelineEditorProps> = ({
  pack,
  capabilityId,
  capability,
  packDepsLock,
  onChangeCapability,
}) => {
  const pipeline: PipelineSpec = capability.query_pipeline ?? {
    timeout: '15s',
    steps: [],
    output: {},
  };

  // All declared connector endpoints (strictly zero raw URLs)
  const endpointOptions = useMemo<DeclaredEndpointOption[]>(() => {
    const list: DeclaredEndpointOption[] = [];
    for (const [connId, conn] of Object.entries(pack.connectors ?? {})) {
      for (const [epId, ep] of Object.entries(conn.endpoints ?? {})) {
        list.push({
          key: `${connId}::${epId}`,
          connectorId: connId,
          endpointId: epId,
          method: ep.method,
          path: ep.path,
          kind: ep.kind,
          idempotent: ep.idempotent,
          label: `${connId}.${epId} [${ep.method} ${ep.path} · ${ep.kind}]`,
        });
      }
    }
    return list;
  }, [pack.connectors]);

  const queryEndpoints = useMemo(
    () => endpointOptions.filter((e) => e.kind === 'query'),
    [endpointOptions],
  );
  const mutationEndpoints = useMemo(
    () => endpointOptions.filter((e) => e.kind === 'mutation'),
    [endpointOptions],
  );

  // Declared cross-pack read-only exports from pack_refs + packDepsLock
  const exportOptions = useMemo<DeclaredExportOption[]>(() => {
    const list: DeclaredExportOption[] = [];
    for (const ref of pack.pack_refs ?? []) {
      const alias = ref.alias || ref.pack_id;
      const lockedPack = packDepsLock?.packs?.[ref.pack_id];
      if (lockedPack?.exports) {
        for (const [expId, exp] of Object.entries(lockedPack.exports)) {
          const sampleFields = Object.keys(exp.sample_response ?? {});
          list.push({
            key: `export::${alias}::${expId}`,
            packRef: alias,
            exportId: expId,
            label: `${alias}::${expId} (cross-pack read-only · ${ref.pack_id} ${ref.semver_range ?? ''})`,
            sampleFields,
          });
        }
      }
    }
    if (packDepsLock?.exports) {
      for (const [, exp] of Object.entries(packDepsLock.exports)) {
        if (!exp.pack_id || !exp.export_id) continue;
        const matchingRef = (pack.pack_refs ?? []).find((r) => r.pack_id === exp.pack_id);
        const alias = matchingRef?.alias || exp.pack_id;
        const key = `export::${alias}::${exp.export_id}`;
        if (!list.some((item) => item.key === key)) {
          list.push({
            key,
            packRef: alias,
            exportId: exp.export_id,
            label: `${alias}::${exp.export_id} (cross-pack read-only)`,
            sampleFields: Object.keys(exp.sample_response ?? {}),
          });
        }
      }
    }
    return list;
  }, [pack.pack_refs, packDepsLock]);

  const allStepIds = useMemo(() => new Set(collectStepIds(pipeline.steps)), [pipeline.steps]);

  // Upstream schema autocomplete tokens
  const autocompleteTokens = useMemo(() => {
    const tokens = new Set<string>([
      'input.order_id',
      'input.sku_id',
      'input.store_id',
      'item.sku_id',
      'item.id',
      'user.data_scopes.store_ids',
    ]);
    const inputProps = (capability.input_schema as { properties?: Record<string, unknown> } | undefined)
      ?.properties;
    if (inputProps && typeof inputProps === 'object') {
      for (const key of Object.keys(inputProps)) {
        tokens.add(`input.${key}`);
      }
    }
    for (const stepId of allStepIds) {
      tokens.add(`steps.${stepId}.id`);
      tokens.add(`steps.${stepId}.items`);
      tokens.add(`steps.${stepId}.balance`);
    }
    for (const exp of exportOptions) {
      for (const sf of exp.sampleFields) {
        tokens.add(`steps.${exp.exportId.replace(/\./g, '_')}.${sf}`);
      }
    }
    return Array.from(tokens).sort();
  }, [capability.input_schema, allStepIds, exportOptions]);

  const autocompleteId = `pipeline-upstream-autocomplete-${capabilityId}`;

  const updatePipeline = (nextPipeline: PipelineSpec) => {
    onChangeCapability({
      ...capability,
      query_pipeline: nextPipeline,
    });
  };

  const addRootStep = (op: StepOp) => {
    const created = createDefaultStep(op, allStepIds, queryEndpoints[0]);
    updatePipeline({
      ...pipeline,
      steps: [...pipeline.steps, created],
    });
  };

  const moveRootStep = (idx: number, delta: -1 | 1) => {
    const target = idx + delta;
    if (target < 0 || target >= pipeline.steps.length) return;
    const next = [...pipeline.steps];
    const [moved] = next.splice(idx, 1);
    next.splice(target, 0, moved);
    updatePipeline({ ...pipeline, steps: next });
  };

  // Live synced standard YAML representation (1:1 Go StepSpec + Single-Write + Atomic Actions)
  const liveYaml = useMemo(
    () =>
      serializeYaml({
        query_pipeline: pipeline,
        atomic_actions: capability.atomic_actions ?? [],
        ...(capability.save_endpoint ? { save_endpoint: capability.save_endpoint } : {}),
        ...(capability.readback_endpoint ? { readback_endpoint: capability.readback_endpoint } : {}),
        idempotent: Boolean(capability.idempotent),
        ...(capability.business_object_key_expr
          ? { business_object_key_expr: capability.business_object_key_expr }
          : {}),
      }),
    [
      pipeline,
      capability.atomic_actions,
      capability.save_endpoint,
      capability.readback_endpoint,
      capability.idempotent,
      capability.business_object_key_expr,
    ],
  );

  // Single-write save_endpoint handlers (physically capped at max 1 mutation endpoint)
  const selectedSaveKey = resolveEndpointRefKey(capability.save_endpoint);
  const selectedReadbackKey = resolveEndpointRefKey(capability.readback_endpoint);

  const handleSaveEndpointChange = (key: string) => {
    if (!key) {
      onChangeCapability({
        ...capability,
        save_endpoint: undefined,
        save_endpoints: undefined,
      });
      return;
    }
    const [connector_id, endpoint_id] = key.split('::');
    const ep = mutationEndpoints.find(
      (e) => e.connectorId === connector_id && e.endpointId === endpoint_id,
    );
    if (!ep) return;
    onChangeCapability({
      ...capability,
      save_endpoint: { connector_id, endpoint_id },
      save_endpoints: undefined, // Physically enforce max 1 mutation endpoint
      idempotent: ep.idempotent ?? capability.idempotent ?? false,
    });
  };

  const handleReadbackEndpointChange = (key: string) => {
    if (!key) {
      onChangeCapability({ ...capability, readback_endpoint: undefined });
      return;
    }
    const [connector_id, endpoint_id] = key.split('::');
    onChangeCapability({
      ...capability,
      readback_endpoint: { connector_id, endpoint_id },
    });
  };

  // Atomic Actions CRUD
  const atomicActions = capability.atomic_actions ?? [];

  const addAtomicAction = () => {
    const nextAction: AtomicActionSpec = {
      id: `action_${atomicActions.length + 1}`,
      description: 'Update domain field by semantic entity ID',
      target_path: 'draft.field',
      update_expr: 'input.value',
    };
    onChangeCapability({
      ...capability,
      atomic_actions: [...atomicActions, nextAction],
    });
  };

  const updateAtomicAction = (idx: number, patch: Partial<AtomicActionSpec>) => {
    onChangeCapability({
      ...capability,
      atomic_actions: atomicActions.map((a, i) => (i === idx ? { ...a, ...patch } : a)),
    });
  };

  const removeAtomicAction = (idx: number) => {
    onChangeCapability({
      ...capability,
      atomic_actions: atomicActions.filter((_, i) => i !== idx),
    });
  };

  const outputEntries = Object.entries(pipeline.output ?? {});

  return (
    <div className="step-panel" data-testid="nested-pipeline-editor">
      <datalist id={autocompleteId}>
        {autocompleteTokens.map((tok) => (
          <option key={tok} value={tok} />
        ))}
      </datalist>

      {/* Top Split: Left 6-Op Nested Block Builder | Right Live Synced YAML */}
      <div className="card">
        <div className="card-header-row">
          <div>
            <h3>6-Operator Read-Only Query Pipeline (1:1 Go StepSpec)</h3>
            <div className="muted small">
              Structured nested blocks eliminate graph cycles. Mutations are disabled inside query
              pipelines and loops.
            </div>
          </div>
          <label style={{ width: 130 }}>
            <span className="small muted">Pipeline Timeout</span>
            <input
              type="text"
              className="mono"
              aria-label="Pipeline Timeout"
              value={pipeline.timeout || '15s'}
              onChange={(e) => updatePipeline({ ...pipeline, timeout: e.target.value })}
            />
          </label>
        </div>

        <div className="dual-view-grid" style={{ gridTemplateColumns: '1.35fr 1fr', alignItems: 'start' }}>
          {/* Left: Nested Block Tree */}
          <div>
            <div className="button-strip" style={{ marginBottom: 10 }}>
              {ALL_STEP_OPS.map((op) => (
                <button
                  key={op}
                  type="button"
                  className="btn-sm btn-secondary"
                  onClick={() => addRootStep(op)}
                  data-testid={`add-root-step-${op}`}
                >
                  + {op}
                </button>
              ))}
            </div>

            <div className="pipeline-list" data-testid="pipeline-steps-tree">
              {pipeline.steps.length === 0 && (
                <div className="sub-card muted small">
                  No pipeline steps yet. Add a <code>call</code>, <code>parallel</code>,{' '}
                  <code>for_each</code>, <code>paginate</code>, <code>switch</code>, or{' '}
                  <code>sequence</code> block above.
                </div>
              )}
              {pipeline.steps.map((step, idx) => (
                <StepBlockNode
                  key={`${step.id}_${idx}`}
                  step={step}
                  depth={0}
                  insideLoop={false}
                  endpointOptions={endpointOptions}
                  exportOptions={exportOptions}
                  autocompleteId={autocompleteId}
                  allStepIds={allStepIds}
                  onChange={(nextStep) =>
                    updatePipeline({
                      ...pipeline,
                      steps: pipeline.steps.map((s, i) => (i === idx ? nextStep : s)),
                    })
                  }
                  onDelete={() =>
                    updatePipeline({
                      ...pipeline,
                      steps: pipeline.steps.filter((_, i) => i !== idx),
                    })
                  }
                  onMoveUp={idx > 0 ? () => moveRootStep(idx, -1) : undefined}
                  onMoveDown={
                    idx < pipeline.steps.length - 1 ? () => moveRootStep(idx, 1) : undefined
                  }
                />
              ))}
            </div>

            {/* Pipeline Output Mapping */}
            <div className="sub-card top-gap">
              <div className="inline-header">
                <strong className="small">Pipeline Output Mapping (output.*)</strong>
                <button
                  type="button"
                  className="btn-sm btn-secondary"
                  onClick={() =>
                    updatePipeline({
                      ...pipeline,
                      output: {
                        ...(pipeline.output ?? {}),
                        [`field_${outputEntries.length + 1}`]: autocompleteTokens[0] ?? 'input.id',
                      },
                    })
                  }
                >
                  + Output Field
                </button>
              </div>
              {outputEntries.map(([k, v]) => (
                <div key={k} className="input-row" style={{ marginBottom: 6 }}>
                  <input
                    type="text"
                    className="mono"
                    aria-label={`Output Key ${k}`}
                    value={k}
                    onChange={(e) => {
                      const nextOut: Record<string, string> = {};
                      for (const [ok, ov] of outputEntries) {
                        nextOut[ok === k ? e.target.value : ok] = ov;
                      }
                      updatePipeline({ ...pipeline, output: nextOut });
                    }}
                  />
                  <span className="muted">=</span>
                  <input
                    type="text"
                    className="mono"
                    list={autocompleteId}
                    aria-label={`Output Expr ${k}`}
                    value={v}
                    onChange={(e) =>
                      updatePipeline({
                        ...pipeline,
                        output: { ...(pipeline.output ?? {}), [k]: e.target.value },
                      })
                    }
                  />
                  <button
                    type="button"
                    className="btn-sm btn-danger-ghost"
                    onClick={() => {
                      const nextOut = { ...(pipeline.output ?? {}) };
                      delete nextOut[k];
                      updatePipeline({ ...pipeline, output: nextOut });
                    }}
                  >
                    ×
                  </button>
                </div>
              ))}
            </div>
          </div>

          {/* Right: Live Synced Standard YAML */}
          <div className="sub-card" style={{ position: 'sticky', top: 12 }}>
            <div className="inline-header">
              <strong className="small">Live Synced Standard YAML (Go pack.yaml)</strong>
              <span className="pill pill-ok">{allStepIds.size} steps</span>
            </div>
            <pre
              className="preview-code mono"
              data-testid="live-pipeline-yaml"
              style={{ maxHeight: 540, overflowY: 'auto' }}
            >
              {liveYaml}
            </pre>
          </div>
        </div>
      </div>

      {/* Physically Separated Section: Single-Write Endpoint */}
      <div className="card single-write-card" data-testid="single-write-section">
        <div className="card-header-row">
          <div>
            <h3>Single-Write Endpoint Contract (Physically Separated)</h3>
            <div className="muted small">
              Hard invariant: at most <strong>1 mutation endpoint</strong> per capability. Cross-pack
              writes must use Handoff Edges with separate human approval.
            </div>
          </div>
          <span className="pill pill-warn" data-testid="single-write-cap-badge">
            Max 1 Mutation Endpoint
          </span>
        </div>

        <div className="form-grid-2">
          <label>
            <span>Single Mutation Endpoint (save_endpoint)</span>
            <select
              aria-label="Single Write Mutation Endpoint"
              data-testid="save-endpoint-select"
              value={selectedSaveKey}
              onChange={(e) => handleSaveEndpointChange(e.target.value)}
            >
              <option value="">(None — Read-Only Capability)</option>
              {mutationEndpoints.map((ep) => (
                <option key={ep.key} value={ep.key}>
                  {ep.label}
                </option>
              ))}
            </select>
          </label>

          <label>
            <span>Optional Readback Verification Endpoint (readback_endpoint)</span>
            <select
              aria-label="Readback Query Endpoint"
              data-testid="readback-endpoint-select"
              value={selectedReadbackKey}
              onChange={(e) => handleReadbackEndpointChange(e.target.value)}
            >
              <option value="">(None)</option>
              {queryEndpoints.map((ep) => (
                <option key={ep.key} value={ep.key}>
                  {ep.label}
                </option>
              ))}
            </select>
          </label>
        </div>

        <div className="form-grid-2 top-gap">
          <label>
            <span>Business Object Key Expression (CEL)</span>
            <input
              type="text"
              className="mono"
              list={autocompleteId}
              aria-label="Business Object Key Expression"
              placeholder='"refund:" + input.order_id'
              value={capability.business_object_key_expr ?? ''}
              onChange={(e) =>
                onChangeCapability({
                  ...capability,
                  business_object_key_expr: e.target.value,
                })
              }
            />
          </label>

          <label className="checkbox-row align-bottom">
            <input
              type="checkbox"
              aria-label="Write Endpoint Idempotent"
              checked={Boolean(capability.idempotent)}
              onChange={(e) =>
                onChangeCapability({
                  ...capability,
                  idempotent: e.target.checked,
                })
              }
            />
            <span>
              Idempotent write (if unchecked, timeout locks to <code>manual_review</code> with{' '}
              <code>retry=0</code>)
            </span>
          </label>
        </div>
      </div>

      {/* Physically Separated Section: Domain Atomic Actions */}
      <div className="card" data-testid="atomic-actions-section">
        <div className="card-header-row">
          <div>
            <h3>Domain Atomic Actions (atomic_actions[])</h3>
            <div className="muted small">
              Bind UI actions by stable semantic entity ID — raw array-index patches (e.g.{' '}
              <code>items[0]</code>) are forbidden.
            </div>
          </div>
          <button type="button" className="btn-sm" onClick={addAtomicAction}>
            + Add Atomic Action
          </button>
        </div>

        <div className="action-list">
          {atomicActions.length === 0 && (
            <div className="muted small">
              No atomic actions declared yet. A2UI Surface buttons can only bind to declared atomic
              actions.
            </div>
          )}
          {atomicActions.map((act, idx) => {
            const hasIndexPatch = ARRAY_INDEX_PATCH_RE.test(act.target_path ?? '');
            return (
              <div
                key={`atomic_${idx}`}
                className="sub-card"
                data-testid={`atomic-action-${idx}`}
              >
                <div className="form-grid-4">
                  <label>
                    <span>Stable Semantic Action ID</span>
                    <input
                      type="text"
                      className="mono"
                      aria-label={`Atomic Action ${idx + 1} ID`}
                      value={act.id}
                      onChange={(e) => updateAtomicAction(idx, { id: e.target.value.trim() })}
                    />
                  </label>
                  <label>
                    <span>Target Path (No Array Index)</span>
                    <input
                      type="text"
                      className="mono"
                      aria-label={`Atomic Action ${idx + 1} Target Path`}
                      value={act.target_path ?? ''}
                      onChange={(e) => updateAtomicAction(idx, { target_path: e.target.value })}
                    />
                  </label>
                  <label>
                    <span>Update Expr (CEL)</span>
                    <input
                      type="text"
                      className="mono"
                      list={autocompleteId}
                      aria-label={`Atomic Action ${idx + 1} Update Expr`}
                      value={act.update_expr ?? ''}
                      onChange={(e) => updateAtomicAction(idx, { update_expr: e.target.value })}
                    />
                  </label>
                  <div className="align-bottom">
                    <button
                      type="button"
                      className="btn-sm btn-danger-ghost"
                      onClick={() => removeAtomicAction(idx)}
                    >
                      Remove
                    </button>
                  </div>
                </div>
                <label className="top-gap">
                  <span>Description</span>
                  <input
                    type="text"
                    aria-label={`Atomic Action ${idx + 1} Description`}
                    value={act.description ?? ''}
                    onChange={(e) => updateAtomicAction(idx, { description: e.target.value })}
                  />
                </label>
                {hasIndexPatch && (
                  <div className="inline-error top-gap" role="alert">
                    Array-index patch detected in <code>{act.target_path}</code>. Use a stable
                    semantic entity ID (e.g. <code>skuId</code> / <code>order_id</code>) instead.
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
};
