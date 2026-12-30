package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	// PrepareStatusReady indicates prepare completed with all resolved data ready.
	PrepareStatusReady = "ready"
	// PrepareStatusAsk indicates a select step found zero matches and needs user input.
	PrepareStatusAsk = "ask"
	// PrepareStatusDisambiguate indicates a select step found multiple matches requiring user choice.
	PrepareStatusDisambiguate = "disambiguate"
)

// DisambiguateCandidate represents one candidate row projected using object.identity.disambiguate_by.
type DisambiguateCandidate struct {
	Key     string         `json:"key"`
	Display string         `json:"display"`
	Columns map[string]any `json:"columns"`
}

// PrepareOutcome captures read-only prepare state, decoded/raw step outputs, bound let/select
// variables, and any ask or disambiguation pause payloads.
type PrepareOutcome struct {
	Status     string                    `json:"status"`
	Steps      map[string]any            `json:"steps"`
	RawSteps   map[string]map[string]any `json:"raw_steps,omitempty"`
	Vars       map[string]any            `json:"vars"`
	AskField   string                    `json:"ask_field,omitempty"`
	AskHint    string                    `json:"ask_hint,omitempty"`
	Candidates []DisambiguateCandidate   `json:"candidates,omitempty"`
}

// Recommendation is a filtered, prioritized next-step operation suggestion.
type Recommendation struct {
	ID       string `json:"id"`
	OpID     string `json:"op_id"`
	Priority int    `json:"priority"`
	Reason   string `json:"reason"`
}

type prepareRunner struct {
	pack           *bizpack.Pack
	exec           *RequestExecutor
	eval           *CELEvaluator
	principal      Principal
	op             *bizpack.Operation
	input          map[string]any
	celCtx         map[string]any
	envCtx         map[string]any
	outcome        *PrepareOutcome
	requests       map[string]*bizpack.Request
	objects        map[string]*bizpack.Object
	mappingObjects map[string]string
	stepObjects    map[string]string
}

func newPrepareRunner(p *bizpack.Pack, exec *RequestExecutor, eval *CELEvaluator, principal Principal, op *bizpack.Operation, input map[string]any, sess *SessionContext, outcome *PrepareOutcome) *prepareRunner {
	now := time.Now()
	if exec != nil && exec.cfg.Now != nil {
		now = exec.cfg.Now()
	}
	r := &prepareRunner{
		pack:           p,
		exec:           exec,
		eval:           eval,
		principal:      principal,
		op:             op,
		input:          nonNilMap(deepCloneMap(input)),
		celCtx:         sess.toCELMapAt(p.Manifest.ID, now),
		envCtx:         sess.envParamsClone(),
		outcome:        outcome,
		requests:       make(map[string]*bizpack.Request, len(p.Requests)),
		objects:        make(map[string]*bizpack.Object, len(p.Objects)),
		mappingObjects: make(map[string]string, len(p.Mappings)),
		stepObjects:    make(map[string]string, len(op.Prepare.Steps)),
	}
	for i := range p.Requests {
		r.requests[p.Requests[i].ID] = &p.Requests[i]
	}
	for i := range p.Objects {
		r.objects[p.Objects[i].ID] = &p.Objects[i]
	}
	for _, m := range p.Mappings {
		r.mappingObjects[m.ID] = m.Object
	}
	return r
}

// RunPrepare executes an operation's read-only prepare phase, honoring prepare.when,
// enforcing request.effect == "read" fail-closed, and performing exact select disambiguation
// without ever silently indexing [0] on empty or ambiguous sets.
func RunPrepare(ctx context.Context, p *bizpack.Pack, exec *RequestExecutor, eval *CELEvaluator, principal Principal, op *bizpack.Operation, input map[string]any, sess *SessionContext) (*PrepareOutcome, error) {
	if p == nil {
		return nil, errors.New("engine: pack must not be nil")
	}
	if op == nil {
		return nil, errors.New("engine: operation must not be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	outcome := &PrepareOutcome{
		Status:   PrepareStatusReady,
		Steps:    make(map[string]any),
		RawSteps: make(map[string]map[string]any),
		Vars:     make(map[string]any),
	}
	if op.Prepare == nil {
		return outcome, nil
	}
	eval, err := resolvePrepareEvaluator(p, exec, eval)
	if err != nil {
		return nil, err
	}
	r := newPrepareRunner(p, exec, eval, principal, op, input, sess, outcome)
	if strings.TrimSpace(op.Prepare.When) != "" {
		ok, err := r.eval.EvalBool(ctx, op.Prepare.When, r.scope())
		if err != nil {
			return nil, fmt.Errorf("engine: prepare.when for %q: %w", op.ID, err)
		}
		if !ok {
			return outcome, nil
		}
	}
	for _, step := range op.Prepare.Steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		paused, err := r.runStep(ctx, step)
		if err != nil {
			return nil, err
		}
		if paused {
			return outcome, nil
		}
	}
	return outcome, nil
}

func resolvePrepareEvaluator(p *bizpack.Pack, exec *RequestExecutor, eval *CELEvaluator) (*CELEvaluator, error) {
	if eval != nil {
		return eval, nil
	}
	if exec != nil && exec.eval != nil {
		return exec.eval, nil
	}
	return NewCELEvaluator(p, DefaultCELTimeout, DefaultCELCostLimit)
}

func (r *prepareRunner) scope() map[string]any {
	scope := map[string]any{
		"input":   r.input,
		"prepare": r.outcome.Steps,
		"draft":   map[string]any{},
		"ctx":     r.celCtx,
	}
	for k, v := range r.outcome.Steps {
		if !isReservedPrepareVar(k) {
			scope[k] = v
		}
	}
	for k, v := range r.outcome.Vars {
		if !isReservedPrepareVar(k) {
			if _, exists := scope[k]; !exists {
				scope[k] = v
			}
		}
	}
	return scope
}

func isReservedPrepareVar(name string) bool {
	return name == "input" || name == "prepare" || name == "draft" || name == "ctx"
}

func (r *prepareRunner) runStep(ctx context.Context, step bizpack.PrepareStep) (bool, error) {
	if strings.TrimSpace(step.ID) == "" {
		return false, errors.New("engine: prepare step id must not be empty")
	}
	scope := r.scope()
	if strings.TrimSpace(step.When) != "" {
		ok, err := r.eval.EvalBool(ctx, step.When, scope)
		if err != nil {
			return false, fmt.Errorf("engine: prepare step %q when: %w", step.ID, err)
		}
		if !ok {
			return false, nil
		}
	}
	switch {
	case strings.TrimSpace(step.Call) != "":
		return false, r.execCallStep(ctx, step, scope)
	case step.Select != nil:
		return r.execSelectStep(ctx, step, scope)
	case strings.TrimSpace(step.Let) != "":
		val, err := r.eval.Eval(ctx, step.Let, scope)
		if err != nil {
			return false, fmt.Errorf("engine: prepare step %q let: %w", step.ID, err)
		}
		r.outcome.Vars[step.ID] = val
		r.outcome.Steps[step.ID] = val
		return false, nil
	default:
		return false, fmt.Errorf("engine: prepare step %q must specify call, select, or let", step.ID)
	}
}

func (r *prepareRunner) execCallStep(ctx context.Context, step bizpack.PrepareStep, scope map[string]any) error {
	req, ok := r.requests[step.Call]
	if !ok {
		return fmt.Errorf("engine: prepare step %q references unknown request %q", step.ID, step.Call)
	}
	if req.Effect != "read" {
		return fmt.Errorf("engine: prepare step %q must call effect:read request, got %q (%q)", step.ID, req.ID, req.Effect)
	}
	if r.exec == nil {
		return fmt.Errorf("engine: prepare step %q requires non-nil RequestExecutor", step.ID)
	}
	callParams := make(map[string]any, len(step.With))
	for _, k := range sortedStringKeys(step.With) {
		val, err := r.eval.Eval(ctx, step.With[k], scope)
		if err != nil {
			return fmt.Errorf("engine: prepare step %q with[%s]: %w", step.ID, k, err)
		}
		callParams[k] = val
	}
	res, err := r.exec.Execute(ctx, r.principal, req.ID, callParams, r.envCtx, "")
	if err != nil {
		return fmt.Errorf("engine: prepare step %q call %q: %w", step.ID, req.ID, err)
	}
	r.outcome.Steps[step.ID] = res.Data
	if res.Raw != nil {
		r.outcome.RawSteps[step.ID] = deepCloneMap(res.Raw)
	}
	if objID := requestTargetObjectID(req, r.mappingObjects); objID != "" {
		r.stepObjects[step.ID] = objID
	}
	return nil
}

func requestTargetObjectID(req *bizpack.Request, mappingObjects map[string]string) string {
	if req == nil || req.Response == nil {
		return ""
	}
	if req.Response.ItemMapping != "" {
		return mappingObjects[req.Response.ItemMapping]
	}
	if req.Response.Mapping != "" {
		return mappingObjects[req.Response.Mapping]
	}
	return ""
}

func (r *prepareRunner) execSelectStep(ctx context.Context, step bizpack.PrepareStep, scope map[string]any) (bool, error) {
	sel := step.Select
	card := strings.TrimSpace(sel.Cardinality)
	if card == "" {
		card = "one"
	}
	if card != "one" && card != "optional_one" {
		return false, fmt.Errorf("engine: prepare select %q invalid cardinality %q", step.ID, card)
	}
	rawList, err := r.eval.Eval(ctx, sel.From, scope)
	if err != nil {
		return false, fmt.Errorf("engine: prepare select %q from: %w", step.ID, err)
	}
	items, err := selectToAnySlice(rawList)
	if err != nil {
		return false, fmt.Errorf("engine: prepare select %q from: %w", step.ID, err)
	}
	matched, err := filterSelectItems(ctx, r.eval, sel.Where, scope, items)
	if err != nil {
		return false, fmt.Errorf("engine: prepare select %q where: %w", step.ID, err)
	}

	switch len(matched) {
	case 0:
		if card == "optional_one" {
			r.outcome.Vars[step.ID] = nil
			r.outcome.Steps[step.ID] = nil
			return false, nil
		}
		if strings.TrimSpace(sel.OnEmpty) == "" {
			return false, fmt.Errorf("engine: prepare select %q matched 0 items and has no on_empty policy", step.ID)
		}
		field, hint := parseSelectDirective(sel.OnEmpty, "ask", step.ID, "未找到匹配记录，请提供更准确的筛选条件")
		r.outcome.Status = PrepareStatusAsk
		r.outcome.AskField = field
		r.outcome.AskHint = hint
		return true, nil
	case 1:
		r.outcome.Vars[step.ID] = matched[0]
		r.outcome.Steps[step.ID] = matched[0]
		return false, nil
	default:
		if strings.TrimSpace(sel.OnAmbiguous) == "" {
			return false, fmt.Errorf("engine: prepare select %q matched %d items and has no on_ambiguous policy", step.ID, len(matched))
		}
		obj := r.resolveSelectObject(sel.From)
		field, hint := parseSelectDirective(sel.OnAmbiguous, "disambiguate", step.ID, "找到多条匹配记录，请选择目标项")
		r.outcome.Status = PrepareStatusDisambiguate
		r.outcome.AskField = field
		r.outcome.AskHint = hint
		r.outcome.Candidates = projectDisambiguateCandidates(r.pack, obj, matched)
		return true, nil
	}
}

func filterSelectItems(ctx context.Context, eval *CELEvaluator, where string, scope map[string]any, items []any) ([]any, error) {
	if strings.TrimSpace(where) == "" {
		return items, nil
	}
	out := make([]any, 0, len(items))
	whereScope := make(map[string]any, len(scope)+1)
	for k, v := range scope {
		whereScope[k] = v
	}
	for _, elem := range items {
		whereScope["item"] = elem
		ok, err := eval.EvalBool(ctx, where, whereScope)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, elem)
		}
	}
	return out, nil
}

func (r *prepareRunner) resolveSelectObject(fromExpr string) *bizpack.Object {
	root := extractSelectRootStep(fromExpr)
	if objID := r.stepObjects[root]; objID != "" {
		if obj, ok := r.objects[objID]; ok {
			return obj
		}
	}
	if r.op != nil && r.op.Object != "" {
		if obj, ok := r.objects[r.op.Object]; ok {
			return obj
		}
	}
	return nil
}

func extractSelectRootStep(fromExpr string) string {
	s := strings.TrimSpace(fromExpr)
	s = strings.TrimPrefix(s, "prepare.")
	if idx := strings.IndexAny(s, ".[("); idx > 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}

func projectDisambiguateCandidates(p *bizpack.Pack, obj *bizpack.Object, items []any) []DisambiguateCandidate {
	keyField, displayField := "id", "name"
	var colFields []string
	var objID string
	if obj != nil {
		objID = obj.ID
		if obj.Identity.Key != "" {
			keyField = obj.Identity.Key
		}
		if obj.Identity.Display != "" {
			displayField = obj.Identity.Display
		}
		if len(obj.Identity.DisambiguateBy) > 0 {
			colFields = obj.Identity.DisambiguateBy
		} else {
			colFields = obj.Identity.SummaryFields
		}
	}
	policy := buildDLPPolicy(p, objID, nil)
	out := make([]DisambiguateCandidate, 0, len(items))
	for _, elem := range items {
		m, ok := elem.(map[string]any)
		if !ok {
			label := formatScalarString(elem)
			out = append(out, DisambiguateCandidate{Key: label, Display: label, Columns: map[string]any{}})
			continue
		}
		cand := DisambiguateCandidate{Columns: make(map[string]any, len(colFields))}
		if kv, exists := m[keyField]; exists && kv != nil {
			cand.Key = formatScalarString(kv)
		}
		if dv, exists := m[displayField]; exists && dv != nil {
			cand.Display = formatScalarString(dv)
		}
		for _, col := range colFields {
			if val, exists := m[col]; exists {
				cand.Columns[col] = redactField(col, deepCloneValue(val), policy, 0, make(map[uintptr]bool))
			}
		}
		out = append(out, cand)
	}
	return out
}

func parseSelectDirective(raw, primaryPrefix, fallbackField, defaultHint string) (string, string) {
	s := strings.TrimSpace(raw)
	if s == "" || s == primaryPrefix || s == "ask" || s == "fail" || s == "ask_user" {
		return fallbackField, defaultHint
	}
	for _, prefix := range []string{primaryPrefix + ":", "ask:"} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
			break
		}
	}
	if s == "" {
		return fallbackField, defaultHint
	}
	field, hint, hasColon := strings.Cut(s, ":")
	if field = strings.TrimSpace(field); field == "" {
		field = fallbackField
	}
	if !hasColon || strings.TrimSpace(hint) == "" {
		return field, defaultHint
	}
	return field, strings.TrimSpace(hint)
}

func selectToAnySlice(v any) ([]any, error) {
	switch tv := v.(type) {
	case nil:
		return []any{}, nil
	case []any:
		return tv, nil
	case []map[string]any:
		out := make([]any, len(tv))
		for i, m := range tv {
			out[i] = m
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected list, got %T", v)
	}
}

// EvaluateRecommendations filters op.Recommend to operations present in visibleOpIDs
// whose optional CEL `when` condition evaluates to true, sorted by Priority asc then ID asc.
func EvaluateRecommendations(ctx context.Context, p *bizpack.Pack, eval *CELEvaluator, op *bizpack.Operation, visibleOpIDs map[string]bool, vars map[string]any) []Recommendation {
	if op == nil || len(op.Recommend) == 0 || len(visibleOpIDs) == 0 {
		return []Recommendation{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	evalVars := nonNilMap(vars)
	out := make([]Recommendation, 0, len(op.Recommend))
	for _, rec := range op.Recommend {
		if !visibleOpIDs[rec.Op] {
			continue
		}
		if strings.TrimSpace(rec.When) != "" {
			if eval == nil && p != nil {
				var err error
				eval, err = NewCELEvaluator(p, DefaultCELTimeout, DefaultCELCostLimit)
				if err != nil {
					continue
				}
			}
			if eval == nil {
				continue
			}
			ok, err := eval.EvalBool(ctx, rec.When, evalVars)
			if err != nil || !ok {
				continue
			}
		}
		out = append(out, Recommendation{
			ID:       rec.ID,
			OpID:     rec.Op,
			Priority: rec.Priority,
			Reason:   rec.Reason,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		if out[i].ID != out[j].ID {
			return out[i].ID < out[j].ID
		}
		return out[i].OpID < out[j].OpID
	})
	return out
}
