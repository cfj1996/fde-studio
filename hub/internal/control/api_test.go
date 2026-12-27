package control_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
	"github.com/golang-jwt/jwt/v5"
)

type testHarness struct {
	api            *control.API
	handler        http.Handler
	authStore      *auth.InMemoryAuthStore
	approvalStore  *approval.InMemoryApprovalStore
	approvalEngine *approval.Engine
	wsBus          *workspace.StateBus
	cipher         *security.EnvelopeCipher
	secretResolver *auth.EncryptedSecretResolver
	resilience     *pipeline.ResilienceManager
	verifier       *auth.Verifier
	privKey        *rsa.PrivateKey
	permServer     *httptest.Server
	permCalls      int
}

const (
	tokenPlatformAdmin = "tok-platform-admin"
	tokenOperator      = "tok-operator"
	tokenAuditor       = "tok-auditor"
	testResourceURI    = "https://hub.example.internal/mcp"
)

func newTestHarness(t *testing.T, hubEnv string) *testHarness {
	t.Helper()

	h := &testHarness{}

	// Mock business permission provider server
	h.permServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.permCalls++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user_id": r.URL.Query().Get("user_id"),
			"perms":   []string{"sku:publish", "price:approve"},
			"scopes": map[string]any{
				"store_ids": []string{"S001", "S002"},
			},
		})
	}))
	t.Cleanup(h.permServer.Close)

	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("celengine.NewEngine: %v", err)
	}

	kekV1 := make([]byte, 32)
	if _, err := rand.Read(kekV1); err != nil {
		t.Fatalf("rand kek: %v", err)
	}
	cipher, err := security.NewEnvelopeCipher("kek-v1", map[string][]byte{"kek-v1": kekV1})
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	h.cipher = cipher
	h.secretResolver = auth.NewEncryptedSecretResolver(cipher, nil)
	h.authStore = auth.NewInMemoryAuthStore()

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	h.privKey = privKey

	verifier, err := auth.NewVerifier(auth.VerifierConfig{
		CanonicalResourceURI: testResourceURI,
		AuthorizationServers: []string{"https://sso.example.internal"},
		Keys:                 auth.NewStaticJWKSProvider(map[string]*rsa.PublicKey{"k1": &privKey.PublicKey}),
		Store:                h.authStore,
	})
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	h.verifier = verifier

	downstreamAuth := auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{
		Store:   h.authStore,
		Secrets: h.secretResolver,
	})
	permClient := auth.NewPermissionClient(h.permServer.Client(), celEng, downstreamAuth, auth.NewInMemoryPermissionCache())

	h.wsBus = workspace.NewStateBus(workspace.NewInMemoryWorkspaceStore(), workspace.NewInMemoryBroadcaster(), celEng)
	h.approvalStore = approval.NewInMemoryApprovalStore()
	h.resilience = pipeline.NewResilienceManager(nil)

	packStore := control.NewInMemoryPackStore()
	appEngine, err := approval.NewEngine(approval.EngineConfig{
		Store:        h.approvalStore,
		WorkspaceBus: h.wsBus,
		CEL:          celEng,
		Verifier:     verifier,
		Packs:        packStore,
	})
	if err != nil {
		t.Fatalf("approval.NewEngine: %v", err)
	}
	h.approvalEngine = appEngine

	authenticator := control.NewStaticTokenAuthenticator(map[string]control.AdminPrincipal{
		tokenPlatformAdmin: {UserID: "admin-1", Role: control.RolePlatformAdmin, DisplayName: "Platform Admin"},
		tokenOperator:      {UserID: "ops-1", Role: control.RoleOperator, DisplayName: "Site Operator"},
		tokenAuditor:       {UserID: "audit-1", Role: control.RoleAuditor, DisplayName: "Security Auditor"},
	})

	api, err := control.NewAPI(control.Config{
		HubEnv:           hubEnv,
		Authenticator:    authenticator,
		PackStore:        packStore,
		AuthStore:        h.authStore,
		ApprovalEngine:   h.approvalEngine,
		ApprovalStore:    h.approvalStore,
		PermissionClient: permClient,
		EnvelopeCipher:   h.cipher,
		SecretResolver:   h.secretResolver,
		Resilience:       h.resilience,
	})
	if err != nil {
		t.Fatalf("control.NewAPI: %v", err)
	}
	h.api = api
	h.handler = api.Handler()
	return h
}

func doJSONRequest(t *testing.T, handler http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if raw, ok := body.(string); ok {
			buf.WriteString(raw)
		} else if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode request body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func samplePack(id, version, env, baseURL string) *pack.Pack {
	return &pack.Pack{
		Manifest: pack.Manifest{
			ID:        id,
			Name:      "Store Replenish",
			Namespace: "store",
			Version:   version,
		},
		Connectors: map[string]pack.SystemConnector{
			"wms": {
				ID:       "wms",
				Env:      env,
				BaseURL:  baseURL,
				AuthMode: pack.AuthModeHubSignedHeader,
				Endpoints: map[string]pack.EndpointSpec{
					"stock_query": {
						ID:     "stock_query",
						Method: "GET",
						Path:   "/api/stock",
						Kind:   pack.EndpointKindQuery,
					},
					"save_order": {
						ID:         "save_order",
						Method:     "POST",
						Path:       "/api/orders",
						Kind:       pack.EndpointKindMutation,
						Idempotent: false,
					},
				},
			},
		},
		Capabilities: map[string]pack.Capability{
			"store.replenish": {
				ID:   "store.replenish",
				Name: "Store Replenish",
				QueryPipeline: &pack.PipelineSpec{
					Timeout: "5s",
					Steps: []pack.StepSpec{
						{ID: "fetch_stock", Op: pack.OpCall, Call: "wms.stock_query"},
					},
				},
				SaveEndpoint: &pack.EndpointRef{ConnectorID: "wms", EndpointID: "save_order"},
			},
		},
	}
}

func TestControlAPI_AdminAuthAndRoleSeparation(t *testing.T) {
	h := newTestHarness(t, pack.EnvProd)

	// 1. Missing token -> 401
	rec := doJSONRequest(t, h.handler, http.MethodGet, "/control/v1/packs", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: expected 401, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 2. Invalid token -> 401
	rec = doJSONRequest(t, h.handler, http.MethodGet, "/control/v1/audit", "invalid-token", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token: expected 401, got %d", rec.Code)
	}

	// 3. Auditor CAN read /audit and /packs
	rec = doJSONRequest(t, h.handler, http.MethodGet, "/control/v1/audit", tokenAuditor, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("auditor GET /audit: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	rec = doJSONRequest(t, h.handler, http.MethodGet, "/control/v1/packs", tokenAuditor, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("auditor GET /packs: expected 200, got %d", rec.Code)
	}

	// 4. Auditor CANNOT install pack, create kill-switch, revoke user, upsert connector, or resolve-manual (403)
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/install", tokenAuditor, map[string]any{
		"pack": samplePack("store-pack", "1.0.0", pack.EnvProd, "https://wms.prod.internal"),
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("auditor POST /packs/install: expected 403, got %d", rec.Code)
	}

	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/kill-switches", tokenAuditor, map[string]any{
		"level": "global", "mode": "readonly",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("auditor POST /kill-switches: expected 403, got %d", rec.Code)
	}

	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/users/u-1/revoke", tokenAuditor, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("auditor POST /users/u-1/revoke: expected 403, got %d", rec.Code)
	}

	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/changes/chg-1/resolve-manual", tokenAuditor, map[string]any{
		"resolution": "confirmed_not_executed", "reason": "test",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("auditor POST /changes/chg-1/resolve-manual: expected 403, got %d", rec.Code)
	}

	// 5. Operator CANNOT install packs or write connector secrets (platform_admin only -> 403)
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/install", tokenOperator, map[string]any{
		"pack": samplePack("store-pack", "1.0.0", pack.EnvProd, "https://wms.prod.internal"),
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator POST /packs/install: expected 403, got %d", rec.Code)
	}

	rec = doJSONRequest(t, h.handler, http.MethodPut, "/control/v1/connectors", tokenOperator, map[string]any{
		"connector": pack.SystemConnector{
			ID: "wms", Env: pack.EnvProd, BaseURL: "https://wms.prod.internal", AuthMode: pack.AuthModeServiceAccount,
		},
		"secret": "top-secret",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator PUT /connectors: expected 403, got %d", rec.Code)
	}

	// 6. Operator CAN manage kill-switches
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/kill-switches", tokenOperator, map[string]any{
		"level": "pack", "target": "store-pack", "mode": "readonly", "reason": "incident",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("operator POST /kill-switches: expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestControlAPI_PackInstallEnvMismatchAndMultiVersionRollback(t *testing.T) {
	h := newTestHarness(t, pack.EnvProd)

	// 1. Installing dev pack into prod Hub MUST fail with 400 ErrEnvMismatch
	devPack := samplePack("store-replenish", "1.0.0", pack.EnvDev, "https://wms.dev.internal")
	rec := doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/install", tokenPlatformAdmin, map[string]any{
		"pack": devPack,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on env mismatch, got %d (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ENV_MISMATCH") && !strings.Contains(rec.Body.String(), pack.ErrEnvMismatch.Error()) {
		t.Fatalf("expected ErrEnvMismatch indication, got: %s", rec.Body.String())
	}

	// 2. Installing invalid pack (SSRF raw URL) MUST fail with 400 validation errors
	badPack := samplePack("store-replenish", "1.0.0", pack.EnvProd, "https://wms.prod.internal")
	badPack.Capabilities["store.replenish"].QueryPipeline.Steps[0].Call = "http://169.254.169.254/latest/meta-data"
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/install", tokenPlatformAdmin, map[string]any{
		"pack": badPack,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid pack, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 3. Install matching prod pack v1.0.0 -> succeeds
	prodV1 := samplePack("store-replenish", "1.0.0", pack.EnvProd, "https://wms.prod.internal")
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/install", tokenPlatformAdmin, map[string]any{
		"pack": prodV1,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("install v1.0.0: expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 4. Install v2.0.0 -> active switches to 2.0.0 while 1.0.0 remains pinned/readable
	prodV2 := samplePack("store-replenish", "2.0.0", pack.EnvProd, "https://wms.prod.internal")
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/install", tokenPlatformAdmin, map[string]any{
		"pack": prodV2,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("install v2.0.0: expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Verify GET /packs shows active=2.0.0 and both versions retained
	rec = doJSONRequest(t, h.handler, http.MethodGet, "/control/v1/packs", tokenAuditor, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /packs: expected 200, got %d", rec.Code)
	}
	var listResp struct {
		Packs []control.PackSummary `json:"packs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode packs list: %v", err)
	}
	if len(listResp.Packs) != 1 || listResp.Packs[0].ActiveVersion != "2.0.0" || len(listResp.Packs[0].Versions) != 2 {
		t.Fatalf("unexpected pack summary: %+v", listResp.Packs)
	}

	// 5. Rollback to v1.0.0 -> active becomes 1.0.0, AND pinned v2.0.0 remains readable!
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/store-replenish/rollback", tokenPlatformAdmin, map[string]any{
		"target_version": "1.0.0",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	activePack, err := h.api.PackStore().GetActivePack(context.Background(), "store-replenish")
	if err != nil || activePack.Manifest.Version != "1.0.0" {
		t.Fatalf("expected active version 1.0.0, got %v (err=%v)", activePack, err)
	}
	pinnedV2, err := h.api.PackStore().GetPack(context.Background(), "store-replenish", "2.0.0")
	if err != nil || pinnedV2.Manifest.Version != "2.0.0" {
		t.Fatalf("expected pinned v2.0.0 to remain readable, got %v (err=%v)", pinnedV2, err)
	}
}

func TestControlAPI_ConnectorsEnvelopeEncryptionKeyRotationAndLiveProbe(t *testing.T) {
	h := newTestHarness(t, pack.EnvProd)

	secretPlain := "super-sensitive-hmac-secret-987654"
	conn := pack.SystemConnector{
		ID:       "mall-api",
		Name:     "Mall Core API",
		Env:      pack.EnvProd,
		BaseURL:  h.permServer.URL,
		AuthMode: pack.AuthModeHubSignedHeader,
		PermissionProvider: &pack.PermissionProviderSpec{
			EndpointID:      "get_perms",
			PermissionsExpr: "resp.perms",
			DataScopesExpr:  "resp.scopes",
			CacheTTLSeconds: 180,
		},
		Endpoints: map[string]pack.EndpointSpec{
			"get_perms": {
				ID:     "get_perms",
				Method: "GET",
				Path:   "/api/perms",
				Kind:   pack.EndpointKindQuery,
			},
		},
	}

	// 1. Upsert connector with secret
	rec := doJSONRequest(t, h.handler, http.MethodPut, "/control/v1/connectors", tokenPlatformAdmin, map[string]any{
		"connector": conn,
		"secret":    secretPlain,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /connectors: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secretPlain) {
		t.Fatalf("PUT /connectors leaked plaintext secret in response: %s", rec.Body.String())
	}

	// 2. GET /connectors MUST NEVER return plaintext secret or wrapped_dek/ciphertext
	rec = doJSONRequest(t, h.handler, http.MethodGet, "/control/v1/connectors", tokenAuditor, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /connectors: expected 200, got %d", rec.Code)
	}
	bodyStr := rec.Body.String()
	if strings.Contains(bodyStr, secretPlain) || strings.Contains(bodyStr, "wrapped_dek") || strings.Contains(bodyStr, "ciphertext") {
		t.Fatalf("GET /connectors leaked secret material: %s", bodyStr)
	}
	var connList struct {
		Connectors []control.ConnectorView `json:"connectors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &connList); err != nil {
		t.Fatalf("decode connectors: %v", err)
	}
	if len(connList.Connectors) != 1 || !connList.Connectors[0].HasSecret || connList.Connectors[0].KeyVersion != "kek-v1" {
		t.Fatalf("unexpected connector view: %+v", connList.Connectors)
	}

	// Verify EncryptedSecretResolver & API.ResolveSecret can decrypt the stored envelope
	resolved, err := h.secretResolver.ResolveSecret(context.Background(), "mall-api")
	if err != nil || resolved != secretPlain {
		t.Fatalf("ResolveSecret before rotation: got %q, err=%v", resolved, err)
	}

	// 3. Rotate KMS key to kek-v2 and rewrap all connector envelopes
	kekV2 := make([]byte, 32)
	if _, err := rand.Read(kekV2); err != nil {
		t.Fatalf("rand kek-v2: %v", err)
	}
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/connectors/rotate-key", tokenPlatformAdmin, map[string]any{
		"new_version":        "kek-v2",
		"new_kek_base64":     base64.StdEncoding.EncodeToString(kekV2),
		"retire_old_version": "kek-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /connectors/rotate-key: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Verify connector now uses kek-v2 and still decrypts to identical secret even after kek-v1 retired
	storedRec, err := h.api.ConnectorStore().GetConnector(context.Background(), "mall-api")
	if err != nil || storedRec.KeyVersion != "kek-v2" {
		t.Fatalf("expected key_version kek-v2 after rotation, got %+v (err=%v)", storedRec, err)
	}
	resolvedAfter, err := h.api.ResolveSecret(context.Background(), "mall-api")
	if err != nil || resolvedAfter != secretPlain {
		t.Fatalf("ResolveSecret after rotation+retire: got %q, err=%v", resolvedAfter, err)
	}

	// 4. Live permission probe MUST bypass cache on every call
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/connectors/mall-api/probe-permissions", tokenOperator, map[string]any{
		"user_id": "u-alice",
		"site_id": "S001",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("probe-permissions #1: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var permSet auth.PermissionSet
	if err := json.Unmarshal(rec.Body.Bytes(), &permSet); err != nil {
		t.Fatalf("decode permission set: %v", err)
	}
	if !permSet.Has("mall-api::sku:publish") || !permSet.Has("mall-api::price:approve") {
		t.Fatalf("expected qualified permissions, got %+v", permSet.Permissions)
	}

	// Call probe a second time immediately -> MUST hit upstream server again (bypassCache=true)
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/connectors/mall-api/probe-permissions", tokenOperator, map[string]any{
		"user_id": "u-alice",
		"site_id": "S001",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("probe-permissions #2: expected 200, got %d", rec.Code)
	}
	if h.permCalls != 2 {
		t.Fatalf("expected live probe to bypass cache (2 upstream calls), got %d", h.permCalls)
	}
}

func TestControlAPI_UserMappingsKillSwitchRevocationAuditAndResolveManual(t *testing.T) {
	h := newTestHarness(t, pack.EnvProd)

	// 1. User mapping management (Mode-2 X-Act-As-User)
	rec := doJSONRequest(t, h.handler, http.MethodPut, "/control/v1/user-mappings", tokenPlatformAdmin, map[string]any{
		"user_id":        "u-alice",
		"system_id":      "wms",
		"legacy_user_id": "EMP_8801",
		"site_id":        "S001",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /user-mappings: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	mapped, err := h.authStore.GetUserMapping(context.Background(), "u-alice", "wms")
	if err != nil || mapped != "EMP_8801" {
		t.Fatalf("expected AuthStore user mapping EMP_8801, got %q (err=%v)", mapped, err)
	}
	rec = doJSONRequest(t, h.handler, http.MethodGet, "/control/v1/user-mappings?user_id=u-alice", tokenAuditor, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "EMP_8801") {
		t.Fatalf("GET /user-mappings: expected EMP_8801, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 2. Kill-switches: create, list, verify Verifier blocks writes, delete
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/kill-switches", tokenOperator, map[string]any{
		"id":     "ks-store-ro",
		"level":  "pack",
		"target": "store-replenish",
		"mode":   "readonly",
		"reason": "emergency freeze",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /kill-switches: expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}
	if err := h.verifier.CheckKillSwitch(context.Background(), "store-replenish", "store.replenish", true); !errors.Is(err, auth.ErrKillSwitchBlocked) {
		t.Fatalf("expected kill-switch to block write, got %v", err)
	}
	if err := h.verifier.CheckKillSwitch(context.Background(), "store-replenish", "store.replenish", false); err != nil {
		t.Fatalf("expected readonly kill-switch to allow read, got %v", err)
	}
	rec = doJSONRequest(t, h.handler, http.MethodGet, "/control/v1/kill-switches", tokenAuditor, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ks-store-ro") {
		t.Fatalf("GET /kill-switches: unexpected %d (%s)", rec.Code, rec.Body.String())
	}
	rec = doJSONRequest(t, h.handler, http.MethodDelete, "/control/v1/kill-switches/ks-store-ro", tokenOperator, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /kill-switches: expected 200, got %d", rec.Code)
	}
	if err := h.verifier.CheckKillSwitch(context.Background(), "store-replenish", "store.replenish", true); err != nil {
		t.Fatalf("expected kill-switch removed, got %v", err)
	}

	// 3. User pe revocation immediately invalidates existing RS256 MCP JWT
	tokStr := mintTestMCPJWT(t, h.privKey, "u-bob", 0)
	if _, err := h.verifier.VerifyMCPToken(context.Background(), tokStr); err != nil {
		t.Fatalf("token should be valid before revoke: %v", err)
	}
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/users/u-bob/revoke", tokenOperator, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /users/u-bob/revoke: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if _, err := h.verifier.VerifyMCPToken(context.Background(), tokStr); !errors.Is(err, auth.ErrTokenRevoked) {
		t.Fatalf("expected ErrTokenRevoked after pe bump, got %v", err)
	}

	// 4. Resolve manual_review unlocks business_object_key and writes audit
	now := time.Now().UTC()
	plan := &approval.ChangePlan{
		ChangeID:          "chg-manual-1",
		WorkspaceID:       "ws-1",
		Namespace:         "store",
		PackID:            "store-replenish",
		PackVersion:       "1.0.0",
		CapabilityID:      "store.replenish",
		ActorID:           "u-alice",
		ApproverRoute:     "ROUTE_MANAGER",
		BusinessObjectKey: "order:ORD-42",
		Status:            approval.StatusManualReview,
		Idempotent:        false,
		FrozenSnapshot:    map[string]any{"buyer_phone": "13812345678"},
		Diff:              map[string]any{},
		TraceID:           "trace-manual-42",
		CreatedAt:         now,
		UpdatedAt:         now,
		ExpiresAt:         now.Add(time.Hour),
	}
	if err := h.approvalStore.SavePlan(context.Background(), plan); err != nil {
		t.Fatalf("SavePlan: %v", err)
	}
	if err := h.approvalStore.LockBusinessObject(context.Background(), approval.BusinessObjectLock{
		BusinessObjectKey: "order:ORD-42",
		ChangeID:          "chg-manual-1",
		Namespace:         "store",
		CapabilityID:      "store.replenish",
		Reason:            "timeout",
		LockedBy:          "mgr-1",
		LockToken:         "lck-42",
	}); err != nil {
		t.Fatalf("LockBusinessObject: %v", err)
	}

	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/changes/chg-manual-1/resolve-manual", tokenOperator, map[string]any{
		"resolution": "confirmed_not_executed",
		"reason":     "verified absent in ERP",
		"readback":   map[string]any{"exists": false, "buyer_phone": "13812345678"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /changes/chg-manual-1/resolve-manual: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	lock, err := h.approvalStore.GetBusinessObjectLock(context.Background(), "order:ORD-42")
	if err != nil || lock != nil {
		t.Fatalf("expected business_object_key unlocked, got lock=%+v err=%v", lock, err)
	}

	// 5. GET /audit with trace_id/actor/pack filters returns PII-sanitized records
	rec = doJSONRequest(t, h.handler, http.MethodGet, "/control/v1/audit?trace_id=trace-manual-42&actor_id=u-alice&pack_id=store-replenish", tokenAuditor, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /audit filtered: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "13812345678") {
		t.Fatalf("GET /audit leaked unsanitized phone number: %s", rec.Body.String())
	}
	var auditResp struct {
		Records []approval.AuditRecord `json:"records"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &auditResp); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	if len(auditResp.Records) != 1 || auditResp.Records[0].Action != "resolve_manual_review" {
		t.Fatalf("expected 1 resolve_manual_review audit record, got %+v", auditResp.Records)
	}

	// 6. Prometheus /metrics delegates to pipeline.ResilienceManager.PrometheusText()
	rel, err := h.resilience.Acquire("wms", pack.ResilienceConfig{})
	if err != nil {
		t.Fatalf("resilience.Acquire: %v", err)
	}
	rel(12*time.Millisecond, false)

	rec = doJSONRequest(t, h.handler, http.MethodGet, "/metrics", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics: expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `hub_connector_requests_total{connector="wms"} 1`) {
		t.Fatalf("expected Prometheus metric for wms, got:\n%s", rec.Body.String())
	}
}

func mintTestMCPJWT(t *testing.T, priv *rsa.PrivateKey, sub string, pe int64) string {
	t.Helper()
	claims := jwt.MapClaims{
		"sub":   sub,
		"aud":   testResourceURI,
		"exp":   time.Now().Add(10 * time.Minute).Unix(),
		"iat":   time.Now().Unix(),
		"scope": "mod:store.replenish:read mod:store.replenish:stage",
		"pe":    pe,
		"jti":   "jti-test-1",
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(priv)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signed
}

func TestControlAPI_YAMLInstallDefaultRollbackAndStrictRoleGates(t *testing.T) {
	h := newTestHarness(t, pack.EnvStaging)

	v1YAML := `
manifest:
  id: mall-listing
  namespace: mall
  version: "1.0.0"
connectors:
  mall_api:
    env: staging
    base_url: https://mall.staging.internal
    auth_mode: service_account
    endpoints:
      list_skus:
        method: GET
        path: /api/skus
        kind: query
capabilities:
  mall.list_skus:
    query_pipeline:
      timeout: 5s
      steps:
        - id: q1
          op: call
          call: mall_api.list_skus
`
	v2YAML := strings.ReplaceAll(v1YAML, `version: "1.0.0"`, `version: "1.1.0"`)

	rec := doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/install", tokenPlatformAdmin, map[string]any{
		"pack_yaml": v1YAML,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("install v1 YAML: expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/install", tokenPlatformAdmin, map[string]any{
		"pack_yaml": v2YAML,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("install v2 YAML: expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Operator & auditor forbidden on rollback and rotate-key
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/mall-listing/rollback", tokenOperator, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator rollback: expected 403, got %d", rec.Code)
	}
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/connectors/rotate-key", tokenOperator, map[string]any{
		"new_version": "kek-v2",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("operator rotate-key: expected 403, got %d", rec.Code)
	}
	rec = doJSONRequest(t, h.handler, http.MethodDelete, "/control/v1/kill-switches/ks-any", tokenAuditor, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("auditor delete kill-switch: expected 403, got %d", rec.Code)
	}

	// Default rollback (empty body) automatically reverts 1.1.0 -> 1.0.0
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/packs/mall-listing/rollback", tokenPlatformAdmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("default rollback: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	active, err := h.api.PackStore().GetActivePack(context.Background(), "mall-listing")
	if err != nil || active.Manifest.Version != "1.0.0" {
		t.Fatalf("expected active 1.0.0 after default rollback, got %+v (err=%v)", active, err)
	}
	pinned, err := h.api.PackStore().GetPack(context.Background(), "mall-listing", "1.1.0")
	if err != nil || pinned.Manifest.Version != "1.1.0" {
		t.Fatalf("expected pinned 1.1.0 readable after rollback, got %+v (err=%v)", pinned, err)
	}
}

func TestControlAPI_ProbeFailClosedAndResolveManualErrors(t *testing.T) {
	h := newTestHarness(t, pack.EnvDev)

	// Upstream failing permission provider -> probe MUST return 502 (Fail-Closed)
	failingPerm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream down", http.StatusInternalServerError)
	}))
	defer failingPerm.Close()

	rec := doJSONRequest(t, h.handler, http.MethodPut, "/control/v1/connectors", tokenPlatformAdmin, map[string]any{
		"connector": pack.SystemConnector{
			ID:       "broken-erp",
			Env:      pack.EnvDev,
			BaseURL:  failingPerm.URL,
			AuthMode: pack.AuthModeServiceAccount,
			PermissionProvider: &pack.PermissionProviderSpec{
				EndpointID:      "perms",
				PermissionsExpr: "resp.perms",
			},
			Endpoints: map[string]pack.EndpointSpec{
				"perms": {ID: "perms", Method: "GET", Path: "/perms", Kind: pack.EndpointKindQuery},
			},
		},
		"secret": "svc-token-123",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT broken-erp: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/connectors/broken-erp/probe-permissions", tokenOperator, map[string]any{
		"user_id": "u-1",
	})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("failing permission probe: expected 502 Fail-Closed, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Resolve-manual: unknown change_id -> 404; non-manual_review status -> 409
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/changes/non-existent/resolve-manual", tokenOperator, map[string]any{
		"resolution": "confirmed_not_executed",
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown change_id: expected 404, got %d", rec.Code)
	}

	now := time.Now().UTC()
	if err := h.approvalStore.SavePlan(context.Background(), &approval.ChangePlan{
		ChangeID:       "chg-pending-1",
		WorkspaceID:    "ws-1",
		Namespace:      "store",
		PackID:         "store-replenish",
		PackVersion:    "1.0.0",
		CapabilityID:   "store.replenish",
		ActorID:        "u-1",
		ApproverRoute:  "SELF_CONFIRM",
		Status:         approval.StatusPendingApproval,
		FrozenSnapshot: map[string]any{},
		Diff:           map[string]any{},
		CreatedAt:      now,
		UpdatedAt:      now,
		ExpiresAt:      now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("SavePlan: %v", err)
	}
	rec = doJSONRequest(t, h.handler, http.MethodPost, "/control/v1/changes/chg-pending-1/resolve-manual", tokenOperator, map[string]any{
		"resolution": "confirmed_not_executed",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("non-manual_review plan: expected 409, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Verify X-Admin-Token header authentication works
	req := httptest.NewRequest(http.MethodGet, "/control/v1/packs", nil)
	req.Header.Set("X-Admin-Token", tokenAuditor)
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("X-Admin-Token auth: expected 200, got %d", w.Code)
	}
}

