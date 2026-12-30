package bizpack

import (
	"sort"
	"strings"
)

type opClosure struct {
	Operation       Operation                    `json:"operation"`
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
	idx            *semanticPackIndex
	ops            map[string]Operation
	objects        map[string]Object
	requests       map[string]Request
	mappings       map[string]Mapping
	uploadChannels map[string]UploadChannel
	valueSets      map[string]ValueSet
	types          map[string]SchemaDef
	codecs         map[string]CodecDef
	contextParams  map[string]ContextParamDef
	headersProfile map[string]map[string]string
	envelopes      map[string]EnvelopeDef
	paginations    map[string]PaginationDef
	exprs          map[string]ExprMacroDef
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

	return opClosure{
		Operation:       root,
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

	b.addObject(op.Object)
	b.walkSchema(op.Input)
	b.walkSchema(op.OutputSchema)
	for _, eff := range op.Effects {
		b.addObject(eff.Object)
	}
	for _, req := range op.Requires {
		b.scanExpr(req.RuntimeExpr)
	}
	b.visitPrepare(op.Prepare)
	for _, r := range op.Rules {
		b.scanExpr(r.Expr)
	}
	if op.Precheck != nil {
		b.scanExpr(op.Precheck.Expect)
	}
	b.visitCommit(op.Commit)
	if op.Readback != nil {
		b.addRequest(op.Readback.Call)
		b.scanExprMap(op.Readback.With)
		b.scanExpr(op.Readback.Expect)
	}
	for _, step := range op.Compose {
		b.scanExpr(step.When)
		b.scanExpr(step.Foreach)
		b.scanExprMap(step.With)
		if sub, ok := b.idx.operations[step.Op]; ok {
			b.visitOperation(sub)
		}
	}
	b.scanExpr(op.OutputExpr)
}

func (b *closureBuilder) visitPrepare(prep *PrepareSpec) {
	if prep == nil {
		return
	}
	b.scanExpr(prep.When)
	for _, st := range prep.Steps {
		b.scanExpr(st.When)
		b.addRequest(st.Call)
		b.scanExprMap(st.With)
		b.scanExpr(st.Let)
		if st.Select != nil {
			b.scanExpr(st.Select.From)
			b.scanExpr(st.Select.Where)
		}
	}
}

func (b *closureBuilder) visitCommit(c *CommitSpec) {
	if c == nil {
		return
	}
	b.addRequest(c.Call)
	b.addRequest(c.LoadCall)
	b.scanExprMap(c.With)
	b.scanExprMap(c.LoadWith)
	b.scanExpr(c.OutputExpr)
	for _, p := range c.Patch {
		b.scanExpr(p.Value)
		b.scanExpr(p.MergeBy)
		b.scanExpr(p.When)
	}
	for _, pa := range c.PreserveAssert {
		b.scanExpr(pa)
	}
}

func (b *closureBuilder) addObject(id string) {
	obj, ok := claimEntry(id, b.objects, b.idx.objects)
	if !ok {
		return
	}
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
		b.scanExprMap(rel.Bind)
	}
}

func (b *closureBuilder) addRequest(id string) {
	req, ok := claimEntry(id, b.requests, b.idx.requests)
	if !ok {
		return
	}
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
	b.scanExprMap(req.PathParams)
	b.scanExprMap(req.Headers)
	b.scanExprMap(req.Query)
	if req.Body != nil {
		b.scanExprMap(req.Body.Fields)
		b.scanExpr(req.Body.RawExpr)
	}
	if req.Response != nil {
		b.addMapping(req.Response.Mapping)
		b.addMapping(req.Response.ItemMapping)
		b.walkSchema(req.Response.DataSchema)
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
	b.addRequest(uc.PresignRequest)
	b.addRequest(uc.UploadRequest)
	b.scanExpr(uc.UploadURLExpr)
	b.scanExprMap(uc.Headers)
	b.scanExprMap(uc.FormFields)
	b.scanExpr(uc.ObjectURLExpr)
}

func (b *closureBuilder) addValueSet(id string) {
	vs, ok := claimEntry(id, b.valueSets, b.idx.valueSets)
	if !ok {
		return
	}
	b.addRequest(vs.LoadRequest)
	b.scanExpr(vs.ItemsExpr)
	b.scanExpr(vs.ValueExpr)
	b.scanExpr(vs.LabelExpr)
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
	if _, ok := claimEntry(trimmed, b.contextParams, b.idx.contextParams); ok {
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
		b.scanExprMap(hp)
	}
}

func (b *closureBuilder) addEnvelope(id string) {
	env, ok := claimEntry(id, b.envelopes, b.idx.envelopes)
	if !ok {
		return
	}
	b.scanExpr(env.Success)
	b.scanExpr(env.Data)
	b.scanExpr(env.Error)
	for _, er := range env.Errors {
		b.scanExpr(er.When)
	}
}

func (b *closureBuilder) addPagination(id string) {
	pg, ok := claimEntry(id, b.paginations, b.idx.paginations)
	if !ok {
		return
	}
	b.scanExpr(pg.ItemsExpr)
	b.scanExpr(pg.TotalExpr)
	b.scanExpr(pg.NextCursorExpr)
}

func (b *closureBuilder) addExprMacro(id string) {
	if m, ok := claimEntry(id, b.exprs, b.idx.exprs); ok {
		b.scanExpr(m.Expr)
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

func (b *closureBuilder) scanExprMap(m map[string]string) {
	for _, k := range sortedMapKeys(m) {
		b.scanExpr(m[k])
	}
}

func (b *closureBuilder) scanExpr(expr string) {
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
		name, endIdx := collectDottedCall(tokens, i)
		if endIdx < 0 {
			continue
		}
		if (name == "codec_encode" || name == "codec_decode") && endIdx+2 < len(tokens) && tokens[endIdx+2].kind == tokString {
			b.addCodec(unquoteCELString(tokens[endIdx+2].text))
		} else if (name == "mapping_encode" || name == "mapping_decode") && endIdx+2 < len(tokens) && tokens[endIdx+2].kind == tokString {
			b.addMapping(unquoteCELString(tokens[endIdx+2].text))
		} else if cm, ok := b.idx.macros.byExact[name]; ok {
			b.addExprMacro(cm.canonID)
		} else if list := b.idx.macros.byShort[name]; len(list) == 1 {
			b.addExprMacro(list[0].canonID)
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
