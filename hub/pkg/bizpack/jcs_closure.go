package bizpack

import (
	"sort"
	"strings"
)

type opClosure struct {
	Operation       Operation                    `json:"operation"`
	Limits          *PackLimits                  `json:"limits,omitempty"`
	Auth            *AuthConfig                  `json:"auth,omitempty"`
	SubOperations   []Operation                  `json:"sub_operations,omitempty"`
	Objects         []Object                     `json:"objects,omitempty"`
	Requests        []Request                    `json:"requests,omitempty"`
	Mappings        []Mapping                    `json:"mappings,omitempty"`
	UploadChannels  []UploadChannel              `json:"upload_channels,omitempty"`
	ValueSets       []ValueSet                   `json:"value_sets,omitempty"`
	Types           map[string]SchemaDef         `json:"types,omitempty"`
	Codecs          map[string]CodecDef          `json:"codecs,omitempty"`
	ContextParams   map[string]ContextParamDef   `json:"context_params,omitempty"`
	HeadersProfiles map[string]map[string]string `json:"headers_profiles,omitempty"`
	Envelopes       map[string]EnvelopeDef       `json:"envelopes,omitempty"`
	Paginations     map[string]PaginationDef     `json:"paginations,omitempty"`
	Exprs           map[string]ExprMacroDef      `json:"exprs,omitempty"`
}

type closureBuilder struct {
	idx             *semanticPackIndex
	includeAuth     bool
	usesCompose     bool
	addedImplicitCP bool
	ops             map[string]Operation
	objects         map[string]Object
	requests        map[string]Request
	mappings        map[string]Mapping
	uploadChannels  map[string]UploadChannel
	valueSets       map[string]ValueSet
	types           map[string]SchemaDef
	codecs          map[string]CodecDef
	contextParams   map[string]ContextParamDef
	headersProfile  map[string]map[string]string
	envelopes       map[string]EnvelopeDef
	paginations     map[string]PaginationDef
	exprs           map[string]ExprMacroDef
}

func (idx *semanticPackIndex) buildOperationClosure(root Operation) opClosure {
	b := &closureBuilder{
		idx:            idx,
		ops:            make(map[string]Operation),
		objects:        make(map[string]Object),
		requests:       make(map[string]Request),
		mappings:       make(map[string]Mapping),
		uploadChannels: make(map[string]UploadChannel),
		valueSets:      make(map[string]ValueSet),
		types:          make(map[string]SchemaDef),
		codecs:         make(map[string]CodecDef),
		contextParams:  make(map[string]ContextParamDef),
		headersProfile: make(map[string]map[string]string),
		envelopes:      make(map[string]EnvelopeDef),
		paginations:    make(map[string]PaginationDef),
		exprs:          make(map[string]ExprMacroDef),
	}
	b.visitOperation(root)

	subOps := make([]Operation, 0, len(b.ops))
	for id, op := range b.ops {
		if id != root.ID {
			subOps = append(subOps, op)
		}
	}
	sort.Slice(subOps, func(i, j int) bool { return subOps[i].ID < subOps[j].ID })

	var limits *PackLimits
	if len(b.requests) > 0 || b.usesCompose {
		limCopy := idx.limits
		limits = &limCopy
	}
	var auth *AuthConfig
	if b.includeAuth {
		authCopy := idx.auth
		auth = &authCopy
	}

	return opClosure{
		Operation:       root,
		Limits:          limits,
		Auth:            auth,
		SubOperations:   subOps,
		Objects:         sortedValues(b.objects),
		Requests:        sortedValues(b.requests),
		Mappings:        sortedValues(b.mappings),
		UploadChannels:  sortedValues(b.uploadChannels),
		ValueSets:       sortedValues(b.valueSets),
		Types:           nonEmptyMap(b.types),
		Codecs:          nonEmptyMap(b.codecs),
		ContextParams:   nonEmptyMap(b.contextParams),
		HeadersProfiles: nonEmptyMap(b.headersProfile),
		Envelopes:       nonEmptyMap(b.envelopes),
		Paginations:     nonEmptyMap(b.paginations),
		Exprs:           nonEmptyMap(b.exprs),
	}
}

func (b *closureBuilder) visitOperation(op Operation) {
	if _, seen := b.ops[op.ID]; seen {
		return
	}
	b.ops[op.ID] = op
	ns := sharedNamespace(op.ID)

	if len(op.PermissionKeys.AllOf) > 0 || len(op.PermissionKeys.AnyOf) > 0 {
		b.includeManifestAuth()
	}
	b.addObject(op.Object)
	b.walkSchema(op.Input)
	b.walkSchema(op.OutputSchema)
	for _, eff := range op.Effects {
		b.addObject(eff.Object)
		b.scanExpr(eff.ProducesKey, ns)
	}
	for _, req := range op.Requires {
		b.scanExpr(req.RuntimeExpr, ns)
	}
	b.visitPrepare(op.Prepare, ns)
	for _, r := range op.Rules {
		b.scanExpr(r.Expr, ns)
	}
	if op.Precheck != nil {
		b.scanExpr(op.Precheck.Expect, ns)
	}
	b.visitCommit(op.Commit, ns)
	if op.Readback != nil {
		b.addRequest(op.Readback.Call)
		b.scanExprMap(op.Readback.With, ns)
		b.scanExpr(op.Readback.Expect, ns)
	}
	if len(op.Compose) > 0 {
		b.usesCompose = true
	}
	for _, step := range op.Compose {
		b.scanExpr(step.When, ns)
		b.scanExpr(step.Foreach, ns)
		b.scanExprMap(step.With, ns)
		if sub, ok := b.idx.operations[step.Op]; ok {
			b.visitOperation(sub)
		}
	}
	for _, rec := range op.Recommend {
		b.scanExpr(rec.When, ns)
	}
	b.scanExpr(op.OutputExpr, ns)
}

func (b *closureBuilder) includeManifestAuth() {
	if b.includeAuth {
		return
	}
	b.includeAuth = true
	b.addRequest(b.idx.auth.PermissionKeysRequest)
	b.scanExpr(b.idx.auth.UserIDExpr, "")
	b.scanExpr(b.idx.auth.KeysExpr, "")
}

func (b *closureBuilder) visitPrepare(prep *PrepareSpec, ns string) {
	if prep == nil {
		return
	}
	b.scanExpr(prep.When, ns)
	for _, st := range prep.Steps {
		b.scanExpr(st.When, ns)
		b.addRequest(st.Call)
		b.scanExprMap(st.With, ns)
		b.scanExpr(st.Let, ns)
		if st.Select != nil {
			b.scanExpr(st.Select.From, ns)
			b.scanExpr(st.Select.Where, ns)
		}
	}
}

func (b *closureBuilder) visitCommit(c *CommitSpec, ns string) {
	if c == nil {
		return
	}
	b.addRequest(c.Call)
	b.addRequest(c.LoadCall)
	b.scanExprMap(c.With, ns)
	b.scanExprMap(c.LoadWith, ns)
	b.scanExpr(c.OutputExpr, ns)
	for _, p := range c.Patch {
		b.scanExpr(p.Value, ns)
		b.scanExpr(p.MergeBy, ns)
		b.scanExpr(p.When, ns)
	}
	for _, pa := range c.PreserveAssert {
		b.scanExpr(pa, ns)
	}
}

func (b *closureBuilder) addObject(id string) {
	obj, ok := claimEntry(id, b.objects, b.idx.objects)
	if !ok {
		return
	}
	ns := sharedNamespace(obj.ID)
	for _, fName := range sortedMapKeys(obj.Fields) {
		f := obj.Fields[fName]
		b.walkSchema(&f)
	}
	for _, relName := range sortedMapKeys(obj.Relations) {
		rel := obj.Relations[relName]
		if !rel.OutOfScope {
			b.addObject(rel.To)
		}
		b.addRequest(rel.LoadRequest)
		b.scanExprMap(rel.Bind, ns)
	}
}

func (b *closureBuilder) addRequest(id string) {
	req, ok := claimEntry(id, b.requests, b.idx.requests)
	if !ok {
		return
	}
	b.addImplicitRequestContextParams()
	ns := sharedNamespace(req.ID)

	envID := req.Envelope
	if envID == "" {
		envID = b.idx.defaults.Envelope
	}
	b.addEnvelope(envID)

	hpID := req.HeadersProfile
	if hpID == "" {
		hpID = b.idx.defaults.HeadersProfile
	}
	b.addHeadersProfile(hpID)
	b.addPagination(req.Pagination)

	b.walkSchema(req.Params)
	b.scanExprMap(req.PathParams, ns)
	b.scanExprMap(req.Headers, ns)
	b.scanExprMap(req.Query, ns)
	if req.Body != nil {
		b.scanExprMap(req.Body.Fields, ns)
		b.scanExpr(req.Body.RawExpr, ns)
	}
	if req.Response != nil {
		b.addMapping(req.Response.Mapping)
		b.addMapping(req.Response.ItemMapping)
		b.walkSchema(req.Response.DataSchema)
	}
}

func (b *closureBuilder) addImplicitRequestContextParams() {
	if b.addedImplicitCP {
		return
	}
	b.addedImplicitCP = true
	for _, cid := range sortedMapKeys(b.idx.contextParams) {
		cp := b.idx.contextParams[cid]
		if cp.Header != "" || cp.Query != "" || cp.Required {
			b.contextParams[cid] = cp
		}
	}
}

func (b *closureBuilder) addMapping(id string) {
	m, ok := claimEntry(id, b.mappings, b.idx.mappings)
	if !ok {
		return
	}
	b.addObject(m.Object)
	for _, fk := range sortedMapKeys(m.Fields) {
		b.addCodec(m.Fields[fk].Codec)
	}
}

func (b *closureBuilder) addUploadChannel(id string) {
	uc, ok := claimEntry(id, b.uploadChannels, b.idx.uploadChannels)
	if !ok {
		return
	}
	ns := sharedNamespace(uc.ID)
	b.addRequest(uc.PresignRequest)
	b.addRequest(uc.UploadRequest)
	b.scanExpr(uc.UploadURLExpr, ns)
	b.scanExprMap(uc.Headers, ns)
	b.scanExprMap(uc.FormFields, ns)
	b.scanExpr(uc.ObjectURLExpr, ns)
}

func (b *closureBuilder) addValueSet(id string) {
	vs, ok := claimEntry(id, b.valueSets, b.idx.valueSets)
	if !ok {
		return
	}
	ns := sharedNamespace(vs.ID)
	b.addRequest(vs.LoadRequest)
	b.scanExpr(vs.ItemsExpr, ns)
	b.scanExpr(vs.ValueExpr, ns)
	b.scanExpr(vs.LabelExpr, ns)
}

func (b *closureBuilder) addType(id string) {
	if t, ok := claimEntry(id, b.types, b.idx.types); ok {
		b.walkSchema(&t)
	}
}

func (b *closureBuilder) addCodec(id string) {
	claimEntry(id, b.codecs, b.idx.codecs)
}

func (b *closureBuilder) addContextRef(ref string) {
	if ref == "" {
		return
	}
	trimmed := strings.TrimPrefix(ref, "context_param:")
	if _, exists := b.idx.contextParams[trimmed]; exists {
		claimEntry(trimmed, b.contextParams, b.idx.contextParams)
		return
	}
	if cids, ok := b.idx.rawContextIDs[trimmed]; ok {
		for _, cid := range cids {
			claimEntry(cid, b.contextParams, b.idx.contextParams)
		}
		return
	}
	if dot := strings.LastIndex(ref, "."); dot > 0 {
		b.addObject(ref[:dot])
	}
}

func (b *closureBuilder) addHeadersProfile(id string) {
	if hp, ok := claimEntry(id, b.headersProfile, b.idx.headersProfile); ok {
		b.scanExprMap(hp, sharedNamespace(id))
	}
}

func (b *closureBuilder) addEnvelope(id string) {
	env, ok := claimEntry(id, b.envelopes, b.idx.envelopes)
	if !ok {
		return
	}
	ns := sharedNamespace(id)
	b.scanExpr(env.Success, ns)
	b.scanExpr(env.Data, ns)
	b.scanExpr(env.Error, ns)
	for _, er := range env.Errors {
		b.scanExpr(er.When, ns)
	}
}

func (b *closureBuilder) addPagination(id string) {
	pg, ok := claimEntry(id, b.paginations, b.idx.paginations)
	if !ok {
		return
	}
	ns := sharedNamespace(id)
	b.scanExpr(pg.ItemsExpr, ns)
	b.scanExpr(pg.TotalExpr, ns)
	b.scanExpr(pg.NextCursorExpr, ns)
}

func (b *closureBuilder) addExprMacro(id string) {
	if m, ok := claimEntry(id, b.exprs, b.idx.exprs); ok {
		b.scanExpr(m.Expr, sharedNamespace(id))
	}
}

func (b *closureBuilder) walkSchema(s *SchemaDef) {
	if s == nil {
		return
	}
	if strings.HasPrefix(s.Ref, "type:") {
		b.addType(strings.TrimPrefix(s.Ref, "type:"))
	} else if strings.HasPrefix(s.Ref, "value_set:") {
		b.addValueSet(strings.TrimPrefix(s.Ref, "value_set:"))
	}
	b.addUploadChannel(s.XUploadChannel)
	b.addContextRef(s.XFromContext)
	for _, k := range sortedMapKeys(s.Properties) {
		prop := s.Properties[k]
		b.walkSchema(&prop)
	}
	if s.Items != nil {
		b.walkSchema(s.Items)
	}
}

func (b *closureBuilder) scanExprMap(m map[string]string, callerNS string) {
	for _, k := range sortedMapKeys(m) {
		b.scanExpr(m[k], callerNS)
	}
}

func (b *closureBuilder) scanExpr(expr, callerNS string) {
	if expr == "" {
		return
	}
	tokens, err := tokenizeCEL(expr)
	if err != nil {
		return
	}
	for i := 0; i < len(tokens); i++ {
		if tokens[i].kind != tokIdent {
			continue
		}
		if i > 0 && tokens[i-1].kind == tokPunct && tokens[i-1].text == "." {
			continue
		}
		if tokens[i].text == "ctx" && i+2 < len(tokens) &&
			tokens[i+1].kind == tokPunct && tokens[i+1].text == "." &&
			tokens[i+2].kind == tokIdent {
			b.addContextRef(tokens[i+2].text)
			continue
		}
		name, endIdx := collectDottedCall(tokens, i)
		if endIdx < 0 {
			continue
		}
		if (name == "codec_encode" || name == "codec_decode") && endIdx+2 < len(tokens) && tokens[endIdx+2].kind == tokString {
			b.addCodec(unquoteCELString(tokens[endIdx+2].text))
		} else if (name == "mapping_encode" || name == "mapping_decode") && endIdx+2 < len(tokens) && tokens[endIdx+2].kind == tokString {
			b.addMapping(unquoteCELString(tokens[endIdx+2].text))
		} else if cm, err := b.idx.macros.resolve(name, callerNS); err == nil && cm != nil {
			b.addExprMacro(cm.canonID)
		}
	}
}

func collectDottedCall(tokens []celToken, start int) (string, int) {
	parts := []string{tokens[start].text}
	end := start
	for end+2 < len(tokens) && tokens[end+1].kind == tokPunct && tokens[end+1].text == "." && tokens[end+2].kind == tokIdent {
		parts = append(parts, tokens[end+2].text)
		end += 2
	}
	if end+1 < len(tokens) && tokens[end+1].kind == tokPunct && tokens[end+1].text == "(" {
		return strings.Join(parts, "."), end
	}
	return "", -1
}

func unquoteCELString(lit string) string {
	s := lit
	if len(s) > 0 && (s[0] == 'r' || s[0] == 'R') {
		s = s[1:]
	}
	for _, q := range []string{`"""`, `'''`, `"`, `'`} {
		if len(s) >= 2*len(q) && strings.HasPrefix(s, q) && strings.HasSuffix(s, q) {
			return s[len(q) : len(s)-len(q)]
		}
	}
	return s
}

func claimEntry[T any](id string, dst, src map[string]T) (T, bool) {
	var zero T
	if id == "" {
		return zero, false
	}
	if _, seen := dst[id]; seen {
		return zero, false
	}
	v, ok := src[id]
	if !ok {
		return zero, false
	}
	dst[id] = v
	return v, true
}

func sortedValues[T any](m map[string]T) []T {
	if len(m) == 0 {
		return nil
	}
	keys := sortedMapKeys(m)
	out := make([]T, 0, len(keys))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}

func nonEmptyMap[V any](m map[string]V) map[string]V {
	if len(m) == 0 {
		return nil
	}
	return m
}
