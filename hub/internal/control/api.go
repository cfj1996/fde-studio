package control

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
)

// AdminRole restricts the Enterprise Hub Admin Console strictly to minimal platform operations roles.
type AdminRole string

const (
	RolePlatformAdmin AdminRole = "platform_admin"
	RoleOperator      AdminRole = "operator"
	RoleAuditor       AdminRole = "auditor"
	RolePackSubmitter AdminRole = "pack_submitter"
	RoleMember        AdminRole = "member"

	DefaultTenantID = "default"

	maxControlBodyBytes = 4 << 20 // 4 MiB safety cap for admin payloads
)

var (
	ErrUnauthorized                  = errors.New("control: admin authentication required")
	ErrForbidden                     = errors.New("control: insufficient platform role")
	ErrInvalidRequest                = errors.New("control: invalid request")
	ErrKnowledgeDocNotFound          = errors.New("control: knowledge document not found")
	ErrKnowledgeDraftNotFound        = errors.New("control: knowledge draft not found")
	ErrKnowledgeDraftAlreadyReviewed = errors.New("control: knowledge draft already reviewed")
	ErrKnowledgeDraftConflict        = errors.New("control: knowledge draft base_revision is stale")
)

// AdminPrincipal represents an authenticated platform administrator/operator/auditor/pack_submitter.
type AdminPrincipal struct {
	UserID      string    `json:"user_id"`
	TenantID    string    `json:"tenant_id,omitempty"`
	Role        AdminRole `json:"role"`
	DisplayName string    `json:"display_name,omitempty"`
}

func normalizeTenantID(tenantID string) string {
	t := strings.TrimSpace(tenantID)
	if t == "" {
		return DefaultTenantID
	}
	return t
}

// AdminAuthenticator verifies admin credentials presented to /control/v1/* and /control/v2/* endpoints.
type AdminAuthenticator interface {
	Authenticate(r *http.Request) (*AdminPrincipal, error)
}

// StaticTokenAuthenticator authenticates platform admins via Bearer or X-Admin-Token tokens.
type StaticTokenAuthenticator struct {
	mu     sync.RWMutex
	tokens map[string]AdminPrincipal
}

// NewStaticTokenAuthenticator creates a constant-time static token authenticator.
func NewStaticTokenAuthenticator(tokens map[string]AdminPrincipal) *StaticTokenAuthenticator {
	cp := make(map[string]AdminPrincipal, len(tokens))
	for k, v := range tokens {
		if strings.TrimSpace(k) != "" && isValidAdminRole(v.Role) {
			cp[k] = v
		}
	}
	return &StaticTokenAuthenticator{tokens: cp}
}

// Authenticate extracts the admin credential from Authorization: Bearer or X-Admin-Token.
func (a *StaticTokenAuthenticator) Authenticate(r *http.Request) (*AdminPrincipal, error) {
	if r == nil {
		return nil, ErrUnauthorized
	}
	token := strings.TrimSpace(r.Header.Get("X-Admin-Token"))
	if token == "" {
		rawAuth := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(rawAuth) >= 7 && strings.EqualFold(rawAuth[:7], "Bearer ") {
			token = strings.TrimSpace(rawAuth[7:])
		}
	}
	if token == "" {
		return nil, ErrUnauthorized
	}

	a.mu.RLock()
	defer a.mu.RUnlock()
	for expected, principal := range a.tokens {
		if subtle.ConstantTimeCompare([]byte(token), []byte(expected)) == 1 {
			p := principal
			p.TenantID = normalizeTenantID(p.TenantID)
			return &p, nil
		}
	}
	return nil, ErrUnauthorized
}

func isValidAdminRole(role AdminRole) bool {
	return role == RolePlatformAdmin || role == RoleOperator || role == RoleAuditor || role == RolePackSubmitter || role == RoleMember
}

// StudioPolicy configures Hub-wide FDE Studio policies (e.g., personal BYO key toggle).
type StudioPolicy struct {
	AllowPersonalBYOKey bool      `json:"allow_personal_byo_key"`
	UpdatedBy           string    `json:"updated_by,omitempty"`
	UpdatedAt           time.Time `json:"updated_at,omitempty"`
}

// StudioPolicyStore persists the active Hub-wide StudioPolicy.
type StudioPolicyStore interface {
	GetStudioPolicy(ctx context.Context) (*StudioPolicy, error)
	UpsertStudioPolicy(ctx context.Context, policy StudioPolicy) error
}

// InMemoryStudioPolicyStore is a thread-safe in-memory StudioPolicyStore.
type InMemoryStudioPolicyStore struct {
	mu     sync.RWMutex
	policy *StudioPolicy
}

// NewInMemoryStudioPolicyStore constructs an InMemoryStudioPolicyStore with an optional initial policy.
func NewInMemoryStudioPolicyStore(initial *StudioPolicy) *InMemoryStudioPolicyStore {
	var cp *StudioPolicy
	if initial != nil {
		v := *initial
		cp = &v
	}
	return &InMemoryStudioPolicyStore{policy: cp}
}

func (s *InMemoryStudioPolicyStore) GetStudioPolicy(_ context.Context) (*StudioPolicy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.policy == nil {
		return nil, nil
	}
	cp := *s.policy
	return &cp, nil
}

func (s *InMemoryStudioPolicyStore) UpsertStudioPolicy(_ context.Context, policy StudioPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := policy
	s.policy = &cp
	return nil
}

// Config configures the Enterprise Hub Control API (Knowledge Base, Studio Policy, LLM Proxy).
type Config struct {
	HubEnv              string
	Authenticator       AdminAuthenticator
	KnowledgeStore      KnowledgeStore
	StudioPolicyStore   StudioPolicyStore
	AllowPersonalBYOKey *bool
	LLMGatewayURL       string
	LLMGatewayKey       string
	OpsInternalURL      string
	OpsHubSharedSecret  string
	LLMHTTPClient       *http.Client
	Sanitizer           *security.Sanitizer
	Now                 func() time.Time
}

// API serves /control/v1/knowledge/*, /control/v1/llm/*, /control/v1/studio-policy, /control/v1/me, and /metrics.
type API struct {
	cfg Config
	mux *http.ServeMux
}

// NewAPI creates a Control API handler.
func NewAPI(cfg Config) (*API, error) {
	if cfg.Authenticator == nil {
		return nil, errors.New("control: Authenticator is required")
	}
	if strings.TrimSpace(cfg.HubEnv) == "" {
		cfg.HubEnv = "dev"
	}
	if cfg.KnowledgeStore == nil {
		cfg.KnowledgeStore = NewInMemoryKnowledgeStore()
	}
	if cfg.StudioPolicyStore == nil {
		allowBYO := false
		if cfg.AllowPersonalBYOKey != nil {
			allowBYO = *cfg.AllowPersonalBYOKey
		}
		cfg.StudioPolicyStore = NewInMemoryStudioPolicyStore(&StudioPolicy{
			AllowPersonalBYOKey: allowBYO,
		})
	}
	if cfg.Sanitizer == nil {
		cfg.Sanitizer = security.NewSanitizer()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	a := &API{cfg: cfg, mux: http.NewServeMux()}
	a.registerRoutes()
	return a, nil
}

// Handler returns the http.Handler for Control Plane routes.
func (a *API) Handler() http.Handler { return a.mux }

func (a *API) registerRoutes() {
	a.mux.HandleFunc("GET /control/v1/me", a.requireRole(a.handleMe, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter, RoleMember))
	a.mux.HandleFunc("GET /control/v1/studio-policy", a.requireRole(a.handleGetStudioPolicy, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	a.mux.HandleFunc("PUT /control/v1/studio-policy", a.requireRole(a.handleUpdateStudioPolicy, RolePlatformAdmin))

	a.mux.HandleFunc("GET /control/v1/llm/scenes", a.requireRole(a.handleListStudioLLMScenes, RolePlatformAdmin, RoleOperator, RolePackSubmitter))
	a.mux.HandleFunc("POST /control/v1/llm/chat", a.requireRole(a.handleStudioLLMChat, RolePlatformAdmin, RoleOperator, RolePackSubmitter))

	a.registerBillingRoutes()

	a.mux.HandleFunc("GET /control/v1/catalog/knowledge", a.requireRole(a.handleCatalogKnowledgeTenant, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	a.mux.HandleFunc("GET /control/v1/knowledge/docs", a.requireRole(a.handleListKnowledgeDocs, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	a.mux.HandleFunc("GET /control/v1/knowledge/docs/{doc_id}", a.requireRole(a.handleGetKnowledgeDoc, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	a.mux.HandleFunc("PUT /control/v1/knowledge/docs/{doc_id}", a.requireRole(a.handleUpsertKnowledgeDoc, RolePlatformAdmin, RoleOperator))
	a.mux.HandleFunc("GET /control/v1/knowledge/docs/{doc_id}/revisions", a.requireRole(a.handleListKnowledgeRevisions, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	a.mux.HandleFunc("GET /control/v1/knowledge/docs/{doc_id}/impact", a.requireRole(a.handleGetKnowledgeDocImpact, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))

	a.mux.HandleFunc("GET /control/v1/knowledge/drafts", a.requireRole(a.handleListKnowledgeDrafts, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	a.mux.HandleFunc("POST /control/v1/knowledge/drafts", a.requireRole(a.handleCreateKnowledgeDraft, RolePlatformAdmin, RoleOperator, RolePackSubmitter))
	a.mux.HandleFunc("POST /control/v1/knowledge/drafts/{draft_id}/approve", a.requireRole(a.handleApproveKnowledgeDraft, RolePlatformAdmin, RoleOperator))
	a.mux.HandleFunc("POST /control/v1/knowledge/drafts/{draft_id}/reject", a.requireRole(a.handleRejectKnowledgeDraft, RolePlatformAdmin, RoleOperator))

	a.mux.HandleFunc("GET /metrics", a.handleMetrics)
}

func (a *API) requireRole(fn func(http.ResponseWriter, *http.Request, *AdminPrincipal), allowed ...AdminRole) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		principal, err := a.cfg.Authenticator.Authenticate(r)
		if err != nil || principal == nil {
			writeErrorJSON(w, http.StatusUnauthorized, "UNAUTHORIZED", "admin authentication required")
			return
		}
		for _, role := range allowed {
			if principal.Role == role {
				fn(w, r, principal)
				return
			}
		}
		writeErrorJSON(w, http.StatusForbidden, "FORBIDDEN", fmt.Sprintf("role %q is not permitted for this operation", principal.Role))
	}
}

func (a *API) handleMe(w http.ResponseWriter, _ *http.Request, admin *AdminPrincipal) {
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":      admin.UserID,
		"tenant_id":    normalizeTenantID(admin.TenantID),
		"role":         admin.Role,
		"display_name": admin.DisplayName,
		"hub_env":      a.cfg.HubEnv,
	})
}

func (a *API) currentStudioPolicy(ctx context.Context) StudioPolicy {
	if a.cfg.StudioPolicyStore != nil {
		if stored, err := a.cfg.StudioPolicyStore.GetStudioPolicy(ctx); err == nil && stored != nil {
			return *stored
		}
	}
	return StudioPolicy{}
}

func (a *API) handleGetStudioPolicy(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	writeJSON(w, http.StatusOK, a.currentStudioPolicy(r.Context()))
}

func (a *API) handleUpdateStudioPolicy(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req struct {
		AllowPersonalBYOKey bool `json:"allow_personal_byo_key"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	pol := StudioPolicy{
		AllowPersonalBYOKey: req.AllowPersonalBYOKey,
		UpdatedBy:           admin.UserID,
		UpdatedAt:           a.cfg.Now().UTC(),
	}
	if err := a.cfg.StudioPolicyStore.UpsertStudioPolicy(r.Context(), pol); err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, pol)
}

func (a *API) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, "# TYPE fde_hub_up gauge\nfde_hub_up{env=%q} 1\n", a.cfg.HubEnv)
}

func readLimitedBody(r *http.Request) ([]byte, error) {
	if r == nil || r.Body == nil {
		return nil, nil
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, maxControlBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxControlBodyBytes {
		return nil, fmt.Errorf("request body exceeds %d bytes", maxControlBodyBytes)
	}
	return data, nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErrorJSON(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"code":  code,
		"error": message,
	})
}
