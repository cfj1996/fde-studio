import React, { useMemo, useState } from 'react';
import type {
  A2UISurface,
  BusinessPack,
  Capability,
  GuardrailRule,
  KnowledgeDocSpec,
  PackDepsLock,
} from '../../types/packContract';
import { fdeCliV2Bridge, type FdeCliV2Bridge } from '../../ipc/fdeCliBridge';
import type { ImportedConnectorEndpoints } from '../../utils/openapiImporter';
import { PermissionsKnowledgeTab } from './PermissionsKnowledgeTab';
import { NestedPipelineEditor } from './NestedPipelineEditor';
import { CelDualViewEditor } from './CelDualViewEditor';
import {
  A2UITemplateEditor,
  ENTERPRISE_SURFACE_PRESETS,
} from '../surface/A2UITemplateEditor';
import { CustomWidgetPanel } from '../surface/CustomWidgetPanel';

export type L2EditorStep = 1 | 2 | 3;

export interface CapabilityNodeEditorProps {
  pack: BusinessPack;
  capabilityId: string;
  packDir?: string;
  packDepsLock?: PackDepsLock;
  initialStep?: L2EditorStep;
  activeStep?: L2EditorStep;
  onStepChange?: (step: L2EditorStep) => void;
  onChangePack: (nextPack: BusinessPack) => void;
  onBackToGraph?: () => void;
  onOpenSimulator?: () => void;
  onSyncKnowledgeFromHub?: () => void | Promise<void>;
  syncingHub?: boolean;
  bridge?: Pick<
    FdeCliV2Bridge,
    'evalCel' | 'launchExternalIde' | 'buildCustomWidget' | 'watchWidgetDir'
  >;
}

function createFallbackSurface(capabilityId: string, capability: Capability): A2UISurface {
  const surfaceId = capability.surface_id || `${capabilityId.replace(/[^a-zA-Z0-9_]/g, '_')}_surface`;
  const defaultActionId = capability.atomic_actions?.[0]?.id ?? '';
  return {
    id: surfaceId,
    version: '1.0.0',
    title: `${capability.name || capabilityId} Workbench`,
    catalog: 'fde-core-v1',
    root: ENTERPRISE_SURFACE_PRESETS[0].buildRoot(),
    actions: defaultActionId ? ENTERPRISE_SURFACE_PRESETS[0].buildActions(defaultActionId) : [],
  };
}

export const CapabilityNodeEditor: React.FC<CapabilityNodeEditorProps> = ({
  pack,
  capabilityId,
  packDir = './pack',
  packDepsLock,
  initialStep = 1,
  activeStep,
  onStepChange,
  onChangePack,
  onBackToGraph,
  onOpenSimulator,
  onSyncKnowledgeFromHub,
  syncingHub = false,
  bridge = fdeCliV2Bridge,
}) => {
  const [internalStep, setInternalStep] = useState<L2EditorStep>(initialStep);
  const currentStep = activeStep ?? internalStep;

  const setStep = (next: L2EditorStep) => {
    if (activeStep === undefined) {
      setInternalStep(next);
    }
    onStepChange?.(next);
  };

  const capability = pack.capabilities[capabilityId];

  const resolvedSurfaceId = useMemo(() => {
    if (!capability) return '';
    return capability.surface_id || `${capabilityId.replace(/[^a-zA-Z0-9_]/g, '_')}_surface`;
  }, [capability, capabilityId]);

  const activeSurface = useMemo<A2UISurface>(() => {
    if (!capability) {
      return {
        id: 'empty_surface',
        version: '1.0.0',
        title: 'Surface',
        root: ENTERPRISE_SURFACE_PRESETS[0].buildRoot(),
      };
    }
    const existing = resolvedSurfaceId ? pack.surfaces?.[resolvedSurfaceId] : undefined;
    return existing ?? createFallbackSurface(capabilityId, capability);
  }, [capability, capabilityId, pack.surfaces, resolvedSurfaceId]);

  const availableCelFields = useMemo(() => {
    const fields = new Set<string>([
      'draft.refund_amount',
      'draft.discount_rate',
      'draft.total_qty',
      'draft.total_amount',
      'draft.status',
    ]);
    if (capability?.query_pipeline?.output) {
      for (const k of Object.keys(capability.query_pipeline.output)) {
        fields.add(`output.${k}`);
      }
    }
    for (const act of capability?.atomic_actions ?? []) {
      if (act.target_path) fields.add(act.target_path);
    }
    return Array.from(fields).sort();
  }, [capability]);

  if (!capability) {
    return (
      <div className="card" data-testid="capability-node-editor-empty">
        <h3>Capability Not Found</h3>
        <p className="muted small">
          Capability <code>{capabilityId}</code> does not exist in pack{' '}
          <code>{pack.manifest.id}</code>.
        </p>
        {onBackToGraph && (
          <button type="button" className="btn-sm btn-secondary" onClick={onBackToGraph}>
            ← Back to L1 Topology Graph
          </button>
        )}
      </div>
    );
  }

  const updateCapability = (nextCap: Capability) => {
    onChangePack({
      ...pack,
      capabilities: {
        ...pack.capabilities,
        [capabilityId]: { ...nextCap, id: nextCap.id || capabilityId },
      },
    });
  };

  const updateKnowledgeDocs = (nextDocs: Record<string, KnowledgeDocSpec>) => {
    onChangePack({
      ...pack,
      knowledge_docs: nextDocs,
    });
  };

  const updateSurface = (nextSurface: A2UISurface) => {
    const sid = nextSurface.id || resolvedSurfaceId;
    onChangePack({
      ...pack,
      capabilities: {
        ...pack.capabilities,
        [capabilityId]: {
          ...capability,
          surface_id: sid,
        },
      },
      surfaces: {
        ...(pack.surfaces ?? {}),
        [sid]: { ...nextSurface, id: sid },
      },
    });
  };

  const handleImportOpenApiEndpoints = (
    connectorId: string,
    imported: ImportedConnectorEndpoints,
  ) => {
    const existingConnector = pack.connectors?.[connectorId];
    if (!existingConnector) {
      onChangePack({
        ...pack,
        connector_refs: Array.from(new Set([...(pack.connector_refs ?? []), connectorId])),
        connectors: {
          ...(pack.connectors ?? {}),
          [connectorId]: {
            id: connectorId,
            name: imported.title,
            env: 'dev',
            base_url: imported.suggestedBaseUrl ?? 'https://api.dev.internal',
            auth_mode: 'hub_signed_header',
            endpoints: imported.endpoints,
          },
        },
      });
      return;
    }
    onChangePack({
      ...pack,
      connectors: {
        ...(pack.connectors ?? {}),
        [connectorId]: {
          ...existingConnector,
          endpoints: {
            ...existingConnector.endpoints,
            ...imported.endpoints,
          },
        },
      },
    });
  };

  // Guardrails CRUD
  const guardrails = capability.guardrails ?? [];

  const addGuardrail = () => {
    const nextRule: GuardrailRule = {
      id: `guard_${guardrails.length + 1}`,
      expr: 'draft.refund_amount <= 1000',
      message: 'Value violates deterministic business policy guardrail.',
      source_doc_ref: Object.keys(pack.knowledge_docs ?? {})[0] ?? '',
    };
    updateCapability({
      ...capability,
      guardrails: [...guardrails, nextRule],
    });
  };

  const updateGuardrail = (idx: number, patch: Partial<GuardrailRule>) => {
    updateCapability({
      ...capability,
      guardrails: guardrails.map((g, i) => (i === idx ? { ...g, ...patch } : g)),
    });
  };

  const removeGuardrail = (idx: number) => {
    updateCapability({
      ...capability,
      guardrails: guardrails.filter((_, i) => i !== idx),
    });
  };

  // Step completion indicators
  const step1Done =
    (capability.required_permissions?.keys?.length ?? 0) > 0 &&
    Object.values(pack.knowledge_docs ?? {}).every(
      (doc) => (doc.required_permissions?.keys?.length ?? 0) > 0,
    );
  const step2Done = (capability.query_pipeline?.steps?.length ?? 0) > 0;
  const step3Done = Boolean(activeSurface.root && (guardrails.length > 0 || capability.approval_route_expr));

  return (
    <div className="step-panel" data-testid="capability-node-editor">
      {/* L2 Capability Header */}
      <div className="card">
        <div className="card-header-row" style={{ marginBottom: 0 }}>
          <div>
            <div className="button-strip">
              {onBackToGraph && (
                <button
                  type="button"
                  className="btn-sm btn-secondary"
                  onClick={onBackToGraph}
                  data-testid="l2-back-to-graph-btn"
                >
                  ← L1 Graph
                </button>
              )}
              <span className="pill pill-info mono">L2 Capability Node</span>
              <strong style={{ fontSize: 16 }}>
                {capability.name || capabilityId}{' '}
                <span className="muted mono small">({capabilityId})</span>
              </strong>
            </div>
            {capability.description && (
              <div className="muted small" style={{ marginTop: 4 }}>
                {capability.description}
              </div>
            )}
          </div>
          {onOpenSimulator && (
            <button
              type="button"
              className="btn-sm"
              onClick={onOpenSimulator}
              data-testid="l2-open-simulator-btn"
            >
              Run in Local Simulator →
            </button>
          )}
        </div>
      </div>

      {/* L2 3-Step Refinement Bar */}
      <div
        className="stepper-nav"
        style={{ gridTemplateColumns: 'repeat(3, 1fr)', borderRadius: 8 }}
        role="tablist"
        aria-label="L2 Capability Editor Steps"
      >
        <button
          type="button"
          role="tab"
          aria-selected={currentStep === 1}
          className={`stepper-btn ${currentStep === 1 ? 'active' : ''}`}
          onClick={() => setStep(1)}
          data-testid="l2-step-1-btn"
        >
          <span>
            {step1Done ? '✓ ' : '○ '}1. Permissions, Entities &amp; Rule KB
          </span>
          <span className="muted small">
            Federated keys, handoff edges &amp; knowledge/*.md
          </span>
        </button>

        <button
          type="button"
          role="tab"
          aria-selected={currentStep === 2}
          className={`stepper-btn ${currentStep === 2 ? 'active' : ''}`}
          onClick={() => setStep(2)}
          data-testid="l2-step-2-btn"
        >
          <span>
            {step2Done ? '✓ ' : '○ '}2. 6-Op Pipeline, Atomic Actions &amp; Single Write
          </span>
          <span className="muted small">
            Nested StepSpec blocks, live YAML &amp; save_endpoint
          </span>
        </button>

        <button
          type="button"
          role="tab"
          aria-selected={currentStep === 3}
          className={`stepper-btn ${currentStep === 3 ? 'active' : ''}`}
          onClick={() => setStep(3)}
          data-testid="l2-step-3-btn"
        >
          <span>
            {step3Done ? '✓ ' : '○ '}3. A2UI Surface, Widget Slot &amp; CEL Guardrails
          </span>
          <span className="muted small">
            Real @fde-studio/ui preview, iframe widget &amp; cel-go rules
          </span>
        </button>
      </div>

      {/* Active Step Body */}
      {currentStep === 1 && (
        <PermissionsKnowledgeTab
          pack={pack}
          capabilityId={capabilityId}
          capability={capability}
          packDepsLock={packDepsLock}
          onChangeCapability={updateCapability}
          onChangeKnowledgeDocs={updateKnowledgeDocs}
          onSyncKnowledgeFromHub={onSyncKnowledgeFromHub}
          onImportOpenApiEndpoints={handleImportOpenApiEndpoints}
          syncingHub={syncingHub}
        />
      )}

      {currentStep === 2 && (
        <NestedPipelineEditor
          pack={pack}
          capabilityId={capabilityId}
          capability={capability}
          packDepsLock={packDepsLock}
          onChangeCapability={updateCapability}
        />
      )}

      {currentStep === 3 && (
        <div className="step-panel" data-testid="l2-step-3-panel">
          {/* 3A: A2UI Fixed Surface Template Builder */}
          <A2UITemplateEditor
            pack={pack}
            capabilityId={capabilityId}
            capability={capability}
            surface={activeSurface}
            onChangeSurface={updateSurface}
            onChangeCapability={updateCapability}
          />

          {/* 3B: CustomWidgetSlot External IDE & Precompile */}
          <CustomWidgetPanel
            packId={pack.manifest.id}
            namespace={pack.manifest.namespace}
            packDir={packDir}
            surface={activeSurface}
            onChangeSurface={updateSurface}
            bridge={bridge}
          />

          {/* 3C: Deterministic CEL Business Guardrails */}
          <div className="card" data-testid="cel-guardrails-section">
            <div className="card-header-row">
              <div>
                <h3>Deterministic CEL Guardrails (Visual ↔ cel-go Dual View)</h3>
                <div className="muted small">
                  Must evaluate to <code>bool</code>. Bind each rule to a Rule KB{' '}
                  <code>source_doc_ref</code> so blocked submissions cite policy text.
                </div>
              </div>
              <button
                type="button"
                className="btn-sm"
                onClick={addGuardrail}
                data-testid="add-guardrail-btn"
              >
                + Add Guardrail
              </button>
            </div>

            <div className="pipeline-list">
              {guardrails.length === 0 && (
                <div className="muted small">
                  No CEL guardrails declared yet. Click + Add Guardrail to define hard business red
                  lines.
                </div>
              )}
              {guardrails.map((rule, idx) => (
                <div key={rule.id || `guard_${idx}`} className="sub-card">
                  <div className="form-grid-3" style={{ marginBottom: 10 }}>
                    <label>
                      <span>Guardrail Rule ID</span>
                      <input
                        type="text"
                        className="mono"
                        aria-label={`Guardrail ${idx + 1} ID`}
                        value={rule.id}
                        onChange={(e) => updateGuardrail(idx, { id: e.target.value.trim() })}
                      />
                    </label>
                    <label>
                      <span>User-Facing Block Message</span>
                      <input
                        type="text"
                        aria-label={`Guardrail ${idx + 1} Message`}
                        value={rule.message}
                        onChange={(e) => updateGuardrail(idx, { message: e.target.value })}
                      />
                    </label>
                    <div className="align-bottom">
                      <button
                        type="button"
                        className="btn-sm btn-danger-ghost"
                        onClick={() => removeGuardrail(idx)}
                      >
                        Remove Guardrail
                      </button>
                    </div>
                  </div>

                  <CelDualViewEditor
                    label={`Guardrail: ${rule.id || `#${idx + 1}`}`}
                    value={rule.expr}
                    expectedKind="bool"
                    onChange={(nextExpr) => updateGuardrail(idx, { expr: nextExpr })}
                    sourceDocRef={rule.source_doc_ref}
                    onChangeSourceDocRef={(nextRef) =>
                      updateGuardrail(idx, { source_doc_ref: nextRef || undefined })
                    }
                    knowledgeDocs={pack.knowledge_docs}
                    availableFields={availableCelFields}
                    bridge={bridge}
                    testId={`guardrail-cel-${idx}`}
                  />
                </div>
              ))}
            </div>
          </div>

          {/* 3D: Approval Route Expression */}
          <div className="card" data-testid="approval-route-section">
            <div className="card-header-row">
              <div>
                <h3>Approval Route Expression (approval_route_expr)</h3>
                <div className="muted small">
                  Deterministic <code>cel-go</code> expression returning a <code>string</code>{' '}
                  approver route key (e.g. <code>FINANCE_APPROVER</code> vs <code>SELF_CONFIRM</code>).
                </div>
              </div>
            </div>

            <CelDualViewEditor
              label="Approval Route"
              value={
                capability.approval_route_expr ||
                'draft.refund_amount > 500 ? "FINANCE_APPROVER" : "SELF_CONFIRM"'
              }
              expectedKind="string"
              onChange={(nextExpr) =>
                updateCapability({
                  ...capability,
                  approval_route_expr: nextExpr,
                })
              }
              availableFields={availableCelFields}
              bridge={bridge}
              initialTestCases={[
                {
                  id: 'route_low',
                  name: 'Below Threshold (¥120)',
                  inputJson: JSON.stringify({ draft: { refund_amount: 120 } }),
                  expected: 'SELF_CONFIRM',
                },
                {
                  id: 'route_high',
                  name: 'Above Threshold (¥600)',
                  inputJson: JSON.stringify({ draft: { refund_amount: 600 } }),
                  expected: 'FINANCE_APPROVER',
                },
              ]}
              testId="approval-route-cel"
            />
          </div>
        </div>
      )}
    </div>
  );
};
