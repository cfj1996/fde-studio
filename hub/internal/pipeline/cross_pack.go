package pipeline

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

const (
	// DefaultMaxCrossPackDepth caps recursive cross-pack export calls to prevent runaway call chains.
	DefaultMaxCrossPackDepth = 4
)

var (
	// ErrCrossPackCycle is returned when a cross-pack execution forms a cycle or exceeds MaxCrossPackDepth.
	ErrCrossPackCycle = errors.New("pipeline: NON_RETRYABLE_BUSINESS: CROSS_PACK_CYCLE: cross-pack dependency cycle or max depth exceeded")
	// ErrCrossPackExportNotFound is returned when a pack_ref or export_id cannot be resolved.
	ErrCrossPackExportNotFound = errors.New("pipeline: NON_RETRYABLE_BUSINESS: cross-pack export not found or undeclared")
	// ErrCrossPackMutationForbidden is returned if a target ExportedNode attempts to invoke a mutation endpoint.
	ErrCrossPackMutationForbidden = errors.New("pipeline: NON_RETRYABLE_BUSINESS: cross-pack exported node must be strictly read-only")
	// ErrCrossPackPermissionDenied is returned when a caller fails Fail-Closed joint permission checks on a cross-pack export.
	ErrCrossPackPermissionDenied = errors.New("pipeline: NON_RETRYABLE_BUSINESS: PERMISSION_DENIED: cross-pack joint permission check failed")
)

// PackVersionResolver resolves a target pack matching (packID, semverRange) for cross-pack dispatch.
type PackVersionResolver interface {
	ResolvePackVersion(ctx context.Context, packID, semverRange string) (*pack.Pack, error)
}

// PermissionAuthorizer evaluates federated permission keys for cross-pack read-only execution (Fail-Closed).
type PermissionAuthorizer interface {
	CheckPermissions(ctx context.Context, p *pack.Pack, req pack.PermissionRequirement, principal *auth.Principal) error
}

// ConnectorResolver resolves live Hub SystemConnectors from ConnectorStore dynamically at runtime.
type ConnectorResolver interface {
	ResolveConnector(ctx context.Context, connectorID string) (pack.SystemConnector, bool)
}

// ConnectorResolverFunc adapts a plain function to ConnectorResolver.
type ConnectorResolverFunc func(ctx context.Context, connectorID string) (pack.SystemConnector, bool)

// ResolveConnector implements ConnectorResolver.
func (f ConnectorResolverFunc) ResolveConnector(ctx context.Context, connectorID string) (pack.SystemConnector, bool) {
	if f == nil {
		return pack.SystemConnector{}, false
	}
	return f(ctx, connectorID)
}

// PermissionAuthorizerFunc adapts a plain function to PermissionAuthorizer.
type PermissionAuthorizerFunc func(ctx context.Context, p *pack.Pack, req pack.PermissionRequirement, principal *auth.Principal) error

// CheckPermissions implements PermissionAuthorizer.
func (f PermissionAuthorizerFunc) CheckPermissions(ctx context.Context, p *pack.Pack, req pack.PermissionRequirement, principal *auth.Principal) error {
	if f == nil {
		return ErrCrossPackPermissionDenied
	}
	return f(ctx, p, req, principal)
}

// PermissionClientAuthorizer bridges auth.PermissionClient + optional ConnectorResolver to PermissionAuthorizer
// with strict Fail-Closed semantics across one or more connectors.
type PermissionClientAuthorizer struct {
	Client     *auth.PermissionClient
	Connectors ConnectorResolver
}

// NewPermissionClientAuthorizer creates a Fail-Closed PermissionAuthorizer backed by auth.PermissionClient.
func NewPermissionClientAuthorizer(client *auth.PermissionClient, connectors ConnectorResolver) *PermissionClientAuthorizer {
	return &PermissionClientAuthorizer{
		Client:     client,
		Connectors: connectors,
	}
}

// CheckPermissions verifies principal satisfies req against live connector permission providers (Fail-Closed).
func (a *PermissionClientAuthorizer) CheckPermissions(ctx context.Context, p *pack.Pack, req pack.PermissionRequirement, principal *auth.Principal) error {
	qKeys := req.QualifiedKeys()
	if len(qKeys) == 0 {
		return nil
	}
	if a == nil || a.Client == nil || principal == nil || strings.TrimSpace(principal.Sub) == "" {
		return fmt.Errorf("%w: missing permission client or principal", auth.ErrPermissionProviderFailed)
	}

	// Group qualified keys by connector ID so each connector is queried at most once.
	byConn := make(map[string][]string)
	for _, qk := range qKeys {
		connID := strings.TrimSpace(req.ConnectorID)
		if idx := strings.Index(qk, "::"); idx > 0 {
			connID = strings.TrimSpace(qk[:idx])
		}
		if connID == "" {
			return fmt.Errorf("%w: permission key %q missing connector prefix", auth.ErrPermissionProviderFailed, qk)
		}
		byConn[connID] = append(byConn[connID], qk)
	}

	connIDs := make([]string, 0, len(byConn))
	for cid := range byConn {
		connIDs = append(connIDs, cid)
	}
	sort.Strings(connIDs)

	matchAny := strings.EqualFold(strings.TrimSpace(req.Match), "ANY")
	matchedAny := false
	var lastProviderErr error

	for _, cid := range connIDs {
		conn, ok := a.lookupConnector(ctx, p, cid)
		if !ok {
			if matchAny {
				lastProviderErr = fmt.Errorf("%w: connector %q not found", auth.ErrPermissionProviderFailed, cid)
				continue
			}
			return fmt.Errorf("%w: connector %q not found", auth.ErrPermissionProviderFailed, cid)
		}
		pset, err := a.Client.FetchPermissions(ctx, conn, principal, false)
		if err != nil {
			if matchAny {
				lastProviderErr = err
				continue
			}
			return err
		}
		subReq := pack.PermissionRequirement{
			ConnectorID: cid,
			Match:       req.Match,
			Keys:        byConn[cid],
		}
		if pset.Satisfies(cid, subReq) {
			if matchAny {
				matchedAny = true
				break
			}
		} else if !matchAny {
			return fmt.Errorf("%w: user %q lacks required permissions on connector %q", auth.ErrPermissionDenied, principal.Sub, cid)
		}
	}

	if matchAny && !matchedAny {
		if lastProviderErr != nil {
			return lastProviderErr
		}
		return fmt.Errorf("%w: user %q lacks any of required permissions", auth.ErrPermissionDenied, principal.Sub)
	}
	return nil
}

func (a *PermissionClientAuthorizer) lookupConnector(ctx context.Context, p *pack.Pack, connID string) (pack.SystemConnector, bool) {
	if a.Connectors != nil {
		if c, ok := a.Connectors.ResolveConnector(ctx, connID); ok {
			if c.ID == "" {
				c.ID = connID
			}
			return c, true
		}
	}
	if p != nil {
		if c, ok := p.Connectors[connID]; ok {
			if c.ID == "" {
				c.ID = connID
			}
			return c, true
		}
	}
	return pack.SystemConnector{}, false
}

type stepTraceDetails struct {
	Children              []StepTrace
	RequestURL            string
	SanitizedHeaders      map[string]string
	AuthorizationStripped bool
}

type httpCallMeta struct {
	RequestURL            string
	SanitizedHeaders      map[string]string
	AuthorizationStripped bool
}

func (e *Executor) maxCrossPackDepth() int {
	if e.cfg.MaxCrossPackDepth > 0 {
		return e.cfg.MaxCrossPackDepth
	}
	return DefaultMaxCrossPackDepth
}

// resolveEndpoint resolves (connectorID, endpointID) using live ConnectorResolver when configured,
// strictly enforcing that the connector is declared by the pack and the endpoint is allowlisted.
func (e *Executor) resolveEndpoint(ctx context.Context, p *pack.Pack, connID, epID, callShorthand string) (pack.SystemConnector, pack.EndpointSpec, bool) {
	if p == nil {
		return pack.SystemConnector{}, pack.EndpointSpec{}, false
	}
	cID := strings.TrimSpace(connID)
	eID := strings.TrimSpace(epID)
	shorthand := strings.TrimSpace(callShorthand)

	if strings.Contains(cID, "://") || strings.Contains(eID, "://") || strings.Contains(shorthand, "://") {
		return pack.SystemConnector{}, pack.EndpointSpec{}, false
	}
	if cID == "" && eID == "" && shorthand != "" {
		if strings.Contains(shorthand, "::") {
			return pack.SystemConnector{}, pack.EndpointSpec{}, false
		}
		parts := strings.SplitN(shorthand, ".", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return pack.SystemConnector{}, pack.EndpointSpec{}, false
		}
		cID = parts[0]
		eID = parts[1]
	}
	if cID == "" || eID == "" {
		return pack.SystemConnector{}, pack.EndpointSpec{}, false
	}

	if !packDeclaresConnector(p, cID) {
		return pack.SystemConnector{}, pack.EndpointSpec{}, false
	}

	// Prefer live Hub ConnectorStore resolution when ConnectorResolver is configured.
	if e.cfg.ConnectorResolver != nil {
		if liveConn, ok := e.cfg.ConnectorResolver.ResolveConnector(ctx, cID); ok {
			if liveConn.ID == "" {
				liveConn.ID = cID
			}
			// If ConnectorStore explicitly declares an endpoint allowlist, it is strictly authoritative.
			if len(liveConn.Endpoints) > 0 {
				ep, epOK := liveConn.Endpoints[eID]
				if !epOK {
					return pack.SystemConnector{}, pack.EndpointSpec{}, false
				}
				if ep.ID == "" {
					ep.ID = eID
				}
				ep.Method = strings.ToUpper(strings.TrimSpace(ep.Method))
				return liveConn, ep, true
			}
			// Secret-only ConnectorStore record (no endpoints registered on store): merge live connector metadata
			// (BaseURL/Env/AuthMode) with the pack's declared endpoint allowlist.
			if packConn, ep, epOK := p.ResolveEndpoint(cID, eID, ""); epOK {
				merged := packConn
				if strings.TrimSpace(liveConn.BaseURL) != "" {
					merged.BaseURL = liveConn.BaseURL
				}
				if strings.TrimSpace(liveConn.Env) != "" {
					merged.Env = liveConn.Env
				}
				if liveConn.AuthMode != "" {
					merged.AuthMode = liveConn.AuthMode
				}
				if liveConn.PermissionProvider != nil {
					merged.PermissionProvider = liveConn.PermissionProvider
				}
				return merged, ep, true
			}
			return pack.SystemConnector{}, pack.EndpointSpec{}, false
		}
	}

	return p.ResolveEndpoint(cID, eID, "")
}

func packDeclaresConnector(p *pack.Pack, connID string) bool {
	if p == nil || connID == "" {
		return false
	}
	if _, ok := p.Connectors[connID]; ok {
		return true
	}
	for _, ref := range p.ConnectorRefs {
		if strings.TrimSpace(ref) == connID {
			return true
		}
	}
	return false
}

// executeExportCall resolves and executes a cross-pack read-only ExportedNode with:
// 1. Semver pack version dispatch via ExecutorConfig.PackResolver
// 2. Runtime cycle & recursion depth protection (ErrCrossPackCycle)
// 3. Strict read-only invariant enforcement (ErrCrossPackMutationForbidden)
// 4. Joint Fail-Closed federated permission check via ExecutorConfig.PermissionAuthorizer
// 5. Nested child StepTrace attachment for Step Inspector observability.
func (e *Executor) executeExportCall(
	ctx context.Context,
	scope *execScope,
	step pack.StepSpec,
	packRefName string,
	exportID string,
) (any, any, stepTraceDetails, error) {
	traceInput := map[string]any{
		"pack_ref":  packRefName,
		"export_id": exportID,
	}

	if packRefName == "" || exportID == "" {
		return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: step %q requires both pack_ref and export_id", ErrCrossPackExportNotFound, step.ID)
	}

	ref, declared := scope.state.pack.ResolvePackRef(packRefName)
	if !declared {
		return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: pack_ref %q not declared in pack %q", ErrCrossPackExportNotFound, packRefName, scope.state.pack.Manifest.ID)
	}
	targetPackID := strings.TrimSpace(ref.PackID)
	semverRange := ref.Constraint()
	if semverRange == "" {
		semverRange = "*"
	}
	traceInput["target_pack_id"] = targetPackID
	traceInput["semver_range"] = semverRange

	// Enforce depth ceiling and ancestor cycle guard BEFORE dispatching.
	nextDepth := scope.state.depth + 1
	if nextDepth > e.maxCrossPackDepth() {
		return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: max cross-pack depth %d exceeded calling %s::%s", ErrCrossPackCycle, e.maxCrossPackDepth(), targetPackID, exportID)
	}
	exportKey := targetPackID + "::" + exportID
	if scope.state.visitedPacks[targetPackID] || scope.state.visitedExports[exportKey] {
		return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: cycle detected invoking %s from %s", ErrCrossPackCycle, exportKey, scope.state.pack.Manifest.ID)
	}

	if e.cfg.PackResolver == nil {
		return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: pack version resolver not configured", ErrCrossPackExportNotFound)
	}
	targetPack, err := e.cfg.PackResolver.ResolvePackVersion(ctx, targetPackID, semverRange)
	if err != nil || targetPack == nil {
		return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: resolve %s@%s: %v", ErrCrossPackExportNotFound, targetPackID, semverRange, err)
	}
	traceInput["resolved_version"] = targetPack.Manifest.Version

	expNode, ok := targetPack.Exports[exportID]
	if !ok {
		return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: export %q not found in pack %s@%s", ErrCrossPackExportNotFound, exportID, targetPack.Manifest.ID, targetPack.Manifest.Version)
	}

	// Resolve the exported node's PipelineSpec and verify strict read-only invariant.
	expSpec, capReqPerms, err := e.resolveExportPipeline(ctx, targetPack, exportID, expNode)
	if err != nil {
		return nil, traceInput, stepTraceDetails{}, err
	}

	// Joint Fail-Closed permission check: caller must satisfy target ExportedNode's required_permissions
	// (and backing capability's required_permissions if delegated) in addition to the calling capability.
	if len(expNode.RequiredPermissions.QualifiedKeys()) > 0 {
		if e.cfg.PermissionAuthorizer == nil {
			return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: permission authorizer not configured for %s", ErrCrossPackPermissionDenied, exportKey)
		}
		if err := e.cfg.PermissionAuthorizer.CheckPermissions(ctx, targetPack, expNode.RequiredPermissions, scope.state.principal); err != nil {
			return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: %w", ErrCrossPackPermissionDenied, err)
		}
	}
	if len(capReqPerms.QualifiedKeys()) > 0 {
		if e.cfg.PermissionAuthorizer == nil {
			return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: permission authorizer not configured for %s", ErrCrossPackPermissionDenied, exportKey)
		}
		if err := e.cfg.PermissionAuthorizer.CheckPermissions(ctx, targetPack, capReqPerms, scope.state.principal); err != nil {
			return nil, traceInput, stepTraceDetails{}, fmt.Errorf("%w: %w", ErrCrossPackPermissionDenied, err)
		}
	}

	// Evaluate input params for the child export pipeline.
	evalCtx := scope.evalContext(nil)
	params, err := e.evalParams(step.Params, evalCtx)
	if err != nil {
		return nil, traceInput, stepTraceDetails{}, fmt.Errorf("pipeline: cross-pack call %q params: %w", step.ID, err)
	}
	if strings.TrimSpace(step.BodyExpr) != "" {
		bodyVal, bErr := e.cel.Eval(step.BodyExpr, evalCtx)
		if bErr != nil {
			return nil, traceInput, stepTraceDetails{}, fmt.Errorf("pipeline: cross-pack call %q body_expr: %w", step.ID, bErr)
		}
		if m, ok := bodyVal.(map[string]any); ok {
			for k, v := range m {
				params[k] = v
			}
		} else {
			params["body"] = bodyVal
		}
	}
	traceInput["params"] = params

	// Clone visited maps so ancestor cycles are caught while sibling calls stay independent.
	nextVisitedPacks := copyBoolMap(scope.state.visitedPacks)
	nextVisitedPacks[targetPackID] = true
	nextVisitedExports := copyBoolMap(scope.state.visitedExports)
	nextVisitedExports[exportKey] = true

	childRes, err := e.runInternal(
		ctx,
		targetPack,
		expSpec,
		params,
		scope.state.principal,
		scope.state.traceID,
		nextVisitedPacks,
		nextVisitedExports,
		nextDepth,
		true,
	)
	details := stepTraceDetails{}
	if childRes != nil {
		details.Children = childRes.Traces
	}
	if err != nil {
		return nil, traceInput, details, err
	}
	return childRes.Output, traceInput, details, nil
}

func (e *Executor) resolveExportPipeline(ctx context.Context, targetPack *pack.Pack, exportID string, expNode pack.ExportedNode) (pack.PipelineSpec, pack.PermissionRequirement, error) {
	var spec pack.PipelineSpec
	var capPerms pack.PermissionRequirement

	switch {
	case expNode.Pipeline != nil:
		spec = *expNode.Pipeline
	case strings.TrimSpace(expNode.CapabilityID) != "":
		capSpec, ok := targetPack.Capabilities[expNode.CapabilityID]
		if !ok {
			return pack.PipelineSpec{}, pack.PermissionRequirement{}, fmt.Errorf("%w: export %q references unknown capability %q", ErrCrossPackExportNotFound, exportID, expNode.CapabilityID)
		}
		if capSpec.SaveEndpoint != nil || len(capSpec.SaveEndpoints) > 0 {
			return pack.PipelineSpec{}, pack.PermissionRequirement{}, fmt.Errorf("%w: export %q delegates to capability %q which declares a write endpoint", ErrCrossPackMutationForbidden, exportID, expNode.CapabilityID)
		}
		if capSpec.QueryPipeline == nil {
			return pack.PipelineSpec{}, pack.PermissionRequirement{}, fmt.Errorf("%w: export %q capability %q has no query_pipeline", ErrCrossPackExportNotFound, exportID, expNode.CapabilityID)
		}
		spec = *capSpec.QueryPipeline
		capPerms = capSpec.RequiredPermissions
	default:
		return pack.PipelineSpec{}, pack.PermissionRequirement{}, fmt.Errorf("%w: export %q has no pipeline or capability_id", ErrCrossPackExportNotFound, exportID)
	}

	if err := e.assertStepsReadOnly(ctx, targetPack, spec.Steps); err != nil {
		return pack.PipelineSpec{}, pack.PermissionRequirement{}, err
	}
	return spec, capPerms, nil
}

func (e *Executor) assertStepsReadOnly(ctx context.Context, p *pack.Pack, steps []pack.StepSpec) error {
	for _, st := range steps {
		switch st.Op {
		case pack.OpCall:
			if _, _, isCross := pack.ParseCrossPackCall(st); isCross {
				continue
			}
			_, ep, ok := e.resolveEndpoint(ctx, p, st.ConnectorID, st.EndpointID, st.Call)
			if ok && ep.Kind == pack.EndpointKindMutation {
				return fmt.Errorf("%w: step %q calls mutation endpoint %q", ErrCrossPackMutationForbidden, st.ID, ep.ID)
			}
		case pack.OpPaginate:
			_, ep, ok := e.resolveEndpoint(ctx, p, st.ConnectorID, st.EndpointID, st.Call)
			if ok && ep.Kind == pack.EndpointKindMutation {
				return fmt.Errorf("%w: paginate step %q calls mutation endpoint %q", ErrCrossPackMutationForbidden, st.ID, ep.ID)
			}
		case pack.OpSequence, pack.OpParallel:
			if err := e.assertStepsReadOnly(ctx, p, st.Steps); err != nil {
				return err
			}
		case pack.OpForEach:
			if st.ConnectorID != "" || st.EndpointID != "" || st.Call != "" {
				if _, _, isCross := pack.ParseCrossPackCall(st); !isCross {
					_, ep, ok := e.resolveEndpoint(ctx, p, st.ConnectorID, st.EndpointID, st.Call)
					if ok && ep.Kind == pack.EndpointKindMutation {
						return fmt.Errorf("%w: for_each step %q calls mutation endpoint %q", ErrCrossPackMutationForbidden, st.ID, ep.ID)
					}
				}
			}
			if err := e.assertStepsReadOnly(ctx, p, st.Steps); err != nil {
				return err
			}
		case pack.OpSwitch:
			for _, c := range st.Cases {
				if err := e.assertStepsReadOnly(ctx, p, c.Steps); err != nil {
					return err
				}
			}
			if err := e.assertStepsReadOnly(ctx, p, st.Default); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyBoolMap(src map[string]bool) map[string]bool {
	dst := make(map[string]bool, len(src)+1)
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// collectNullFields recursively extracts sorted dot-paths of any JSON null fields in v.
func collectNullFields(v any) []string {
	var paths []string
	var walk func(prefix string, cur any)
	walk = func(prefix string, cur any) {
		switch m := cur.(type) {
		case map[string]any:
			for k, val := range m {
				p := k
				if prefix != "" {
					p = prefix + "." + k
				}
				if val == nil {
					paths = append(paths, p)
				} else {
					walk(p, val)
				}
			}
		case []any:
			for i, elem := range m {
				p := fmt.Sprintf("%s[%d]", prefix, i)
				if elem == nil {
					paths = append(paths, p)
				} else {
					walk(p, elem)
				}
			}
		}
	}
	walk("", v)
	if len(paths) == 0 {
		return nil
	}
	sort.Strings(paths)
	return paths
}

// sanitizeRequestHeaders produces a redacted copy of outbound HTTP headers for StepTrace telemetry.
func sanitizeRequestHeaders(h http.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vals := range h {
		lk := strings.ToLower(k)
		if lk == "authorization" ||
			lk == "proxy-authorization" ||
			lk == "cookie" ||
			lk == "set-cookie" ||
			strings.Contains(lk, "token") ||
			strings.Contains(lk, "secret") ||
			strings.Contains(lk, "api-key") ||
			strings.Contains(lk, "apikey") ||
			strings.Contains(lk, "signature") {
			out[k] = "***REDACTED***"
			continue
		}
		out[k] = strings.Join(vals, ", ")
	}
	return out
}
