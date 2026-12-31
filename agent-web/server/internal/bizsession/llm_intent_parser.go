package bizsession

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const defaultLLMParseTimeout = 12 * time.Second

// ChatCompleter abstracts a minimal structured-JSON LLM completion backend,
// avoiding circular package dependencies with internal/brain.
type ChatCompleter interface {
	CompleteJSON(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// LLMIntentParser parses conversational turns using an LLM constrained to visible
// pack operations, while enforcing deterministic safety guards BEFORE any LLM call
// and falling back cleanly to RuleIntentParser on errors or invalid output.
type LLMIntentParser struct {
	completer ChatCompleter
	fallback  IntentParser
	timeout   time.Duration
}

var _ IntentParser = (*LLMIntentParser)(nil)

// NewLLMIntentParser constructs an LLMIntentParser with a deterministic fallback parser.
func NewLLMIntentParser(completer ChatCompleter, fallback IntentParser) *LLMIntentParser {
	if fallback == nil {
		fallback = NewRuleIntentParser()
	}
	return &LLMIntentParser{
		completer: completer,
		fallback:  fallback,
		timeout:   defaultLLMParseTimeout,
	}
}

// Parse classifies user text with strict safety precedence:
//  1. Candidate pick disambiguation (deterministic, zero LLM call)
//  2. Text confirmation refusal when a confirm card is pending (deterministic, zero LLM call)
//  3. LLM JSON classification validated strictly against pctx.Operations
//  4. Deterministic RuleIntentParser fallback on any LLM error or invalid JSON/op_id
func (p *LLMIntentParser) Parse(ctx context.Context, text string, pctx ParseContext) ParsedIntent {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ParsedIntent{Kind: IntentUnknown}
	}
	// Deterministic safety guard 1: pending candidate selection.
	if len(pctx.PendingCandidates) > 0 {
		if cid, ok := matchCandidatePick(trimmed, pctx.PendingCandidates); ok {
			return ParsedIntent{Kind: IntentSelectCandidate, CandidateID: cid}
		}
	}
	// Deterministic safety guard 2: NEVER allow text confirmation to bypass button confirm.
	if pctx.HasPendingConfirm && isTextConfirmAttempt(trimmed) {
		return ParsedIntent{Kind: IntentTextConfirmRefused}
	}
	if p.completer == nil {
		return p.fallback.Parse(ctx, trimmed, pctx)
	}

	callCtx := ctx
	if callCtx == nil {
		callCtx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(callCtx, p.timeout)
	defer cancel()

	raw, err := p.completer.CompleteJSON(callCtx, buildIntentSystemPrompt(), buildIntentUserPrompt(trimmed, pctx))
	if err != nil {
		return p.fallback.Parse(ctx, trimmed, pctx)
	}
	intent, ok := decodeAndValidateLLMIntent(raw, pctx)
	if !ok {
		return p.fallback.Parse(ctx, trimmed, pctx)
	}
	if intent.Kind == IntentUnknown {
		if fb := p.fallback.Parse(ctx, trimmed, pctx); fb.Kind != IntentUnknown {
			return fb
		}
	}
	return intent
}

type llmIntentDTO struct {
	Kind      string                    `json:"kind"`
	OpIDs     []string                  `json:"op_ids"`
	Initial   map[string]map[string]any `json:"initial"`
	ReadOpID  string                    `json:"read_op_id"`
	ReadInput map[string]any            `json:"read_input"`
	Patches   []DraftPatch              `json:"patches"`
	Summary   string                    `json:"summary"`
}

func buildIntentSystemPrompt() string {
	return strings.TrimSpace(`You are an intent router for an enterprise business assistant.
Classify the user's message into strictly ONE JSON object matching this schema:
{"kind":"open_draft|read_query|patch_draft|unknown","op_ids":["..."],"initial":{"aspect":{"field":"value"}},"read_op_id":"...","read_input":{},"patches":[{"section_aspect":"...","field":"...","value":"..."}],"summary":"..."}
Rules:
1. Only use op_ids / read_op_id that appear verbatim in the provided visible_operations list.
2. Use read_query ONLY for read_only (is_write=false) operations; use open_draft for write operations.
3. Use patch_draft ONLY when has_active_draft is true and section_aspect matches an active section.
4. NEVER confirm or execute a write operation from chat text.
5. Output raw JSON only without extra prose.`)
}

func buildIntentUserPrompt(text string, pctx ParseContext) string {
	type opSummary struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		Aspect      string `json:"aspect,omitempty"`
		Role        string `json:"role,omitempty"`
		IsWrite     bool   `json:"is_write"`
		Description string `json:"description,omitempty"`
	}
	ops := make([]opSummary, 0, len(pctx.Operations))
	for _, op := range pctx.Operations {
		ops = append(ops, opSummary{
			ID:          op.ID,
			Title:       op.Title,
			Aspect:      op.Aspect,
			Role:        op.Role,
			IsWrite:     op.IsWrite && !op.ReadOnly,
			Description: op.Description,
		})
	}
	type secSummary struct {
		Aspect  string   `json:"aspect"`
		OpID    string   `json:"op_id"`
		Missing []string `json:"missing,omitempty"`
	}
	secs := make([]secSummary, 0, len(pctx.ActiveSections))
	for _, s := range pctx.ActiveSections {
		secs = append(secs, secSummary{Aspect: s.Aspect, OpID: s.OpID, Missing: s.Missing})
	}
	payload := map[string]any{
		"pack_id":             pctx.PackID,
		"has_active_draft":    pctx.HasActiveDraft,
		"has_pending_confirm": pctx.HasPendingConfirm,
		"active_sections":     secs,
		"visible_operations":  ops,
		"user_message":        text,
	}
	if pctx.ActiveFocus != nil && strings.TrimSpace(pctx.ActiveFocus.Key) != "" {
		payload["active_focus"] = map[string]string{
			"key":     pctx.ActiveFocus.Key,
			"display": pctx.ActiveFocus.Display,
		}
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}

func decodeAndValidateLLMIntent(raw string, pctx ParseContext) (ParsedIntent, bool) {
	cleaned := stripJSONCodeFence(raw)
	if cleaned == "" {
		return ParsedIntent{}, false
	}
	var dto llmIntentDTO
	if err := json.Unmarshal([]byte(cleaned), &dto); err != nil {
		return ParsedIntent{}, false
	}
	opsByID := make(map[string]OperationSummary, len(pctx.Operations))
	for _, op := range pctx.Operations {
		opsByID[op.ID] = op
	}

	switch strings.ToLower(strings.TrimSpace(dto.Kind)) {
	case string(IntentOpenDraft):
		return validateOpenDraftDTO(dto, opsByID)
	case string(IntentReadQuery):
		return validateReadQueryDTO(dto, opsByID)
	case string(IntentPatchDraft):
		return validatePatchDraftDTO(dto, pctx)
	case string(IntentTextConfirmRefused), "confirm", "execute":
		if pctx.HasPendingConfirm {
			return ParsedIntent{Kind: IntentTextConfirmRefused}, true
		}
		return ParsedIntent{}, false
	case string(IntentUnknown):
		return ParsedIntent{Kind: IntentUnknown}, true
	default:
		return ParsedIntent{}, false
	}
}

func validateOpenDraftDTO(dto llmIntentDTO, opsByID map[string]OperationSummary) (ParsedIntent, bool) {
	if len(dto.OpIDs) == 0 {
		return ParsedIntent{}, false
	}
	validIDs := make([]string, 0, len(dto.OpIDs))
	seen := make(map[string]struct{}, len(dto.OpIDs))
	for _, id := range dto.OpIDs {
		trimmed := strings.TrimSpace(id)
		if _, exists := opsByID[trimmed]; !exists {
			return ParsedIntent{}, false
		}
		if _, dup := seen[trimmed]; !dup {
			seen[trimmed] = struct{}{}
			validIDs = append(validIDs, trimmed)
		}
	}
	return ParsedIntent{
		Kind:    IntentOpenDraft,
		OpIDs:   validIDs,
		Initial: dto.Initial,
		Summary: strings.TrimSpace(dto.Summary),
	}, true
}

func validateReadQueryDTO(dto llmIntentDTO, opsByID map[string]OperationSummary) (ParsedIntent, bool) {
	opID := strings.TrimSpace(dto.ReadOpID)
	if opID == "" && len(dto.OpIDs) == 1 {
		opID = strings.TrimSpace(dto.OpIDs[0])
	}
	op, exists := opsByID[opID]
	if !exists || (op.IsWrite && !op.ReadOnly) {
		return ParsedIntent{}, false
	}
	in := dto.ReadInput
	if in == nil {
		in = map[string]any{}
	}
	return ParsedIntent{Kind: IntentReadQuery, ReadOpID: opID, ReadInput: in}, true
}

func validatePatchDraftDTO(dto llmIntentDTO, pctx ParseContext) (ParsedIntent, bool) {
	if !pctx.HasActiveDraft || len(dto.Patches) == 0 {
		return ParsedIntent{}, false
	}
	valid := make([]DraftPatch, 0, len(dto.Patches))
	for _, patch := range dto.Patches {
		aspect := strings.TrimSpace(patch.SectionAspect)
		field := strings.TrimSpace(patch.Field)
		if aspect == "" || field == "" || !hasSection(pctx.ActiveSections, aspect) {
			return ParsedIntent{}, false
		}
		patch.SectionAspect, patch.Field = aspect, field
		valid = append(valid, patch)
	}
	return ParsedIntent{Kind: IntentPatchDraft, Patches: valid}, true
}

func stripJSONCodeFence(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx >= 0 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	start, end := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return strings.TrimSpace(s[start : end+1])
	}
	return fmt.Sprint(s)
}
