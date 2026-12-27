package pipeline

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

// Semantic error codes aligned with spec §6.1 so LLM agents do not blindly retry non-retryable or down upstreams.
const (
	SemanticCodeRetryable            = "RETRYABLE"
	SemanticCodeNonRetryableBusiness = "NON_RETRYABLE_BUSINESS"
	SemanticCodeUserActionRequired   = "USER_ACTION_REQUIRED"
	SemanticCodeUpstreamDown         = "UPSTREAM_DOWN"
)

// CircuitState represents the state of a per-connector circuit breaker.
type CircuitState string

const (
	CircuitClosed   CircuitState = "closed"
	CircuitOpen     CircuitState = "open"
	CircuitHalfOpen CircuitState = "half_open"
)

const defaultCircuitOpenTimeout = 30 * time.Second

var (
	// ErrUpstreamCircuitOpen is returned immediately when a connector's circuit breaker is open.
	ErrUpstreamCircuitOpen = errors.New("pipeline: UPSTREAM_DOWN: upstream connector circuit breaker is open")
	// ErrBulkheadFull is returned when a connector's bulkhead concurrency cap is exhausted.
	ErrBulkheadFull = errors.New("pipeline: UPSTREAM_DOWN: upstream connector bulkhead concurrency limit reached")
	// ErrRateLimitExceeded is returned when a connector's token-bucket rate limit is exceeded.
	ErrRateLimitExceeded = errors.New("pipeline: RETRYABLE: upstream connector rate limit exceeded")
)

var latencyBucketBoundsMs = []struct {
	label string
	upper float64
}{
	{label: "10ms", upper: 10},
	{label: "50ms", upper: 50},
	{label: "100ms", upper: 100},
	{label: "250ms", upper: 250},
	{label: "500ms", upper: 500},
	{label: "1000ms", upper: 1000},
	{label: "5000ms", upper: 5000},
}

// ConnectorMetricsSnapshot captures Prometheus-style operational counters and latency stats for one connector.
type ConnectorMetricsSnapshot struct {
	ConnectorID      string           `json:"connector_id"`
	CircuitState     CircuitState     `json:"circuit_state"`
	RequestsTotal    int64            `json:"requests_total"`
	ErrorsTotal      int64            `json:"errors_total"`
	CircuitOpens     int64            `json:"circuit_opens"`
	BulkheadRejects  int64            `json:"bulkhead_rejects"`
	RateLimitRejects int64            `json:"rate_limit_rejects"`
	InFlight         int64            `json:"in_flight"`
	LatencyCount     int64            `json:"latency_count"`
	LatencySumMs     float64          `json:"latency_sum_ms"`
	LatencyMaxMs     float64          `json:"latency_max_ms"`
	LatencyBuckets   map[string]int64 `json:"latency_buckets"`
}

// ResilienceManager enforces per-connector Circuit Breaker, Bulkhead concurrency cap,
// Token-Bucket Rate Limiter, and Prometheus-style metrics counters (spec §6.2 & §6.8).
type ResilienceManager struct {
	mu         sync.RWMutex
	connectors map[string]*connectorResilience
	now        func() time.Time
}

// NewResilienceManager constructs a ResilienceManager with an optional clock function.
func NewResilienceManager(now func() time.Time) *ResilienceManager {
	if now == nil {
		now = time.Now
	}
	return &ResilienceManager{
		connectors: make(map[string]*connectorResilience),
		now:        now,
	}
}

type connectorResilience struct {
	mu sync.Mutex

	connectorID string
	cfg         pack.ResilienceConfig

	// Circuit breaker state
	state               CircuitState
	consecutiveFailures int
	openedAt            time.Time
	halfOpenInFlight    int

	// Bulkhead semaphore (nil when disabled)
	bulkhead chan struct{}

	// Token-bucket rate limiter state
	tokens         float64
	lastRefill     time.Time
	limiterEnabled bool
	rps            float64
	burst          float64

	// Prometheus-style metrics
	requestsTotal    int64
	errorsTotal      int64
	circuitOpens     int64
	bulkheadRejects  int64
	rateLimitRejects int64
	inFlight         int64
	latencyCount     int64
	latencySumMs     float64
	latencyMaxMs     float64
	latencyBuckets   map[string]int64
}

func newConnectorResilience(connectorID string, cfg pack.ResilienceConfig, now time.Time) *connectorResilience {
	cr := &connectorResilience{
		connectorID:    connectorID,
		state:          CircuitClosed,
		latencyBuckets: initLatencyBuckets(),
	}
	cr.applyConfigLocked(cfg, now)
	return cr
}

func initLatencyBuckets() map[string]int64 {
	b := make(map[string]int64, len(latencyBucketBoundsMs)+1)
	for _, bound := range latencyBucketBoundsMs {
		b[bound.label] = 0
	}
	b["+Inf"] = 0
	return b
}

func (cr *connectorResilience) applyConfigLocked(cfg pack.ResilienceConfig, now time.Time) {
	if cr.cfg == cfg && (cr.lastRefill != (time.Time{})) {
		return
	}
	cr.cfg = cfg

	if cfg.Bulkhead.MaxConcurrent > 0 {
		if cr.bulkhead == nil || cap(cr.bulkhead) != cfg.Bulkhead.MaxConcurrent {
			cr.bulkhead = make(chan struct{}, cfg.Bulkhead.MaxConcurrent)
		}
	} else {
		cr.bulkhead = nil
	}

	if cfg.RateLimit.RequestsPerSecond > 0 {
		burst := cfg.RateLimit.Burst
		if burst <= 0 {
			burst = int(math.Ceil(cfg.RateLimit.RequestsPerSecond))
			if burst < 1 {
				burst = 1
			}
		}
		cr.limiterEnabled = true
		cr.rps = cfg.RateLimit.RequestsPerSecond
		cr.burst = float64(burst)
		cr.tokens = float64(burst)
		cr.lastRefill = now
	} else {
		cr.limiterEnabled = false
		cr.rps = 0
		cr.burst = 0
		cr.tokens = 0
		cr.lastRefill = now
	}
}

func (cr *connectorResilience) openTimeout() time.Duration {
	if cr.cfg.CircuitBreaker.OpenTimeoutSeconds > 0 {
		return time.Duration(cr.cfg.CircuitBreaker.OpenTimeoutSeconds) * time.Second
	}
	return defaultCircuitOpenTimeout
}

func (cr *connectorResilience) halfOpenMax() int {
	if cr.cfg.CircuitBreaker.HalfOpenMaxRequests > 0 {
		return cr.cfg.CircuitBreaker.HalfOpenMaxRequests
	}
	return 1
}

func (m *ResilienceManager) getOrCreate(connID string, cfg pack.ResilienceConfig) *connectorResilience {
	m.mu.RLock()
	cr, ok := m.connectors[connID]
	m.mu.RUnlock()
	if ok {
		cr.mu.Lock()
		cr.applyConfigLocked(cfg, m.now())
		cr.mu.Unlock()
		return cr
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, exists := m.connectors[connID]; exists {
		existing.mu.Lock()
		existing.applyConfigLocked(cfg, m.now())
		existing.mu.Unlock()
		return existing
	}
	cr = newConnectorResilience(connID, cfg, m.now())
	m.connectors[connID] = cr
	return cr
}

// Acquire checks rate-limit, circuit-breaker, and bulkhead guards for connID before making
// an outbound call. The returned release callback MUST be called exactly once after the call finishes.
func (m *ResilienceManager) Acquire(connID string, cfg pack.ResilienceConfig) (func(duration time.Duration, upstreamFailure bool), error) {
	cr := m.getOrCreate(connID, cfg)
	now := m.now()

	cr.mu.Lock()
	// 1. Token-bucket rate limiter
	if cr.limiterEnabled {
		if now.After(cr.lastRefill) {
			elapsed := now.Sub(cr.lastRefill).Seconds()
			cr.tokens = math.Min(cr.burst, cr.tokens+elapsed*cr.rps)
			cr.lastRefill = now
		}
		if cr.tokens < 1.0 {
			cr.rateLimitRejects++
			cr.mu.Unlock()
			return nil, fmt.Errorf("%w: connector %q", ErrRateLimitExceeded, connID)
		}
		cr.tokens -= 1.0
	}

	// 2. Circuit breaker check
	wasHalfOpen := false
	if cr.cfg.CircuitBreaker.FailureThreshold > 0 {
		switch cr.state {
		case CircuitOpen:
			if now.Sub(cr.openedAt) >= cr.openTimeout() {
				cr.state = CircuitHalfOpen
				cr.halfOpenInFlight = 1
				wasHalfOpen = true
			} else {
				cr.mu.Unlock()
				return nil, fmt.Errorf("%w: connector %q", ErrUpstreamCircuitOpen, connID)
			}
		case CircuitHalfOpen:
			if cr.halfOpenInFlight >= cr.halfOpenMax() {
				cr.mu.Unlock()
				return nil, fmt.Errorf("%w: connector %q (half-open limit)", ErrUpstreamCircuitOpen, connID)
			}
			cr.halfOpenInFlight++
			wasHalfOpen = true
		}
	}

	// 3. Bulkhead semaphore (fail-fast non-blocking cap)
	sem := cr.bulkhead
	if sem != nil {
		select {
		case sem <- struct{}{}:
		default:
			if wasHalfOpen && cr.halfOpenInFlight > 0 {
				cr.halfOpenInFlight--
			}
			cr.bulkheadRejects++
			cr.mu.Unlock()
			return nil, fmt.Errorf("%w: connector %q (max_concurrent=%d)", ErrBulkheadFull, connID, cap(sem))
		}
	}

	cr.requestsTotal++
	cr.inFlight++
	cr.mu.Unlock()

	var once sync.Once
	release := func(duration time.Duration, upstreamFailure bool) {
		once.Do(func() {
			if sem != nil {
				<-sem
			}
			ms := float64(duration.Microseconds()) / 1000.0
			if ms < 0 {
				ms = 0
			}
			doneNow := m.now()

			cr.mu.Lock()
			defer cr.mu.Unlock()

			if cr.inFlight > 0 {
				cr.inFlight--
			}
			cr.latencyCount++
			cr.latencySumMs += ms
			if ms > cr.latencyMaxMs {
				cr.latencyMaxMs = ms
			}
			for _, bound := range latencyBucketBoundsMs {
				if ms <= bound.upper {
					cr.latencyBuckets[bound.label]++
				}
			}
			cr.latencyBuckets["+Inf"]++

			if upstreamFailure {
				cr.errorsTotal++
				if cr.cfg.CircuitBreaker.FailureThreshold > 0 {
					if wasHalfOpen {
						if cr.halfOpenInFlight > 0 {
							cr.halfOpenInFlight--
						}
						cr.state = CircuitOpen
						cr.openedAt = doneNow
						cr.circuitOpens++
					} else if cr.state == CircuitClosed {
						cr.consecutiveFailures++
						if cr.consecutiveFailures >= cr.cfg.CircuitBreaker.FailureThreshold {
							cr.state = CircuitOpen
							cr.openedAt = doneNow
							cr.circuitOpens++
						}
					}
				}
				return
			}

			// Call succeeded
			if cr.cfg.CircuitBreaker.FailureThreshold > 0 {
				if wasHalfOpen && cr.halfOpenInFlight > 0 {
					cr.halfOpenInFlight--
				}
				cr.state = CircuitClosed
				cr.consecutiveFailures = 0
			}
		})
	}

	return release, nil
}

// MetricsSnapshot returns a point-in-time copy of all connector metrics.
func (m *ResilienceManager) MetricsSnapshot() map[string]ConnectorMetricsSnapshot {
	m.mu.RLock()
	conns := make([]*connectorResilience, 0, len(m.connectors))
	for _, cr := range m.connectors {
		conns = append(conns, cr)
	}
	m.mu.RUnlock()

	out := make(map[string]ConnectorMetricsSnapshot, len(conns))
	for _, cr := range conns {
		cr.mu.Lock()
		buckets := make(map[string]int64, len(cr.latencyBuckets))
		for k, v := range cr.latencyBuckets {
			buckets[k] = v
		}
		out[cr.connectorID] = ConnectorMetricsSnapshot{
			ConnectorID:      cr.connectorID,
			CircuitState:     cr.state,
			RequestsTotal:    cr.requestsTotal,
			ErrorsTotal:      cr.errorsTotal,
			CircuitOpens:     cr.circuitOpens,
			BulkheadRejects:  cr.bulkheadRejects,
			RateLimitRejects: cr.rateLimitRejects,
			InFlight:         cr.inFlight,
			LatencyCount:     cr.latencyCount,
			LatencySumMs:     cr.latencySumMs,
			LatencyMaxMs:     cr.latencyMaxMs,
			LatencyBuckets:   buckets,
		}
		cr.mu.Unlock()
	}
	return out
}

// PrometheusText renders per-connector metrics in Prometheus text exposition format for /metrics.
func (m *ResilienceManager) PrometheusText() string {
	snaps := m.MetricsSnapshot()
	ids := make([]string, 0, len(snaps))
	for id := range snaps {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var sb strings.Builder
	sb.WriteString("# TYPE hub_connector_requests_total counter\n")
	sb.WriteString("# TYPE hub_connector_errors_total counter\n")
	sb.WriteString("# TYPE hub_connector_circuit_opens_total counter\n")
	sb.WriteString("# TYPE hub_connector_bulkhead_rejects_total counter\n")
	sb.WriteString("# TYPE hub_connector_ratelimit_rejects_total counter\n")
	sb.WriteString("# TYPE hub_connector_in_flight gauge\n")
	sb.WriteString("# TYPE hub_connector_latency_ms_sum counter\n")
	sb.WriteString("# TYPE hub_connector_latency_ms_count counter\n")

	for _, id := range ids {
		s := snaps[id]
		lbl := fmt.Sprintf(`{connector=%q}`, id)
		fmt.Fprintf(&sb, "hub_connector_requests_total%s %d\n", lbl, s.RequestsTotal)
		fmt.Fprintf(&sb, "hub_connector_errors_total%s %d\n", lbl, s.ErrorsTotal)
		fmt.Fprintf(&sb, "hub_connector_circuit_opens_total%s %d\n", lbl, s.CircuitOpens)
		fmt.Fprintf(&sb, "hub_connector_bulkhead_rejects_total%s %d\n", lbl, s.BulkheadRejects)
		fmt.Fprintf(&sb, "hub_connector_ratelimit_rejects_total%s %d\n", lbl, s.RateLimitRejects)
		fmt.Fprintf(&sb, "hub_connector_in_flight%s %d\n", lbl, s.InFlight)
		fmt.Fprintf(&sb, "hub_connector_latency_ms_sum%s %.3f\n", lbl, s.LatencySumMs)
		fmt.Fprintf(&sb, "hub_connector_latency_ms_count%s %d\n", lbl, s.LatencyCount)
	}
	return sb.String()
}

// ResetConnector clears circuit-breaker and metric state for a connector.
func (m *ResilienceManager) ResetConnector(connID string) {
	m.mu.Lock()
	delete(m.connectors, connID)
	m.mu.Unlock()
}
