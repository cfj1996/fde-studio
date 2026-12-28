package tenant

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

var (
	ErrTenantSuspended       = errors.New("tenant: suspended")
	ErrTenantExpired         = errors.New("tenant: subscription expired")
	ErrDailyBudgetExceeded   = errors.New("tenant: daily budget exceeded")
	ErrMonthlyBudgetExceeded = errors.New("tenant: monthly budget exceeded")
	ErrInvalidGatewayKey     = errors.New("tenant: invalid gateway credentials")
	ErrInvalidInput          = errors.New("tenant: invalid input")
)

// ProvisionRequest describes the inputs to provision a new enterprise tenant.
type ProvisionRequest struct {
	ID               string    `json:"id,omitempty"`
	Name             string    `json:"name"`
	Plan             string    `json:"plan"`
	SeatLimit        int       `json:"seat_limit"`
	KeyMode          string    `json:"key_mode,omitempty"`
	DailyBudgetUSD   float64   `json:"daily_budget_usd"`
	MonthlyBudgetUSD float64   `json:"monthly_budget_usd"`
	DailyTokenLimit  int64     `json:"daily_token_limit"`
	ExpiresAt        time.Time `json:"expires_at,omitempty"`
	AdminEmail       string    `json:"admin_email,omitempty"`
}

// ProvisionResult contains the newly provisioned tenant, its one-time plaintext gateway key,
// and an optional initial enterprise admin invite.
type ProvisionResult struct {
	Tenant      store.Tenant       `json:"tenant"`
	GatewayKey  string             `json:"gateway_key"` // Shown ONCE on creation; only SHA-256 hash is persisted.
	AdminInvite *AdminInviteResult `json:"admin_invite,omitempty"`
}

// AdminInviteResult contains the persisted invite metadata plus the one-time invite token & link.
type AdminInviteResult struct {
	Invite      store.TenantAdminInvite `json:"invite"`
	InviteToken string                  `json:"invite_token"` // Shown ONCE; only SHA-256 hash is persisted.
	InviteURL   string                  `json:"invite_url"`
}

// UpdateRequest holds optional fields for patching an existing tenant.
type UpdateRequest struct {
	Name             *string    `json:"name,omitempty"`
	Plan             *string    `json:"plan,omitempty"`
	SeatLimit        *int       `json:"seat_limit,omitempty"`
	ActiveSeats      *int       `json:"active_seats,omitempty"`
	KeyMode          *string    `json:"key_mode,omitempty"`
	DailyBudgetUSD   *float64   `json:"daily_budget_usd,omitempty"`
	MonthlyBudgetUSD *float64   `json:"monthly_budget_usd,omitempty"`
	DailyTokenLimit  *int64     `json:"daily_token_limit,omitempty"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
}

// Service manages tenant lifecycle, one-time credential issuance, and real-time LLM authorization.
type Service struct {
	store        store.Store
	now          func() time.Time
	hubURL       string
	hubSecret    string
	hubHTTP      *http.Client
}

// ConfigureHubInviteSync enables HMAC-SHA256 signed sync of initial tenant_admin invites to FDE Hub.
// Raw invite tokens are NEVER sent over the wire; only token_hash is transmitted.
func (s *Service) ConfigureHubInviteSync(hubURL, sharedSecret string, client *http.Client) {
	s.hubURL = strings.TrimRight(strings.TrimSpace(hubURL), "/")
	s.hubSecret = strings.TrimSpace(sharedSecret)
	if client != nil {
		s.hubHTTP = client
	} else if s.hubHTTP == nil {
		s.hubHTTP = &http.Client{Timeout: 5 * time.Second}
	}
}

// NewService constructs a tenant Service backed by store.Store.
func NewService(st store.Store) *Service {
	return &Service{
		store: st,
		now:   func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides the clock used by the service (useful for deterministic testing).
func (s *Service) SetClock(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

// ProvisionTenant creates a new tenant, generates a one-time gateway key (persisting only its SHA-256 hash),
// and optionally issues an initial customer Enterprise Admin invite.
func (s *Service) ProvisionTenant(ctx context.Context, req ProvisionRequest) (*ProvisionResult, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	plan := strings.TrimSpace(req.Plan)
	if plan == "" {
		plan = store.PlanStarter
	}
	if !isValidPlan(plan) {
		return nil, fmt.Errorf("%w: unsupported plan %q", ErrInvalidInput, plan)
	}
	keyMode := strings.TrimSpace(req.KeyMode)
	if keyMode == "" {
		keyMode = store.KeyModePlatformManaged
	}
	if !isValidKeyMode(keyMode) {
		return nil, fmt.Errorf("%w: unsupported key_mode %q", ErrInvalidInput, keyMode)
	}
	seatLimit := req.SeatLimit
	if seatLimit <= 0 {
		seatLimit = defaultSeatLimit(plan)
	}
	if req.DailyBudgetUSD < 0 || req.MonthlyBudgetUSD < 0 || req.DailyTokenLimit < 0 {
		return nil, fmt.Errorf("%w: budgets and token limits must be non-negative", ErrInvalidInput)
	}

	id := strings.TrimSpace(req.ID)
	if id == "" {
		var err error
		id, err = crypto.GeneratePrefixedToken("ten_", 8)
		if err != nil {
			return nil, fmt.Errorf("tenant: generate id: %w", err)
		}
	}

	rawGatewayKey, err := crypto.GeneratePrefixedToken("tgw_", 24)
	if err != nil {
		return nil, fmt.Errorf("tenant: generate gateway key: %w", err)
	}

	now := s.now().UTC()
	expiresAt := req.ExpiresAt.UTC()
	if req.ExpiresAt.IsZero() {
		expiresAt = now.AddDate(1, 0, 0)
	}

	t := store.Tenant{
		ID:               id,
		Name:             name,
		Status:           store.TenantStatusActive,
		Plan:             plan,
		SeatLimit:        seatLimit,
		ActiveSeats:      0,
		KeyMode:          keyMode,
		DailyBudgetUSD:   req.DailyBudgetUSD,
		MonthlyBudgetUSD: req.MonthlyBudgetUSD,
		DailyTokenLimit:  req.DailyTokenLimit,
		GatewayKeyHash:   crypto.HashToken(rawGatewayKey),
		GatewayKeyMasked: crypto.MaskSecret(rawGatewayKey),
		ExpiresAt:        expiresAt,
		CreatedAt:        now,
		UpdatedAt:        now,
	}

	if err := s.store.CreateTenant(ctx, t); err != nil {
		return nil, err
	}

	res := &ProvisionResult{
		Tenant:     t,
		GatewayKey: rawGatewayKey,
	}

	if email := strings.TrimSpace(req.AdminEmail); email != "" {
		inv, err := s.IssueAdminInvite(ctx, t.ID, email, "tenant_admin", 72*time.Hour)
		if err != nil {
			return nil, err
		}
		res.AdminInvite = inv
	}

	return res, nil
}

// IssueAdminInvite creates an initial enterprise customer admin invite link with zero plaintext passwords.
func (s *Service) IssueAdminInvite(ctx context.Context, tenantID, email, role string, ttl time.Duration) (*AdminInviteResult, error) {
	email = strings.TrimSpace(email)
	if email == "" || !strings.Contains(email, "@") {
		return nil, fmt.Errorf("%w: valid admin email is required", ErrInvalidInput)
	}
	if _, err := s.store.GetTenant(ctx, tenantID); err != nil {
		return nil, err
	}
	role = strings.TrimSpace(role)
	if role == "" || role == "enterprise_admin" {
		role = "tenant_admin"
	}
	if ttl <= 0 {
		ttl = 72 * time.Hour
	}

	inviteID, err := crypto.GeneratePrefixedToken("inv_", 8)
	if err != nil {
		return nil, fmt.Errorf("tenant: generate invite id: %w", err)
	}
	rawToken, err := crypto.GeneratePrefixedToken("invtok_", 24)
	if err != nil {
		return nil, fmt.Errorf("tenant: generate invite token: %w", err)
	}

	now := s.now().UTC()
	inv := store.TenantAdminInvite{
		InviteID:  inviteID,
		TenantID:  tenantID,
		Email:     strings.ToLower(email),
		Role:      role,
		TokenHash: crypto.HashToken(rawToken),
		Status:    store.InviteStatusPending,
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	if err := s.store.CreateAdminInvite(ctx, inv); err != nil {
		return nil, err
	}
	if s.hubURL != "" && s.hubSecret != "" {
		if err := s.syncInviteToHub(ctx, inv); err != nil {
			return nil, fmt.Errorf("tenant: sync admin invite to hub: %w", err)
		}
	}
	return &AdminInviteResult{
		Invite:      inv,
		InviteToken: rawToken,
		InviteURL:   fmt.Sprintf("/hub/?tenant_id=%s&invite_id=%s&token=%s", tenantID, inviteID, rawToken),
	}, nil
}

func (s *Service) syncInviteToHub(ctx context.Context, inv store.TenantAdminInvite) error {
	payload := map[string]any{
		"tenant_id":    inv.TenantID,
		"invite_id":    inv.InviteID,
		"email":        inv.Email,
		"display_name": "租户主管理员",
		"token_hash":   inv.TokenHash,
		"expires_at":   inv.ExpiresAt.UTC().Format(time.RFC3339),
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

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.hubURL+"/internal/v1/onboarding/admin-invite", bytes.NewReader(body))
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

// UpdateTenant patches plan, seat limits, key mode, budgets, or expiration on an existing tenant.
func (s *Service) UpdateTenant(ctx context.Context, tenantID string, req UpdateRequest) (store.Tenant, error) {
	t, err := s.store.GetTenant(ctx, tenantID)
	if err != nil {
		return store.Tenant{}, err
	}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" {
			return store.Tenant{}, fmt.Errorf("%w: name cannot be empty", ErrInvalidInput)
		}
		t.Name = n
	}
	if req.Plan != nil {
		p := strings.TrimSpace(*req.Plan)
		if !isValidPlan(p) {
			return store.Tenant{}, fmt.Errorf("%w: unsupported plan %q", ErrInvalidInput, p)
		}
		t.Plan = p
	}
	if req.SeatLimit != nil {
		if *req.SeatLimit <= 0 {
			return store.Tenant{}, fmt.Errorf("%w: seat_limit must be positive", ErrInvalidInput)
		}
		t.SeatLimit = *req.SeatLimit
	}
	if req.ActiveSeats != nil {
		if *req.ActiveSeats < 0 {
			return store.Tenant{}, fmt.Errorf("%w: active_seats must be non-negative", ErrInvalidInput)
		}
		t.ActiveSeats = *req.ActiveSeats
	}
	if req.KeyMode != nil {
		km := strings.TrimSpace(*req.KeyMode)
		if !isValidKeyMode(km) {
			return store.Tenant{}, fmt.Errorf("%w: unsupported key_mode %q", ErrInvalidInput, km)
		}
		t.KeyMode = km
	}
	if req.DailyBudgetUSD != nil {
		if *req.DailyBudgetUSD < 0 {
			return store.Tenant{}, fmt.Errorf("%w: daily_budget_usd must be non-negative", ErrInvalidInput)
		}
		t.DailyBudgetUSD = *req.DailyBudgetUSD
	}
	if req.MonthlyBudgetUSD != nil {
		if *req.MonthlyBudgetUSD < 0 {
			return store.Tenant{}, fmt.Errorf("%w: monthly_budget_usd must be non-negative", ErrInvalidInput)
		}
		t.MonthlyBudgetUSD = *req.MonthlyBudgetUSD
	}
	if req.DailyTokenLimit != nil {
		if *req.DailyTokenLimit < 0 {
			return store.Tenant{}, fmt.Errorf("%w: daily_token_limit must be non-negative", ErrInvalidInput)
		}
		t.DailyTokenLimit = *req.DailyTokenLimit
	}
	if req.ExpiresAt != nil {
		t.ExpiresAt = req.ExpiresAt.UTC()
	}
	t.UpdatedAt = s.now().UTC()
	if err := s.store.UpdateTenant(ctx, t); err != nil {
		return store.Tenant{}, err
	}
	return t, nil
}

// SuspendTenant transitions a tenant to suspended status, immediately blocking gateway calls.
func (s *Service) SuspendTenant(ctx context.Context, tenantID string) (store.Tenant, error) {
	t, err := s.store.GetTenant(ctx, tenantID)
	if err != nil {
		return store.Tenant{}, err
	}
	t.Status = store.TenantStatusSuspended
	t.UpdatedAt = s.now().UTC()
	if err := s.store.UpdateTenant(ctx, t); err != nil {
		return store.Tenant{}, err
	}
	return t, nil
}

// ResumeTenant transitions a suspended tenant back to active status.
func (s *Service) ResumeTenant(ctx context.Context, tenantID string) (store.Tenant, error) {
	t, err := s.store.GetTenant(ctx, tenantID)
	if err != nil {
		return store.Tenant{}, err
	}
	t.Status = store.TenantStatusActive
	t.UpdatedAt = s.now().UTC()
	if err := s.store.UpdateTenant(ctx, t); err != nil {
		return store.Tenant{}, err
	}
	return t, nil
}

// GetTenant returns a tenant by ID.
func (s *Service) GetTenant(ctx context.Context, tenantID string) (store.Tenant, error) {
	return s.store.GetTenant(ctx, tenantID)
}

// ListTenants returns all tenants.
func (s *Service) ListTenants(ctx context.Context) ([]store.Tenant, error) {
	return s.store.ListTenants(ctx)
}

// AuthenticateGatewayKey validates the tenant's gateway Bearer token against the stored SHA-256 hash.
func (s *Service) AuthenticateGatewayKey(ctx context.Context, tenantID, rawKey string) (store.Tenant, error) {
	tenantID = strings.TrimSpace(tenantID)
	rawKey = strings.TrimSpace(rawKey)
	if tenantID == "" || rawKey == "" {
		return store.Tenant{}, ErrInvalidGatewayKey
	}
	t, err := s.store.GetTenant(ctx, tenantID)
	if err != nil {
		return store.Tenant{}, ErrInvalidGatewayKey
	}
	if !crypto.VerifyTokenHash(rawKey, t.GatewayKeyHash) {
		return store.Tenant{}, ErrInvalidGatewayKey
	}
	return t, nil
}

// AuthorizeTenantForLLM checks tenant active status, subscription expiry, and daily/monthly USD & token budgets.
func (s *Service) AuthorizeTenantForLLM(ctx context.Context, tenantID string, now time.Time) (store.Tenant, error) {
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}

	t, err := s.store.GetTenant(ctx, tenantID)
	if err != nil {
		return store.Tenant{}, err
	}
	if t.Status == store.TenantStatusSuspended {
		return t, ErrTenantSuspended
	}
	if t.Status == store.TenantStatusExpired || (!t.ExpiresAt.IsZero() && !now.Before(t.ExpiresAt)) {
		return t, ErrTenantExpired
	}

	dayStart, dayEnd, monthStart, monthEnd := usageWindows(now)
	dailyTokens, dailyCost, _, monthlyCost, _, _, err := s.store.AggregateTenantUsage(
		ctx, tenantID, dayStart, dayEnd, monthStart, monthEnd,
	)
	if err != nil {
		return t, err
	}

	if t.DailyBudgetUSD > 0 && dailyCost+1e-9 >= t.DailyBudgetUSD {
		return t, fmt.Errorf("%w: daily spend $%.4f reached limit $%.4f", ErrDailyBudgetExceeded, dailyCost, t.DailyBudgetUSD)
	}
	if t.DailyTokenLimit > 0 && dailyTokens >= t.DailyTokenLimit {
		return t, fmt.Errorf("%w: daily tokens %d reached limit %d", ErrDailyBudgetExceeded, dailyTokens, t.DailyTokenLimit)
	}
	if t.MonthlyBudgetUSD > 0 && monthlyCost+1e-9 >= t.MonthlyBudgetUSD {
		return t, fmt.Errorf("%w: monthly spend $%.4f reached limit $%.4f", ErrMonthlyBudgetExceeded, monthlyCost, t.MonthlyBudgetUSD)
	}

	return t, nil
}

// GetUsageSummaries returns aggregated daily/monthly token & USD usage and budget alert status for all tenants.
func (s *Service) GetUsageSummaries(ctx context.Context, now time.Time) ([]store.TenantUsageSummary, error) {
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	tenants, err := s.store.ListTenants(ctx)
	if err != nil {
		return nil, err
	}
	dayStart, dayEnd, monthStart, monthEnd := usageWindows(now)
	out := make([]store.TenantUsageSummary, 0, len(tenants))
	for _, t := range tenants {
		dt, dc, mt, mc, reqs, failovers, err := s.store.AggregateTenantUsage(ctx, t.ID, dayStart, dayEnd, monthStart, monthEnd)
		if err != nil {
			return nil, err
		}
		dailyPct := maxUtilization(dc, t.DailyBudgetUSD, float64(dt), float64(t.DailyTokenLimit))
		monthlyPct := utilization(mc, t.MonthlyBudgetUSD)
		maxPct := math.Max(dailyPct, monthlyPct)

		budgetStatus := store.BudgetStatusOK
		if maxPct >= 100.0 {
			budgetStatus = store.BudgetStatusTrippedHardCutoff
		} else if maxPct >= 80.0 {
			budgetStatus = store.BudgetStatusNearLimit
		}

		out = append(out, store.TenantUsageSummary{
			TenantID:              t.ID,
			TenantName:            t.Name,
			Status:                t.Status,
			Plan:                  t.Plan,
			DailyTokens:           dt,
			DailyTokenLimit:       t.DailyTokenLimit,
			DailyCostUSD:          roundUSD(dc),
			DailyBudgetUSD:        t.DailyBudgetUSD,
			MonthlyTokens:         mt,
			MonthlyCostUSD:        roundUSD(mc),
			MonthlyBudgetUSD:      t.MonthlyBudgetUSD,
			TotalRequests:         reqs,
			FailoverRequests:      failovers,
			BudgetStatus:          budgetStatus,
			DailyUtilizationPct:   roundPct(dailyPct),
			MonthlyUtilizationPct: roundPct(monthlyPct),
		})
	}
	return out, nil
}

func usageWindows(now time.Time) (dayStart, dayEnd, monthStart, monthEnd time.Time) {
	u := now.UTC()
	dayStart = time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	dayEnd = dayStart.Add(24 * time.Hour)
	monthStart = time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
	monthEnd = monthStart.AddDate(0, 1, 0)
	return
}

func isValidPlan(p string) bool {
	return p == store.PlanStarter || p == store.PlanPro || p == store.PlanEnterprise
}

func isValidKeyMode(km string) bool {
	return km == store.KeyModePlatformManaged || km == store.KeyModeBYOKey
}

func defaultSeatLimit(plan string) int {
	switch plan {
	case store.PlanEnterprise:
		return 500
	case store.PlanPro:
		return 100
	default:
		return 25
	}
}

func utilization(used, limit float64) float64 {
	if limit <= 0 {
		return 0
	}
	return (used / limit) * 100.0
}

func maxUtilization(usedA, limitA, usedB, limitB float64) float64 {
	return math.Max(utilization(usedA, limitA), utilization(usedB, limitB))
}

func roundUSD(v float64) float64 {
	return math.Round(v*1_000_000) / 1_000_000
}

func roundPct(v float64) float64 {
	return math.Round(v*100) / 100
}
