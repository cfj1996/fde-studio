package bizruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/jackc/pgx/v5"
)

// --- OAuthStore ---

func (s *PostgresStore) SaveOAuthState(ctx context.Context, st OAuthStateRecord) error {
	if strings.TrimSpace(st.StateHash) == "" {
		return fmt.Errorf("%w: state_hash is required", ErrInvalidInput)
	}
	verifierJSON, err := json.Marshal(st.CodeVerifierEnv)
	if err != nil {
		return fmt.Errorf("bizruntime: marshal code_verifier_env: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO biz_oauth_states (
			state_hash, tenant_id, fde_user_id, pack_id, code_verifier_env,
			redirect_uri, issuer, resource, expires_at, consumed_at
		) VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8, $9, $10)
		ON CONFLICT (state_hash) DO NOTHING`,
		st.StateHash, st.TenantID, st.FDEUserID, st.PackID, string(verifierJSON),
		st.RedirectURI, st.Issuer, st.Resource, st.ExpiresAt.UTC(), st.ConsumedAt)
	if err != nil {
		return fmt.Errorf("bizruntime: insert biz_oauth_states: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: duplicate state_hash", ErrInvalidInput)
	}
	return nil
}

func (s *PostgresStore) ConsumeOAuthState(ctx context.Context, stateHash string, now time.Time) (*OAuthStateRecord, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	row := s.pool.QueryRow(ctx, `
		UPDATE biz_oauth_states
		   SET consumed_at = $2
		 WHERE state_hash = $1 AND consumed_at IS NULL AND expires_at > $2
		RETURNING state_hash, tenant_id, fde_user_id, pack_id, code_verifier_env,
		          redirect_uri, issuer, resource, expires_at, consumed_at`,
		stateHash, now.UTC())
	st, err := scanOAuthState(row)
	if err == nil {
		return &st, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("bizruntime: consume biz_oauth_states: %w", err)
	}
	return nil, s.classifyUnconsumedStateError(ctx, stateHash, now.UTC())
}

func (s *PostgresStore) classifyUnconsumedStateError(ctx context.Context, stateHash string, now time.Time) error {
	var expiresAt time.Time
	var consumedAt *time.Time
	err := s.pool.QueryRow(ctx,
		`SELECT expires_at, consumed_at FROM biz_oauth_states WHERE state_hash = $1`, stateHash,
	).Scan(&expiresAt, &consumedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("bizruntime: inspect biz_oauth_states: %w", err)
	}
	if consumedAt != nil {
		return ErrStateConsumed
	}
	if !now.Before(expiresAt) {
		return ErrStateExpired
	}
	return ErrStateConsumed
}

func scanOAuthState(sc pgRowScanner) (OAuthStateRecord, error) {
	var st OAuthStateRecord
	var verifierRaw []byte
	err := sc.Scan(
		&st.StateHash, &st.TenantID, &st.FDEUserID, &st.PackID, &verifierRaw,
		&st.RedirectURI, &st.Issuer, &st.Resource, &st.ExpiresAt, &st.ConsumedAt,
	)
	if err != nil {
		return OAuthStateRecord{}, err
	}
	if len(verifierRaw) > 0 {
		if err := json.Unmarshal(verifierRaw, &st.CodeVerifierEnv); err != nil {
			return OAuthStateRecord{}, err
		}
	}
	return st, nil
}

func (s *PostgresStore) GetBinding(ctx context.Context, tenantID, fdeUserID, packID string) (*EmployeeOAuthBinding, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT tenant_id, fde_user_id, pack_id, upstream_user_id, issuer, resource,
		       access_token_env, refresh_token_env, expires_at, status, updated_at
		  FROM biz_employee_oauth_bindings
		 WHERE tenant_id = $1 AND fde_user_id = $2 AND pack_id = $3`,
		tenantID, fdeUserID, packID)
	b, err := scanBinding(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("bizruntime: get biz_employee_oauth_bindings: %w", err)
	}
	return &b, nil
}

func (s *PostgresStore) SaveBinding(ctx context.Context, b EmployeeOAuthBinding) error {
	if strings.TrimSpace(b.TenantID) == "" || strings.TrimSpace(b.FDEUserID) == "" || strings.TrimSpace(b.PackID) == "" {
		return fmt.Errorf("%w: tenant_id, fde_user_id, and pack_id are required", ErrInvalidInput)
	}
	if b.Status == "" {
		b.Status = BindingStatusActive
	}
	if b.UpdatedAt.IsZero() {
		b.UpdatedAt = time.Now().UTC()
	}
	accessParam, err := marshalNullableEnvelope(b.AccessTokenEnv)
	if err != nil {
		return fmt.Errorf("bizruntime: marshal access_token_env: %w", err)
	}
	refreshParam, err := marshalNullableEnvelope(b.RefreshTokenEnv)
	if err != nil {
		return fmt.Errorf("bizruntime: marshal refresh_token_env: %w", err)
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO biz_employee_oauth_bindings (
			tenant_id, fde_user_id, pack_id, upstream_user_id, issuer, resource,
			access_token_env, refresh_token_env, expires_at, status, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8::jsonb, $9, $10, $11)
		ON CONFLICT (tenant_id, fde_user_id, pack_id) DO UPDATE SET
			upstream_user_id = EXCLUDED.upstream_user_id, issuer = EXCLUDED.issuer,
			resource = EXCLUDED.resource, access_token_env = EXCLUDED.access_token_env,
			refresh_token_env = EXCLUDED.refresh_token_env, expires_at = EXCLUDED.expires_at,
			status = EXCLUDED.status, updated_at = EXCLUDED.updated_at`,
		b.TenantID, b.FDEUserID, b.PackID, b.UpstreamUserID, b.Issuer, b.Resource,
		accessParam, refreshParam, b.ExpiresAt.UTC(), b.Status, b.UpdatedAt.UTC())
	if err != nil {
		return fmt.Errorf("bizruntime: upsert biz_employee_oauth_bindings: %w", err)
	}
	return nil
}

func (s *PostgresStore) RevokeBinding(ctx context.Context, tenantID, fdeUserID, packID string, updatedAt time.Time) error {
	return s.MarkBindingStatus(ctx, tenantID, fdeUserID, packID, BindingStatusRevoked, updatedAt)
}

func (s *PostgresStore) MarkBindingStatus(ctx context.Context, tenantID, fdeUserID, packID, status string, updatedAt time.Time) error {
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	query := `UPDATE biz_employee_oauth_bindings SET status = $4, updated_at = $5
		 WHERE tenant_id = $1 AND fde_user_id = $2 AND pack_id = $3`
	if status == BindingStatusRevoked {
		query = `UPDATE biz_employee_oauth_bindings
			 SET status = $4, access_token_env = NULL, refresh_token_env = NULL, updated_at = $5
			 WHERE tenant_id = $1 AND fde_user_id = $2 AND pack_id = $3`
	}
	tag, err := s.pool.Exec(ctx, query, tenantID, fdeUserID, packID, status, updatedAt.UTC())
	if err != nil {
		return fmt.Errorf("bizruntime: update binding status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) ListBindingsByUser(ctx context.Context, tenantID, fdeUserID string) ([]EmployeeOAuthBinding, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, fde_user_id, pack_id, upstream_user_id, issuer, resource,
		       access_token_env, refresh_token_env, expires_at, status, updated_at
		  FROM biz_employee_oauth_bindings
		 WHERE tenant_id = $1 AND fde_user_id = $2 ORDER BY pack_id ASC`,
		tenantID, fdeUserID)
	if err != nil {
		return nil, fmt.Errorf("bizruntime: list biz_employee_oauth_bindings: %w", err)
	}
	defer rows.Close()
	out := make([]EmployeeOAuthBinding, 0)
	for rows.Next() {
		b, err := scanBinding(rows)
		if err != nil {
			return nil, fmt.Errorf("bizruntime: scan biz_employee_oauth_bindings: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func scanBinding(sc pgRowScanner) (EmployeeOAuthBinding, error) {
	var b EmployeeOAuthBinding
	var accessRaw, refreshRaw []byte
	err := sc.Scan(
		&b.TenantID, &b.FDEUserID, &b.PackID, &b.UpstreamUserID, &b.Issuer, &b.Resource,
		&accessRaw, &refreshRaw, &b.ExpiresAt, &b.Status, &b.UpdatedAt,
	)
	if err != nil {
		return EmployeeOAuthBinding{}, err
	}
	if b.AccessTokenEnv, err = unmarshalNullableEnvelope(accessRaw); err != nil {
		return EmployeeOAuthBinding{}, err
	}
	if b.RefreshTokenEnv, err = unmarshalNullableEnvelope(refreshRaw); err != nil {
		return EmployeeOAuthBinding{}, err
	}
	return b, nil
}

// --- ConfirmTokenStore (engine.ConfirmStore) ---

func (s *PostgresStore) SavePending(ctx context.Context, rec engine.ConfirmRecord) error {
	if strings.TrimSpace(rec.TokenID) == "" {
		return errors.New("bizruntime: confirm token_id must not be empty")
	}
	rec.Status = engine.ConfirmStatusPending
	recJSON, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("bizruntime: marshal confirm record: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO biz_confirm_tokens (
			token_id, tenant_id, fde_user_id, draft_id, status, expires_at, record_json, updated_at
		) VALUES ($1, $2, $3, $4, 'PENDING', $5, $6::jsonb, NOW())
		ON CONFLICT (token_id) DO NOTHING`,
		rec.TokenID, rec.TenantID, rec.UserID, rec.DraftID, rec.ExpiresAt.UTC(), string(recJSON))
	if err != nil {
		return fmt.Errorf("bizruntime: insert biz_confirm_tokens: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("bizruntime: confirm token %q already exists", rec.TokenID)
	}
	return nil
}

func (s *PostgresStore) ClaimForExecution(ctx context.Context, tokenID string) (engine.ConfirmRecord, error) {
	var recRaw []byte
	err := s.pool.QueryRow(ctx, `
		UPDATE biz_confirm_tokens
		   SET status = 'EXECUTING',
		       record_json = jsonb_set(record_json, '{status}', '"EXECUTING"'::jsonb),
		       updated_at = NOW()
		 WHERE token_id = $1 AND status = 'PENDING'
		RETURNING record_json`, tokenID).Scan(&recRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return engine.ConfirmRecord{}, fmt.Errorf("bizruntime: confirm token %q not found or already claimed", tokenID)
	}
	if err != nil {
		return engine.ConfirmRecord{}, fmt.Errorf("bizruntime: claim biz_confirm_tokens: %w", err)
	}
	var rec engine.ConfirmRecord
	if err := json.Unmarshal(recRaw, &rec); err != nil {
		return engine.ConfirmRecord{}, fmt.Errorf("bizruntime: unmarshal confirm record: %w", err)
	}
	rec.Status = engine.ConfirmStatusExecuting
	return rec, nil
}

func (s *PostgresStore) MarkFinished(ctx context.Context, tokenID string, status engine.DraftStatus) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE biz_confirm_tokens
		   SET status = 'FINISHED',
		       record_json = jsonb_set(
		           jsonb_set(record_json, '{status}', '"FINISHED"'::jsonb),
		           '{final_draft_status}', to_jsonb($2::text)
		       ),
		       updated_at = NOW()
		 WHERE token_id = $1`, tokenID, string(status))
	if err != nil {
		return fmt.Errorf("bizruntime: finish biz_confirm_tokens: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: confirm token %q", ErrNotFound, tokenID)
	}
	return nil
}

// --- DraftStore ---

func (s *PostgresStore) GetDraft(ctx context.Context, tenantID, draftID string) (*SessionDraftRecord, error) {
	var rec SessionDraftRecord
	var draftRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT tenant_id, draft_id, fde_user_id, pack_id, pack_version, revision, draft_json, updated_at
		  FROM biz_session_drafts WHERE tenant_id = $1 AND draft_id = $2`,
		tenantID, draftID).Scan(
		&rec.TenantID, &rec.DraftID, &rec.FDEUserID, &rec.PackID,
		&rec.PackVersion, &rec.Revision, &draftRaw, &rec.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("bizruntime: get biz_session_drafts: %w", err)
	}
	if err := json.Unmarshal(draftRaw, &rec.Draft); err != nil {
		return nil, fmt.Errorf("bizruntime: unmarshal draft_json: %w", err)
	}
	return &rec, nil
}

func (s *PostgresStore) SaveDraft(ctx context.Context, rec SessionDraftRecord, expectedRevision int64) error {
	if strings.TrimSpace(rec.TenantID) == "" || strings.TrimSpace(rec.DraftID) == "" {
		return fmt.Errorf("%w: tenant_id and draft_id are required", ErrInvalidInput)
	}
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = time.Now().UTC()
	}
	if rec.Revision <= 0 {
		rec.Revision = 1
	}
	draftJSON, err := json.Marshal(rec.Draft)
	if err != nil {
		return fmt.Errorf("bizruntime: marshal draft_json: %w", err)
	}
	if expectedRevision == 0 {
		tag, err := s.pool.Exec(ctx, `
			INSERT INTO biz_session_drafts (
				tenant_id, draft_id, fde_user_id, pack_id, pack_version, revision, draft_json, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8)
			ON CONFLICT (tenant_id, draft_id) DO NOTHING`,
			rec.TenantID, rec.DraftID, rec.FDEUserID, rec.PackID, rec.PackVersion, rec.Revision, string(draftJSON), rec.UpdatedAt.UTC())
		if err != nil {
			return fmt.Errorf("bizruntime: insert biz_session_drafts: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrDraftRevisionConflict
		}
		return nil
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE biz_session_drafts
		   SET fde_user_id = $3, pack_id = $4, pack_version = $5,
		       revision = $6, draft_json = $7::jsonb, updated_at = $8
		 WHERE tenant_id = $1 AND draft_id = $2 AND revision = $9`,
		rec.TenantID, rec.DraftID, rec.FDEUserID, rec.PackID, rec.PackVersion, rec.Revision, string(draftJSON), rec.UpdatedAt.UTC(), expectedRevision)
	if err != nil {
		return fmt.Errorf("bizruntime: update biz_session_drafts: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM biz_session_drafts WHERE tenant_id = $1 AND draft_id = $2)`,
		rec.TenantID, rec.DraftID).Scan(&exists); err != nil {
		return fmt.Errorf("bizruntime: check draft existence: %w", err)
	}
	if !exists {
		return ErrNotFound
	}
	return ErrDraftRevisionConflict
}

// --- AuditStore ---

func (s *PostgresStore) AppendAudit(ctx context.Context, rec BizAuditRecord) error {
	if strings.TrimSpace(rec.TenantID) == "" {
		return fmt.Errorf("%w: tenant_id is required for audit", ErrInvalidInput)
	}
	if strings.TrimSpace(rec.AuditID) == "" {
		rec.AuditID = NewAuditID()
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	inputMap := rec.SanitizedInput
	if inputMap == nil {
		inputMap = map[string]any{}
	}
	inputJSON, err := json.Marshal(inputMap)
	if err != nil {
		return fmt.Errorf("bizruntime: marshal sanitized_input: %w", err)
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO biz_audit_events (
			audit_id, kind, created_at, tenant_id, fde_user_id, upstream_user_id,
			session_id, pack_id, pack_version, pack_digest, policy_epoch,
			draft_id, confirm_token_id, op_id, step_id, idempotency_key,
			sanitized_input, status, readback_verified, error_message
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17::jsonb,$18,$19,$20)`,
		rec.AuditID, string(rec.Kind), rec.CreatedAt.UTC(), rec.TenantID, rec.FDEUserID, rec.UpstreamUserID,
		rec.SessionID, rec.PackID, rec.PackVersion, rec.PackDigest, rec.PolicyEpoch,
		rec.DraftID, rec.ConfirmTokenID, rec.OpID, rec.StepID, rec.IdempotencyKey,
		string(inputJSON), rec.Status, rec.ReadbackVerified, rec.ErrorMessage)
	if err != nil {
		return fmt.Errorf("bizruntime: insert biz_audit_events: %w", err)
	}
	return nil
}

func (s *PostgresStore) QueryAudits(ctx context.Context, q AuditQuery) ([]BizAuditRecord, int, error) {
	where, args := buildAuditWhere(q)
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM biz_audit_events`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("bizruntime: count biz_audit_events: %w", err)
	}
	limit, offset := normalizeAuditPage(q.Limit, q.Offset)
	listArgs := append(append([]any(nil), args...), limit, offset)
	query := fmt.Sprintf(`
		SELECT audit_id, kind, created_at, tenant_id, fde_user_id, upstream_user_id,
		       session_id, pack_id, pack_version, pack_digest, policy_epoch,
		       draft_id, confirm_token_id, op_id, step_id, idempotency_key,
		       sanitized_input, status, readback_verified, error_message
		  FROM biz_audit_events%s ORDER BY created_at DESC, audit_id DESC LIMIT $%d OFFSET $%d`,
		where, len(args)+1, len(args)+2)
	rows, err := s.pool.Query(ctx, query, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("bizruntime: query biz_audit_events: %w", err)
	}
	defer rows.Close()
	items := make([]BizAuditRecord, 0)
	for rows.Next() {
		rec, err := scanAuditRecord(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("bizruntime: scan biz_audit_events: %w", err)
		}
		items = append(items, rec)
	}
	return items, total, rows.Err()
}

func buildAuditWhere(q AuditQuery) (string, []any) {
	conds := make([]string, 0, 6)
	args := make([]any, 0, 6)
	add := func(col string, val string) {
		if val == "" {
			return
		}
		args = append(args, val)
		conds = append(conds, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	add("tenant_id", q.TenantID)
	add("pack_id", q.PackID)
	add("fde_user_id", q.FDEUserID)
	add("op_id", q.OpID)
	add("kind", string(q.Kind))
	add("confirm_token_id", q.ConfirmTokenID)
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func scanAuditRecord(sc pgRowScanner) (BizAuditRecord, error) {
	var rec BizAuditRecord
	var kind string
	var inputRaw []byte
	err := sc.Scan(
		&rec.AuditID, &kind, &rec.CreatedAt, &rec.TenantID, &rec.FDEUserID, &rec.UpstreamUserID,
		&rec.SessionID, &rec.PackID, &rec.PackVersion, &rec.PackDigest, &rec.PolicyEpoch,
		&rec.DraftID, &rec.ConfirmTokenID, &rec.OpID, &rec.StepID, &rec.IdempotencyKey,
		&inputRaw, &rec.Status, &rec.ReadbackVerified, &rec.ErrorMessage,
	)
	if err != nil {
		return BizAuditRecord{}, err
	}
	rec.Kind = engine.AuditEventKind(kind)
	if len(inputRaw) > 0 {
		if err := json.Unmarshal(inputRaw, &rec.SanitizedInput); err != nil {
			return BizAuditRecord{}, err
		}
	}
	return rec, nil
}
