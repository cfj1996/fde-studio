package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/mcp"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/storage"
)

// CAPv1RuntimeConfig configures the live host-agnostic CAP v1 HTTP + governance runtime.
type CAPv1RuntimeConfig struct {
	Env            string
	BaseURL        string
	SigningSecret  string
	DemoMode       bool
	Verifier       *auth.Verifier
	SessionManager *auth.SessionManager
	HumanAuth      HumanApprovalAuthenticator
	AuthStore      auth.AuthStore
	Permissions    *auth.PermissionClient
	Executor       *pipeline.Executor
	PackLookup     CapabilityPackLookup
	ApprovalStore  approval.TenantApprovalStore
	Declarative    pipeline.CapabilityInvoker
	PolicyHooks    pipeline.GovernancePolicyChecker
	ConfirmHooks   approval.LiveConfirmSecurityHooks
	MCPProxy       pipeline.CapabilityInvoker
	Logger         *slog.Logger
	Now            func() time.Time
}

// CAPv1PrepareHTTPRequest is the payload accepted by POST /hub/api/v1/cap/prepare.
type CAPv1PrepareHTTPRequest struct {
	CapabilityID      string         `json:"capability_id"`
	BusinessObjectKey string         `json:"business_object_key"`
	Target            map[string]any `json:"target,omitempty"`
	Before            map[string]any `json:"before,omitempty"`
	Proposed          map[string]any `json:"proposed,omitempty"`
	SnapshotHash      string         `json:"snapshot_hash,omitempty"`
	Warnings          []string       `json:"warnings,omitempty"`
	Steps             []string       `json:"steps,omitempty"`
}

// CAPv1PrepareHTTPResponse is returned by POST /hub/api/v1/cap/prepare.
// SECURITY: ApprovalToken is NEVER included here so calling Agents cannot self-approve;
// humans mint out-of-band approval_session tokens via POST /hub/api/v1/approvals/{change_id}/session.
type CAPv1PrepareHTTPResponse struct {
	Plan         *approval.CAPv1Plan `json:"plan"`
	SessionURL   string              `json:"session_url"`
	ConfirmURL   string              `json:"confirm_url"`
	ReconcileURL string              `json:"reconcile_url"`
}

// CAPv1Runtime mounts (tenant_id, env)-isolated CAP v1 discovery, prepare, change.get,
// out-of-band approval session minting, confirm, and reconcile routes.
type CAPv1Runtime struct {
	cfg           CAPv1RuntimeConfig
	signingSecret []byte
	Registry      *mcp.TenantPackRegistry
	Governance    *pipeline.GovernanceMiddleware
	ApprovalStore approval.TenantApprovalStore
	CAPService    *approval.CAPv1Service
	CAPHTTP       *approval.CAPv1HTTPHandler
	now           func() time.Time
}

// ValidateHubStartupConfig enforces production Fail-Fast storage checks before Hub boots (T037/T051).
func ValidateHubStartupConfig(cfg AppConfig, demoMode bool) error {
	mode := strings.ToLower(strings.TrimSpace(cfg.Env))
	if demoMode || mode == "" || mode == "dev" {
		mode = "demo"
	}
	signingKey := strings.TrimSpace(cfg.SigningSecret)
	if signingKey == "" {
		signingKey = strings.TrimSpace(cfg.AuthEd25519KeyHex)
	}
	return storage.ValidateProductionStorageConfig(storage.ProductionStorageConfig{
		Mode:           mode,
		PostgresDSN:    cfg.DatabaseURL,
		RedisAddr:      cfg.RedisURL,
		SigningKeyPath: signingKey,
	})
}

// NewCAPv1Runtime builds the live CAP v1 runtime graph backed by GovernanceMiddleware and TenantPackRegistry.
// In non-demo staging/prod mode, missing SigningSecret, Verifier, or persistent ApprovalStore fails fast.
func NewCAPv1Runtime(cfg CAPv1RuntimeConfig) (*CAPv1Runtime, error) {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	env := strings.ToLower(strings.TrimSpace(cfg.Env))
	isStrictProd := !cfg.DemoMode && (env == pack.EnvProd || env == pack.EnvStaging)

	secret := []byte(strings.TrimSpace(cfg.SigningSecret))
	if len(secret) == 0 {
		if isStrictProd {
			return nil, fmt.Errorf("%w: CAP v1 SigningSecret is required in %s mode", storage.ErrProductionConfigMissing, env)
		}
		secret = make([]byte, 32)
		_, _ = rand.Read(secret)
	}
	if isStrictProd && cfg.Verifier == nil {
		return nil, fmt.Errorf("%w: CAP v1 OAuth Verifier is required in %s mode", storage.ErrProductionConfigMissing, env)
	}

	store := cfg.ApprovalStore
	if store == nil {
		if isStrictProd {
			return nil, fmt.Errorf("%w: CAP v1 persistent TenantApprovalStore is required in %s mode (no in-memory fallback)", storage.ErrProductionConfigMissing, env)
		}
		store = approval.NewMemoryTenantApprovalStore()
	}

	reg := mcp.NewTenantPackRegistry()
	declarative := cfg.Declarative
	if declarative == nil {
		declarative = &liveDeclarativeCAPInvoker{
			exec:   cfg.Executor,
			lookup: cfg.PackLookup,
		}
	}
	router := &pipeline.DualEngineRouter{
		Declarative: declarative,
		ManagedMCP:  cfg.MCPProxy,
	}

	defaultHooks := &liveCAPPolicyHooks{
		authStore:   cfg.AuthStore,
		verifier:    cfg.Verifier,
		permissions: cfg.Permissions,
		lookup:      cfg.PackLookup,
		logger:      cfg.Logger,
	}
	polHooks := cfg.PolicyHooks
	if polHooks == nil {
		polHooks = defaultHooks
	}
	confHooks := cfg.ConfirmHooks
	if confHooks == nil {
		confHooks = defaultHooks
	}

	gov, err := pipeline.NewGovernanceMiddleware(router, polHooks)
	if err != nil {
		return nil, err
	}
	svc, err := approval.NewCAPv1Service(store, gov, reg, confHooks)
	if err != nil {
		return nil, err
	}
	svc.Now = nowFn
	rt := &CAPv1Runtime{
		cfg:           cfg,
		signingSecret: secret,
		Registry:      reg,
		Governance:    gov,
		ApprovalStore: store,
		CAPService:    svc,
		now:           nowFn,
	}
	rt.CAPHTTP = approval.NewCAPv1HTTPHandler(svc, rt.extractApprovalToken)
	return rt, nil
}

// RegisterPack indexes a loaded BusinessPack's capabilities into the (tenant_id, env) registry.
func (rt *CAPv1Runtime) RegisterPack(tenantID, env string, p *pack.Pack) {
	if p == nil {
		return
	}
	scope := auth.TenantEnvScope{
		TenantID: strings.TrimSpace(tenantID),
		Env:      strings.TrimSpace(env),
	}
	if scope.TenantID == "" {
		scope.TenantID = "default"
	}
	if scope.Env == "" {
		scope.Env = rt.cfg.Env
	}
	rawPack, _ := json.Marshal(p.Manifest)
	packSum := sha256.Sum256(rawPack)
	packDigest := "sha256:" + hex.EncodeToString(packSum[:])

	for capID, capSpec := range p.Capabilities {
		phase := "none"
		if capSpec.SaveEndpoint != nil || len(capSpec.SaveEndpoints) > 0 {
			phase = "prepare"
		}
		execMode := pack.NormalizeExecutionMode(string(capSpec.ExecutionMode))
		tier := capSpec.EvidenceTier
		if tier == "" {
			tier = pack.EvidenceTierRuntimeValidated
		}
		objID := "obj." + p.Manifest.Namespace
		sysID := p.Manifest.Namespace
		if capSpec.ObjectRef != nil {
			if capSpec.ObjectRef.ObjectID != "" {
				objID = capSpec.ObjectRef.ObjectID
			}
			if capSpec.ObjectRef.SystemID != "" {
				sysID = capSpec.ObjectRef.SystemID
			}
		}
		rawCap, _ := json.Marshal(capSpec)
		capSum := sha256.Sum256(rawCap)
		rt.Registry.Register(scope, mcp.RegisteredCAPCapability{
			CapabilityID:  capID,
			Description:   capSpec.Description,
			SystemID:      sysID,
			ObjectID:      objID,
			Domain:        p.Manifest.Namespace,
			ApprovalPhase: phase,
			ExecutionMode: execMode,
			EvidenceTier:  tier,
			PackDigest:    packDigest,
			SpecHash:      "sha256:" + hex.EncodeToString(capSum[:]),
		})
	}
}

// WrapHandler mounts CAP v1 endpoints and `/mcp` approve-scope rejection ahead of the legacy Hub handler.
func (rt *CAPv1Runtime) WrapHandler(fallback http.Handler) http.Handler {
	mcpProtected := approval.RejectApproveScopeOnMCPWithInspector(rt.isApprovalBearerToken, fallback)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/mcp/"):
			mcpProtected.ServeHTTP(w, r)
		case r.URL.Path == "/hub/api/v1/cap/tools" && r.Method == http.MethodGet:
			rt.handleDiscoverTools(w, r)
		case r.URL.Path == "/hub/api/v1/cap/prepare" && r.Method == http.MethodPost:
			rt.handlePrepare(w, r)
		case r.URL.Path == "/hub/api/v1/cap/change/get" && r.Method == http.MethodPost:
			rt.handleChangeGet(w, r)
		case strings.HasPrefix(r.URL.Path, "/hub/api/v1/approvals/"):
			rest := strings.TrimPrefix(r.URL.Path, "/hub/api/v1/approvals/")
			parts := strings.Split(strings.Trim(rest, "/"), "/")
			if len(parts) == 2 && parts[0] != "" && parts[1] == "session" {
				rt.handleCreateApprovalSession(w, r, parts[0])
				return
			}
			rt.CAPHTTP.ServeHTTP(w, r)
		default:
			fallback.ServeHTTP(w, r)
		}
	})
}

func (rt *CAPv1Runtime) handleDiscoverTools(w http.ResponseWriter, r *http.Request) {
	principal, err := rt.resolvePrincipal(r)
	if err != nil {
		writeRuntimeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
		return
	}
	tools, err := mcp.DiscoverCAPv1Tools(principal, rt.Registry, strings.TrimSpace(r.URL.Query().Get("object_id")))
	if err != nil {
		writeRuntimeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
		return
	}
	writeRuntimeJSON(w, http.StatusOK, map[string]any{
		"protocol": "fde.cap.v1",
		"tools":    tools,
	})
}

func (rt *CAPv1Runtime) handlePrepare(w http.ResponseWriter, r *http.Request) {
	principal, err := rt.resolvePrincipal(r)
	if err != nil {
		writeRuntimeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
		return
	}
	scope, err := auth.ScopeFromPrincipal(principal)
	if err != nil {
		writeRuntimeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
		return
	}
	var req CAPv1PrepareHTTPRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRuntimeJSON(w, http.StatusBadRequest, map[string]any{"error": "INVALID_JSON"})
		return
	}
	capEntry, err := rt.Registry.Get(scope, strings.TrimSpace(req.CapabilityID))
	if err != nil {
		writeRuntimeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}

	var reqPerms []string
	var guardExprs []string
	if rt.cfg.PackLookup != nil {
		if p, capSpec, found, fErr := rt.cfg.PackLookup.FindCapability(r.Context(), capEntry.CapabilityID); fErr == nil && found {
			reqPerms = capSpec.EffectiveRequiredPermissions(p).QualifiedKeys()
			for _, gr := range capSpec.Guardrails {
				if strings.TrimSpace(gr.Expr) != "" {
					guardExprs = append(guardExprs, gr.Expr)
				}
			}
		}
	}

	prepOut, err := rt.Governance.InvokePrepare(r.Context(), pipeline.InvokeRequest{
		Principal:           principal,
		CapabilityID:        capEntry.CapabilityID,
		SystemID:            capEntry.SystemID,
		ObjectID:            capEntry.ObjectID,
		ExecutionMode:       capEntry.ExecutionMode,
		EvidenceTier:        capEntry.EvidenceTier,
		RequiredPermissions: reqPerms,
		GuardrailExprs:      guardExprs,
		RawCallerAuthHeader: r.Header.Get("Authorization"),
		Input: map[string]any{
			"target":        req.Target,
			"before":        req.Before,
			"proposed":      req.Proposed,
			"snapshot_hash": req.SnapshotHash,
		},
	})
	if err != nil {
		writeRuntimeErr(w, err)
		return
	}

	changeID := newRandomID("chg_")
	expiresAt := rt.now().UTC().Add(15 * time.Minute)
	base := strings.TrimRight(rt.cfg.BaseURL, "/")
	plan := &approval.CAPv1Plan{
		Protocol:            "fde.cap.v1",
		ChangeID:            changeID,
		Kind:                capEntry.CapabilityID,
		Status:              "staged",
		Target:              prepOut.Target,
		Before:              prepOut.Before,
		Proposed:            prepOut.Proposed,
		Diff:                prepOut.Diff,
		SnapshotHash:        prepOut.SnapshotHash,
		Warnings:            req.Warnings,
		Steps:               req.Steps,
		ExpiresAt:           expiresAt.Format(time.RFC3339),
		ApprovalURL:         fmt.Sprintf("%s/h5/approve/%s", base, changeID),
		Review:              prepOut.Review,
		BoundPackDigest:     capEntry.PackDigest,
		BoundSpecHash:       capEntry.SpecHash,
		BusinessObjectKey:   strings.TrimSpace(req.BusinessObjectKey),
		RequiredPermissions: reqPerms,
		GuardrailExprs:      guardExprs,
	}
	sealed, err := rt.CAPService.StagePlan(r.Context(), principal, plan)
	if err != nil {
		writeRuntimeErr(w, err)
		return
	}
	writeRuntimeJSON(w, http.StatusOK, CAPv1PrepareHTTPResponse{
		Plan:         sealed,
		SessionURL:   fmt.Sprintf("%s/hub/api/v1/approvals/%s/session", base, sealed.ChangeID),
		ConfirmURL:   fmt.Sprintf("%s/hub/api/v1/approvals/%s/confirm", base, sealed.ChangeID),
		ReconcileURL: fmt.Sprintf("%s/hub/api/v1/approvals/%s/reconcile", base, sealed.ChangeID),
	})
}

func (rt *CAPv1Runtime) handleChangeGet(w http.ResponseWriter, r *http.Request) {
	principal, err := rt.resolvePrincipal(r)
	if err != nil {
		writeRuntimeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
		return
	}
	var req struct {
		ChangeID string `json:"change_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRuntimeJSON(w, http.StatusBadRequest, map[string]any{"error": "INVALID_JSON"})
		return
	}
	plan, err := mcp.HandleHubChangeGet(r.Context(), principal, rt.CAPService, strings.TrimSpace(req.ChangeID))
	if err != nil {
		writeRuntimeErr(w, err)
		return
	}
	writeRuntimeJSON(w, http.StatusOK, plan)
}

func newRandomID(prefix string) string {
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	return prefix + hex.EncodeToString(buf)
}

func writeRuntimeErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, auth.ErrMissingToken), errors.Is(err, auth.ErrInvalidToken),
		errors.Is(err, auth.ErrMissingTenantOrEnv), errors.Is(err, auth.ErrTokenRevoked),
		errors.Is(err, pipeline.ErrPolicyEpochRevoked):
		status = http.StatusUnauthorized
	case errors.Is(err, pipeline.ErrPermissionDenied), errors.Is(err, pipeline.ErrKillSwitchActive),
		errors.Is(err, auth.ErrApproveScopeForbiddenOnMCP), errors.Is(err, auth.ErrKillSwitchBlocked):
		status = http.StatusForbidden
	case errors.Is(err, approval.ErrCAPPlanNotFound):
		status = http.StatusNotFound
	case errors.Is(err, pipeline.ErrGuardrailViolation), errors.Is(err, pipeline.ErrEvidenceTierBlocked):
		status = http.StatusUnprocessableEntity
	case errors.Is(err, pipeline.ErrExecutionModeNotImplemented):
		status = http.StatusNotImplemented
	}
	writeRuntimeJSON(w, status, map[string]any{"error": err.Error()})
}

func writeRuntimeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
