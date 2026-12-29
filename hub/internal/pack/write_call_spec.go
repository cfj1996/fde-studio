package pack

import (
	"sort"
	"strings"
)

// WriteEncoding controls how WriteCallSpec serializes request parameters and body for a mutation endpoint.
type WriteEncoding string

const (
	WriteEncodingJSON      WriteEncoding = "json"
	WriteEncodingForm      WriteEncoding = "form"
	WriteEncodingMultipart WriteEncoding = "multipart"
	WriteEncodingQuery     WriteEncoding = "query"
)

// IsValid reports whether e is an empty (default json) or recognized WriteEncoding.
func (e WriteEncoding) IsValid() bool {
	switch WriteEncoding(strings.ToLower(strings.TrimSpace(string(e)))) {
	case "", WriteEncodingJSON, WriteEncodingForm, WriteEncodingMultipart, WriteEncodingQuery:
		return true
	default:
		return false
	}
}

// BusinessErrorEntry normalizes an upstream HTTP 200 business error code into a Hub semantic error.
type BusinessErrorEntry struct {
	SemanticCode string `yaml:"semantic_code,omitempty" json:"semantic_code,omitempty"`
	Message      string `yaml:"message,omitempty" json:"message,omitempty"`
	Retryable    bool   `yaml:"retryable,omitempty" json:"retryable,omitempty"`
}

// FieldMapping defines a declarative zero-I/O field transformation (rename, numeric scale, bidirectional enum_map).
type FieldMapping struct {
	From           string            `yaml:"from" json:"from"`
	To             string            `yaml:"to" json:"to"`
	Expr           string            `yaml:"expr,omitempty" json:"expr,omitempty"`
	Scale          *float64          `yaml:"scale,omitempty" json:"scale,omitempty"`
	EnumMap        map[string]string `yaml:"enum_map,omitempty" json:"enum_map,omitempty"`
	Direction      string            `yaml:"direction,omitempty" json:"direction,omitempty"` // "forward" (default) | "reverse"
	DefaultVal     any               `yaml:"default,omitempty" json:"default,omitempty"`
	EvidenceAnchor string            `yaml:"evidence_anchor,omitempty" json:"evidence_anchor,omitempty"`
}

// WriteCallSpec aliases EndpointRef so write-phase specifications share one canonical struct.
type WriteCallSpec = EndpointRef

// UnionPermissionRequirements aggregates multiple PermissionRequirements into a single Match=ALL union
// of deduplicated, sorted qualified keys (<connector_id>::<perm_key>).
func UnionPermissionRequirements(reqs ...PermissionRequirement) PermissionRequirement {
	seen := make(map[string]struct{})
	var keys []string
	for _, r := range reqs {
		for _, k := range r.QualifiedKeys() {
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return PermissionRequirement{}
	}
	return PermissionRequirement{
		Match: "ALL",
		Keys:  keys,
	}
}

// EffectiveRequiredPermissions returns the Match=ALL union of the capability's own required_permissions
// plus any endpoint-level required_permissions referenced by its query_pipeline, save_endpoint, or readback_endpoint.
func (c Capability) EffectiveRequiredPermissions(p *Pack) PermissionRequirement {
	reqs := []PermissionRequirement{c.RequiredPermissions}
	if p == nil {
		return UnionPermissionRequirements(reqs...)
	}

	collectEndpointPerm := func(connID, epID, call string) {
		conn, ep, ok := p.ResolveEndpoint(connID, epID, call)
		if !ok || ep.RequiredPermissions == nil {
			return
		}
		epReq := *ep.RequiredPermissions
		if strings.TrimSpace(epReq.ConnectorID) == "" {
			epReq.ConnectorID = conn.ID
		}
		reqs = append(reqs, epReq)
	}

	var walkSteps func(steps []StepSpec)
	walkSteps = func(steps []StepSpec) {
		for _, st := range steps {
			switch st.Op {
			case OpCall, OpPaginate:
				if _, _, isCross := ParseCrossPackCall(st); !isCross {
					collectEndpointPerm(st.ConnectorID, st.EndpointID, st.Call)
				}
			case OpSequence, OpParallel:
				walkSteps(st.Steps)
			case OpForEach:
				if st.ConnectorID != "" || st.EndpointID != "" || st.Call != "" {
					if _, _, isCross := ParseCrossPackCall(st); !isCross {
						collectEndpointPerm(st.ConnectorID, st.EndpointID, st.Call)
					}
				}
				walkSteps(st.Steps)
			case OpSwitch:
				for _, sc := range st.Cases {
					walkSteps(sc.Steps)
				}
				walkSteps(st.Default)
			}
		}
	}

	if c.QueryPipeline != nil {
		walkSteps(c.QueryPipeline.Steps)
	}
	if c.SaveEndpoint != nil {
		collectEndpointPerm(c.SaveEndpoint.ConnectorID, c.SaveEndpoint.EndpointID, c.SaveEndpoint.Call)
	}
	for _, se := range c.SaveEndpoints {
		collectEndpointPerm(se.ConnectorID, se.EndpointID, se.Call)
	}
	if c.ReadbackEndpoint != nil {
		collectEndpointPerm(c.ReadbackEndpoint.ConnectorID, c.ReadbackEndpoint.EndpointID, c.ReadbackEndpoint.Call)
	}

	if len(reqs) == 1 && strings.EqualFold(strings.TrimSpace(c.RequiredPermissions.Match), "ANY") {
		return c.RequiredPermissions
	}
	return UnionPermissionRequirements(reqs...)
}
