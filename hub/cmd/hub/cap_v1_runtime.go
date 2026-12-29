package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	Env           string
	BaseURL       string
	SigningSecret string
	Verifier      *auth.Verifier
	MCPProxy      pipeline.CapabilityInvoker
	Now           func() time.Time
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
type CAPv1PrepareHTTPResponse struct {
	Plan          *approval.CAPv1Plan `json:"plan"`
	ApprovalToken string              `json:"approval_token"`
	ConfirmURL    string              `json:"confirm_url"`
	ReconcileURL  string              `json:"reconcile_url"`
}

// CAPv1Runtime mounts (tenant_id, env)-isolated CAP v1 discovery, prepare, change.get, confirm, and reconcile routes.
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

type runtimeDeclarativeInvoker struct{}

func (runtimeDeclarativeInvoker) InvokeQuery(_ context.Context, req pipeline.InvokeRequest) (*pipeline.InvokeResult, error) {
	return &pipeline.InvokeResult{
		Status:     "ok",
		Data:       req.Input,
		EngineUsed: string(pack.ExecutionModeDeclarative),
	}, nil
}

func (runtimeDeclarativeInvoker) InvokePrepare(_ context.Context, req pipeline.InvokeRequest) (*pipeline.PrepareResult, error) {
	snap, _ := req.Input["snapshot_hash"].(string)
	if strings.TrimSpace(snap) == "" {
		raw, _ := json.Marshal(req.Input["before"])
		sum := sha256.Sum256(raw)
		snap = "sha256:" + hex.EncodeToString(sum[:])
	}
	before, _ := req.Input["before"].(map[string]any)
	proposed, _ := req.Input["proposed"].(map[string]any)
	target, _ := req.Input["target"].(map[string]any)
	return &pipeline.PrepareResult{
		Target:       target,
		Before:       before,
		Proposed:     proposed,
		Diff:         []map[string]any{},
		SnapshotHash: snap,
		Review: pack.ApprovalReviewSpec{
			Version: 1,
			Mode:    "confirm",
		},
	}, nil
}

func (runtimeDeclarativeInvoker) InvokeWrite(_ context.Context, req pipeline.InvokeRequest) (*pipeline.InvokeResult, error) {
	return &pipeline.InvokeResult{
		Status:     "executed",
		Data:       req.Input,
		EngineUsed: string(pack.ExecutionModeDeclarative),
	}, nil
}

func (runtimeDeclarativeInvoker) InvokeReadback(_ context.Context, req pipeline.InvokeRequest) (*pipeline.InvokeResult, error) {
	return &pipeline.InvokeResult{
		Status:     "executed",
		Data:       req.Input,
		EngineUsed: string(pack.ExecutionModeDeclarative),
	}, nil
}

type runtimePolicyHooks struct{}

func (runtimePolicyHooks) CurrentPolicyEpoch(_ context.Context, _, _ string) (int64, error) {
	return 0, nil
}
func (runtimePolicyHooks) IsKillSwitchBlocked(_ context.Context, _, _, _, _ string, _ bool) (bool, string) {
	return false, ""
}
func (runtimePolicyHooks) CheckFederatedPermissions(_ context.Context, _, _, _ string, _ []string) (bool, error) {
	return true, nil
}
func (runtimePolicyHooks) RecordAudit(_ context.Context, _, _, _, _, _, _ string) {}
func (runtimePolicyHooks) VerifyLivePermissions(_ context.Context, _, _, _ string, _ []string) (bool, error) {
	return true, nil
}
func (runtimePolicyHooks) CurrentSnapshotHash(_ context.Context, _ auth.TenantEnvScope, plan *approval.CAPv1Plan) (string, error) {
	if plan == nil {
		return "", nil
	}
	return plan.SnapshotHash, nil
}

// NewCAPv1Runtime builds the live CAP v1 runtime graph backed by GovernanceMiddleware and TenantPackRegistry.
func NewCAPv1Runtime(cfg CAPv1RuntimeConfig) (*CAPv1Runtime, error) {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	secret := []byte(strings.TrimSpace(cfg.SigningSecret))
	if len(secret) == 0 {
		secret = make([]byte, 32)
		_, _ = rand.Read(secret)
	}
	reg := mcp.NewTenantPackRegistry()
	router := &pipeline.DualEngineRouter{
		Declarative: runtimeDeclarativeInvoker{},
		ManagedMCP:  cfg.MCPProxy,
	}
	hooks := runtimePolicyHooks{}
	gov, err := pipeline.NewGovernanceMiddleware(router, hooks)
	if err != nil {
		return nil, err
	}
	store := approval.NewMemoryTenantApprovalStore()
	svc, err := approval.NewCAPv1Service(store, gov, reg, hooks)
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
		if capSpec.SaveEndpoint != nil {
			phase = "prepare"
		}
		rawCap, _ := json.Marshal(capSpec)
		capSum := sha256.Sum256(rawCap)
		rt.Registry.Register(scope, mcp.RegisteredCAPCapability{
			CapabilityID:  capID,
			Description:   capSpec.Description,
			SystemID:      p.Manifest.Namespace,
			ObjectID:      "obj." + p.Manifest.Namespace,
			Domain:        p.Manifest.Namespace,
			ApprovalPhase: phase,
			ExecutionMode: pack.ExecutionModeDeclarative,
			EvidenceTier:  pack.EvidenceTierRuntimeValidated,
			PackDigest:    packDigest,
			SpecHash:      "sha256:" + hex.EncodeToString(capSum[:]),
		})
	}
}

// WrapHandler mounts CAP v1 endpoints and `/mcp` approve-scope rejection ahead of the legacy Hub handler.
func (rt *CAPv1Runtime) WrapHandler(fallback http.Handler) http.Handler {
	mcpProtected := approval.RejectApproveScopeOnMCP(fallback)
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
			rt.CAPHTTP.ServeHTTP(w, r)
		default:
			fallback.ServeHTTP(w, r)
		}
	})
}

func (rt *CAPv1Runtime) resolvePrincipal(r *http.Request) (*auth.Principal, error) {
	if rt.cfg.Verifier != nil {
		if rawAuth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(rawAuth), "bearer ") {
			token := strings.TrimSpace(rawAuth[len("Bearer "):])
			p, err := rt.cfg.Verifier.VerifyMCPToken(r.Context(), token)
			if err != nil {
				return nil, err
			}
			return p, nil
		}
	}
	tenantID := strings.TrimSpace(r.Header.Get("X-FDE-Tenant-ID"))
	env := strings.TrimSpace(r.Header.Get("X-FDE-Env"))
	userID := strings.TrimSpace(r.Header.Get("X-FDE-User-ID"))
	if userID == "" {
		userID = "anonymous"
	}
	if tenantID == "" || env == "" {
		return nil, auth.ErrMissingTenantOrEnv
	}
	return &auth.Principal{Sub: userID, TenantID: tenantID, Env: env}, nil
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

	prepOut, err := rt.Governance.InvokePrepare(r.Context(), pipeline.InvokeRequest{
		Principal:           principal,
		CapabilityID:        capEntry.CapabilityID,
		SystemID:            capEntry.SystemID,
		ObjectID:            capEntry.ObjectID,
		ExecutionMode:       capEntry.ExecutionMode,
		EvidenceTier:        capEntry.EvidenceTier,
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
		Protocol:          "fde.cap.v1",
		ChangeID:          changeID,
		Kind:              capEntry.CapabilityID,
		Status:            "staged",
		Target:            prepOut.Target,
		Before:            prepOut.Before,
		Proposed:          prepOut.Proposed,
		Diff:              prepOut.Diff,
		SnapshotHash:      prepOut.SnapshotHash,
		Warnings:          req.Warnings,
		Steps:             req.Steps,
		ExpiresAt:         expiresAt.Format(time.RFC3339),
		ApprovalURL:       fmt.Sprintf("%s/h5/approve/%s", base, changeID),
		Review:            prepOut.Review,
		BoundPackDigest:   capEntry.PackDigest,
		BoundSpecHash:     capEntry.SpecHash,
		BusinessObjectKey: strings.TrimSpace(req.BusinessObjectKey),
	}
	sealed, err := rt.CAPService.StagePlan(r.Context(), principal, plan)
	if err != nil {
		writeRuntimeErr(w, err)
		return
	}
	tok := rt.signApprovalToken(signedApprovalPayload{
		Sub:       principal.Sub,
		TenantID:  scope.TenantID,
		Env:       scope.Env,
		ChangeID:  sealed.ChangeID,
		JTI:       newRandomID("jti_"),
		ExpiresAt: expiresAt.Unix(),
	})
	writeRuntimeJSON(w, http.StatusOK, CAPv1PrepareHTTPResponse{
		Plan:          sealed,
		ApprovalToken: tok,
		ConfirmURL:    fmt.Sprintf("%s/hub/api/v1/approvals/%s/confirm", base, sealed.ChangeID),
		ReconcileURL:  fmt.Sprintf("%s/hub/api/v1/approvals/%s/reconcile", base, sealed.ChangeID),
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

type signedApprovalPayload struct {
	Sub       string `json:"sub"`
	TenantID  string `json:"tenant_id"`
	Env       string `json:"env"`
	ChangeID  string `json:"change_id"`
	JTI       string `json:"jti"`
	ExpiresAt int64  `json:"exp"`
}

func (rt *CAPv1Runtime) signApprovalToken(p signedApprovalPayload) string {
	raw, _ := json.Marshal(p)
	b64 := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, rt.signingSecret)
	_, _ = mac.Write([]byte(b64))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return b64 + "." + sig
}

func (rt *CAPv1Runtime) extractApprovalToken(r *http.Request) (approval.ApprovalSessionToken, error) {
	rawAuth := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(strings.ToLower(rawAuth), "bearer ") {
		return approval.ApprovalSessionToken{}, auth.ErrMissingToken
	}
	parts := strings.Split(strings.TrimSpace(rawAuth[len("Bearer "):]), ".")
	if len(parts) != 2 {
		return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
	}
	mac := hmac.New(sha256.New, rt.signingSecret)
	_, _ = mac.Write([]byte(parts[0]))
	wantSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(wantSig), []byte(parts[1])) {
		return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
	}
	var payload signedApprovalPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
	}
	return approval.ApprovalSessionToken{
		Principal:       &auth.Principal{Sub: payload.Sub, TenantID: payload.TenantID, Env: payload.Env},
		TokenUse:        "approval_session",
		BoundChangeID:   payload.ChangeID,
		JTI:             payload.JTI,
		ExpiresAt:       time.Unix(payload.ExpiresAt, 0),
		HasApproveScope: true,
	}, nil
}

func newRandomID(prefix string) string {
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	return prefix + hex.EncodeToString(buf)
}

func writeRuntimeErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, auth.ErrMissingToken), errors.Is(err, auth.ErrMissingTenantOrEnv),
		errors.Is(err, pipeline.ErrPolicyEpochRevoked):
		status = http.StatusUnauthorized
	case errors.Is(err, pipeline.ErrPermissionDenied), errors.Is(err, pipeline.ErrKillSwitchActive):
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
