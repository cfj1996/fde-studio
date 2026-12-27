package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
)

const (
	// DefaultMaxPayloadBytes enforces the spec §6.1 hard JSON size budget (16KB) sent to an LLM.
	DefaultMaxPayloadBytes = 16 * 1024
	// DefaultMaxListRows enforces the spec §6.1 hard row budget (<= 50 rows) sent to an LLM.
	DefaultMaxListRows = 50
	// DefaultPreviewRows is the number of sample rows returned to the LLM when a list is truncated.
	DefaultPreviewRows = 5
	// DefaultLoopMaxRepeats blocks >= N identical (session, tool, args_hash) calls within DefaultLoopWindow.
	DefaultLoopMaxRepeats = 3
	// DefaultLoopWindow is the sliding window duration (60s) for Session Loop Guard.
	DefaultLoopWindow = 60 * time.Second

	// Agent-readable semantic error codes (spec §6.1).
	SemanticCodeRetryable            = pipeline.SemanticCodeRetryable
	SemanticCodeNonRetryableBusiness = pipeline.SemanticCodeNonRetryableBusiness
	SemanticCodeUserActionRequired   = pipeline.SemanticCodeUserActionRequired
	SemanticCodeUpstreamDown         = pipeline.SemanticCodeUpstreamDown

	// Well-known semantic failure reasons for deterministic agent handling.
	ReasonLoopDetected                = "LOOP_DETECTED"
	ReasonPermissionDenied            = "PERMISSION_DENIED"
	ReasonPermissionProviderFailed    = "PERMISSION_PROVIDER_UNAVAILABLE"
	ReasonKillSwitchBlocked           = "KILL_SWITCH_BLOCKED"
	ReasonGuardrailBlocked            = "GUARDRAIL_BLOCKED"
	ReasonBusinessObjectLocked        = "BUSINESS_OBJECT_LOCKED"
	ReasonVersionConflict             = "VERSION_CONFLICT"
	ReasonUpstreamUnavailable         = "UPSTREAM_UNAVAILABLE"
	ReasonRateLimited                 = "RATE_LIMITED"
	ReasonAuthRequired                = "AUTH_REQUIRED"
	ReasonUnknownTool                 = "UNKNOWN_TOOL"
	ReasonInvalidArguments            = "INVALID_ARGUMENTS"
	ReasonWorkspaceViolation          = "WORKSPACE_VIOLATION"
	ReasonNonRetryableUpstreamFailure = "UPSTREAM_BUSINESS_ERROR"
)

// ErrLoopDetected is returned when the Session Loop Guard detects repeated identical tool invocations.
var ErrLoopDetected = errors.New("mcp: NON_RETRYABLE_BUSINESS: LOOP_DETECTED: identical tool call repeated within 60s window; escalate to human")

// SemanticError is an agent-readable structured error payload preventing blind LLM retries.
type SemanticError struct {
	Code       string         `json:"code"`
	Reason     string         `json:"reason,omitempty"`
	Message    string         `json:"message"`
	Retryable  bool           `json:"retryable"`
	ActionHint string         `json:"action_hint,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

func (e *SemanticError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("%s (%s): %s", e.Code, e.Reason, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// ClassifyError maps any Hub runtime error into an agent-readable SemanticError.
func ClassifyError(err error) *SemanticError {
	return ClassifyErrorSanitized(err, nil)
}

// ClassifyErrorSanitized maps an error to a SemanticError and scrubs sensitive values using sanitizer.
func ClassifyErrorSanitized(err error, sanitizer *security.Sanitizer) *SemanticError {
	if err == nil {
		return nil
	}
	var existing *SemanticError
	if errors.As(err, &existing) {
		cp := *existing
		if sanitizer != nil {
			cp.Message = sanitizer.SanitizeString(cp.Message)
		}
		return &cp
	}

	msg := err.Error()
	if sanitizer != nil {
		msg = sanitizer.SanitizeString(msg)
	}

	// 1. Session Loop Guard
	if errors.Is(err, ErrLoopDetected) {
		return &SemanticError{
			Code:       SemanticCodeNonRetryableBusiness,
			Reason:     ReasonLoopDetected,
			Message:    msg,
			Retryable:  false,
			ActionHint: "Do not repeat the same tool call with identical arguments. Ask the user or hand off to a human operator.",
		}
	}

	// 2. Federated Permission & Auth / Kill-switch errors
	if errors.Is(err, auth.ErrPermissionProviderFailed) {
		return &SemanticError{
			Code:       SemanticCodeUpstreamDown,
			Reason:     ReasonPermissionProviderFailed,
			Message:    msg,
			Retryable:  false,
			ActionHint: "The downstream permission provider is unavailable (fail-closed). Inform the user and try again later.",
		}
	}
	if errors.Is(err, auth.ErrPermissionDenied) {
		return &SemanticError{
			Code:       SemanticCodeNonRetryableBusiness,
			Reason:     ReasonPermissionDenied,
			Message:    msg,
			Retryable:  false,
			ActionHint: "The user lacks the required business permission key. Do not retry with different parameters.",
		}
	}
	if errors.Is(err, auth.ErrKillSwitchBlocked) {
		return &SemanticError{
			Code:       SemanticCodeNonRetryableBusiness,
			Reason:     ReasonKillSwitchBlocked,
			Message:    msg,
			Retryable:  false,
			ActionHint: "This capability is currently blocked by an administrator kill-switch.",
		}
	}
	if errors.Is(err, auth.ErrApproveScopeForbiddenOnMCP) {
		return &SemanticError{
			Code:       SemanticCodeNonRetryableBusiness,
			Reason:     ReasonPermissionDenied,
			Message:    msg,
			Retryable:  false,
			ActionHint: "Approval must be completed by a human in the confirmation UI, never via MCP.",
		}
	}
	if errors.Is(err, auth.ErrMissingToken) || errors.Is(err, auth.ErrInvalidToken) || errors.Is(err, auth.ErrTokenRevoked) {
		return &SemanticError{
			Code:       SemanticCodeUserActionRequired,
			Reason:     ReasonAuthRequired,
			Message:    msg,
			Retryable:  false,
			ActionHint: "User must re-authenticate to obtain a fresh OAuth 2.1 Bearer token.",
		}
	}

	// 3. Approval Engine errors (CEL hard guardrails, manual_review object lock)
	var guardErr *approval.GuardrailBlockedError
	if errors.As(err, &guardErr) {
		return &SemanticError{
			Code:       SemanticCodeNonRetryableBusiness,
			Reason:     ReasonGuardrailBlocked,
			Message:    msg,
			Retryable:  false,
			ActionHint: "Blocked by a deterministic business hard guardrail. Adjust the draft to satisfy policy or inform the user.",
			Details: map[string]any{
				"rule_id": guardErr.RuleID,
				"message": guardErr.Message,
			},
		}
	}
	if errors.Is(err, approval.ErrGuardrailBlocked) {
		return &SemanticError{
			Code:       SemanticCodeNonRetryableBusiness,
			Reason:     ReasonGuardrailBlocked,
			Message:    msg,
			Retryable:  false,
			ActionHint: "Blocked by a deterministic business hard guardrail.",
		}
	}
	if errors.Is(err, approval.ErrBusinessObjectLocked) {
		return &SemanticError{
			Code:       SemanticCodeUserActionRequired,
			Reason:     ReasonBusinessObjectLocked,
			Message:    msg,
			Retryable:  false,
			ActionHint: "Target business object is locked in manual_review. An administrator must reconcile and unlock it in the Hub Admin Console.",
		}
	}
	if errors.Is(err, approval.ErrForbidden) ||
		errors.Is(err, approval.ErrMultipleWriteEndpoints) ||
		errors.Is(err, approval.ErrInvalidWriteEndpoint) {
		return &SemanticError{
			Code:      SemanticCodeNonRetryableBusiness,
			Reason:    ReasonNonRetryableUpstreamFailure,
			Message:   msg,
			Retryable: false,
		}
	}

	// 4. Workspace State Bus errors
	var conflictErr *workspace.VersionConflictError
	if errors.As(err, &conflictErr) {
		return &SemanticError{
			Code:       SemanticCodeRetryable,
			Reason:     ReasonVersionConflict,
			Message:    msg,
			Retryable:  true,
			ActionHint: "Workspace was modified concurrently. Inspect details.latest and retry with the latest current_version.",
			Details: map[string]any{
				"workspace_id":     conflictErr.WorkspaceID,
				"expected_version": conflictErr.ExpectedVersion,
				"current_version":  conflictErr.CurrentVersion,
				"latest":           conflictErr.Latest,
			},
		}
	}
	if errors.Is(err, workspace.ErrVersionConflict) {
		return &SemanticError{
			Code:       SemanticCodeRetryable,
			Reason:     ReasonVersionConflict,
			Message:    msg,
			Retryable:  true,
			ActionHint: "Reload latest workspace version and retry.",
		}
	}
	if errors.Is(err, workspace.ErrForbiddenOwner) ||
		errors.Is(err, workspace.ErrNamespaceViolation) ||
		errors.Is(err, workspace.ErrRawMediaBlobForbidden) ||
		errors.Is(err, workspace.ErrArrayIndexPatchForbidden) ||
		errors.Is(err, workspace.ErrWorkspaceArchived) ||
		errors.Is(err, workspace.ErrInvalidAction) ||
		errors.Is(err, workspace.ErrWorkspaceNotFound) {
		return &SemanticError{
			Code:      SemanticCodeNonRetryableBusiness,
			Reason:    ReasonWorkspaceViolation,
			Message:   msg,
			Retryable: false,
		}
	}

	// 5. Pipeline & Downstream Resilience errors
	if errors.Is(err, pipeline.ErrUpstreamCircuitOpen) || errors.Is(err, pipeline.ErrBulkheadFull) {
		return &SemanticError{
			Code:       SemanticCodeUpstreamDown,
			Reason:     ReasonUpstreamUnavailable,
			Message:    msg,
			Retryable:  false,
			ActionHint: "Upstream system circuit breaker or bulkhead is tripped. Do not retry immediately.",
		}
	}
	if errors.Is(err, pipeline.ErrRateLimitExceeded) {
		return &SemanticError{
			Code:       SemanticCodeRetryable,
			Reason:     ReasonRateLimited,
			Message:    msg,
			Retryable:  true,
			ActionHint: "Rate limit exceeded on downstream connector; retry after a short backoff.",
		}
	}
	var httpErr *pipeline.UpstreamHTTPError
	if errors.As(err, &httpErr) {
		code := httpErr.SemanticCode
		if code == "" {
			code = SemanticCodeNonRetryableBusiness
		}
		return &SemanticError{
			Code:      code,
			Reason:    ReasonNonRetryableUpstreamFailure,
			Message:   msg,
			Retryable: code == SemanticCodeRetryable,
			Details: map[string]any{
				"connector_id": httpErr.ConnectorID,
				"endpoint_id":  httpErr.EndpointID,
				"status_code":  httpErr.StatusCode,
			},
		}
	}
	if errors.Is(err, pipeline.ErrEndpointNotAllowed) ||
		errors.Is(err, pipeline.ErrMaxItemsExceeded) ||
		errors.Is(err, pipeline.ErrInvalidPipeline) ||
		errors.Is(err, pipeline.ErrMutationForbiddenInLoopOrRetry) ||
		errors.Is(err, pipeline.ErrCrossPackCycle) ||
		errors.Is(err, pipeline.ErrCrossPackExportNotFound) ||
		errors.Is(err, pipeline.ErrCrossPackMutationForbidden) ||
		errors.Is(err, pipeline.ErrCrossPackPermissionDenied) ||
		errors.Is(err, pack.ErrProdWriteForbiddenInLocalMode) {
		reason := ReasonNonRetryableUpstreamFailure
		if errors.Is(err, pipeline.ErrCrossPackPermissionDenied) {
			reason = ReasonPermissionDenied
		}
		return &SemanticError{
			Code:      SemanticCodeNonRetryableBusiness,
			Reason:    reason,
			Message:   msg,
			Retryable: false,
		}
	}

	// 6. Network / Timeout errors
	if errors.Is(err, context.DeadlineExceeded) {
		return &SemanticError{
			Code:       SemanticCodeRetryable,
			Reason:     ReasonUpstreamUnavailable,
			Message:    msg,
			Retryable:  true,
			ActionHint: "Request timed out; retry if read-only.",
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &SemanticError{
			Code:       SemanticCodeRetryable,
			Reason:     ReasonUpstreamUnavailable,
			Message:    msg,
			Retryable:  true,
			ActionHint: "Network timeout; retry if read-only.",
		}
	}

	// Safe default: do not encourage blind agent retries on unclassified failures.
	return &SemanticError{
		Code:      SemanticCodeNonRetryableBusiness,
		Reason:    ReasonNonRetryableUpstreamFailure,
		Message:   msg,
		Retryable: false,
	}
}

// LoopGuard detects and blocks >= maxRepeats identical (session, tool, args_hash) calls within window (default 60s).
type LoopGuard struct {
	mu         sync.Mutex
	maxRepeats int
	window     time.Duration
	now        func() time.Time
	calls      map[string][]time.Time
}

// NewLoopGuard constructs a Session Loop Guard with configurable repeat limit, sliding window, and clock.
func NewLoopGuard(maxRepeats int, window time.Duration, now func() time.Time) *LoopGuard {
	if maxRepeats <= 1 {
		maxRepeats = DefaultLoopMaxRepeats
	}
	if window <= 0 {
		window = DefaultLoopWindow
	}
	if now == nil {
		now = time.Now
	}
	return &LoopGuard{
		maxRepeats: maxRepeats,
		window:     window,
		now:        now,
		calls:      make(map[string][]time.Time),
	}
}

// ArgsHash returns a deterministic SHA-256 hex digest of canonical JSON-encoded tool arguments.
func ArgsHash(args map[string]any) string {
	if len(args) == 0 {
		h := sha256.Sum256([]byte("{}"))
		return hex.EncodeToString(h[:])
	}
	b, err := json.Marshal(args)
	if err != nil {
		h := sha256.Sum256([]byte(fmt.Sprint(args)))
		return hex.EncodeToString(h[:])
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// CheckAndRecord enforces the per-session sliding-window loop ceiling for (sessionID, toolName, args).
// It returns ErrLoopDetected when the current call reaches >= maxRepeats within window.
func (g *LoopGuard) CheckAndRecord(sessionID, toolName string, args map[string]any) error {
	if g == nil {
		return nil
	}
	now := g.now()
	cutoff := now.Add(-g.window)
	key := sessionID + "|" + toolName + "|" + ArgsHash(args)

	g.mu.Lock()
	defer g.mu.Unlock()

	existing := g.calls[key]
	kept := existing[:0]
	for _, ts := range existing {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}

	if len(kept)+1 >= g.maxRepeats {
		g.calls[key] = kept
		return fmt.Errorf("%w: tool=%s repeats=%d window=%s", ErrLoopDetected, toolName, len(kept)+1, g.window)
	}

	kept = append(kept, now)
	g.calls[key] = kept

	// Bound map growth opportunistically when map gets large.
	if len(g.calls) > 2048 {
		for k, times := range g.calls {
			if len(times) == 0 || !times[len(times)-1].After(cutoff) {
				delete(g.calls, k)
			}
		}
	}
	return nil
}

// PayloadBudgetConfig configures hard output size and list row ceilings returned to an LLM.
type PayloadBudgetConfig struct {
	MaxBytes    int
	MaxListRows int
	PreviewRows int
}

func (c PayloadBudgetConfig) withDefaults() PayloadBudgetConfig {
	if c.MaxBytes <= 0 {
		c.MaxBytes = DefaultMaxPayloadBytes
	}
	if c.MaxListRows <= 0 {
		c.MaxListRows = DefaultMaxListRows
	}
	if c.PreviewRows <= 0 {
		c.PreviewRows = DefaultPreviewRows
	}
	return c
}

// BudgetResult describes the outcome of enforcing Payload Budget on a tool output map.
type BudgetResult struct {
	Payload       map[string]any `json:"payload"`
	Truncated     bool           `json:"truncated"`
	OriginalBytes int            `json:"original_bytes"`
	RowCounts     map[string]int `json:"row_counts,omitempty"`
	WorkspaceID   string         `json:"workspace_id,omitempty"`
}

// NeedsTruncation checks whether payload exceeds MaxBytes or contains any slice with > MaxListRows items.
func NeedsTruncation(payload map[string]any, cfg PayloadBudgetConfig) (bool, int, map[string]int) {
	cfg = cfg.withDefaults()
	raw, err := json.Marshal(payload)
	origBytes := len(raw)
	if err != nil {
		origBytes = cfg.MaxBytes + 1
	}

	counts := make(map[string]int)
	exceedsRows := false
	collectListCounts("", payload, counts, cfg.MaxListRows, &exceedsRows)
	return origBytes > cfg.MaxBytes || exceedsRows, origBytes, counts
}

// EnforcePayloadBudget ensures the payload returned to an LLM never exceeds cfg.MaxBytes (default 16KB)
// or cfg.MaxListRows (default 50). When truncated, it returns counts, stats, a compact preview, and workspaceID.
func EnforcePayloadBudget(payload map[string]any, workspaceID string, cfg PayloadBudgetConfig) BudgetResult {
	cfg = cfg.withDefaults()
	truncated, origBytes, counts := NeedsTruncation(payload, cfg)
	if !truncated {
		return BudgetResult{
			Payload:       payload,
			Truncated:     false,
			OriginalBytes: origBytes,
			RowCounts:     counts,
			WorkspaceID:   workspaceID,
		}
	}

	previewLimit := cfg.PreviewRows
	strLimit := 160
	for {
		out := buildBudgetSummary(payload, workspaceID, origBytes, counts, previewLimit, strLimit)
		b, err := json.Marshal(out)
		if err == nil && len(b) <= cfg.MaxBytes {
			return BudgetResult{
				Payload:       out,
				Truncated:     true,
				OriginalBytes: origBytes,
				RowCounts:     counts,
				WorkspaceID:   workspaceID,
			}
		}
		if previewLimit > 1 {
			previewLimit--
			continue
		}
		if strLimit > 40 {
			strLimit /= 2
			continue
		}
		if previewLimit > 0 {
			previewLimit = 0
			continue
		}
		// Minimal guaranteed-under-budget envelope.
		minimal := map[string]any{
			"truncated":      true,
			"workspace_id":   workspaceID,
			"original_bytes": origBytes,
			"counts":         counts,
			"summary":        fmt.Sprintf("Payload (%d bytes) truncated to fit %d-byte LLM budget; inspect full dataset in workspace %s.", origBytes, cfg.MaxBytes, workspaceID),
		}
		return BudgetResult{
			Payload:       minimal,
			Truncated:     true,
			OriginalBytes: origBytes,
			RowCounts:     counts,
			WorkspaceID:   workspaceID,
		}
	}
}

func buildBudgetSummary(payload map[string]any, workspaceID string, origBytes int, counts map[string]int, previewLimit, strLimit int) map[string]any {
	keys := make([]string, 0, len(payload))
	for k := range payload {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	preview := make(map[string]any)
	metadata := make(map[string]any)
	summaryParts := make([]string, 0, len(counts)+1)

	for _, k := range keys {
		v := payload[k]
		if sl, ok := toAnySlice(v); ok {
			if previewLimit > 0 {
				n := len(sl)
				if n > previewLimit {
					n = previewLimit
				}
				items := make([]any, 0, n)
				for i := 0; i < n; i++ {
					items = append(items, compactValue(sl[i], strLimit, 2))
				}
				preview[k] = items
			}
			continue
		}
		metadata[k] = compactValue(v, strLimit, 2)
	}

	countKeys := make([]string, 0, len(counts))
	for k := range counts {
		countKeys = append(countKeys, k)
	}
	sort.Strings(countKeys)
	for _, k := range countKeys {
		summaryParts = append(summaryParts, fmt.Sprintf("%s=%d rows", k, counts[k]))
	}
	if len(summaryParts) == 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("original_bytes=%d", origBytes))
	}

	summary := fmt.Sprintf("Truncated oversized tool payload (%s). Full dataset stored in workspace %q.", strings.Join(summaryParts, ", "), workspaceID)
	out := map[string]any{
		"truncated":      true,
		"workspace_id":   workspaceID,
		"original_bytes": origBytes,
		"summary":        summary,
	}
	if len(counts) > 0 {
		out["counts"] = counts
	}
	if len(preview) > 0 {
		out["preview"] = preview
	}
	if len(metadata) > 0 {
		out["metadata"] = metadata
	}
	return out
}

func collectListCounts(prefix string, v any, counts map[string]int, maxRows int, exceeds *bool) {
	switch val := v.(type) {
	case map[string]any:
		for k, elem := range val {
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			if sl, ok := toAnySlice(elem); ok {
				counts[path] = len(sl)
				if len(sl) > maxRows {
					*exceeds = true
				}
			} else if sub, ok := elem.(map[string]any); ok {
				collectListCounts(path, sub, counts, maxRows, exceeds)
			}
		}
	}
}

func toAnySlice(v any) ([]any, bool) {
	switch sl := v.(type) {
	case []any:
		return sl, true
	case []map[string]any:
		out := make([]any, len(sl))
		for i := range sl {
			out[i] = sl[i]
		}
		return out, true
	case []string:
		out := make([]any, len(sl))
		for i := range sl {
			out[i] = sl[i]
		}
		return out, true
	default:
		return nil, false
	}
}

func compactValue(v any, strLimit, depth int) any {
	if depth <= 0 {
		return "..."
	}
	switch val := v.(type) {
	case string:
		if len(val) > strLimit {
			return val[:strLimit] + "...(truncated)"
		}
		return val
	case map[string]any:
		cp := make(map[string]any, len(val))
		for k, elem := range val {
			cp[k] = compactValue(elem, strLimit, depth-1)
		}
		return cp
	default:
		if sl, ok := toAnySlice(v); ok {
			limit := len(sl)
			if limit > 3 {
				limit = 3
			}
			out := make([]any, 0, limit)
			for i := 0; i < limit; i++ {
				out = append(out, compactValue(sl[i], strLimit, depth-1))
			}
			return out
		}
		return v
	}
}
