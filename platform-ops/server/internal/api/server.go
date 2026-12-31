package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/billing"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/catalog"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/gateway"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/modelregistry"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/vendorauth"
)

const (
	RoleVendorSuperAdmin = "vendor_super_admin"
	RoleVendorOps        = "vendor_ops"
	RoleVendorBilling    = "vendor_billing"

	RefreshCookieName = "fde_ops_rt"

	maxAPIBodyBytes = 2 << 20
)

// VendorPrincipal identifies an authenticated platform vendor operator.
// Completely separate from customer admin-console identities.
type VendorPrincipal struct {
	Actor string
	Role  string
}

// Config configures the Vendor Control Plane & Gateway HTTP Server.
type Config struct {
	Store         store.Store
	Cipher        *crypto.EnvelopeCipher
	Tenants       *tenant.Service
	Catalog       *catalog.Service
	Gateway            *gateway.Gateway
	Billing            *billing.Service
	OpsHubSharedSecret string
	VendorAuth         *vendorauth.Service
	Discoverer    *modelregistry.Registry
	SecureCookies bool
	VendorTokens  map[string]VendorPrincipal // raw vendor token -> principal
	Now           func() time.Time
}

// Server serves the Vendor Control Plane (/platform/v1/*), Tenant Pack Catalog (/catalog/v1/*),
// Unified LLM Gateway (/v1/chat/completions), and health check (/healthz).
type Server struct {
	store         store.Store
	cipher        *crypto.EnvelopeCipher
	tenants       *tenant.Service
	catalog       *catalog.Service
	gateway            *gateway.Gateway
	billing            *billing.Service
	opsHubSharedSecret string
	hmacNonceMu        sync.Mutex
	hmacNonces         map[string]int64
	vendorAuth         *vendorauth.Service
	discoverer    *modelregistry.Registry
	secureCookies bool
	vendorByHash  map[string]VendorPrincipal
	now           func() time.Time
	mux           *http.ServeMux
}

// NewServer constructs an HTTP server with strict Vendor RBAC and all control plane & gateway routes mounted.
func NewServer(cfg Config) (*Server, error) {
	if cfg.Store == nil || cfg.Cipher == nil || cfg.Tenants == nil || cfg.Catalog == nil || cfg.Gateway == nil {
		return nil, errors.New("api: Store, Cipher, Tenants, Catalog, and Gateway are required")
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	vendorByHash := make(map[string]VendorPrincipal, len(cfg.VendorTokens))
	for rawTok, principal := range cfg.VendorTokens {
		rawTok = strings.TrimSpace(rawTok)
		if rawTok == "" || !isValidVendorRole(principal.Role) {
			continue
		}
		vendorByHash[crypto.HashToken(rawTok)] = principal
	}

	disc := cfg.Discoverer
	if disc == nil {
		disc = modelregistry.NewDefaultRegistry(nil)
	}
	billingSvc := cfg.Billing
	if billingSvc == nil {
		billingSvc = billing.NewService(billing.NewMemoryRepository())
	}
	s := &Server{
		store:              cfg.Store,
		cipher:             cfg.Cipher,
		tenants:            cfg.Tenants,
		catalog:            cfg.Catalog,
		gateway:            cfg.Gateway,
		billing:            billingSvc,
		opsHubSharedSecret: strings.TrimSpace(cfg.OpsHubSharedSecret),
		hmacNonces:         make(map[string]int64),
		vendorAuth:         cfg.VendorAuth,
		discoverer:         disc,
		secureCookies:      cfg.SecureCookies,
		vendorByHash:       vendorByHash,
		now:                nowFn,
		mux:                http.NewServeMux(),
	}
	s.registerRoutes()
	return s, nil
}

// Handler returns the root http.Handler with CORS and security headers.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Vendor-Token, X-Tenant-ID")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) registerRoutes() {
	// Health & Unified Multi-Model LLM Gateway
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("POST /v1/chat/completions", s.gateway.HandleChatCompletions)

	// Vendor Operator Authentication (EdDSA AT + rotating HttpOnly Refresh Cookie)
	s.mux.HandleFunc("POST /platform/v1/auth/login", s.handleVendorLogin)
	s.mux.HandleFunc("POST /platform/v1/auth/refresh", s.handleVendorRefresh)
	s.mux.HandleFunc("POST /platform/v1/auth/logout", s.handleVendorLogout)
	s.mux.HandleFunc("GET /platform/v1/auth/me", s.requireVendor(s.handleVendorMe, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))

	// Vendor Operators Management (vendor_super_admin ONLY)
	s.mux.HandleFunc("GET /platform/v1/operators", s.requireVendor(s.handleListOperators, RoleVendorSuperAdmin))
	s.mux.HandleFunc("POST /platform/v1/operators", s.requireVendor(s.handleCreateOperator, RoleVendorSuperAdmin))
	s.mux.HandleFunc("PATCH /platform/v1/operators/{id}", s.requireVendor(s.handleUpdateOperator, RoleVendorSuperAdmin))
	s.mux.HandleFunc("POST /platform/v1/operators/{id}/reset-password", s.requireVendor(s.handleResetOperatorPassword, RoleVendorSuperAdmin))

	// Tenant / Hub Pack Catalog Entitlement Query
	s.mux.HandleFunc("GET /catalog/v1/tenants/{id}/packs", s.handleCatalogTenantPacks)

	// Vendor Control Plane: Tenants & Provisioning
	s.mux.HandleFunc("GET /platform/v1/tenants", s.requireVendor(s.handleListTenants, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/tenants", s.requireVendor(s.handleCreateTenant, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("PATCH /platform/v1/tenants/{id}", s.requireVendor(s.handlePatchTenant, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/tenants/{id}/suspend", s.requireVendor(s.handleSuspendTenant, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/tenants/{id}/resume", s.requireVendor(s.handleResumeTenant, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/tenants/{id}/admin-invite", s.requireVendor(s.handleCreateAdminInvite, RoleVendorSuperAdmin, RoleVendorOps))

	// Enterprise Registration & Approval Flow (public self-service + ops review)
	s.mux.HandleFunc("POST /platform/v1/registrations", s.handlePublicCreateRegistration)
	s.mux.HandleFunc("GET /platform/v1/registrations/inspect", s.handlePublicInspectRegistration)
	s.mux.HandleFunc("POST /platform/v1/registrations/complete", s.handlePublicCompleteRegistration)
	s.mux.HandleFunc("GET /platform/v1/registrations", s.requireVendor(s.handleListRegistrations, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/registrations/create", s.requireVendor(s.handleOpsCreateRegistration, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/registrations/{id}/resend", s.requireVendor(s.handleResendRegistration, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/registrations/{id}/approve", s.requireVendor(s.handleApproveRegistration, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/registrations/{id}/reject", s.requireVendor(s.handleRejectRegistration, RoleVendorSuperAdmin, RoleVendorOps))

	// Vendor Control Plane: LLM Key Pool, KMS Rotation, Routing Policies & Health
	s.mux.HandleFunc("GET /platform/v1/providers", s.requireVendor(s.handleListProviders, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/providers", s.requireVendor(s.handleCreateProvider, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("PUT /platform/v1/providers", s.requireVendor(s.handleUpdateProvider, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("PUT /platform/v1/providers/{id}", s.requireVendor(s.handleUpdateProvider, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/providers/rotate-key", s.requireVendor(s.handleRotateMasterKey, RoleVendorSuperAdmin))
	s.mux.HandleFunc("GET /platform/v1/providers/health", s.requireVendor(s.handleProviderHealth, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("GET /platform/v1/routing-policies", s.requireVendor(s.handleListRoutingPolicies, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("PUT /platform/v1/routing-policies", s.requireVendor(s.handleUpsertRoutingPolicy, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("PUT /platform/v1/routing-policies/{tier}", s.requireVendor(s.handleUpsertRoutingPolicy, RoleVendorSuperAdmin, RoleVendorOps))

	// Vendor Control Plane: Aggregated Metering & Budget Summary (zero raw prompts)
	s.mux.HandleFunc("GET /platform/v1/usage/summary", s.requireVendor(s.handleUsageSummary, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))

	// Vendor Control Plane: Official Pack Publishing & Tenant Entitlements
	s.mux.HandleFunc("GET /platform/v1/packs", s.requireVendor(s.handleListPacks, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/packs", s.requireVendor(s.handlePublishPack, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("GET /platform/v1/tenants/{id}/entitlements", s.requireVendor(s.handleListTenantEntitlements, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("PUT /platform/v1/tenants/{id}/entitlements", s.requireVendor(s.handleSetTenantEntitlements, RoleVendorSuperAdmin, RoleVendorOps))

	// Vendor Control Plane: Immutable Vendor Audit Log
	s.mux.HandleFunc("GET /platform/v1/audit", s.requireVendor(s.handleListAuditLogs, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))

	// Vendor Control Plane: Multimodal Provider Accounts, Remote Model Discovery, CNY Pricing & Scenes
	s.registerRegistryRoutes()

	// Commercial Billing: CNY Ledger, Retail Pricing, Packages, Corporate Orders & Hub HMAC Proxy
	s.registerBillingRoutes()
}

func (s *Server) setRefreshCookie(w http.ResponseWriter, rawRT string) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    rawRT,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(vendorauth.DefaultRefreshTokenTTL.Seconds()),
	})
}

func (s *Server) clearRefreshCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     RefreshCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (s *Server) handleVendorLogin(w http.ResponseWriter, r *http.Request) {
	if s.vendorAuth == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "AUTH_NOT_CONFIGURED", "vendor auth service is not configured")
		return
	}
	var body struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		DeviceName string `json:"device_name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAPIBodyBytes)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	op, pair, err := s.vendorAuth.Login(r.Context(), body.Username, body.Password, vendorauth.DeviceMeta{
		DeviceName: body.DeviceName,
		UserAgent:  r.UserAgent(),
		IPAddr:     r.RemoteAddr,
	})
	if err != nil {
		switch {
		case errors.Is(err, vendorauth.ErrTooManyAttempts):
			writeJSONError(w, http.StatusTooManyRequests, "TOO_MANY_ATTEMPTS", "too many failed login attempts; try again later")
		case errors.Is(err, vendorauth.ErrOperatorDisabled):
			writeJSONError(w, http.StatusForbidden, "OPERATOR_DISABLED", "operator account is disabled")
		default:
			writeJSONError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid username or password")
		}
		return
	}
	s.setRefreshCookie(w, pair.RefreshToken)
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": pair.AccessToken,
		"session_id":   pair.SessionID,
		"expires_at":   pair.ExpiresAt,
		"expires_in":   pair.ExpiresIn,
		"operator":     op,
		"user": map[string]string{
			"operator_id": op.OperatorID,
			"username":    op.Username,
			"role":        op.Role,
		},
	})
}

func (s *Server) handleVendorRefresh(w http.ResponseWriter, r *http.Request) {
	if s.vendorAuth == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "AUTH_NOT_CONFIGURED", "vendor auth service is not configured")
		return
	}
	rawRT := ""
	if c, err := r.Cookie(RefreshCookieName); err == nil {
		rawRT = strings.TrimSpace(c.Value)
	}
	if rawRT == "" {
		writeJSONError(w, http.StatusUnauthorized, "MISSING_REFRESH_TOKEN", "refresh cookie required")
		return
	}
	pair, err := s.vendorAuth.Refresh(r.Context(), rawRT, vendorauth.DeviceMeta{
		UserAgent: r.UserAgent(),
		IPAddr:    r.RemoteAddr,
	})
	if err != nil {
		s.clearRefreshCookie(w)
		if errors.Is(err, vendorauth.ErrRefreshTokenReused) {
			writeJSONError(w, http.StatusUnauthorized, "REFRESH_TOKEN_REUSED", "session family revoked due to token reuse")
			return
		}
		writeJSONError(w, http.StatusUnauthorized, "INVALID_REFRESH_TOKEN", "refresh token invalid or expired")
		return
	}
	s.setRefreshCookie(w, pair.RefreshToken)
	resp := map[string]any{
		"access_token": pair.AccessToken,
		"session_id":   pair.SessionID,
		"expires_at":   pair.ExpiresAt,
		"expires_in":   pair.ExpiresIn,
	}
	if claims, err := s.vendorAuth.VerifyAccessToken(r.Context(), pair.AccessToken); err == nil {
		resp["operator"] = map[string]string{
			"operator_id": claims.Subject,
			"username":    claims.Username,
			"role":        claims.Role,
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleVendorLogout(w http.ResponseWriter, r *http.Request) {
	if s.vendorAuth != nil {
		if raw := extractBearer(r.Header.Get("Authorization")); raw != "" {
			if claims, err := s.vendorAuth.VerifyAccessToken(r.Context(), raw); err == nil {
				_ = s.vendorAuth.Logout(r.Context(), claims.SessionID)
			}
		}
	}
	s.clearRefreshCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"status": "logged_out"})
}

func (s *Server) handleVendorMe(w http.ResponseWriter, _ *http.Request, p VendorPrincipal) {
	writeJSON(w, http.StatusOK, map[string]any{
		"operator": map[string]string{
			"username": p.Actor,
			"role":     p.Role,
		},
	})
}

func (s *Server) handleListOperators(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	if s.vendorAuth == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "AUTH_NOT_CONFIGURED", "vendor auth service is not configured")
		return
	}
	ops, err := s.vendorAuth.ListOperators(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operators": ops})
}

func (s *Server) handleCreateOperator(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	if s.vendorAuth == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "AUTH_NOT_CONFIGURED", "vendor auth service is not configured")
		return
	}
	var req struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		Role        string `json:"role"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	op, err := s.vendorAuth.CreateOperator(r.Context(), vendorauth.CreateOperatorInput{
		Username:    req.Username,
		Email:       req.Email,
		DisplayName: req.DisplayName,
		Password:    req.Password,
		Role:        req.Role,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "operator.create", "vendor_operator", op.OperatorID,
		fmt.Sprintf("Created vendor operator %s (%s)", op.Username, op.Role),
		map[string]string{"role": op.Role})
	writeJSON(w, http.StatusCreated, map[string]any{"operator": op})
}

func (s *Server) handleUpdateOperator(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	if s.vendorAuth == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "AUTH_NOT_CONFIGURED", "vendor auth service is not configured")
		return
	}
	opID := strings.TrimSpace(r.PathValue("id"))
	var req vendorauth.UpdateOperatorInput
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	op, err := s.vendorAuth.UpdateOperator(r.Context(), opID, req)
	if err != nil {
		if errors.Is(err, vendorauth.ErrLastSuperAdminForbidden) || errors.Is(err, vendorauth.ErrSelfDisableForbidden) {
			writeJSONError(w, http.StatusConflict, "OPERATOR_PROTECTED", err.Error())
			return
		}
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "operator.update", "vendor_operator", op.OperatorID,
		fmt.Sprintf("Updated vendor operator %s (role=%s, status=%s)", op.Username, op.Role, op.Status),
		map[string]string{"role": op.Role, "status": op.Status})
	writeJSON(w, http.StatusOK, map[string]any{"operator": op})
}

func (s *Server) handleResetOperatorPassword(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	if s.vendorAuth == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "AUTH_NOT_CONFIGURED", "vendor auth service is not configured")
		return
	}
	opID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if err := s.vendorAuth.ResetOperatorPassword(r.Context(), opID, body.NewPassword); err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "operator.reset_password", "vendor_operator", opID,
		fmt.Sprintf("Reset password for vendor operator %s", opID), nil)
	writeJSON(w, http.StatusOK, map[string]any{"status": "password_reset"})
}

type vendorHandler func(w http.ResponseWriter, r *http.Request, p VendorPrincipal)

func (s *Server) requireVendor(next vendorHandler, allowedRoles ...string) http.HandlerFunc {
	allowed := make(map[string]bool, len(allowedRoles))
	for _, r := range allowedRoles {
		allowed[r] = true
	}
	return func(w http.ResponseWriter, r *http.Request) {
		principal, ok := s.authenticateVendor(r)
		if !ok {
			writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "valid vendor operator credentials required")
			return
		}
		if !allowed[principal.Role] {
			writeJSONError(w, http.StatusForbidden, "FORBIDDEN", fmt.Sprintf("vendor role %q is not permitted to perform this action", principal.Role))
			return
		}
		next(w, r, principal)
	}
}

func (s *Server) authenticateVendor(r *http.Request) (VendorPrincipal, bool) {
	rawTok := strings.TrimSpace(r.Header.Get("X-Vendor-Token"))
	if rawTok == "" {
		rawTok = extractBearer(r.Header.Get("Authorization"))
	}
	if rawTok == "" {
		return VendorPrincipal{}, false
	}
	if p, ok := s.vendorByHash[crypto.HashToken(rawTok)]; ok {
		return p, true
	}
	if s.vendorAuth != nil {
		if claims, err := s.vendorAuth.VerifyAccessToken(r.Context(), rawTok); err == nil && isValidVendorRole(claims.Role) {
			return VendorPrincipal{Actor: claims.Username, Role: claims.Role}, true
		}
	}
	return VendorPrincipal{}, false
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"service":     "fde-platform-ops",
		"key_version": s.cipher.CurrentVersion(),
		"time":        s.now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleListTenants(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	tenants, err := s.tenants.ListTenants(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tenants": tenants})
}

func (s *Server) handleCreateTenant(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	var req tenant.ProvisionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	res, err := s.tenants.ProvisionTenant(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if s.billing != nil && !strings.EqualFold(res.Tenant.KeyMode, "byo_key") {
		_, _ = s.billing.EnsureOnboardingGift(r.Context(), res.Tenant.ID, p.Actor)
	}
	s.appendAudit(r.Context(), p, "tenant.provision", "tenant", res.Tenant.ID,
		fmt.Sprintf("Provisioned tenant %s (%s, key_mode=%s)", res.Tenant.Name, res.Tenant.Plan, res.Tenant.KeyMode),
		map[string]string{
			"plan":               res.Tenant.Plan,
			"key_mode":           res.Tenant.KeyMode,
			"gateway_key_masked": res.Tenant.GatewayKeyMasked,
		})
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handlePatchTenant(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	var req tenant.UpdateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	// vendor_billing may only adjust billing/plan/seat/budget parameters, never key_mode or tenant identity.
	if p.Role == RoleVendorBilling && (req.KeyMode != nil || req.Name != nil) {
		writeJSONError(w, http.StatusForbidden, "FORBIDDEN", "vendor_billing may only update plan, seats, budgets, and expiration")
		return
	}
	updated, err := s.tenants.UpdateTenant(r.Context(), tenantID, req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "tenant.update", "tenant", updated.ID,
		fmt.Sprintf("Updated tenant %s (plan=%s, daily_budget=$%.2f, monthly_budget=$%.2f)", updated.Name, updated.Plan, updated.DailyBudgetUSD, updated.MonthlyBudgetUSD),
		map[string]string{
			"plan":     updated.Plan,
			"key_mode": updated.KeyMode,
		})
	writeJSON(w, http.StatusOK, map[string]any{"tenant": updated})
}

func (s *Server) handleSuspendTenant(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Reason string `json:"reason"`
	}
	_ = decodeOptionalJSON(r, &body)
	updated, err := s.tenants.SuspendTenant(r.Context(), tenantID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "tenant.suspend", "tenant", updated.ID,
		fmt.Sprintf("Suspended tenant %s", updated.Name),
		map[string]string{"reason": strings.TrimSpace(body.Reason)})
	writeJSON(w, http.StatusOK, map[string]any{"tenant": updated})
}

func (s *Server) handleResumeTenant(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	updated, err := s.tenants.ResumeTenant(r.Context(), tenantID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "tenant.resume", "tenant", updated.ID,
		fmt.Sprintf("Resumed tenant %s", updated.Name), nil)
	writeJSON(w, http.StatusOK, map[string]any{"tenant": updated})
}

func (s *Server) handleCreateAdminInvite(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Email    string `json:"email"`
		Role     string `json:"role"`
		TTLHours int    `json:"ttl_hours"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	ttl := 72 * time.Hour
	if req.TTLHours > 0 {
		ttl = time.Duration(req.TTLHours) * time.Hour
	}
	inv, err := s.tenants.IssueAdminInvite(r.Context(), tenantID, req.Email, req.Role, ttl)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "tenant.admin_invite", "tenant", tenantID,
		fmt.Sprintf("Issued enterprise admin invite %s for %s", inv.Invite.InviteID, inv.Invite.Email),
		map[string]string{"invite_id": inv.Invite.InviteID, "role": inv.Invite.Role})
	writeJSON(w, http.StatusCreated, inv)
}

type providerUpsertRequest struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Vendor          string   `json:"vendor"`
	BaseURL         string   `json:"base_url"`
	Model           string   `json:"model"`
	Tier            string   `json:"tier"`
	Priority        int      `json:"priority"`
	APIKey          string   `json:"api_key"`
	InputCostPer1K  *float64 `json:"input_cost_per_1k"`
	OutputCostPer1K *float64 `json:"output_cost_per_1k"`
	Enabled         *bool    `json:"enabled"`
	TenantOwnerID   string   `json:"tenant_owner_id"`
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	providers, err := s.store.ListProviders(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers":           providers,
		"current_key_version": s.cipher.CurrentVersion(),
	})
}

func (s *Server) handleCreateProvider(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	var req providerUpsertRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	prov, err := s.buildAndStoreProvider(r.Context(), req, false)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "provider.create", "llm_provider", prov.ID,
		fmt.Sprintf("Added LLM provider %s (%s/%s tier=%s)", prov.Name, prov.Vendor, prov.Model, prov.Tier),
		map[string]string{
			"vendor":          prov.Vendor,
			"tier":            prov.Tier,
			"masked_api_key":  prov.MaskedAPIKey,
			"key_version":     strconv.Itoa(prov.KeyVersion),
			"tenant_owner_id": prov.TenantOwnerID,
		})
	writeJSON(w, http.StatusCreated, map[string]any{"provider": prov})
}

func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	var req providerUpsertRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if pathID := strings.TrimSpace(r.PathValue("id")); pathID != "" {
		req.ID = pathID
	}
	if strings.TrimSpace(req.ID) == "" {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "provider id is required")
		return
	}
	prov, err := s.buildAndStoreProvider(r.Context(), req, true)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "provider.update", "llm_provider", prov.ID,
		fmt.Sprintf("Updated LLM provider %s (%s/%s tier=%s)", prov.Name, prov.Vendor, prov.Model, prov.Tier),
		map[string]string{
			"vendor":         prov.Vendor,
			"tier":           prov.Tier,
			"masked_api_key": prov.MaskedAPIKey,
			"key_version":    strconv.Itoa(prov.KeyVersion),
		})
	writeJSON(w, http.StatusOK, map[string]any{"provider": prov})
}

func (s *Server) buildAndStoreProvider(ctx context.Context, req providerUpsertRequest, isUpdate bool) (store.LLMProvider, error) {
	id := strings.TrimSpace(req.ID)
	if id == "" {
		var err error
		id, err = crypto.GeneratePrefixedToken("prov_", 6)
		if err != nil {
			return store.LLMProvider{}, err
		}
	}

	var existing store.LLMProvider
	var hasExisting bool
	if isUpdate {
		var err error
		existing, err = s.store.GetProvider(ctx, id)
		if err != nil {
			return store.LLMProvider{}, err
		}
		hasExisting = true
	}

	name := strings.TrimSpace(req.Name)
	if name == "" && hasExisting {
		name = existing.Name
	}
	vendor := strings.TrimSpace(req.Vendor)
	if vendor == "" && hasExisting {
		vendor = existing.Vendor
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" && hasExisting {
		baseURL = existing.BaseURL
	}
	model := strings.TrimSpace(req.Model)
	if model == "" && hasExisting {
		model = existing.Model
	}
	tier := strings.TrimSpace(req.Tier)
	if tier == "" && hasExisting {
		tier = existing.Tier
	}

	if name == "" || baseURL == "" || model == "" {
		return store.LLMProvider{}, fmt.Errorf("%w: name, base_url, and model are required", store.ErrInvalidInput)
	}
	if !isValidVendor(vendor) {
		return store.LLMProvider{}, fmt.Errorf("%w: unsupported vendor %q", store.ErrInvalidInput, vendor)
	}
	if !isValidTier(tier) {
		return store.LLMProvider{}, fmt.Errorf("%w: unsupported tier %q", store.ErrInvalidInput, tier)
	}

	inputCost := existing.InputCostPer1K
	if req.InputCostPer1K != nil {
		if *req.InputCostPer1K < 0 {
			return store.LLMProvider{}, fmt.Errorf("%w: input_cost_per_1k must be non-negative", store.ErrInvalidInput)
		}
		inputCost = *req.InputCostPer1K
	}
	outputCost := existing.OutputCostPer1K
	if req.OutputCostPer1K != nil {
		if *req.OutputCostPer1K < 0 {
			return store.LLMProvider{}, fmt.Errorf("%w: output_cost_per_1k must be non-negative", store.ErrInvalidInput)
		}
		outputCost = *req.OutputCostPer1K
	}

	tenantOwnerID := strings.TrimSpace(req.TenantOwnerID)
	if tenantOwnerID == "" && hasExisting {
		tenantOwnerID = existing.TenantOwnerID
	}
	if tenantOwnerID != "" {
		if _, err := s.store.GetTenant(ctx, tenantOwnerID); err != nil {
			return store.LLMProvider{}, fmt.Errorf("%w: tenant_owner_id %q not found", store.ErrInvalidInput, tenantOwnerID)
		}
	}

	encKey := existing.EncryptedAPIKey
	maskedKey := existing.MaskedAPIKey
	keyVer := existing.KeyVersion

	rawAPIKey := strings.TrimSpace(req.APIKey)
	if rawAPIKey != "" {
		var err error
		encKey, keyVer, err = s.cipher.Encrypt(rawAPIKey)
		if err != nil {
			return store.LLMProvider{}, fmt.Errorf("encrypt api key: %w", err)
		}
		maskedKey = crypto.MaskSecret(rawAPIKey)
	} else if !hasExisting {
		if vendor != store.VendorVLLMPrivate {
			return store.LLMProvider{}, fmt.Errorf("%w: api_key is required for vendor %q", store.ErrInvalidInput, vendor)
		}
		keyVer = s.cipher.CurrentVersion()
	}

	enabled := true
	if hasExisting {
		enabled = existing.Enabled
	}
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	priority := req.Priority
	if priority == 0 {
		if hasExisting {
			priority = existing.Priority
		} else {
			priority = 100
		}
	}

	now := s.now().UTC()
	createdAt := now
	if hasExisting {
		createdAt = existing.CreatedAt
	}

	prov := store.LLMProvider{
		ID:              id,
		Name:            name,
		Vendor:          vendor,
		BaseURL:         baseURL,
		Model:           model,
		Tier:            tier,
		Priority:        priority,
		EncryptedAPIKey: encKey,
		MaskedAPIKey:    maskedKey,
		KeyVersion:      keyVer,
		InputCostPer1K:  inputCost,
		OutputCostPer1K: outputCost,
		Enabled:         enabled,
		TenantOwnerID:   tenantOwnerID,
		CreatedAt:       createdAt,
		UpdatedAt:       now,
	}

	if err := s.store.UpsertProvider(ctx, prov); err != nil {
		return store.LLMProvider{}, err
	}
	return prov, nil
}

func (s *Server) handleRotateMasterKey(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	var body struct {
		NewMasterKeyHex string `json:"new_master_key_hex"`
	}
	_ = decodeOptionalJSON(r, &body)

	var newKey []byte
	var err error
	if hexStr := strings.TrimSpace(body.NewMasterKeyHex); hexStr != "" {
		newKey, err = hex.DecodeString(hexStr)
		if err != nil || len(newKey) != crypto.MasterKeySize {
			writeJSONError(w, http.StatusBadRequest, "INVALID_KEY", "new_master_key_hex must be 64 hex chars (32 bytes)")
			return
		}
	} else {
		newKey, err = crypto.GenerateMasterKey()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "KEYGEN_ERROR", "failed to generate master key")
			return
		}
	}

	newVer, err := s.cipher.RotateKey(newKey)
	clear(newKey)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "ROTATE_ERROR", err.Error())
		return
	}

	providers, err := s.store.ListProviders(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
		return
	}

	now := s.now().UTC()
	rewrappedProviders := make([]store.LLMProvider, 0, len(providers))
	rewrapped := 0
	for _, prov := range providers {
		if prov.EncryptedAPIKey == "" {
			prov.KeyVersion = newVer
			prov.UpdatedAt = now
			rewrappedProviders = append(rewrappedProviders, prov)
			continue
		}
		newCT, ver, err := s.cipher.Rewrap(prov.EncryptedAPIKey, prov.KeyVersion)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "REWRAP_ERROR", fmt.Sprintf("failed to rewrap provider %s: %v", prov.ID, err))
			return
		}
		prov.EncryptedAPIKey = newCT
		prov.KeyVersion = ver
		prov.UpdatedAt = now
		rewrappedProviders = append(rewrappedProviders, prov)
		rewrapped++
	}

	for _, prov := range rewrappedProviders {
		if err := s.store.UpsertProvider(r.Context(), prov); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
			return
		}
	}

	s.appendAudit(r.Context(), p, "kms.rotate_key", "kms", fmt.Sprintf("v%d", newVer),
		fmt.Sprintf("Rotated envelope master key to version %d and rewrapped %d provider keys", newVer, rewrapped),
		map[string]string{
			"new_key_version": strconv.Itoa(newVer),
			"rewrapped_count": strconv.Itoa(rewrapped),
		})

	writeJSON(w, http.StatusOK, map[string]any{
		"new_key_version": newVer,
		"rewrapped_count": rewrapped,
	})
}

func (s *Server) handleProviderHealth(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	health, err := s.store.ListProviderHealth(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": health})
}

func (s *Server) handleListRoutingPolicies(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	policies, err := s.store.ListRoutingPolicies(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policies": policies})
}

func (s *Server) handleUpsertRoutingPolicy(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	var req store.RoutingPolicy
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if pathTier := strings.TrimSpace(r.PathValue("tier")); pathTier != "" {
		req.Tier = pathTier
	}
	req.Tier = strings.TrimSpace(req.Tier)
	if !isValidTier(req.Tier) {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", fmt.Sprintf("unsupported tier %q", req.Tier))
		return
	}
	if req.ID == "" {
		req.ID = "policy-" + req.Tier
	}
	if req.TimeoutMs <= 0 {
		req.TimeoutMs = 30000
	}
	req.UpdatedAt = s.now().UTC()
	if err := s.store.UpsertRoutingPolicy(r.Context(), req); err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "routing_policy.update", "routing_policy", req.Tier,
		fmt.Sprintf("Updated routing policy for tier %s (order=%v)", req.Tier, req.ProviderOrder),
		map[string]string{
			"tier":            req.Tier,
			"failover_on_429": strconv.FormatBool(req.FailoverOn429),
			"failover_on_5xx": strconv.FormatBool(req.FailoverOn5xx),
		})
	writeJSON(w, http.StatusOK, map[string]any{"policy": req})
}

func (s *Server) handleUsageSummary(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	now := s.now().UTC()
	summaries, err := s.tenants.GetUsageSummaries(r.Context(), now)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
		return
	}
	var totalDailyTokens, totalMonthlyTokens, totalReqs, totalFailovers int64
	var totalDailyUSD, totalMonthlyUSD float64
	trippedCount := 0
	nearLimitCount := 0
	for _, sum := range summaries {
		totalDailyTokens += sum.DailyTokens
		totalMonthlyTokens += sum.MonthlyTokens
		totalDailyUSD += sum.DailyCostUSD
		totalMonthlyUSD += sum.MonthlyCostUSD
		totalReqs += sum.TotalRequests
		totalFailovers += sum.FailoverRequests
		if sum.BudgetStatus == store.BudgetStatusTrippedHardCutoff {
			trippedCount++
		} else if sum.BudgetStatus == store.BudgetStatusNearLimit {
			nearLimitCount++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"generated_at": now.Format(time.RFC3339),
		"tenants":      summaries,
		"totals": map[string]any{
			"daily_tokens":      totalDailyTokens,
			"daily_cost_usd":    totalDailyUSD,
			"monthly_tokens":    totalMonthlyTokens,
			"monthly_cost_usd":  totalMonthlyUSD,
			"total_requests":    totalReqs,
			"failover_requests": totalFailovers,
			"tripped_tenants":   trippedCount,
			"near_limit_count":  nearLimitCount,
		},
	})
}

func (s *Server) handleListPacks(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	packs, err := s.catalog.ListPacks(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"packs": packs})
}

func (s *Server) handlePublishPack(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	var req store.OfficialPackRelease
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	req.PublishedBy = p.Actor
	published, err := s.catalog.PublishPack(r.Context(), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "pack.publish", "official_pack", published.PackID+"@"+published.Version,
		fmt.Sprintf("Published official pack %s v%s", published.PackID, published.Version),
		map[string]string{
			"pack_id":         published.PackID,
			"version":         published.Version,
			"min_hub_version": published.MinHubVersion,
		})
	writeJSON(w, http.StatusCreated, map[string]any{"pack": published})
}

func (s *Server) handleListTenantEntitlements(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	ents, err := s.catalog.ListTenantEntitlements(r.Context(), tenantID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tenant_id":    tenantID,
		"entitlements": ents,
	})
}

func (s *Server) handleSetTenantEntitlements(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		PackID       string `json:"pack_id"`
		Enabled      *bool  `json:"enabled"`
		Entitlements []struct {
			PackID  string `json:"pack_id"`
			Enabled bool   `json:"enabled"`
		} `json:"entitlements"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}

	type item struct {
		packID  string
		enabled bool
	}
	var items []item
	if len(req.Entitlements) > 0 {
		for _, e := range req.Entitlements {
			items = append(items, item{packID: e.PackID, enabled: e.Enabled})
		}
	} else if req.PackID != "" {
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		items = append(items, item{packID: req.PackID, enabled: enabled})
	} else {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "pack_id or entitlements list is required")
		return
	}

	for _, it := range items {
		if _, err := s.catalog.SetTenantEntitlement(r.Context(), tenantID, it.packID, it.enabled, p.Actor); err != nil {
			writeServiceError(w, err)
			return
		}
		s.appendAudit(r.Context(), p, "entitlement.set", "tenant_entitlement", tenantID+"/"+it.packID,
			fmt.Sprintf("Set entitlement %s=%v for tenant %s", it.packID, it.enabled, tenantID),
			map[string]string{
				"tenant_id": tenantID,
				"pack_id":   it.packID,
				"enabled":   strconv.FormatBool(it.enabled),
			})
	}

	ents, err := s.catalog.ListTenantEntitlements(r.Context(), tenantID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tenant_id":    tenantID,
		"entitlements": ents,
	})
}

func (s *Server) handleCatalogTenantPacks(w http.ResponseWriter, r *http.Request) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	if tenantID == "" {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "tenant id is required")
		return
	}

	// Authenticate via either valid Vendor operator token OR the matching tenant's own gateway key.
	_, isVendor := s.authenticateVendor(r)
	if !isVendor {
		rawKey := extractBearer(r.Header.Get("Authorization"))
		if rawKey == "" {
			writeJSONError(w, http.StatusUnauthorized, "UNAUTHORIZED", "tenant gateway key or vendor token required")
			return
		}
		if _, err := s.tenants.AuthenticateGatewayKey(r.Context(), tenantID, rawKey); err != nil {
			writeJSONError(w, http.StatusForbidden, "FORBIDDEN", "credentials are not authorized for this tenant catalog")
			return
		}
	}

	packs, err := s.catalog.ListEntitledPacks(r.Context(), tenantID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tenant_id": tenantID,
		"packs":     packs,
	})
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	logs, err := s.store.ListAuditLogs(r.Context(), limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
		return
	}
	actionFilter := strings.TrimSpace(r.URL.Query().Get("action"))
	roleFilter := strings.TrimSpace(r.URL.Query().Get("role"))
	resTypeFilter := strings.TrimSpace(r.URL.Query().Get("resource_type"))

	filtered := make([]store.VendorAuditLog, 0, len(logs))
	for _, l := range logs {
		if actionFilter != "" && l.Action != actionFilter {
			continue
		}
		if roleFilter != "" && l.Role != roleFilter {
			continue
		}
		if resTypeFilter != "" && l.ResourceType != resTypeFilter {
			continue
		}
		filtered = append(filtered, l)
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit_logs": filtered})
}

func (s *Server) appendAudit(ctx context.Context, p VendorPrincipal, action, resourceType, resourceID, summary string, meta map[string]string) {
	id, _ := crypto.GeneratePrefixedToken("aud_", 8)
	_ = s.store.AppendAuditLog(ctx, store.VendorAuditLog{
		ID:           id,
		Actor:        p.Actor,
		Role:         p.Role,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Summary:      summary,
		Metadata:     meta,
		CreatedAt:    s.now().UTC(),
	})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, maxAPIBodyBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxAPIBodyBytes {
		return errors.New("request body too large")
	}
	if len(bytesTrimSpace(data)) == 0 {
		return errors.New("empty request body")
	}
	return json.Unmarshal(data, dst)
}

func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, maxAPIBodyBytes))
	if err != nil || len(bytesTrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, dst)
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func extractBearer(authHeader string) string {
	authHeader = strings.TrimSpace(authHeader)
	if len(authHeader) < 7 || !strings.EqualFold(authHeader[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(authHeader[7:])
}

func isValidVendorRole(role string) bool {
	return role == RoleVendorSuperAdmin || role == RoleVendorOps || role == RoleVendorBilling
}

func isValidVendor(v string) bool {
	switch v {
	case store.VendorOpenAI, store.VendorGemini, store.VendorQwen, store.VendorDeepSeek, store.VendorVLLMPrivate:
		return true
	default:
		return false
	}
}

func isValidTier(t string) bool {
	return t == store.TierStrong || t == store.TierFast || t == store.TierPrivate
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, catalog.ErrPackUnknown):
		writeJSONError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
	case errors.Is(err, store.ErrAlreadyExists):
		writeJSONError(w, http.StatusConflict, "ALREADY_EXISTS", err.Error())
	case errors.Is(err, store.ErrInvalidInput), errors.Is(err, tenant.ErrInvalidInput), errors.Is(err, catalog.ErrInvalidPack):
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}
