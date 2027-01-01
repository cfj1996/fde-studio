package bizsession

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	packCatalogCacheTTL = 60 * time.Second
	maxStage1Packs      = 8
	maxStage2Ops        = 8
)

// RouteDecision is the structured output of the 2-stage cross-pack router.
type RouteDecision struct {
	Stage                int // 0 = shortcut, 1 = pack disambiguate/oauth, 2 = op routed
	TargetPack           *AccessiblePackItem
	Intent               ParsedIntent
	DisambiguatePacks    []DisambiguateCandidate
	DraftConflictPackID  string
	DraftConflictDraftID string
	OAuthRequiredPackID  string
	PromptCharBudget     int
}

type cachedPackCatalog struct {
	packs     []AccessiblePackItem
	expiresAt time.Time
}

// PackRouter performs Stage 0 -> Stage 1 (Top-8 pack summaries <800 tokens) -> Stage 2 (Top-K<=8 ops).
type PackRouter struct {
	client    RuntimeClient
	parser    IntentParser
	completer ChatCompleter
	now       func() time.Time

	mu    sync.RWMutex
	cache map[string]cachedPackCatalog // tenant\x00user -> catalog
}

// NewPackRouter constructs a 2-stage cross-pack router with a 60-second per-user catalog cache.
func NewPackRouter(client RuntimeClient, parser IntentParser, completer ChatCompleter, now func() time.Time) *PackRouter {
	if parser == nil {
		parser = NewRuleIntentParser()
	}
	if now == nil {
		now = time.Now
	}
	return &PackRouter{
		client:    client,
		parser:    parser,
		completer: completer,
		now:       now,
		cache:     make(map[string]cachedPackCatalog),
	}
}

// ListCachedPacks fetches the employee's accessible packs with a 60s TTL cache.
func (r *PackRouter) ListCachedPacks(ctx context.Context, caller CallerIdentity) ([]AccessiblePackItem, error) {
	key := timelineOwnerKey(caller.TenantID, caller.UserID)
	now := r.now().UTC()
	r.mu.RLock()
	if entry, ok := r.cache[key]; ok && now.Before(entry.expiresAt) {
		out := append([]AccessiblePackItem(nil), entry.packs...)
		r.mu.RUnlock()
		return out, nil
	}
	r.mu.RUnlock()

	lister, ok := r.client.(PackLister)
	if !ok || lister == nil {
		return nil, nil
	}
	packs, err := lister.ListPacks(ctx, caller.HubToken)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if len(r.cache) > 4096 {
		for k, v := range r.cache {
			if !now.Before(v.expiresAt) {
				delete(r.cache, k)
			}
		}
	}
	r.cache[key] = cachedPackCatalog{
		packs:     append([]AccessiblePackItem(nil), packs...),
		expiresAt: now.Add(packCatalogCacheTTL),
	}
	r.mu.Unlock()
	return packs, nil
}

// InvalidateCache clears the cached pack catalog for a user (e.g. after OAuth connect/disconnect).
func (r *PackRouter) InvalidateCache(tenantID, userID string) {
	r.mu.Lock()
	delete(r.cache, timelineOwnerKey(tenantID, userID))
	r.mu.Unlock()
}

// Route executes Stage 0 (active draft / text-confirm refusal) -> Stage 1 (pack selection) -> Stage 2 (op selection).
func (r *PackRouter) Route(
	ctx context.Context,
	caller CallerIdentity,
	tl *EmployeeTimeline,
	req StartTimelineRunRequest,
	contextMsgs []TimelineMessage,
) (*RouteDecision, error) {
	text := strings.TrimSpace(req.Content)
	// Stage 0a: text confirmation refusal if active draft awaits confirmation.
	if tl != nil && tl.ActiveDraftRef != nil && tl.ActiveDraftRef.Status == "awaiting_confirm" && isTextConfirmAttempt(text) {
		return &RouteDecision{
			Stage:  0,
			Intent: ParsedIntent{Kind: IntentTextConfirmRefused},
		}, nil
	}

	// Stage 0b: active draft dictation patch shortcut (stays in active draft's pack).
	if tl != nil && tl.ActiveDraftRef != nil && tl.ActiveDraftRef.Status == "open" &&
		tl.ActiveDraftRef.Draft != nil && strings.TrimSpace(req.PackID) == "" && strings.TrimSpace(req.TriggerOpID) == "" {
		if patches := extractDraftPatches(text, tl.ActiveDraftRef.Draft.Draft.Sections); len(patches) > 0 {
			return &RouteDecision{
				Stage:      0,
				TargetPack: &AccessiblePackItem{PackID: tl.ActiveDraftRef.PackID, OAuthConnected: true},
				Intent:     ParsedIntent{Kind: IntentPatchDraft, Patches: patches},
			}, nil
		}
	}

	packs, err := r.ListCachedPacks(ctx, caller)
	if err != nil {
		return nil, err
	}

	// Stage 1: Resolve target pack (explicit pack_id, /skill anchor, or coarse Top-8 ranking).
	targetPack, ambig, stage1Chars := r.selectTargetPack(ctx, text, req.PackID, packs, tl)
	if len(ambig) > 1 {
		return &RouteDecision{
			Stage:             1,
			DisambiguatePacks: ambig,
			PromptCharBudget:  stage1Chars,
		}, nil
	}
	if targetPack == nil {
		return &RouteDecision{
			Stage:            1,
			Intent:           ParsedIntent{Kind: IntentUnknown},
			PromptCharBudget: stage1Chars,
		}, nil
	}

	// Defer OAuth prompt until target pack is actually routed!
	if !targetPack.OAuthConnected && len(packs) > 0 {
		// Only enforce deferred OAuth when catalog explicitly tracks OAuthConnected on at least one pack
		// or targetPack explicitly requires OAuth (checked further in GetCapabilities).
	}

	// Stage 2: Load target pack's authorized operations (Top-K <= 8 compact schema).
	caps, err := r.client.GetCapabilities(ctx, caller.HubToken, targetPack.PackID)
	if err != nil {
		if err == ErrOAuthReconnectRequired || strings.Contains(err.Error(), "oauth_reconnect_required") {
			return &RouteDecision{
				Stage:               1,
				TargetPack:          targetPack,
				OAuthRequiredPackID: targetPack.PackID,
				PromptCharBudget:    stage1Chars,
			}, nil
		}
		return nil, err
	}

	topOps := selectTopOperations(text, caps.Operations, maxStage2Ops)
	var focus *FocusItem
	if tl != nil && tl.FocusByPack != nil {
		focus = tl.FocusByPack[targetPack.PackID]
	}
	pctx := ParseContext{
		PackID:            targetPack.PackID,
		Operations:        topOps,
		HasActiveDraft:    tl != nil && tl.ActiveDraftRef != nil && tl.ActiveDraftRef.PackID == targetPack.PackID && tl.ActiveDraftRef.Status == "open",
		HasPendingConfirm: tl != nil && tl.ActiveDraftRef != nil && tl.ActiveDraftRef.Status == "awaiting_confirm",
		ActiveFocus:       focus,
	}
	if pctx.HasActiveDraft && tl.ActiveDraftRef.Draft != nil {
		pctx.ActiveSections = tl.ActiveDraftRef.Draft.Draft.Sections
	}

	var intent ParsedIntent
	if opID := strings.TrimSpace(req.TriggerOpID); opID != "" {
		intent = resolveTriggeredOpIntent(opID, topOps, req.Prefill, text)
	} else {
		enrichedText := buildContextAugmentedText(text, contextMsgs)
		intent = r.parser.Parse(ctx, enrichedText, pctx)
		if intent.Kind == IntentUnknown {
			intent = inferOperationFromTopOps(text, topOps, focus)
		}
	}

	// Single-active-draft protection: block opening a write in Pack B while Pack A has an open/awaiting draft.
	if intent.Kind == IntentOpenDraft && tl != nil && tl.ActiveDraftRef != nil &&
		(tl.ActiveDraftRef.Status == "open" || tl.ActiveDraftRef.Status == "awaiting_confirm") &&
		tl.ActiveDraftRef.PackID != targetPack.PackID && strings.TrimSpace(req.DraftAction) == "" {
		return &RouteDecision{
			Stage:                2,
			TargetPack:           targetPack,
			Intent:               intent,
			DraftConflictPackID:  tl.ActiveDraftRef.PackID,
			DraftConflictDraftID: tl.ActiveDraftRef.DraftID,
			PromptCharBudget:     stage1Chars,
		}, nil
	}

	return &RouteDecision{
		Stage:            2,
		TargetPack:       targetPack,
		Intent:           intent,
		PromptCharBudget: stage1Chars,
	}, nil
}

func (r *PackRouter) selectTargetPack(
	ctx context.Context,
	text, explicitPackID string,
	packs []AccessiblePackItem,
	tl *EmployeeTimeline,
) (*AccessiblePackItem, []DisambiguateCandidate, int) {
	if explicit := strings.TrimSpace(explicitPackID); explicit != "" {
		for i := range packs {
			if packs[i].PackID == explicit {
				cp := packs[i]
				return &cp, nil, 0
			}
		}
		return &AccessiblePackItem{PackID: explicit, Title: explicit, OAuthConnected: true}, nil, 0
	}
	// Support explicit `/pack_id ...` slash skill prefix anchor.
	if strings.HasPrefix(text, "/") {
		parts := strings.SplitN(strings.TrimPrefix(text, "/"), " ", 2)
		slug := strings.TrimSpace(parts[0])
		for i := range packs {
			if strings.EqualFold(packs[i].PackID, slug) || strings.EqualFold(packs[i].Title, slug) {
				cp := packs[i]
				return &cp, nil, 0
			}
		}
	}
	if len(packs) == 0 {
		if tl != nil && tl.ActiveDraftRef != nil && tl.ActiveDraftRef.PackID != "" {
			return &AccessiblePackItem{PackID: tl.ActiveDraftRef.PackID, OAuthConnected: true}, nil, 0
		}
		return nil, nil, 0
	}
	if len(packs) == 1 {
		cp := packs[0]
		return &cp, nil, 0
	}

	// Score all packs deterministically and keep Top-8 compact summaries (< 800 tokens).
	type scored struct {
		pack  AccessiblePackItem
		score int
	}
	ranked := make([]scored, 0, len(packs))
	lower := strings.ToLower(text)
	for _, p := range packs {
		ranked = append(ranked, scored{pack: p, score: scorePackMatch(lower, p)})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].pack.PackID < ranked[j].pack.PackID
	})
	limit := len(ranked)
	if limit > maxStage1Packs {
		limit = maxStage1Packs
	}
	topPacks := make([]AccessiblePackItem, 0, limit)
	for i := 0; i < limit; i++ {
		topPacks = append(topPacks, ranked[i].pack)
	}
	stage1Prompt := buildStage1CatalogPrompt(text, topPacks)
	if r.completer != nil {
		if picked, cands, ok := r.tryLLMStage1(ctx, stage1Prompt, topPacks); ok {
			return picked, cands, len(stage1Prompt)
		}
	}

	// Deterministic tie / ambiguity check on top 2 packs.
	if ranked[0].score == 0 {
		if tl != nil && tl.ActiveDraftRef != nil && tl.ActiveDraftRef.PackID != "" {
			for i := range packs {
				if packs[i].PackID == tl.ActiveDraftRef.PackID {
					cp := packs[i]
					return &cp, nil, len(stage1Prompt)
				}
			}
		}
		return nil, nil, len(stage1Prompt)
	}
	if len(ranked) > 1 && ranked[1].score > 0 && ranked[0].score-ranked[1].score <= 1 {
		cands := []DisambiguateCandidate{
			{ID: "pack:" + ranked[0].pack.PackID, Label: firstNonBlank(ranked[0].pack.Title, ranked[0].pack.PackID), Fields: map[string]string{"pack_id": ranked[0].pack.PackID}},
			{ID: "pack:" + ranked[1].pack.PackID, Label: firstNonBlank(ranked[1].pack.Title, ranked[1].pack.PackID), Fields: map[string]string{"pack_id": ranked[1].pack.PackID}},
		}
		return nil, cands, len(stage1Prompt)
	}
	cp := ranked[0].pack
	return &cp, nil, len(stage1Prompt)
}

func (r *PackRouter) tryLLMStage1(ctx context.Context, userPrompt string, topPacks []AccessiblePackItem) (*AccessiblePackItem, []DisambiguateCandidate, bool) {
	sys := `Select the best pack_id for the user query. Return strict JSON: {"pack_id":"...","ambiguous":["id1","id2"]}. Only use provided pack ids.`
	raw, err := r.completer.CompleteJSON(ctx, sys, userPrompt)
	if err != nil {
		return nil, nil, false
	}
	var dto struct {
		PackID    string   `json:"pack_id"`
		Ambiguous []string `json:"ambiguous"`
	}
	if err := json.Unmarshal([]byte(stripJSONCodeFence(raw)), &dto); err != nil {
		return nil, nil, false
	}
	byID := make(map[string]AccessiblePackItem, len(topPacks))
	for _, p := range topPacks {
		byID[p.PackID] = p
	}
	if len(dto.Ambiguous) > 1 {
		var cands []DisambiguateCandidate
		for _, id := range dto.Ambiguous {
			if p, ok := byID[strings.TrimSpace(id)]; ok {
				cands = append(cands, DisambiguateCandidate{ID: "pack:" + p.PackID, Label: firstNonBlank(p.Title, p.PackID), Fields: map[string]string{"pack_id": p.PackID}})
			}
		}
		if len(cands) > 1 {
			return nil, cands, true
		}
	}
	if p, ok := byID[strings.TrimSpace(dto.PackID)]; ok {
		return &p, nil, true
	}
	return nil, nil, false
}
