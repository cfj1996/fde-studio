import React, { useState } from 'react';
import type { BusinessPack, ValidationResult } from '../types/studio';
import { fdeCliBridge } from '../ipc/fdeCliBridge';
import { buildGitPackFiles } from '../utils/yamlSerializer';

interface AiDraftDrawerProps {
  open: boolean;
  pack: BusinessPack;
  onClose: () => void;
  onApplyDraft: (nextPack: BusinessPack) => void;
}

type DraftPreset = 'valid' | 'unsafe_loop';

function buildDraftPackFromPrompt(
  basePack: BusinessPack,
  requirements: string,
  preset: DraftPreset,
): BusinessPack {
  const isUnsafe = preset === 'unsafe_loop' || requirements.toLowerCase().includes('unsafe');
  const nextPack: BusinessPack = structuredClone(basePack);

  nextPack.capability.description = `AI-drafted from local BYO-Key prompt: ${requirements.trim() || 'OpenAPI replenishment spec'}`;

  if (isUnsafe) {
    // Deliberately produces a pack violating Spec §6.2 (for_each max_items > 50 & raw URL SSRF)
    // to prove the fde-cli validate gate blocks unsafe AI drafts before Apply/Package.
    nextPack.capability.pipeline = [
      ...nextPack.capability.pipeline,
      {
        id: 'ai_draft_unsafe_loop',
        name: 'AI Draft Unbounded Loop (Unsafe)',
        operator: 'for_each',
        connectorId: 'wms-api',
        endpointId: 'list_low_stock',
        dependsOn: ['step_list_low_stock'],
        maxItems: 120,
        concurrency: 9,
        rawUrlOverride: 'http://169.254.169.254/latest/meta-data',
        timeoutMs: 5000,
        isMutation: false,
      },
    ];
  } else {
    nextPack.capability.guardrails = [
      ...nextPack.capability.guardrails.filter((g) => g.id !== 'guard_ai_margin'),
      {
        id: 'guard_ai_margin',
        name: 'AI-Drafted Promo Margin Safety Floor',
        severity: 'hard_block',
        combinator: '&&',
        conditions: [
          {
            id: 'ai_c1',
            field: 'draft.discount_rate',
            op: '>=',
            value: '0.82',
            valueType: 'number',
          },
        ],
        celExpr: 'draft.discount_rate >= 0.82',
        message: 'AI-drafted hard guardrail: discount_rate must be >= 0.82.',
      },
    ];
  }

  return nextPack;
}

export const AiDraftDrawer: React.FC<AiDraftDrawerProps> = ({
  open,
  pack,
  onClose,
  onApplyDraft,
}) => {
  const [provider, setProvider] = useState('openai-compatible');
  const [byoApiKey, setByoApiKey] = useState('');
  const [promptText, setPromptText] = useState(
    'Draft a bounded replenishment pipeline with a 0.82 discount hard guardrail from WMS OpenAPI.',
  );
  const [draftPack, setDraftPack] = useState<BusinessPack | null>(null);
  const [draftYamlPreview, setDraftYamlPreview] = useState<string>('');
  const [validation, setValidation] = useState<ValidationResult | null>(null);
  const [appliedNotice, setAppliedNotice] = useState<string | null>(null);

  if (!open) return null;

  const generateDraft = (preset: DraftPreset) => {
    const candidate = buildDraftPackFromPrompt(pack, promptText, preset);
    const files = buildGitPackFiles(candidate);
    setDraftPack(candidate);
    setDraftYamlPreview(files[`capabilities/${candidate.capability.id}.yaml`] ?? '');
    // Always reset validation whenever a new draft is generated — enforces mandatory validation gate!
    setValidation(null);
    setAppliedNotice(null);
  };

  const handleValidateDraft = async () => {
    if (!draftPack) return;
    const res = await fdeCliBridge.validatePack(draftPack);
    setValidation(res);
  };

  const canApply = Boolean(draftPack && validation && validation.valid);

  const handleApply = () => {
    if (!draftPack || !canApply) return;
    onApplyDraft(draftPack);
    setAppliedNotice('Validated draft applied to Business Pack.');
  };

  return (
    <aside
      className="ai-drawer-backdrop"
      aria-label="Local BYO-Key AI Drafting Assistant"
      data-testid="ai-draft-drawer"
    >
      <div className="ai-drawer">
        <div className="card-header-row">
          <div>
            <h3>Local BYO-Key AI Drafting Assistant</h3>
            <p className="small muted">
              Design-time helper only — API key stays in local memory, never enters Enterprise Hub
              runtime or exported Git packs. Every AI draft MUST pass{' '}
              <code>fde-cli validate</code> before applying.
            </p>
          </div>
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            Close
          </button>
        </div>

        <div className="form-grid-2">
          <label>
            <span>Local LLM Provider</span>
            <select
              aria-label="AI provider"
              value={provider}
              onChange={(e) => setProvider(e.target.value)}
            >
              <option value="openai-compatible">OpenAI-Compatible Endpoint</option>
              <option value="gemini">Google Gemini (BYO Key)</option>
              <option value="anthropic">Anthropic Claude (BYO Key)</option>
              <option value="ollama-local">Local Ollama (Offline)</option>
            </select>
          </label>
          <label>
            <span>BYO API Key (Memory-Only, Never Persisted)</span>
            <input
              type="password"
              aria-label="BYO API key"
              placeholder="sk-... (optional for deterministic local draft preview)"
              value={byoApiKey}
              onChange={(e) => setByoApiKey(e.target.value)}
            />
          </label>
        </div>

        <label className="top-gap">
          <span>OpenAPI Snippet or Business Requirements</span>
          <textarea
            aria-label="OpenAPI or business requirements"
            rows={4}
            value={promptText}
            onChange={(e) => setPromptText(e.target.value)}
          />
        </label>

        <div className="button-strip top-gap">
          <button
            type="button"
            className="btn-primary btn-sm"
            onClick={() => generateDraft('valid')}
          >
            Draft Pipeline / CEL / A2UI YAML
          </button>
          <button
            type="button"
            className="btn-secondary btn-sm"
            onClick={() => generateDraft('unsafe_loop')}
          >
            Draft Unsafe Candidate (Test Gate)
          </button>
        </div>

        {draftPack && (
          <div className="top-gap">
            <div className="inline-header">
              <strong>Generated YAML Draft Preview</strong>
              <span className="pill pill-warn">
                {validation
                  ? validation.valid
                    ? 'fde-cli validate PASSED'
                    : 'fde-cli validate FAILED'
                  : 'Unvalidated Draft — Apply Locked'}
              </span>
            </div>
            <pre className="mono trace-json" data-testid="ai-draft-yaml-preview">
              {draftYamlPreview}
            </pre>

            <div className="button-strip top-gap">
              <button
                type="button"
                className="btn-secondary"
                data-testid="ai-validate-draft-btn"
                onClick={handleValidateDraft}
              >
                Run fde-cli validate on Draft
              </button>
              <button
                type="button"
                className="btn-primary"
                data-testid="ai-apply-draft-btn"
                disabled={!canApply}
                onClick={handleApply}
              >
                Apply Draft to Pack
              </button>
            </div>

            {validation && (
              <div
                className={`top-gap ${validation.valid ? 'notice-ok' : 'notice-danger'}`}
                data-testid="ai-validation-status"
                role="status"
              >
                <strong>
                  {validation.valid
                    ? `Validation passed (${validation.engine}) — Apply unlocked.`
                    : `Validation blocked apply: ${validation.issues.filter((i) => i.severity === 'error').length} error(s) detected.`}
                </strong>
                {validation.issues.length > 0 && (
                  <ul className="issue-list">
                    {validation.issues.map((issue, idx) => (
                      <li key={`${issue.code}-${idx}`}>
                        <code>[{issue.code}]</code>: {issue.message}
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )}

            {appliedNotice && (
              <div className="notice-ok top-gap" role="status">
                {appliedNotice}
              </div>
            )}
          </div>
        )}
      </div>
    </aside>
  );
};
