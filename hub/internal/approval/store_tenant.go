package approval

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

var (
	ErrCAPPlanNotFound      = errors.New("CAP_PLAN_NOT_FOUND")
	ErrCAPObjectLocked      = errors.New("BUSINESS_OBJECT_LOCKED")
	ErrCAPTokenReplayed     = errors.New("TOKEN_REPLAYED")
	ErrCAPTokenExpired      = errors.New("TOKEN_EXPIRED")
	ErrCAPTokenRevoked      = errors.New("TOKEN_REVOKED")
	ErrCAPChangeIDMismatch  = errors.New("CHANGE_ID_MISMATCH")
	ErrCAPPermissionDenied  = errors.New("PERMISSION_DENIED")
	ErrCAPCapabilityStale   = errors.New("PLAN_CAPABILITY_STALE")
	ErrCAPDigestMismatch    = errors.New("DIGEST_MISMATCH")
	ErrCAPSnapshotStale     = errors.New("SNAPSHOT_STALE")
	ErrCAPGuardrailViolated = errors.New("GUARDRAIL_VIOLATION")
	ErrCAPInvalidRevision   = errors.New("INVALID_REVISION_FIELD")
	ErrCAPInvalidStatus     = errors.New("INVALID_PLAN_STATUS")
)

// CAPv1Plan represents the canonical ApprovalPlan entity mapped to PG `change_plans` (data-model.md §2.6).
type CAPv1Plan struct {
	Protocol            string                  `json:"protocol"`
	ChangeID            string                  `json:"change_id"`
	TenantID            string                  `json:"tenant_id"`
	Env                 string                  `json:"env"`
	Kind                string                  `json:"kind"`
	Status              string                  `json:"status"`
	Target              map[string]any          `json:"target"`
	Before              map[string]any          `json:"before"`
	Proposed            map[string]any          `json:"proposed"`
	Diff                []map[string]any        `json:"diff"`
	SnapshotHash        string                  `json:"snapshot_hash"`
	Warnings            []string                `json:"warnings"`
	Steps               []string                `json:"steps"`
	ExpiresAt           string                  `json:"expires_at"`
	ApprovalURL         string                  `json:"approval_url"`
	Review              pack.ApprovalReviewSpec `json:"review"`
	RevisionCount       int                     `json:"revision_count"`
	BoundPackDigest     string                  `json:"bound_pack_digest"`
	BoundSpecHash       string                  `json:"bound_spec_hash"`
	BusinessObjectKey   string                  `json:"business_object_key"`
	RequiredPermissions []string                `json:"required_permissions,omitempty"`
	GuardrailExprs      []string                `json:"guardrail_exprs,omitempty"`
	Readback            map[string]any          `json:"readback,omitempty"`
	ReadbackError       string                  `json:"readback_error,omitempty"`
}

// TenantApprovalStore enforces strict (tenant_id, env) partitioning for CAP v1 plans, locks, and JTI replay defense.
type TenantApprovalStore interface {
	PutPlan(ctx context.Context, scope auth.TenantEnvScope, plan *CAPv1Plan) error
	GetPlan(ctx context.Context, scope auth.TenantEnvScope, changeID string) (*CAPv1Plan, error)
	AcquireObjectLock(ctx context.Context, scope auth.TenantEnvScope, objectKey, changeID string) error
	ReleaseObjectLock(ctx context.Context, scope auth.TenantEnvScope, objectKey, changeID string) error
	IsObjectLocked(ctx context.Context, scope auth.TenantEnvScope, objectKey string) (string, bool)
	ConsumeJTI(ctx context.Context, scope auth.TenantEnvScope, jti string, ttl time.Duration) error
}

// MemoryTenantApprovalStore is the unit-test implementation partitioned strictly by (tenant_id, env).
type MemoryTenantApprovalStore struct {
	mu      sync.Mutex
	plans   map[string]*CAPv1Plan
	locks   map[string]string
	usedJTI map[string]time.Time
}

func NewMemoryTenantApprovalStore() *MemoryTenantApprovalStore {
	return &MemoryTenantApprovalStore{
		plans:   make(map[string]*CAPv1Plan),
		locks:   make(map[string]string),
		usedJTI: make(map[string]time.Time),
	}
}

func planPartitionKey(scope auth.TenantEnvScope, changeID string) string {
	return scope.BucketKey() + "::" + changeID
}

func clonePlan(p *CAPv1Plan) *CAPv1Plan {
	if p == nil {
		return nil
	}
	cp := *p
	if p.Target != nil {
		cp.Target = make(map[string]any, len(p.Target))
		for k, v := range p.Target {
			cp.Target[k] = v
		}
	}
	if p.Before != nil {
		cp.Before = make(map[string]any, len(p.Before))
		for k, v := range p.Before {
			cp.Before[k] = v
		}
	}
	if p.Proposed != nil {
		cp.Proposed = make(map[string]any, len(p.Proposed))
		for k, v := range p.Proposed {
			cp.Proposed[k] = v
		}
	}
	cp.Review.Highlights = append([]pack.ApprovalHighlight(nil), p.Review.Highlights...)
	cp.Review.EditableFields = append([]pack.ApprovalEditableField(nil), p.Review.EditableFields...)
	cp.Warnings = append([]string(nil), p.Warnings...)
	cp.Steps = append([]string(nil), p.Steps...)
	cp.RequiredPermissions = append([]string(nil), p.RequiredPermissions...)
	cp.GuardrailExprs = append([]string(nil), p.GuardrailExprs...)
	if p.Readback != nil {
		cp.Readback = make(map[string]any, len(p.Readback))
		for k, v := range p.Readback {
			cp.Readback[k] = v
		}
	}
	return &cp
}

func (s *MemoryTenantApprovalStore) PutPlan(_ context.Context, scope auth.TenantEnvScope, plan *CAPv1Plan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := clonePlan(plan)
	cp.TenantID = scope.TenantID
	cp.Env = scope.Env
	s.plans[planPartitionKey(scope, plan.ChangeID)] = cp
	return nil
}

func (s *MemoryTenantApprovalStore) GetPlan(_ context.Context, scope auth.TenantEnvScope, changeID string) (*CAPv1Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.plans[planPartitionKey(scope, changeID)]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrCAPPlanNotFound, changeID)
	}
	return clonePlan(p), nil
}

func (s *MemoryTenantApprovalStore) AcquireObjectLock(_ context.Context, scope auth.TenantEnvScope, objectKey, changeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := scope.ScopedLockKey(objectKey)
	if holder, exists := s.locks[k]; exists && holder != changeID {
		return fmt.Errorf("%w: %s held by %s", ErrCAPObjectLocked, objectKey, holder)
	}
	s.locks[k] = changeID
	return nil
}

func (s *MemoryTenantApprovalStore) ReleaseObjectLock(_ context.Context, scope auth.TenantEnvScope, objectKey, changeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := scope.ScopedLockKey(objectKey)
	if holder, exists := s.locks[k]; exists && (changeID == "" || holder == changeID) {
		delete(s.locks, k)
	}
	return nil
}

func (s *MemoryTenantApprovalStore) IsObjectLocked(_ context.Context, scope auth.TenantEnvScope, objectKey string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	holder, ok := s.locks[scope.ScopedLockKey(objectKey)]
	return holder, ok
}

func (s *MemoryTenantApprovalStore) ConsumeJTI(_ context.Context, scope auth.TenantEnvScope, jti string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scope.RedisKey("jti", jti)
	now := time.Now()
	if exp, exists := s.usedJTI[key]; exists && now.Before(exp) {
		return fmt.Errorf("%w: jti %q already consumed", ErrCAPTokenReplayed, jti)
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	s.usedJTI[key] = now.Add(ttl)
	return nil
}
