package bizpack

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Digests holds the three-layer content digests for a BizPack v0.2 bundle.
type Digests struct {
	SemanticDigest   string            `json:"semantic_digest"`
	BundleDigest     string            `json:"bundle_digest"`
	OperationDigests map[string]string `json:"operation_digests"`
}

// ComputeDigests computes bundle_digest, semantic_digest, and per-operation
// operation_digests without mutating p.
func ComputeDigests(p *Pack) (Digests, error) {
	norm, err := normalizePackClone(p)
	if err != nil {
		return Digests{}, err
	}
	if err := validateUniqueOperationIDs(norm.Operations); err != nil {
		return Digests{}, err
	}
	bundleBytes, err := marshalJCS(norm)
	if err != nil {
		return Digests{}, err
	}

	stripPackForSemantic(norm)
	semBytes, err := marshalJCS(norm)
	if err != nil {
		return Digests{}, err
	}

	idx := newSemanticPackIndex(norm)
	opDigests := make(map[string]string, len(norm.Operations))
	for _, op := range norm.Operations {
		closure := idx.buildOperationClosure(op)
		cb, err := marshalJCS(closure)
		if err != nil {
			return Digests{}, err
		}
		opDigests[op.ID] = sha256Digest(cb)
	}

	return Digests{
		SemanticDigest:   sha256Digest(semBytes),
		BundleDigest:     sha256Digest(bundleBytes),
		OperationDigests: opDigests,
	}, nil
}

func validateUniqueOperationIDs(ops []Operation) error {
	seen := make(map[string]struct{}, len(ops))
	for _, op := range ops {
		if strings.TrimSpace(op.ID) == "" {
			return errors.New("bizpack: operation id must not be empty")
		}
		if _, dup := seen[op.ID]; dup {
			return fmt.Errorf("bizpack: duplicate operation id %q", op.ID)
		}
		seen[op.ID] = struct{}{}
	}
	return nil
}

func sha256Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func stripPackForSemantic(p *Pack) {
	p.Manifest.Version = ""
	p.Manifest.Title = ""
	p.Manifest.Description = ""
	p.Manifest.Includes = nil
	for i := range p.Manifest.Scope {
		p.Manifest.Scope[i].Menu = ""
		p.Manifest.Scope[i].Note = ""
	}

	p.UISections = make([]UISection, 0)
	p.Evidence = make([]Evidence, 0)
	p.Conflicts = make([]Conflict, 0)

	stripSharedAndRequestsDisplay(p)
	stripObjectsAndOpsDisplay(p)
}

func stripSharedAndRequestsDisplay(p *Pack) {
	for i := range p.Shared {
		for k, t := range p.Shared[i].Types {
			stripSchemaDisplay(&t)
			p.Shared[i].Types[k] = t
		}
		for k, cp := range p.Shared[i].ContextParams {
			cp.Description = ""
			p.Shared[i].ContextParams[k] = cp
		}
	}
	for i := range p.Requests {
		p.Requests[i].Evidence = nil
		stripSchemaDisplay(p.Requests[i].Params)
		if p.Requests[i].Response != nil {
			stripSchemaDisplay(p.Requests[i].Response.DataSchema)
		}
	}
	for i := range p.UploadChannels {
		p.UploadChannels[i].Evidence = nil
	}
	for i := range p.ValueSets {
		p.ValueSets[i].Evidence = nil
	}
}

func stripObjectsAndOpsDisplay(p *Pack) {
	for i := range p.Objects {
		p.Objects[i].Title = ""
		p.Objects[i].Description = ""
		p.Objects[i].Evidence = nil
		for k, f := range p.Objects[i].Fields {
			stripSchemaDisplay(&f)
			p.Objects[i].Fields[k] = f
		}
		for k, rel := range p.Objects[i].Relations {
			rel.FallbackHint = ""
			p.Objects[i].Relations[k] = rel
		}
	}
	for i := range p.Mappings {
		p.Mappings[i].Evidence = nil
	}
	for i := range p.Operations {
		stripOperationDisplay(&p.Operations[i])
	}
}

func stripOperationDisplay(op *Operation) {
	op.Title = ""
	op.WhenToUse = ""
	op.WhenNotToUse = ""
	op.Intents = nil
	op.Evidence = nil
	op.ConfirmedBy = ""
	stripSchemaDisplay(op.Input)
	stripSchemaDisplay(op.OutputSchema)
	for i := range op.Requires {
		op.Requires[i].Hint = ""
	}
	for i := range op.Rules {
		op.Rules[i].Message = ""
		op.Rules[i].Evidence = nil
		op.Rules[i].ConfirmedBy = ""
	}
	for i := range op.Recommend {
		op.Recommend[i].Reason = ""
	}
}

func stripSchemaDisplay(s *SchemaDef) {
	if s == nil {
		return
	}
	s.Title = ""
	s.Description = ""
	s.XLabels = nil
	s.XAliases = nil
	for k, prop := range s.Properties {
		stripSchemaDisplay(&prop)
		s.Properties[k] = prop
	}
	if s.Items != nil {
		stripSchemaDisplay(s.Items)
	}
}

// DeriveFeatures scans the Pack AST and returns the deterministic, sorted,
// deduplicated list of engine features required to run the pack.
func DeriveFeatures(p *Pack) []string {
	if p == nil {
		return []string{}
	}
	feats := make(map[string]struct{})
	add := func(name string) {
		if name != "" {
			feats[name] = struct{}{}
		}
	}

	collectOperationAndUploadFeatures(p, add)
	collectUIAndDomainFeatures(p, add)

	out := make([]string, 0, len(feats))
	for f := range feats {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

func collectOperationAndUploadFeatures(p *Pack, add func(string)) {
	for _, op := range p.Operations {
		if op.Commit != nil && op.Commit.Mode == "read_modify_write" {
			add("commit.read_modify_write")
		}
		if len(op.Compose) > 0 {
			add("commit.compose")
		}
	}
	for _, uc := range p.UploadChannels {
		if style := strings.TrimSpace(uc.Style); style != "" {
			add("upload." + style)
		}
	}
}

func collectUIAndDomainFeatures(p *Pack, add func(string)) {
	for _, ui := range p.UISections {
		if surf := strings.TrimSpace(ui.PreferredSurface); surf != "" {
			add("ui." + surf)
		}
		if ui.Overrides != nil {
			for _, f := range ui.Overrides.Fields {
				if w := strings.TrimSpace(f.Widget); w != "" {
					add("ui." + w)
				}
			}
		}
	}
	for _, view := range p.UIViews {
		if surf := strings.TrimSpace(view.PreferredSurface); surf != "" {
			add("ui." + surf)
		}
		for _, blk := range view.Blocks {
			if bt := strings.TrimSpace(blk.Type); bt != "" {
				add("ui.view." + bt)
			}
		}
	}
	for _, obj := range p.Objects {
		if obj.Tree != nil {
			add("object.tree")
		}
	}
	if len(p.Mappings) > 0 {
		add("mapping.codecs")
	} else {
		for _, s := range p.Shared {
			if len(s.Codecs) > 0 {
				add("mapping.codecs")
				break
			}
		}
	}
	if len(p.ValueSets) > 0 {
		add("value_set.remote")
	}
}

type semanticPackIndex struct {
	defaults       PackDefaults
	limits         PackLimits
	auth           AuthConfig
	operations     map[string]Operation
	objects        map[string]Object
	requests       map[string]Request
	mappings       map[string]Mapping
	uploadChannels map[string]UploadChannel
	valueSets      map[string]ValueSet
	types          map[string]SchemaDef
	codecs         map[string]CodecDef
	contextParams  map[string]ContextParamDef
	rawContextIDs  map[string][]string
	headersProfile map[string]map[string]string
	envelopes      map[string]EnvelopeDef
	paginations    map[string]PaginationDef
	exprs          map[string]ExprMacroDef
	macros         *macroCatalog
}

func newSemanticPackIndex(p *Pack) *semanticPackIndex {
	idx := &semanticPackIndex{
		defaults:       p.Manifest.Defaults,
		limits:         p.Manifest.Limits,
		auth:           p.Manifest.Auth,
		operations:     make(map[string]Operation, len(p.Operations)),
		objects:        make(map[string]Object, len(p.Objects)),
		requests:       make(map[string]Request, len(p.Requests)),
		mappings:       make(map[string]Mapping, len(p.Mappings)),
		uploadChannels: make(map[string]UploadChannel, len(p.UploadChannels)),
		valueSets:      make(map[string]ValueSet, len(p.ValueSets)),
		types:          make(map[string]SchemaDef),
		codecs:         make(map[string]CodecDef),
		contextParams:  make(map[string]ContextParamDef),
		rawContextIDs:  make(map[string][]string),
		headersProfile: make(map[string]map[string]string),
		envelopes:      make(map[string]EnvelopeDef),
		paginations:    make(map[string]PaginationDef),
		exprs:          make(map[string]ExprMacroDef),
		macros:         buildMacroCatalog(p),
	}
	for _, op := range p.Operations {
		idx.operations[op.ID] = op
	}
	for _, obj := range p.Objects {
		idx.objects[obj.ID] = obj
	}
	for _, req := range p.Requests {
		idx.requests[req.ID] = req
	}
	for _, m := range p.Mappings {
		idx.mappings[m.ID] = m
	}
	for _, uc := range p.UploadChannels {
		idx.uploadChannels[uc.ID] = uc
	}
	for _, vs := range p.ValueSets {
		idx.valueSets[vs.ID] = vs
	}
	indexSharedResources(p.Shared, idx)
	return idx
}

func indexSharedResources(shared []Shared, idx *semanticPackIndex) {
	for _, s := range shared {
		for k, v := range s.Types {
			idx.types[SharedCanonicalID(s.ID, k)] = v
		}
		for k, v := range s.Codecs {
			idx.codecs[SharedCanonicalID(s.ID, k)] = v
		}
		for k, v := range s.ContextParams {
			cid := SharedCanonicalID(s.ID, k)
			idx.contextParams[cid] = v
			idx.rawContextIDs[k] = append(idx.rawContextIDs[k], cid)
		}
		for k, v := range s.HeadersProfiles {
			idx.headersProfile[SharedCanonicalID(s.ID, k)] = v
		}
		for k, v := range s.Envelopes {
			idx.envelopes[SharedCanonicalID(s.ID, k)] = v
		}
		for k, v := range s.Paginations {
			idx.paginations[SharedCanonicalID(s.ID, k)] = v
		}
		for k, v := range s.Exprs {
			idx.exprs[SharedCanonicalID(s.ID, k)] = v
		}
	}
}
