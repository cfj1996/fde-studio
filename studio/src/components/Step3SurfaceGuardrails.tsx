import React, { useState } from 'react';
import type {
  A2UIComponentBinding,
  BusinessPack,
  CelEvalResult,
  ConditionOp,
  CoreCatalogComponentType,
  DlpRule,
  ExternalIde,
  GuardrailRule,
  VisualConditionRule,
} from '../types/studio';
import { celToVisualConditions, visualConditionsToCel } from '../utils/celSync';
import { fdeCliBridge, type IdeLaunchResponse } from '../ipc/fdeCliBridge';

interface Step3Props {
  pack: BusinessPack;
  onChange: (next: BusinessPack) => void;
}

const CORE_CATALOG: CoreCatalogComponentType[] = [
  'SkuDataTable',
  'FormRenderer',
  'DiffViewer',
  'ApprovalCard',
  'AssetUploader',
  'FloorSlotBoard',
  'MetricKpiCard',
  'StatusTimeline',
  'ActionFooter',
];

const OPS: ConditionOp[] = ['>=', '<=', '>', '<', '==', '!=', 'contains', 'in'];

export const Step3SurfaceGuardrails: React.FC<Step3Props> = ({ pack, onChange }) => {
  const [selectedGuardrailId, setSelectedGuardrailId] = useState<string>(
    pack.capability.guardrails[0]?.id ?? '',
  );
  const [dualViewMode, setDualViewMode] = useState<'split' | 'visual' | 'code'>('split');
  const [syncNotice, setSyncNotice] = useState<string | null>(null);
  const [celTestInput, setCelTestInput] = useState(
    JSON.stringify(
      { draft: { discount_rate: 0.85, total_qty: 120, total_amount: 24500, store_tier: 'flagship' } },
      null,
      2,
    ),
  );
  const [celTestResult, setCelTestResult] = useState<CelEvalResult | null>(null);
  const [ideStatus, setIdeStatus] = useState<IdeLaunchResponse | null>(null);
  const [newCompType, setNewCompType] = useState<CoreCatalogComponentType>('StatusTimeline');

  const activeGuardrail =
    pack.capability.guardrails.find((g) => g.id === selectedGuardrailId) ??
    pack.capability.guardrails[0];

  const updateGuardrail = (id: string, patch: Partial<GuardrailRule>) => {
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        guardrails: pack.capability.guardrails.map((g) => (g.id === id ? { ...g, ...patch } : g)),
      },
    });
  };

  const handleVisualChange = (
    guardrail: GuardrailRule,
    nextConditions: VisualConditionRule[],
    nextCombinator: '&&' | '||' = guardrail.combinator,
  ) => {
    const nextCel = visualConditionsToCel(nextConditions, nextCombinator);
    setSyncNotice(null);
    updateGuardrail(guardrail.id, {
      conditions: nextConditions,
      combinator: nextCombinator,
      celExpr: nextCel,
    });
  };

  const handleCelCodeChange = (guardrail: GuardrailRule, rawCode: string) => {
    const parsed = celToVisualConditions(rawCode);
    if (parsed.synced) {
      setSyncNotice(null);
      updateGuardrail(guardrail.id, {
        celExpr: rawCode,
        combinator: parsed.combinator,
        conditions: parsed.conditions,
      });
    } else {
      setSyncNotice(parsed.reason ?? 'Custom CEL expression active.');
      updateGuardrail(guardrail.id, {
        celExpr: rawCode,
      });
    }
  };

  const runCelEval = async () => {
    if (!activeGuardrail) return;
    try {
      const parsedData = JSON.parse(celTestInput) as Record<string, unknown>;
      const res = await fdeCliBridge.evalCel(activeGuardrail.celExpr, parsedData);
      setCelTestResult(res);
    } catch (err) {
      setCelTestResult({
        ok: false,
        engine: 'local-fallback',
        expr: activeGuardrail.celExpr,
        value: null,
        type: 'error',
        error: `Invalid sample JSON: ${err instanceof Error ? err.message : String(err)}`,
      });
    }
  };

  const addSurfaceComponent = () => {
    const next: A2UIComponentBinding = {
      id: `cmp_${Date.now()}`,
      componentType: newCompType,
      label: `${newCompType} Block`,
      dataPath: newCompType.toLowerCase(),
      readOnlyInApproval: true,
    };
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        surface: {
          ...pack.capability.surface,
          components: [...pack.capability.surface.components, next],
        },
      },
    });
  };

  const removeSurfaceComponent = (id: string) => {
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        surface: {
          ...pack.capability.surface,
          components: pack.capability.surface.components.filter((c) => c.id !== id),
        },
      },
    });
  };

  const addDlpRule = () => {
    const next: DlpRule = {
      id: `dlp_${pack.capability.dlpRules.length + 1}`,
      fieldPath: 'customer.idCard',
      maskType: 'id_card',
      celCondition: 'true',
    };
    onChange({
      ...pack,
      capability: {
        ...pack.capability,
        dlpRules: [...pack.capability.dlpRules, next],
      },
    });
  };

  const handleLaunchIde = async (ide: ExternalIde) => {
    const slot = pack.capability.surface.customWidgetSlot;
    const res = await fdeCliBridge.launchExternalIde({
      ide,
      workspacePath: slot.workspacePath,
      slotId: slot.slotId,
      widgetName: slot.widgetName,
      cspPolicy: slot.cspPolicy,
      maxGzipKb: slot.maxGzipKb,
      sriSha256: slot.sriSha256,
    });
    setIdeStatus(res);
  };

  const slot = pack.capability.surface.customWidgetSlot;

  return (
    <section className="step-panel" aria-label="Step 3: A2UI Surface and Guardrails">
      <div className="panel-header">
        <div>
          <h2>Step 3 · A2UI Core Catalog Surface, CEL Dual View &amp; CustomWidgetSlot</h2>
          <p className="muted">
            Bind fixed React 19 A2UI Core Catalog templates (LLMs only update DataModel), author
            deterministic business hard guardrails in Visual ↔ <code>cel-go</code> Dual View, and
            scaffold isolated <code>CustomWidgetSlot</code> packages in VS Code / Cursor.
          </p>
        </div>
      </div>

      {/* A2UI Core Catalog Template Designer */}
      <div className="card">
        <div className="card-header-row">
          <h3>
            A2UI Core Catalog Surface · <code>{pack.capability.surface.surfaceId}</code> (v
            {pack.capability.surface.surfaceVersion})
          </h3>
          <div className="input-row">
            <select
              aria-label="Add A2UI Core Catalog component"
              value={newCompType}
              onChange={(e) => setNewCompType(e.target.value as CoreCatalogComponentType)}
            >
              {CORE_CATALOG.map((c) => (
                <option key={c} value={c}>
                  {c}
                </option>
              ))}
            </select>
            <button type="button" onClick={addSurfaceComponent}>
              + Add Catalog Block
            </button>
          </div>
        </div>
        <div className="catalog-list">
          {pack.capability.surface.components.map((comp) => (
            <div key={comp.id} className="catalog-item">
              <div>
                <span className="op-badge">{comp.componentType}</span>{' '}
                <strong>{comp.label}</strong> · DataModel: <code>{comp.dataPath}</code>
              </div>
              <button
                type="button"
                className="btn-danger-ghost btn-sm"
                onClick={() => removeSurfaceComponent(comp.id)}
              >
                Remove
              </button>
            </div>
          ))}
        </div>
      </div>

      {/* Visual Condition Builder <-> cel-go Code Dual View */}
      {activeGuardrail && (
        <div className="card" data-testid="cel-dual-view-card">
          <div className="card-header-row">
            <h3>Visual Condition Builder ↔ cel-go Code Dual View</h3>
            <div className="button-strip">
              <select
                aria-label="Select guardrail rule"
                value={activeGuardrail.id}
                onChange={(e) => setSelectedGuardrailId(e.target.value)}
              >
                {pack.capability.guardrails.map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name} ({g.severity})
                  </option>
                ))}
              </select>
              <button
                type="button"
                className={`btn-sm ${dualViewMode === 'split' ? 'btn-primary' : 'btn-secondary'}`}
                onClick={() => setDualViewMode('split')}
              >
                Split Dual View
              </button>
              <button
                type="button"
                className={`btn-sm ${dualViewMode === 'visual' ? 'btn-primary' : 'btn-secondary'}`}
                onClick={() => setDualViewMode('visual')}
              >
                Visual Only
              </button>
              <button
                type="button"
                className={`btn-sm ${dualViewMode === 'code' ? 'btn-primary' : 'btn-secondary'}`}
                onClick={() => setDualViewMode('code')}
              >
                cel-go Code
              </button>
            </div>
          </div>

          <div className={dualViewMode === 'split' ? 'dual-view-grid' : 'single-view-grid'}>
            {/* Visual Condition Builder Pane */}
            {dualViewMode !== 'code' && (
              <div className="sub-card" data-testid="visual-condition-builder">
                <div className="inline-header">
                  <strong>Visual Condition Blocks</strong>
                  <select
                    aria-label="Condition combinator"
                    value={activeGuardrail.combinator}
                    onChange={(e) =>
                      handleVisualChange(
                        activeGuardrail,
                        activeGuardrail.conditions,
                        e.target.value as '&&' | '||',
                      )
                    }
                  >
                    <option value="&&">Match ALL (&amp;&amp;)</option>
                    <option value="||">Match ANY (||)</option>
                  </select>
                </div>

                {syncNotice && (
                  <div className="notice-warn" role="status">
                    {syncNotice}
                  </div>
                )}

                <div className="condition-list">
                  {activeGuardrail.conditions.map((cond, idx) => (
                    <div key={cond.id} className="condition-row">
                      <input
                        type="text"
                        aria-label={`Condition ${idx + 1} field`}
                        value={cond.field}
                        onChange={(e) => {
                          const next = activeGuardrail.conditions.map((c) =>
                            c.id === cond.id ? { ...c, field: e.target.value } : c,
                          );
                          handleVisualChange(activeGuardrail, next);
                        }}
                      />
                      <select
                        aria-label={`Condition ${idx + 1} operator`}
                        value={cond.op}
                        onChange={(e) => {
                          const next = activeGuardrail.conditions.map((c) =>
                            c.id === cond.id ? { ...c, op: e.target.value as ConditionOp } : c,
                          );
                          handleVisualChange(activeGuardrail, next);
                        }}
                      >
                        {OPS.map((op) => (
                          <option key={op} value={op}>
                            {op}
                          </option>
                        ))}
                      </select>
                      <input
                        type="text"
                        aria-label={`Condition ${idx + 1} value`}
                        value={cond.value}
                        onChange={(e) => {
                          const next = activeGuardrail.conditions.map((c) =>
                            c.id === cond.id ? { ...c, value: e.target.value } : c,
                          );
                          handleVisualChange(activeGuardrail, next);
                        }}
                      />
                      <select
                        aria-label={`Condition ${idx + 1} type`}
                        value={cond.valueType}
                        onChange={(e) => {
                          const next = activeGuardrail.conditions.map((c) =>
                            c.id === cond.id
                              ? {
                                  ...c,
                                  valueType: e.target.value as VisualConditionRule['valueType'],
                                }
                              : c,
                          );
                          handleVisualChange(activeGuardrail, next);
                        }}
                      >
                        <option value="number">number</option>
                        <option value="string">string</option>
                        <option value="boolean">boolean</option>
                      </select>
                      <button
                        type="button"
                        className="btn-danger-ghost btn-sm"
                        aria-label={`Remove condition ${idx + 1}`}
                        onClick={() =>
                          handleVisualChange(
                            activeGuardrail,
                            activeGuardrail.conditions.filter((c) => c.id !== cond.id),
                          )
                        }
                      >
                        ×
                      </button>
                    </div>
                  ))}
                </div>
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  onClick={() =>
                    handleVisualChange(activeGuardrail, [
                      ...activeGuardrail.conditions,
                      {
                        id: `c_${Date.now()}`,
                        field: 'draft.margin_pct',
                        op: '>=',
                        value: '0.15',
                        valueType: 'number',
                      },
                    ])
                  }
                >
                  + Add Visual Condition
                </button>
              </div>
            )}

            {/* cel-go Code Pane */}
            {dualViewMode !== 'visual' && (
              <div className="sub-card" data-testid="cel-code-editor">
                <div className="inline-header">
                  <strong>cel-go Expression (Static Compiled)</strong>
                  <span className="pill pill-info">Non-Turing · Zero I/O</span>
                </div>
                <textarea
                  aria-label="cel-go expression code"
                  className="mono code-area"
                  rows={3}
                  value={activeGuardrail.celExpr}
                  onChange={(e) => handleCelCodeChange(activeGuardrail, e.target.value)}
                />
                <label className="small">
                  <span>Sample Context JSON for Local `fde-cli eval-cel`</span>
                  <textarea
                    aria-label="Sample CEL test context JSON"
                    className="mono code-area"
                    rows={3}
                    value={celTestInput}
                    onChange={(e) => setCelTestInput(e.target.value)}
                  />
                </label>
                <div className="inline-header">
                  <button type="button" className="btn-secondary btn-sm" onClick={runCelEval}>
                    Evaluate via fde-cli eval-cel
                  </button>
                  {celTestResult && (
                    <span
                      className={`pill ${celTestResult.ok ? 'pill-ok' : 'pill-danger'}`}
                      data-testid="cel-eval-result"
                    >
                      {celTestResult.ok
                        ? `Result: ${String(celTestResult.value)} (${celTestResult.type})`
                        : `Error: ${celTestResult.error}`}
                    </span>
                  )}
                </div>
              </div>
            )}
          </div>

          {/* Approval Routing + DLP Rules */}
          <div className="form-grid-2 top-gap">
            <label>
              <span>Approval Routing CEL Expression</span>
              <input
                type="text"
                className="mono"
                aria-label="Approval routing CEL expression"
                value={pack.capability.approvalRouteExpr}
                onChange={(e) =>
                  onChange({
                    ...pack,
                    capability: { ...pack.capability, approvalRouteExpr: e.target.value },
                  })
                }
              />
            </label>
            <div>
              <div className="inline-header">
                <strong>DLP Masking Rules ({pack.capability.dlpRules.length})</strong>
                <button type="button" className="btn-secondary btn-sm" onClick={addDlpRule}>
                  + Add DLP Rule
                </button>
              </div>
              <div className="dlp-list">
                {pack.capability.dlpRules.map((rule) => (
                  <div key={rule.id} className="small">
                    <code>{rule.fieldPath}</code> → <span className="pill">{rule.maskType}</span>
                  </div>
                ))}
              </div>
            </div>
          </div>
        </div>
      )}

      {/* CustomWidgetSlot Scaffold Generator + External IDE Launcher */}
      <div className="card" data-testid="custom-widget-slot-card">
        <div className="card-header-row">
          <h3>CustomWidgetSlot Scaffold &amp; External IDE Launcher</h3>
          <span className="pill pill-info">
            CSP connect-src &apos;none&apos; · SRI SHA-256 · &lt;= 300KB · ErrorBoundary
          </span>
        </div>
        <p className="small muted">
          FDE Studio intentionally does NOT embed a heavy code editor (Spec §7.1 #3). Generate a
          sandboxed React 19 widget scaffold and launch your local VS Code or Cursor directly.
        </p>
        <div className="form-grid-3">
          <label>
            <span>Slot ID</span>
            <input
              type="text"
              value={slot.slotId}
              onChange={(e) =>
                onChange({
                  ...pack,
                  capability: {
                    ...pack.capability,
                    surface: {
                      ...pack.capability.surface,
                      customWidgetSlot: { ...slot, slotId: e.target.value },
                    },
                  },
                })
              }
            />
          </label>
          <label>
            <span>Widget Component Name</span>
            <input
              type="text"
              value={slot.widgetName}
              onChange={(e) =>
                onChange({
                  ...pack,
                  capability: {
                    ...pack.capability,
                    surface: {
                      ...pack.capability.surface,
                      customWidgetSlot: { ...slot, widgetName: e.target.value },
                    },
                  },
                })
              }
            />
          </label>
          <label>
            <span>Gzip Budget (KB, max 300)</span>
            <input
              type="number"
              aria-label="Widget gzip budget KB"
              value={slot.maxGzipKb}
              onChange={(e) =>
                onChange({
                  ...pack,
                  capability: {
                    ...pack.capability,
                    surface: {
                      ...pack.capability.surface,
                      customWidgetSlot: { ...slot, maxGzipKb: Number(e.target.value) },
                    },
                  },
                })
              }
            />
          </label>
        </div>
        <div className="button-strip top-gap">
          <button type="button" onClick={() => handleLaunchIde('code')}>
            Generate Scaffold &amp; Open in VS Code (code)
          </button>
          <button
            type="button"
            className="btn-secondary"
            onClick={() => handleLaunchIde('cursor')}
          >
            Generate Scaffold &amp; Open in Cursor
          </button>
        </div>
        {ideStatus && (
          <div className="notice-ok top-gap" data-testid="ide-launch-status" role="status">
            <strong>{ideStatus.ide}</strong>: {ideStatus.message} (Files:{' '}
            <code>{ideStatus.filesWritten.join(', ')}</code>)
          </div>
        )}
      </div>
    </section>
  );
};
