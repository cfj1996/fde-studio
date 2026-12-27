package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/google/cel-go/cel"
)

const errCodeInvalidCELExpression = "INVALID_CEL_EXPRESSION"

// ValidateReport is the structured output of `fde-cli validate`.
type ValidateReport struct {
	Valid      bool                   `json:"valid"`
	PackID     string                 `json:"pack_id,omitempty"`
	Namespace  string                 `json:"namespace,omitempty"`
	Version    string                 `json:"version,omitempty"`
	ErrorCount int                    `json:"error_count"`
	Errors     []pack.ValidationError `json:"errors"`
}

// EvalCELReport is the structured output of `fde-cli eval-cel`.
type EvalCELReport struct {
	OK     bool   `json:"ok"`
	Kind   string `json:"kind"`
	Result any    `json:"result,omitempty"`
	Type   string `json:"type,omitempty"`
	Error  string `json:"error,omitempty"`
}

// localDownstreamAuth strips any inbound Authorization header (preserving No Token Passthrough)
// and attaches local dev subject headers without requiring any external backend.
type localDownstreamAuth struct{}

func (localDownstreamAuth) Apply(_ context.Context, req *http.Request, _ pack.Connector, principal *auth.Principal) error {
	req.Header.Del("Authorization")
	if principal != nil {
		if principal.Sub != "" {
			req.Header.Set(auth.HeaderActAsUser, principal.Sub)
		}
		if principal.SiteID != "" {
			req.Header.Set(auth.HeaderSiteID, principal.SiteID)
		}
	}
	return nil
}

func main() {
	os.Exit(RunCLI(os.Args[1:], os.Stdout, os.Stderr))
}

// RunCLI executes the zero-backend local fde-cli sidecar and returns a process exit code.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}

	switch args[0] {
	case "validate":
		return runValidate(args[1:], stdout, stderr)
	case "eval-cel":
		return runEvalCEL(args[1:], stdout, stderr)
	case "run-pipeline":
		return runPipeline(args[1:], stdout, stderr)
	case "package":
		return runPackage(args[1:], stdout, stderr)
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "fde-cli: unknown subcommand %q\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: fde-cli <command> [arguments]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Commands (zero-backend local sidecar for FDE Studio):")
	fmt.Fprintln(w, "  validate <packDir> [--draft] [--format json|text]")
	fmt.Fprintln(w, "  eval-cel --expr <expr> [--data <json>] [--kind any|bool|string]")
	fmt.Fprintln(w, "  run-pipeline <packDir> <capabilityId> [--input <json>] [--override-file <path>] [--perms <json>] [--save] [--allow-prod-readonly] [--trace]")
	fmt.Fprintln(w, "  package <packDir> --out <tar.gz> [--widget-dist-dir <dir>]")
}

func runValidate(args []string, stdout, stderr io.Writer) int {
	reordered := reorderFlags(args, map[string]bool{
		"json":  true,
		"draft": true,
	})
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)

	format := fs.String("format", "json", "output format: json or text")
	jsonFlag := fs.Bool("json", false, "output as JSON (shorthand for --format json)")
	draftFlag := fs.Bool("draft", false, "allow omitted or 0.0.0-draft manifest.version (Studio authoring mode)")

	if err := fs.Parse(reordered); err != nil {
		return 2
	}
	if *jsonFlag {
		*format = "json"
	}
	if fs.NArg() < 1 {
		fmt.Fprintln(stderr, "validate: <packDir> is required")
		return 2
	}
	packDir := fs.Arg(0)

	p, err := pack.LoadPackFromDir(packDir)
	if err != nil {
		fmt.Fprintf(stderr, "validate: failed to load pack: %v\n", err)
		return 1
	}

	lock, lockErr := pack.LoadPackDepsLock(packDir)
	if lockErr != nil && !errors.Is(lockErr, os.ErrNotExist) {
		fmt.Fprintf(stderr, "validate: failed to load pack-deps.lock: %v\n", lockErr)
		return 1
	}

	errs := pack.ValidatePackWithOptions(p, pack.ValidateOptions{
		DraftMode: *draftFlag,
		DepsLock:  lock,
	})
	celEng, err := celengine.NewEngine()
	if err != nil {
		fmt.Fprintf(stderr, "validate: init cel engine: %v\n", err)
		return 1
	}
	errs = append(errs, validatePackCEL(p, celEng)...)

	version := p.Manifest.Version
	if *draftFlag && strings.TrimSpace(version) == "" {
		version = pack.DraftVersionSentinel
	}

	report := ValidateReport{
		Valid:      len(errs) == 0,
		PackID:     p.Manifest.ID,
		Namespace:  p.Manifest.Namespace,
		Version:    version,
		ErrorCount: len(errs),
		Errors:     errs,
	}
	if report.Errors == nil {
		report.Errors = []pack.ValidationError{}
	}

	switch strings.ToLower(strings.TrimSpace(*format)) {
	case "text":
		if report.Valid {
			fmt.Fprintf(stdout, "OK: pack %s@%s (namespace=%s) passed static validation with 0 errors\n",
				report.PackID, report.Version, report.Namespace)
		} else {
			fmt.Fprintf(stdout, "FAILED: pack %s@%s has %d validation error(s):\n",
				report.PackID, report.Version, report.ErrorCount)
			for _, ve := range report.Errors {
				fmt.Fprintf(stdout, "  - [%s] %s: %s\n", ve.Code, ve.Path, ve.Message)
			}
		}
	case "json":
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	default:
		fmt.Fprintf(stderr, "validate: unsupported --format %q (must be json or text)\n", *format)
		return 2
	}

	if !report.Valid {
		return 1
	}
	return 0
}

func runEvalCEL(args []string, stdout, stderr io.Writer) int {
	reordered := reorderFlags(args, nil)
	fs := flag.NewFlagSet("eval-cel", flag.ContinueOnError)
	fs.SetOutput(stderr)

	expr := fs.String("expr", "", "CEL expression to compile and evaluate")
	dataJSON := fs.String("data", "{}", "JSON context object (keys: input, draft, base, steps, user, host, item, resp)")
	kindStr := fs.String("kind", "any", "expected output kind: any, bool, or string")

	if err := fs.Parse(reordered); err != nil {
		return 2
	}
	if strings.TrimSpace(*expr) == "" {
		fmt.Fprintln(stderr, "eval-cel: --expr is required")
		return 2
	}

	var kind celengine.OutputKind
	switch strings.ToLower(strings.TrimSpace(*kindStr)) {
	case "", "any":
		kind = celengine.KindAny
	case "bool":
		kind = celengine.KindBool
	case "string":
		kind = celengine.KindString
	default:
		fmt.Fprintf(stderr, "eval-cel: invalid --kind %q (must be any, bool, or string)\n", *kindStr)
		return 2
	}

	writeErr := func(err error) int {
		fmt.Fprintf(stderr, "eval-cel: %v\n", err)
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(EvalCELReport{
			OK:    false,
			Kind:  string(kind),
			Error: err.Error(),
		})
		return 1
	}

	var rawMap map[string]any
	if strings.TrimSpace(*dataJSON) != "" {
		if err := json.Unmarshal([]byte(*dataJSON), &rawMap); err != nil {
			return writeErr(fmt.Errorf("invalid --data JSON: %w", err))
		}
	}
	evalCtx := buildEvalContext(rawMap)

	eng, err := celengine.NewEngine()
	if err != nil {
		return writeErr(fmt.Errorf("init engine: %w", err))
	}
	prg, err := eng.Compile(*expr, kind)
	if err != nil {
		return writeErr(err)
	}

	var result any
	switch kind {
	case celengine.KindBool:
		result, err = prg.EvalBool(evalCtx)
	case celengine.KindString:
		result, err = prg.EvalString(evalCtx)
	default:
		result, err = prg.Eval(evalCtx)
	}
	if err != nil {
		return writeErr(err)
	}

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(EvalCELReport{
		OK:     true,
		Kind:   string(kind),
		Result: result,
		Type:   inferCELGoType(result),
	})
	return 0
}

func inferCELGoType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "bool"
	case string:
		return "string"
	case int, int64, uint64:
		return "int"
	case float32, float64:
		return "double"
	case []any, []string:
		return "list"
	case map[string]any:
		return "map"
	default:
		return fmt.Sprintf("%T", v)
	}
}

func runPipeline(args []string, stdout, stderr io.Writer) int {
	reordered := reorderFlags(args, map[string]bool{
		"trace":               true,
		"allow-prod-readonly": true,
		"save":                true,
	})
	fs := flag.NewFlagSet("run-pipeline", flag.ContinueOnError)
	fs.SetOutput(stderr)

	inputJSON := fs.String("input", "{}", "JSON input object for pipeline execution")
	overrideFile := fs.String("override-file", "", "path to .fde-local.json local overrides file")
	permsJSON := fs.String("perms", "", "JSON array of simulated permission keys (e.g. [\"mall-api::order:read\"])")
	traceFlag := fs.Bool("trace", false, "include formatted StepTrace[] for FDE Studio Step Inspector")
	allowProdReadonly := fs.Bool("allow-prod-readonly", false, "explicitly allow read-only query calls against env=prod connectors (prod mutations remain physically forbidden)")
	runSave := fs.Bool("save", false, "also invoke capability save_endpoint (physically blocked on env=prod)")
	userID := fs.String("user-id", "local-fde", "simulated user subject ID")
	siteID := fs.String("site-id", "", "simulated site/store ID")

	if err := fs.Parse(reordered); err != nil {
		return 2
	}
	if fs.NArg() < 2 {
		fmt.Fprintln(stderr, "run-pipeline: <packDir> and <capabilityId> are required")
		return 2
	}
	packDir := fs.Arg(0)
	capabilityID := fs.Arg(1)

	emitReport := func(rep RunPipelineReport, exitCode int) int {
		if rep.Output == nil {
			rep.Output = map[string]any{}
		}
		if rep.Steps == nil {
			rep.Steps = map[string]any{}
		}
		if rep.Traces == nil {
			rep.Traces = []EnrichedStepTrace{}
		}
		if rep.GuardrailResults == nil {
			rep.GuardrailResults = []GuardrailEvalResult{}
		}
		if rep.HandoffCandidates == nil {
			rep.HandoffCandidates = []HandoffCandidate{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return exitCode
	}

	failWith := func(code, msg string) int {
		fmt.Fprintf(stderr, "run-pipeline: %s\n", msg)
		return emitReport(RunPipelineReport{
			OK:           false,
			ErrorCode:    code,
			ErrorMessage: msg,
		}, 1)
	}

	var inputMap map[string]any
	if strings.TrimSpace(*inputJSON) != "" {
		if err := json.Unmarshal([]byte(*inputJSON), &inputMap); err != nil {
			return failWith("INVALID_INPUT", fmt.Sprintf("invalid --input JSON: %v", err))
		}
	}
	if inputMap == nil {
		inputMap = map[string]any{}
	}

	var overrides *LocalOverrides
	if strings.TrimSpace(*overrideFile) != "" {
		var ovErr error
		overrides, ovErr = loadLocalOverrides(strings.TrimSpace(*overrideFile))
		if ovErr != nil {
			return failWith("INVALID_OVERRIDES", ovErr.Error())
		}
	}

	var cliPerms []string
	hasPermsFlag := strings.TrimSpace(*permsJSON) != ""
	if hasPermsFlag {
		if err := json.Unmarshal([]byte(*permsJSON), &cliPerms); err != nil {
			return failWith("INVALID_PERMS", fmt.Sprintf("invalid --perms JSON: %v", err))
		}
	}

	p, err := pack.LoadPackFromDir(packDir)
	if err != nil {
		return failWith("LOAD_PACK_FAILED", fmt.Sprintf("load pack: %v", err))
	}
	lock, lockErr := pack.LoadPackDepsLock(packDir)
	if lockErr != nil && !errors.Is(lockErr, os.ErrNotExist) {
		return failWith("LOAD_LOCK_FAILED", fmt.Sprintf("load pack-deps.lock: %v", lockErr))
	}

	if valErrs := pack.ValidatePackWithOptions(p, pack.ValidateOptions{DraftMode: true, DepsLock: lock}); len(valErrs) > 0 {
		return failWith(valErrs[0].Code, fmt.Sprintf("pack failed static validation (%d error(s)): %s", len(valErrs), valErrs[0].Error()))
	}

	// Apply local connector URL overrides to a cloned pack before safety & execution checks.
	execPack := applyConnectorOverrides(p, overrides)

	capSpec, ok := execPack.Capabilities[capabilityID]
	if !ok {
		return failWith("UNKNOWN_CAPABILITY", fmt.Sprintf("capability %q not found in pack %q", capabilityID, execPack.Manifest.ID))
	}
	if capSpec.QueryPipeline == nil && capSpec.SaveEndpoint == nil {
		return failWith("INVALID_CAPABILITY", fmt.Sprintf("capability %q has neither query_pipeline nor save_endpoint", capabilityID))
	}

	// Physical local-mode guard pre-check (checks BOTH connector.Env == prod AND prod_domain_blocklist):
	if err := checkLocalModeEnvSafetyWithOverrides(execPack, capSpec, *runSave, *allowProdReadonly, overrides); err != nil {
		errCode := "PROD_LOCKED"
		if errors.Is(err, pack.ErrProdWriteForbiddenInLocalMode) {
			errCode = "ErrProdWriteForbiddenInLocalMode"
		}
		return failWith(errCode, err.Error())
	}

	celEng, err := celengine.NewEngine()
	if err != nil {
		return failWith("CEL_INIT_FAILED", fmt.Sprintf("init cel engine: %v", err))
	}

	runner, err := newLocalPipelineRunner(celEng, overrides, lock, cliPerms, hasPermsFlag, *allowProdReadonly)
	if err != nil {
		return failWith("RUNNER_INIT_FAILED", err.Error())
	}

	// Fail-Closed check for the primary capability's required_permissions (when --perms or simulated_permissions are active).
	if allowed, missing := runner.hasPermission(capSpec.RequiredPermissions); !allowed {
		return failWith("NON_RETRYABLE_BUSINESS", fmt.Sprintf("permission denied for capability %q (missing: %s)", capabilityID, missing))
	}

	principal := &auth.Principal{
		Sub:    strings.TrimSpace(*userID),
		SiteID: strings.TrimSpace(*siteID),
	}

	ctx := context.Background()
	report := RunPipelineReport{
		OK:     true,
		Output: map[string]any{},
		Steps:  map[string]any{},
		Traces: []EnrichedStepTrace{},
	}

	if capSpec.QueryPipeline != nil {
		out, steps, traces, runErr := runner.runSpec(ctx, execPack, packDir, *capSpec.QueryPipeline, inputMap, principal, nil, 0)
		report.Output = out
		report.Steps = steps
		report.Traces = traces
		if runErr != nil {
			report.OK = false
			report.ErrorCode = classifyRunErrorCode(runErr)
			report.ErrorMessage = runErr.Error()
			fmt.Fprintf(stderr, "run-pipeline: %v\n", runErr)
			return emitReport(report, 1)
		}
	}

	// Evaluate deterministic CEL guardrails (with source_doc_ref provenance).
	report.GuardrailResults = runner.evaluateGuardrails(capSpec, inputMap, report.Output, report.Steps, principal)

	if (*runSave || capSpec.QueryPipeline == nil) && capSpec.SaveEndpoint != nil {
		// Hard guardrail gate: if any guardrail failed, block save_endpoint with 0 downstream write calls.
		for _, gr := range report.GuardrailResults {
			if !gr.Passed {
				report.OK = false
				report.ErrorCode = "GUARDRAIL_BLOCKED"
				report.ErrorMessage = fmt.Sprintf("guardrail %q blocked mutation: %s", gr.RuleID, gr.Message)
				fmt.Fprintf(stderr, "run-pipeline: %s\n", report.ErrorMessage)
				return emitReport(report, 1)
			}
		}

		saveStart := time.Now()
		var (
			saveOut any
			saveErr error
			capture = &httpCallCapture{}
		)

		// Check step_overrides["save_endpoint"] or step_overrides[saveEndpointID] first.
		var saveOv *StepOverride
		if overrides != nil {
			if ov, exists := overrides.StepOverrides["save_endpoint"]; exists {
				saveOv = &ov
			} else if capSpec.SaveEndpoint.EndpointID != "" {
				if ov, exists := overrides.StepOverrides[capSpec.SaveEndpoint.EndpointID]; exists {
					saveOv = &ov
				}
			}
		}

		if saveOv != nil {
			saveOut, saveErr = runner.applyStepOverride(ctx, "save_endpoint", *saveOv)
		} else {
			conn, ep, ok := execPack.ResolveEndpoint(capSpec.SaveEndpoint.ConnectorID, capSpec.SaveEndpoint.EndpointID, capSpec.SaveEndpoint.Call)
			if !ok {
				saveErr = fmt.Errorf("undeclared save_endpoint")
			} else {
				callCtx := withStepHTTPMeta(ctx, stepHTTPMeta{
					connectorID: conn.ID,
					isMutation:  ep.Kind == pack.EndpointKindMutation,
					capture:     capture,
				})
				saveOut, saveErr = runner.exec.CallEndpoint(callCtx, execPack, *capSpec.SaveEndpoint, inputMap, inputMap, principal)
			}
		}

		saveTrace := EnrichedStepTrace{
			StepID:                "save_endpoint",
			Op:                    string(pack.OpCall),
			Input:                 inputMap,
			Output:                saveOut,
			DurationMs:            time.Since(saveStart).Milliseconds(),
			NullFields:            collectNullFields(saveOut),
			RequestURL:            capture.RequestURL,
			SanitizedHeaders:      capture.SanitizedHeaders,
			AuthorizationStripped: capture.AuthorizationStripped,
		}

		if saveErr != nil {
			saveTrace.Error = saveErr.Error()
			report.Traces = append(report.Traces, saveTrace)
			report.OK = false

			// Non-idempotent timeout -> lock into manual_review with retry=0 (zero duplicate writes).
			if !capSpec.Idempotent && (errors.Is(saveErr, context.DeadlineExceeded) || strings.Contains(strings.ToLower(saveErr.Error()), "timeout")) {
				bizKey := ""
				if strings.TrimSpace(capSpec.BusinessObjectKeyExpr) != "" {
					if v, kErr := celEng.EvalString(capSpec.BusinessObjectKeyExpr, celengine.EvalContext{
						Input: inputMap,
						Draft: inputMap,
						Steps: report.Steps,
					}); kErr == nil {
						bizKey = v
					}
				}
				report.ErrorCode = "MANUAL_REVIEW_REQUIRED"
				report.ErrorMessage = fmt.Sprintf("non-idempotent save_endpoint timed out: %v", saveErr)
				report.ManualReviewLock = &ManualReviewLock{
					Locked:            true,
					Status:            "manual_review",
					BusinessObjectKey: bizKey,
					RetryCount:        0,
					Reason:            "non-idempotent write timed out; retries physically disabled (retry=0) and locked for manual review",
				}
				fmt.Fprintf(stderr, "run-pipeline: %s\n", report.ErrorMessage)
				return emitReport(report, 1)
			}

			report.ErrorCode = classifyRunErrorCode(saveErr)
			report.ErrorMessage = saveErr.Error()
			fmt.Fprintf(stderr, "run-pipeline: %v\n", saveErr)
			return emitReport(report, 1)
		}

		report.Steps["save_endpoint"] = saveOut
		report.Output["save_endpoint"] = saveOut
		report.Traces = append(report.Traces, saveTrace)
	}

	// Compute entity-driven handoff candidates filtered Fail-Closed by caller permissions.
	report.HandoffCandidates = runner.evaluateHandoffCandidates(execPack, packDir, capSpec, inputMap, report.Output, report.Steps, principal)

	_ = traceFlag // traces are always included in RunPipelineReport JSON for Step Inspector
	return emitReport(report, 0)
}

func classifyRunErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, pack.ErrProdWriteForbiddenInLocalMode) {
		return "ErrProdWriteForbiddenInLocalMode"
	}
	msg := err.Error()
	for _, code := range []string{
		pack.ErrCodeCrossPackCycle,
		pack.ErrCodeUndeclaredExport,
		pack.ErrCodeExportMutationForbidden,
		"NON_RETRYABLE_BUSINESS",
		"RETRYABLE_UPSTREAM",
	} {
		if strings.Contains(msg, code) {
			return code
		}
	}
	return "EXECUTION_ERROR"
}

func checkLocalModeEnvSafety(p *pack.Pack, capSpec pack.Capability, runSave, allowProdReadonly bool) error {
	return checkLocalModeEnvSafetyWithOverrides(p, capSpec, runSave, allowProdReadonly, nil)
}

func checkLocalModeEnvSafetyWithOverrides(p *pack.Pack, capSpec pack.Capability, runSave, allowProdReadonly bool, overrides *LocalOverrides) error {
	var hasProdQuery bool
	var blocklist []string
	if overrides != nil {
		blocklist = overrides.ProdDomainBlocklist
	}

	checkRef := func(connID, epID, shorthand string) error {
		conn, ep, ok := p.ResolveEndpoint(connID, epID, shorthand)
		if !ok {
			return nil
		}
		isProdTarget := conn.Env == pack.EnvProd || isProdBlocklistedURL(conn.BaseURL, blocklist)
		if isProdTarget {
			if ep.Kind == pack.EndpointKindMutation {
				return fmt.Errorf("%w: connector=%q endpoint=%q base_url=%q", pack.ErrProdWriteForbiddenInLocalMode, conn.ID, ep.ID, conn.BaseURL)
			}
			hasProdQuery = true
		}
		return nil
	}

	var walkSteps func(steps []pack.StepSpec) error
	walkSteps = func(steps []pack.StepSpec) error {
		for _, st := range steps {
			switch st.Op {
			case pack.OpCall, pack.OpPaginate:
				if _, _, isCross := pack.ParseCrossPackCall(st); isCross {
					continue
				}
				if err := checkRef(st.ConnectorID, st.EndpointID, st.Call); err != nil {
					return err
				}
			case pack.OpSequence, pack.OpParallel, pack.OpForEach:
				if st.ConnectorID != "" || st.EndpointID != "" || st.Call != "" {
					if err := checkRef(st.ConnectorID, st.EndpointID, st.Call); err != nil {
						return err
					}
				}
				if err := walkSteps(st.Steps); err != nil {
					return err
				}
			case pack.OpSwitch:
				for _, c := range st.Cases {
					if err := walkSteps(c.Steps); err != nil {
						return err
					}
				}
				if err := walkSteps(st.Default); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if capSpec.QueryPipeline != nil {
		if err := walkSteps(capSpec.QueryPipeline.Steps); err != nil {
			return err
		}
	}
	if (runSave || capSpec.QueryPipeline == nil) && capSpec.SaveEndpoint != nil {
		if err := checkRef(capSpec.SaveEndpoint.ConnectorID, capSpec.SaveEndpoint.EndpointID, capSpec.SaveEndpoint.Call); err != nil {
			return err
		}
	}

	if hasProdQuery && !allowProdReadonly {
		return errors.New("refusing to invoke env=prod read-only connector in local mode without --allow-prod-readonly")
	}
	return nil
}

func buildEvalContext(raw map[string]any) celengine.EvalContext {
	if len(raw) == 0 {
		return celengine.EvalContext{}
	}
	knownKeys := []string{"input", "draft", "base", "steps", "user", "host", "item", "resp"}
	hasKnown := false
	for _, k := range knownKeys {
		if _, ok := raw[k]; ok {
			hasKnown = true
			break
		}
	}
	if !hasKnown {
		return celengine.EvalContext{Input: raw}
	}

	var ctx celengine.EvalContext
	if m, ok := raw["input"].(map[string]any); ok {
		ctx.Input = m
	}
	if m, ok := raw["draft"].(map[string]any); ok {
		ctx.Draft = m
	}
	if m, ok := raw["base"].(map[string]any); ok {
		ctx.Base = m
	}
	if m, ok := raw["steps"].(map[string]any); ok {
		ctx.Steps = m
	}
	if m, ok := raw["user"].(map[string]any); ok {
		ctx.User = m
	}
	if m, ok := raw["host"].(map[string]any); ok {
		ctx.Host = m
	}
	if v, ok := raw["item"]; ok {
		ctx.Item = v
	}
	if v, ok := raw["resp"]; ok {
		ctx.Resp = v
	}
	return ctx
}

func validatePackCEL(p *pack.Pack, eng *celengine.Engine) []pack.ValidationError {
	var errs []pack.ValidationError
	checkExpr := func(path, expr string, kind celengine.OutputKind) {
		if strings.TrimSpace(expr) == "" {
			return
		}
		if _, err := eng.Compile(expr, kind); err != nil {
			errs = append(errs, pack.ValidationError{
				Code:    errCodeInvalidCELExpression,
				Path:    path,
				Message: err.Error(),
			})
		}
	}

	dynMap := cel.MapType(cel.StringType, cel.DynType)
	handoffEnv, _ := cel.NewEnv(
		cel.Variable("output", dynMap),
		cel.Variable("input", dynMap),
		cel.Variable("draft", dynMap),
		cel.Variable("base", dynMap),
		cel.Variable("steps", dynMap),
		cel.Variable("user", dynMap),
		cel.Variable("host", dynMap),
		cel.Variable("item", cel.DynType),
		cel.Variable("resp", cel.DynType),
	)
	checkHandoffExpr := func(path, expr string, requireBool bool) {
		trimmed := strings.TrimSpace(expr)
		if trimmed == "" || handoffEnv == nil {
			return
		}
		ast, iss := handoffEnv.Compile(trimmed)
		if iss != nil && iss.Err() != nil {
			errs = append(errs, pack.ValidationError{
				Code:    errCodeInvalidCELExpression,
				Path:    path,
				Message: iss.Err().Error(),
			})
			return
		}
		if requireBool && !ast.OutputType().IsExactType(cel.BoolType) {
			errs = append(errs, pack.ValidationError{
				Code:    errCodeInvalidCELExpression,
				Path:    path,
				Message: fmt.Sprintf("expected bool output, got %s", ast.OutputType().String()),
			})
		}
	}

	connKeys := make([]string, 0, len(p.Connectors))
	for k := range p.Connectors {
		connKeys = append(connKeys, k)
	}
	sort.Strings(connKeys)
	for _, k := range connKeys {
		conn := p.Connectors[k]
		if pp := conn.PermissionProvider; pp != nil {
			checkExpr("connectors."+k+".permission_provider.permissions_expr", pp.PermissionsExpr, celengine.KindAny)
			checkExpr("connectors."+k+".permission_provider.data_scopes_expr", pp.DataScopesExpr, celengine.KindAny)
		}
	}

	capKeys := make([]string, 0, len(p.Capabilities))
	for k := range p.Capabilities {
		capKeys = append(capKeys, k)
	}
	sort.Strings(capKeys)
	for _, k := range capKeys {
		capSpec := p.Capabilities[k]
		base := "capabilities." + k
		for i, g := range capSpec.Guardrails {
			checkExpr(fmt.Sprintf("%s.guardrails[%d].expr", base, i), g.Expr, celengine.KindBool)
		}
		checkExpr(base+".approval_route_expr", capSpec.ApprovalRouteExpr, celengine.KindString)
		checkExpr(base+".business_object_key_expr", capSpec.BusinessObjectKeyExpr, celengine.KindString)
		for i, dlp := range capSpec.DLPRules {
			checkExpr(fmt.Sprintf("%s.dlp_rules[%d].condition", base, i), dlp.Condition, celengine.KindBool)
		}
		for i, act := range capSpec.AtomicActions {
			checkExpr(fmt.Sprintf("%s.atomic_actions[%d].update_expr", base, i), act.UpdateExpr, celengine.KindAny)
		}
		for i, edge := range capSpec.HandoffEdges {
			hBase := fmt.Sprintf("%s.handoff_edges[%d]", base, i)
			checkHandoffExpr(hBase+".when_expr", edge.WhenExpr, true)
			pmKeys := make([]string, 0, len(edge.ParamMapping))
			for pk := range edge.ParamMapping {
				pmKeys = append(pmKeys, pk)
			}
			sort.Strings(pmKeys)
			for _, pk := range pmKeys {
				checkHandoffExpr(hBase+".param_mapping."+pk, edge.ParamMapping[pk], false)
			}
		}
		if capSpec.QueryPipeline != nil {
			validatePipelineCEL(capSpec.QueryPipeline, base+".query_pipeline", checkExpr)
		}
	}

	expKeys := make([]string, 0, len(p.Exports))
	for k := range p.Exports {
		expKeys = append(expKeys, k)
	}
	sort.Strings(expKeys)
	for _, k := range expKeys {
		exp := p.Exports[k]
		if exp.Pipeline != nil {
			validatePipelineCEL(exp.Pipeline, "exports."+k+".pipeline", checkExpr)
		}
	}

	for i, trig := range p.Triggers {
		base := fmt.Sprintf("triggers[%d]", i)
		checkExpr(base+".alert_condition", trig.AlertCondition, celengine.KindBool)
		checkExpr(base+".card_title_expr", trig.CardTitleExpr, celengine.KindString)
		checkExpr(base+".card_summary_expr", trig.CardSummaryExpr, celengine.KindString)
		validatePipelineCEL(&trig.Pipeline, base+".pipeline", checkExpr)
	}

	return errs
}

func validatePipelineCEL(spec *pack.PipelineSpec, base string, checkExpr func(string, string, celengine.OutputKind)) {
	var walkSteps func(steps []pack.StepSpec, prefix string)
	walkSteps = func(steps []pack.StepSpec, prefix string) {
		for i, st := range steps {
			pth := fmt.Sprintf("%s[%d]", prefix, i)
			paramKeys := make([]string, 0, len(st.Params))
			for pk := range st.Params {
				paramKeys = append(paramKeys, pk)
			}
			sort.Strings(paramKeys)
			for _, pk := range paramKeys {
				checkExpr(pth+".params."+pk, st.Params[pk], celengine.KindAny)
			}
			checkExpr(pth+".body_expr", st.BodyExpr, celengine.KindAny)
			checkExpr(pth+".items_expr", st.ItemsExpr, celengine.KindAny)
			checkExpr(pth+".cursor_expr", st.CursorExpr, celengine.KindAny)
			walkSteps(st.Steps, pth+".steps")
			for ci, c := range st.Cases {
				checkExpr(fmt.Sprintf("%s.cases[%d].when", pth, ci), c.When, celengine.KindBool)
				walkSteps(c.Steps, fmt.Sprintf("%s.cases[%d].steps", pth, ci))
			}
			walkSteps(st.Default, pth+".default")
		}
	}
	walkSteps(spec.Steps, base+".steps")

	outKeys := make([]string, 0, len(spec.Output))
	for k := range spec.Output {
		outKeys = append(outKeys, k)
	}
	sort.Strings(outKeys)
	for _, k := range outKeys {
		checkExpr(base+".output."+k, spec.Output[k], celengine.KindAny)
	}
}

// reorderFlags moves flags ahead of positional arguments so standard Go flag.FlagSet
// parses flags regardless of whether they appear before or after positional arguments.
func reorderFlags(args []string, boolFlags map[string]bool) []string {
	var flags []string
	var positionals []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			flags = append(flags, arg)
			if strings.Contains(arg, "=") {
				continue
			}
			name := strings.TrimLeft(arg, "-")
			if !boolFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			positionals = append(positionals, arg)
		}
	}
	return append(flags, positionals...)
}
