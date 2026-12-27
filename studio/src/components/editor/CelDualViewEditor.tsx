import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { EvalCELReport, KnowledgeDocSpec } from '../../types/packContract';
import type { ConditionOp, VisualConditionRule } from '../../types/studio';
import {
  FdeSidecarUnavailableError,
  fdeCliV2Bridge,
  type FdeCliV2Bridge,
} from '../../ipc/fdeCliBridge';
import { analyzeCelExpression, visualConditionsToCel } from '../../utils/celSync';

export interface CelBoundaryTestCase {
  id: string;
  name: string;
  inputJson: string;
  expected?: string;
}

export interface CelDualViewEditorProps {
  label?: string;
  value: string;
  expectedKind?: 'bool' | 'string' | 'any';
  onChange: (nextExpr: string) => void;
  sourceDocRef?: string;
  onChangeSourceDocRef?: (nextRef: string) => void;
  knowledgeDocs?: Record<string, KnowledgeDocSpec>;
  availableFields?: string[];
  bridge?: Pick<FdeCliV2Bridge, 'evalCel'>;
  debounceMs?: number;
  initialTestCases?: CelBoundaryTestCase[];
  testId?: string;
}

interface CaseRunState {
  status: 'idle' | 'running' | 'pass' | 'fail' | 'error';
  actual?: unknown;
  type?: string;
  error?: string;
}

const CONDITION_OPS: ConditionOp[] = ['==', '!=', '>=', '<=', '>', '<', 'contains', 'in'];

const DEFAULT_TEST_CASES: CelBoundaryTestCase[] = [
  {
    id: 'case_1',
    name: 'Normal Boundary',
    inputJson: JSON.stringify({ draft: { refund_amount: 120, discount_rate: 0.85 } }),
    expected: 'true',
  },
  {
    id: 'case_2',
    name: 'Limit Breach',
    inputJson: JSON.stringify({ draft: { refund_amount: 1500, discount_rate: 0.5 } }),
    expected: 'false',
  },
];

function formatResultValue(val: unknown): string {
  if (val === undefined) return 'undefined';
  if (typeof val === 'string') return val;
  try {
    return JSON.stringify(val);
  } catch {
    return String(val);
  }
}

export const CelDualViewEditor: React.FC<CelDualViewEditorProps> = ({
  label = 'CEL Expression',
  value,
  expectedKind = 'bool',
  onChange,
  sourceDocRef,
  onChangeSourceDocRef,
  knowledgeDocs,
  availableFields = [
    'draft.refund_amount',
    'draft.discount_rate',
    'draft.total_qty',
    'draft.total_amount',
    'steps.fetch_order.balance',
    'output.refundable_balance',
  ],
  bridge = fdeCliV2Bridge,
  debounceMs = 300,
  initialTestCases,
  testId = 'cel-dual-view-editor',
}) => {
  const analysis = useMemo(() => analyzeCelExpression(value), [value]);
  const isCodeMaster = analysis.mode === 'code_master';

  const [compileStatus, setCompileStatus] = useState<{
    state: 'idle' | 'compiling' | 'ok' | 'error' | 'unavailable';
    report?: EvalCELReport;
    message?: string;
  }>({ state: 'idle' });

  const [testCases, setTestCases] = useState<CelBoundaryTestCase[]>(
    () => initialTestCases ?? DEFAULT_TEST_CASES,
  );
  const [caseResults, setCaseResults] = useState<Record<string, CaseRunState>>({});
  const [runningCases, setRunningCases] = useState(false);

  const compileReqSeq = useRef(0);

  // Build Rule KB source_doc_ref options (<doc_id> and <doc_id>#<anchor>)
  const sourceDocOptions = useMemo(() => {
    const opts: Array<{ value: string; label: string; doc: KnowledgeDocSpec }> = [];
    for (const doc of Object.values(knowledgeDocs ?? {})) {
      opts.push({
        value: doc.doc_id,
        label: `${doc.doc_id}${doc.title ? ` — ${doc.title}` : ''}`,
        doc,
      });
      for (const anchor of doc.anchors ?? []) {
        opts.push({
          value: `${doc.doc_id}#${anchor}`,
          label: `${doc.doc_id}#${anchor}${doc.title ? ` (${doc.title})` : ''}`,
          doc,
        });
      }
    }
    return opts;
  }, [knowledgeDocs]);

  const linkedDoc = useMemo(() => {
    if (!sourceDocRef || !knowledgeDocs) return undefined;
    const baseId = sourceDocRef.split('#')[0];
    return knowledgeDocs[baseId];
  }, [sourceDocRef, knowledgeDocs]);

  // Debounced real `fde-cli eval-cel` compilation whenever expression changes
  useEffect(() => {
    const trimmed = value.trim();
    if (!trimmed) {
      setCompileStatus({ state: 'error', message: 'CEL expression cannot be empty' });
      return;
    }

    const reqId = compileReqSeq.current + 1;
    compileReqSeq.current = reqId;
    setCompileStatus({ state: 'compiling' });

    const timer = setTimeout(() => {
      let sampleData: Record<string, unknown> = {};
      if (testCases[0]?.inputJson) {
        try {
          const parsed = JSON.parse(testCases[0].inputJson);
          if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
            sampleData = parsed as Record<string, unknown>;
          }
        } catch {
          sampleData = {};
        }
      }

      void bridge
        .evalCel(trimmed, sampleData, expectedKind)
        .then((report) => {
          if (compileReqSeq.current !== reqId) return;
          if (!report.ok) {
            setCompileStatus({
              state: 'error',
              report,
              message: report.error ?? 'CEL compilation failed',
            });
            return;
          }
          if (
            expectedKind !== 'any' &&
            report.type &&
            report.type !== expectedKind &&
            !(expectedKind === 'bool' && report.type === 'boolean')
          ) {
            setCompileStatus({
              state: 'error',
              report,
              message: `Type mismatch: expected "${expectedKind}", got "${report.type}"`,
            });
            return;
          }
          setCompileStatus({
            state: 'ok',
            report,
            message: `Compiled OK (${report.type ?? expectedKind}) -> ${formatResultValue(report.result)}`,
          });
        })
        .catch((err) => {
          if (compileReqSeq.current !== reqId) return;
          if (err instanceof FdeSidecarUnavailableError) {
            setCompileStatus({
              state: 'unavailable',
              message: 'fde-cli sidecar unavailable in browser preview',
            });
          } else {
            setCompileStatus({
              state: 'error',
              message: err instanceof Error ? err.message : String(err),
            });
          }
        });
    }, debounceMs);

    return () => {
      clearTimeout(timer);
    };
  }, [value, expectedKind, bridge, debounceMs, testCases]);

  const updateVisualRules = (nextConditions: VisualConditionRule[], nextCombinator: '&&' | '||') => {
    if (isCodeMaster) return; // Never silently overwrite advanced hand-written CEL
    onChange(visualConditionsToCel(nextConditions, nextCombinator));
  };

  const addVisualCondition = () => {
    if (isCodeMaster) return;
    const nextCond: VisualConditionRule = {
      id: `cond_${analysis.conditions.length + 1}`,
      field: availableFields[0] ?? 'draft.refund_amount',
      op: '<=',
      value: '1000',
      valueType: 'number',
    };
    updateVisualRules([...analysis.conditions, nextCond], analysis.combinator);
  };

  const updateConditionRow = (idx: number, patch: Partial<VisualConditionRule>) => {
    if (isCodeMaster) return;
    const next = analysis.conditions.map((c, i) => (i === idx ? { ...c, ...patch } : c));
    updateVisualRules(next, analysis.combinator);
  };

  const removeConditionRow = (idx: number) => {
    if (isCodeMaster) return;
    const next = analysis.conditions.filter((_, i) => i !== idx);
    updateVisualRules(next, analysis.combinator);
  };

  const handleExplicitResetToVisual = () => {
    const starter: VisualConditionRule[] = [
      {
        id: 'reset_1',
        field: availableFields[0] ?? 'draft.refund_amount',
        op: '<=',
        value: '1000',
        valueType: 'number',
      },
    ];
    onChange(visualConditionsToCel(starter, '&&'));
  };

  const runBoundaryTestCases = async () => {
    setRunningCases(true);
    const nextResults: Record<string, CaseRunState> = {};

    for (const tc of testCases) {
      let data: Record<string, unknown>;
      try {
        const parsed = JSON.parse(tc.inputJson);
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
          nextResults[tc.id] = { status: 'error', error: 'Input JSON must be an object' };
          continue;
        }
        data = parsed as Record<string, unknown>;
      } catch (err) {
        nextResults[tc.id] = {
          status: 'error',
          error: `Invalid JSON: ${err instanceof Error ? err.message : String(err)}`,
        };
        continue;
      }

      try {
        const report = await bridge.evalCel(value.trim(), data, expectedKind);
        if (!report.ok) {
          nextResults[tc.id] = {
            status: 'error',
            error: report.error ?? 'eval-cel failed',
          };
          continue;
        }
        const actualStr = formatResultValue(report.result);
        const expectedTrimmed = tc.expected?.trim();
        const passed = !expectedTrimmed || actualStr === expectedTrimmed;
        nextResults[tc.id] = {
          status: passed ? 'pass' : 'fail',
          actual: report.result,
          type: report.type,
        };
      } catch (err) {
        nextResults[tc.id] = {
          status: 'error',
          error: err instanceof Error ? err.message : String(err),
        };
      }
    }

    setCaseResults(nextResults);
    setRunningCases(false);
  };

  const addTestCase = () => {
    const id = `case_${testCases.length + 1}`;
    setTestCases((prev) => [
      ...prev,
      {
        id,
        name: `Boundary Case ${prev.length + 1}`,
        inputJson: '{}',
        expected: expectedKind === 'bool' ? 'true' : '',
      },
    ]);
  };

  const fieldDatalistId = `${testId}-fields-list`;

  return (
    <div
      className="sub-card"
      data-testid={testId}
      data-cel-mode={isCodeMaster ? 'code_master' : 'visual_synced'}
    >
      <div className="inline-header">
        <div className="button-strip">
          <strong>{label}</strong>
          <span className="pill pill-info">expected: {expectedKind}</span>
          {isCodeMaster ? (
            <span className="pill pill-warn" data-testid={`${testId}-mode-badge`}>
              Advanced Code Master Mode
            </span>
          ) : (
            <span className="pill pill-ok" data-testid={`${testId}-mode-badge`}>
              Visual ↔ cel-go Synced
            </span>
          )}
        </div>

        {/* Debounced Compile Status Pill */}
        <span
          className={`pill ${
            compileStatus.state === 'ok'
              ? 'pill-ok'
              : compileStatus.state === 'error'
                ? 'pill-danger'
                : 'pill-warn'
          }`}
          data-testid={`${testId}-compile-status`}
        >
          {compileStatus.state === 'compiling'
            ? 'Compiling cel-go...'
            : compileStatus.message ?? 'Idle'}
        </span>
      </div>

      {/* Optional Rule KB source_doc_ref Picker */}
      {onChangeSourceDocRef && (
        <div className="bound-box" style={{ marginBottom: 10 }}>
          <div className="form-grid-2">
            <label>
              <span>Rule KB Citation (source_doc_ref)</span>
              <select
                aria-label="Rule KB Source Doc Ref"
                value={sourceDocRef ?? ''}
                onChange={(e) => onChangeSourceDocRef(e.target.value)}
                data-testid={`${testId}-source-doc-select`}
              >
                <option value="">(None — no Rule KB citation)</option>
                {sourceDocOptions.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
                {sourceDocRef && !sourceDocOptions.some((o) => o.value === sourceDocRef) && (
                  <option value={sourceDocRef}>{sourceDocRef} (custom)</option>
                )}
              </select>
            </label>
            <div className="align-bottom small">
              {linkedDoc ? (
                <div>
                  <span className="pill pill-info">{linkedDoc.title || linkedDoc.doc_id}</span>{' '}
                  <span className="muted">
                    rev {linkedDoc.base_revision ?? 1} · perms:{' '}
                    {(linkedDoc.required_permissions.keys ?? []).join(', ') || 'none'}
                  </span>
                </div>
              ) : (
                <span className="muted">
                  Link a <code>knowledge/*.md</code> section so runtime guardrail alerts cite policy text.
                </span>
              )}
            </div>
          </div>
        </div>
      )}

      {/* Dual View: Left Visual Builder | Right cel-go Code Editor */}
      <div className="dual-view-grid">
        {/* Left: Visual Condition Blocks (80%) or Code Master Lock Notice (20%) */}
        <div className="bound-box">
          {isCodeMaster ? (
            <div data-testid={`${testId}-code-master-notice`}>
              <div className="notice-warn">
                <strong>Advanced Code Master Mode Active</strong>
                <div className="small" style={{ marginTop: 4 }}>
                  Detected advanced CEL constructs:{' '}
                  <code>{analysis.advancedFeatures.join(', ')}</code>. Visual blocks are locked so
                  your hand-written <code>cel-go</code> expression is never silently overwritten.
                </div>
              </div>
              <button
                type="button"
                className="btn-sm btn-secondary"
                onClick={handleExplicitResetToVisual}
                data-testid={`${testId}-reset-visual-btn`}
              >
                Reset to Visual Builder
              </button>
            </div>
          ) : (
            <div data-testid={`${testId}-visual-builder`}>
              <div className="inline-header">
                <span className="small">
                  <strong>Visual Condition Blocks</strong>
                </span>
                <div className="button-strip">
                  <select
                    aria-label="Condition Combinator"
                    style={{ width: 110 }}
                    value={analysis.combinator}
                    onChange={(e) =>
                      updateVisualRules(analysis.conditions, e.target.value as '&&' | '||')
                    }
                    data-testid={`${testId}-combinator`}
                  >
                    <option value="&&">ALL (&amp;&amp;)</option>
                    <option value="||">ANY (||)</option>
                  </select>
                  <button
                    type="button"
                    className="btn-sm"
                    onClick={addVisualCondition}
                    data-testid={`${testId}-add-condition-btn`}
                  >
                    + Condition
                  </button>
                </div>
              </div>

              <datalist id={fieldDatalistId}>
                {availableFields.map((f) => (
                  <option key={f} value={f} />
                ))}
              </datalist>

              <div className="condition-list">
                {analysis.conditions.length === 0 && (
                  <div className="muted small">Always true. Click + Condition to add a rule.</div>
                )}
                {analysis.conditions.map((cond, idx) => (
                  <div key={cond.id} className="condition-row" data-testid={`${testId}-cond-${idx}`}>
                    <input
                      type="text"
                      className="mono"
                      list={fieldDatalistId}
                      aria-label={`Condition ${idx + 1} Field`}
                      value={cond.field}
                      onChange={(e) => updateConditionRow(idx, { field: e.target.value })}
                    />
                    <select
                      aria-label={`Condition ${idx + 1} Operator`}
                      value={cond.op}
                      onChange={(e) =>
                        updateConditionRow(idx, { op: e.target.value as ConditionOp })
                      }
                    >
                      {CONDITION_OPS.map((op) => (
                        <option key={op} value={op}>
                          {op}
                        </option>
                      ))}
                    </select>
                    <input
                      type="text"
                      className="mono"
                      aria-label={`Condition ${idx + 1} Value`}
                      value={cond.value}
                      onChange={(e) => updateConditionRow(idx, { value: e.target.value })}
                    />
                    <select
                      aria-label={`Condition ${idx + 1} Type`}
                      value={cond.valueType}
                      onChange={(e) =>
                        updateConditionRow(idx, {
                          valueType: e.target.value as VisualConditionRule['valueType'],
                        })
                      }
                    >
                      <option value="number">number</option>
                      <option value="string">string</option>
                      <option value="boolean">bool</option>
                    </select>
                    <button
                      type="button"
                      className="btn-sm btn-danger-ghost"
                      aria-label={`Remove condition ${idx + 1}`}
                      onClick={() => removeConditionRow(idx)}
                    >
                      ×
                    </button>
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>

        {/* Right: cel-go Source Code Editor */}
        <div className="bound-box">
          <label>
            <span>
              <strong>cel-go Expression (Source of Truth)</strong>
            </span>
            <textarea
              rows={4}
              className="mono code-area"
              aria-label={`${label} cel-go code`}
              data-testid={`${testId}-code-input`}
              value={value}
              onChange={(e) => onChange(e.target.value)}
              placeholder='draft.refund_amount <= 1000 && draft.status == "open"'
            />
          </label>
          {compileStatus.state === 'error' && compileStatus.message && (
            <div className="inline-error top-gap" role="alert">
              {compileStatus.message}
            </div>
          )}
        </div>
      </div>

      {/* Multi-Case Boundary Test Table */}
      <div className="bound-box top-gap" data-testid={`${testId}-boundary-table`}>
        <div className="inline-header">
          <strong className="small">Boundary Test Cases (fde-cli eval-cel)</strong>
          <div className="button-strip">
            <button type="button" className="btn-sm btn-secondary" onClick={addTestCase}>
              + Add Case
            </button>
            <button
              type="button"
              className="btn-sm"
              disabled={runningCases}
              onClick={() => void runBoundaryTestCases()}
              data-testid={`${testId}-run-cases-btn`}
            >
              {runningCases ? 'Running...' : 'Run Boundary Cases'}
            </button>
          </div>
        </div>

        <div className="pipeline-list">
          {testCases.map((tc, idx) => {
            const res = caseResults[tc.id];
            return (
              <div
                key={tc.id}
                className="form-grid-4"
                style={{ gridTemplateColumns: '1fr 2fr 0.8fr 1fr', alignItems: 'center' }}
                data-testid={`${testId}-case-${idx}`}
              >
                <input
                  type="text"
                  aria-label={`Test case ${idx + 1} name`}
                  value={tc.name}
                  onChange={(e) =>
                    setTestCases((prev) =>
                      prev.map((c) => (c.id === tc.id ? { ...c, name: e.target.value } : c)),
                    )
                  }
                />
                <input
                  type="text"
                  className="mono"
                  aria-label={`Test case ${idx + 1} input JSON`}
                  value={tc.inputJson}
                  onChange={(e) =>
                    setTestCases((prev) =>
                      prev.map((c) => (c.id === tc.id ? { ...c, inputJson: e.target.value } : c)),
                    )
                  }
                />
                <input
                  type="text"
                  className="mono"
                  aria-label={`Test case ${idx + 1} expected`}
                  placeholder="expected"
                  value={tc.expected ?? ''}
                  onChange={(e) =>
                    setTestCases((prev) =>
                      prev.map((c) => (c.id === tc.id ? { ...c, expected: e.target.value } : c)),
                    )
                  }
                />
                <div className="small" data-testid={`${testId}-case-result-${idx}`}>
                  {!res || res.status === 'idle' ? (
                    <span className="muted">Not run</span>
                  ) : res.status === 'pass' ? (
                    <span className="pill pill-ok">
                      PASS ({formatResultValue(res.actual)})
                    </span>
                  ) : res.status === 'fail' ? (
                    <span className="pill pill-danger">
                      FAIL (got {formatResultValue(res.actual)})
                    </span>
                  ) : (
                    <span className="pill pill-danger">ERR: {res.error}</span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
};
