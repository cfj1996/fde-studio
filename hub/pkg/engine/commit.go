package engine

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// DefaultConfirmTTL is the default lifetime for server-issued confirm_tokens on Executor.
const DefaultConfirmTTL = 5 * time.Minute

// StepOutcomeStatus records the deterministic execution outcome of one draft section.
type StepOutcomeStatus string

const (
	StepSucceeded      StepOutcomeStatus = "succeeded"
	StepFailedDefinite StepOutcomeStatus = "failed_definite"
	StepUnknownOutcome StepOutcomeStatus = "unknown_outcome"
	StepSkipped        StepOutcomeStatus = "skipped"
)

// StepOutcome captures the result, output map, and readback verification status of one section.
type StepOutcome struct {
	Aspect           string            `json:"aspect"`
	OpID             string            `json:"op_id"`
	Status           StepOutcomeStatus `json:"status"`
	Output           map[string]any    `json:"output,omitempty"`
	ReadbackVerified bool              `json:"readback_verified"`
	Error            string            `json:"error,omitempty"`
}

// ExecutionReport summarizes a ConfirmAndExecute run across all draft sections.
type ExecutionReport struct {
	DraftID         string           `json:"draft_id"`
	Status          DraftStatus      `json:"status"`
	Steps           []StepOutcome    `json:"steps"`
	Recommendations []Recommendation `json:"recommendations,omitempty"`
}

// Executor is the unified BizPack v0.2 runtime orchestrator combining Catalog, RequestExecutor,
// DraftManager, ConfirmManager, two-phase auditing, read_modify_write, readback retry, and drift tracking.
type Executor struct {
	pack         *bizpack.Pack
	digests      bizpack.Digests
	cfg          RuntimeConfig
	eval         *CELEvaluator
	requests     *RequestExecutor
	catalog      *Catalog
	drafts       *DraftManager
	confirm      *ConfirmManager
	valueSets    *ValueSetCache
	confirmStore ConfirmStore
	opsByID      map[string]*bizpack.Operation
	reqsByID     map[string]*bizpack.Request
	objectsByID  map[string]*bizpack.Object

	driftMu       sync.Mutex
	driftCounts   map[string]int
	driftDisabled map[string]bool
}

// NewExecutor constructs an Executor bound to pack p, RuntimeConfig cfg, and confirmStore.
func NewExecutor(p *bizpack.Pack, cfg RuntimeConfig, confirmStore ConfirmStore) (*Executor, error) {
	if p == nil {
		return nil, errors.New("engine: pack must not be nil")
	}
	if confirmStore == nil {
		return nil, errors.New("engine: confirm store must not be nil")
	}
	cfg = cfg.withDefaults()
	digests, err := bizpack.ComputeDigests(p)
	if err != nil {
		return nil, fmt.Errorf("engine: compute pack digests: %w", err)
	}
	eval, err := NewCELEvaluator(p, cfg.CELTimeout, cfg.CELCostLimit)
	if err != nil {
		return nil, err
	}
	reqExec, err := NewRequestExecutor(p, cfg, eval)
	if err != nil {
		return nil, err
	}
	confirmMgr, err := NewConfirmManager(p, digests, cfg.ConfirmSecret, DefaultConfirmTTL, confirmStore, cfg.Now)
	if err != nil {
		return nil, err
	}
	e := &Executor{
		pack:          p,
		digests:       digests,
		cfg:           cfg,
		eval:          eval,
		requests:      reqExec,
		catalog:       NewCatalog(p, digests, cfg.KillSwitch),
		drafts:        NewDraftManager(p, digests, reqExec, eval),
		confirm:       confirmMgr,
		valueSets:     NewValueSetCache(p, reqExec, cfg.Now),
		confirmStore:  confirmStore,
		opsByID:       make(map[string]*bizpack.Operation, len(p.Operations)),
		reqsByID:      make(map[string]*bizpack.Request, len(p.Requests)),
		objectsByID:   make(map[string]*bizpack.Object, len(p.Objects)),
		driftCounts:   make(map[string]int),
		driftDisabled: make(map[string]bool),
	}
	for i := range p.Operations {
		op := p.Operations[i]
		e.opsByID[op.ID] = &op
	}
	for i := range p.Requests {
		req := p.Requests[i]
		e.reqsByID[req.ID] = &req
	}
	for i := range p.Objects {
		obj := p.Objects[i]
		e.objectsByID[obj.ID] = &obj
	}
	return e, nil
}

// Pack returns the loaded BizPack.
func (e *Executor) Pack() *bizpack.Pack { return e.pack }

// Digests returns the computed pack digests.
func (e *Executor) Digests() bizpack.Digests { return e.digests }

// Catalog returns the permission-pruned operation catalog.
func (e *Executor) Catalog() *Catalog { return e.catalog }

// Drafts returns the session draft manager.
func (e *Executor) Drafts() *DraftManager { return e.drafts }

// Confirm returns the confirmation diff and token manager.
func (e *Executor) Confirm() *ConfirmManager { return e.confirm }

// Requests returns the sandboxed HTTP request executor.
func (e *Executor) Requests() *RequestExecutor { return e.requests }

// ValueSets returns the tenant/user-isolated remote ValueSet cache.
func (e *Executor) ValueSets() *ValueSetCache { return e.valueSets }

// IsDriftDisabled reports whether opID was auto-disabled due to consecutive schema drift errors.
func (e *Executor) IsDriftDisabled(opID string) bool {
	if e == nil {
		return false
	}
	e.driftMu.Lock()
	defer e.driftMu.Unlock()
	return e.driftDisabled[opID]
}

// ConfirmAndExecute atomically claims confirmToken, re-checks permissions/kill-switch/drift,
// executes each draft section in topological order with fail-closed WRITE_INTENT auditing,
// read_modify_write precheck & patch, and readback verification, then evaluates recommendations.
func (e *Executor) ConfirmAndExecute(ctx context.Context, principal Principal, sess *SessionContext, draft *SessionPlanDraft, confirmToken string, currentPermKeys []string) (*ExecutionReport, error) {
	if e == nil {
		return nil, errors.New("engine: executor is nil")
	}
	if draft == nil {
		return nil, errors.New("engine: draft must not be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	confirmRec, err := e.confirm.VerifyAndClaim(ctx, principal, draft, confirmToken, e.digests)
	if err != nil {
		return nil, err
	}
	finalStatus := DraftCancelled
	defer func() {
		finishCtx := context.WithoutCancel(ctx)
		_ = e.confirmStore.MarkFinished(finishCtx, confirmRec.TokenID, finalStatus)
	}()

	if err := e.authorizeDraftForCommit(ctx, principal, draft, currentPermKeys); err != nil {
		return nil, err
	}
	draft.Status = DraftExecuting
	report := &ExecutionReport{
		DraftID: draft.ID,
		Status:  DraftCompleted,
		Steps:   make([]StepOutcome, 0, len(draft.Sections)),
	}
	outputsByAspect := make(map[string]map[string]any, len(draft.Sections))
	resolvedByAspect := make(map[string]map[string]any, len(draft.Sections))

	var lastOp *bizpack.Operation
	var lastVars map[string]any
	for i, sec := range draft.Sections {
		outcome, recVars := e.executeSection(ctx, principal, sess, draft, confirmRec, i, sec, outputsByAspect, resolvedByAspect)
		report.Steps = append(report.Steps, outcome)
		if outcome.Status == StepSucceeded {
			outputsByAspect[sec.Aspect] = outcome.Output
			lastOp = e.opsByID[sec.OpID]
			lastVars = recVars
			continue
		}
		for j := i + 1; j < len(draft.Sections); j++ {
			report.Steps = append(report.Steps, StepOutcome{
				Aspect: draft.Sections[j].Aspect,
				OpID:   draft.Sections[j].OpID,
				Status: StepSkipped,
			})
		}
		if outcome.Status == StepUnknownOutcome {
			report.Status = DraftUnknown
		} else {
			report.Status = DraftPartialFailed
		}
		draft.Status = report.Status
		finalStatus = report.Status
		return report, nil
	}

	draft.Status = DraftCompleted
	finalStatus = DraftCompleted
	if lastOp != nil {
		report.Recommendations = e.computeRecommendations(ctx, principal, currentPermKeys, lastOp, lastVars)
	}
	return report, nil
}

func (e *Executor) authorizeDraftForCommit(ctx context.Context, principal Principal, draft *SessionPlanDraft, permKeys []string) error {
	if maxW := e.pack.Manifest.Limits.MaxWritesPerConfirm; maxW > 0 && len(draft.Sections) > maxW {
		return fmt.Errorf("engine: draft section count %d exceeds max_writes_per_confirm %d", len(draft.Sections), maxW)
	}
	for _, sec := range draft.Sections {
		op, ok := e.opsByID[sec.OpID]
		if !ok {
			return fmt.Errorf("engine: unknown operation %q", sec.OpID)
		}
		if op.Commit == nil {
			return fmt.Errorf("engine: operation %q has no commit specification", sec.OpID)
		}
		if e.IsDriftDisabled(sec.OpID) {
			return fmt.Errorf("engine: operation %q is auto-disabled due to schema drift", sec.OpID)
		}
		if !e.catalog.CanExecute(ctx, principal, permKeys, sec.OpID) {
			return fmt.Errorf("engine: caller lacks permission or operation %q is kill-switched", sec.OpID)
		}
	}
	return nil
}

func (e *Executor) computeRecommendations(ctx context.Context, principal Principal, permKeys []string, op *bizpack.Operation, vars map[string]any) []Recommendation {
	visible := e.catalog.VisibleOperations(ctx, principal, permKeys)
	visMap := make(map[string]bool, len(visible))
	for _, s := range visible {
		if !e.IsDriftDisabled(s.ID) {
			visMap[s.ID] = true
		}
	}
	return EvaluateRecommendations(ctx, e.pack, e.eval, op, visMap, vars)
}

func (e *Executor) recordDrift(ctx context.Context, tenantID, opID, reason string) {
	if e == nil || opID == "" {
		return
	}
	var shouldReport bool
	e.driftMu.Lock()
	e.driftCounts[opID]++
	if e.driftCounts[opID] >= e.cfg.DriftTripThreshold && !e.driftDisabled[opID] {
		e.driftDisabled[opID] = true
		shouldReport = true
	}
	e.driftMu.Unlock()
	if shouldReport && e.cfg.Drift != nil {
		e.cfg.Drift.ReportDrift(ctx, tenantID, e.pack.Manifest.ID, opID, reason)
	}
}

func (e *Executor) resetDrift(opID string) {
	if e == nil || opID == "" {
		return
	}
	e.driftMu.Lock()
	e.driftCounts[opID] = 0
	e.driftMu.Unlock()
}

func deriveStepIdempotencyKey(secret []byte, tokenID, opID string, stepIdx int) string {
	h := hmac.New(sha256.New, secret)
	_, _ = h.Write([]byte(tokenID + ":" + opID + ":" + strconv.Itoa(stepIdx)))
	return hex.EncodeToString(h.Sum(nil))
}
