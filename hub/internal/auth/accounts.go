package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// AccountRole defines tenant-scoped RBAC roles within Enterprise Hub.
type AccountRole string

const (
	RoleTenantAdmin  AccountRole = "tenant_admin"
	RoleOperator     AccountRole = "operator"
	RoleAuditor      AccountRole = "auditor"
	RoleFDEDeveloper AccountRole = "fde_developer"
	RoleMember       AccountRole = "member"
)

// Valid reports whether r is a supported tenant account role.
func (r AccountRole) Valid() bool {
	switch r {
	case RoleTenantAdmin, RoleOperator, RoleAuditor, RoleFDEDeveloper, RoleMember:
		return true
	default:
		return false
	}
}

// AccountStatus tracks lifecycle state for a tenant user.
type AccountStatus string

const (
	AccountStatusInvited  AccountStatus = "invited"
	AccountStatusActive   AccountStatus = "active"
	AccountStatusDisabled AccountStatus = "disabled"
)

// AuthSource indicates where the user authenticates.
type AuthSource string

const (
	AuthSourceLocal    AuthSource = "local"
	AuthSourceOIDC     AuthSource = "oidc"
	AuthSourceWeCom    AuthSource = "wecom"
	AuthSourceDingTalk AuthSource = "dingtalk"
	AuthSourceFeishu   AuthSource = "feishu"
)

// AccessRequestStatus tracks a member's module permission request.
type AccessRequestStatus string

const (
	AccessRequestPending  AccessRequestStatus = "pending"
	AccessRequestApproved AccessRequestStatus = "approved"
	AccessRequestRejected AccessRequestStatus = "rejected"
)

var (
	ErrAccountNotFound       = errors.New("auth: account not found")
	ErrAccountDisabled       = errors.New("auth: account is disabled")
	ErrAccountAlreadyExists  = errors.New("auth: account with this email already exists")
	ErrInvalidCredentials    = errors.New("auth: invalid email or password")
	ErrInviteNotFound        = errors.New("auth: invite not found")
	ErrInviteInvalid         = errors.New("auth: invite token is invalid, expired, revoked, or already used")
	ErrInviteAlreadyAccepted = errors.New("auth: invite has already been accepted")
	ErrDeveloperTokenInvalid = errors.New("auth: developer token is invalid, expired, or revoked")
	ErrAccessRequestNotFound = errors.New("auth: access request not found")
	ErrAccessRequestDecided  = errors.New("auth: access request already decided")
	ErrSelfDisableForbidden  = errors.New("auth: cannot disable your own account")
	ErrLastAdminForbidden    = errors.New("auth: cannot disable or demote the last active tenant_admin")
	ErrTenantRequired        = errors.New("auth: multiple tenants match this email; please specify tenant_id")
	ErrPasswordResetInvalid  = errors.New("auth: password reset link is invalid, expired, or already used")
	ErrCurrentPasswordWrong  = errors.New("auth: current password is incorrect")
)

// EmailUserFinder optionally allows looking up matching accounts across tenants when tenant_id is omitted at login.
type EmailUserFinder interface {
	ListUsersByEmail(ctx context.Context, email string) ([]UserAccount, error)
}

// PasswordResetToken represents a one-time password reset link (SHA-256 digest only).
type PasswordResetToken struct {
	ResetID   string     `json:"reset_id"`
	TenantID  string     `json:"tenant_id"`
	UserID    string     `json:"user_id"`
	TokenHash string     `json:"-"`
	IssuedBy  string     `json:"issued_by"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// PasswordResetResult returns metadata plus the one-time reset token & URL.
type PasswordResetResult struct {
	Reset      PasswordResetToken `json:"reset"`
	ResetToken string             `json:"reset_token"`
	ResetURL   string             `json:"reset_url"`
}

// PasswordResetPreview returns safe metadata for a valid reset link.
type PasswordResetPreview struct {
	ResetID   string    `json:"reset_id"`
	TenantID  string    `json:"tenant_id"`
	Email     string    `json:"email"`
	ExpiresAt time.Time `json:"expires_at"`
}

// PasswordResetStore abstracts persistence for one-time password reset tokens.
type PasswordResetStore interface {
	CreatePasswordReset(ctx context.Context, r PasswordResetToken) error
	GetPasswordReset(ctx context.Context, resetID string) (PasswordResetToken, error)
	UpdatePasswordReset(ctx context.Context, r PasswordResetToken) error
}

// TenantRootEnsurer optionally ensures a tenant root node exists in org_nodes.
type TenantRootEnsurer interface {
	EnsureTenantRootNode(ctx context.Context, tenantID string) error
}

// AccessRequestGrantApprover optionally writes org_grants atomically when approving an access request.
type AccessRequestGrantApprover interface {
	ApproveAccessRequestWithGrant(ctx context.Context, req AccessRequest) error
}

// UpdateUserInput describes tenant-admin edits to an existing account.
type UpdateUserInput struct {
	DisplayName *string
	Role        *AccountRole
	OrgNodeID   *string
	Status      *AccountStatus
}

// UserAccount represents a tenant-scoped identity inside Enterprise Hub.
type UserAccount struct {
	UserID       string        `json:"user_id"`
	TenantID     string        `json:"tenant_id"`
	Email        string        `json:"email"`
	DisplayName  string        `json:"display_name"`
	PasswordHash string        `json:"-"`
	Role         AccountRole   `json:"role"`
	Status       AccountStatus `json:"status"`
	AuthSource   AuthSource    `json:"auth_source"`
	ExternalSub  string        `json:"external_sub,omitempty"`
	OrgNodeID    string        `json:"org_node_id,omitempty"`
	LastLoginAt  *time.Time    `json:"last_login_at,omitempty"`
	CreatedAt    time.Time     `json:"created_at"`
	UpdatedAt    time.Time     `json:"updated_at"`
}

// UserInvite represents a one-time invitation for any tenant role.
type UserInvite struct {
	InviteID    string      `json:"invite_id"`
	TenantID    string      `json:"tenant_id"`
	Email       string      `json:"email"`
	DisplayName string      `json:"display_name,omitempty"`
	Role        AccountRole `json:"role"`
	OrgNodeID   string      `json:"org_node_id,omitempty"`
	TokenHash   string      `json:"-"`
	InvitedBy   string      `json:"invited_by"`
	ExpiresAt   time.Time   `json:"expires_at"`
	AcceptedAt  *time.Time  `json:"accepted_at,omitempty"`
	RevokedAt   *time.Time  `json:"revoked_at,omitempty"`
	CreatedAt   time.Time   `json:"created_at"`
}

// InviteIssueResult returns persisted invite metadata plus the one-time raw token & URL.
type InviteIssueResult struct {
	Invite      UserInvite `json:"invite"`
	InviteToken string     `json:"invite_token"` // Returned ONCE; only SHA-256 digest is stored.
	InviteURL   string     `json:"invite_url"`
}

// InvitePreview contains non-sensitive invite metadata returned only when the caller presents a valid token.
type InvitePreview struct {
	InviteID    string      `json:"invite_id"`
	TenantID    string      `json:"tenant_id"`
	Email       string      `json:"email"`
	DisplayName string      `json:"display_name,omitempty"`
	Role        AccountRole `json:"role"`
	Status      string      `json:"status"`
	ExpiresAt   time.Time   `json:"expires_at"`
}

// DeveloperToken is a revocable Hub submission token used by FDE Studio.
type DeveloperToken struct {
	TokenID    string     `json:"token_id"`
	TenantID   string     `json:"tenant_id"`
	UserID     string     `json:"user_id"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	Scopes     []string   `json:"scopes"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// DeveloperTokenResult returns metadata plus the one-time plaintext token.
type DeveloperTokenResult struct {
	Token          DeveloperToken `json:"token"`
	PlaintextToken string         `json:"plaintext_token"` // Returned ONCE.
}

// AccessRequest represents an employee asking an admin for module permissions.
type AccessRequest struct {
	RequestID        string              `json:"request_id"`
	TenantID         string              `json:"tenant_id"`
	UserID           string              `json:"user_id"`
	ModuleID         string              `json:"module_id"`
	RequestedActions []string            `json:"requested_actions"`
	Reason           string              `json:"reason,omitempty"`
	Status           AccessRequestStatus `json:"status"`
	DecidedBy        string              `json:"decided_by,omitempty"`
	DecidedAt        *time.Time          `json:"decided_at,omitempty"`
	CreatedAt        time.Time           `json:"created_at"`
}

// AccountStore abstracts persistence for tenant users, invites, developer tokens, and access requests.
type AccountStore interface {
	CreateUser(ctx context.Context, u UserAccount) error
	GetUser(ctx context.Context, userID string) (UserAccount, error)
	GetUserByEmail(ctx context.Context, tenantID, email string) (UserAccount, error)
	ListUsers(ctx context.Context, tenantID string, role AccountRole, status AccountStatus) ([]UserAccount, error)
	UpdateUser(ctx context.Context, u UserAccount) error

	CreateInvite(ctx context.Context, inv UserInvite) error
	GetInvite(ctx context.Context, inviteID string) (UserInvite, error)
	ListInvites(ctx context.Context, tenantID string) ([]UserInvite, error)
	UpdateInvite(ctx context.Context, inv UserInvite) error

	CreateDeveloperToken(ctx context.Context, tok DeveloperToken) error
	GetDeveloperTokenByHash(ctx context.Context, tokenHash string) (DeveloperToken, error)
	ListDeveloperTokens(ctx context.Context, tenantID, userID string) ([]DeveloperToken, error)
	UpdateDeveloperToken(ctx context.Context, tok DeveloperToken) error

	CreateAccessRequest(ctx context.Context, req AccessRequest) error
	GetAccessRequest(ctx context.Context, requestID string) (AccessRequest, error)
	ListAccessRequests(ctx context.Context, tenantID string, status AccessRequestStatus) ([]AccessRequest, error)
	UpdateAccessRequest(ctx context.Context, req AccessRequest) error
}

// InMemoryAccountStore is a thread-safe in-memory AccountStore for unit tests and local dev.
type InMemoryAccountStore struct {
	mu       sync.RWMutex
	users    map[string]UserAccount
	invites  map[string]UserInvite
	tokens   map[string]DeveloperToken // token_id -> token
	requests map[string]AccessRequest
	resets   map[string]PasswordResetToken
}

// NewInMemoryAccountStore returns an empty InMemoryAccountStore.
func NewInMemoryAccountStore() *InMemoryAccountStore {
	return &InMemoryAccountStore{
		users:    make(map[string]UserAccount),
		invites:  make(map[string]UserInvite),
		tokens:   make(map[string]DeveloperToken),
		requests: make(map[string]AccessRequest),
		resets:   make(map[string]PasswordResetToken),
	}
}

func (s *InMemoryAccountStore) CreateUser(_ context.Context, u UserAccount) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	normEmail := strings.ToLower(strings.TrimSpace(u.Email))
	for _, existing := range s.users {
		if existing.TenantID == u.TenantID && strings.ToLower(existing.Email) == normEmail {
			return ErrAccountAlreadyExists
		}
	}
	u.Email = normEmail
	s.users[u.UserID] = u
	return nil
}

func (s *InMemoryAccountStore) GetUser(_ context.Context, userID string) (UserAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[userID]
	if !ok {
		return UserAccount{}, ErrAccountNotFound
	}
	return u, nil
}

func (s *InMemoryAccountStore) GetUserByEmail(_ context.Context, tenantID, email string) (UserAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	normEmail := strings.ToLower(strings.TrimSpace(email))
	for _, u := range s.users {
		if u.TenantID == tenantID && strings.ToLower(u.Email) == normEmail {
			return u, nil
		}
	}
	return UserAccount{}, ErrAccountNotFound
}

func (s *InMemoryAccountStore) ListUsersByEmail(_ context.Context, email string) ([]UserAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	normEmail := strings.ToLower(strings.TrimSpace(email))
	out := make([]UserAccount, 0)
	for _, u := range s.users {
		if strings.ToLower(u.Email) == normEmail {
			out = append(out, u)
		}
	}
	return out, nil
}

func (s *InMemoryAccountStore) CreatePasswordReset(_ context.Context, r PasswordResetToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resets[r.ResetID] = r
	return nil
}

func (s *InMemoryAccountStore) GetPasswordReset(_ context.Context, resetID string) (PasswordResetToken, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.resets[resetID]
	if !ok {
		return PasswordResetToken{}, ErrPasswordResetInvalid
	}
	return r, nil
}

func (s *InMemoryAccountStore) UpdatePasswordReset(_ context.Context, r PasswordResetToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.resets[r.ResetID]; !ok {
		return ErrPasswordResetInvalid
	}
	s.resets[r.ResetID] = r
	return nil
}

func (s *InMemoryAccountStore) ListUsers(_ context.Context, tenantID string, role AccountRole, status AccountStatus) ([]UserAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]UserAccount, 0)
	for _, u := range s.users {
		if tenantID != "" && u.TenantID != tenantID {
			continue
		}
		if role != "" && u.Role != role {
			continue
		}
		if status != "" && u.Status != status {
			continue
		}
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *InMemoryAccountStore) UpdateUser(_ context.Context, u UserAccount) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[u.UserID]; !ok {
		return ErrAccountNotFound
	}
	s.users[u.UserID] = u
	return nil
}

func (s *InMemoryAccountStore) CreateInvite(_ context.Context, inv UserInvite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invites[inv.InviteID] = inv
	return nil
}

func (s *InMemoryAccountStore) GetInvite(_ context.Context, inviteID string) (UserInvite, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	inv, ok := s.invites[inviteID]
	if !ok {
		return UserInvite{}, ErrInviteNotFound
	}
	return inv, nil
}

func (s *InMemoryAccountStore) ListInvites(_ context.Context, tenantID string) ([]UserInvite, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]UserInvite, 0)
	for _, inv := range s.invites {
		if tenantID != "" && inv.TenantID != tenantID {
			continue
		}
		out = append(out, inv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *InMemoryAccountStore) UpdateInvite(_ context.Context, inv UserInvite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.invites[inv.InviteID]; !ok {
		return ErrInviteNotFound
	}
	s.invites[inv.InviteID] = inv
	return nil
}

func (s *InMemoryAccountStore) CreateDeveloperToken(_ context.Context, tok DeveloperToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[tok.TokenID] = tok
	return nil
}

func (s *InMemoryAccountStore) GetDeveloperTokenByHash(_ context.Context, tokenHash string) (DeveloperToken, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, tok := range s.tokens {
		if tok.TokenHash == tokenHash {
			return tok, nil
		}
	}
	return DeveloperToken{}, ErrDeveloperTokenInvalid
}

func (s *InMemoryAccountStore) ListDeveloperTokens(_ context.Context, tenantID, userID string) ([]DeveloperToken, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]DeveloperToken, 0)
	for _, tok := range s.tokens {
		if tenantID != "" && tok.TenantID != tenantID {
			continue
		}
		if userID != "" && tok.UserID != userID {
			continue
		}
		out = append(out, tok)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *InMemoryAccountStore) UpdateDeveloperToken(_ context.Context, tok DeveloperToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tokens[tok.TokenID]; !ok {
		return ErrDeveloperTokenInvalid
	}
	s.tokens[tok.TokenID] = tok
	return nil
}

func (s *InMemoryAccountStore) CreateAccessRequest(_ context.Context, req AccessRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests[req.RequestID] = req
	return nil
}

func (s *InMemoryAccountStore) GetAccessRequest(_ context.Context, requestID string) (AccessRequest, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	req, ok := s.requests[requestID]
	if !ok {
		return AccessRequest{}, ErrAccessRequestNotFound
	}
	return req, nil
}

func (s *InMemoryAccountStore) ListAccessRequests(_ context.Context, tenantID string, status AccessRequestStatus) ([]AccessRequest, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AccessRequest, 0)
	for _, req := range s.requests {
		if tenantID != "" && req.TenantID != tenantID {
			continue
		}
		if status != "" && req.Status != status {
			continue
		}
		out = append(out, req)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *InMemoryAccountStore) UpdateAccessRequest(_ context.Context, req AccessRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.requests[req.RequestID]; !ok {
		return ErrAccessRequestNotFound
	}
	s.requests[req.RequestID] = req
	return nil
}

// AccountService coordinates tenant invitations, login, developer tokens, disabling with pe revocation,
// and employee module access requests.
type AccountService struct {
	accounts AccountStore
	epochs   AuthStore
	sessions SessionStore
	now      func() time.Time
}

// NewAccountService constructs an AccountService. epochs may be nil in isolated unit tests.
func NewAccountService(accounts AccountStore, epochs AuthStore) *AccountService {
	return &AccountService{
		accounts: accounts,
		epochs:   epochs,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// SetSessionStore wires SessionStore so disabling or demoting a user immediately revokes active sessions.
func (svc *AccountService) SetSessionStore(ss SessionStore) {
	svc.sessions = ss
}

// HashToken returns the hex-encoded SHA-256 digest of a raw invite or developer token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func generatePrefixedToken(prefix string, numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}

// IssueInviteInput configures a new one-time tenant invite.
type IssueInviteInput struct {
	TenantID    string
	Email       string
	DisplayName string
	Role        AccountRole
	OrgNodeID   string
	InvitedBy   string
	TTL         time.Duration
}

// IssueInvite creates a one-time invitation link with zero plaintext passwords stored.
func (svc *AccountService) IssueInvite(ctx context.Context, in IssueInviteInput) (InviteIssueResult, error) {
	tenantID := strings.TrimSpace(in.TenantID)
	normEmail := strings.ToLower(strings.TrimSpace(in.Email))
	if tenantID == "" || normEmail == "" {
		return InviteIssueResult{}, errors.New("auth: tenant_id and email are required")
	}
	parsedAddr, err := mail.ParseAddress(normEmail)
	if err != nil || parsedAddr.Address != normEmail || !strings.Contains(normEmail, ".") {
		return InviteIssueResult{}, errors.New("auth: valid email address is required")
	}
	if !in.Role.Valid() {
		return InviteIssueResult{}, fmt.Errorf("auth: invalid role %q", in.Role)
	}
	// Prevent dead invites for emails that already have an account in this tenant.
	if _, err := svc.accounts.GetUserByEmail(ctx, tenantID, normEmail); err == nil {
		return InviteIssueResult{}, ErrAccountAlreadyExists
	}

	ttl := in.TTL
	if ttl <= 0 {
		ttl = 72 * time.Hour
	}

	inviteID, err := generatePrefixedToken("inv_", 8)
	if err != nil {
		return InviteIssueResult{}, err
	}
	rawToken, err := generatePrefixedToken("invtok_", 24)
	if err != nil {
		return InviteIssueResult{}, err
	}

	now := svc.now()
	// Revoke any earlier pending invites for the same email in this tenant.
	if existingInvites, err := svc.accounts.ListInvites(ctx, tenantID); err == nil {
		for _, prev := range existingInvites {
			if strings.ToLower(prev.Email) == normEmail && prev.AcceptedAt == nil && prev.RevokedAt == nil {
				prev.RevokedAt = &now
				_ = svc.accounts.UpdateInvite(ctx, prev)
			}
		}
	}

	inv := UserInvite{
		InviteID:    inviteID,
		TenantID:    tenantID,
		Email:       normEmail,
		DisplayName: strings.TrimSpace(in.DisplayName),
		Role:        in.Role,
		OrgNodeID:   strings.TrimSpace(in.OrgNodeID),
		TokenHash:   HashToken(rawToken),
		InvitedBy:   strings.TrimSpace(in.InvitedBy),
		ExpiresAt:   now.Add(ttl),
		CreatedAt:   now,
	}
	if err := svc.accounts.CreateInvite(ctx, inv); err != nil {
		return InviteIssueResult{}, err
	}
	return InviteIssueResult{
		Invite:      inv,
		InviteToken: rawToken,
		InviteURL:   fmt.Sprintf("/hub/?tenant_id=%s&invite_id=%s&token=%s", inv.TenantID, inv.InviteID, rawToken),
	}, nil
}

// InspectInvite verifies a one-time invite token without consuming it and returns safe preview metadata.
func (svc *AccountService) InspectInvite(ctx context.Context, inviteID, rawToken string) (InvitePreview, error) {
	inv, err := svc.accounts.GetInvite(ctx, strings.TrimSpace(inviteID))
	if err != nil {
		return InvitePreview{}, ErrInviteInvalid
	}
	now := svc.now()
	if inv.AcceptedAt != nil || inv.RevokedAt != nil || now.After(inv.ExpiresAt) {
		return InvitePreview{}, ErrInviteInvalid
	}
	if subtle.ConstantTimeCompare([]byte(HashToken(rawToken)), []byte(inv.TokenHash)) != 1 {
		return InvitePreview{}, ErrInviteInvalid
	}
	return InvitePreview{
		InviteID:    inv.InviteID,
		TenantID:    inv.TenantID,
		Email:       inv.Email,
		DisplayName: inv.DisplayName,
		Role:        inv.Role,
		Status:      "pending",
		ExpiresAt:   inv.ExpiresAt,
	}, nil
}

// ResendInvite revokes an existing unaccepted invite in tenantID and issues a fresh one-time invite link.
func (svc *AccountService) ResendInvite(ctx context.Context, tenantID, inviteID, actorID string, ttl time.Duration) (InviteIssueResult, error) {
	inv, err := svc.accounts.GetInvite(ctx, strings.TrimSpace(inviteID))
	if err != nil || (tenantID != "" && inv.TenantID != tenantID) {
		return InviteIssueResult{}, ErrInviteNotFound
	}
	if inv.AcceptedAt != nil {
		return InviteIssueResult{}, ErrInviteAlreadyAccepted
	}
	now := svc.now()
	if inv.RevokedAt == nil {
		inv.RevokedAt = &now
		if err := svc.accounts.UpdateInvite(ctx, inv); err != nil {
			return InviteIssueResult{}, err
		}
	}
	invitedBy := strings.TrimSpace(actorID)
	if invitedBy == "" {
		invitedBy = inv.InvitedBy
	}
	return svc.IssueInvite(ctx, IssueInviteInput{
		TenantID:    inv.TenantID,
		Email:       inv.Email,
		DisplayName: inv.DisplayName,
		Role:        inv.Role,
		OrgNodeID:   inv.OrgNodeID,
		InvitedBy:   invitedBy,
		TTL:         ttl,
	})
}

// SyncExternalAdminInvite persists an invite pre-created by FDE Ops (carrying only token_hash).
// Returns created=false when invite_id already exists (idempotent).
func (svc *AccountService) SyncExternalAdminInvite(ctx context.Context, inv UserInvite) (created bool, err error) {
	if strings.TrimSpace(inv.InviteID) == "" || strings.TrimSpace(inv.TenantID) == "" ||
		strings.TrimSpace(inv.Email) == "" || strings.TrimSpace(inv.TokenHash) == "" {
		return false, errors.New("auth: invite_id, tenant_id, email, and token_hash are required")
	}
	if _, err := svc.accounts.GetInvite(ctx, inv.InviteID); err == nil {
		return false, nil
	}
	if ensurer, ok := svc.accounts.(TenantRootEnsurer); ok {
		if err := ensurer.EnsureTenantRootNode(ctx, inv.TenantID); err != nil {
			return false, err
		}
	}
	inv.Email = strings.ToLower(strings.TrimSpace(inv.Email))
	if !inv.Role.Valid() {
		inv.Role = RoleTenantAdmin
	}
	if inv.InvitedBy == "" {
		inv.InvitedBy = "platform-ops"
	}
	if inv.CreatedAt.IsZero() {
		inv.CreatedAt = svc.now()
	}
	if err := svc.accounts.CreateInvite(ctx, inv); err != nil {
		return false, err
	}
	return true, nil
}

// ProvisionExternalAdmin creates an active tenant_admin account from an approved registration
// using the pre-hashed bcrypt password synced via HMAC from FDE Ops (zero plaintext passwords).
// Returns created=false when the email already exists in tenantID (idempotent).
func (svc *AccountService) ProvisionExternalAdmin(ctx context.Context, tenantID, email, displayName, passwordHash string) (UserAccount, bool, error) {
	tenantID = strings.TrimSpace(tenantID)
	normEmail := strings.ToLower(strings.TrimSpace(email))
	if tenantID == "" || normEmail == "" || strings.TrimSpace(passwordHash) == "" {
		return UserAccount{}, false, errors.New("auth: tenant_id, email, and password_hash are required")
	}
	if existing, err := svc.accounts.GetUserByEmail(ctx, tenantID, normEmail); err == nil {
		return existing, false, nil
	}
	if ensurer, ok := svc.accounts.(TenantRootEnsurer); ok {
		if err := ensurer.EnsureTenantRootNode(ctx, tenantID); err != nil {
			return UserAccount{}, false, err
		}
	}
	userID, err := generatePrefixedToken("usr_", 8)
	if err != nil {
		return UserAccount{}, false, err
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		name = normEmail
	}
	now := svc.now()
	user := UserAccount{
		UserID:       userID,
		TenantID:     tenantID,
		Email:        normEmail,
		DisplayName:  name,
		PasswordHash: strings.TrimSpace(passwordHash),
		Role:         RoleTenantAdmin,
		Status:       AccountStatusActive,
		AuthSource:   AuthSourceLocal,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := svc.accounts.CreateUser(ctx, user); err != nil {
		return UserAccount{}, false, err
	}
	return user, true, nil
}

// AcceptInvite validates a one-time invite token, hashes the chosen password, and activates the user.
func (svc *AccountService) AcceptInvite(ctx context.Context, inviteID, rawToken, displayName, password string) (UserAccount, error) {
	inv, err := svc.accounts.GetInvite(ctx, strings.TrimSpace(inviteID))
	if err != nil {
		return UserAccount{}, ErrInviteInvalid
	}
	now := svc.now()
	if inv.AcceptedAt != nil || inv.RevokedAt != nil || now.After(inv.ExpiresAt) {
		return UserAccount{}, ErrInviteInvalid
	}
	if subtle.ConstantTimeCompare([]byte(HashToken(rawToken)), []byte(inv.TokenHash)) != 1 {
		return UserAccount{}, ErrInviteInvalid
	}
	if len(password) < 8 {
		return UserAccount{}, errors.New("auth: password must be at least 8 characters")
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return UserAccount{}, fmt.Errorf("auth: hash password: %w", err)
	}
	userID, err := generatePrefixedToken("usr_", 8)
	if err != nil {
		return UserAccount{}, err
	}

	name := strings.TrimSpace(displayName)
	if name == "" {
		name = inv.DisplayName
	}
	if name == "" {
		name = inv.Email
	}

	user := UserAccount{
		UserID:       userID,
		TenantID:     inv.TenantID,
		Email:        inv.Email,
		DisplayName:  name,
		PasswordHash: string(pwHash),
		Role:         inv.Role,
		Status:       AccountStatusActive,
		AuthSource:   AuthSourceLocal,
		OrgNodeID:    inv.OrgNodeID,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := svc.accounts.CreateUser(ctx, user); err != nil {
		return UserAccount{}, err
	}

	inv.AcceptedAt = &now
	if err := svc.accounts.UpdateInvite(ctx, inv); err != nil {
		return UserAccount{}, err
	}
	return user, nil
}

// RevokeInvite invalidates an unused invite.
func (svc *AccountService) RevokeInvite(ctx context.Context, inviteID string) error {
	inv, err := svc.accounts.GetInvite(ctx, inviteID)
	if err != nil {
		return err
	}
	if inv.AcceptedAt != nil {
		return ErrInviteInvalid
	}
	now := svc.now()
	inv.RevokedAt = &now
	return svc.accounts.UpdateInvite(ctx, inv)
}

// ResolveTenantForEmail returns the tenant_id when email matches exactly one user account.
// If multiple tenants match, ErrTenantRequired is returned without leaking tenant IDs.
func (svc *AccountService) ResolveTenantForEmail(ctx context.Context, email string) (string, error) {
	finder, ok := svc.accounts.(EmailUserFinder)
	if !ok {
		return "default", nil
	}
	matches, err := finder.ListUsersByEmail(ctx, email)
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", ErrInvalidCredentials
	}
	if len(matches) > 1 {
		return "", ErrTenantRequired
	}
	return matches[0].TenantID, nil
}

// ChangePassword lets an authenticated user change their password, revoking all sessions and bumping pe.
func (svc *AccountService) ChangePassword(ctx context.Context, userID, currentPassword, newPassword string) (int64, error) {
	u, err := svc.accounts.GetUser(ctx, userID)
	if err != nil {
		return 0, ErrAccountNotFound
	}
	if u.Status == AccountStatusDisabled {
		return 0, ErrAccountDisabled
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(currentPassword)); err != nil {
		return 0, ErrCurrentPasswordWrong
	}
	if len(newPassword) < 8 {
		return 0, errors.New("auth: password must be at least 8 characters")
	}
	pwHash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return 0, fmt.Errorf("auth: hash password: %w", err)
	}
	now := svc.now()
	u.PasswordHash = string(pwHash)
	u.UpdatedAt = now
	if err := svc.accounts.UpdateUser(ctx, u); err != nil {
		return 0, err
	}
	return svc.cascadeRevokeUser(ctx, u, now)
}

// IssuePasswordReset issues a one-time password reset link for a user inside tenantID.
func (svc *AccountService) IssuePasswordReset(ctx context.Context, tenantID, userID, issuedBy string, ttl time.Duration) (PasswordResetResult, error) {
	rs, ok := svc.accounts.(PasswordResetStore)
	if !ok {
		return PasswordResetResult{}, errors.New("auth: account store does not support password resets")
	}
	u, err := svc.accounts.GetUser(ctx, userID)
	if err != nil || (tenantID != "" && u.TenantID != tenantID) {
		return PasswordResetResult{}, ErrAccountNotFound
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	resetID, err := generatePrefixedToken("rst_", 8)
	if err != nil {
		return PasswordResetResult{}, err
	}
	rawToken, err := generatePrefixedToken("rsttok_", 24)
	if err != nil {
		return PasswordResetResult{}, err
	}
	now := svc.now()
	rec := PasswordResetToken{
		ResetID:   resetID,
		TenantID:  u.TenantID,
		UserID:    u.UserID,
		TokenHash: HashToken(rawToken),
		IssuedBy:  strings.TrimSpace(issuedBy),
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	if err := rs.CreatePasswordReset(ctx, rec); err != nil {
		return PasswordResetResult{}, err
	}
	return PasswordResetResult{
		Reset:      rec,
		ResetToken: rawToken,
		ResetURL:   fmt.Sprintf("/hub/?reset_id=%s&token=%s", resetID, rawToken),
	}, nil
}

// InspectPasswordReset validates a one-time reset token without consuming it.
func (svc *AccountService) InspectPasswordReset(ctx context.Context, resetID, rawToken string) (PasswordResetPreview, error) {
	rs, ok := svc.accounts.(PasswordResetStore)
	if !ok {
		return PasswordResetPreview{}, ErrPasswordResetInvalid
	}
	rec, err := rs.GetPasswordReset(ctx, strings.TrimSpace(resetID))
	if err != nil {
		return PasswordResetPreview{}, ErrPasswordResetInvalid
	}
	now := svc.now()
	if rec.UsedAt != nil || rec.RevokedAt != nil || now.After(rec.ExpiresAt) {
		return PasswordResetPreview{}, ErrPasswordResetInvalid
	}
	if subtle.ConstantTimeCompare([]byte(HashToken(rawToken)), []byte(rec.TokenHash)) != 1 {
		return PasswordResetPreview{}, ErrPasswordResetInvalid
	}
	u, err := svc.accounts.GetUser(ctx, rec.UserID)
	if err != nil {
		return PasswordResetPreview{}, ErrPasswordResetInvalid
	}
	return PasswordResetPreview{
		ResetID:   rec.ResetID,
		TenantID:  rec.TenantID,
		Email:     u.Email,
		ExpiresAt: rec.ExpiresAt,
	}, nil
}

// ConfirmPasswordReset consumes a one-time reset token, updates the password, revokes all sessions, and bumps pe.
func (svc *AccountService) ConfirmPasswordReset(ctx context.Context, resetID, rawToken, newPassword string) error {
	rs, ok := svc.accounts.(PasswordResetStore)
	if !ok {
		return ErrPasswordResetInvalid
	}
	rec, err := rs.GetPasswordReset(ctx, strings.TrimSpace(resetID))
	if err != nil {
		return ErrPasswordResetInvalid
	}
	now := svc.now()
	if rec.UsedAt != nil || rec.RevokedAt != nil || now.After(rec.ExpiresAt) {
		return ErrPasswordResetInvalid
	}
	if subtle.ConstantTimeCompare([]byte(HashToken(rawToken)), []byte(rec.TokenHash)) != 1 {
		return ErrPasswordResetInvalid
	}
	if len(newPassword) < 8 {
		return errors.New("auth: password must be at least 8 characters")
	}
	u, err := svc.accounts.GetUser(ctx, rec.UserID)
	if err != nil {
		return ErrPasswordResetInvalid
	}
	pwHash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("auth: hash password: %w", err)
	}
	u.PasswordHash = string(pwHash)
	u.UpdatedAt = now
	if err := svc.accounts.UpdateUser(ctx, u); err != nil {
		return err
	}
	rec.UsedAt = &now
	if err := rs.UpdatePasswordReset(ctx, rec); err != nil {
		return err
	}
	_, err = svc.cascadeRevokeUser(ctx, u, now)
	return err
}

// AuthenticateLocal verifies tenant email + password and updates last_login_at.
func (svc *AccountService) AuthenticateLocal(ctx context.Context, tenantID, email, password string) (UserAccount, error) {
	u, err := svc.accounts.GetUserByEmail(ctx, tenantID, email)
	if err != nil {
		return UserAccount{}, ErrInvalidCredentials
	}
	if u.Status == AccountStatusDisabled {
		return UserAccount{}, ErrAccountDisabled
	}
	if u.PasswordHash == "" {
		return UserAccount{}, ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return UserAccount{}, ErrInvalidCredentials
	}
	now := svc.now()
	u.LastLoginAt = &now
	u.UpdatedAt = now
	_ = svc.accounts.UpdateUser(ctx, u)
	return u, nil
}

// DisableUser disables a tenant user, revokes all their developer tokens, and bumps pe immediately.
func (svc *AccountService) DisableUser(ctx context.Context, userID string) (UserAccount, int64, error) {
	u, err := svc.accounts.GetUser(ctx, userID)
	if err != nil {
		return UserAccount{}, 0, err
	}
	now := svc.now()
	u.Status = AccountStatusDisabled
	u.UpdatedAt = now
	if err := svc.accounts.UpdateUser(ctx, u); err != nil {
		return UserAccount{}, 0, err
	}

	// Revoke all active Studio developer tokens, sessions, and bump pe immediately.
	newEpoch, err := svc.cascadeRevokeUser(ctx, u, now)
	if err != nil {
		return u, 0, fmt.Errorf("auth: bump policy epoch: %w", err)
	}
	return u, newEpoch, nil
}

// IssueDeveloperToken creates a revocable FDE Studio submit token (fdetok_*).
func (svc *AccountService) IssueDeveloperToken(ctx context.Context, userID, name string, scopes []string, ttl time.Duration) (DeveloperTokenResult, error) {
	u, err := svc.accounts.GetUser(ctx, userID)
	if err != nil {
		return DeveloperTokenResult{}, err
	}
	if u.Status != AccountStatusActive {
		return DeveloperTokenResult{}, ErrAccountDisabled
	}
	if len(scopes) == 0 {
		scopes = []string{"pack:submit", "catalog:read"}
	}
	if ttl <= 0 {
		ttl = 30 * 24 * time.Hour
	}

	tokenID, err := generatePrefixedToken("dtok_", 8)
	if err != nil {
		return DeveloperTokenResult{}, err
	}
	raw, err := generatePrefixedToken("fdetok_", 24)
	if err != nil {
		return DeveloperTokenResult{}, err
	}

	now := svc.now()
	tok := DeveloperToken{
		TokenID:   tokenID,
		TenantID:  u.TenantID,
		UserID:    u.UserID,
		Name:      strings.TrimSpace(name),
		TokenHash: HashToken(raw),
		Scopes:    scopes,
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	if err := svc.accounts.CreateDeveloperToken(ctx, tok); err != nil {
		return DeveloperTokenResult{}, err
	}
	return DeveloperTokenResult{
		Token:          tok,
		PlaintextToken: raw,
	}, nil
}

// VerifyDeveloperToken checks a plaintext fdetok_* token and ensures the owning account is active.
func (svc *AccountService) VerifyDeveloperToken(ctx context.Context, rawToken string) (DeveloperToken, UserAccount, error) {
	tok, err := svc.accounts.GetDeveloperTokenByHash(ctx, HashToken(rawToken))
	if err != nil {
		return DeveloperToken{}, UserAccount{}, ErrDeveloperTokenInvalid
	}
	now := svc.now()
	if tok.RevokedAt != nil || now.After(tok.ExpiresAt) {
		return DeveloperToken{}, UserAccount{}, ErrDeveloperTokenInvalid
	}
	u, err := svc.accounts.GetUser(ctx, tok.UserID)
	if err != nil || u.Status != AccountStatusActive {
		return DeveloperToken{}, UserAccount{}, ErrDeveloperTokenInvalid
	}
	tok.LastUsedAt = &now
	_ = svc.accounts.UpdateDeveloperToken(ctx, tok)
	return tok, u, nil
}

// SubmitAccessRequest records a member's request for access to a business module.
func (svc *AccountService) SubmitAccessRequest(ctx context.Context, userID, moduleID string, actions []string, reason string) (AccessRequest, error) {
	u, err := svc.accounts.GetUser(ctx, userID)
	if err != nil {
		return AccessRequest{}, err
	}
	if u.Status != AccountStatusActive {
		return AccessRequest{}, ErrAccountDisabled
	}
	if strings.TrimSpace(moduleID) == "" {
		return AccessRequest{}, errors.New("auth: module_id is required")
	}
	if len(actions) == 0 {
		actions = []string{"read"}
	}
	reqID, err := generatePrefixedToken("areq_", 8)
	if err != nil {
		return AccessRequest{}, err
	}
	req := AccessRequest{
		RequestID:        reqID,
		TenantID:         u.TenantID,
		UserID:           u.UserID,
		ModuleID:         strings.TrimSpace(moduleID),
		RequestedActions: actions,
		Reason:           strings.TrimSpace(reason),
		Status:           AccessRequestPending,
		CreatedAt:        svc.now(),
	}
	if err := svc.accounts.CreateAccessRequest(ctx, req); err != nil {
		return AccessRequest{}, err
	}
	return req, nil
}

// UpdateUser updates role, org_node_id, display_name, or status within tenantID.
// Demoting role or disabling status cascades to revoke developer tokens, active sessions, and bump pe.
func (svc *AccountService) UpdateUser(ctx context.Context, tenantID, userID, actorID string, in UpdateUserInput) (UserAccount, int64, error) {
	u, err := svc.accounts.GetUser(ctx, userID)
	if err != nil || (tenantID != "" && u.TenantID != tenantID) {
		return UserAccount{}, 0, ErrAccountNotFound
	}
	if in.Status != nil && *in.Status == AccountStatusDisabled {
		if actorID != "" && u.UserID == actorID {
			return UserAccount{}, 0, ErrSelfDisableForbidden
		}
		if u.Role == RoleTenantAdmin && u.Status == AccountStatusActive {
			if svc.isLastActiveTenantAdmin(ctx, u.TenantID, u.UserID) {
				return UserAccount{}, 0, ErrLastAdminForbidden
			}
		}
	}
	if in.Role != nil && *in.Role != RoleTenantAdmin && u.Role == RoleTenantAdmin && u.Status == AccountStatusActive {
		if svc.isLastActiveTenantAdmin(ctx, u.TenantID, u.UserID) {
			return UserAccount{}, 0, ErrLastAdminForbidden
		}
	}

	revoke := false
	if in.DisplayName != nil && strings.TrimSpace(*in.DisplayName) != "" {
		u.DisplayName = strings.TrimSpace(*in.DisplayName)
	}
	if in.OrgNodeID != nil {
		u.OrgNodeID = strings.TrimSpace(*in.OrgNodeID)
	}
	if in.Role != nil {
		if !in.Role.Valid() {
			return UserAccount{}, 0, fmt.Errorf("auth: invalid role %q", *in.Role)
		}
		if *in.Role != u.Role {
			u.Role = *in.Role
			revoke = true
		}
	}
	if in.Status != nil {
		switch *in.Status {
		case AccountStatusActive, AccountStatusDisabled, AccountStatusInvited:
			u.Status = *in.Status
			if *in.Status == AccountStatusDisabled {
				revoke = true
			}
		default:
			return UserAccount{}, 0, fmt.Errorf("auth: invalid status %q", *in.Status)
		}
	}
	now := svc.now()
	u.UpdatedAt = now
	if err := svc.accounts.UpdateUser(ctx, u); err != nil {
		return UserAccount{}, 0, err
	}

	var newEpoch int64
	if revoke {
		newEpoch, err = svc.cascadeRevokeUser(ctx, u, now)
		if err != nil {
			return u, 0, err
		}
	}
	return u, newEpoch, nil
}

func (svc *AccountService) isLastActiveTenantAdmin(ctx context.Context, tenantID, userID string) bool {
	admins, err := svc.accounts.ListUsers(ctx, tenantID, RoleTenantAdmin, AccountStatusActive)
	if err != nil {
		return false
	}
	for _, a := range admins {
		if a.UserID != userID {
			return false
		}
	}
	return true
}

func (svc *AccountService) cascadeRevokeUser(ctx context.Context, u UserAccount, now time.Time) (int64, error) {
	if toks, err := svc.accounts.ListDeveloperTokens(ctx, u.TenantID, u.UserID); err == nil {
		for _, tok := range toks {
			if tok.RevokedAt == nil {
				tok.RevokedAt = &now
				_ = svc.accounts.UpdateDeveloperToken(ctx, tok)
			}
		}
	}
	if svc.sessions != nil {
		_ = svc.sessions.RevokeAllForUser(ctx, u.UserID, now)
	}
	if svc.epochs != nil {
		return svc.epochs.IncrementPolicyEpoch(ctx, u.UserID)
	}
	return 0, nil
}

// RevokeDeveloperToken revokes a single developer token belonging to tenantID.
func (svc *AccountService) RevokeDeveloperToken(ctx context.Context, tenantID, tokenID string) error {
	toks, err := svc.accounts.ListDeveloperTokens(ctx, tenantID, "")
	if err != nil {
		return err
	}
	for _, tok := range toks {
		if tok.TokenID == tokenID {
			now := svc.now()
			tok.RevokedAt = &now
			return svc.accounts.UpdateDeveloperToken(ctx, tok)
		}
	}
	return ErrDeveloperTokenInvalid
}

// ListMyAccessRequests returns access requests submitted by a single user inside tenantID.
func (svc *AccountService) ListMyAccessRequests(ctx context.Context, tenantID, userID string) ([]AccessRequest, error) {
	all, err := svc.accounts.ListAccessRequests(ctx, tenantID, "")
	if err != nil {
		return nil, err
	}
	out := make([]AccessRequest, 0)
	for _, req := range all {
		if req.UserID == userID {
			out = append(out, req)
		}
	}
	return out, nil
}

// DecideAccessRequest approves or rejects a pending access request.
// When approved on a store supporting org_grants, the grant is persisted atomically.
func (svc *AccountService) DecideAccessRequest(ctx context.Context, requestID, decidedBy string, approve bool) (AccessRequest, error) {
	req, err := svc.accounts.GetAccessRequest(ctx, requestID)
	if err != nil {
		return AccessRequest{}, err
	}
	if req.Status != AccessRequestPending {
		return AccessRequest{}, ErrAccessRequestDecided
	}
	now := svc.now()
	req.DecidedBy = strings.TrimSpace(decidedBy)
	req.DecidedAt = &now
	if approve {
		req.Status = AccessRequestApproved
		if approver, ok := svc.accounts.(AccessRequestGrantApprover); ok {
			if err := approver.ApproveAccessRequestWithGrant(ctx, req); err != nil {
				return AccessRequest{}, err
			}
			return req, nil
		}
	} else {
		req.Status = AccessRequestRejected
	}
	if err := svc.accounts.UpdateAccessRequest(ctx, req); err != nil {
		return AccessRequest{}, err
	}
	return req, nil
}
