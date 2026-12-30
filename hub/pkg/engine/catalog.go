package engine

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// OperationSummary is a lightweight operation descriptor returned for progressive discovery.
type OperationSummary struct {
	PackID       string `json:"pack_id"`
	ID           string `json:"id"`
	Object       string `json:"object,omitempty"`
	Role         string `json:"role,omitempty"`
	Aspect       string `json:"aspect,omitempty"`
	Domain       string `json:"domain,omitempty"`
	Title        string `json:"title,omitempty"`
	WhenToUse    string `json:"when_to_use,omitempty"`
	WhenNotToUse string `json:"when_not_to_use,omitempty"`
	IsWrite      bool   `json:"is_write"`
}

type effectivePerms struct {
	allOf       []string
	anyOfGroups [][]string
	valid       bool
}

// Catalog indexes a BizPack's operations with precomputed write propagation, compose permission
// unions, kill-switch pruning, and progressive disclosure search.
type Catalog struct {
	pack           *bizpack.Pack
	packID         string
	digests        bizpack.Digests
	ks             KillSwitch
	opsByID        map[string]*bizpack.Operation
	sortedOpIDs    []string
	writeOps       map[string]bool
	effectivePerms map[string]effectivePerms
	composeClosure map[string][]string
}

// NewCatalog constructs a Catalog from a BizPack, its computed digests, and an optional KillSwitch.
// Passing a nil Pack returns a safe empty Catalog that never panics.
func NewCatalog(p *bizpack.Pack, digests bizpack.Digests, ks KillSwitch) *Catalog {
	cat := &Catalog{
		pack:           p,
		digests:        digests,
		ks:             ks,
		opsByID:        make(map[string]*bizpack.Operation),
		writeOps:       make(map[string]bool),
		effectivePerms: make(map[string]effectivePerms),
		composeClosure: make(map[string][]string),
	}
	if p == nil {
		return cat
	}
	cat.packID = p.Manifest.ID
	for i := range p.Operations {
		opCopy := p.Operations[i]
		if opCopy.ID == "" {
			continue
		}
		if _, dup := cat.opsByID[opCopy.ID]; dup {
			continue
		}
		cat.opsByID[opCopy.ID] = &opCopy
		cat.sortedOpIDs = append(cat.sortedOpIDs, opCopy.ID)
	}
	sort.Strings(cat.sortedOpIDs)

	cat.writeOps = computeCatalogWriteOps(cat.opsByID, cat.sortedOpIDs)
	for _, opID := range cat.sortedOpIDs {
		closure, perms := computeOpClosureAndPerms(cat.opsByID, opID)
		cat.composeClosure[opID] = closure
		cat.effectivePerms[opID] = perms
	}
	return cat
}

// Pack returns the underlying BizPack, or nil if initialized with nil.
func (c *Catalog) Pack() *bizpack.Pack {
	if c == nil {
		return nil
	}
	return c.pack
}

// Digests returns the BizPack digests attached to this Catalog.
func (c *Catalog) Digests() bizpack.Digests {
	if c == nil {
		return bizpack.Digests{}
	}
	return c.digests
}

// Operation looks up a copy of the operation definition by ID.
func (c *Catalog) Operation(opID string) (*bizpack.Operation, bool) {
	if c == nil {
		return nil, false
	}
	op, ok := c.opsByID[opID]
	if !ok {
		return nil, false
	}
	cp := *op
	return &cp, true
}

// IsWrite reports whether opID directly commits a write or transitively composes a write operation.
func (c *Catalog) IsWrite(opID string) bool {
	if c == nil {
		return false
	}
	return c.writeOps[opID]
}

// CanExecute reports whether principal with permKeys is allowed to see and invoke opID
// under exposure, permission union, and kill-switch rules.
func (c *Catalog) CanExecute(ctx context.Context, p Principal, permKeys []string, opID string) bool {
	if c == nil || c.pack == nil {
		return false
	}
	op, ok := c.opsByID[opID]
	if !ok {
		return false
	}
	return c.canExecuteOp(ctx, p, toStringSet(permKeys), op)
}

// VisibleOperations returns all operations visible to principal with permKeys, sorted by ID.
func (c *Catalog) VisibleOperations(ctx context.Context, p Principal, permKeys []string) []OperationSummary {
	if c == nil || c.pack == nil {
		return []OperationSummary{}
	}
	permSet := toStringSet(permKeys)
	out := make([]OperationSummary, 0, len(c.sortedOpIDs))
	for _, opID := range c.sortedOpIDs {
		op := c.opsByID[opID]
		if !c.canExecuteOp(ctx, p, permSet, op) {
			continue
		}
		out = append(out, c.toSummary(op))
	}
	return out
}

// Search performs progressive discovery over visible operations, filtering by domain and ranking
// matches against ID, Title, WhenToUse, and Intents while penalizing Intents.NotFor hits.
func (c *Catalog) Search(ctx context.Context, p Principal, permKeys []string, domain, query string, topK int) []OperationSummary {
	if c == nil || c.pack == nil {
		return []OperationSummary{}
	}
	permSet := toStringSet(permKeys)
	wantDomain := strings.TrimSpace(domain)
	q := strings.ToLower(strings.TrimSpace(query))

	type scoredOp struct {
		summary OperationSummary
		score   int
	}
	matched := make([]scoredOp, 0, len(c.sortedOpIDs))
	for _, opID := range c.sortedOpIDs {
		op := c.opsByID[opID]
		if !c.canExecuteOp(ctx, p, permSet, op) {
			continue
		}
		if wantDomain != "" && !strings.EqualFold(strings.TrimSpace(op.Domain), wantDomain) {
			continue
		}
		if q == "" {
			matched = append(matched, scoredOp{summary: c.toSummary(op), score: 1})
			continue
		}
		sc := scoreOperation(op, q)
		if sc <= 0 {
			continue
		}
		matched = append(matched, scoredOp{summary: c.toSummary(op), score: sc})
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].score != matched[j].score {
			return matched[i].score > matched[j].score
		}
		return matched[i].summary.ID < matched[j].summary.ID
	})
	if topK > 0 && len(matched) > topK {
		matched = matched[:topK]
	}
	out := make([]OperationSummary, len(matched))
	for i, m := range matched {
		out[i] = m.summary
	}
	return out
}

func (c *Catalog) canExecuteOp(ctx context.Context, p Principal, permSet map[string]struct{}, op *bizpack.Operation) bool {
	if strings.EqualFold(strings.TrimSpace(op.Exposure), "internal_only") {
		return false
	}
	ep := c.effectivePerms[op.ID]
	if !ep.valid || !satisfiesPermissions(ep, permSet) {
		return false
	}
	if c.ks == nil {
		return true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for _, targetID := range c.composeClosure[op.ID] {
		mode := c.ks.Check(ctx, p.TenantID, c.packID, targetID)
		switch mode {
		case KillSwitchNone:
			continue
		case KillSwitchReadOnly:
			if c.writeOps[targetID] {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (c *Catalog) toSummary(op *bizpack.Operation) OperationSummary {
	return OperationSummary{
		PackID:       c.packID,
		ID:           op.ID,
		Object:       op.Object,
		Role:         op.Role,
		Aspect:       op.Aspect,
		Domain:       op.Domain,
		Title:        op.Title,
		WhenToUse:    op.WhenToUse,
		WhenNotToUse: op.WhenNotToUse,
		IsWrite:      c.writeOps[op.ID],
	}
}

func computeCatalogWriteOps(opsByID map[string]*bizpack.Operation, sortedIDs []string) map[string]bool {
	writeOps := make(map[string]bool, len(opsByID))
	revEdges := make(map[string][]string, len(opsByID))
	queue := make([]string, 0, len(opsByID))

	for _, opID := range sortedIDs {
		op := opsByID[opID]
		if op.Commit != nil {
			writeOps[opID] = true
			queue = append(queue, opID)
		}
		for _, step := range op.Compose {
			if step.Op != "" {
				revEdges[step.Op] = append(revEdges[step.Op], opID)
			}
		}
	}
	for head := 0; head < len(queue); head++ {
		curr := queue[head]
		for _, parentID := range revEdges[curr] {
			if !writeOps[parentID] {
				writeOps[parentID] = true
				queue = append(queue, parentID)
			}
		}
	}
	return writeOps
}

func computeOpClosureAndPerms(opsByID map[string]*bizpack.Operation, rootID string) ([]string, effectivePerms) {
	visited := map[string]bool{rootID: true}
	queue := []string{rootID}
	allOfSet := make(map[string]struct{})
	var anyOfGroups [][]string
	valid := true

	for head := 0; head < len(queue); head++ {
		currID := queue[head]
		op, exists := opsByID[currID]
		if !exists {
			valid = false
			continue
		}
		if !collectOpPerms(op.PermissionKeys, allOfSet, &anyOfGroups) {
			valid = false
		}
		for _, step := range op.Compose {
			if step.Op == "" {
				valid = false
				continue
			}
			if !visited[step.Op] {
				visited[step.Op] = true
				queue = append(queue, step.Op)
			}
		}
	}

	closure := sortedMapKeys(visited)
	allOf := sortedMapKeys(allOfSet)
	return closure, effectivePerms{
		allOf:       allOf,
		anyOfGroups: anyOfGroups,
		valid:       valid && len(allOf) > 0,
	}
}

func sortedMapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func collectOpPerms(pk bizpack.PermissionKeySet, allOfSet map[string]struct{}, anyOfGroups *[][]string) bool {
	if len(pk.AllOf) == 0 {
		return false
	}
	for _, raw := range pk.AllOf {
		k := strings.TrimSpace(raw)
		if k == "" {
			return false
		}
		allOfSet[k] = struct{}{}
	}
	if len(pk.AnyOf) == 0 {
		return true
	}
	group := make([]string, 0, len(pk.AnyOf))
	for _, raw := range pk.AnyOf {
		k := strings.TrimSpace(raw)
		if k == "" {
			return false
		}
		group = append(group, k)
	}
	*anyOfGroups = append(*anyOfGroups, group)
	return true
}

func satisfiesPermissions(ep effectivePerms, held map[string]struct{}) bool {
	for _, k := range ep.allOf {
		if _, ok := held[k]; !ok {
			return false
		}
	}
	for _, group := range ep.anyOfGroups {
		if !hasAnyKey(group, held) {
			return false
		}
	}
	return true
}

func hasAnyKey(group []string, held map[string]struct{}) bool {
	for _, k := range group {
		if _, ok := held[k]; ok {
			return true
		}
	}
	return false
}

func toStringSet(keys []string) map[string]struct{} {
	set := make(map[string]struct{}, len(keys))
	for _, raw := range keys {
		if k := strings.TrimSpace(raw); k != "" {
			set[k] = struct{}{}
		}
	}
	return set
}

func scoreOperation(op *bizpack.Operation, q string) int {
	if matchesNotFor(op, q) {
		return -200
	}
	return scoreDirectFields(op, q) + scoreIntentFields(op, q) + scoreTokensAndBigrams(op, q)
}

func matchesNotFor(op *bizpack.Operation, q string) bool {
	if op.Intents == nil {
		return false
	}
	for _, nf := range op.Intents.NotFor {
		if nfLow := strings.ToLower(strings.TrimSpace(nf)); nfLow != "" && (q == nfLow || strings.Contains(q, nfLow)) {
			return true
		}
	}
	return false
}

func scoreDirectFields(op *bizpack.Operation, q string) int {
	score := 0
	idLow, titleLow, whenLow := strings.ToLower(op.ID), strings.ToLower(op.Title), strings.ToLower(op.WhenToUse)
	switch {
	case idLow == q:
		score += 120
	case strings.Contains(idLow, q):
		score += 60
	}
	switch {
	case titleLow == q:
		score += 110
	case strings.Contains(titleLow, q):
		score += 80
	}
	if strings.Contains(whenLow, q) {
		score += 50
	}
	if strings.Contains(strings.ToLower(op.Aspect), q) || strings.Contains(strings.ToLower(op.Object), q) {
		score += 30
	}
	return score
}

func scoreIntentFields(op *bizpack.Operation, q string) int {
	if op.Intents == nil {
		return 0
	}
	score := 0
	for _, p := range op.Intents.Phrases {
		pLow := strings.ToLower(strings.TrimSpace(p))
		switch {
		case pLow == "":
		case pLow == q:
			score += 100
		case strings.Contains(pLow, q) || strings.Contains(q, pLow):
			score += 75
		}
	}
	for _, ex := range op.Intents.Examples {
		if exLow := strings.ToLower(strings.TrimSpace(ex.Text)); exLow != "" && (strings.Contains(exLow, q) || strings.Contains(q, exLow)) {
			score += 45
		}
	}
	return score
}

func scoreTokensAndBigrams(op *bizpack.Operation, q string) int {
	haystack := strings.ToLower(op.ID + " " + op.Title + " " + op.WhenToUse + " " + op.Aspect)
	if op.Intents != nil {
		for _, p := range op.Intents.Phrases {
			haystack += " " + strings.ToLower(p)
		}
	}
	score := 0
	if tokens := strings.Fields(q); len(tokens) > 1 {
		for _, tok := range tokens {
			if strings.Contains(haystack, tok) {
				score += 20
			}
		}
	}
	for _, bg := range extractBigrams(q) {
		if strings.Contains(haystack, bg) {
			score += 10
		}
	}
	return score
}

func extractBigrams(q string) []string {
	runes := []rune(q)
	if len(runes) < 2 {
		return nil
	}
	seen := make(map[string]struct{}, len(runes)-1)
	out := make([]string, 0, len(runes)-1)
	for i := 0; i < len(runes)-1; i++ {
		if unicode.IsSpace(runes[i]) || unicode.IsSpace(runes[i+1]) {
			continue
		}
		bg := string(runes[i : i+2])
		if _, dup := seen[bg]; !dup {
			seen[bg] = struct{}{}
			out = append(out, bg)
		}
	}
	return out
}
