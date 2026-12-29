package pack

import (
	"fmt"
	"sort"
	"strings"
)

// ConnectorLookup resolves a live SystemConnector from the target Hub ConnectorStore by connector ID.
type ConnectorLookup func(connectorID string) (SystemConnector, bool)

type endpointUsage struct {
	connectorID  string
	endpointID   string
	requiredKind EndpointKind // optional: if non-empty, live endpoint must match this Kind
	path         string
}

// BindPackConnectors resolves all connector_refs and referenced connectors in p against the target Hub's
// live ConnectorStore, enforcing connector.Env == hubEnv and validating that every referenced endpoint
// exists in the Hub connector allowlist with a compatible EndpointKind.
// Returns a cloned Pack with bound Connectors without mutating p.
func BindPackConnectors(p *Pack, hubEnv string, lookup ConnectorLookup) (*Pack, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil pack", ErrEnvMismatch)
	}
	if !isValidEnv(hubEnv) {
		return nil, fmt.Errorf("%w: invalid hub env %q", ErrEnvMismatch, hubEnv)
	}
	if lookup == nil {
		return nil, fmt.Errorf("pack: connector lookup is nil")
	}

	// Clone top-level Pack and Connectors map so caller's pack stays immutable.
	bound := *p
	bound.Connectors = make(map[string]SystemConnector, len(p.Connectors)+len(p.ConnectorRefs))

	connIDSet := make(map[string]struct{})
	for _, ref := range p.ConnectorRefs {
		if id := strings.TrimSpace(ref); id != "" {
			connIDSet[id] = struct{}{}
		}
	}
	for id := range p.Connectors {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			connIDSet[trimmed] = struct{}{}
		}
	}

	usages := collectEndpointUsages(p)
	for _, u := range usages {
		if u.connectorID != "" {
			connIDSet[u.connectorID] = struct{}{}
		}
	}

	connIDs := make([]string, 0, len(connIDSet))
	for id := range connIDSet {
		connIDs = append(connIDs, id)
	}
	sort.Strings(connIDs)

	for _, connID := range connIDs {
		liveConn, ok := lookup(connID)
		if !ok {
			return nil, fmt.Errorf("pack: connector %q not found in hub connector store", connID)
		}
		if liveConn.ID == "" {
			liveConn.ID = connID
		}
		if liveConn.Env != hubEnv {
			return nil, fmt.Errorf("%w: connector %q env=%q != hub env=%q", ErrEnvMismatch, connID, liveConn.Env, hubEnv)
		}
		// Copy endpoints map so normalization never mutates caller's store entry.
		eps := make(map[string]EndpointSpec, len(liveConn.Endpoints))
		for epID, ep := range liveConn.Endpoints {
			if ep.ID == "" {
				ep.ID = epID
			}
			ep.Method = strings.ToUpper(strings.TrimSpace(ep.Method))
			eps[epID] = ep
		}
		liveConn.Endpoints = eps
		bound.Connectors[connID] = liveConn
	}

	// Verify every referenced endpoint exists in the bound Hub connector allowlist with compatible Kind.
	for _, u := range usages {
		liveConn, ok := bound.Connectors[u.connectorID]
		if !ok {
			return nil, fmt.Errorf("pack: %s references unbound connector %q", u.path, u.connectorID)
		}
		liveEp, ok := liveConn.Endpoints[u.endpointID]
		if !ok {
			return nil, fmt.Errorf("pack: %s references endpoint %q not in allowlist of hub connector %q", u.path, u.endpointID, u.connectorID)
		}
		if u.requiredKind != "" {
			if u.requiredKind == EndpointKindQuery {
				if liveEp.Kind != EndpointKindQuery {
					return nil, fmt.Errorf("pack: %s endpoint %q.%q has kind=%q, expected %q", u.path, u.connectorID, u.endpointID, liveEp.Kind, u.requiredKind)
				}
				if strings.EqualFold(liveEp.Method, "POST") && !liveEp.ReadOnlyConfirmed {
					return nil, fmt.Errorf("pack: %s POST query endpoint %q.%q requires read_only_confirmed=true", u.path, u.connectorID, u.endpointID)
				}
			} else if liveEp.Kind != u.requiredKind {
				return nil, fmt.Errorf("pack: %s endpoint %q.%q has kind=%q, expected %q", u.path, u.connectorID, u.endpointID, liveEp.Kind, u.requiredKind)
			}
		}
		// If the pack carried a dev snapshot endpoint, ensure the live endpoint kind matches it.
		if snapConn, hasSnap := p.Connectors[u.connectorID]; hasSnap {
			if snapEp, hasSnapEp := snapConn.Endpoints[u.endpointID]; hasSnapEp && snapEp.Kind != "" && liveEp.Kind != snapEp.Kind {
				return nil, fmt.Errorf("pack: %s endpoint %q.%q kind mismatch (snapshot=%q, hub=%q)", u.path, u.connectorID, u.endpointID, snapEp.Kind, liveEp.Kind)
			}
		}
	}

	return &bound, nil
}

func resolveRefParts(connID, epID, shorthand string) (string, string, bool) {
	c := strings.TrimSpace(connID)
	e := strings.TrimSpace(epID)
	s := strings.TrimSpace(shorthand)
	if strings.Contains(c, "://") || strings.Contains(e, "://") || strings.Contains(s, "://") {
		return "", "", false
	}
	if c == "" && e == "" && s != "" {
		if strings.Contains(s, "::") {
			return "", "", false // cross-pack export call, not a connector endpoint
		}
		parts := strings.SplitN(s, ".", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", "", false
		}
		c, e = parts[0], parts[1]
	}
	if c == "" || e == "" {
		return "", "", false
	}
	return c, e, true
}

func collectEndpointUsages(p *Pack) []endpointUsage {
	var usages []endpointUsage

	var walkSteps func(steps []StepSpec, prefix string, requireQuery bool)
	walkSteps = func(steps []StepSpec, prefix string, requireQuery bool) {
		for i, st := range steps {
			pth := fmt.Sprintf("%s.steps[%d]", prefix, i)
			switch st.Op {
			case OpCall:
				if st.PackRef != "" || st.ExportID != "" || strings.Contains(st.Call, "::") {
					continue
				}
				if c, e, ok := resolveRefParts(st.ConnectorID, st.EndpointID, st.Call); ok {
					var rk EndpointKind
					if requireQuery {
						rk = EndpointKindQuery
					}
					usages = append(usages, endpointUsage{connectorID: c, endpointID: e, requiredKind: rk, path: pth})
				}
			case OpPaginate:
				if c, e, ok := resolveRefParts(st.ConnectorID, st.EndpointID, st.Call); ok {
					usages = append(usages, endpointUsage{connectorID: c, endpointID: e, requiredKind: EndpointKindQuery, path: pth})
				}
			case OpSequence, OpParallel:
				walkSteps(st.Steps, pth, requireQuery)
			case OpForEach:
				if c, e, ok := resolveRefParts(st.ConnectorID, st.EndpointID, st.Call); ok {
					usages = append(usages, endpointUsage{connectorID: c, endpointID: e, requiredKind: EndpointKindQuery, path: pth})
				}
				walkSteps(st.Steps, pth, true)
			case OpSwitch:
				for ci, c := range st.Cases {
					walkSteps(c.Steps, fmt.Sprintf("%s.cases[%d]", pth, ci), requireQuery)
				}
				walkSteps(st.Default, pth+".default", requireQuery)
			}
		}
	}

	// Asset policies (R1 presign)
	for apID, ap := range p.AssetPolicies {
		if ap.Mode == AssetModeR1DirectOSS {
			if c, e, ok := resolveRefParts(ap.ConnectorID, ap.PresignEndpointID, ""); ok {
				usages = append(usages, endpointUsage{connectorID: c, endpointID: e, path: "asset_policies." + apID})
			}
		}
	}

	// Capabilities
	for capID, capSpec := range p.Capabilities {
		base := "capabilities." + capID
		if capSpec.QueryPipeline != nil {
			walkSteps(capSpec.QueryPipeline.Steps, base+".query_pipeline", true)
		}
		if capSpec.SaveEndpoint != nil {
			if c, e, ok := resolveRefParts(capSpec.SaveEndpoint.ConnectorID, capSpec.SaveEndpoint.EndpointID, capSpec.SaveEndpoint.Call); ok {
				usages = append(usages, endpointUsage{connectorID: c, endpointID: e, requiredKind: EndpointKindMutation, path: base + ".save_endpoint"})
			}
		}
		for i, se := range capSpec.SaveEndpoints {
			if c, e, ok := resolveRefParts(se.ConnectorID, se.EndpointID, se.Call); ok {
				usages = append(usages, endpointUsage{connectorID: c, endpointID: e, requiredKind: EndpointKindMutation, path: fmt.Sprintf("%s.save_endpoints[%d]", base, i)})
			}
		}
		if capSpec.ReadbackEndpoint != nil {
			if c, e, ok := resolveRefParts(capSpec.ReadbackEndpoint.ConnectorID, capSpec.ReadbackEndpoint.EndpointID, capSpec.ReadbackEndpoint.Call); ok {
				usages = append(usages, endpointUsage{connectorID: c, endpointID: e, path: base + ".readback_endpoint"})
			}
		}
	}

	// Exports (strictly read-only)
	for expID, exp := range p.Exports {
		if exp.Pipeline != nil {
			walkSteps(exp.Pipeline.Steps, "exports."+expID+".pipeline", true)
		}
	}

	// Triggers (strictly read-only)
	for i, trig := range p.Triggers {
		walkSteps(trig.Pipeline.Steps, fmt.Sprintf("triggers[%d].pipeline", i), true)
	}

	return usages
}
