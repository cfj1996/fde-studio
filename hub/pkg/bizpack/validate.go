package bizpack

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	defaultComposeMaxDepth     = 2
	defaultForeachMax          = 50
	defaultMaxWritesPerConfirm = 50
	hardMaxComposeDepth        = 2
	hardMaxForeach             = 50
	hardMaxWritesPerConfirm    = 50
	composeWriteCap            = 1_000_000_000
)

var (
	packIDPattern       = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	resourceIDPattern   = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	sharedTypeIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*\.[A-Za-z][A-Za-z0-9_]*$`)
	localIDPattern      = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
)

type packIndex struct {
	scopes            map[string]ScopeItem
	shared            map[string]Shared
	sharedTypes       map[string]SchemaDef
	sharedTypePaths   map[string]string
	sharedCodecs      map[string]CodecDef
	sharedContext     map[string]ContextParamDef
	rawContextKeys    map[string]bool
	sharedHeaders     map[string]map[string]string
	sharedEnvelopes   map[string]EnvelopeDef
	sharedPaginations map[string]PaginationDef
	sharedExprs       map[string]ExprMacroDef
	requests          map[string]Request
	uploadChannels    map[string]UploadChannel
	valueSets         map[string]ValueSet
	objects           map[string]Object
	mappings          map[string]Mapping
	operations        map[string]Operation
	uiSections        map[string]UISection
	uiViews           map[string]UIView
	evidence          map[string]Evidence
	conflicts         map[string]Conflict
}

func newPackIndex() *packIndex {
	return &packIndex{
		scopes:            make(map[string]ScopeItem),
		shared:            make(map[string]Shared),
		sharedTypes:       make(map[string]SchemaDef),
		sharedTypePaths:   make(map[string]string),
		sharedCodecs:      make(map[string]CodecDef),
		sharedContext:     make(map[string]ContextParamDef),
		rawContextKeys:    make(map[string]bool),
		sharedHeaders:     make(map[string]map[string]string),
		sharedEnvelopes:   make(map[string]EnvelopeDef),
		sharedPaginations: make(map[string]PaginationDef),
		sharedExprs:       make(map[string]ExprMacroDef),
		requests:          make(map[string]Request),
		uploadChannels:    make(map[string]UploadChannel),
		valueSets:         make(map[string]ValueSet),
		objects:           make(map[string]Object),
		mappings:          make(map[string]Mapping),
		operations:        make(map[string]Operation),
		uiSections:        make(map[string]UISection),
		uiViews:           make(map[string]UIView),
		evidence:          make(map[string]Evidence),
		conflicts:         make(map[string]Conflict),
	}
}

func elemKey(id string, idx int) string {
	if id != "" {
		return id
	}
	return fmt.Sprintf("#%d", idx)
}

// Validate checks ID naming, uniqueness, 6-layer reference reachability, DAG acyclicity,
// compose amplification limits, codec/mapping invariants, and safety redlines on p,
// returning issues sorted by (Path, Code, Message).
func Validate(p *Pack) []Issue {
	var c issueCollector
	if p == nil {
		c.add(CodeInvalidID, "manifest", "pack is nil")
		return c.sorted()
	}

	idx := indexAndValidateIDs(p, &c)
	validateManifestLimits(p.Manifest.Limits, &c)
	validateCodecAndMappingDefs(p, &c)
	validateReferences(p, idx, &c)
	validateSafetyInvariants(p, idx, &c)
	validateComposeDAG(p, idx, &c)
	validateSharedTypeAliasCycles(idx, &c)
	checkAllExprs(p, idx, &c)
	validateFlowLangModules(p, &c)
	return c.sorted()
}

func validateManifestLimits(limits PackLimits, c *issueCollector) {
	if limits.ComposeMaxDepth < 0 || limits.ComposeMaxDepth > hardMaxComposeDepth {
		c.addf(CodeComposeLimitExceeded, "manifest.limits.compose_max_depth",
			"compose_max_depth %d must be within [0, %d]", limits.ComposeMaxDepth, hardMaxComposeDepth)
	}
	if limits.ForeachMax < 0 || limits.ForeachMax > hardMaxForeach {
		c.addf(CodeComposeLimitExceeded, "manifest.limits.foreach_max",
			"foreach_max %d must be within [0, %d]", limits.ForeachMax, hardMaxForeach)
	}
	if limits.MaxWritesPerConfirm < 0 || limits.MaxWritesPerConfirm > hardMaxWritesPerConfirm {
		c.addf(CodeComposeLimitExceeded, "manifest.limits.max_writes_per_confirm",
			"max_writes_per_confirm %d must be within [0, %d]", limits.MaxWritesPerConfirm, hardMaxWritesPerConfirm)
	}
}

func indexAndValidateIDs(p *Pack, c *issueCollector) *packIndex {
	idx := newPackIndex()
	indexManifestIDs(p.Manifest, idx, c)
	indexSharedIDs(p.Shared, idx, c)
	registerResourceSlice(p.Requests, "requests", func(r Request) string { return r.ID }, idx.requests, c)
	registerResourceSlice(p.UploadChannels, "upload_channels", func(u UploadChannel) string { return u.ID }, idx.uploadChannels, c)
	registerResourceSlice(p.ValueSets, "value_sets", func(v ValueSet) string { return v.ID }, idx.valueSets, c)
	registerResourceSlice(p.Objects, "objects", func(o Object) string { return o.ID }, idx.objects, c)
	registerResourceSlice(p.Mappings, "mappings", func(m Mapping) string { return m.ID }, idx.mappings, c)
	registerResourceSlice(p.Operations, "operations", func(o Operation) string { return o.ID }, idx.operations, c)
	registerResourceSlice(p.UISections, "ui_sections", func(u UISection) string { return u.ID }, idx.uiSections, c)
	registerResourceSlice(p.UIViews, "ui_views", func(v UIView) string { return v.ID }, idx.uiViews, c)
	registerResourceSlice(p.Evidence, "evidence", func(e Evidence) string { return e.ID }, idx.evidence, c)
	registerResourceSlice(p.Conflicts, "conflicts", func(cf Conflict) string { return cf.ID }, idx.conflicts, c)
	validateNestedLocalIDs(p, c)
	return idx
}

func indexManifestIDs(m Manifest, idx *packIndex, c *issueCollector) {
	if !packIDPattern.MatchString(m.ID) && !scopedPkgPattern.MatchString(m.ID) {
		c.addf(CodeInvalidID, "manifest.id", "pack.id %q must match ^[a-z][a-z0-9-]*$ or @org/pkg", m.ID)
	}
	for i, sc := range m.Scope {
		path := fmt.Sprintf("manifest.scope[%s]", elemKey(sc.ID, i))
		if !localIDPattern.MatchString(sc.ID) {
			c.addf(CodeInvalidID, path+".id", "scope id %q must match ^[a-z][a-z0-9_-]*$", sc.ID)
			continue
		}
		if _, dup := idx.scopes[sc.ID]; dup {
			c.addf(CodeDuplicateID, path+".id", "duplicate scope id %q", sc.ID)
			continue
		}
		idx.scopes[sc.ID] = sc
	}
}

func registerResourceSlice[T any](items []T, prefix string, idFn func(T) string, dst map[string]T, c *issueCollector) {
	for i, item := range items {
		id := idFn(item)
		path := fmt.Sprintf("%s[%s].id", prefix, elemKey(id, i))
		if !resourceIDPattern.MatchString(id) {
			c.addf(CodeInvalidID, path, "resource id %q must match <namespace>.<name> without kind prefix", id)
			continue
		}
		if _, dup := dst[id]; dup {
			c.addf(CodeDuplicateID, path, "duplicate %s id %q", prefix, id)
			continue
		}
		dst[id] = item
	}
}

func indexSharedIDs(sharedList []Shared, idx *packIndex, c *issueCollector) {
	registerResourceSlice(sharedList, "shared", func(s Shared) string { return s.ID }, idx.shared, c)
	for i, s := range sharedList {
		base := fmt.Sprintf("shared[%s]", elemKey(s.ID, i))
		registerSharedSubMap(s.ID, base+".types", s.Types, sharedTypeIDPattern, idx.sharedTypes, idx.sharedTypePaths, c)
		registerSharedSubMap(s.ID, base+".codecs", s.Codecs, resourceIDPattern, idx.sharedCodecs, nil, c)
		registerSharedSubMap(s.ID, base+".context_params", s.ContextParams, resourceIDPattern, idx.sharedContext, nil, c)
		for k := range s.ContextParams {
			if k != "" {
				idx.rawContextKeys[k] = true
			}
		}
		registerSharedSubMap(s.ID, base+".headers_profiles", s.HeadersProfiles, resourceIDPattern, idx.sharedHeaders, nil, c)
		registerSharedSubMap(s.ID, base+".envelopes", s.Envelopes, resourceIDPattern, idx.sharedEnvelopes, nil, c)
		registerSharedSubMap(s.ID, base+".paginations", s.Paginations, resourceIDPattern, idx.sharedPaginations, nil, c)
		registerSharedSubMap(s.ID, base+".exprs", s.Exprs, resourceIDPattern, idx.sharedExprs, nil, c)
	}
}

func registerSharedSubMap[V any](sharedID, basePath string, m map[string]V, pat *regexp.Regexp, dst map[string]V, paths map[string]string, c *issueCollector) {
	for _, subKey := range sortedMapKeys(m) {
		path := fmt.Sprintf("%s[%s]", basePath, subKey)
		canon := SharedCanonicalID(sharedID, subKey)
		if subKey == "" || !pat.MatchString(canon) {
			c.addf(CodeInvalidID, path, "shared item %q (canonical %q) has invalid identifier format", subKey, canon)
			continue
		}
		if _, dup := dst[canon]; dup {
			c.addf(CodeDuplicateID, path, "duplicate canonical shared id %q", canon)
			continue
		}
		dst[canon] = m[subKey]
		if paths != nil {
			paths[canon] = path
		}
	}
}

func validateNestedLocalIDs(p *Pack, c *issueCollector) {
	for i, op := range p.Operations {
		opBase := fmt.Sprintf("operations[%s]", elemKey(op.ID, i))
		validateLocalSliceIDs(op.Rules, opBase+".rules", func(r RuleDef) string { return r.ID }, c)
		if op.Prepare != nil {
			validateLocalSliceIDs(op.Prepare.Steps, opBase+".prepare.steps", func(s PrepareStep) string { return s.ID }, c)
		}
		validateLocalSliceIDs(op.Compose, opBase+".compose", func(s ComposeStep) string { return s.ID }, c)
		validateLocalSliceIDs(op.Requires, opBase+".requires", func(r Requirement) string { return r.ID }, c)
		validateLocalSliceIDs(op.Recommend, opBase+".recommend", func(r RecommendItem) string { return r.ID }, c)
	}
	for i, ui := range p.UISections {
		if ui.Overrides != nil {
			uiBase := fmt.Sprintf("ui_sections[%s].overrides.legacy_pages", elemKey(ui.ID, i))
			validateLocalSliceIDs(ui.Overrides.LegacyPages, uiBase, func(l UILegacyPageLink) string { return l.ID }, c)
		}
	}
}

func validateLocalSliceIDs[T any](items []T, prefix string, idFn func(T) string, c *issueCollector) {
	seen := make(map[string]struct{}, len(items))
	for i, item := range items {
		id := idFn(item)
		path := fmt.Sprintf("%s[%s].id", prefix, elemKey(id, i))
		if !localIDPattern.MatchString(id) {
			c.addf(CodeInvalidID, path, "local id %q must match ^[a-z][a-z0-9_-]*$", id)
			continue
		}
		if _, dup := seen[id]; dup {
			c.addf(CodeDuplicateID, path, "duplicate local id %q in %s", id, prefix)
			continue
		}
		seen[id] = struct{}{}
	}
}

func validateComposeDAG(p *Pack, idx *packIndex, c *issueCollector) {
	for i, op := range p.Operations {
		if len(op.Compose) > 0 {
			validateIntraComposeDependsOn(op, elemKey(op.ID, i), c)
		}
	}
	m := newComposeMetrics(p.Manifest.Limits, len(idx.operations))
	validateComposeStepLimits(p.Operations, m.defaultForeachMax, c)
	for _, opID := range sortedMapKeys(idx.operations) {
		if m.state[opID] == 0 {
			visitComposeOp(opID, idx, m, c)
		}
	}
}

func validateComposeStepLimits(ops []Operation, limitForeach int, c *issueCollector) {
	for i, op := range ops {
		opKey := elemKey(op.ID, i)
		for j, step := range op.Compose {
			if step.ForeachMax < 0 || step.ForeachMax > limitForeach {
				stepPath := fmt.Sprintf("operations[%s].compose[%s].foreach_max", opKey, elemKey(step.ID, j))
				c.addf(CodeComposeLimitExceeded, stepPath,
					"step foreach_max %d must be within [0, %d]", step.ForeachMax, limitForeach)
			}
		}
	}
}

func validateIntraComposeDependsOn(op Operation, opKey string, c *issueCollector) {
	stepsByID := make(map[string]ComposeStep, len(op.Compose))
	for _, s := range op.Compose {
		if s.ID != "" {
			stepsByID[s.ID] = s
		}
	}
	state := make(map[string]uint8, len(stepsByID))
	var visit func(stepID string)
	visit = func(stepID string) {
		state[stepID] = 1
		step := stepsByID[stepID]
		for j, dep := range step.DependsOn {
			if _, ok := stepsByID[dep]; !ok {
				continue
			}
			if state[dep] == 1 {
				c.addf(CodeCycleDetected, fmt.Sprintf("operations[%s].compose[%s].depends_on[%d]", opKey, stepID, j),
					"compose step depends_on cycle %q -> %q", stepID, dep)
			} else if state[dep] == 0 {
				visit(dep)
			}
		}
		state[stepID] = 2
	}
	for _, s := range op.Compose {
		if s.ID != "" && state[s.ID] == 0 {
			visit(s.ID)
		}
	}
}

type composeMetrics struct {
	maxDepth          int
	defaultForeachMax int
	maxWrites         int64
	writeCap          int64
	state             map[string]uint8
	tainted           map[string]bool
	depth             map[string]int
	writes            map[string]int64
}

func clampLimit(val, def, ceiling int) int {
	if val <= 0 {
		return def
	}
	if val > ceiling {
		return ceiling
	}
	return val
}

func newComposeMetrics(limits PackLimits, n int) *composeMetrics {
	return &composeMetrics{
		maxDepth:          clampLimit(limits.ComposeMaxDepth, defaultComposeMaxDepth, hardMaxComposeDepth),
		defaultForeachMax: clampLimit(limits.ForeachMax, defaultForeachMax, hardMaxForeach),
		maxWrites:         int64(clampLimit(limits.MaxWritesPerConfirm, defaultMaxWritesPerConfirm, hardMaxWritesPerConfirm)),
		writeCap:          composeWriteCap,
		state:             make(map[string]uint8, n),
		tainted:           make(map[string]bool, n),
		depth:             make(map[string]int, n),
		writes:            make(map[string]int64, n),
	}
}

func visitComposeOp(opID string, idx *packIndex, m *composeMetrics, c *issueCollector) (int, int64, bool) {
	if m.state[opID] == 2 {
		return m.depth[opID], m.writes[opID], m.tainted[opID]
	}
	op := idx.operations[opID]
	m.state[opID] = 1
	baseWrites := directOpWrites(op)
	if len(op.Compose) == 0 {
		m.state[opID], m.depth[opID], m.writes[opID] = 2, 0, baseWrites
		return 0, baseWrites, false
	}

	maxChildDepth, totalWrites, hasCycle := 0, baseWrites, false
	for i, step := range op.Compose {
		stepPath := fmt.Sprintf("operations[%s].compose[%s]", opID, elemKey(step.ID, i))
		mult := stepForeachMultiplier(step, m.defaultForeachMax)
		if _, exists := idx.operations[step.Op]; !exists {
			continue
		}
		if m.state[step.Op] == 1 {
			c.addf(CodeCycleDetected, stepPath+".op", "compose cycle detected: %q -> %q", opID, step.Op)
			hasCycle = true
			continue
		}
		cDepth, cWrites, cCyclic := visitComposeOp(step.Op, idx, m, c)
		if cCyclic {
			hasCycle = true
			continue
		}
		if cDepth > maxChildDepth {
			maxChildDepth = cDepth
		}
		totalWrites = saturatingAdd(totalWrites, saturatingMul(mult, cWrites, m.writeCap), m.writeCap)
	}

	myDepth := 1 + maxChildDepth
	m.state[opID], m.tainted[opID], m.depth[opID], m.writes[opID] = 2, hasCycle, myDepth, totalWrites
	if !hasCycle {
		composePath := fmt.Sprintf("operations[%s].compose", opID)
		if myDepth > m.maxDepth {
			c.addf(CodeComposeLimitExceeded, composePath, "compose depth %d exceeds compose_max_depth %d", myDepth, m.maxDepth)
		}
		if totalWrites > m.maxWrites {
			c.addf(CodeComposeLimitExceeded, composePath, "expanded max writes %d exceeds max_writes_per_confirm %d", totalWrites, m.maxWrites)
		}
	}
	return myDepth, totalWrites, hasCycle
}

func directOpWrites(op Operation) int64 {
	if op.Commit != nil {
		return 1
	}
	return 0
}

func stepForeachMultiplier(step ComposeStep, limitForeach int) int64 {
	if step.Foreach == "" {
		return 1
	}
	if step.ForeachMax <= 0 {
		return int64(limitForeach)
	}
	if step.ForeachMax > composeWriteCap {
		return composeWriteCap
	}
	return int64(step.ForeachMax)
}

func saturatingMul(a, b, capVal int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	if a > capVal/b {
		return capVal
	}
	return a * b
}

func saturatingAdd(a, b, capVal int64) int64 {
	if a >= capVal || b >= capVal || a > capVal-b {
		return capVal
	}
	return a + b
}

func validateSharedTypeAliasCycles(idx *packIndex, c *issueCollector) {
	state := make(map[string]uint8, len(idx.sharedTypes))
	var visit func(typeID string)
	visit = func(typeID string) {
		state[typeID] = 1
		def := idx.sharedTypes[typeID]
		if strings.HasPrefix(def.Ref, "type:") {
			target := strings.TrimPrefix(def.Ref, "type:")
			if _, exists := idx.sharedTypes[target]; exists {
				if state[target] == 1 {
					c.addf(CodeCycleDetected, idx.sharedTypePaths[typeID]+".$ref", "cyclic shared type alias %q -> %q", typeID, target)
				} else if state[target] == 0 {
					visit(target)
				}
			}
		}
		state[typeID] = 2
	}
	for _, typeID := range sortedMapKeys(idx.sharedTypes) {
		if state[typeID] == 0 {
			visit(typeID)
		}
	}
}
