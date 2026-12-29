package pack

import (
	"fmt"
	"strings"
	"time"
)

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

// ValidatePack runs all deterministic static security, governance, SSRF, cap, and single-write-endpoint checks
// under strict Hub installation semantics (DraftMode: false).
func ValidatePack(p *Pack) []ValidationError {
	return ValidatePackWithOptions(p, ValidateOptions{DraftMode: false})
}

// ValidatePackWithOptions runs all static checks with configurable DraftMode and optional PackDepsLock.
func ValidatePackWithOptions(p *Pack, opts ValidateOptions) []ValidationError {
	if p == nil {
		return []ValidationError{{
			Code:    ErrCodeInvalidManifest,
			Path:    "pack",
			Message: "pack is nil",
		}}
	}
	normalizePack(p)

	var errs []ValidationError
	validateManifestAndRefs(p, opts, &errs)
	validateConnectorsAndAssets(p, &errs)
	validateCapabilities(p, opts, &errs)
	validateExportsKnowledgeAndTriggers(p, opts, &errs)
	return errs
}

func validateManifestAndRefs(p *Pack, opts ValidateOptions, errs *[]ValidationError) {
	addErr := func(code, path, msg string) {
		*errs = append(*errs, ValidationError{Code: code, Path: path, Message: msg})
	}
	if strings.TrimSpace(p.Manifest.ID) == "" {
		addErr(ErrCodeInvalidManifest, "manifest.id", "manifest.id is required")
	}
	ver := strings.TrimSpace(p.Manifest.Version)
	if opts.DraftMode {
		if ver != "" && ver != DraftVersionSentinel {
			if _, err := ParseSemver(ver); err != nil {
				addErr(ErrCodeInvalidManifest, "manifest.version", fmt.Sprintf("invalid version %q: %v", ver, err))
			}
		}
	} else if !IsFormalSemver(ver) {
		addErr(ErrCodeInvalidManifest, "manifest.version", fmt.Sprintf("manifest.version %q must be a formal semver (e.g. 1.0.0) for non-draft validation", ver))
	}
	if !namespaceSlugRe.MatchString(p.Manifest.Namespace) {
		addErr(ErrCodeNamespaceViolation, "manifest.namespace", fmt.Sprintf("invalid namespace %q (must match ^[a-z][a-z0-9_-]*$)", p.Manifest.Namespace))
	}

	for i, ref := range p.PackRefs {
		rPath := fmt.Sprintf("pack_refs[%d]", i)
		if strings.TrimSpace(ref.PackID) == "" {
			addErr(ErrCodeUndeclaredExport, rPath+".pack_id", "pack_ref.pack_id is required")
			continue
		}
		if ref.PackID == p.Manifest.ID {
			addErr(ErrCodeCrossPackCycle, rPath, fmt.Sprintf("pack %q cannot depend on itself", p.Manifest.ID))
		}
		if c := ref.Constraint(); c != "" {
			if _, err := MatchSemverRange("1.0.0", c); err != nil {
				addErr(ErrCodeInvalidManifest, rPath+".version", fmt.Sprintf("invalid semver constraint %q: %v", c, err))
			}
		}
	}
	if cycle := detectCrossPackCycle(p, opts.DepsLock); len(cycle) > 0 {
		addErr(ErrCodeCrossPackCycle, "pack_refs", fmt.Sprintf("cross-pack dependency cycle detected: %s", strings.Join(cycle, " -> ")))
	}

	seenGlobalKB := make(map[string]struct{}, len(p.GlobalKBRefs))
	for i, ref := range p.GlobalKBRefs {
		gPath := fmt.Sprintf("global_kb_refs[%d]", i)
		docID := strings.TrimSpace(ref.DocID)
		if docID == "" {
			addErr(ErrCodeInvalidGlobalKBRef, gPath+".doc_id", "global_kb_ref.doc_id is required")
		} else {
			if _, dup := seenGlobalKB[docID]; dup {
				addErr(ErrCodeInvalidGlobalKBRef, gPath+".doc_id", fmt.Sprintf("duplicate global_kb_ref doc_id %q", docID))
			}
			seenGlobalKB[docID] = struct{}{}
		}
		if ref.BaseRevision < 0 {
			addErr(ErrCodeInvalidGlobalKBRef, gPath+".base_revision", fmt.Sprintf("global_kb_ref.base_revision (%d) must be >= 0", ref.BaseRevision))
		}
		if ref.OverridePolicy != "" && ref.OverridePolicy != GlobalKBPolicyLocked && ref.OverridePolicy != GlobalKBPolicyOverridable {
			addErr(ErrCodeInvalidGlobalKBRef, gPath+".override_policy", fmt.Sprintf("invalid override_policy %q (must be locked or overridable)", ref.OverridePolicy))
		}
	}
}

func validateConnectorsAndAssets(p *Pack, errs *[]ValidationError) {
	addErr := func(code, path, msg string) {
		*errs = append(*errs, ValidationError{Code: code, Path: path, Message: msg})
	}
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
}

func validateCapabilities(p *Pack, opts ValidateOptions, errs *[]ValidationError) {
	addErr := func(code, path, msg string) {
		*errs = append(*errs, ValidationError{Code: code, Path: path, Message: msg})
	}
	nsPrefix := p.Manifest.Namespace + "."
	for capKey, capSpec := range p.Capabilities {
		capPath := "capabilities." + capKey
		capID := capSpec.ID
		if capID == "" {
			capID = capKey
		}
		if p.Manifest.Namespace != "" && (!strings.HasPrefix(capKey, nsPrefix) || !strings.HasPrefix(capID, nsPrefix)) {
			addErr(ErrCodeNamespaceViolation, capPath, fmt.Sprintf("capability %q must be prefixed with namespace %q", capID, nsPrefix))
		}
		if capSpec.SurfaceID != "" {
			if _, ok := p.Surfaces[capSpec.SurfaceID]; !ok {
				addErr(ErrCodeUnknownSurface, capPath+".surface_id", fmt.Sprintf("surface %q not declared", capSpec.SurfaceID))
			}
		}
		if capSpec.AssetPolicy != "" {
			if _, ok := p.AssetPolicies[capSpec.AssetPolicy]; !ok {
				addErr(ErrCodeUnknownAssetPolicy, capPath+".asset_policy", fmt.Sprintf("asset policy %q not declared", capSpec.AssetPolicy))
			}
		}

		mutationCount := validateCapabilityEndpoints(p, capSpec, capPath, addErr)

		if capSpec.QueryPipeline != nil {
			pipeMutations := 0
			validatePipelineWithOptions(p, capSpec.QueryPipeline, capPath+".query_pipeline", opts, &pipeMutations, errs)
			if pipeMutations > 0 {
				addErr(ErrCodeQueryMutationForbidden, capPath+".query_pipeline", "query_pipeline must be strictly read-only (mutation endpoints forbidden)")
			}
			if mutationCount+pipeMutations > 1 {
				addErr(ErrCodeMultipleWriteEndpoints, capPath, "strict single-write-endpoint rule violated: capability cannot invoke multiple mutation endpoints")
			}
		}

		validateGuardrailAndHandoffRefs(p, capSpec, capPath, nsPrefix, opts, addErr)
	}
}

func validateCapabilityEndpoints(p *Pack, capSpec Capability, capPath string, addErr func(code, path, msg string)) int {
	mutationCount := 0
	if len(capSpec.SaveEndpoints) > 1 || (capSpec.SaveEndpoint != nil && len(capSpec.SaveEndpoints) > 0) {
		addErr(ErrCodeMultipleWriteEndpoints, capPath+".save_endpoints", "strict single-write-endpoint rule violated: at most 1 save_endpoint is allowed per capability")
	}
	checkWriteRef := func(ref EndpointRef, path string) {
		mutationCount++
		if !ref.Encoding.IsValid() {
			addErr(ErrCodeInvalidWriteEndpoint, path+".encoding", fmt.Sprintf("unsupported write encoding %q", ref.Encoding))
		}
		_, ep, ok := p.ResolveEndpoint(ref.ConnectorID, ref.EndpointID, ref.Call)
		if !ok {
			addErr(ErrCodeUndeclaredEndpoint, path, "save_endpoint references undeclared connector/endpoint or raw URL")
		} else if ep.Kind != EndpointKindMutation {
			addErr(ErrCodeInvalidWriteEndpoint, path, fmt.Sprintf("save_endpoint %q must have kind=mutation", ep.ID))
		}
	}
	if capSpec.SaveEndpoint != nil {
		checkWriteRef(*capSpec.SaveEndpoint, capPath+".save_endpoint")
	} else if len(capSpec.SaveEndpoints) == 1 {
		checkWriteRef(capSpec.SaveEndpoints[0], capPath+".save_endpoints[0]")
	}
	if capSpec.ReadbackEndpoint != nil {
		if _, _, ok := p.ResolveEndpoint(capSpec.ReadbackEndpoint.ConnectorID, capSpec.ReadbackEndpoint.EndpointID, capSpec.ReadbackEndpoint.Call); !ok {
			addErr(ErrCodeUndeclaredEndpoint, capPath+".readback_endpoint", "readback_endpoint references undeclared connector/endpoint")
		}
	}
	return mutationCount
}

func validateGuardrailAndHandoffRefs(p *Pack, capSpec Capability, capPath, nsPrefix string, opts ValidateOptions, addErr func(code, path, msg string)) {
	for gi, gr := range capSpec.Guardrails {
		rawRef := strings.TrimSpace(gr.SourceDocRef)
		if rawRef == "" {
			continue
		}
		gPath := fmt.Sprintf("%s.guardrails[%d].source_doc_ref", capPath, gi)
		scope, docID, _, err := ParseSourceDocRef(rawRef)
		if err != nil {
			addErr(ErrCodeInvalidSourceDocRef, gPath, err.Error())
			continue
		}
		if scope == "global" {
			if _, ok := p.ResolveGlobalKBRef(docID); !ok {
				addErr(ErrCodeInvalidSourceDocRef, gPath, fmt.Sprintf("global source_doc_ref %q references undeclared global_kb_refs doc_id %q", rawRef, docID))
			}
		} else if strings.HasPrefix(rawRef, "pack://") {
			if _, ok := p.KnowledgeDocs[docID]; !ok {
				addErr(ErrCodeInvalidSourceDocRef, gPath, fmt.Sprintf("pack source_doc_ref %q references undeclared knowledge_docs doc_id %q", rawRef, docID))
			}
		}
	}

	for hi, edge := range capSpec.HandoffEdges {
		hPath := fmt.Sprintf("%s.handoff_edges[%d]", capPath, hi)
		target := strings.TrimSpace(edge.Target)
		if target == "" {
			addErr(ErrCodeInvalidHandoffEdge, hPath+".target", "handoff_edge target is required")
			continue
		}
		if strings.Contains(target, "::") {
			parts := strings.SplitN(target, "::", 2)
			packRefName, exportID := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			if packRefName == "" || exportID == "" {
				addErr(ErrCodeInvalidHandoffEdge, hPath+".target", fmt.Sprintf("malformed cross-pack handoff target %q", target))
				continue
			}
			ref, ok := p.ResolvePackRef(packRefName)
			if !ok {
				addErr(ErrCodeInvalidHandoffEdge, hPath+".target", fmt.Sprintf("handoff target references undeclared pack_ref %q", packRefName))
				continue
			}
			if opts.DepsLock != nil {
				if lp, hasPack := opts.DepsLock.Packs[ref.PackID]; hasPack && len(lp.Exports) > 0 {
					if _, ok := opts.DepsLock.LookupExport(ref.PackID, exportID); !ok {
						addErr(ErrCodeInvalidHandoffEdge, hPath+".target", fmt.Sprintf("handoff target export %q not found in pack-deps.lock for %q", exportID, ref.PackID))
					}
				}
			}
		} else if p.Manifest.Namespace != "" && strings.HasPrefix(target, nsPrefix) {
			if _, ok := p.Capabilities[target]; !ok {
				addErr(ErrCodeInvalidHandoffEdge, hPath+".target", fmt.Sprintf("local handoff target capability %q not declared in pack", target))
			}
		}
	}
}

func validateExportsKnowledgeAndTriggers(p *Pack, opts ValidateOptions, errs *[]ValidationError) {
	addErr := func(code, path, msg string) {
		*errs = append(*errs, ValidationError{Code: code, Path: path, Message: msg})
	}
	for expKey, exp := range p.Exports {
		expPath := "exports." + expKey
		if exp.Pipeline == nil && strings.TrimSpace(exp.CapabilityID) == "" {
			addErr(ErrCodeInvalidManifest, expPath, "exported node must declare either pipeline or capability_id")
			continue
		}
		if exp.Pipeline != nil {
			expMutations := 0
			validatePipelineWithOptions(p, exp.Pipeline, expPath+".pipeline", opts, &expMutations, errs)
			if expMutations > 0 {
				addErr(ErrCodeExportMutationForbidden, expPath+".pipeline", fmt.Sprintf("exported node %q must be strictly read-only (mutation endpoints forbidden)", expKey))
			}
		}
		if cid := strings.TrimSpace(exp.CapabilityID); cid != "" {
			targetCap, ok := p.Capabilities[cid]
			if !ok {
				addErr(ErrCodeUndeclaredExport, expPath+".capability_id", fmt.Sprintf("exported node %q references unknown capability %q", expKey, cid))
			} else if targetCap.SaveEndpoint != nil || len(targetCap.SaveEndpoints) > 0 {
				addErr(ErrCodeExportMutationForbidden, expPath+".capability_id", fmt.Sprintf("exported node %q cannot wrap capability %q that declares save_endpoint", expKey, cid))
			} else if targetCap.QueryPipeline != nil {
				capMutations := 0
				var dummy []ValidationError
				validatePipelineWithOptions(p, targetCap.QueryPipeline, expPath+".capability_id", opts, &capMutations, &dummy)
				if capMutations > 0 {
					addErr(ErrCodeExportMutationForbidden, expPath+".capability_id", fmt.Sprintf("exported node %q cannot wrap capability %q containing mutation steps", expKey, cid))
				}
			}
		}
	}

	for docKey, doc := range p.KnowledgeDocs {
		docPath := "knowledge_docs." + docKey
		if len(doc.RequiredPermissions.QualifiedKeys()) == 0 {
			addErr(ErrCodeKnowledgeMissingPermissions, docPath+".required_permissions", fmt.Sprintf("knowledge doc %q must explicitly declare required_permissions.keys", docKey))
		}
	}

	for i, trig := range p.Triggers {
		tPath := fmt.Sprintf("triggers[%d]", i)
		trigMutations := 0
		validatePipelineWithOptions(p, &trig.Pipeline, tPath+".pipeline", opts, &trigMutations, errs)
		if trigMutations > 0 {
			addErr(ErrCodeMutationInLoopOrRetry, tPath+".pipeline", "proactive trigger inspection pipelines must be read-only")
		}
	}
}
