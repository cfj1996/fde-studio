package bizruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var _ ApprovalPlanStore = (*PostgresStore)(nil)

// CreateApprovalPlan inserts a staged approval plan into biz_approval_plans.
func (s *PostgresStore) CreateApprovalPlan(ctx context.Context, plan ApprovalPlan) error {
	if anyBlank(plan.TenantID, plan.ApprovalID, plan.PackID, plan.DraftID, plan.OperationID, plan.InitiatorUserID) {
		return fmt.Errorf("%w: missing required approval plan fields", ErrInvalidInput)
	}
	if !isValidApprovalStatus(plan.Status) {
		return fmt.Errorf("%w: invalid approval status %q", ErrInvalidInput, plan.Status)
	}
	routeJSON, beforeJSON, proposedJSON, diffJSON, editableJSON, readbackJSON, err := marshalApprovalPlanJSON(plan)
	if err != nil {
		return err
	}
	createdAt := nowOrUTC(plan.CreatedAt)
	updatedAt := nowOrUTC(plan.UpdatedAt)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO biz_approval_plans (
			approval_id, tenant_id, env, pack_id, pack_version, pack_digest,
			session_id, draft_id, draft_revision, operation_id, initiator_user_id,
			approver_route, status, plan_digest, before_json, proposed_json, diff_json,
			editable_fields_json, decided_by, decision_reason, audit_id, readback_json,
			policy_epoch, used_jti, created_at, updated_at, expires_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11,
			$12::jsonb, $13, $14, $15::jsonb, $16::jsonb, $17::jsonb,
			$18::jsonb, $19, $20, $21, $22::jsonb,
			$23, $24, $25, $26, $27
		)
	`, plan.ApprovalID, plan.TenantID, defaultEnv(plan.Env), plan.PackID, plan.PackVersion, plan.PackDigest,
		plan.SessionID, plan.DraftID, plan.DraftRevision, plan.OperationID, plan.InitiatorUserID,
		routeJSON, string(plan.Status), plan.PlanDigest, beforeJSON, proposedJSON, diffJSON,
		editableJSON, plan.DecidedBy, plan.DecisionReason, plan.AuditID, readbackJSON,
		plan.PolicyEpoch, strings.TrimSpace(plan.UsedJTI), createdAt, updatedAt, plan.ExpiresAt.UTC())
	if err != nil {
		return mapPGApprovalWriteError(err)
	}
	return nil
}

// GetApprovalPlan loads one tenant-scoped approval plan from biz_approval_plans.
func (s *PostgresStore) GetApprovalPlan(ctx context.Context, tenantID, approvalID string) (*ApprovalPlan, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT approval_id, tenant_id, env, pack_id, pack_version, pack_digest,
		       session_id, draft_id, draft_revision, operation_id, initiator_user_id,
		       approver_route, status, plan_digest, before_json, proposed_json, diff_json,
		       editable_fields_json, decided_by, decision_reason, audit_id, readback_json,
		       policy_epoch, used_jti, created_at, updated_at, expires_at
		  FROM biz_approval_plans
		 WHERE tenant_id = $1 AND approval_id = $2
	`, tenantID, approvalID)
	plan, err := scanApprovalPlan(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("bizruntime: get biz_approval_plans: %w", err)
	}
	return &plan, nil
}

// ListApprovalPlans queries tenant-isolated approval plans visible to userID filtered by role and status.
func (s *PostgresStore) ListApprovalPlans(ctx context.Context, tenantID, userID, role, status string) ([]ApprovalPlan, ApprovalCounts, error) {
	normRole := strings.ToLower(strings.TrimSpace(role))
	normStatus := strings.ToLower(strings.TrimSpace(status))
	userJSON, err := json.Marshal([]string{userID})
	if err != nil {
		return nil, ApprovalCounts{}, err
	}

	var roleClause string
	switch normRole {
	case "approver":
		roleClause = `approver_route @> $2::jsonb AND initiator_user_id <> $3`
	case "initiator":
		roleClause = `initiator_user_id = $3`
	default:
		roleClause = `(initiator_user_id = $3 OR approver_route @> $2::jsonb)`
	}

	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT approval_id, tenant_id, env, pack_id, pack_version, pack_digest,
		       session_id, draft_id, draft_revision, operation_id, initiator_user_id,
		       approver_route, status, plan_digest, before_json, proposed_json, diff_json,
		       editable_fields_json, decided_by, decision_reason, audit_id, readback_json,
		       policy_epoch, used_jti, created_at, updated_at, expires_at
		  FROM biz_approval_plans
		 WHERE tenant_id = $1 AND %s
		 ORDER BY created_at DESC, approval_id DESC
		 LIMIT 200
	`, roleClause), tenantID, string(userJSON), userID)
	if err != nil {
		return nil, ApprovalCounts{}, fmt.Errorf("bizruntime: list biz_approval_plans: %w", err)
	}
	defer rows.Close()

	var counts ApprovalCounts
	out := make([]ApprovalPlan, 0)
	for rows.Next() {
		plan, scanErr := scanApprovalPlan(rows)
		if scanErr != nil {
			return nil, ApprovalCounts{}, fmt.Errorf("bizruntime: scan biz_approval_plans: %w", scanErr)
		}
		accumulateApprovalCounts(&counts, plan.Status)
		if normStatus != "" && string(plan.Status) != normStatus {
			continue
		}
		out = append(out, plan)
	}
	return out, counts, rows.Err()
}

// CompareAndSwapApproval atomically updates biz_approval_plans when current status matches expectedStatus.
func (s *PostgresStore) CompareAndSwapApproval(ctx context.Context, tenantID, approvalID string, expectedStatus ApprovalStatus, next ApprovalPlan) error {
	if !isValidApprovalStatus(next.Status) {
		return fmt.Errorf("%w: invalid approval status %q", ErrInvalidInput, next.Status)
	}
	routeJSON, beforeJSON, proposedJSON, diffJSON, editableJSON, readbackJSON, err := marshalApprovalPlanJSON(next)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE biz_approval_plans
		   SET draft_revision = $4,
		       approver_route = $5::jsonb,
		       status = $6,
		       plan_digest = $7,
		       before_json = $8::jsonb,
		       proposed_json = $9::jsonb,
		       diff_json = $10::jsonb,
		       editable_fields_json = $11::jsonb,
		       decided_by = $12,
		       decision_reason = $13,
		       audit_id = $14,
		       readback_json = $15::jsonb,
		       policy_epoch = $16,
		       used_jti = $17,
		       updated_at = $18
		 WHERE tenant_id = $1 AND approval_id = $2 AND status = $3
	`, tenantID, approvalID, string(expectedStatus),
		next.DraftRevision, routeJSON, string(next.Status), next.PlanDigest,
		beforeJSON, proposedJSON, diffJSON, editableJSON,
		next.DecidedBy, next.DecisionReason, next.AuditID, readbackJSON,
		next.PolicyEpoch, strings.TrimSpace(next.UsedJTI), nowOrUTC(next.UpdatedAt))
	if err != nil {
		return mapPGApprovalWriteError(err)
	}
	if tag.RowsAffected() == 0 {
		if _, getErr := s.GetApprovalPlan(ctx, tenantID, approvalID); errors.Is(getErr, ErrNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("%w: expected status %q", ErrApprovalInvalidState, expectedStatus)
	}
	return nil
}

// IsApprovalJTIUsed returns true if jti has already been consumed within tenantID.
func (s *PostgresStore) IsApprovalJTIUsed(ctx context.Context, tenantID, jti string) (bool, error) {
	trimmed := strings.TrimSpace(jti)
	if trimmed == "" {
		return false, nil
	}
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM biz_approval_plans
			 WHERE tenant_id = $1 AND used_jti = $2
		)
	`, tenantID, trimmed).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("bizruntime: check approval jti: %w", err)
	}
	return exists, nil
}

func marshalApprovalPlanJSON(p ApprovalPlan) (routeJSON, beforeJSON, proposedJSON, diffJSON, editableJSON string, readbackJSON *string, err error) {
	route := p.ApproverRoute
	if route == nil {
		route = []string{}
	}
	b, err := json.Marshal(route)
	if err != nil {
		return "", "", "", "", "", nil, err
	}
	routeJSON = string(b)

	before := p.Before
	if before == nil {
		before = map[string]any{}
	}
	if b, err = json.Marshal(before); err != nil {
		return "", "", "", "", "", nil, err
	}
	beforeJSON = string(b)

	proposed := p.Proposed
	if proposed == nil {
		proposed = map[string]any{}
	}
	if b, err = json.Marshal(proposed); err != nil {
		return "", "", "", "", "", nil, err
	}
	proposedJSON = string(b)

	diff := p.Diff
	if diff == nil {
		diff = nil
	}
	if b, err = json.Marshal(diff); err != nil {
		return "", "", "", "", "", nil, err
	}
	if string(b) == "null" {
		diffJSON = "[]"
	} else {
		diffJSON = string(b)
	}

	editable := p.EditableFields
	if editable == nil {
		editable = []string{}
	}
	if b, err = json.Marshal(editable); err != nil {
		return "", "", "", "", "", nil, err
	}
	editableJSON = string(b)

	if p.Readback != nil {
		if b, err = json.Marshal(p.Readback); err != nil {
			return "", "", "", "", "", nil, err
		}
		s := string(b)
		readbackJSON = &s
	}
	return routeJSON, beforeJSON, proposedJSON, diffJSON, editableJSON, readbackJSON, nil
}

func scanApprovalPlan(row pgRowScanner) (ApprovalPlan, error) {
	var p ApprovalPlan
	var status string
	var routeRaw, beforeRaw, proposedRaw, diffRaw, editableRaw, readbackRaw []byte
	if err := row.Scan(
		&p.ApprovalID, &p.TenantID, &p.Env, &p.PackID, &p.PackVersion, &p.PackDigest,
		&p.SessionID, &p.DraftID, &p.DraftRevision, &p.OperationID, &p.InitiatorUserID,
		&routeRaw, &status, &p.PlanDigest, &beforeRaw, &proposedRaw, &diffRaw,
		&editableRaw, &p.DecidedBy, &p.DecisionReason, &p.AuditID, &readbackRaw,
		&p.PolicyEpoch, &p.UsedJTI, &p.CreatedAt, &p.UpdatedAt, &p.ExpiresAt,
	); err != nil {
		return ApprovalPlan{}, err
	}
	p.Status = ApprovalStatus(status)
	_ = json.Unmarshal(routeRaw, &p.ApproverRoute)
	_ = json.Unmarshal(beforeRaw, &p.Before)
	_ = json.Unmarshal(proposedRaw, &p.Proposed)
	_ = json.Unmarshal(diffRaw, &p.Diff)
	_ = json.Unmarshal(editableRaw, &p.EditableFields)
	if len(readbackRaw) > 0 {
		var rb any
		if json.Unmarshal(readbackRaw, &rb) == nil {
			p.Readback = rb
		}
	}
	return p, nil
}

func mapPGApprovalWriteError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		if strings.Contains(pgErr.ConstraintName, "used_jti") {
			return ErrApprovalReplay
		}
		return fmt.Errorf("%w: %s", ErrApprovalInvalidState, pgErr.Message)
	}
	return fmt.Errorf("bizruntime: write biz_approval_plans: %w", err)
}

func defaultEnv(env string) string {
	if trimmed := strings.TrimSpace(env); trimmed != "" {
		return trimmed
	}
	return "prod"
}
