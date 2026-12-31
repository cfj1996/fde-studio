package flowlang

import (
	"context"
	"errors"
	"fmt"
)

// RunStatus classifies the terminal outcome of Runtime.Run and Runtime.DryRun.
type RunStatus string

const (
	StatusOK      RunStatus = "ok"
	StatusBlocked RunStatus = "blocked"
	StatusFailed  RunStatus = "failed"
)

// ErrorCategory classifies runtime failures into deterministic fatal vs recoverable buckets.
type ErrorCategory string

const (
	ErrCatUpstreamTransient ErrorCategory = "upstream_transient"
	ErrCatUpstreamRejected  ErrorCategory = "upstream_rejected"
	ErrCatAuthRequired      ErrorCategory = "auth_required"
	ErrCatBudgetExceeded    ErrorCategory = "budget_exceeded"
	ErrCatCanceled          ErrorCategory = "canceled"
	ErrCatCommitDenied      ErrorCategory = "commit_denied"
	ErrCatCommitUncertain   ErrorCategory = "commit_uncertain"
	ErrCatRuntimeEval       ErrorCategory = "runtime_eval"
)

// TransportError is the structured error SPI returned by Transport implementations
// so the runtime can cleanly separate auth/contract failures from recoverable outages.
type TransportError struct {
	Category    ErrorCategory
	StatusCode  int
	Message     string
	Recoverable bool
	Retryable   bool
	Cause       error
}

func (e *TransportError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("flowlang: transport status %d (%s)", e.StatusCode, e.Category)
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return fmt.Sprintf("flowlang: transport error (%s)", e.Category)
}

func (e *TransportError) Unwrap() error { return e.Cause }

// HTTPStatusError maps an HTTP status code to a structured TransportError.
// 401/403 are fatal auth errors; 404/408/429/5xx are recoverable; other 4xx are fatal contract errors.
func HTTPStatusError(status int, detail string) *TransportError {
	msg := fmt.Sprintf("flowlang: http status %d", status)
	if detail != "" {
		msg += ": " + detail
	}
	switch {
	case status == 401 || status == 403:
		return &TransportError{Category: ErrCatAuthRequired, StatusCode: status, Message: msg, Recoverable: false, Retryable: false}
	case status == 404:
		return &TransportError{Category: ErrCatUpstreamRejected, StatusCode: status, Message: msg, Recoverable: true, Retryable: false}
	case status == 408 || status == 429 || status >= 500:
		return &TransportError{Category: ErrCatUpstreamTransient, StatusCode: status, Message: msg, Recoverable: true, Retryable: true}
	default:
		return &TransportError{Category: ErrCatUpstreamRejected, StatusCode: status, Message: msg, Recoverable: false, Retryable: false}
	}
}

// FlowError is the unified structured runtime error returned on RunResult.Error and error returns.
type FlowError struct {
	Code       string        `json:"code"`
	Category   ErrorCategory `json:"category"`
	Message    string        `json:"message"`
	NodeID     string        `json:"node_id,omitempty"`
	EndpointID string        `json:"endpoint_id,omitempty"`
	Retryable  bool          `json:"retryable"`
	Certainty  string        `json:"certainty,omitempty"` // commit: "definite" | "unknown"
	Cause      error         `json:"-"`
}

func (e *FlowError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("flowlang: %s (%s)", e.Code, e.Category)
}

func (e *FlowError) Unwrap() error { return e.Cause }

// DegradedFetch records a single recoverable fetch degradation in ExecutionTrace.
type DegradedFetch struct {
	NodeID     string        `json:"node_id"`
	EndpointID string        `json:"endpoint_id"`
	Category   ErrorCategory `json:"category"`
	Reason     string        `json:"reason"`
}

type runtimeEvalErr struct {
	nodeID string
	err    error
}

func (e *runtimeEvalErr) Error() string { return e.err.Error() }
func (e *runtimeEvalErr) Unwrap() error { return e.err }

func wrapRuntimeEvalErr(nodeID string, err error) error {
	if err == nil {
		return nil
	}
	var be *BudgetExceededError
	if errors.As(err, &be) {
		return err
	}
	var fe *FlowError
	if errors.As(err, &fe) {
		return err
	}
	var re *runtimeEvalErr
	if errors.As(err, &re) {
		return err
	}
	return &runtimeEvalErr{nodeID: nodeID, err: err}
}

func isFatalCategory(cat ErrorCategory) bool {
	switch cat {
	case ErrCatAuthRequired, ErrCatBudgetExceeded, ErrCatCanceled,
		ErrCatCommitDenied, ErrCatCommitUncertain, ErrCatRuntimeEval:
		return true
	default:
		return false
	}
}

// classifyFetchError classifies an error from a fetch node into a FlowError and reports
// whether it may legally be degraded by on_error: null / parallel settle.
func classifyFetchError(parentCtx, nodeCtx context.Context, nodeID, endpointID string, err error) (*FlowError, bool) {
	if err == nil {
		return nil, false
	}
	var fe *FlowError
	if errors.As(err, &fe) {
		rec := !isFatalCategory(fe.Category)
		if te := (*TransportError)(nil); errors.As(fe.Cause, &te) && !te.Recoverable {
			rec = false
		}
		return fe, rec
	}
	var be *BudgetExceededError
	if errors.As(err, &be) {
		return &FlowError{
			Code: "E_RT_BUDGET", Category: ErrCatBudgetExceeded,
			Message: be.Error(), NodeID: nodeID, EndpointID: endpointID, Cause: err,
		}, false
	}
	if parentCtx != nil && parentCtx.Err() != nil {
		code := "E_RT_CANCELED"
		if errors.Is(parentCtx.Err(), context.DeadlineExceeded) {
			code = "E_RT_WALLTIME"
		}
		return &FlowError{
			Code: code, Category: ErrCatCanceled,
			Message: fmt.Sprintf("flowlang: flow canceled at %s: %v", nodeID, parentCtx.Err()),
			NodeID: nodeID, EndpointID: endpointID, Cause: parentCtx.Err(),
		}, false
	}
	var re *runtimeEvalErr
	if errors.As(err, &re) {
		nid := nodeID
		if re.nodeID != "" {
			nid = re.nodeID
		}
		return &FlowError{
			Code: "E_RT_EVAL", Category: ErrCatRuntimeEval,
			Message: re.Error(), NodeID: nid, EndpointID: endpointID, Cause: re.err,
		}, false
	}
	var te *TransportError
	if errors.As(err, &te) {
		rec := te.Recoverable && !isFatalCategory(te.Category)
		code := "E_RT_UPSTREAM"
		if te.Category == ErrCatAuthRequired {
			code = "E_RT_AUTH"
		} else if te.Category == ErrCatUpstreamRejected {
			code = "E_RT_UPSTREAM_REJECTED"
		}
		return &FlowError{
			Code: code, Category: te.Category, Message: te.Error(),
			NodeID: nodeID, EndpointID: endpointID, Retryable: te.Retryable, Cause: err,
		}, rec
	}
	if (nodeCtx != nil && nodeCtx.Err() != nil) || errors.Is(err, context.DeadlineExceeded) {
		return &FlowError{
			Code: "E_RT_TIMEOUT", Category: ErrCatUpstreamTransient,
			Message: fmt.Sprintf("flowlang: fetch %q timed out: %v", nodeID, err),
			NodeID: nodeID, EndpointID: endpointID, Retryable: true, Cause: err,
		}, true
	}
	return &FlowError{
		Code: "E_RT_UPSTREAM", Category: ErrCatUpstreamTransient,
		Message: err.Error(), NodeID: nodeID, EndpointID: endpointID, Retryable: true, Cause: err,
	}, true
}

// classifyFlowError normalizes any non-nil runtime error into a structured *FlowError.
func classifyFlowError(parentCtx context.Context, err error) *FlowError {
	if err == nil {
		return nil
	}
	var fe *FlowError
	if errors.As(err, &fe) {
		return fe
	}
	var be *BudgetExceededError
	if errors.As(err, &be) {
		return &FlowError{Code: "E_RT_BUDGET", Category: ErrCatBudgetExceeded, Message: be.Error(), Cause: err}
	}
	if parentCtx != nil && parentCtx.Err() != nil {
		code := "E_RT_CANCELED"
		if errors.Is(parentCtx.Err(), context.DeadlineExceeded) {
			code = "E_RT_WALLTIME"
		}
		return &FlowError{Code: code, Category: ErrCatCanceled, Message: err.Error(), Cause: err}
	}
	return &FlowError{Code: "E_RT_EVAL", Category: ErrCatRuntimeEval, Message: err.Error(), Cause: err}
}

// classifyCommitTransportError distinguishes definite write rejection from unknown write outcome.
func classifyCommitTransportError(endpointID string, err error) *FlowError {
	var te *TransportError
	if errors.As(err, &te) {
		if te.Category == ErrCatAuthRequired {
			return &FlowError{
				Code: "E_RT_AUTH", Category: ErrCatAuthRequired, Message: te.Error(),
				NodeID: "commit", EndpointID: endpointID, Certainty: "definite", Cause: err,
			}
		}
		if te.StatusCode >= 400 && te.StatusCode < 500 && te.StatusCode != 408 && te.StatusCode != 429 {
			return &FlowError{
				Code: "E_RT_COMMIT_REJECTED", Category: ErrCatUpstreamRejected, Message: te.Error(),
				NodeID: "commit", EndpointID: endpointID, Certainty: "definite", Cause: err,
			}
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return &FlowError{
			Code: "E_RT_COMMIT_UNCERTAIN", Category: ErrCatCommitUncertain,
			Message: fmt.Sprintf("flowlang: commit %q outcome uncertain (timeout/canceled): %v", endpointID, err),
			NodeID: "commit", EndpointID: endpointID, Certainty: "unknown", Cause: err,
		}
	}
	return &FlowError{
		Code: "E_RT_COMMIT_UNCERTAIN", Category: ErrCatCommitUncertain,
		Message: err.Error(), NodeID: "commit", EndpointID: endpointID, Certainty: "unknown", Cause: err,
	}
}
