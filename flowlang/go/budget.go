package flowlang

import (
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
)

// BudgetExceededError reports which runtime resource limit was breached.
type BudgetExceededError struct {
	Resource string
	Current  int64
	Limit    int64
}

func (e *BudgetExceededError) Error() string {
	return fmt.Sprintf("flowlang: budget exceeded for %s (%d > %d)", e.Resource, e.Current, e.Limit)
}

// ExecutionBudget atomically tracks calls, evaluation steps, and estimated memory bytes
// across concurrent DAG stages and batched fan-out goroutines.
type ExecutionBudget struct {
	maxReadCalls    int64
	maxWriteCalls   int64
	maxEvalSteps    int64
	maxMemBytes     int64
	maxRowsPerStage int
	maxAttachFanout int

	readCalls  atomic.Int64
	writeCalls atomic.Int64
	evalSteps  atomic.Int64
	memBytes   atomic.Int64

	truncMu   sync.Mutex
	truncated []string
	degraded  []DegradedFetch
	frozen    bool
}

// NewExecutionBudget creates a concurrency-safe budget enforcing compile-time and runtime limits.
func NewExecutionBudget(maxReadCalls, maxWriteCalls int, limits RuntimeLimits) *ExecutionBudget {
	if maxReadCalls <= 0 {
		maxReadCalls = DefaultCheckPolicy().MaxReadCalls
	}
	if maxWriteCalls <= 0 {
		maxWriteCalls = DefaultCheckPolicy().MaxWriteCalls
	}
	return &ExecutionBudget{
		maxReadCalls:    int64(maxReadCalls),
		maxWriteCalls:   int64(maxWriteCalls),
		maxEvalSteps:    limits.MaxEvalSteps,
		maxMemBytes:     limits.MaxMemoryBytes,
		maxRowsPerStage: limits.MaxRowsPerStage,
		maxAttachFanout: limits.MaxAttachFanoutPerRow,
	}
}

// ChargeReadCall increments read call counter and rejects if over maxReadCalls.
func (b *ExecutionBudget) ChargeReadCall() error {
	return b.ChargeReadCalls(1)
}

// ChargeReadCalls atomically adds n read calls (at least 1) and rejects if over maxReadCalls.
func (b *ExecutionBudget) ChargeReadCalls(n int) error {
	if n < 1 {
		n = 1
	}
	cur := b.readCalls.Add(int64(n))
	if cur > b.maxReadCalls {
		return &BudgetExceededError{Resource: "read_calls", Current: cur, Limit: b.maxReadCalls}
	}
	return nil
}

// ChargeWriteCall increments write call counter and rejects if over maxWriteCalls.
func (b *ExecutionBudget) ChargeWriteCall() error {
	cur := b.writeCalls.Add(1)
	if cur > b.maxWriteCalls {
		return &BudgetExceededError{Resource: "write_calls", Current: cur, Limit: b.maxWriteCalls}
	}
	return nil
}

// ChargeStep increments expression evaluation steps by n and rejects if over maxEvalSteps.
func (b *ExecutionBudget) ChargeStep(n int64) error {
	if n <= 0 {
		n = 1
	}
	cur := b.evalSteps.Add(n)
	if cur > b.maxEvalSteps {
		return &BudgetExceededError{Resource: "eval_steps", Current: cur, Limit: b.maxEvalSteps}
	}
	return nil
}

// ChargeMemory adds estimated allocated bytes and rejects if over maxMemBytes.
func (b *ExecutionBudget) ChargeMemory(bytes int64) error {
	if bytes <= 0 {
		return nil
	}
	cur := b.memBytes.Add(bytes)
	if cur > b.maxMemBytes {
		return &BudgetExceededError{Resource: "memory_bytes", Current: cur, Limit: b.maxMemBytes}
	}
	return nil
}

// CheckRowCount verifies stage row count stays within MaxRowsPerStage.
func (b *ExecutionBudget) CheckRowCount(rows int) error {
	if rows > b.maxRowsPerStage {
		return &BudgetExceededError{Resource: "rows_per_stage", Current: int64(rows), Limit: int64(b.maxRowsPerStage)}
	}
	return nil
}

// CheckAttachFanout verifies attach_many matched items per row stays within MaxAttachFanoutPerRow.
func (b *ExecutionBudget) CheckAttachFanout(count int) error {
	if count > b.maxAttachFanout {
		return &BudgetExceededError{Resource: "attach_fanout_per_row", Current: int64(count), Limit: int64(b.maxAttachFanout)}
	}
	return nil
}

// RecordTruncation marks a fetch node as having truncated results (paginate or on_overflow: truncate).
func (b *ExecutionBudget) RecordTruncation(nodeID string) {
	if b == nil || nodeID == "" {
		return
	}
	b.truncMu.Lock()
	defer b.truncMu.Unlock()
	if b.frozen {
		return
	}
	for _, existing := range b.truncated {
		if existing == nodeID {
			return
		}
	}
	b.truncated = append(b.truncated, nodeID)
}

// RecordDegraded records a recoverable fetch degradation (on_error: null / settle / min_ok cancel).
func (b *ExecutionBudget) RecordDegraded(d DegradedFetch) {
	if b == nil || d.NodeID == "" {
		return
	}
	b.truncMu.Lock()
	defer b.truncMu.Unlock()
	if b.frozen {
		return
	}
	b.degraded = append(b.degraded, d)
}

// FreezeTrace locks trace slices against late writes from detached canceled min_ok goroutines.
func (b *ExecutionBudget) FreezeTrace() {
	if b == nil {
		return
	}
	b.truncMu.Lock()
	b.frozen = true
	b.truncMu.Unlock()
}

// TruncatedFetches returns a sorted copy of fetch node IDs that truncated data.
func (b *ExecutionBudget) TruncatedFetches() []string {
	if b == nil {
		return nil
	}
	b.truncMu.Lock()
	defer b.truncMu.Unlock()
	if len(b.truncated) == 0 {
		return nil
	}
	out := make([]string, len(b.truncated))
	copy(out, b.truncated)
	sort.Strings(out)
	return out
}

// DegradedFetches returns a deterministic copy of recorded degraded fetches.
func (b *ExecutionBudget) DegradedFetches() []DegradedFetch {
	if b == nil {
		return nil
	}
	b.truncMu.Lock()
	defer b.truncMu.Unlock()
	if len(b.degraded) == 0 {
		return nil
	}
	out := make([]DegradedFetch, len(b.degraded))
	copy(out, b.degraded)
	sort.Slice(out, func(i, j int) bool { return out[i].NodeID < out[j].NodeID })
	return out
}

// BudgetSnapshot captures current consumption for ExecutionTrace reporting.
type BudgetSnapshot struct {
	ReadCalls  int64 `json:"read_calls"`
	WriteCalls int64 `json:"write_calls"`
	EvalSteps  int64 `json:"eval_steps"`
	MemBytes   int64 `json:"mem_bytes"`
}

// Snapshot returns a point-in-time read of all budget counters.
func (b *ExecutionBudget) Snapshot() BudgetSnapshot {
	if b == nil {
		return BudgetSnapshot{}
	}
	return BudgetSnapshot{
		ReadCalls:  b.readCalls.Load(),
		WriteCalls: b.writeCalls.Load(),
		EvalSteps:  b.evalSteps.Load(),
		MemBytes:   b.memBytes.Load(),
	}
}
