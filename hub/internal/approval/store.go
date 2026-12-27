package approval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const (
	StatusPendingApproval = "pending_approval"
	StatusDispatching     = "dispatching"
	StatusExecuted        = "executed"
	StatusRejected        = "rejected"
	StatusManualReview    = "manual_review"
	StatusResolved        = "resolved"
	StatusExpired         = "expired"
	StatusFailed          = "failed"

	// ReleaseLockLuaScript atomically verifies lock ownership token before deleting a Redis business_object_key lock.
	ReleaseLockLuaScript = `
if ARGV[1] == "" or redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`
)

var (
	// ErrChangePlanNotFound is returned when a change_id does not exist.
	ErrChangePlanNotFound = errors.New("approval: change plan not found")
	// ErrBusinessObjectLocked is returned when a business_object_key is locked pending manual_review.
	ErrBusinessObjectLocked = errors.New("approval: business object is locked pending manual review")
	// ErrGuardrailBlocked is returned when a deterministic CEL business hard guardrail blocks staging.
	ErrGuardrailBlocked = errors.New("approval: blocked by deterministic CEL guardrail")
	// ErrMultipleWriteEndpoints is returned when a capability violates the single-write-endpoint rule.
	ErrMultipleWriteEndpoints = errors.New("approval: capability must bind to at most one atomic write endpoint")
	// ErrInvalidWriteEndpoint is returned when a capability lacks a valid declared mutation endpoint.
	ErrInvalidWriteEndpoint = errors.New("approval: invalid or undeclared mutation write endpoint")
	// ErrInvalidStateTransition is returned when an operation is invalid for the plan's current status.
	ErrInvalidStateTransition = errors.New("approval: invalid state transition")
	// ErrTokenAlreadyUsed is returned when a single-use approval token JTI is replayed.
	ErrTokenAlreadyUsed = errors.New("approval: approval token already used")
	// ErrAlreadyDispatched is returned when at-most-once write dispatch has already occurred.
	ErrAlreadyDispatched = errors.New("approval: change plan already dispatched")
	// ErrForbidden is returned when a caller is not authorized to view or act on a change plan.
	ErrForbidden = errors.New("approval: forbidden")
	// ErrPlanExpired is returned when confirming an expired change plan.
	ErrPlanExpired = errors.New("approval: change plan expired")
	// ErrWriteTimeout marks an ambiguous downstream timeout during write execution.
	ErrWriteTimeout = errors.New("approval: downstream write timed out")
	// ErrInvalidRequest is returned when required request arguments are missing.
	ErrInvalidRequest = errors.New("approval: invalid request")
)

// GuardrailBlockedError wraps ErrGuardrailBlocked with the exact violated rule metadata.
type GuardrailBlockedError struct {
	RuleID  string `json:"rule_id"`
	Expr    string `json:"expr"`
	Message string `json:"message"`
}

func (e *GuardrailBlockedError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s [%s]: %s", ErrGuardrailBlocked.Error(), e.RuleID, e.Message)
	}
	return fmt.Sprintf("%s [%s]", ErrGuardrailBlocked.Error(), e.RuleID)
}

func (e *GuardrailBlockedError) Unwrap() error {
	return ErrGuardrailBlocked
}

// ChangePlan represents a staged, version-pinned, two-phase human approval plan.
type ChangePlan struct {
	ChangeID          string         `json:"change_id"`
	WorkspaceID       string         `json:"workspace_id"`
	Namespace         string         `json:"namespace"`
	PackID            string         `json:"pack_id"`
	PackVersion       string         `json:"pack_version"`
	SurfaceID         string         `json:"surface_id,omitempty"`
	SurfaceVersion    string         `json:"surface_version,omitempty"`
	CapabilityID      string         `json:"capability_id"`
	ActorID           string         `json:"actor_id"`
	ApproverRoute     string         `json:"approver_route"`
	SiteID            string         `json:"site_id,omitempty"`
	BusinessObjectKey string         `json:"business_object_key,omitempty"`
	Status            string         `json:"status"`
	Idempotent        bool           `json:"idempotent"`
	Dispatched        bool           `json:"dispatched"`
	DispatchedAt      *time.Time     `json:"dispatched_at,omitempty"`
	FrozenSnapshot    map[string]any `json:"frozen_snapshot"`
	Diff              map[string]any `json:"diff"`
	ApprovalURL       string         `json:"approval_url,omitempty"`
	TraceID           string         `json:"trace_id,omitempty"`
	WriteResult       map[string]any `json:"write_result,omitempty"`
	Readback          map[string]any `json:"readback,omitempty"`
	DecidedBy         string         `json:"decided_by,omitempty"`
	DecisionReason    string         `json:"decision_reason,omitempty"`
	DecidedAt         *time.Time     `json:"decided_at,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	ExpiresAt         time.Time      `json:"expires_at"`
}

// BusinessObjectLock blocks duplicate staging on a business_object_key while manual_review is unresolved.
type BusinessObjectLock struct {
	BusinessObjectKey string    `json:"business_object_key"`
	ChangeID          string    `json:"change_id"`
	Namespace         string    `json:"namespace"`
	CapabilityID      string    `json:"capability_id"`
	Reason            string    `json:"reason"`
	LockedBy          string    `json:"locked_by"`
	LockedAt          time.Time `json:"locked_at"`
	LockToken         string    `json:"lock_token"`
}

// AuditRecord is an immutable, PII-sanitized compliance audit entry linked by TraceID.
type AuditRecord struct {
	AuditID           string         `json:"audit_id"`
	CreatedAt         time.Time      `json:"created_at"`
	TraceID           string         `json:"trace_id"`
	Namespace         string         `json:"namespace"`
	PackID            string         `json:"pack_id,omitempty"`
	PackVersion       string         `json:"pack_version,omitempty"`
	CapabilityID      string         `json:"capability_id,omitempty"`
	ChangeID          string         `json:"change_id,omitempty"`
	WorkspaceID       string         `json:"workspace_id,omitempty"`
	ActorID           string         `json:"actor_id"`
	ApproverID        string         `json:"approver_id,omitempty"`
	Action            string         `json:"action"`
	Outcome           string         `json:"outcome"`
	BusinessObjectKey string         `json:"business_object_key,omitempty"`
	SanitizedPayload  map[string]any `json:"sanitized_payload,omitempty"`
}

// AuditFilter filters compliance audit queries.
type AuditFilter struct {
	Namespace    string
	CapabilityID string
	ChangeID     string
	ActorID      string
	TraceID      string
	Limit        int
}

// ApprovalStore persists change plans, at-most-once dispatch flags, single-use JTIs,
// business object locks, and append-only audit records.
type ApprovalStore interface {
	SavePlan(ctx context.Context, plan *ChangePlan) error
	GetPlan(ctx context.Context, changeID string) (*ChangePlan, error)
	MarkDispatched(ctx context.Context, changeID, decidedBy string) (*ChangePlan, error)
	ConsumeTokenJTI(ctx context.Context, jti string, ttl time.Duration) error
	LockBusinessObject(ctx context.Context, lock BusinessObjectLock) error
	GetBusinessObjectLock(ctx context.Context, key string) (*BusinessObjectLock, error)
	UnlockBusinessObject(ctx context.Context, key, lockToken string) error
	AppendAudit(ctx context.Context, rec AuditRecord) error
	ListAudit(ctx context.Context, filter AuditFilter) ([]AuditRecord, error)
	ListPendingForApprover(ctx context.Context, routes []string) ([]*ChangePlan, error)
	ListHistoryByActor(ctx context.Context, actorID string, limit int) ([]*ChangePlan, error)
}

// InMemoryApprovalStore is a concurrency-safe ApprovalStore for deterministic unit tests and local dev mode.
type InMemoryApprovalStore struct {
	mu       sync.RWMutex
	plans    map[string]*ChangePlan
	usedJTIs map[string]time.Time
	locks    map[string]BusinessObjectLock
	audits   []AuditRecord
	now      func() time.Time
}

// NewInMemoryApprovalStore creates an empty InMemoryApprovalStore.
func NewInMemoryApprovalStore() *InMemoryApprovalStore {
	return &InMemoryApprovalStore{
		plans:    make(map[string]*ChangePlan),
		usedJTIs: make(map[string]time.Time),
		locks:    make(map[string]BusinessObjectLock),
		audits:   make([]AuditRecord, 0),
		now:      time.Now,
	}
}

func (s *InMemoryApprovalStore) SavePlan(_ context.Context, plan *ChangePlan) error {
	if plan == nil || plan.ChangeID == "" {
		return fmt.Errorf("%w: change_id is required", ErrInvalidRequest)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plans[plan.ChangeID] = cloneChangePlan(plan)
	return nil
}

func (s *InMemoryApprovalStore) GetPlan(_ context.Context, changeID string) (*ChangePlan, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	plan, ok := s.plans[changeID]
	if !ok {
		return nil, ErrChangePlanNotFound
	}
	return cloneChangePlan(plan), nil
}

func (s *InMemoryApprovalStore) MarkDispatched(_ context.Context, changeID, decidedBy string) (*ChangePlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	plan, ok := s.plans[changeID]
	if !ok {
		return nil, ErrChangePlanNotFound
	}
	if plan.Dispatched {
		return nil, ErrAlreadyDispatched
	}
	if plan.Status != StatusPendingApproval {
		return nil, fmt.Errorf("%w: cannot dispatch plan in status %q", ErrInvalidStateTransition, plan.Status)
	}
	now := s.now().UTC()
	plan.Dispatched = true
	plan.DispatchedAt = &now
	plan.Status = StatusDispatching
	plan.DecidedBy = decidedBy
	plan.UpdatedAt = now
	return cloneChangePlan(plan), nil
}

func (s *InMemoryApprovalStore) ConsumeTokenJTI(_ context.Context, jti string, ttl time.Duration) error {
	if strings.TrimSpace(jti) == "" {
		return fmt.Errorf("%w: token jti is required for replay protection", ErrInvalidRequest)
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if exp, exists := s.usedJTIs[jti]; exists && now.Before(exp) {
		return ErrTokenAlreadyUsed
	}
	s.usedJTIs[jti] = now.Add(ttl)
	return nil
}

func (s *InMemoryApprovalStore) LockBusinessObject(_ context.Context, lock BusinessObjectLock) error {
	if strings.TrimSpace(lock.BusinessObjectKey) == "" {
		return fmt.Errorf("%w: business_object_key is required", ErrInvalidRequest)
	}
	if lock.LockedAt.IsZero() {
		lock.LockedAt = s.now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, exists := s.locks[lock.BusinessObjectKey]; exists && existing.ChangeID != lock.ChangeID {
		return fmt.Errorf("%w: locked by change %q", ErrBusinessObjectLocked, existing.ChangeID)
	}
	s.locks[lock.BusinessObjectKey] = lock
	return nil
}

func (s *InMemoryApprovalStore) GetBusinessObjectLock(_ context.Context, key string) (*BusinessObjectLock, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	lock, ok := s.locks[key]
	if !ok {
		return nil, nil
	}
	cp := lock
	return &cp, nil
}

func (s *InMemoryApprovalStore) UnlockBusinessObject(_ context.Context, key, lockToken string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, ok := s.locks[key]
	if !ok {
		return nil
	}
	if lockToken != "" && lock.LockToken != "" && lock.LockToken != lockToken {
		return fmt.Errorf("%w: lock token mismatch", ErrForbidden)
	}
	delete(s.locks, key)
	return nil
}

func (s *InMemoryApprovalStore) AppendAudit(_ context.Context, rec AuditRecord) error {
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = s.now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audits = append(s.audits, cloneAuditRecord(rec))
	return nil
}

func (s *InMemoryApprovalStore) ListAudit(_ context.Context, filter AuditFilter) ([]AuditRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AuditRecord, 0, len(s.audits))
	for i := len(s.audits) - 1; i >= 0; i-- {
		rec := s.audits[i]
		if filter.Namespace != "" && rec.Namespace != filter.Namespace {
			continue
		}
		if filter.CapabilityID != "" && rec.CapabilityID != filter.CapabilityID {
			continue
		}
		if filter.ChangeID != "" && rec.ChangeID != filter.ChangeID {
			continue
		}
		if filter.ActorID != "" && rec.ActorID != filter.ActorID {
			continue
		}
		if filter.TraceID != "" && rec.TraceID != filter.TraceID {
			continue
		}
		out = append(out, cloneAuditRecord(rec))
		if filter.Limit > 0 && len(out) >= filter.Limit {
			break
		}
	}
	return out, nil
}

func (s *InMemoryApprovalStore) ListPendingForApprover(_ context.Context, routes []string) ([]*ChangePlan, error) {
	now := s.now().UTC()
	routeSet := make(map[string]struct{}, len(routes))
	for _, r := range routes {
		if r = strings.TrimSpace(r); r != "" {
			routeSet[r] = struct{}{}
		}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*ChangePlan, 0)
	for _, plan := range s.plans {
		if plan.Status != StatusPendingApproval {
			continue
		}
		if !plan.ExpiresAt.IsZero() && now.After(plan.ExpiresAt) {
			continue
		}
		if len(routeSet) > 0 {
			if _, ok := routeSet[plan.ApproverRoute]; !ok {
				continue
			}
		}
		out = append(out, cloneChangePlan(plan))
	}
	sortPlansDesc(out)
	return out, nil
}

func (s *InMemoryApprovalStore) ListHistoryByActor(_ context.Context, actorID string, limit int) ([]*ChangePlan, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*ChangePlan, 0)
	for _, plan := range s.plans {
		if plan.ActorID == actorID {
			out = append(out, cloneChangePlan(plan))
		}
	}
	sortPlansDesc(out)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// PostgresRedisApprovalStore persists change plans, object locks, and immutable audit records in PostgreSQL,
// while coordinating single-use JTI replay protection and atomic Lua business_object_key lock release in Redis.
type PostgresRedisApprovalStore struct {
	pool          *pgxpool.Pool
	redis         redis.UniversalClient
	prefix        string
	releaseScript *redis.Script
}

// NewPostgresRedisApprovalStore constructs a production PG + Redis ApprovalStore.
func NewPostgresRedisApprovalStore(pool *pgxpool.Pool, redisClient redis.UniversalClient, prefix string) *PostgresRedisApprovalStore {
	if prefix == "" {
		prefix = "fde:approval"
	}
	return &PostgresRedisApprovalStore{
		pool:          pool,
		redis:         redisClient,
		prefix:        prefix,
		releaseScript: redis.NewScript(ReleaseLockLuaScript),
	}
}

func (s *PostgresRedisApprovalStore) jtiKey(jti string) string {
	return s.prefix + ":jti:" + jti
}

func (s *PostgresRedisApprovalStore) lockKey(businessObjectKey string) string {
	return s.prefix + ":lock:" + businessObjectKey
}

func (s *PostgresRedisApprovalStore) SavePlan(ctx context.Context, plan *ChangePlan) error {
	frozenJSON, err := json.Marshal(plan.FrozenSnapshot)
	if err != nil {
		return fmt.Errorf("approval: marshal frozen_snapshot: %w", err)
	}
	diffJSON, err := json.Marshal(plan.Diff)
	if err != nil {
		return fmt.Errorf("approval: marshal diff: %w", err)
	}
	var writeResJSON, readbackJSON []byte
	if plan.WriteResult != nil {
		writeResJSON, err = json.Marshal(plan.WriteResult)
		if err != nil {
			return fmt.Errorf("approval: marshal write_result: %w", err)
		}
	}
	if plan.Readback != nil {
		readbackJSON, err = json.Marshal(plan.Readback)
		if err != nil {
			return fmt.Errorf("approval: marshal readback: %w", err)
		}
	}

	const q = `
INSERT INTO change_plans (
	change_id, workspace_id, namespace, pack_id, pack_version, surface_id, surface_version,
	capability_id, actor_id, approver_route, site_id, business_object_key, idempotent,
	status, dispatched, dispatched_at, frozen_snapshot, diff, approval_url, trace_id,
	write_result, readback, decided_by, decision_reason, decided_at, created_at, updated_at, expires_at
) VALUES (
	$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28
)
ON CONFLICT (change_id) DO UPDATE SET
	status = EXCLUDED.status,
	dispatched = EXCLUDED.dispatched,
	dispatched_at = EXCLUDED.dispatched_at,
	write_result = EXCLUDED.write_result,
	readback = EXCLUDED.readback,
	decided_by = EXCLUDED.decided_by,
	decision_reason = EXCLUDED.decision_reason,
	decided_at = EXCLUDED.decided_at,
	updated_at = EXCLUDED.updated_at
`
	_, err = s.pool.Exec(ctx, q,
		plan.ChangeID, plan.WorkspaceID, plan.Namespace, plan.PackID, plan.PackVersion,
		plan.SurfaceID, plan.SurfaceVersion, plan.CapabilityID, plan.ActorID, plan.ApproverRoute,
		plan.SiteID, plan.BusinessObjectKey, plan.Idempotent, plan.Status, plan.Dispatched,
		plan.DispatchedAt, frozenJSON, diffJSON, plan.ApprovalURL, plan.TraceID,
		writeResJSON, readbackJSON, plan.DecidedBy, plan.DecisionReason, plan.DecidedAt,
		plan.CreatedAt, plan.UpdatedAt, plan.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("approval: pg save plan: %w", err)
	}
	return nil
}

func (s *PostgresRedisApprovalStore) GetPlan(ctx context.Context, changeID string) (*ChangePlan, error) {
	const q = `
SELECT change_id, workspace_id, namespace, pack_id, pack_version, surface_id, surface_version,
       capability_id, actor_id, approver_route, site_id, business_object_key, idempotent,
       status, dispatched, dispatched_at, frozen_snapshot, diff, approval_url, trace_id,
       write_result, readback, decided_by, decision_reason, decided_at, created_at, updated_at, expires_at
FROM change_plans WHERE change_id = $1
`
	row := s.pool.QueryRow(ctx, q, changeID)
	plan, err := scanChangePlan(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrChangePlanNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("approval: pg get plan: %w", err)
	}
	return plan, nil
}

func (s *PostgresRedisApprovalStore) MarkDispatched(ctx context.Context, changeID, decidedBy string) (*ChangePlan, error) {
	const q = `
UPDATE change_plans
SET dispatched = TRUE,
    dispatched_at = NOW(),
    status = 'dispatching',
    decided_by = $2,
    updated_at = NOW()
WHERE change_id = $1 AND dispatched = FALSE AND status = 'pending_approval'
RETURNING change_id, workspace_id, namespace, pack_id, pack_version, surface_id, surface_version,
          capability_id, actor_id, approver_route, site_id, business_object_key, idempotent,
          status, dispatched, dispatched_at, frozen_snapshot, diff, approval_url, trace_id,
          write_result, readback, decided_by, decision_reason, decided_at, created_at, updated_at, expires_at
`
	plan, err := scanChangePlan(s.pool.QueryRow(ctx, q, changeID, decidedBy))
	if errors.Is(err, pgx.ErrNoRows) {
		existing, gerr := s.GetPlan(ctx, changeID)
		if gerr != nil {
			return nil, gerr
		}
		if existing.Dispatched {
			return nil, ErrAlreadyDispatched
		}
		return nil, fmt.Errorf("%w: cannot dispatch plan in status %q", ErrInvalidStateTransition, existing.Status)
	}
	if err != nil {
		return nil, fmt.Errorf("approval: pg mark dispatched: %w", err)
	}
	return plan, nil
}

func (s *PostgresRedisApprovalStore) ConsumeTokenJTI(ctx context.Context, jti string, ttl time.Duration) error {
	if strings.TrimSpace(jti) == "" {
		return fmt.Errorf("%w: token jti is required", ErrInvalidRequest)
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	ok, err := s.redis.SetNX(ctx, s.jtiKey(jti), "1", ttl).Result()
	if err != nil {
		return fmt.Errorf("approval: redis consume jti: %w", err)
	}
	if !ok {
		return ErrTokenAlreadyUsed
	}
	return nil
}

func (s *PostgresRedisApprovalStore) LockBusinessObject(ctx context.Context, lock BusinessObjectLock) error {
	if strings.TrimSpace(lock.BusinessObjectKey) == "" {
		return fmt.Errorf("%w: business_object_key is required", ErrInvalidRequest)
	}
	if lock.LockedAt.IsZero() {
		lock.LockedAt = time.Now().UTC()
	}
	if s.redis != nil {
		ok, err := s.redis.SetNX(ctx, s.lockKey(lock.BusinessObjectKey), lock.LockToken, 0).Result()
		if err != nil {
			return fmt.Errorf("approval: redis acquire object lock: %w", err)
		}
		if !ok {
			return ErrBusinessObjectLocked
		}
	}
	const q = `
INSERT INTO business_object_locks (
	business_object_key, change_id, namespace, capability_id, reason, locked_by, locked_at, lock_token
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT (business_object_key) DO NOTHING
`
	tag, err := s.pool.Exec(ctx, q,
		lock.BusinessObjectKey, lock.ChangeID, lock.Namespace, lock.CapabilityID,
		lock.Reason, lock.LockedBy, lock.LockedAt, lock.LockToken,
	)
	if err != nil {
		if s.redis != nil {
			_, _ = s.releaseScript.Run(ctx, s.redis, []string{s.lockKey(lock.BusinessObjectKey)}, lock.LockToken).Result()
		}
		return fmt.Errorf("approval: pg lock business object: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrBusinessObjectLocked
	}
	return nil
}

func (s *PostgresRedisApprovalStore) GetBusinessObjectLock(ctx context.Context, key string) (*BusinessObjectLock, error) {
	const q = `
SELECT business_object_key, change_id, namespace, capability_id, reason, locked_by, locked_at, lock_token
FROM business_object_locks WHERE business_object_key = $1
`
	var lock BusinessObjectLock
	err := s.pool.QueryRow(ctx, q, key).Scan(
		&lock.BusinessObjectKey, &lock.ChangeID, &lock.Namespace, &lock.CapabilityID,
		&lock.Reason, &lock.LockedBy, &lock.LockedAt, &lock.LockToken,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("approval: pg get object lock: %w", err)
	}
	return &lock, nil
}

// UnlockBusinessObject releases the PostgreSQL lock row and atomically deletes the Redis lock key via Lua.
func (s *PostgresRedisApprovalStore) UnlockBusinessObject(ctx context.Context, key, lockToken string) error {
	if s.redis != nil {
		if _, err := s.releaseScript.Run(ctx, s.redis, []string{s.lockKey(key)}, lockToken).Result(); err != nil && !errors.Is(err, redis.Nil) {
			return fmt.Errorf("approval: redis lua unlock: %w", err)
		}
	}
	const q = `DELETE FROM business_object_locks WHERE business_object_key = $1 AND ($2 = '' OR lock_token = $2)`
	if _, err := s.pool.Exec(ctx, q, key, lockToken); err != nil {
		return fmt.Errorf("approval: pg unlock business object: %w", err)
	}
	return nil
}

func (s *PostgresRedisApprovalStore) AppendAudit(ctx context.Context, rec AuditRecord) error {
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	payloadJSON, err := json.Marshal(rec.SanitizedPayload)
	if err != nil {
		return fmt.Errorf("approval: marshal audit payload: %w", err)
	}
	const q = `
INSERT INTO audit_records (
	audit_id, created_at, trace_id, namespace, pack_id, pack_version, capability_id,
	change_id, workspace_id, actor_id, approver_id, action, outcome, business_object_key, sanitized_payload
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
`
	_, err = s.pool.Exec(ctx, q,
		rec.AuditID, rec.CreatedAt, rec.TraceID, rec.Namespace, rec.PackID, rec.PackVersion,
		rec.CapabilityID, rec.ChangeID, rec.WorkspaceID, rec.ActorID, rec.ApproverID,
		rec.Action, rec.Outcome, rec.BusinessObjectKey, payloadJSON,
	)
	if err != nil {
		return fmt.Errorf("approval: pg append audit: %w", err)
	}
	return nil
}

func (s *PostgresRedisApprovalStore) ListAudit(ctx context.Context, filter AuditFilter) ([]AuditRecord, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	const q = `
SELECT audit_id, created_at, trace_id, namespace, pack_id, pack_version, capability_id,
       change_id, workspace_id, actor_id, approver_id, action, outcome, business_object_key, sanitized_payload
FROM audit_records
WHERE ($1 = '' OR namespace = $1)
  AND ($2 = '' OR capability_id = $2)
  AND ($3 = '' OR change_id = $3)
  AND ($4 = '' OR actor_id = $4)
  AND ($5 = '' OR trace_id = $5)
ORDER BY created_at DESC
LIMIT $6
`
	rows, err := s.pool.Query(ctx, q, filter.Namespace, filter.CapabilityID, filter.ChangeID, filter.ActorID, filter.TraceID, limit)
	if err != nil {
		return nil, fmt.Errorf("approval: pg list audit: %w", err)
	}
	defer rows.Close()

	out := make([]AuditRecord, 0)
	for rows.Next() {
		var rec AuditRecord
		var payloadBytes []byte
		if err := rows.Scan(
			&rec.AuditID, &rec.CreatedAt, &rec.TraceID, &rec.Namespace, &rec.PackID, &rec.PackVersion,
			&rec.CapabilityID, &rec.ChangeID, &rec.WorkspaceID, &rec.ActorID, &rec.ApproverID,
			&rec.Action, &rec.Outcome, &rec.BusinessObjectKey, &payloadBytes,
		); err != nil {
			return nil, fmt.Errorf("approval: pg scan audit: %w", err)
		}
		if len(payloadBytes) > 0 {
			_ = json.Unmarshal(payloadBytes, &rec.SanitizedPayload)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *PostgresRedisApprovalStore) ListPendingForApprover(ctx context.Context, routes []string) ([]*ChangePlan, error) {
	const q = `
SELECT change_id, workspace_id, namespace, pack_id, pack_version, surface_id, surface_version,
       capability_id, actor_id, approver_route, site_id, business_object_key, idempotent,
       status, dispatched, dispatched_at, frozen_snapshot, diff, approval_url, trace_id,
       write_result, readback, decided_by, decision_reason, decided_at, created_at, updated_at, expires_at
FROM change_plans
WHERE status = 'pending_approval'
  AND expires_at > NOW()
  AND (cardinality($1::text[]) = 0 OR approver_route = ANY($1::text[]))
ORDER BY created_at DESC
`
	if routes == nil {
		routes = []string{}
	}
	rows, err := s.pool.Query(ctx, q, routes)
	if err != nil {
		return nil, fmt.Errorf("approval: pg list pending: %w", err)
	}
	defer rows.Close()

	out := make([]*ChangePlan, 0)
	for rows.Next() {
		p, err := scanChangePlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *PostgresRedisApprovalStore) ListHistoryByActor(ctx context.Context, actorID string, limit int) ([]*ChangePlan, error) {
	if limit <= 0 {
		limit = 50
	}
	const q = `
SELECT change_id, workspace_id, namespace, pack_id, pack_version, surface_id, surface_version,
       capability_id, actor_id, approver_route, site_id, business_object_key, idempotent,
       status, dispatched, dispatched_at, frozen_snapshot, diff, approval_url, trace_id,
       write_result, readback, decided_by, decision_reason, decided_at, created_at, updated_at, expires_at
FROM change_plans
WHERE actor_id = $1
ORDER BY created_at DESC
LIMIT $2
`
	rows, err := s.pool.Query(ctx, q, actorID, limit)
	if err != nil {
		return nil, fmt.Errorf("approval: pg list history: %w", err)
	}
	defer rows.Close()

	out := make([]*ChangePlan, 0)
	for rows.Next() {
		p, err := scanChangePlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanChangePlan(row rowScanner) (*ChangePlan, error) {
	var p ChangePlan
	var frozenBytes, diffBytes, writeResBytes, readbackBytes []byte
	err := row.Scan(
		&p.ChangeID, &p.WorkspaceID, &p.Namespace, &p.PackID, &p.PackVersion, &p.SurfaceID, &p.SurfaceVersion,
		&p.CapabilityID, &p.ActorID, &p.ApproverRoute, &p.SiteID, &p.BusinessObjectKey, &p.Idempotent,
		&p.Status, &p.Dispatched, &p.DispatchedAt, &frozenBytes, &diffBytes, &p.ApprovalURL, &p.TraceID,
		&writeResBytes, &readbackBytes, &p.DecidedBy, &p.DecisionReason, &p.DecidedAt, &p.CreatedAt, &p.UpdatedAt, &p.ExpiresAt,
	)
	if err != nil {
		return nil, err
	}
	if len(frozenBytes) > 0 {
		_ = json.Unmarshal(frozenBytes, &p.FrozenSnapshot)
	}
	if len(diffBytes) > 0 {
		_ = json.Unmarshal(diffBytes, &p.Diff)
	}
	if len(writeResBytes) > 0 {
		_ = json.Unmarshal(writeResBytes, &p.WriteResult)
	}
	if len(readbackBytes) > 0 {
		_ = json.Unmarshal(readbackBytes, &p.Readback)
	}
	return &p, nil
}

func sortPlansDesc(list []*ChangePlan) {
	sort.Slice(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.After(list[j].CreatedAt)
		}
		return list[i].ChangeID > list[j].ChangeID
	})
}

func cloneChangePlan(src *ChangePlan) *ChangePlan {
	if src == nil {
		return nil
	}
	cp := *src
	if src.DispatchedAt != nil {
		t := *src.DispatchedAt
		cp.DispatchedAt = &t
	}
	if src.DecidedAt != nil {
		t := *src.DecidedAt
		cp.DecidedAt = &t
	}
	cp.FrozenSnapshot = deepCopyMap(src.FrozenSnapshot)
	cp.Diff = deepCopyMap(src.Diff)
	cp.WriteResult = deepCopyMap(src.WriteResult)
	cp.Readback = deepCopyMap(src.Readback)
	return &cp
}

func cloneAuditRecord(src AuditRecord) AuditRecord {
	cp := src
	cp.SanitizedPayload = deepCopyMap(src.SanitizedPayload)
	return cp
}

func deepCopyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCopyValue(v)
	}
	return out
}

func deepCopyValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return deepCopyMap(typed)
	case map[string]string:
		out := make(map[string]string, len(typed))
		for k, val := range typed {
			out[k] = val
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(typed))
		for i, elem := range typed {
			out[i] = deepCopyMap(elem)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = deepCopyValue(elem)
		}
		return out
	case []string:
		out := make([]string, len(typed))
		copy(out, typed)
		return out
	default:
		return v
	}
}
