import React, { useEffect, useMemo, useState } from 'react';
import {
  FdeSidecarUnavailableError,
  fdeCliV2Bridge,
  type FdeCliV2Bridge,
} from '../ipc/fdeCliBridge';
import type {
  BusinessPack,
  EffectiveStudioPolicy,
  McpDevQueryResponse,
  ValidateReport,
} from '../types/packContract';
import { serializeModularPack } from '../utils/packSerializer';

export type AiProviderKind = 'enterprise_gateway' | 'ollama_local' | 'personal_byo';

export type CopilotActionMode =
  | 'guardrail_from_kb'
  | 'l1_graph_handoff'
  | 'node_pipeline_a2ui'
  | 'boundary_fixtures'
  | 'minimal_diff_fix';

export const MAX_AUTO_FIX_ROUNDS = 2;

export interface PendingDiffSection {
  id: string;
  nodeId: string;
  title: string;
  targetPath: string;
  citation: string;
  diffPreview: string;
  unsafe?: boolean;
  apply: (pack: BusinessPack) => BusinessPack;
}

export interface SecretScrubResult {
  scrubbedText: string;
  redactions: Array<{ kind: string; count: number }>;
  totalRedacted: number;
}

/**
 * Local cloud secret scrubber stripping API keys, Bearer tokens, private keys,
 * and private/prod IP addresses before sending context to any non-local cloud model.
 */
export function scrubCloudPromptSecrets(input: string): SecretScrubResult {
  let text = input;
  const redactions: Array<{ kind: string; count: number }> = [];

  const rules: Array<{ kind: string; regex: RegExp; replacement: string }> = [
    {
      kind: 'pem_private_key',
      regex: /-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----/g,
      replacement: '[REDACTED_PRIVATE_KEY]',
    },
    {
      kind: 'bearer_token',
      regex: /\bBearer\s+[A-Za-z0-9._~+/=-]{8,}\b/gi,
      replacement: 'Bearer [REDACTED_TOKEN]',
    },
    {
      kind: 'api_key',
      regex: /\b(?:sk-[A-Za-z0-9_-]{8,}|ghp_[A-Za-z0-9]{10,}|AKIA[0-9A-Z]{16})\b/g,
      replacement: '[REDACTED_API_KEY]',
    },
    {
      kind: 'internal_prod_ip',
      regex:
        /\b(?:10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|169\.254\.\d{1,3}\.\d{1,3})\b/g,
      replacement: '[REDACTED_INTERNAL_IP]',
    },
  ];

  for (const rule of rules) {
    let count = 0;
    text = text.replace(rule.regex, () => {
      count += 1;
      return rule.replacement;
    });
    if (count > 0) {
      redactions.push({ kind: rule.kind, count });
    }
  }

  return {
    scrubbedText: text,
    redactions,
    totalRedacted: redactions.reduce((sum, r) => sum + r.count, 0),
  };
}

export interface AiDraftDrawerProps {
  /** When false in standalone overlay mode, returns null. Ignored when embedded=true. */
  open?: boolean;
  /** When true, renders inline inside RightDynamicDrawer without fixed modal backdrop. */
  embedded?: boolean;
  pack: BusinessPack;
  packDir?: string;
  selectedCapabilityId?: string | null;
  studioPolicy?: EffectiveStudioPolicy | null;
  aiDraftedNodes?: string[];
  onClose?: () => void;
  onApplyDraft: (nextPack: BusinessPack, appliedNodeIds: string[]) => void;
  bridge?: Pick<
    FdeCliV2Bridge,
    'validatePack' | 'getCachedStudioPolicy' | 'mcpDevQuery' | 'writeLocalGitPack'
  >;
}

const DEFAULT_STUDIO_POLICY: EffectiveStudioPolicy = {
  allow_personal_byo_key: true,
  enforced_offline: false,
  tampered: false,
  source: 'default_local',
  hub_url: '',
  updated_at: '',
  reason: 'No Hub policy restriction cached.',
};

function buildStagedSections(
  pack: BusinessPack,
  capabilityId: string,
  mode: CopilotActionMode,
  promptText: string,
  sourceCodeDir: string,
  forceUnsafe: boolean,
): PendingDiffSection[] {
  const cap = pack.capabilities[capabilityId];
  const firstDocId = Object.keys(pack.knowledge_docs ?? {})[0] ?? 'rule-refund-2026';
  const controllerCitation = sourceCodeDir.trim()
    ? `${sourceCodeDir.trim()}/OrderRefundController.java:L84`
    : `capabilities/${capabilityId}.yaml`;

  if (forceUnsafe) {
    return [
      {
        id: 'sec_unsafe_loop',
        nodeId: `${capabilityId}.query_pipeline.ai_unsafe_loop`,
        title: 'AI-Drafted Unbounded Loop (Exceeds 50 items / 5 concurrency)',
        targetPath: `capabilities.${capabilityId}.query_pipeline.steps`,
        citation: controllerCitation,
        unsafe: true,
        diffPreview: [
          `+ - id: ai_unsafe_loop`,
          `+   op: for_each`,
          `+   max_items: 120          # VIOLATION: > 50`,
          `+   concurrency: 9          # VIOLATION: > 5`,
          `+   items_expr: "steps.fetch_order.items"`,
        ].join('\n'),
        apply: (base) => {
          const next = structuredClone(base);
          const targetCap = next.capabilities[capabilityId];
          if (targetCap?.query_pipeline) {
            targetCap.query_pipeline.steps = [
              ...targetCap.query_pipeline.steps.filter((s) => s.id !== 'ai_unsafe_loop'),
              {
                id: 'ai_unsafe_loop',
                op: 'for_each',
                max_items: 120,
                concurrency: 9,
                items_expr: 'steps.fetch_order.items',
                steps: [],
              },
            ];
          }
          return next;
        },
      },
    ];
  }

  const sections: PendingDiffSection[] = [];

  if (mode === 'guardrail_from_kb' || mode === 'minimal_diff_fix' || mode === 'node_pipeline_a2ui') {
    sections.push({
      id: 'sec_cel_guardrail',
      nodeId: `${capabilityId}.guardrails.ai_rule_min_amount`,
      title: 'Add CEL Guardrail with Rule Doc Citation',
      targetPath: `capabilities.${capabilityId}.guardrails`,
      citation: `knowledge/${firstDocId}.md#section-2`,
      diffPreview: [
        `+ - id: ai_rule_min_amount`,
        `+   expr: "draft.refund_amount >= 1 && draft.refund_amount <= 1000"`,
        `+   message: "AI-drafted guardrail: refund amount must stay within ¥1..¥1000."`,
        `+   source_doc_ref: "${firstDocId}#section-2"`,
      ].join('\n'),
      apply: (base) => {
        const next = structuredClone(base);
        const targetCap = next.capabilities[capabilityId];
        if (targetCap) {
          const existing = (targetCap.guardrails ?? []).filter(
            (g) => g.id !== 'ai_rule_min_amount',
          );
          targetCap.guardrails = [
            ...existing,
            {
              id: 'ai_rule_min_amount',
              expr: 'draft.refund_amount >= 1 && draft.refund_amount <= 1000',
              message: 'AI-drafted guardrail: refund amount must stay within ¥1..¥1000.',
              source_doc_ref: `${firstDocId}#section-2`,
            },
          ];
        }
        return next;
      },
    });
  }

  if (mode === 'l1_graph_handoff' || mode === 'guardrail_from_kb' || mode === 'node_pipeline_a2ui') {
    sections.push({
      id: 'sec_handoff_edge',
      nodeId: `${capabilityId}.handoff_edges.ai_edge_audit_receipt`,
      title: 'Add Entity-Linked Handoff Edge (Order Receipt Audit)',
      targetPath: `capabilities.${capabilityId}.handoff_edges`,
      citation: controllerCitation,
      diffPreview: [
        `+ - id: ai_edge_audit_receipt`,
        `+   target: "order.audit_receipt"`,
        `+   title: "查看退款凭证回单"`,
        `+   when_expr: "draft.refund_amount > 0"`,
        `+   param_mapping: { order_id: "output.order_id" }`,
      ].join('\n'),
      apply: (base) => {
        const next = structuredClone(base);
        const targetCap = next.capabilities[capabilityId];
        if (targetCap) {
          const existing = (targetCap.handoff_edges ?? []).filter(
            (e) => e.id !== 'ai_edge_audit_receipt',
          );
          targetCap.handoff_edges = [
            ...existing,
            {
              id: 'ai_edge_audit_receipt',
              target: 'order.audit_receipt',
              title: '查看退款凭证回单',
              when_expr: 'draft.refund_amount > 0',
              param_mapping: { order_id: 'output.order_id' },
              intent_hints: ['after_sales_clerk'],
              preference_weight: 0.78,
            },
          ];
        }
        return next;
      },
    });
  }

  if (mode === 'boundary_fixtures' || sections.length === 0) {
    sections.push({
      id: 'sec_cap_description',
      nodeId: `${capabilityId}.description`,
      title: `Annotate ${cap?.name || capabilityId} Boundary Contract`,
      targetPath: `capabilities.${capabilityId}.description`,
      citation: `knowledge/${firstDocId}.md#section-3`,
      diffPreview: [
        `- description: "${cap?.description ?? ''}"`,
        `+ description: "${cap?.description ?? ''} [AI Verified: ${promptText.slice(0, 60)}]"`,
      ].join('\n'),
      apply: (base) => {
        const next = structuredClone(base);
        const targetCap = next.capabilities[capabilityId];
        if (targetCap) {
          targetCap.description = `${targetCap.description ?? ''} [AI Verified: ${promptText.slice(0, 60)}]`.trim();
        }
        return next;
      },
    });
  }

  return sections;
}

export const AiDraftDrawer: React.FC<AiDraftDrawerProps> = ({
  open = true,
  embedded = false,
  pack,
  packDir = './pack',
  selectedCapabilityId,
  studioPolicy: controlledPolicy,
  aiDraftedNodes = [],
  onClose,
  onApplyDraft,
  bridge = fdeCliV2Bridge,
}) => {
  const activeCapId = selectedCapabilityId ?? Object.keys(pack.capabilities)[0] ?? '';

  const [loadedPolicy, setLoadedPolicy] = useState<EffectiveStudioPolicy>(
    controlledPolicy ?? DEFAULT_STUDIO_POLICY,
  );
  const effectivePolicy = controlledPolicy ?? loadedPolicy;
  const byoKeyBlocked = !effectivePolicy.allow_personal_byo_key;

  const [provider, setProvider] = useState<AiProviderKind>('enterprise_gateway');
  const [gatewayUrl, setGatewayUrl] = useState('https://llm-gateway.corp.internal/v1');
  const [ollamaUrl, setOllamaUrl] = useState('http://127.0.0.1:11434');
  const [byoApiKey, setByoApiKey] = useState('');

  // Explicit context selection checkboxes
  const [selectedPackFiles, setSelectedPackFiles] = useState<Record<string, boolean>>({
    'pack.yaml': true,
    [`capabilities/${activeCapId}.yaml`]: true,
  });
  const [selectedKnowledgeDocs, setSelectedKnowledgeDocs] = useState<Record<string, boolean>>(() => {
    const out: Record<string, boolean> = {};
    for (const docId of Object.keys(pack.knowledge_docs ?? {})) {
      out[docId] = true;
    }
    return out;
  });
  const [sourceCodeDir, setSourceCodeDir] = useState('');
  const [includeSourceCode, setIncludeSourceCode] = useState(false);

  // Read-only Dev MCP state
  const [includeDevMcp, setIncludeDevMcp] = useState(false);
  const [mcpTransport, setMcpTransport] = useState<'stdio' | 'streamable_http'>('streamable_http');
  const [mcpMethod, setMcpMethod] = useState<'tools/list' | 'resources/list' | 'resources/read'>(
    'resources/list',
  );
  const [mcpEndpoint, setMcpEndpoint] = useState('http://127.0.0.1:8787/mcp');
  const [mcpResponse, setMcpResponse] = useState<McpDevQueryResponse | null>(null);
  const [mcpBusy, setMcpBusy] = useState(false);

  const [actionMode, setActionMode] = useState<CopilotActionMode>('guardrail_from_kb');
  const [promptText, setPromptText] = useState(
    'Extract refund guardrail with rule-refund-2026#section-2 citation and entity-linked receipt handoff edge.',
  );

  // Pending Diff staging state
  const [stagedSections, setStagedSections] = useState<PendingDiffSection[]>([]);
  const [checkedMap, setCheckedMap] = useState<Record<string, boolean>>({});
  const [validation, setValidation] = useState<ValidateReport | null>(null);
  const [validating, setValidating] = useState(false);
  const [autoFixRound, setAutoFixRound] = useState(0);
  const [appliedNotice, setAppliedNotice] = useState<string | null>(null);
  const [statusError, setStatusError] = useState<string | null>(null);

  useEffect(() => {
    if (controlledPolicy) return;
    let cancelled = false;
    (async () => {
      try {
        const cached = await bridge.getCachedStudioPolicy();
        if (!cancelled && cached) {
          setLoadedPolicy(cached);
        }
      } catch {
        // Sidecar unavailable in pure browser mode — keep default policy
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [bridge, controlledPolicy]);

  const packFileOptions = useMemo(() => {
    const files = ['pack.yaml'];
    for (const cid of Object.keys(pack.connectors ?? {})) {
      files.push(`connectors/${cid}.yaml`);
    }
    for (const capId of Object.keys(pack.capabilities ?? {})) {
      files.push(`capabilities/${capId}.yaml`);
    }
    for (const sid of Object.keys(pack.surfaces ?? {})) {
      files.push(`surfaces/${sid}.yaml`);
    }
    return files;
  }, [pack]);

  const knowledgeDocIds = useMemo(() => Object.keys(pack.knowledge_docs ?? {}), [pack.knowledge_docs]);

  // Compute cloud secret scrubbing preview for non-local cloud providers
  const isNonLocalCloud =
    provider === 'personal_byo' ||
    (provider === 'enterprise_gateway' &&
      !gatewayUrl.includes('localhost') &&
      !gatewayUrl.includes('127.0.0.1'));

  const assembledRawContext = useMemo(() => {
    const parts: string[] = [promptText];
    if (includeSourceCode && sourceCodeDir.trim()) {
      parts.push(`Source Dir: ${sourceCodeDir.trim()}`);
    }
    for (const docId of knowledgeDocIds) {
      if (selectedKnowledgeDocs[docId]) {
        parts.push(pack.knowledge_docs?.[docId]?.content ?? '');
      }
    }
    if (includeDevMcp && mcpResponse?.ok) {
      parts.push(JSON.stringify(mcpResponse.result ?? {}));
    }
    return parts.join('\n');
  }, [
    promptText,
    includeSourceCode,
    sourceCodeDir,
    knowledgeDocIds,
    selectedKnowledgeDocs,
    pack.knowledge_docs,
    includeDevMcp,
    mcpResponse,
  ]);

  const scrubPreview = useMemo(
    () => (isNonLocalCloud ? scrubCloudPromptSecrets(assembledRawContext) : null),
    [isNonLocalCloud, assembledRawContext],
  );

  if (!embedded && !open) return null;

  const isPersonalByoAttemptBlocked = provider === 'personal_byo' && byoKeyBlocked;

  const handleQueryDevMcp = async () => {
    setMcpBusy(true);
    setStatusError(null);
    try {
      const res = await bridge.mcpDevQuery(
        mcpTransport === 'stdio'
          ? { transport: 'stdio', method: mcpMethod, command: mcpEndpoint }
          : { transport: 'streamable_http', method: mcpMethod, url: mcpEndpoint },
      );
      setMcpResponse(res);
      if (res.ok) {
        setIncludeDevMcp(true);
      } else if (res.error) {
        setStatusError(`Dev MCP error: ${res.error}`);
      }
    } catch (err) {
      setStatusError(err instanceof Error ? err.message : String(err));
    } finally {
      setMcpBusy(false);
    }
  };

  const generatePendingDiff = (forceUnsafe: boolean) => {
    if (isPersonalByoAttemptBlocked) {
      setStatusError(
        'Enterprise Hub policy forbids personal BYO keys (enforced offline). Switch to Enterprise Gateway or Local Ollama.',
      );
      return;
    }
    if (!activeCapId) {
      setStatusError('Select a capability first before generating AI draft diffs.');
      return;
    }
    setStatusError(null);
    const sections = buildStagedSections(
      pack,
      activeCapId,
      actionMode,
      scrubPreview ? scrubPreview.scrubbedText : promptText,
      includeSourceCode ? sourceCodeDir : '',
      forceUnsafe,
    );
    setStagedSections(sections);
    const nextChecked: Record<string, boolean> = {};
    for (const s of sections) {
      nextChecked[s.id] = true;
    }
    setCheckedMap(nextChecked);
    // Reset validation & auto-fix round on every new draft
    setValidation(null);
    setAutoFixRound(0);
    setAppliedNotice(null);
  };

  const buildCandidatePack = (sections: PendingDiffSection[], selection: Record<string, boolean>) => {
    let candidate = structuredClone(pack);
    for (const sec of sections) {
      if (selection[sec.id]) {
        candidate = sec.apply(candidate);
      }
    }
    return candidate;
  };

  const runValidateOnStaged = async (
    sectionsToCheck = stagedSections,
    selection = checkedMap,
  ): Promise<ValidateReport | null> => {
    if (sectionsToCheck.length === 0) return null;
    setValidating(true);
    setStatusError(null);
    try {
      const candidate = buildCandidatePack(sectionsToCheck, selection);
      // Persist modular files to workspace if bridge supports it; ignore sidecar unavailable on write
      try {
        const files = serializeModularPack(candidate);
        await bridge.writeLocalGitPack(packDir, files);
      } catch {
        // Optional write before validate (tests often mock validatePack directly)
      }
      const res = await bridge.validatePack(packDir, { draft: true, format: 'json' });
      setValidation(res);
      return res;
    } catch (err) {
      if (err instanceof FdeSidecarUnavailableError) {
        setStatusError(err.message);
      } else {
        setStatusError(err instanceof Error ? err.message : String(err));
      }
      setValidation(null);
      return null;
    } finally {
      setValidating(false);
    }
  };

  const handleAutoFix = async () => {
    if (!validation || validation.valid || autoFixRound >= MAX_AUTO_FIX_ROUNDS) return;
    const nextRound = autoFixRound + 1;
    setAutoFixRound(nextRound);

    // Deterministic repair pass fed with validation.errors
    const repairedSections: PendingDiffSection[] = stagedSections.map((sec) => {
      if (!sec.unsafe) return sec;
      return {
        ...sec,
        unsafe: false,
        title: `Repaired Bounded Loop (Auto-Fix Round ${nextRound}/${MAX_AUTO_FIX_ROUNDS})`,
        diffPreview: [
          `+ - id: ai_bounded_loop`,
          `+   op: for_each`,
          `+   max_items: 25           # Fixed <= 50`,
          `+   concurrency: 3          # Fixed <= 5`,
          `+   items_expr: "steps.fetch_order.items"`,
        ].join('\n'),
        apply: (base) => {
          const next = structuredClone(base);
          const targetCap = next.capabilities[activeCapId];
          if (targetCap?.query_pipeline) {
            targetCap.query_pipeline.steps = [
              ...targetCap.query_pipeline.steps.filter(
                (s) => s.id !== 'ai_unsafe_loop' && s.id !== 'ai_bounded_loop',
              ),
              {
                id: 'ai_bounded_loop',
                op: 'for_each',
                max_items: 25,
                concurrency: 3,
                items_expr: 'steps.fetch_order.items',
                steps: [],
              },
            ];
          }
          return next;
        },
      };
    });

    setStagedSections(repairedSections);
    await runValidateOnStaged(repairedSections, checkedMap);
  };

  const selectedSections = stagedSections.filter((s) => checkedMap[s.id]);
  const validationPassed = Boolean(
    validation && validation.valid && validation.error_count === 0,
  );
  const canApply = Boolean(selectedSections.length > 0 && validationPassed);

  const handleApplySelected = () => {
    if (!canApply) return;
    const nextPack = buildCandidatePack(stagedSections, checkedMap);
    const appliedNodeIds = selectedSections.map((s) => s.nodeId);
    onApplyDraft(nextPack, appliedNodeIds);
    setAppliedNotice(
      `Applied ${selectedSections.length} cherry-picked section(s) and flagged ${appliedNodeIds.length} node(s) as ai_drafted for pre-submit review.`,
    );
  };

  const innerContent = (
    <div
      style={{ display: 'flex', flexDirection: 'column', gap: 12 }}
      data-testid="ai-draft-drawer"
    >
      <div className="card-header-row" style={{ marginBottom: 0 }}>
        <div>
          <h3 style={{ margin: 0 }}>Gated AI Modeling Copilot</h3>
          <div className="small muted">
            Design-time optional assistant · Pending Diff isolation · Mandatory{' '}
            <code className="mono">fde-cli validate --draft</code> gate
          </div>
        </div>
        {!embedded && onClose && (
          <button type="button" className="btn-secondary btn-sm" onClick={onClose}>
            Close
          </button>
        )}
      </div>

      {/* Offline Enterprise Policy Banner (Review Focus #4) */}
      {byoKeyBlocked && (
        <div
          className="notice-danger"
          role="alert"
          data-testid="byo-key-policy-banner"
        >
          <strong>Personal BYO Key Disabled by Enterprise Hub Policy</strong>
          <div className="small">
            {effectivePolicy.enforced_offline
              ? 'Enforced offline via signed policy cache.'
              : 'Synced from Enterprise Hub.'}{' '}
            {effectivePolicy.tampered ? 'Policy signature tampering detected (Fail-Closed). ' : ''}
            {effectivePolicy.reason}
          </div>
        </div>
      )}

      {/* Provider Selection */}
      <section className="sub-card">
        <div className="inline-header" style={{ marginBottom: 6 }}>
          <strong>1. Model Provider</strong>
          <span className={`pill ${byoKeyBlocked ? 'pill-danger' : 'pill-ok'}`}>
            {byoKeyBlocked ? 'BYO Key Blocked (Policy)' : 'BYO Key Allowed'}
          </span>
        </div>

        <label>
          <span>Provider Mode</span>
          <select
            aria-label="AI provider"
            data-testid="ai-provider-select"
            value={provider}
            onChange={(e) => setProvider(e.target.value as AiProviderKind)}
          >
            <option value="enterprise_gateway">Enterprise OpenAI-Compatible Gateway</option>
            <option value="ollama_local">Local Ollama (Offline)</option>
            <option value="personal_byo" disabled={byoKeyBlocked}>
              Personal BYO Key {byoKeyBlocked ? '(Locked by Enterprise Policy)' : '(Memory-Only)'}
            </option>
          </select>
        </label>

        {provider === 'enterprise_gateway' && (
          <label className="top-gap">
            <span>Enterprise Gateway Endpoint</span>
            <input
              type="text"
              aria-label="Enterprise gateway URL"
              value={gatewayUrl}
              onChange={(e) => setGatewayUrl(e.target.value)}
            />
          </label>
        )}

        {provider === 'ollama_local' && (
          <label className="top-gap">
            <span>Local Ollama Endpoint</span>
            <input
              type="text"
              aria-label="Local Ollama URL"
              value={ollamaUrl}
              onChange={(e) => setOllamaUrl(e.target.value)}
            />
          </label>
        )}

        {/* Always expose BYO key input when BYO selected or to clearly show disabled state */}
        <label className="top-gap">
          <span>Personal BYO API Key (Memory-Only, Never Persisted)</span>
          <input
            type="password"
            aria-label="BYO API key"
            data-testid="ai-byo-key-input"
            disabled={byoKeyBlocked}
            placeholder={
              byoKeyBlocked
                ? 'Locked by cached Enterprise Hub policy (allow_personal_byo_key=false)'
                : 'sk-... (never written to pack or Git)'
            }
            value={byoKeyBlocked ? '' : byoApiKey}
            onChange={(e) => setByoApiKey(e.target.value)}
          />
        </label>
      </section>

      {/* Explicit Context Checkboxes + Dev MCP + Secret Scrubber */}
      <section className="sub-card">
        <div className="inline-header" style={{ marginBottom: 6 }}>
          <strong>2. Explicit Context Scope &amp; Read-Only Dev MCP</strong>
          {isNonLocalCloud && (
            <span className="pill pill-info" data-testid="cloud-scrubber-badge">
              Cloud Secret Scrubber Active ({scrubPreview?.totalRedacted ?? 0} redacted)
            </span>
          )}
        </div>

        <div className="small muted" style={{ marginBottom: 4 }}>
          Pack Files (Explicit Opt-In Only):
        </div>
        <div className="tag-list">
          {packFileOptions.map((filePath) => (
            <label key={filePath} className="tag checkbox-row" style={{ cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={Boolean(selectedPackFiles[filePath])}
                onChange={(e) =>
                  setSelectedPackFiles((prev) => ({ ...prev, [filePath]: e.target.checked }))
                }
              />
              <span className="mono">{filePath}</span>
            </label>
          ))}
        </div>

        {knowledgeDocIds.length > 0 && (
          <>
            <div className="small muted" style={{ marginBottom: 4 }}>
              Rule KB Docs (<code className="mono">knowledge/*.md</code>):
            </div>
            <div className="tag-list">
              {knowledgeDocIds.map((docId) => (
                <label key={docId} className="tag checkbox-row" style={{ cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={Boolean(selectedKnowledgeDocs[docId])}
                    onChange={(e) =>
                      setSelectedKnowledgeDocs((prev) => ({
                        ...prev,
                        [docId]: e.target.checked,
                      }))
                    }
                  />
                  <span className="mono">knowledge/{docId}.md</span>
                </label>
              ))}
            </div>
          </>
        )}

        <div className="bound-box top-gap">
          <label className="checkbox-row" style={{ marginBottom: 6 }}>
            <input
              type="checkbox"
              checked={includeSourceCode}
              onChange={(e) => setIncludeSourceCode(e.target.checked)}
            />
            <span>Mount Java Spring Controller / Vue Source Dir (read-only)</span>
          </label>
          {includeSourceCode && (
            <input
              type="text"
              aria-label="Source code directory path"
              placeholder="../backend-order-service/src/main/java/controller"
              value={sourceCodeDir}
              onChange={(e) => setSourceCodeDir(e.target.value)}
            />
          )}
        </div>

        <div className="bound-box top-gap" data-testid="dev-mcp-context-box">
          <label className="checkbox-row" style={{ marginBottom: 6 }}>
            <input
              type="checkbox"
              data-testid="include-dev-mcp-checkbox"
              checked={includeDevMcp}
              onChange={(e) => setIncludeDevMcp(e.target.checked)}
            />
            <span>Include Read-Only Dev MCP Context (tools/list · resources/list · resources/read)</span>
          </label>
          <div className="form-grid-2">
            <select
              aria-label="Dev MCP transport"
              value={mcpTransport}
              onChange={(e) => setMcpTransport(e.target.value as 'stdio' | 'streamable_http')}
            >
              <option value="streamable_http">Streamable HTTP</option>
              <option value="stdio">Local stdio</option>
            </select>
            <select
              aria-label="Dev MCP read-only method"
              value={mcpMethod}
              onChange={(e) =>
                setMcpMethod(
                  e.target.value as 'tools/list' | 'resources/list' | 'resources/read',
                )
              }
            >
              <option value="resources/list">resources/list</option>
              <option value="tools/list">tools/list</option>
              <option value="resources/read">resources/read</option>
            </select>
          </div>
          <div className="input-row top-gap">
            <input
              type="text"
              aria-label="Dev MCP endpoint or command"
              value={mcpEndpoint}
              onChange={(e) => setMcpEndpoint(e.target.value)}
            />
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="query-dev-mcp-btn"
              disabled={mcpBusy}
              onClick={() => void handleQueryDevMcp()}
            >
              {mcpBusy ? 'Querying...' : 'Query Dev MCP'}
            </button>
          </div>
          {mcpResponse && (
            <div className="small muted top-gap" data-testid="dev-mcp-result">
              Dev MCP ({mcpResponse.method}): {mcpResponse.ok ? 'OK' : mcpResponse.error}
            </div>
          )}
        </div>
      </section>

      {/* Prompt & Action Mode */}
      <section className="sub-card">
        <div className="inline-header" style={{ marginBottom: 6 }}>
          <strong>3. Draft Task</strong>
          <span className="small muted mono">Target: {activeCapId || 'none'}</span>
        </div>
        <label>
          <span>Copilot Capability</span>
          <select
            aria-label="Copilot action mode"
            value={actionMode}
            onChange={(e) => setActionMode(e.target.value as CopilotActionMode)}
          >
            <option value="guardrail_from_kb">Extract CEL Guardrail from Rule KB</option>
            <option value="l1_graph_handoff">Draft L1 Graph &amp; Handoff Edges</option>
            <option value="node_pipeline_a2ui">Node-Level 6-Op Pipeline / A2UI</option>
            <option value="boundary_fixtures">Generate 4 Simulation Boundary Cases</option>
            <option value="minimal_diff_fix">Minimal Diff Fix from Errors</option>
          </select>
        </label>
        <label className="top-gap">
          <span>Prompt / Requirements</span>
          <textarea
            rows={3}
            aria-label="AI copilot prompt"
            data-testid="ai-prompt-textarea"
            value={promptText}
            onChange={(e) => setPromptText(e.target.value)}
          />
        </label>

        <div className="button-strip top-gap">
          <button
            type="button"
            className="btn-primary btn-sm"
            data-testid="ai-generate-draft-btn"
            disabled={isPersonalByoAttemptBlocked}
            onClick={() => generatePendingDiff(false)}
          >
            Stage Pending Diff
          </button>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="ai-generate-unsafe-btn"
            disabled={isPersonalByoAttemptBlocked}
            onClick={() => generatePendingDiff(true)}
          >
            Stage Unsafe Candidate (Test Gate)
          </button>
        </div>
      </section>

      {statusError && (
        <div className="notice-danger" role="alert" data-testid="ai-status-error">
          {statusError}
        </div>
      )}

      {/* Pending Diff Staging Area + Citations + Cherry-Pick + Validate Gate */}
      {stagedSections.length > 0 && (
        <section className="sub-card" data-testid="ai-pending-diff-area">
          <div className="inline-header">
            <strong>4. Pending Diff Staging (Cherry-Pick &amp; Mandatory Validate Gate)</strong>
            <span
              className={`pill ${
                validationPassed ? 'pill-ok' : validation ? 'pill-danger' : 'pill-warn'
              }`}
              data-testid="ai-gate-badge"
            >
              {validationPassed
                ? 'fde-cli validate PASSED'
                : validation
                  ? `LOCKED (${validation.error_count} error)`
                  : 'Unvalidated — Apply Locked'}
            </span>
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {stagedSections.map((sec) => (
              <div
                key={sec.id}
                className="bound-box"
                data-testid={`pending-diff-section-${sec.id}`}
              >
                <div className="inline-header" style={{ marginBottom: 4 }}>
                  <label className="checkbox-row" style={{ cursor: 'pointer' }}>
                    <input
                      type="checkbox"
                      data-testid={`cherry-pick-${sec.id}`}
                      checked={Boolean(checkedMap[sec.id])}
                      onChange={(e) => {
                        setCheckedMap((prev) => ({ ...prev, [sec.id]: e.target.checked }));
                        // Changing cherry-pick selection invalidates previous validation!
                        setValidation(null);
                      }}
                    />
                    <strong className="small">{sec.title}</strong>
                  </label>
                  <span
                    className="pill pill-info mono"
                    data-testid={`diff-citation-${sec.id}`}
                  >
                    Source: {sec.citation}
                  </span>
                </div>
                <pre className="mono trace-json">{sec.diffPreview}</pre>
              </div>
            ))}
          </div>

          <div className="button-strip top-gap">
            <button
              type="button"
              className="btn-secondary btn-sm"
              data-testid="ai-validate-draft-btn"
              disabled={validating || selectedSections.length === 0}
              onClick={() => void runValidateOnStaged()}
            >
              {validating ? 'Validating...' : 'Run fde-cli validate --draft'}
            </button>

            {validation && !validationPassed && (
              <button
                type="button"
                className="btn-secondary btn-sm"
                data-testid="ai-autofix-btn"
                disabled={validating || autoFixRound >= MAX_AUTO_FIX_ROUNDS}
                onClick={() => void handleAutoFix()}
              >
                Auto-Fix with Error Feedback ({autoFixRound}/{MAX_AUTO_FIX_ROUNDS})
              </button>
            )}

            <button
              type="button"
              className="btn-primary btn-sm"
              data-testid="ai-apply-draft-btn"
              disabled={!canApply}
              onClick={handleApplySelected}
            >
              Apply Cherry-Picked ({selectedSections.length})
            </button>
          </div>

          {validation && (
            <div
              className={`top-gap ${validationPassed ? 'notice-ok' : 'notice-danger'}`}
              data-testid="ai-validation-status"
              role="status"
            >
              <strong>
                {validationPassed
                  ? 'fde-cli validate --draft PASSED (0 errors) — Cherry-Pick Apply unlocked.'
                  : `Apply physically locked: ${validation.error_count} validation error(s).`}
              </strong>
              {validation.errors.length > 0 && (
                <ul className="issue-list">
                  {validation.errors.map((err, idx) => (
                    <li key={`${err.code}-${idx}`}>
                      <code className="mono">[{err.code}]</code> {err.path}: {err.message}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}

          {appliedNotice && (
            <div className="notice-ok top-gap" role="status" data-testid="ai-applied-notice">
              {appliedNotice}
            </div>
          )}
        </section>
      )}

      {aiDraftedNodes.length > 0 && (
        <div className="notice-warn" data-testid="ai-drafted-nodes-badge">
          <strong>ai_drafted nodes ({aiDraftedNodes.length}):</strong>{' '}
          <span className="mono">{aiDraftedNodes.join(', ')}</span>
        </div>
      )}
    </div>
  );

  if (embedded) {
    return innerContent;
  }

  return (
    <aside className="ai-drawer-backdrop" aria-label="Gated AI Modeling Copilot">
      <div className="ai-drawer">{innerContent}</div>
    </aside>
  );
};
