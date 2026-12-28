package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func isPgUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func nullableString(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// PostgresAccountStore implements auth.AccountStore backed by PostgreSQL (fde_hub).
type PostgresAccountStore struct {
	pool *pgxpool.Pool
}

var (
	_ auth.AccountStore               = (*PostgresAccountStore)(nil)
	_ auth.TenantRootEnsurer          = (*PostgresAccountStore)(nil)
	_ auth.AccessRequestGrantApprover = (*PostgresAccountStore)(nil)
	_ auth.EmailUserFinder            = (*PostgresAccountStore)(nil)
	_ auth.PasswordResetStore         = (*PostgresAccountStore)(nil)
)

// NewPostgresAccountStore creates a PostgresAccountStore backed by pool.
func NewPostgresAccountStore(pool *pgxpool.Pool) *PostgresAccountStore {
	return &PostgresAccountStore{pool: pool}
}

// EnsureTenantRootNode idempotently creates the org_nodes root node for a tenant.
func (s *PostgresAccountStore) EnsureTenantRootNode(ctx context.Context, tenantID string) error {
	tid := strings.TrimSpace(tenantID)
	if tid == "" {
		return nil
	}
	nodeID := "tenant:" + tid
	_, err := s.pool.Exec(ctx, `
		INSERT INTO org_nodes (id, name, type, parent_id, created_at, updated_at)
		VALUES ($1, $2, 'company', NULL, NOW(), NOW())
		ON CONFLICT (id) DO NOTHING
	`, nodeID, tid)
	return err
}

func (s *PostgresAccountStore) CreateUser(ctx context.Context, u auth.UserAccount) error {
	normEmail := strings.ToLower(strings.TrimSpace(u.Email))
	_, err := s.pool.Exec(ctx, `
		INSERT INTO users (
			user_id, tenant_id, email, display_name, password_hash, role, status,
			auth_source, external_sub, org_node_id, last_login_at, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11, $12, $13
		)
	`, u.UserID, u.TenantID, normEmail, u.DisplayName, nullableString(u.PasswordHash),
		string(u.Role), string(u.Status), string(u.AuthSource), nullableString(u.ExternalSub),
		nullableString(u.OrgNodeID), u.LastLoginAt, u.CreatedAt.UTC(), u.UpdatedAt.UTC())
	if isPgUniqueViolation(err) {
		return auth.ErrAccountAlreadyExists
	}
	return err
}

func (s *PostgresAccountStore) GetUser(ctx context.Context, userID string) (auth.UserAccount, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT user_id, tenant_id, email, display_name, password_hash, role, status,
			auth_source, external_sub, org_node_id, last_login_at, created_at, updated_at
		FROM users WHERE user_id = $1
	`, userID)
	u, err := scanUserRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.UserAccount{}, auth.ErrAccountNotFound
	}
	return u, err
}

func (s *PostgresAccountStore) GetUserByEmail(ctx context.Context, tenantID, email string) (auth.UserAccount, error) {
	normEmail := strings.ToLower(strings.TrimSpace(email))
	row := s.pool.QueryRow(ctx, `
		SELECT user_id, tenant_id, email, display_name, password_hash, role, status,
			auth_source, external_sub, org_node_id, last_login_at, created_at, updated_at
		FROM users WHERE tenant_id = $1 AND LOWER(email) = $2
	`, tenantID, normEmail)
	u, err := scanUserRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.UserAccount{}, auth.ErrAccountNotFound
	}
	return u, err
}

func (s *PostgresAccountStore) ListUsersByEmail(ctx context.Context, email string) ([]auth.UserAccount, error) {
	normEmail := strings.ToLower(strings.TrimSpace(email))
	rows, err := s.pool.Query(ctx, `
		SELECT user_id, tenant_id, email, display_name, password_hash, role, status,
			auth_source, external_sub, org_node_id, last_login_at, created_at, updated_at
		FROM users WHERE LOWER(email) = $1
	`, normEmail)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.UserAccount, 0)
	for rows.Next() {
		u, err := scanUserRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *PostgresAccountStore) CreatePasswordReset(ctx context.Context, r auth.PasswordResetToken) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO password_reset_tokens (
			reset_id, tenant_id, user_id, token_hash, issued_by, expires_at, used_at, revoked_at, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
	`, r.ResetID, r.TenantID, r.UserID, r.TokenHash, r.IssuedBy, r.ExpiresAt.UTC(), r.UsedAt, r.RevokedAt, r.CreatedAt.UTC())
	return err
}

func (s *PostgresAccountStore) GetPasswordReset(ctx context.Context, resetID string) (auth.PasswordResetToken, error) {
	var r auth.PasswordResetToken
	err := s.pool.QueryRow(ctx, `
		SELECT reset_id, tenant_id, user_id, token_hash, issued_by, expires_at, used_at, revoked_at, created_at
		FROM password_reset_tokens WHERE reset_id = $1
	`, resetID).Scan(&r.ResetID, &r.TenantID, &r.UserID, &r.TokenHash, &r.IssuedBy, &r.ExpiresAt, &r.UsedAt, &r.RevokedAt, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.PasswordResetToken{}, auth.ErrPasswordResetInvalid
	}
	return r, err
}

func (s *PostgresAccountStore) UpdatePasswordReset(ctx context.Context, r auth.PasswordResetToken) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE password_reset_tokens SET used_at = $2, revoked_at = $3 WHERE reset_id = $1
	`, r.ResetID, r.UsedAt, r.RevokedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrPasswordResetInvalid
	}
	return nil
}

func (s *PostgresAccountStore) ListUsers(ctx context.Context, tenantID string, role auth.AccountRole, status auth.AccountStatus) ([]auth.UserAccount, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT user_id, tenant_id, email, display_name, password_hash, role, status,
			auth_source, external_sub, org_node_id, last_login_at, created_at, updated_at
		FROM users
		WHERE ($1 = '' OR tenant_id = $1)
		  AND ($2 = '' OR role = $2)
		  AND ($3 = '' OR status = $3)
		ORDER BY created_at ASC
	`, tenantID, string(role), string(status))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.UserAccount, 0)
	for rows.Next() {
		u, err := scanUserRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *PostgresAccountStore) UpdateUser(ctx context.Context, u auth.UserAccount) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE users SET
			display_name = $2, password_hash = $3, role = $4, status = $5,
			auth_source = $6, external_sub = $7, org_node_id = $8, last_login_at = $9, updated_at = $10
		WHERE user_id = $1
	`, u.UserID, u.DisplayName, nullableString(u.PasswordHash), string(u.Role), string(u.Status),
		string(u.AuthSource), nullableString(u.ExternalSub), nullableString(u.OrgNodeID), u.LastLoginAt, u.UpdatedAt.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrAccountNotFound
	}
	return nil
}

func scanUserRow(row rowScanner) (auth.UserAccount, error) {
	var u auth.UserAccount
	var pwHash, extSub, orgNodeID *string
	var role, status, source string
	if err := row.Scan(
		&u.UserID, &u.TenantID, &u.Email, &u.DisplayName, &pwHash, &role, &status,
		&source, &extSub, &orgNodeID, &u.LastLoginAt, &u.CreatedAt, &u.UpdatedAt,
	); err != nil {
		return auth.UserAccount{}, err
	}
	u.PasswordHash = derefString(pwHash)
	u.ExternalSub = derefString(extSub)
	u.OrgNodeID = derefString(orgNodeID)
	u.Role = auth.AccountRole(role)
	u.Status = auth.AccountStatus(status)
	u.AuthSource = auth.AuthSource(source)
	return u, nil
}

func (s *PostgresAccountStore) CreateInvite(ctx context.Context, inv auth.UserInvite) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO user_invites (
			invite_id, tenant_id, email, display_name, role, org_node_id,
			token_hash, invited_by, expires_at, accepted_at, revoked_at, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12
		)
	`, inv.InviteID, inv.TenantID, strings.ToLower(strings.TrimSpace(inv.Email)),
		nullableString(inv.DisplayName), string(inv.Role), nullableString(inv.OrgNodeID),
		inv.TokenHash, inv.InvitedBy, inv.ExpiresAt.UTC(), inv.AcceptedAt, inv.RevokedAt, inv.CreatedAt.UTC())
	if isPgUniqueViolation(err) {
		return auth.ErrInviteInvalid
	}
	return err
}

func (s *PostgresAccountStore) GetInvite(ctx context.Context, inviteID string) (auth.UserInvite, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT invite_id, tenant_id, email, display_name, role, org_node_id,
			token_hash, invited_by, expires_at, accepted_at, revoked_at, created_at
		FROM user_invites WHERE invite_id = $1
	`, inviteID)
	inv, err := scanInviteRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.UserInvite{}, auth.ErrInviteNotFound
	}
	return inv, err
}

func (s *PostgresAccountStore) ListInvites(ctx context.Context, tenantID string) ([]auth.UserInvite, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT invite_id, tenant_id, email, display_name, role, org_node_id,
			token_hash, invited_by, expires_at, accepted_at, revoked_at, created_at
		FROM user_invites
		WHERE ($1 = '' OR tenant_id = $1)
		ORDER BY created_at DESC
	`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.UserInvite, 0)
	for rows.Next() {
		inv, err := scanInviteRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (s *PostgresAccountStore) UpdateInvite(ctx context.Context, inv auth.UserInvite) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE user_invites SET accepted_at = $2, revoked_at = $3
		WHERE invite_id = $1
	`, inv.InviteID, inv.AcceptedAt, inv.RevokedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrInviteNotFound
	}
	return nil
}

func scanInviteRow(row rowScanner) (auth.UserInvite, error) {
	var inv auth.UserInvite
	var displayName, orgNodeID *string
	var role string
	if err := row.Scan(
		&inv.InviteID, &inv.TenantID, &inv.Email, &displayName, &role, &orgNodeID,
		&inv.TokenHash, &inv.InvitedBy, &inv.ExpiresAt, &inv.AcceptedAt, &inv.RevokedAt, &inv.CreatedAt,
	); err != nil {
		return auth.UserInvite{}, err
	}
	inv.DisplayName = derefString(displayName)
	inv.OrgNodeID = derefString(orgNodeID)
	inv.Role = auth.AccountRole(role)
	return inv, nil
}

func (s *PostgresAccountStore) CreateDeveloperToken(ctx context.Context, tok auth.DeveloperToken) error {
	scopesJSON, _ := json.Marshal(tok.Scopes)
	if len(tok.Scopes) == 0 {
		scopesJSON = []byte(`["pack:submit","catalog:read"]`)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO developer_tokens (
			token_id, tenant_id, user_id, name, token_hash, scopes, expires_at, last_used_at, revoked_at, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10
		)
	`, tok.TokenID, tok.TenantID, tok.UserID, tok.Name, tok.TokenHash, string(scopesJSON),
		tok.ExpiresAt.UTC(), tok.LastUsedAt, tok.RevokedAt, tok.CreatedAt.UTC())
	return err
}

func (s *PostgresAccountStore) GetDeveloperTokenByHash(ctx context.Context, tokenHash string) (auth.DeveloperToken, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT token_id, tenant_id, user_id, name, token_hash, scopes, expires_at, last_used_at, revoked_at, created_at
		FROM developer_tokens WHERE token_hash = $1
	`, tokenHash)
	tok, err := scanDevTokenRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.DeveloperToken{}, auth.ErrDeveloperTokenInvalid
	}
	return tok, err
}

func (s *PostgresAccountStore) ListDeveloperTokens(ctx context.Context, tenantID, userID string) ([]auth.DeveloperToken, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT token_id, tenant_id, user_id, name, token_hash, scopes, expires_at, last_used_at, revoked_at, created_at
		FROM developer_tokens
		WHERE ($1 = '' OR tenant_id = $1)
		  AND ($2 = '' OR user_id = $2)
		ORDER BY created_at DESC
	`, tenantID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.DeveloperToken, 0)
	for rows.Next() {
		tok, err := scanDevTokenRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

func (s *PostgresAccountStore) UpdateDeveloperToken(ctx context.Context, tok auth.DeveloperToken) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE developer_tokens SET last_used_at = $2, revoked_at = $3
		WHERE token_id = $1
	`, tok.TokenID, tok.LastUsedAt, tok.RevokedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrDeveloperTokenInvalid
	}
	return nil
}

func scanDevTokenRow(row rowScanner) (auth.DeveloperToken, error) {
	var tok auth.DeveloperToken
	var scopesRaw []byte
	if err := row.Scan(
		&tok.TokenID, &tok.TenantID, &tok.UserID, &tok.Name, &tok.TokenHash,
		&scopesRaw, &tok.ExpiresAt, &tok.LastUsedAt, &tok.RevokedAt, &tok.CreatedAt,
	); err != nil {
		return auth.DeveloperToken{}, err
	}
	_ = json.Unmarshal(scopesRaw, &tok.Scopes)
	return tok, nil
}

func (s *PostgresAccountStore) CreateAccessRequest(ctx context.Context, req auth.AccessRequest) error {
	actsJSON, _ := json.Marshal(req.RequestedActions)
	if len(req.RequestedActions) == 0 {
		actsJSON = []byte(`["read"]`)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO access_requests (
			request_id, tenant_id, user_id, module_id, requested_actions, reason, status, decided_by, decided_at, created_at
		) VALUES (
			$1, $2, $3, $4, $5::jsonb, $6, $7, $8, $9, $10
		)
	`, req.RequestID, req.TenantID, req.UserID, req.ModuleID, string(actsJSON),
		req.Reason, string(req.Status), nullableString(req.DecidedBy), req.DecidedAt, req.CreatedAt.UTC())
	return err
}

func (s *PostgresAccountStore) GetAccessRequest(ctx context.Context, requestID string) (auth.AccessRequest, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT request_id, tenant_id, user_id, module_id, requested_actions, reason, status, decided_by, decided_at, created_at
		FROM access_requests WHERE request_id = $1
	`, requestID)
	req, err := scanAccessRequestRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.AccessRequest{}, auth.ErrAccessRequestNotFound
	}
	return req, err
}

func (s *PostgresAccountStore) ListAccessRequests(ctx context.Context, tenantID string, status auth.AccessRequestStatus) ([]auth.AccessRequest, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT request_id, tenant_id, user_id, module_id, requested_actions, reason, status, decided_by, decided_at, created_at
		FROM access_requests
		WHERE ($1 = '' OR tenant_id = $1)
		  AND ($2 = '' OR status = $2)
		ORDER BY created_at DESC
	`, tenantID, string(status))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.AccessRequest, 0)
	for rows.Next() {
		req, err := scanAccessRequestRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, rows.Err()
}

func (s *PostgresAccountStore) UpdateAccessRequest(ctx context.Context, req auth.AccessRequest) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE access_requests SET status = $2, decided_by = $3, decided_at = $4
		WHERE request_id = $1
	`, req.RequestID, string(req.Status), nullableString(req.DecidedBy), req.DecidedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrAccessRequestNotFound
	}
	return nil
}

// ApproveAccessRequestWithGrant atomically updates access_requests.status to approved,
// ensures the user has an org_nodes entry, and inserts an org_grants row.
func (s *PostgresAccountStore) ApproveAccessRequestWithGrant(ctx context.Context, req auth.AccessRequest) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE access_requests SET status = $2, decided_by = $3, decided_at = $4
		WHERE request_id = $1 AND status = 'pending'
	`, req.RequestID, string(auth.AccessRequestApproved), nullableString(req.DecidedBy), req.DecidedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrAccessRequestDecided
	}

	parentID := "tenant:" + req.TenantID
	_, err = tx.Exec(ctx, `
		INSERT INTO org_nodes (id, name, type, parent_id, created_at, updated_at)
		VALUES ($1, $2, 'company', NULL, NOW(), NOW())
		ON CONFLICT (id) DO NOTHING
	`, parentID, req.TenantID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO org_nodes (id, name, type, parent_id, created_at, updated_at)
		VALUES ($1, $1, 'user', $2, NOW(), NOW())
		ON CONFLICT (id) DO NOTHING
	`, req.UserID, parentID)
	if err != nil {
		return err
	}

	actsJSON, _ := json.Marshal(req.RequestedActions)
	if len(req.RequestedActions) == 0 {
		actsJSON = []byte(`["read"]`)
	}
	grantID := "grt_" + req.RequestID
	decidedAt := time.Now().UTC()
	if req.DecidedAt != nil {
		decidedAt = req.DecidedAt.UTC()
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO org_grants (grant_id, org_node_id, module_id, actions, site_ids, granted_by, granted_at)
		VALUES ($1, $2, $3, $4::jsonb, '["*"]'::jsonb, $5, $6)
		ON CONFLICT (grant_id) DO UPDATE SET
			actions = EXCLUDED.actions,
			granted_by = EXCLUDED.granted_by,
			granted_at = EXCLUDED.granted_at
	`, grantID, req.UserID, req.ModuleID, string(actsJSON), req.DecidedBy, decidedAt)
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func scanAccessRequestRow(row rowScanner) (auth.AccessRequest, error) {
	var req auth.AccessRequest
	var actsRaw []byte
	var status string
	var decidedBy *string
	if err := row.Scan(
		&req.RequestID, &req.TenantID, &req.UserID, &req.ModuleID,
		&actsRaw, &req.Reason, &status, &decidedBy, &req.DecidedAt, &req.CreatedAt,
	); err != nil {
		return auth.AccessRequest{}, err
	}
	_ = json.Unmarshal(actsRaw, &req.RequestedActions)
	req.Status = auth.AccessRequestStatus(status)
	req.DecidedBy = derefString(decidedBy)
	return req, nil
}

// PostgresSessionStore implements auth.SessionStore backed by PostgreSQL (fde_hub).
type PostgresSessionStore struct {
	pool *pgxpool.Pool
}

var _ auth.SessionStore = (*PostgresSessionStore)(nil)

// NewPostgresSessionStore creates a PostgresSessionStore backed by pool.
func NewPostgresSessionStore(pool *pgxpool.Pool) *PostgresSessionStore {
	return &PostgresSessionStore{pool: pool}
}

func (s *PostgresSessionStore) CreateSession(ctx context.Context, sess auth.UserSession) error {
	role := sess.Role
	if !role.Valid() {
		role = auth.RoleMember
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO user_sessions (
			session_id, family_id, tenant_id, user_id, role, refresh_token_hash,
			device_name, user_agent, ip_addr, last_active_at, expires_at, rotated_at, revoked_at, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12, $13, $14
		)
	`, sess.SessionID, sess.FamilyID, sess.TenantID, sess.UserID, string(role), sess.RefreshTokenHash,
		nullableString(sess.DeviceName), nullableString(sess.UserAgent), nullableString(sess.IPAddr),
		sess.LastActiveAt.UTC(), sess.ExpiresAt.UTC(), sess.RotatedAt, sess.RevokedAt, sess.CreatedAt.UTC())
	return err
}

func (s *PostgresSessionStore) GetSession(ctx context.Context, sessionID string) (auth.UserSession, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT session_id, family_id, tenant_id, user_id, role, refresh_token_hash,
			device_name, user_agent, ip_addr, last_active_at, expires_at, rotated_at, revoked_at, created_at
		FROM user_sessions WHERE session_id = $1
	`, sessionID)
	sess, err := scanSessionRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.UserSession{}, auth.ErrSessionNotFound
	}
	return sess, err
}

func (s *PostgresSessionStore) GetSessionByRefreshHash(ctx context.Context, hash string) (auth.UserSession, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT session_id, family_id, tenant_id, user_id, role, refresh_token_hash,
			device_name, user_agent, ip_addr, last_active_at, expires_at, rotated_at, revoked_at, created_at
		FROM user_sessions WHERE refresh_token_hash = $1
	`, hash)
	sess, err := scanSessionRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.UserSession{}, auth.ErrSessionNotFound
	}
	return sess, err
}

func (s *PostgresSessionStore) UpdateSession(ctx context.Context, sess auth.UserSession) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE user_sessions SET last_active_at = $2, rotated_at = $3, revoked_at = $4
		WHERE session_id = $1
	`, sess.SessionID, sess.LastActiveAt.UTC(), sess.RotatedAt, sess.RevokedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrSessionNotFound
	}
	return nil
}

func (s *PostgresSessionStore) RevokeFamily(ctx context.Context, familyID string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE user_sessions SET revoked_at = $2
		WHERE family_id = $1 AND revoked_at IS NULL
	`, familyID, now.UTC())
	return err
}

func (s *PostgresSessionStore) RevokeAllForUser(ctx context.Context, userID string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE user_sessions SET revoked_at = $2
		WHERE user_id = $1 AND revoked_at IS NULL
	`, userID, now.UTC())
	return err
}

func (s *PostgresSessionStore) ListActiveSessions(ctx context.Context, userID string, now time.Time) ([]auth.UserSession, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT session_id, family_id, tenant_id, user_id, role, refresh_token_hash,
			device_name, user_agent, ip_addr, last_active_at, expires_at, rotated_at, revoked_at, created_at
		FROM user_sessions
		WHERE user_id = $1
		  AND revoked_at IS NULL
		  AND rotated_at IS NULL
		  AND expires_at > $2
		ORDER BY last_active_at DESC
	`, userID, now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.UserSession, 0)
	for rows.Next() {
		sess, err := scanSessionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func scanSessionRow(row rowScanner) (auth.UserSession, error) {
	var sess auth.UserSession
	var role string
	var devName, ua, ip *string
	if err := row.Scan(
		&sess.SessionID, &sess.FamilyID, &sess.TenantID, &sess.UserID, &role, &sess.RefreshTokenHash,
		&devName, &ua, &ip, &sess.LastActiveAt, &sess.ExpiresAt, &sess.RotatedAt, &sess.RevokedAt, &sess.CreatedAt,
	); err != nil {
		return auth.UserSession{}, err
	}
	sess.Role = auth.AccountRole(role)
	sess.DeviceName = derefString(devName)
	sess.UserAgent = derefString(ua)
	sess.IPAddr = derefString(ip)
	return sess, nil
}
