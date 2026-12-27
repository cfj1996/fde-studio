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
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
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
	Result any    `json:"result"`
}

// localDownstreamAuth strips any inbound Authorization header (preserving No Token Passthrough)
// and optionally attaches local dev headers without requiring any external backend.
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
	fmt.Fprintln(w, "  validate <packDir> [--format json|text]")
	fmt.Fprintln(w, "  eval-cel --expr <expr> [--data <json>] [--kind any|bool|string]")
	fmt.Fprintln(w, "  run-pipeline <packDir> <capabilityId> [--input <json>] [--trace] [--allow-prod-readonly]")
}

func runValidate(args []string, stdout, stderr io.Writer) int {
	reordered := reorderFlags(args, map[string]bool{"json": true})
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)

	format := fs.String("format", "json", "output format: json or text")
	jsonFlag := fs.Bool("json", false, "output as JSON (shorthand for --format json)")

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

	errs := pack.ValidatePack(p)
	celEng, err := celengine.NewEngine()
	if err != nil {
		fmt.Fprintf(stderr, "validate: init cel engine: %v\n", err)
		return 1
	}
	errs = append(errs, validatePackCEL(p, celEng)...)

	report := ValidateReport{
		Valid:      len(errs) == 0,
		PackID:     p.Manifest.ID,
		Namespace:  p.Manifest.Namespace,
		Version:    p.Manifest.Version,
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

	var rawMap map[string]any
	if strings.TrimSpace(*dataJSON) != "" {
		if err := json.Unmarshal([]byte(*dataJSON), &rawMap); err != nil {
			fmt.Fprintf(stderr, "eval-cel: invalid --data JSON: %v\n", err)
			return 1
		}
	}
	evalCtx := buildEvalContext(rawMap)

	eng, err := celengine.NewEngine()
	if err != nil {
		fmt.Fprintf(stderr, "eval-cel: init engine: %v\n", err)
		return 1
	}
	prg, err := eng.Compile(*expr, kind)
	if err != nil {
		fmt.Fprintf(stderr, "eval-cel: %v\n", err)
		return 1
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
		fmt.Fprintf(stderr, "eval-cel: %v\n", err)
		return 1
	}

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(EvalCELReport{
		OK:     true,
		Kind:   string(kind),
		Result: result,
	})
	return 0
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

	var inputMap map[string]any
	if strings.TrimSpace(*inputJSON) != "" {
		if err := json.Unmarshal([]byte(*inputJSON), &inputMap); err != nil {
			fmt.Fprintf(stderr, "run-pipeline: invalid --input JSON: %v\n", err)
			return 1
		}
	}
	if inputMap == nil {
		inputMap = map[string]any{}
	}

	p, err := pack.LoadPackFromDir(packDir)
	if err != nil {
		fmt.Fprintf(stderr, "run-pipeline: load pack: %v\n", err)
		return 1
	}
	if valErrs := pack.ValidatePack(p); len(valErrs) > 0 {
		fmt.Fprintf(stderr, "run-pipeline: pack failed static validation (%d error(s)): %s\n", len(valErrs), valErrs[0].Error())
		return 1
	}

	capSpec, ok := p.Capabilities[capabilityID]
	if !ok {
		fmt.Fprintf(stderr, "run-pipeline: capability %q not found in pack %q\n", capabilityID, p.Manifest.ID)
		return 1
	}
	if capSpec.QueryPipeline == nil && capSpec.SaveEndpoint == nil {
		fmt.Fprintf(stderr, "run-pipeline: capability %q has neither query_pipeline nor save_endpoint\n", capabilityID)
		return 1
	}

	// Physical local-mode guard pre-check (in addition to pipeline.Executor LocalDevMode=true):
	// 1. ANY env==prod mutation is ALWAYS physically forbidden with pack.ErrProdWriteForbiddenInLocalMode.
	// 2. env==prod read-only queries require explicit --allow-prod-readonly opt-in.
	if err := checkLocalModeEnvSafety(p, capSpec, *runSave, *allowProdReadonly); err != nil {
		fmt.Fprintf(stderr, "run-pipeline: %v\n", err)
		return 1
	}

	celEng, err := celengine.NewEngine()
	if err != nil {
		fmt.Fprintf(stderr, "run-pipeline: init cel engine: %v\n", err)
		return 1
	}

	exec := pipeline.NewExecutorWithConfig(
		celEng,
		&http.Client{Timeout: pack.MaxPipelineTimeout},
		localDownstreamAuth{},
		pipeline.ExecutorConfig{LocalDevMode: true},
	)

	principal := &auth.Principal{
		Sub:    strings.TrimSpace(*userID),
		SiteID: strings.TrimSpace(*siteID),
	}

	ctx := context.Background()
	var res *pipeline.ExecutionResult

	if capSpec.QueryPipeline != nil {
		res, err = exec.Run(ctx, p, *capSpec.QueryPipeline, inputMap, principal)
		if err != nil {
			fmt.Fprintf(stderr, "run-pipeline: %v\n", err)
			return 1
		}
	} else {
		res = &pipeline.ExecutionResult{
			Output: map[string]any{},
			Steps:  map[string]any{},
			Traces: []pipeline.StepTrace{},
		}
	}

	if (*runSave || capSpec.QueryPipeline == nil) && capSpec.SaveEndpoint != nil {
		start := time.Now()
		saveOut, err := exec.CallEndpoint(ctx, p, *capSpec.SaveEndpoint, inputMap, inputMap, principal)
		if err != nil {
			fmt.Fprintf(stderr, "run-pipeline: %v\n", err)
			return 1
		}
		res.Steps["save_endpoint"] = saveOut
		res.Output["save_endpoint"] = saveOut
		res.Traces = append(res.Traces, pipeline.StepTrace{
			StepID:     "save_endpoint",
			Op:         string(pack.OpCall),
			Input:      inputMap,
			Output:     saveOut,
			DurationMs: time.Since(start).Milliseconds(),
		})
	}

	if res.Traces == nil {
		res.Traces = []pipeline.StepTrace{}
	}
	_ = traceFlag // traces are always included in ExecutionResult JSON for Step Inspector

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(res)
	return 0
}

func checkLocalModeEnvSafety(p *pack.Pack, capSpec pack.Capability, runSave, allowProdReadonly bool) error {
	var hasProdQuery bool
	checkRef := func(connID, epID, shorthand string) error {
		conn, ep, ok := p.ResolveEndpoint(connID, epID, shorthand)
		if !ok {
			return nil
		}
		if conn.Env == pack.EnvProd {
			if ep.Kind == pack.EndpointKindMutation {
				return fmt.Errorf("%w: connector=%q endpoint=%q", pack.ErrProdWriteForbiddenInLocalMode, conn.ID, ep.ID)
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
		if capSpec.QueryPipeline != nil {
			validatePipelineCEL(capSpec.QueryPipeline, base+".query_pipeline", checkExpr)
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
