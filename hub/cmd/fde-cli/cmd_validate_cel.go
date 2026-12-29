package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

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
