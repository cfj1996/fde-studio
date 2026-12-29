package pack

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// detectCrossPackCycle performs DFS 3-color cycle detection starting from p.Manifest.ID using p.PackRefs
// and transitive dependency edges recorded in lock.
func detectCrossPackCycle(p *Pack, lock *PackDepsLock) []string {
	if p == nil || strings.TrimSpace(p.Manifest.ID) == "" || len(p.PackRefs) == 0 {
		return nil
	}

	adj := make(map[string][]string)
	addEdge := func(from, to string) {
		f, t := strings.TrimSpace(from), strings.TrimSpace(to)
		if f == "" || t == "" {
			return
		}
		for _, existing := range adj[f] {
			if existing == t {
				return
			}
		}
		adj[f] = append(adj[f], t)
	}

	for _, ref := range p.PackRefs {
		addEdge(p.Manifest.ID, ref.PackID)
	}
	if lock != nil {
		for pid, lp := range lock.Packs {
			from := lp.PackID
			if from == "" {
				from = pid
			}
			for _, dep := range lp.Dependencies {
				addEdge(from, dep)
			}
			for _, ref := range lp.PackRefs {
				addEdge(from, ref.PackID)
			}
			for _, le := range lp.Exports {
				for _, dep := range le.Dependencies {
					addEdge(from, dep)
				}
			}
		}
		for _, le := range lock.Exports {
			if le.PackID != "" {
				for _, dep := range le.Dependencies {
					addEdge(le.PackID, dep)
				}
			}
		}
	}

	for k := range adj {
		sort.Strings(adj[k])
	}

	const (
		colorWhite = 0
		colorGray  = 1
		colorBlack = 2
	)
	color := make(map[string]int)
	var stack []string

	var dfs func(node string) []string
	dfs = func(node string) []string {
		color[node] = colorGray
		stack = append(stack, node)
		for _, next := range adj[node] {
			switch color[next] {
			case colorGray:
				for i, n := range stack {
					if n == next {
						cycle := make([]string, 0, len(stack)-i+1)
						cycle = append(cycle, stack[i:]...)
						cycle = append(cycle, next)
						return cycle
					}
				}
			case colorWhite:
				if cyc := dfs(next); len(cyc) > 0 {
					return cyc
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[node] = colorBlack
		return nil
	}

	return dfs(p.Manifest.ID)
}

func validatePipeline(p *Pack, spec *PipelineSpec, path string, mutationCount *int, errs *[]ValidationError) {
	validatePipelineWithOptions(p, spec, path, ValidateOptions{}, mutationCount, errs)
}

func validatePipelineWithOptions(p *Pack, spec *PipelineSpec, path string, opts ValidateOptions, mutationCount *int, errs *[]ValidationError) {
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
		validateStepWithOptions(p, step, fmt.Sprintf("%s.steps[%d]", path, i), false, opts, mutationCount, errs)
	}
}

func validateStepWithOptions(p *Pack, step StepSpec, path string, inLoop bool, opts ValidateOptions, mutationCount *int, errs *[]ValidationError) {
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
		if packRefName, exportID, isCrossPack := ParseCrossPackCall(step); isCrossPack {
			if packRefName == "" || exportID == "" {
				addErr(ErrCodeUndeclaredExport, path, fmt.Sprintf("cross-pack call requires both pack_ref and export_id (pack_ref=%q export_id=%q)", packRefName, exportID))
				return
			}
			ref, ok := p.ResolvePackRef(packRefName)
			if !ok {
				addErr(ErrCodeUndeclaredExport, path, fmt.Sprintf("undeclared cross-pack pack_ref %q (export_id=%q)", packRefName, exportID))
				return
			}
			if opts.DepsLock != nil {
				if _, ok := opts.DepsLock.LookupExport(ref.PackID, exportID); !ok {
					addErr(ErrCodeUndeclaredExport, path, fmt.Sprintf("export %q not found in pack-deps.lock for pack %q", exportID, ref.PackID))
				}
			}
			return
		}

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

	case OpTransform:
		// Zero-I/O pure CEL transform / field_mappings / output_pick step.

	case OpSequence, OpParallel:
		for i, child := range step.Steps {
			validateStepWithOptions(p, child, fmt.Sprintf("%s.steps[%d]", path, i), inLoop, opts, mutationCount, errs)
		}

	case OpForEach:
		if step.MaxItems <= 0 || step.MaxItems > MaxForEachItems {
			addErr(ErrCodeCapExceeded, path+".max_items", fmt.Sprintf("for_each max_items (%d) must be in [1, %d]", step.MaxItems, MaxForEachItems))
		}
		if step.Concurrency <= 0 || step.Concurrency > MaxForEachConcurrency {
			addErr(ErrCodeCapExceeded, path+".concurrency", fmt.Sprintf("for_each concurrency (%d) must be in [1, %d]", step.Concurrency, MaxForEachConcurrency))
		}
		for i, child := range step.Steps {
			validateStepWithOptions(p, child, fmt.Sprintf("%s.steps[%d]", path, i), true, opts, mutationCount, errs)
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
				validateStepWithOptions(p, child, fmt.Sprintf("%s.cases[%d].steps[%d]", path, ci, si), inLoop, opts, mutationCount, errs)
			}
		}
		for si, child := range step.Default {
			validateStepWithOptions(p, child, fmt.Sprintf("%s.default[%d]", path, si), inLoop, opts, mutationCount, errs)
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
