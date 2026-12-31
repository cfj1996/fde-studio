package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// PendingUpstreamSentinel marks a draft field whose concrete value will be supplied
// by an upstream section's commit output within the same multi-section draft.
const PendingUpstreamSentinel = "$pending"

// ErrDraftRevisionConflict indicates a PatchDraft call targeted a stale draft revision.
var ErrDraftRevisionConflict = errors.New("engine: draft revision conflict")

// DraftStatus tracks the lifecycle state of a versioned SessionPlanDraft.
type DraftStatus string

const (
	DraftEditing         DraftStatus = "editing"
	DraftAwaitingConfirm DraftStatus = "awaiting_confirm"
	DraftExecuting       DraftStatus = "executing"
	DraftCompleted       DraftStatus = "completed"
	DraftPartialFailed   DraftStatus = "partial_failed"
	DraftUnknown         DraftStatus = "unknown"
	DraftCancelled       DraftStatus = "cancelled"
)

// UpstreamRef binds a section field to an earlier section's output within the same draft.
type UpstreamRef struct {
	FromAspect  string `json:"from_aspect"`
	FromOpID    string `json:"from_op_id"`
	OutputField string `json:"output_field"`
}

// RuleError represents a violated business rule or schema constraint on a draft section.
type RuleError struct {
	RuleID   string `json:"rule_id"`
	Message  string `json:"message"`
	Severity string `json:"severity,omitempty"`
}

// DraftSection holds the state of one operation aspect inside a SessionPlanDraft.
type DraftSection struct {
	OpID         string                 `json:"op_id"`
	Aspect       string                 `json:"aspect"`
	Title        string                 `json:"title"`
	Values       map[string]any         `json:"values"`
	UpstreamBind map[string]UpstreamRef `json:"upstream_bind,omitempty"`
	Missing      []string               `json:"missing"`
	RuleErrors   []RuleError            `json:"rule_errors"`
	Prepare      *PrepareOutcome        `json:"-"`
}

// SessionPlanDraft is the single versioned source of truth shared between conversation turns
// and A2UI forms. Forms only mutate drafts via PatchDraft and never invoke write APIs directly.
type SessionPlanDraft struct {
	ID         string         `json:"id"`
	TenantID   string         `json:"tenant_id"`
	UserID     string         `json:"user_id"`
	SessionID  string         `json:"session_id"`
	PackID     string         `json:"pack_id"`
	PackDigest string         `json:"pack_digest"`
	Revision   int64          `json:"revision"`
	Status     DraftStatus    `json:"status"`
	Sections   []DraftSection `json:"sections"`
	Ready      bool           `json:"ready"`

	principal Principal
	envParams map[string]any
}

// DraftPatch updates one field, one 2D-table cell (via CellKey), or one record_list row (via RowOp + RowID).
type DraftPatch struct {
	SectionAspect string `json:"section_aspect"`
	Field         string `json:"field"`
	CellKey       string `json:"cell_key,omitempty"`
	RowOp         string `json:"row_op,omitempty"`
	RowID         string `json:"row_id,omitempty"`
	Value         any    `json:"value"`
}

// DraftManager orchestrates versioned SessionPlanDraft lifecycles, dual-source rule
// evaluation, A2UI multi-section form projection, and UI-fallback sequential Q&A.
type DraftManager struct {
	pack        *bizpack.Pack
	digests     bizpack.Digests
	exec        *RequestExecutor
	eval        *CELEvaluator
	catalog     *Catalog
	opsByID     map[string]*bizpack.Operation
	uiByOpID    map[string]*bizpack.UISection
	viewByOpID  map[string]*bizpack.UIView
	sharedTypes map[string]bizpack.SchemaDef
}

// NewDraftManager builds a DraftManager bound to pack p, its computed digests,
// an optional RequestExecutor (for prepare), and an optional CELEvaluator.
func NewDraftManager(p *bizpack.Pack, digests bizpack.Digests, exec *RequestExecutor, eval *CELEvaluator) *DraftManager {
	m := &DraftManager{
		pack:        p,
		digests:     digests,
		exec:        exec,
		eval:        eval,
		opsByID:     make(map[string]*bizpack.Operation),
		uiByOpID:    make(map[string]*bizpack.UISection),
		viewByOpID:  make(map[string]*bizpack.UIView),
		sharedTypes: make(map[string]bizpack.SchemaDef),
	}
	if p == nil {
		return m
	}
	var ks KillSwitch
	if exec != nil {
		ks = exec.cfg.KillSwitch
	}
	m.catalog = NewCatalog(p, digests, ks)
	for i := range p.Operations {
		op := p.Operations[i]
		m.opsByID[op.ID] = &op
	}
	for i := range p.UISections {
		ui := p.UISections[i]
		m.uiByOpID[ui.ForOperation] = &ui
	}
	for i := range p.UIViews {
		v := p.UIViews[i]
		m.viewByOpID[v.ForOperation] = &v
	}
	for _, s := range p.Shared {
		for name, def := range s.Types {
			m.sharedTypes[bizpack.SharedCanonicalID(s.ID, name)] = def
		}
	}
	return m
}

// OpenDraft creates a versioned SessionPlanDraft for opIDs, topologically ordered by
// upstream dependencies, populated from initial values, upstream bindings, and SessionContext.
func (m *DraftManager) OpenDraft(ctx context.Context, principal Principal, sess *SessionContext, opIDs []string, initial map[string]map[string]any) (*SessionPlanDraft, error) {
	return m.openDraftCore(ctx, principal, nil, false, sess, opIDs, initial)
}

// OpenDraftWithPermissions enforces Catalog.CanExecute against permKeys for every requested
// operation before opening the SessionPlanDraft.
func (m *DraftManager) OpenDraftWithPermissions(ctx context.Context, principal Principal, permKeys []string, sess *SessionContext, opIDs []string, initial map[string]map[string]any) (*SessionPlanDraft, error) {
	return m.openDraftCore(ctx, principal, permKeys, true, sess, opIDs, initial)
}

func (m *DraftManager) openDraftCore(ctx context.Context, principal Principal, permKeys []string, enforcePerms bool, sess *SessionContext, opIDs []string, initial map[string]map[string]any) (*SessionPlanDraft, error) {
	if m == nil || m.pack == nil {
		return nil, errors.New("engine: draft manager pack must not be nil")
	}
	if len(opIDs) == 0 {
		return nil, errors.New("engine: at least one operation id is required to open draft")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	eval, err := m.ensureEvaluator()
	if err != nil {
		return nil, err
	}
	ops, err := m.resolveAndAuthorizeOps(ctx, principal, permKeys, enforcePerms, opIDs)
	if err != nil {
		return nil, err
	}
	orderedOps, bindsByOp, err := orderDraftOperations(ops)
	if err != nil {
		return nil, err
	}

	now := m.now()
	sections := make([]DraftSection, 0, len(orderedOps))
	for _, op := range orderedOps {
		sec, err := m.initDraftSection(ctx, principal, sess, now, eval, op, bindsByOp[op.ID], initial)
		if err != nil {
			return nil, err
		}
		sections = append(sections, sec)
	}

	draft := &SessionPlanDraft{
		ID:         newDraftID(),
		TenantID:   principal.TenantID,
		UserID:     principal.FDEUserID,
		SessionID:  principal.SessionID,
		PackID:     m.pack.Manifest.ID,
		PackDigest: m.digests.SemanticDigest,
		Revision:   1,
		Status:     DraftEditing,
		Sections:   sections,
		principal:  principal,
		envParams:  sess.envParamsClone(),
	}
	if err := m.evaluateDraft(ctx, eval, draft); err != nil {
		return nil, err
	}
	return draft, nil
}

func (m *DraftManager) resolveAndAuthorizeOps(ctx context.Context, principal Principal, permKeys []string, enforcePerms bool, opIDs []string) ([]*bizpack.Operation, error) {
	seenOp := make(map[string]bool, len(opIDs))
	seenAspect := make(map[string]bool, len(opIDs))
	ops := make([]*bizpack.Operation, 0, len(opIDs))
	for _, opID := range opIDs {
		if seenOp[opID] {
			return nil, fmt.Errorf("engine: duplicate operation %q in draft", opID)
		}
		op, ok := m.opsByID[opID]
		if !ok {
			return nil, fmt.Errorf("engine: unknown operation %q", opID)
		}
		if strings.EqualFold(strings.TrimSpace(op.Exposure), "internal_only") {
			return nil, fmt.Errorf("engine: operation %q has exposure internal_only and cannot be opened in draft", opID)
		}
		if len(op.PermissionKeys.AllOf) == 0 {
			return nil, fmt.Errorf("engine: operation %q missing permission_keys", opID)
		}
		if enforcePerms {
			if !m.catalog.CanExecute(ctx, principal, permKeys, opID) {
				return nil, fmt.Errorf("engine: caller lacks permission or operation %q is disabled", opID)
			}
		} else if err := m.checkOpKillSwitch(ctx, principal, opID); err != nil {
			return nil, err
		}
		aspectKey := op.Object + ":" + sectionAspect(op)
		if seenAspect[aspectKey] {
			return nil, fmt.Errorf("engine: duplicate draft aspect %q for object %q", sectionAspect(op), op.Object)
		}
		seenOp[opID] = true
		seenAspect[aspectKey] = true
		ops = append(ops, op)
	}
	return ops, nil
}

func (m *DraftManager) checkOpKillSwitch(ctx context.Context, principal Principal, opID string) error {
	if m.exec == nil || m.exec.cfg.KillSwitch == nil {
		return nil
	}
	mode := m.exec.cfg.KillSwitch.Check(ctx, principal.TenantID, m.pack.Manifest.ID, opID)
	switch mode {
	case KillSwitchNone:
		return nil
	case KillSwitchReadOnly:
		if m.catalog != nil && m.catalog.IsWrite(opID) {
			return fmt.Errorf("engine: operation %q blocked by readonly kill-switch", opID)
		}
		return nil
	default:
		return fmt.Errorf("engine: operation %q blocked by kill-switch mode %q", opID, mode)
	}
}

func (m *DraftManager) initDraftSection(ctx context.Context, principal Principal, sess *SessionContext, now time.Time, eval *CELEvaluator, op *bizpack.Operation, binds map[string]UpstreamRef, initial map[string]map[string]any) (DraftSection, error) {
	aspect := sectionAspect(op)
	values := make(map[string]any)
	if op.Input != nil {
		for _, k := range sortedStringKeys(op.Input.Properties) {
			if def := op.Input.Properties[k].Default; def != nil {
				values[k] = deepCloneValue(def)
			}
		}
	}
	for _, initKey := range []string{op.ID, aspect} {
		if vals, ok := initial[initKey]; ok {
			for k, v := range vals {
				if err := validateAllowedInputField(op, k); err != nil {
					return DraftSection{}, err
				}
				values[k] = deepCloneValue(v)
			}
		}
	}
	if op.Input != nil {
		for _, k := range sortedStringKeys(op.Input.Properties) {
			prop := op.Input.Properties[k]
			if _, isBound := binds[k]; isBound {
				if isEmptyValue(values[k]) {
					values[k] = PendingUpstreamSentinel
				}
				continue
			}
			if prop.XFromContext != "" && isEmptyValue(values[k]) && sess != nil {
				if val, ok := sess.ResolveFromContextAt(m.pack.Manifest.ID, prop.XFromContext, now); ok {
					values[k] = val
				}
			}
		}
	}

	sec := DraftSection{
		OpID:         op.ID,
		Aspect:       aspect,
		Title:        op.Title,
		Values:       values,
		UpstreamBind: cloneUpstreamBinds(binds),
		Missing:      []string{},
		RuleErrors:   []RuleError{},
	}
	if op.Prepare != nil && canRunSectionPrepare(op, sec.Values) {
		prepOut, err := RunPrepare(ctx, m.pack, m.exec, eval, principal, op, sec.Values, sess)
		if err != nil {
			return DraftSection{}, err
		}
		sec.Prepare = prepOut
	}
	return sec, nil
}

func sectionAspect(op *bizpack.Operation) string {
	if op == nil {
		return ""
	}
	if strings.TrimSpace(op.Aspect) != "" {
		return op.Aspect
	}
	return op.ID
}

func (m *DraftManager) ensureEvaluator() (*CELEvaluator, error) {
	if m.eval != nil {
		return m.eval, nil
	}
	if m.exec != nil && m.exec.eval != nil {
		m.eval = m.exec.eval
		return m.eval, nil
	}
	ev, err := NewCELEvaluator(m.pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		return nil, err
	}
	m.eval = ev
	return ev, nil
}

func (m *DraftManager) now() time.Time {
	if m.exec != nil && m.exec.cfg.Now != nil {
		return m.exec.cfg.Now()
	}
	return time.Now()
}

func newDraftID() string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("draft_%d", time.Now().UnixNano())
	}
	return "draft_" + hex.EncodeToString(buf[:])
}
