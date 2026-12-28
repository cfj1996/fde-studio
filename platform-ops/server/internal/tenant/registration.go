package tenant

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

var (
	ErrRegistrationInvalid = errors.New("tenant: registration link is invalid, expired, or already used")
	ErrRegistrationState   = errors.New("tenant: invalid registration status transition")
)

// CreateRegistrationInput describes the initial company_name + email registration step.
type CreateRegistrationInput struct {
	CompanyName string
	Email       string
	Source      string
	TTL         time.Duration
}

// RegistrationIssueResult returns the persisted registration metadata plus the one-time token & link.
type RegistrationIssueResult struct {
	Registration  store.EnterpriseRegistration `json:"registration"`
	RegisterToken string                       `json:"register_token"` // Returned ONCE; only SHA-256 hash is persisted.
	RegisterURL   string                       `json:"register_url"`
}

// RegistrationPreview contains safe public metadata returned only when a valid registration token is supplied.
type RegistrationPreview struct {
	RegID       string    `json:"reg_id"`
	CompanyName string    `json:"company_name"`
	Email       string    `json:"email"`
	Status      string    `json:"status"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// ApproveRegistrationInput allows the vendor operator to customize tenant plan & budgets upon approval.
type ApproveRegistrationInput struct {
	Plan             string
	SeatLimit        int
	KeyMode          string
	DailyBudgetUSD   float64
	MonthlyBudgetUSD float64
	DailyTokenLimit  int64
}

// ApproveRegistrationResult returns the approved registration, provisioned tenant, and one-time gateway key.
type ApproveRegistrationResult struct {
	Registration store.EnterpriseRegistration `json:"registration"`
	Tenant       store.Tenant                 `json:"tenant"`
	GatewayKey   string                       `json:"gateway_key"` // Shown ONCE on approval.
}

func (s *Service) regStore() (store.RegistrationStore, error) {
	rs, ok := s.store.(store.RegistrationStore)
	if !ok {
		return nil, errors.New("tenant: underlying store does not implement RegistrationStore")
	}
	return rs, nil
}

// CreateRegistration records a new company_name + email registration and returns a one-time register link.
func (s *Service) CreateRegistration(ctx context.Context, in CreateRegistrationInput) (*RegistrationIssueResult, error) {
	rs, err := s.regStore()
	if err != nil {
		return nil, err
	}
	company := strings.TrimSpace(in.CompanyName)
	if company == "" {
		return nil, fmt.Errorf("%w: company_name is required", ErrInvalidInput)
	}
	normEmail := strings.ToLower(strings.TrimSpace(in.Email))
	parsed, err := mail.ParseAddress(normEmail)
	if err != nil || parsed.Address != normEmail || !strings.Contains(normEmail, ".") {
		return nil, fmt.Errorf("%w: valid email is required", ErrInvalidInput)
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = store.RegistrationSourceSelfService
	}
	if source != store.RegistrationSourceSelfService && source != store.RegistrationSourceOpsAssisted {
		return nil, fmt.Errorf("%w: unsupported registration source %q", ErrInvalidInput, source)
	}
	ttl := in.TTL
	if ttl <= 0 {
		ttl = 72 * time.Hour
	}

	regID, err := crypto.GeneratePrefixedToken("reg_", 8)
	if err != nil {
		return nil, fmt.Errorf("tenant: generate reg_id: %w", err)
	}
	rawToken, err := crypto.GeneratePrefixedToken("regtok_", 24)
	if err != nil {
		return nil, fmt.Errorf("tenant: generate register token: %w", err)
	}

	now := s.now().UTC()
	reg := store.EnterpriseRegistration{
		RegID:       regID,
		CompanyName: company,
		Email:       normEmail,
		TokenHash:   crypto.HashToken(rawToken),
		Source:      source,
		Status:      store.RegistrationStatusLinkIssued,
		ExpiresAt:   now.Add(ttl),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := rs.CreateRegistration(ctx, reg); err != nil {
		return nil, err
	}
	return &RegistrationIssueResult{
		Registration:  reg,
		RegisterToken: rawToken,
		RegisterURL:   fmt.Sprintf("/hub/?reg_id=%s&token=%s", reg.RegID, rawToken),
	}, nil
}

// InspectRegistration validates a one-time register link without consuming it.
func (s *Service) InspectRegistration(ctx context.Context, regID, rawToken string) (*RegistrationPreview, error) {
	rs, err := s.regStore()
	if err != nil {
		return nil, err
	}
	reg, err := rs.GetRegistration(ctx, strings.TrimSpace(regID))
	if err != nil {
		return nil, ErrRegistrationInvalid
	}
	now := s.now().UTC()
	if reg.Status != store.RegistrationStatusLinkIssued || now.After(reg.ExpiresAt) {
		return nil, ErrRegistrationInvalid
	}
	if subtle.ConstantTimeCompare([]byte(crypto.HashToken(rawToken)), []byte(reg.TokenHash)) != 1 {
		return nil, ErrRegistrationInvalid
	}
	return &RegistrationPreview{
		RegID:       reg.RegID,
		CompanyName: reg.CompanyName,
		Email:       reg.Email,
		Status:      reg.Status,
		ExpiresAt:   reg.ExpiresAt,
	}, nil
}

// CompleteRegistration validates the one-time link, hashes the chosen password (bcrypt),
// and transitions the registration to pending_review. The user CANNOT log in until approved.
func (s *Service) CompleteRegistration(ctx context.Context, regID, rawToken, displayName, password string) (store.EnterpriseRegistration, error) {
	rs, err := s.regStore()
	if err != nil {
		return store.EnterpriseRegistration{}, err
	}
	reg, err := rs.GetRegistration(ctx, strings.TrimSpace(regID))
	if err != nil {
		return store.EnterpriseRegistration{}, ErrRegistrationInvalid
	}
	now := s.now().UTC()
	if reg.Status != store.RegistrationStatusLinkIssued || now.After(reg.ExpiresAt) {
		return store.EnterpriseRegistration{}, ErrRegistrationInvalid
	}
	if subtle.ConstantTimeCompare([]byte(crypto.HashToken(rawToken)), []byte(reg.TokenHash)) != 1 {
		return store.EnterpriseRegistration{}, ErrRegistrationInvalid
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		return store.EnterpriseRegistration{}, fmt.Errorf("%w: display_name is required", ErrInvalidInput)
	}
	if len(password) < 8 {
		return store.EnterpriseRegistration{}, fmt.Errorf("%w: password must be at least 8 characters", ErrInvalidInput)
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return store.EnterpriseRegistration{}, fmt.Errorf("tenant: hash password: %w", err)
	}

	reg.DisplayName = name
	reg.PasswordHash = string(pwHash)
	reg.Status = store.RegistrationStatusPendingReview
	reg.RegisteredAt = &now
	reg.UpdatedAt = now
	if err := rs.UpdateRegistration(ctx, reg); err != nil {
		return store.EnterpriseRegistration{}, err
	}
	return reg, nil
}

// ResendRegistration rotates the one-time registration token for an uncompleted registration.
func (s *Service) ResendRegistration(ctx context.Context, regID string, ttl time.Duration) (*RegistrationIssueResult, error) {
	rs, err := s.regStore()
	if err != nil {
		return nil, err
	}
	reg, err := rs.GetRegistration(ctx, strings.TrimSpace(regID))
	if err != nil {
		return nil, err
	}
	if reg.Status != store.RegistrationStatusLinkIssued && reg.Status != store.RegistrationStatusRevoked {
		return nil, fmt.Errorf("%w: cannot resend registration in status %s", ErrRegistrationState, reg.Status)
	}
	if ttl <= 0 {
		ttl = 72 * time.Hour
	}
	rawToken, err := crypto.GeneratePrefixedToken("regtok_", 24)
	if err != nil {
		return nil, fmt.Errorf("tenant: generate register token: %w", err)
	}
	now := s.now().UTC()
	reg.TokenHash = crypto.HashToken(rawToken)
	reg.Status = store.RegistrationStatusLinkIssued
	reg.ExpiresAt = now.Add(ttl)
	reg.UpdatedAt = now
	if err := rs.UpdateRegistration(ctx, reg); err != nil {
		return nil, err
	}
	return &RegistrationIssueResult{
		Registration:  reg,
		RegisterToken: rawToken,
		RegisterURL:   fmt.Sprintf("/hub/?reg_id=%s&token=%s", reg.RegID, rawToken),
	}, nil
}

// ListRegistrations returns enterprise registrations ordered newest-first.
func (s *Service) ListRegistrations(ctx context.Context, status string) ([]store.EnterpriseRegistration, error) {
	rs, err := s.regStore()
	if err != nil {
		return nil, err
	}
	return rs.ListRegistrations(ctx, strings.TrimSpace(status))
}

// ApproveRegistration approves a pending_review registration, provisions a formal Tenant,
// and optionally syncs the pre-registered bcrypt password hash to Hub via HMAC to create the active tenant_admin.
func (s *Service) ApproveRegistration(ctx context.Context, regID, reviewer string, in ApproveRegistrationInput) (*ApproveRegistrationResult, error) {
	rs, err := s.regStore()
	if err != nil {
		return nil, err
	}
	reg, err := rs.GetRegistration(ctx, strings.TrimSpace(regID))
	if err != nil {
		return nil, err
	}
	if reg.Status != store.RegistrationStatusPendingReview {
		return nil, fmt.Errorf("%w: expected pending_review, got %s", ErrRegistrationState, reg.Status)
	}
	if reg.PasswordHash == "" {
		return nil, fmt.Errorf("%w: registration password hash missing", ErrRegistrationState)
	}

	provRes, err := s.ProvisionTenant(ctx, ProvisionRequest{
		Name:             reg.CompanyName,
		Plan:             in.Plan,
		SeatLimit:        in.SeatLimit,
		KeyMode:          in.KeyMode,
		DailyBudgetUSD:   in.DailyBudgetUSD,
		MonthlyBudgetUSD: in.MonthlyBudgetUSD,
		DailyTokenLimit:  in.DailyTokenLimit,
	})
	if err != nil {
		return nil, err
	}

	if s.hubURL != "" && s.hubSecret != "" {
		if err := s.syncProvisionedAdminToHub(ctx, provRes.Tenant.ID, reg); err != nil {
			return nil, fmt.Errorf("tenant: sync provisioned admin to hub: %w", err)
		}
	}

	now := s.now().UTC()
	reg.Status = store.RegistrationStatusApproved
	reg.TenantID = provRes.Tenant.ID
	reg.ReviewedBy = strings.TrimSpace(reviewer)
	reg.ReviewedAt = &now
	reg.UpdatedAt = now
	if err := rs.UpdateRegistration(ctx, reg); err != nil {
		return nil, err
	}

	return &ApproveRegistrationResult{
		Registration: reg,
		Tenant:       provRes.Tenant,
		GatewayKey:   provRes.GatewayKey,
	}, nil
}

// RejectRegistration marks a pending_review registration as rejected with an optional reason.
func (s *Service) RejectRegistration(ctx context.Context, regID, reviewer, reason string) (store.EnterpriseRegistration, error) {
	rs, err := s.regStore()
	if err != nil {
		return store.EnterpriseRegistration{}, err
	}
	reg, err := rs.GetRegistration(ctx, strings.TrimSpace(regID))
	if err != nil {
		return store.EnterpriseRegistration{}, err
	}
	if reg.Status != store.RegistrationStatusPendingReview {
		return store.EnterpriseRegistration{}, fmt.Errorf("%w: expected pending_review, got %s", ErrRegistrationState, reg.Status)
	}
	now := s.now().UTC()
	reg.Status = store.RegistrationStatusRejected
	reg.ReviewedBy = strings.TrimSpace(reviewer)
	reg.ReviewedAt = &now
	reg.RejectReason = strings.TrimSpace(reason)
	reg.UpdatedAt = now
	if err := rs.UpdateRegistration(ctx, reg); err != nil {
		return store.EnterpriseRegistration{}, err
	}
	return reg, nil
}

func (s *Service) syncProvisionedAdminToHub(ctx context.Context, tenantID string, reg store.EnterpriseRegistration) error {
	payload := map[string]any{
		"tenant_id":     tenantID,
		"email":         reg.Email,
		"display_name":  reg.DisplayName,
		"password_hash": reg.PasswordHash,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ts := strconv.FormatInt(s.now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(s.hubSecret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	sig := hex.EncodeToString(mac.Sum(nil))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.hubURL+"/internal/v1/onboarding/provision-admin", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Ops-Timestamp", ts)
	req.Header.Set("X-Ops-Signature", sig)

	client := s.hubHTTP
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("hub returned status %d", resp.StatusCode)
	}
	return nil
}
