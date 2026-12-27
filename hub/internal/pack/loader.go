package pack

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var namespaceSlugRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// LoadPackFromDir loads pack.yaml (or pack.yml / pack.json) from dir and normalizes map IDs.
func LoadPackFromDir(dir string) (*Pack, error) {
	candidates := []string{
		filepath.Join(dir, "pack.yaml"),
		filepath.Join(dir, "pack.yml"),
		filepath.Join(dir, "pack.json"),
	}
	var data []byte
	var foundPath string
	for _, p := range candidates {
		b, err := os.ReadFile(p)
		if err == nil {
			data = b
			foundPath = p
			break
		}
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("pack: read %s: %w", p, err)
		}
	}
	if foundPath == "" {
		return nil, fmt.Errorf("pack: no pack.yaml, pack.yml, or pack.json found in %s", dir)
	}
	return LoadPackFromBytes(data)
}

// LoadPackFromBytes unmarshals YAML or JSON pack definitions and normalizes embedded ID fields.
func LoadPackFromBytes(data []byte) (*Pack, error) {
	var p Pack
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("pack: decode json: %w", err)
		}
	} else {
		if err := yaml.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("pack: decode yaml: %w", err)
		}
	}
	normalizePack(&p)
	return &p, nil
}

func normalizePack(p *Pack) {
	if p == nil {
		return
	}
	for id, conn := range p.Connectors {
		if conn.ID == "" {
			conn.ID = id
		}
		for epID, ep := range conn.Endpoints {
			if ep.ID == "" {
				ep.ID = epID
			}
			ep.Method = strings.ToUpper(strings.TrimSpace(ep.Method))
			conn.Endpoints[epID] = ep
		}
		p.Connectors[id] = conn
	}
	for id, ap := range p.AssetPolicies {
		if ap.ID == "" {
			ap.ID = id
		}
		p.AssetPolicies[id] = ap
	}
	for id, surf := range p.Surfaces {
		if surf.ID == "" {
			surf.ID = id
		}
		p.Surfaces[id] = surf
	}
	for id, cap := range p.Capabilities {
		if cap.ID == "" {
			cap.ID = id
		}
		p.Capabilities[id] = cap
	}
}

// ResolveEndpoint looks up an allowlisted connector + endpoint by explicit IDs or shorthand "conn.ep".
// Raw URLs containing "://" are strictly rejected to prevent SSRF.
func (p *Pack) ResolveEndpoint(connID, epID, callShorthand string) (SystemConnector, EndpointSpec, bool) {
	if p == nil {
		return SystemConnector{}, EndpointSpec{}, false
	}
	cID := strings.TrimSpace(connID)
	eID := strings.TrimSpace(epID)
	shorthand := strings.TrimSpace(callShorthand)

	if strings.Contains(cID, "://") || strings.Contains(eID, "://") || strings.Contains(shorthand, "://") {
		return SystemConnector{}, EndpointSpec{}, false
	}

	if cID == "" && eID == "" && shorthand != "" {
		parts := strings.SplitN(shorthand, ".", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return SystemConnector{}, EndpointSpec{}, false
		}
		cID = parts[0]
		eID = parts[1]
	}
	if cID == "" || eID == "" {
		return SystemConnector{}, EndpointSpec{}, false
	}

	conn, ok := p.Connectors[cID]
	if !ok {
		return SystemConnector{}, EndpointSpec{}, false
	}
	ep, ok := conn.Endpoints[eID]
	if !ok {
		return SystemConnector{}, EndpointSpec{}, false
	}
	if ep.ID == "" {
		ep.ID = eID
	}
	if conn.ID == "" {
		conn.ID = cID
	}
	return conn, ep, true
}

// ValidateEnvMatch verifies every connector in p matches the target Hub runtime environment.
func ValidateEnvMatch(p *Pack, hubEnv string) error {
	if p == nil {
		return fmt.Errorf("%w: nil pack", ErrEnvMismatch)
	}
	if !isValidEnv(hubEnv) {
		return fmt.Errorf("%w: invalid hub env %q", ErrEnvMismatch, hubEnv)
	}
	for id, conn := range p.Connectors {
		if conn.Env != hubEnv {
			return fmt.Errorf("%w: connector %q env=%q != hub env=%q", ErrEnvMismatch, id, conn.Env, hubEnv)
		}
	}
	return nil
}

// ValidatePack runs all deterministic static security, governance, SSRF, cap, and single-write-endpoint checks.
func ValidatePack(p *Pack) []ValidationError {
	if p == nil {
		return []ValidationError{{
			Code:    ErrCodeInvalidManifest,
			Path:    "pack",
			Message: "pack is nil",
		}}
	}
	normalizePack(p)

	var errs []ValidationError
	addErr := func(code, path, msg string) {
		errs = append(errs, ValidationError{Code: code, Path: path, Message: msg})
	}

	// 1. Manifest validation
	if strings.TrimSpace(p.Manifest.ID) == "" {
		addErr(ErrCodeInvalidManifest, "manifest.id", "manifest.id is required")
	}
	if strings.TrimSpace(p.Manifest.Version) == "" {
		addErr(ErrCodeInvalidManifest, "manifest.version", "manifest.version is required")
	}
	if !namespaceSlugRe.MatchString(p.Manifest.Namespace) {
		addErr(ErrCodeNamespaceViolation, "manifest.namespace", fmt.Sprintf("invalid namespace %q (must match ^[a-z][a-z0-9_-]*$)", p.Manifest.Namespace))
	}

	// 2. SystemConnectors validation
	for connKey, conn := range p.Connectors {
		cPath := "connectors." + connKey
		if !isValidEnv(conn.Env) {
			addErr(ErrCodeInvalidEnv, cPath+".env", fmt.Sprintf("invalid env %q (must be dev, staging, or prod)", conn.Env))
		}
		if !isValidBaseURL(conn.BaseURL) {
			addErr(ErrCodeInvalidConnector, cPath+".base_url", fmt.Sprintf("invalid base_url %q (must be http/https with host)", conn.BaseURL))
		}
		if !isValidAuthMode(conn.AuthMode) {
			addErr(ErrCodeInvalidAuthMode, cPath+".auth_mode", fmt.Sprintf("invalid auth_mode %q", conn.AuthMode))
		}
		for epKey, ep := range conn.Endpoints {
			epPath := cPath + ".endpoints." + epKey
			if !isValidHTTPMethod(ep.Method) {
				addErr(ErrCodeInvalidConnector, epPath+".method", fmt.Sprintf("invalid HTTP method %q", ep.Method))
			}
			if !isSafeRelativePath(ep.Path) {
				addErr(ErrCodeUndeclaredEndpoint, epPath+".path", fmt.Sprintf("endpoint path %q must be a relative path starting with '/' without scheme", ep.Path))
			}
			if ep.Kind != EndpointKindQuery && ep.Kind != EndpointKindMutation {
				addErr(ErrCodeInvalidConnector, epPath+".kind", fmt.Sprintf("invalid endpoint kind %q (must be query or mutation)", ep.Kind))
			}
			if ep.Timeout != "" {
				d, err := time.ParseDuration(ep.Timeout)
				if err != nil || d <= 0 || d > MaxPipelineTimeout {
					addErr(ErrCodeCapExceeded, epPath+".timeout", fmt.Sprintf("endpoint timeout %q must be > 0 and <= %s", ep.Timeout, MaxPipelineTimeout))
				}
			}
		}

		// PermissionProvider validation
		if pp := conn.PermissionProvider; pp != nil {
			ppPath := cPath + ".permission_provider"
			ep, ok := conn.Endpoints[pp.EndpointID]
			if !ok {
				addErr(ErrCodeInvalidPermissionProvider, ppPath+".endpoint_id", fmt.Sprintf("permission_provider endpoint %q not declared in connector %q", pp.EndpointID, connKey))
			} else if ep.Kind != EndpointKindQuery {
				addErr(ErrCodeInvalidPermissionProvider, ppPath+".endpoint_id", fmt.Sprintf("permission_provider endpoint %q must have kind=query", pp.EndpointID))
			}
			if strings.TrimSpace(pp.PermissionsExpr) == "" {
				addErr(ErrCodeInvalidPermissionProvider, ppPath+".permissions_expr", "permission_provider.permissions_expr is required")
			}
		}
	}

	// 3. AssetPolicies validation
	for apKey, ap := range p.AssetPolicies {
		apPath := "asset_policies." + apKey
		if ap.Mode != AssetModeR1DirectOSS && ap.Mode != AssetModeR2HubStaging {
			addErr(ErrCodeInvalidAssetPolicy, apPath+".mode", fmt.Sprintf("invalid mode %q (must be r1_direct_oss or r2_hub_staging)", ap.Mode))
		}
		if len(ap.AllowedMIMEs) == 0 {
			addErr(ErrCodeInvalidAssetPolicy, apPath+".allowed_mimes", "allowed_mimes must be non-empty")
		}
		if ap.MaxSizeBytes <= 0 || ap.MaxSizeBytes > MaxAssetSizeBytes {
			addErr(ErrCodeInvalidAssetPolicy, apPath+".max_size_bytes", fmt.Sprintf("max_size_bytes (%d) must be in (0, %d]", ap.MaxSizeBytes, MaxAssetSizeBytes))
		}
		if ap.Mode == AssetModeR1DirectOSS {
			if _, _, ok := p.ResolveEndpoint(ap.ConnectorID, ap.PresignEndpointID, ""); !ok {
				addErr(ErrCodeInvalidAssetPolicy, apPath+".presign_endpoint_id", fmt.Sprintf("r1_direct_oss requires declared connector %q and presign endpoint %q", ap.ConnectorID, ap.PresignEndpointID))
			}
		}
	}

	// 4. Capabilities validation
	nsPrefix := p.Manifest.Namespace + "."
	for capKey, cap := range p.Capabilities {
		capPath := "capabilities." + capKey
		capID := cap.ID
		if capID == "" {
			capID = capKey
		}
		if p.Manifest.Namespace != "" && (!strings.HasPrefix(capKey, nsPrefix) || !strings.HasPrefix(capID, nsPrefix)) {
			addErr(ErrCodeNamespaceViolation, capPath, fmt.Sprintf("capability %q must be prefixed with namespace %q", capID, nsPrefix))
		}
		if cap.SurfaceID != "" {
			if _, ok := p.Surfaces[cap.SurfaceID]; !ok {
				addErr(ErrCodeUnknownSurface, capPath+".surface_id", fmt.Sprintf("surface %q not declared", cap.SurfaceID))
			}
		}
		if cap.AssetPolicy != "" {
			if _, ok := p.AssetPolicies[cap.AssetPolicy]; !ok {
				addErr(ErrCodeUnknownAssetPolicy, capPath+".asset_policy", fmt.Sprintf("asset policy %q not declared", cap.AssetPolicy))
			}
		}

		// Strict single-write-endpoint rule
		mutationCount := 0
		if len(cap.SaveEndpoints) > 1 || (cap.SaveEndpoint != nil && len(cap.SaveEndpoints) > 0) {
			addErr(ErrCodeMultipleWriteEndpoints, capPath+".save_endpoints", "strict single-write-endpoint rule violated: at most 1 save_endpoint is allowed per capability")
		}
		if cap.SaveEndpoint != nil {
			mutationCount++
			_, ep, ok := p.ResolveEndpoint(cap.SaveEndpoint.ConnectorID, cap.SaveEndpoint.EndpointID, cap.SaveEndpoint.Call)
			if !ok {
				addErr(ErrCodeUndeclaredEndpoint, capPath+".save_endpoint", "save_endpoint references undeclared connector/endpoint or raw URL")
			} else if ep.Kind != EndpointKindMutation {
				addErr(ErrCodeInvalidWriteEndpoint, capPath+".save_endpoint", fmt.Sprintf("save_endpoint %q must have kind=mutation", ep.ID))
			}
		} else if len(cap.SaveEndpoints) == 1 {
			mutationCount++
			ref := cap.SaveEndpoints[0]
			_, ep, ok := p.ResolveEndpoint(ref.ConnectorID, ref.EndpointID, ref.Call)
			if !ok {
				addErr(ErrCodeUndeclaredEndpoint, capPath+".save_endpoints[0]", "save_endpoints[0] references undeclared connector/endpoint")
			} else if ep.Kind != EndpointKindMutation {
				addErr(ErrCodeInvalidWriteEndpoint, capPath+".save_endpoints[0]", fmt.Sprintf("save_endpoints[0] %q must have kind=mutation", ep.ID))
			}
		}

		if cap.ReadbackEndpoint != nil {
			_, _, ok := p.ResolveEndpoint(cap.ReadbackEndpoint.ConnectorID, cap.ReadbackEndpoint.EndpointID, cap.ReadbackEndpoint.Call)
			if !ok {
				addErr(ErrCodeUndeclaredEndpoint, capPath+".readback_endpoint", "readback_endpoint references undeclared connector/endpoint")
			}
		}

		if cap.QueryPipeline != nil {
			pipeMutations := 0
			validatePipeline(p, cap.QueryPipeline, capPath+".query_pipeline", &pipeMutations, &errs)
			if mutationCount+pipeMutations > 1 {
				addErr(ErrCodeMultipleWriteEndpoints, capPath, "strict single-write-endpoint rule violated: capability cannot invoke multiple mutation endpoints")
			}
		}
	}

	// 5. Triggers validation
	for i, trig := range p.Triggers {
		tPath := fmt.Sprintf("triggers[%d]", i)
		trigMutations := 0
		validatePipeline(p, &trig.Pipeline, tPath+".pipeline", &trigMutations, &errs)
		if trigMutations > 0 {
			addErr(ErrCodeMutationInLoopOrRetry, tPath+".pipeline", "proactive trigger inspection pipelines must be read-only")
		}
	}

	return errs
}

func validatePipeline(p *Pack, spec *PipelineSpec, path string, mutationCount *int, errs *[]ValidationError) {
	addErr := func(code, pth, msg string) {
		*errs = append(*errs, ValidationError{Code: code, Path: pth, Message: msg})
	}
	if strings.TrimSpace(spec.Timeout) == "" {
		addErr(ErrCodeMissingTimeout, path+".timeout", "pipeline timeout is mandatory")
	} else {
		d, err := time.ParseDuration(spec.Timeout)
		if err != nil || d <= 0 || d > MaxPipelineTimeout {
			addErr(ErrCodeCapExceeded, path+".timeout", fmt.Sprintf("pipeline timeout %q must be > 0 and <= %s", spec.Timeout, MaxPipelineTimeout))
		}
	}
	for i, step := range spec.Steps {
		validateStep(p, step, fmt.Sprintf("%s.steps[%d]", path, i), false, mutationCount, errs)
	}
}

func validateStep(p *Pack, step StepSpec, path string, inLoop bool, mutationCount *int, errs *[]ValidationError) {
	addErr := func(code, pth, msg string) {
		*errs = append(*errs, ValidationError{Code: code, Path: pth, Message: msg})
	}

	if step.Timeout != "" {
		d, err := time.ParseDuration(step.Timeout)
		if err != nil || d <= 0 || d > MaxPipelineTimeout {
			addErr(ErrCodeCapExceeded, path+".timeout", fmt.Sprintf("step timeout %q must be > 0 and <= %s", step.Timeout, MaxPipelineTimeout))
		}
	}
	if step.Retry < 0 || step.Retry > MaxReadOnlyRetries {
		addErr(ErrCodeCapExceeded, path+".retry", fmt.Sprintf("retry (%d) must be in [0, %d]", step.Retry, MaxReadOnlyRetries))
	}

	switch step.Op {
	case OpCall:
		_, ep, ok := p.ResolveEndpoint(step.ConnectorID, step.EndpointID, step.Call)
		if !ok {
			addErr(ErrCodeUndeclaredEndpoint, path, fmt.Sprintf("undeclared endpoint or disallowed raw URL (connector=%q endpoint=%q call=%q)", step.ConnectorID, step.EndpointID, step.Call))
			return
		}
		if ep.Kind == EndpointKindMutation {
			*mutationCount++
			if inLoop || step.Retry > 0 {
				addErr(ErrCodeMutationInLoopOrRetry, path, fmt.Sprintf("mutation endpoint %q is forbidden inside for_each/paginate or with retry > 0", ep.ID))
			}
		}

	case OpSequence, OpParallel:
		for i, child := range step.Steps {
			validateStep(p, child, fmt.Sprintf("%s.steps[%d]", path, i), inLoop, mutationCount, errs)
		}

	case OpForEach:
		if step.MaxItems <= 0 || step.MaxItems > MaxForEachItems {
			addErr(ErrCodeCapExceeded, path+".max_items", fmt.Sprintf("for_each max_items (%d) must be in [1, %d]", step.MaxItems, MaxForEachItems))
		}
		if step.Concurrency <= 0 || step.Concurrency > MaxForEachConcurrency {
			addErr(ErrCodeCapExceeded, path+".concurrency", fmt.Sprintf("for_each concurrency (%d) must be in [1, %d]", step.Concurrency, MaxForEachConcurrency))
		}
		for i, child := range step.Steps {
			validateStep(p, child, fmt.Sprintf("%s.steps[%d]", path, i), true, mutationCount, errs)
		}

	case OpPaginate:
		if step.MaxPages <= 0 || step.MaxPages > MaxPaginatePages {
			addErr(ErrCodeCapExceeded, path+".max_pages", fmt.Sprintf("paginate max_pages (%d) must be in [1, %d]", step.MaxPages, MaxPaginatePages))
		}
		_, ep, ok := p.ResolveEndpoint(step.ConnectorID, step.EndpointID, step.Call)
		if !ok {
			addErr(ErrCodeUndeclaredEndpoint, path, fmt.Sprintf("paginate references undeclared endpoint (connector=%q endpoint=%q call=%q)", step.ConnectorID, step.EndpointID, step.Call))
		} else if ep.Kind == EndpointKindMutation {
			*mutationCount++
			addErr(ErrCodeMutationInLoopOrRetry, path, fmt.Sprintf("mutation endpoint %q is forbidden in paginate", ep.ID))
		}

	case OpSwitch:
		for ci, c := range step.Cases {
			for si, child := range c.Steps {
				validateStep(p, child, fmt.Sprintf("%s.cases[%d].steps[%d]", path, ci, si), inLoop, mutationCount, errs)
			}
		}
		for si, child := range step.Default {
			validateStep(p, child, fmt.Sprintf("%s.default[%d]", path, si), inLoop, mutationCount, errs)
		}

	default:
		addErr(ErrCodeInvalidOp, path+".op", fmt.Sprintf("unsupported pipeline operator %q", step.Op))
	}
}

func isValidEnv(env string) bool {
	return env == EnvDev || env == EnvStaging || env == EnvProd
}

func isValidAuthMode(mode ConnectorAuthMode) bool {
	return mode == AuthModeOAuthOBO || mode == AuthModeHubSignedHeader || mode == AuthModeServiceAccount
}

func isValidHTTPMethod(m string) bool {
	switch strings.ToUpper(strings.TrimSpace(m)) {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD":
		return true
	default:
		return false
	}
}

func isValidBaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}

func isSafeRelativePath(p string) bool {
	trimmed := strings.TrimSpace(p)
	if !strings.HasPrefix(trimmed, "/") {
		return false
	}
	if strings.HasPrefix(trimmed, "//") || strings.Contains(trimmed, "://") {
		return false
	}
	return true
}
