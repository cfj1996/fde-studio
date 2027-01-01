package bizruntime

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

type approvalKey struct{ tenantID, approvalID string }
type approvalJTIKey struct{ tenantID, jti string }

// ApprovalPlanStore persists CAP v1.5 multi-actor approval plans with atomic CAS transitions
// and tenant-scoped single-use JTI anti-replay enforcement.
type ApprovalPlanStore interface {
	CreateApprovalPlan(ctx context.Context, plan ApprovalPlan) error
	GetApprovalPlan(ctx context.Context, tenantID, approvalID string) (*ApprovalPlan, error)
	ListApprovalPlans(ctx context.Context, tenantID, userID, role, status string) ([]ApprovalPlan, ApprovalCounts, error)
	CompareAndSwapApproval(ctx context.Context, tenantID, approvalID string, expectedStatus ApprovalStatus, next ApprovalPlan) error
	IsApprovalJTIUsed(ctx context.Context, tenantID, jti string) (bool, error)
}

var _ ApprovalPlanStore = (*MemoryStore)(nil)

func (m *MemoryStore) ensureApprovalMapsLocked() {
	if m.approvalPlans == nil {
		m.approvalPlans = make(map[approvalKey]ApprovalPlan)
	}
	if m.approvalJTIs == nil {
		m.approvalJTIs = make(map[approvalJTIKey]struct{})
	}
}

// CreateApprovalPlan inserts a new staged approval plan.
func (m *MemoryStore) CreateApprovalPlan(_ context.Context, plan ApprovalPlan) error {
	if anyBlank(plan.TenantID, plan.ApprovalID, plan.PackID, plan.DraftID, plan.OperationID, plan.InitiatorUserID) {
		return fmt.Errorf("%w: missing required approval plan fields", ErrInvalidInput)
	}
	if !isValidApprovalStatus(plan.Status) {
		return fmt.Errorf("%w: invalid approval status %q", ErrInvalidInput, plan.Status)
	}
	cp, err := jsonClone(plan)
	if err != nil {
		return err
	}
	cp.CreatedAt = nowOrUTC(cp.CreatedAt)
	cp.UpdatedAt = nowOrUTC(cp.UpdatedAt)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureApprovalMapsLocked()
	key := approvalKey{cp.TenantID, cp.ApprovalID}
	if _, exists := m.approvalPlans[key]; exists {
		return fmt.Errorf("%w: approval_id %q already exists", ErrApprovalInvalidState, cp.ApprovalID)
	}
	if jti := strings.TrimSpace(cp.UsedJTI); jti != "" {
		jk := approvalJTIKey{cp.TenantID, jti}
		if _, dup := m.approvalJTIs[jk]; dup {
			return ErrApprovalReplay
		}
		m.approvalJTIs[jk] = struct{}{}
	}
	m.approvalPlans[key] = cp
	return nil
}

// GetApprovalPlan fetches one approval plan by tenantID and approvalID.
func (m *MemoryStore) GetApprovalPlan(_ context.Context, tenantID, approvalID string) (*ApprovalPlan, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.approvalPlans == nil {
		return nil, ErrNotFound
	}
	plan, ok := m.approvalPlans[approvalKey{tenantID, approvalID}]
	if !ok {
		return nil, ErrNotFound
	}
	return clonePtr(plan)
}

// ListApprovalPlans returns tenant-isolated approval plans filtered by role (approver|initiator|all) and optional status.
func (m *MemoryStore) ListApprovalPlans(_ context.Context, tenantID, userID, role, status string) ([]ApprovalPlan, ApprovalCounts, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var counts ApprovalCounts
	out := make([]ApprovalPlan, 0)
	normRole := strings.ToLower(strings.TrimSpace(role))
	normStatus := strings.ToLower(strings.TrimSpace(status))
	for _, plan := range m.approvalPlans {
		if plan.TenantID != tenantID {
			continue
		}
		if !matchesApprovalRole(plan, userID, normRole) {
			continue
		}
		accumulateApprovalCounts(&counts, plan.Status)
		if normStatus != "" && string(plan.Status) != normStatus {
			continue
		}
		cp, err := jsonClone(plan)
		if err != nil {
			return nil, ApprovalCounts{}, err
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ApprovalID > out[j].ApprovalID
	})
	return out, counts, nil
}

// CompareAndSwapApproval atomically updates an approval plan only if its current status matches expectedStatus.
func (m *MemoryStore) CompareAndSwapApproval(_ context.Context, tenantID, approvalID string, expectedStatus ApprovalStatus, next ApprovalPlan) error {
	if !isValidApprovalStatus(next.Status) {
		return fmt.Errorf("%w: invalid approval status %q", ErrInvalidInput, next.Status)
	}
	cp, err := jsonClone(next)
	if err != nil {
		return err
	}
	cp.UpdatedAt = nowOrUTC(cp.UpdatedAt)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureApprovalMapsLocked()
	key := approvalKey{tenantID, approvalID}
	cur, ok := m.approvalPlans[key]
	if !ok {
		return ErrNotFound
	}
	if cur.Status != expectedStatus {
		return fmt.Errorf("%w: expected status %q, current %q", ErrApprovalInvalidState, expectedStatus, cur.Status)
	}
	newJTI := strings.TrimSpace(cp.UsedJTI)
	oldJTI := strings.TrimSpace(cur.UsedJTI)
	if newJTI != "" && newJTI != oldJTI {
		jk := approvalJTIKey{tenantID, newJTI}
		if _, dup := m.approvalJTIs[jk]; dup {
			return ErrApprovalReplay
		}
		m.approvalJTIs[jk] = struct{}{}
	}
	m.approvalPlans[key] = cp
	return nil
}

// IsApprovalJTIUsed checks whether jti has already been recorded for tenantID.
func (m *MemoryStore) IsApprovalJTIUsed(_ context.Context, tenantID, jti string) (bool, error) {
	trimmed := strings.TrimSpace(jti)
	if trimmed == "" {
		return false, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.approvalJTIs == nil {
		return false, nil
	}
	_, used := m.approvalJTIs[approvalJTIKey{tenantID, trimmed}]
	return used, nil
}

func matchesApprovalRole(plan ApprovalPlan, userID, role string) bool {
	isInitiator := plan.InitiatorUserID == userID
	isApprover := sliceContainsString(plan.ApproverRoute, userID) && !isInitiator
	switch role {
	case "approver":
		return isApprover
	case "initiator":
		return isInitiator
	default:
		return isInitiator || isApprover
	}
}

func accumulateApprovalCounts(c *ApprovalCounts, st ApprovalStatus) {
	switch st {
	case ApprovalStatusPending:
		c.PendingApproval++
	case ApprovalStatusOAuthPending:
		c.OAuthPending++
	case ApprovalStatusManualReview:
		c.ManualReview++
	}
}
