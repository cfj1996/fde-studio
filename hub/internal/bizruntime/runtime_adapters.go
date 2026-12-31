package bizruntime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

// Runtime-specific sentinel errors.
var (
	ErrForbidden        = errors.New("bizruntime: forbidden")
	ErrOperationBlocked = errors.New("bizruntime: operation blocked by permissions or kill-switch")
)

// CapabilitiesView describes the operations visible to an employee for one routed pack.
type CapabilitiesView struct {
	PackID         string                    `json:"pack_id"`
	Version        string                    `json:"version"`
	Slot           string                    `json:"slot"`
	UpstreamUserID string                    `json:"upstream_user_id"`
	PermissionKeys []string                  `json:"permission_keys"`
	Operations     []engine.OperationSummary `json:"operations"`
}

// ReadResultView holds the outcome of executing a read-only BizPack operation.
type ReadResultView struct {
	PackID     string                         `json:"pack_id"`
	Version    string                         `json:"version"`
	OpID       string                         `json:"op_id"`
	Status     string                         `json:"status"`
	Data       any                            `json:"data,omitempty"`
	Steps      map[string]any                 `json:"steps,omitempty"`
	Vars       map[string]any                 `json:"vars,omitempty"`
	AskField   string                         `json:"ask_field,omitempty"`
	AskHint    string                         `json:"ask_hint,omitempty"`
	Candidates []engine.DisambiguateCandidate `json:"candidates,omitempty"`
	A2UIView   *engine.A2UIView               `json:"a2ui_view,omitempty"`
}

// OpenDraftRequest opens a versioned SessionPlanDraft for one or more write operations.
type OpenDraftRequest struct {
	OpIDs       []string                  `json:"op_ids"`
	Initial     map[string]map[string]any `json:"initial,omitempty"`
	EnvParams   map[string]string         `json:"env_params,omitempty"`
	SessionID   string                    `json:"session_id,omitempty"`
	PolicyEpoch int64                     `json:"policy_epoch,omitempty"`
	ActiveFocus *engine.FocusItem         `json:"active_focus,omitempty"`
}

// PatchDraftRequest applies field or 2D-table cell patches using optimistic revision CAS.
type PatchDraftRequest struct {
	ExpectedRevision int64               `json:"expected_revision"`
	Patches          []engine.DraftPatch `json:"patches"`
	EnvParams        map[string]string   `json:"env_params,omitempty"`
}

// DraftView returns the persisted draft state and its optional A2UI form projection.
type DraftView struct {
	DraftID     string                  `json:"draft_id"`
	PackID      string                  `json:"pack_id"`
	PackVersion string                  `json:"pack_version"`
	Revision    int64                   `json:"revision"`
	Draft       engine.SessionPlanDraft `json:"draft"`
	A2UIForm    *engine.A2UIForm        `json:"a2ui_form,omitempty"`
}

// ConfirmView returns the server-issued confirmation diff card and single-use confirm_token.
type ConfirmView struct {
	DraftID     string                 `json:"draft_id"`
	PackID      string                 `json:"pack_id"`
	PackVersion string                 `json:"pack_version"`
	Confirm     *engine.ConfirmMessage `json:"confirm"`
}

// ExecuteView returns the two-phase execution and readback report for a confirmed draft.
type ExecuteView struct {
	DraftID     string                  `json:"draft_id"`
	PackID      string                  `json:"pack_id"`
	PackVersion string                  `json:"pack_version"`
	Report      *engine.ExecutionReport `json:"report"`
}

// KillSwitchAdapter bridges KillSwitchStore into engine.KillSwitch with fail-closed semantics.
type KillSwitchAdapter struct {
	store KillSwitchStore
}

var _ engine.KillSwitch = (*KillSwitchAdapter)(nil)

// Check evaluates pack-wide and op-level kill-switch precedence (disabled > readonly > none).
func (a *KillSwitchAdapter) Check(ctx context.Context, tenantID, packID, opID string) engine.KillSwitchMode {
	if a == nil || a.store == nil {
		return engine.KillSwitchNone
	}
	rules, err := a.store.ListRules(ctx, tenantID, packID)
	if err != nil {
		return engine.KillSwitchDisabled
	}
	return ResolveKillSwitchMode(rules, opID)
}

// DriftReporterAdapter bridges engine.DriftReporter to automatically persist drift_auto disabled rules.
type DriftReporterAdapter struct {
	store KillSwitchStore
	now   func() time.Time
}

var _ engine.DriftReporter = (*DriftReporterAdapter)(nil)

// ReportDrift immediately persists an operation-level drift_auto disabled kill-switch rule.
func (a *DriftReporterAdapter) ReportDrift(ctx context.Context, tenantID, packID, opID, reason string) {
	if a == nil || a.store == nil || anyBlank(tenantID, packID, opID) {
		return
	}
	nowFn := a.now
	if nowFn == nil {
		nowFn = time.Now
	}
	_ = a.store.UpsertRule(ctx, KillSwitchRule{
		TenantID:  tenantID,
		PackID:    packID,
		OpID:      opID,
		Mode:      engine.KillSwitchDisabled,
		Source:    KillSwitchSourceDriftAuto,
		Reason:    strings.TrimSpace(reason),
		UpdatedBy: "system",
		UpdatedAt: nowFn().UTC(),
	})
}

// AuditSinkAdapter bridges AuditStore into engine.AuditSink, propagating errors so WRITE_INTENT fails closed.
type AuditSinkAdapter struct {
	store AuditStore
}

var _ engine.AuditSink = (*AuditSinkAdapter)(nil)

// Record converts ev to a BizAuditRecord and appends it to the immutable audit store.
func (a *AuditSinkAdapter) Record(ctx context.Context, ev engine.AuditEvent) error {
	if a == nil || a.store == nil {
		return errors.New("bizruntime: audit store is nil")
	}
	return a.store.AppendAudit(ctx, AuditRecordFromEngine("", ev))
}

func isUpstreamAuthExpired(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrOAuthReconnectRequired) {
		return true
	}
	var ue *engine.UpstreamError
	if errors.As(err, &ue) && (ue.Category == engine.ErrAuthExpired || ue.Status == http.StatusUnauthorized) {
		return true
	}
	return false
}

func stepsContainAuthExpired(steps []engine.StepOutcome) bool {
	for _, st := range steps {
		if st.Error == "" {
			continue
		}
		if strings.Contains(st.Error, string(engine.ErrAuthExpired)) ||
			strings.Contains(st.Error, "status=401") ||
			strings.Contains(st.Error, ErrOAuthReconnectRequired.Error()) {
			return true
		}
	}
	return false
}

func mergeEnvParams(defaults, overrides map[string]string) map[string]any {
	out := make(map[string]any, len(defaults)+len(overrides))
	for k, v := range defaults {
		out[k] = v
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

func newRuntimeSessionID() string {
	var buf [12]byte
	_, _ = rand.Read(buf[:])
	return "sess_" + hex.EncodeToString(buf[:])
}

func buildDraftView(ctx context.Context, exec *engine.Executor, rec SessionDraftRecord) *DraftView {
	draft := rec.Draft
	form, _ := exec.Drafts().ProjectA2UI(ctx, &draft)
	return &DraftView{
		DraftID:     rec.DraftID,
		PackID:      rec.PackID,
		PackVersion: rec.PackVersion,
		Revision:    rec.Revision,
		Draft:       draft,
		A2UIForm:    form,
	}
}

func evalReadOutputForOp(ctx context.Context, res *ResolvedPack, op *bizpack.Operation, input map[string]any, prepOut *engine.PrepareOutcome) (any, error) {
	if prepOut == nil || prepOut.Status != engine.PrepareStatusReady {
		return nil, nil
	}
	expr := strings.TrimSpace(op.OutputExpr)
	if expr == "" {
		return prepOut.Steps, nil
	}
	eval, err := engine.NewCELEvaluator(res.Pack, engine.DefaultCELTimeout, engine.DefaultCELCostLimit)
	if err != nil {
		return nil, err
	}
	if input == nil {
		input = map[string]any{}
	}
	vars := map[string]any{
		"input":   input,
		"prepare": prepOut.Steps,
		"vars":    prepOut.Vars,
	}
	return eval.Eval(ctx, expr, vars)
}

type policyEpochContextKey struct{}

// WithPolicyEpoch attaches an authenticated employee's policy_epoch (pe) to ctx for confirm_token binding.
func WithPolicyEpoch(ctx context.Context, policyEpoch int64) context.Context {
	return context.WithValue(ctx, policyEpochContextKey{}, policyEpoch)
}

func policyEpochFromContext(ctx context.Context, fallback int64) int64 {
	if fallback != 0 {
		return fallback
	}
	if ctx != nil {
		if pe, ok := ctx.Value(policyEpochContextKey{}).(int64); ok {
			return pe
		}
	}
	return 0
}
