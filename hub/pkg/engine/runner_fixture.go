package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	FixtureKindNormal              = "normal"
	FixtureKindNegativeRule        = "negative_rule"
	FixtureKindOverwriteRegression = "overwrite_regression"

	FixtureStatusPassed              = "passed"
	FixtureStatusFailed              = "failed"
	FixtureStatusLegacyValidationGap = "legacy_validation_gap"
)

// FixtureSuite represents a declarative online test fixture suite (`tests/fixtures.yaml`).
type FixtureSuite struct {
	APIVersion string        `yaml:"apiVersion" json:"apiVersion"`
	Kind       string        `yaml:"kind" json:"kind"`
	Cases      []FixtureCase `yaml:"cases" json:"cases"`
}

// FixtureCase declares a single normal, negative_rule, or overwrite_regression online test case.
type FixtureCase struct {
	ID                string         `yaml:"id" json:"id"`
	OpID              string         `yaml:"op_id" json:"op_id"`
	Kind              string         `yaml:"kind" json:"kind"`
	RuleID            string         `yaml:"rule_id,omitempty" json:"rule_id,omitempty"`
	Input             map[string]any `yaml:"input" json:"input"`
	AssertUnchanged   []string       `yaml:"assert_unchanged,omitempty" json:"assert_unchanged,omitempty"`
	BypassEngineRules bool           `yaml:"bypass_engine_rules,omitempty" json:"bypass_engine_rules,omitempty"`
}

// FixtureCaseResult captures the outcome of running one FixtureCase (or "_teardown").
type FixtureCaseResult struct {
	ID      string
	Status  string // passed | failed | legacy_validation_gap
	Message string
}

// RunFixtureSuite executes online fixture cases against cfg.BaseURL and guarantees teardown runs
// via defer even when cases fail or setup errors occur.
func RunFixtureSuite(ctx context.Context, p *bizpack.Pack, cfg RuntimeConfig, principal Principal, suite FixtureSuite, teardown func(ctx context.Context) error) (results []FixtureCaseResult) {
	if ctx == nil {
		ctx = context.Background()
	}
	defer func() {
		if teardown != nil {
			if err := teardown(context.WithoutCancel(ctx)); err != nil {
				results = append(results, FixtureCaseResult{
					ID:      "_teardown",
					Status:  FixtureStatusFailed,
					Message: err.Error(),
				})
			}
		}
	}()

	exec, err := newFixtureExecutor(p, cfg)
	if err != nil {
		return failAllFixtureCases(suite.Cases, err.Error())
	}
	permKeys := collectPackPermissionKeys(p)
	results = make([]FixtureCaseResult, 0, len(suite.Cases))
	for _, tc := range suite.Cases {
		results = append(results, runSingleFixtureCase(ctx, exec, principal, permKeys, tc))
	}
	return results
}

func newFixtureExecutor(p *bizpack.Pack, cfg RuntimeConfig) (*Executor, error) {
	if p == nil {
		return nil, errors.New("engine: pack must not be nil")
	}
	if len(cfg.ConfirmSecret) == 0 {
		secret := make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, fmt.Errorf("engine: generate fixture confirm secret: %w", err)
		}
		cfg.ConfirmSecret = secret
	}
	if cfg.Audit == nil {
		cfg.Audit = NewMemoryAuditSink()
	}
	return NewExecutor(p, cfg, NewMemoryConfirmStore())
}

func failAllFixtureCases(cases []FixtureCase, msg string) []FixtureCaseResult {
	if len(cases) == 0 {
		return []FixtureCaseResult{{ID: "_setup", Status: FixtureStatusFailed, Message: msg}}
	}
	out := make([]FixtureCaseResult, len(cases))
	for i, tc := range cases {
		out[i] = FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: msg}
	}
	return out
}

func runSingleFixtureCase(ctx context.Context, exec *Executor, principal Principal, permKeys []string, tc FixtureCase) FixtureCaseResult {
	if err := ctx.Err(); err != nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: err.Error()}
	}
	kind := strings.ToLower(strings.TrimSpace(tc.Kind))
	if kind == "" {
		kind = FixtureKindNormal
	}
	switch kind {
	case FixtureKindNormal:
		return runFixtureNormal(ctx, exec, principal, permKeys, tc)
	case FixtureKindOverwriteRegression:
		return runFixtureOverwriteRegression(ctx, exec, principal, permKeys, tc)
	case FixtureKindNegativeRule:
		return runFixtureNegativeRule(ctx, exec, principal, tc)
	default:
		return FixtureCaseResult{
			ID:      tc.ID,
			Status:  FixtureStatusFailed,
			Message: fmt.Sprintf("unsupported fixture case kind %q", tc.Kind),
		}
	}
}

func runFixtureNormal(ctx context.Context, exec *Executor, principal Principal, permKeys []string, tc FixtureCase) FixtureCaseResult {
	op, ok := exec.opsByID[tc.OpID]
	if !ok {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("unknown operation %q", tc.OpID)}
	}
	if op.Commit == nil {
		outcome, err := RunPrepare(ctx, exec.pack, exec.requests, exec.eval, principal, op, deepCloneMap(tc.Input), &SessionContext{})
		if err != nil {
			return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: err.Error()}
		}
		if outcome.Status != "ready" {
			return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("prepare status=%q ask=%q", outcome.Status, outcome.AskField)}
		}
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusPassed, Message: "read operation ready"}
	}
	if err := executeNormalWriteFixture(ctx, exec, principal, permKeys, op, tc.Input); err != nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: err.Error()}
	}
	return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusPassed, Message: "write and readback succeeded"}
}

func executeNormalWriteFixture(ctx context.Context, exec *Executor, principal Principal, permKeys []string, op *bizpack.Operation, input map[string]any) error {
	sess := &SessionContext{}
	draft, err := exec.Drafts().OpenDraft(ctx, principal, sess, []string{op.ID}, map[string]map[string]any{
		op.ID: nonNilMap(deepCloneMap(input)),
	})
	if err != nil {
		return fmt.Errorf("open draft: %w", err)
	}
	if !draft.Ready {
		return fmt.Errorf("draft not ready: %s", summarizeDraftBlockers(draft))
	}
	msg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
	if err != nil {
		return fmt.Errorf("build confirm message: %w", err)
	}
	rep, err := exec.ConfirmAndExecute(ctx, principal, sess, draft, msg.ConfirmToken, permKeys)
	if err != nil {
		return fmt.Errorf("confirm and execute: %w", err)
	}
	if rep.Status != DraftCompleted {
		return fmt.Errorf("execution status=%s: %s", rep.Status, summarizeStepErrors(rep.Steps))
	}
	for _, st := range rep.Steps {
		if st.Status != StepSucceeded {
			return fmt.Errorf("step %q status=%s: %s", st.OpID, st.Status, st.Error)
		}
		if op.Readback != nil && !st.ReadbackVerified {
			return fmt.Errorf("step %q readback not verified", st.OpID)
		}
	}
	return nil
}

func runFixtureOverwriteRegression(ctx context.Context, exec *Executor, principal Principal, permKeys []string, tc FixtureCase) FixtureCaseResult {
	op, ok := exec.opsByID[tc.OpID]
	if !ok {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("unknown operation %q", tc.OpID)}
	}
	if op.Commit == nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("operation %q has no commit spec", op.ID)}
	}
	beforeObj, err := loadFixtureTargetSnapshot(ctx, exec, principal, op, tc.Input)
	if err != nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("load before snapshot: %v", err)}
	}
	if err := executeNormalWriteFixture(ctx, exec, principal, permKeys, op, tc.Input); err != nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: err.Error()}
	}
	afterObj, err := loadFixtureTargetSnapshot(ctx, exec, principal, op, tc.Input)
	if err != nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("load after snapshot: %v", err)}
	}
	if err := EvaluatePreserveAssertions(ctx, exec.eval, tc.AssertUnchanged, beforeObj, afterObj); err != nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: err.Error()}
	}
	return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusPassed, Message: "unchanged fields preserved"}
}

func runFixtureNegativeRule(ctx context.Context, exec *Executor, principal Principal, tc FixtureCase) FixtureCaseResult {
	op, ok := exec.opsByID[tc.OpID]
	if !ok {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("unknown operation %q", tc.OpID)}
	}
	if !tc.BypassEngineRules {
		return verifyEngineRuleRejection(ctx, exec, principal, op, tc)
	}
	return probeLegacyRuleValidation(ctx, exec, principal, op, tc)
}

func verifyEngineRuleRejection(ctx context.Context, exec *Executor, principal Principal, op *bizpack.Operation, tc FixtureCase) FixtureCaseResult {
	draft, err := exec.Drafts().OpenDraft(ctx, principal, &SessionContext{}, []string{op.ID}, map[string]map[string]any{
		op.ID: nonNilMap(deepCloneMap(tc.Input)),
	})
	if err != nil {
		if tc.RuleID == "" || strings.Contains(err.Error(), tc.RuleID) {
			return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusPassed, Message: err.Error()}
		}
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("expected rule %q, got error: %v", tc.RuleID, err)}
	}
	if draft.Ready {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("engine failed to reject negative_rule %q", tc.RuleID)}
	}
	if tc.RuleID != "" {
		for _, sec := range draft.Sections {
			for _, re := range sec.RuleErrors {
				if re.RuleID == tc.RuleID {
					return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusPassed, Message: re.Message}
				}
			}
		}
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("expected rule %q, got %s", tc.RuleID, summarizeDraftBlockers(draft))}
	}
	return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusPassed, Message: summarizeDraftBlockers(draft)}
}

func probeLegacyRuleValidation(ctx context.Context, exec *Executor, principal Principal, op *bizpack.Operation, tc FixtureCase) FixtureCaseResult {
	if op.Commit == nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("operation %q has no commit spec", op.ID)}
	}
	commitParams, err := buildBypassCommitParams(ctx, exec, principal, op, tc.Input)
	if err != nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: err.Error()}
	}
	ev := AuditEvent{
		TenantID:       principal.TenantID,
		FDEUserID:      principal.FDEUserID,
		UpstreamUserID: principal.UpstreamUser,
		SessionID:      principal.SessionID,
		PackID:         exec.pack.Manifest.ID,
		PackVersion:    exec.pack.Manifest.Version,
		PackDigest:     exec.digests.BundleDigest,
		PolicyEpoch:    principal.PolicyEpoch,
		OpID:           op.ID,
		StepID:         "fixture:" + tc.ID,
		SanitizedInput: sanitizeAuditInput(exec.pack, commitParams),
	}
	if err := recordWriteIntent(ctx, exec.cfg.Audit, ev); err != nil {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: err.Error()}
	}
	_, execErr := exec.requests.Execute(ctx, principal, op.Commit.Call, commitParams, nil, "fixture:"+tc.ID)
	if execErr == nil {
		ev.Status = "succeeded"
		_ = recordWriteResult(ctx, exec.cfg.Audit, ev)
		return FixtureCaseResult{
			ID:      tc.ID,
			Status:  FixtureStatusLegacyValidationGap,
			Message: fmt.Sprintf("legacy backend accepted invalid input bypassing rule %q", tc.RuleID),
		}
	}
	ev.Status = "failed"
	ev.ErrorMessage = execErr.Error()
	_ = recordWriteResult(ctx, exec.cfg.Audit, ev)

	var upErr *UpstreamError
	if errors.As(execErr, &upErr) &&
		(upErr.Category == ErrValidationFailed || upErr.Category == ErrConflict || upErr.Category == ErrPermissionDenied) {
		return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusPassed, Message: fmt.Sprintf("legacy backend rejected input [%s]: %s", upErr.Category, upErr.Message)}
	}
	return FixtureCaseResult{ID: tc.ID, Status: FixtureStatusFailed, Message: fmt.Sprintf("probe failed with non-validation error: %v", execErr)}
}

func buildBypassCommitParams(ctx context.Context, exec *Executor, principal Principal, op *bizpack.Operation, input map[string]any) (map[string]any, error) {
	inCopy := nonNilMap(deepCloneMap(input))
	prepMap := map[string]any{}
	if op.Prepare != nil {
		if outcome, err := RunPrepare(ctx, exec.pack, exec.requests, exec.eval, principal, op, inCopy, &SessionContext{}); err == nil && outcome != nil {
			prepMap = nonNilMap(outcome.Steps)
		}
	}
	scope := map[string]any{
		"input":   inCopy,
		"prepare": prepMap,
		"draft":   map[string]any{op.Aspect: inCopy},
		"ctx":     map[string]any{},
	}
	if op.Commit.Mode == "read_modify_write" {
		loadReqID, loadWith, err := resolveRMWLoadSpec(op)
		if err != nil {
			return nil, err
		}
		loadReq, ok := exec.reqsByID[loadReqID]
		if !ok || loadReq.Effect != "read" {
			return nil, fmt.Errorf("invalid read_modify_write load request %q", loadReqID)
		}
		loadParams, err := exec.evalParamMap(ctx, loadWith, scope)
		if err != nil {
			return nil, err
		}
		freshRes, err := exec.requests.Execute(ctx, principal, loadReq.ID, loadParams, nil, "")
		if err != nil {
			return nil, err
		}
		if freshRes.Raw == nil {
			return nil, fmt.Errorf("load request %q did not return keep_raw DTO", loadReq.ID)
		}
		rawScope := shallowMergeScope(scope, "raw", freshRes.Raw)
		patched, err := ApplyReadModifyWritePatch(ctx, exec.eval, freshRes.Raw, op.Commit.Patch, rawScope)
		if err != nil {
			return nil, err
		}
		if len(op.Commit.With) > 0 {
			return exec.evalParamMap(ctx, op.Commit.With, shallowMergeScope(scope, "raw", patched))
		}
		return map[string]any{"payload": patched}, nil
	}
	return exec.evalParamMap(ctx, op.Commit.With, scope)
}

func loadFixtureTargetSnapshot(ctx context.Context, exec *Executor, principal Principal, op *bizpack.Operation, input map[string]any) (map[string]any, error) {
	inCopy := nonNilMap(deepCloneMap(input))
	scope := map[string]any{"input": inCopy, "prepare": map[string]any{}, "draft": map[string]any{op.Aspect: inCopy}, "ctx": map[string]any{}}
	if loadReqID, loadWith, err := resolveRMWLoadSpec(op); err == nil {
		req, ok := exec.reqsByID[loadReqID]
		if !ok || req.Effect != "read" {
			return nil, fmt.Errorf("snapshot load request %q must exist and have effect: read", loadReqID)
		}
		params, err := exec.evalParamMap(ctx, loadWith, scope)
		if err != nil {
			return nil, err
		}
		res, err := exec.requests.Execute(ctx, principal, req.ID, params, nil, "")
		if err != nil {
			return nil, err
		}
		if m, ok := res.Data.(map[string]any); ok {
			return deepCloneMap(m), nil
		}
		if res.Raw != nil {
			return deepCloneMap(res.Raw), nil
		}
		return nil, fmt.Errorf("snapshot load request %q returned non-object data %T", req.ID, res.Data)
	}
	if op.Prepare != nil {
		outcome, err := RunPrepare(ctx, exec.pack, exec.requests, exec.eval, principal, op, inCopy, &SessionContext{})
		if err != nil {
			return nil, err
		}
		for _, k := range sortedStringKeys(outcome.Steps) {
			if m, ok := outcome.Steps[k].(map[string]any); ok {
				return deepCloneMap(m), nil
			}
		}
	}
	return nil, fmt.Errorf("operation %q has no read snapshot loader for overwrite_regression", op.ID)
}

func collectPackPermissionKeys(p *bizpack.Pack) []string {
	seen := make(map[string]bool)
	for _, op := range p.Operations {
		for _, k := range op.PermissionKeys.AllOf {
			seen[k] = true
		}
		for _, k := range op.PermissionKeys.AnyOf {
			seen[k] = true
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func summarizeDraftBlockers(draft *SessionPlanDraft) string {
	var parts []string
	for _, sec := range draft.Sections {
		if len(sec.Missing) > 0 {
			parts = append(parts, fmt.Sprintf("%s missing=%v", sec.Aspect, sec.Missing))
		}
		for _, re := range sec.RuleErrors {
			parts = append(parts, fmt.Sprintf("%s rule[%s]=%s", sec.Aspect, re.RuleID, re.Message))
		}
	}
	if len(parts) == 0 {
		return "unknown blocker"
	}
	return strings.Join(parts, "; ")
}

func summarizeStepErrors(steps []StepOutcome) string {
	var parts []string
	for _, st := range steps {
		if st.Error != "" {
			parts = append(parts, fmt.Sprintf("%s(%s): %s", st.OpID, st.Status, st.Error))
		}
	}
	return strings.Join(parts, "; ")
}

func shallowMergeScope(base map[string]any, key string, val any) map[string]any {
	out := make(map[string]any, len(base)+1)
	for k, v := range base {
		out[k] = v
	}
	out[key] = val
	return out
}
