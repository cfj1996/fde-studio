package approval

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
	"github.com/golang-jwt/jwt/v5"
)

type mockWriteExecutor struct {
	mu            sync.Mutex
	writeCalls    int
	readbackCalls int
	writeFn       func(ctx context.Context, p *pack.Pack, cap pack.Capability, payload map[string]any, principal *auth.Principal) (map[string]any, error)
	readbackFn    func(ctx context.Context, p *pack.Pack, cap pack.Capability, payload map[string]any, principal *auth.Principal) (map[string]any, error)
}

func (m *mockWriteExecutor) ExecuteWrite(ctx context.Context, p *pack.Pack, cap pack.Capability, payload map[string]any, principal *auth.Principal) (map[string]any, error) {
	m.mu.Lock()
	m.writeCalls++
	fn := m.writeFn
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, p, cap, payload, principal)
	}
	return map[string]any{"status": "saved", "order_id": "ORD-2026-001"}, nil
}

func (m *mockWriteExecutor) ExecuteReadback(ctx context.Context, p *pack.Pack, cap pack.Capability, payload map[string]any, principal *auth.Principal) (map[string]any, error) {
	m.mu.Lock()
	m.readbackCalls++
	fn := m.readbackFn
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, p, cap, payload, principal)
	}
	return map[string]any{"found": true, "order_id": "ORD-2026-001", "verified": true}, nil
}

func (m *mockWriteExecutor) WriteCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.writeCalls
}

func (m *mockWriteExecutor) ReadbackCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readbackCalls
}

type approvalTestHarness struct {
	t           *testing.T
	privKey     *rsa.PrivateKey
	authStore   *auth.InMemoryAuthStore
	verifier    *auth.Verifier
	permClient  *auth.PermissionClient
	wsBus       *workspace.StateBus
	store       *InMemoryApprovalStore
	executor    *mockWriteExecutor
	engine      *Engine
	pack        *pack.Pack
	permServer  *httptest.Server
	permHits    atomic.Int64
	permMu      sync.RWMutex
	userPerms   map[string][]string
	permOutage  atomic.Bool
	resourceURI string
}

func newApprovalHarness(t *testing.T) *approvalTestHarness {
	t.Helper()

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}

	h := &approvalTestHarness{
		t:           t,
		privKey:     privKey,
		resourceURI: "https://hub.example.com/mcp",
		userPerms: map[string][]string{
			"manager-bob": {"store:discount:approve", "store:discount:edit"},
			"user-alice":  {"store:discount:edit"},
			"user-eve":    {},
		},
	}

	h.permServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.permHits.Add(1)
		if h.permOutage.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"upstream_down"}`))
			return
		}
		uid := r.URL.Query().Get("user_id")
		h.permMu.RLock()
		perms := append([]string(nil), h.userPerms[uid]...)
		h.permMu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user_id":     uid,
			"permissions": perms,
		})
	}))
	t.Cleanup(h.permServer.Close)

	celEng, err := celengine.NewEngine()
	if err != nil {
		t.Fatalf("celengine.NewEngine: %v", err)
	}

	h.authStore = auth.NewInMemoryAuthStore()
	h.verifier, err = auth.NewVerifier(auth.VerifierConfig{
		CanonicalResourceURI: h.resourceURI,
		AuthorizationServers: []string{"https://sso.example.com"},
		Keys:                 auth.NewStaticJWKSProvider(map[string]*rsa.PublicKey{"k1": &privKey.PublicKey}),
		Store:                h.authStore,
	})
	if err != nil {
		t.Fatalf("auth.NewVerifier: %v", err)
	}

	h.permClient = auth.NewPermissionClient(h.permServer.Client(), celEng, nil, auth.NewInMemoryPermissionCache())
	h.wsBus = workspace.NewStateBus(nil, nil, celEng)
	h.store = NewInMemoryApprovalStore()
	h.executor = &mockWriteExecutor{}

	h.pack = &pack.Pack{
		Manifest: pack.Manifest{
			ID:        "store-replenish",
			Namespace: "store",
			Version:   "1.4.0",
		},
		Connectors: map[string]pack.SystemConnector{
			"finance-api": {
				ID:       "finance-api",
				Env:      pack.EnvDev,
				BaseURL:  h.permServer.URL,
				AuthMode: pack.AuthModeServiceAccount,
				PermissionProvider: &pack.PermissionProviderSpec{
					EndpointID:      "get_permissions",
					PermissionsExpr: "resp.permissions",
					CacheTTLSeconds: 300,
				},
				Endpoints: map[string]pack.EndpointSpec{
					"get_permissions": {ID: "get_permissions", Method: "GET", Path: "/perms", Kind: pack.EndpointKindQuery},
					"save_discount":   {ID: "save_discount", Method: "POST", Path: "/discount/save", Kind: pack.EndpointKindMutation, Idempotent: false},
					"get_discount":    {ID: "get_discount", Method: "GET", Path: "/discount/get", Kind: pack.EndpointKindQuery},
				},
			},
		},
		Surfaces: map[string]pack.A2UISurface{
			"discount_review": {ID: "discount_review", Version: "2.1.0"},
		},
		Capabilities: map[string]pack.Capability{
			"store.price.discount": {
				ID:        "store.price.discount",
				SurfaceID: "discount_review",
				RequiredPermissions: pack.PermissionRequirement{
					ConnectorID: "finance-api",
					Match:       "ALL",
					Keys:        []string{"store:discount:edit"},
				},
				ApprovalPermissions: pack.PermissionRequirement{
					ConnectorID: "finance-api",
					Match:       "ALL",
					Keys:        []string{"store:discount:approve"},
				},
				Guardrails: []pack.GuardrailRule{
					{
						ID:      "cost_floor_80pct",
						Expr:    "draft.items.all(i, i.sale_price >= i.cost_price * 0.8)",
						Message: "Sale price cannot be below 80% of cost price",
					},
				},
				ApprovalRouteExpr:     `draft.discount < 0.75 ? "ROUTE_FINANCE_MANAGER" : "SELF_CONFIRM"`,
				BusinessObjectKeyExpr: `"store:discount:" + string(draft.batch_id)`,
				SaveEndpoint:          &pack.EndpointRef{ConnectorID: "finance-api", EndpointID: "save_discount"},
				ReadbackEndpoint:      &pack.EndpointRef{ConnectorID: "finance-api", EndpointID: "get_discount"},
				Idempotent:            false,
			},
		},
	}

	h.engine, err = NewEngine(EngineConfig{
		Store:           h.store,
		WorkspaceBus:    h.wsBus,
		CEL:             celEng,
		Verifier:        h.verifier,
		Permissions:     h.permClient,
		Executor:        h.executor,
		Packs:           NewStaticPackProvider(h.pack),
		Sanitizer:       security.NewSanitizer(),
		ApprovalBaseURL: "https://hub.example.com/approvals",
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	return h
}

func (h *approvalTestHarness) signApprovalJWT(sub, siteID, changeID, jti string, pe int64, scope string) string {
	h.t.Helper()
	claims := jwt.MapClaims{
		"sub":       sub,
		"aud":       h.resourceURI,
		"token_use": "approval_session",
		"change_id": changeID,
		"site_id":   siteID,
		"scope":     scope,
		"pe":        pe,
		"jti":       jti,
		"exp":       time.Now().Add(10 * time.Minute).Unix(),
		"iat":       time.Now().Unix(),
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(h.privKey)
	if err != nil {
		h.t.Fatalf("signApprovalJWT: %v", err)
	}
	return signed
}

func TestApproval_CELHardGuardrailBlocksBeforeApprovalLink(t *testing.T) {
	ctx := context.Background()
	h := newApprovalHarness(t)

	ws, err := h.wsBus.Open(ctx, workspace.OpenRequest{
		Namespace:      "store",
		PackID:         "store-replenish",
		PackVersion:    "1.4.0",
		SurfaceID:      "discount_review",
		SurfaceVersion: "2.1.0",
		OwnerID:        "user-alice",
		SiteID:         "site-sh-01",
		DataModel: map[string]any{
			"batch_id": "BATCH-900",
			"discount": 0.15,
			"items": []any{
				map[string]any{"sku_id": "SKU-BAD", "sale_price": 59.9, "cost_price": 400.0},
			},
		},
	})
	if err != nil {
		t.Fatalf("Open workspace: %v", err)
	}

	plan, err := h.engine.StageFromWorkspace(ctx, StageRequest{
		WorkspaceID:  ws.ID,
		CapabilityID: "store.price.discount",
		Actor:        &auth.Principal{Sub: "user-alice", SiteID: "site-sh-01"},
	})
	if plan != nil {
		t.Fatalf("expected NO ChangePlan when CEL guardrail blocks, got %+v", plan)
	}
	if !errors.Is(err, ErrGuardrailBlocked) {
		t.Fatalf("expected ErrGuardrailBlocked, got %v", err)
	}
	var gErr *GuardrailBlockedError
	if !errors.As(err, &gErr) {
		t.Fatalf("expected *GuardrailBlockedError, got %T", err)
	}
	if gErr.RuleID != "cost_floor_80pct" || !strings.Contains(gErr.Message, "80%") {
		t.Fatalf("unexpected guardrail error details: %+v", gErr)
	}

	// Confirm zero plans exist for actor, while blocked event is audited.
	hist, err := h.engine.ListHistoryByActor(ctx, "user-alice", 10)
	if err != nil || len(hist) != 0 {
		t.Fatalf("expected 0 plans in history, got %d (err=%v)", len(hist), err)
	}
	audits, err := h.engine.ListAudit(ctx, AuditFilter{ActorID: "user-alice"})
	if err != nil || len(audits) == 0 || audits[0].Action != "stage_guardrail_blocked" {
		t.Fatalf("expected blocked audit entry, got %+v (err=%v)", audits, err)
	}
}

func TestApproval_SingleWriteEndpointRuleEnforced(t *testing.T) {
	ctx := context.Background()
	h := newApprovalHarness(t)

	// Add a capability violating the single-write-endpoint rule.
	h.pack.Capabilities["store.multi.write"] = pack.Capability{
		ID: "store.multi.write",
		SaveEndpoints: []pack.EndpointRef{
			{ConnectorID: "finance-api", EndpointID: "save_discount"},
			{ConnectorID: "finance-api", EndpointID: "save_discount"},
		},
	}

	ws, err := h.wsBus.Open(ctx, workspace.OpenRequest{
		Namespace:   "store",
		PackID:      "store-replenish",
		PackVersion: "1.4.0",
		OwnerID:     "user-alice",
		DataModel:   map[string]any{"batch_id": "B-MULTI"},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	if _, err := h.engine.StageFromWorkspace(ctx, StageRequest{
		WorkspaceID:  ws.ID,
		CapabilityID: "store.multi.write",
		Actor:        &auth.Principal{Sub: "user-alice"},
	}); !errors.Is(err, ErrMultipleWriteEndpoints) {
		t.Fatalf("expected ErrMultipleWriteEndpoints, got %v", err)
	}
}

func TestApproval_HappyPathDiffApproveExecuteReadbackAndPIIAudit(t *testing.T) {
	ctx := context.Background()
	h := newApprovalHarness(t)

	ws, err := h.wsBus.Open(ctx, workspace.OpenRequest{
		Namespace:      "store",
		PackID:         "store-replenish",
		PackVersion:    "1.4.0",
		SurfaceID:      "discount_review",
		SurfaceVersion: "2.1.0",
		OwnerID:        "user-alice",
		SiteID:         "site-sh-01",
		BaseSnapshot: map[string]any{
			"batch_id":    "BATCH-101",
			"discount":    0.90,
			"buyer_phone": "13812345678",
			"api_token":   "super-secret-token-value",
			"items": []any{
				map[string]any{"sku_id": "SKU-1", "sale_price": 450.0, "cost_price": 400.0},
			},
		},
		DataModel: map[string]any{
			"batch_id":    "BATCH-101",
			"discount":    0.70,
			"buyer_phone": "13812345678",
			"api_token":   "super-secret-token-value",
			"items": []any{
				map[string]any{"sku_id": "SKU-1", "sale_price": 350.0, "cost_price": 400.0},
			},
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	plan, err := h.engine.StageFromWorkspace(ctx, StageRequest{
		WorkspaceID:  ws.ID,
		CapabilityID: "store.price.discount",
		Actor:        &auth.Principal{Sub: "user-alice", SiteID: "site-sh-01"},
		TraceID:      "trace-happy-001",
	})
	if err != nil {
		t.Fatalf("StageFromWorkspace: %v", err)
	}
	if plan.Status != StatusPendingApproval {
		t.Fatalf("expected pending_approval, got %q", plan.Status)
	}
	if plan.ApproverRoute != "ROUTE_FINANCE_MANAGER" {
		t.Fatalf("expected ROUTE_FINANCE_MANAGER, got %q", plan.ApproverRoute)
	}
	if plan.PackVersion != "1.4.0" || plan.SurfaceVersion != "2.1.0" {
		t.Fatalf("expected pinned versions 1.4.0/2.1.0, got %s/%s", plan.PackVersion, plan.SurfaceVersion)
	}
	changed := plan.Diff["changed"].(map[string]any)
	if _, ok := changed["discount"]; !ok {
		t.Fatalf("expected discount in diff.changed, got %+v", plan.Diff)
	}

	// Verify Inbox & History queries.
	pending, err := h.engine.ListPendingForApprover(ctx, []string{"ROUTE_FINANCE_MANAGER"})
	if err != nil || len(pending) != 1 || pending[0].ChangeID != plan.ChangeID {
		t.Fatalf("expected 1 pending plan for ROUTE_FINANCE_MANAGER, got %+v (err=%v)", pending, err)
	}
	hist, err := h.engine.ListHistoryByActor(ctx, "user-alice", 10)
	if err != nil || len(hist) != 1 || hist[0].ChangeID != plan.ChangeID {
		t.Fatalf("expected 1 plan in actor history, got %+v (err=%v)", hist, err)
	}

	// Pre-warm permission cache for manager-bob so we can prove Confirm bypasses cache live!
	bob := &auth.Principal{Sub: "manager-bob", SiteID: "site-sh-01"}
	if _, err := h.permClient.FetchPermissions(ctx, h.pack.Connectors["finance-api"], bob, false); err != nil {
		t.Fatalf("pre-warm FetchPermissions: %v", err)
	}
	hitsBeforeConfirm := h.permHits.Load()

	approvalToken := h.signApprovalJWT("manager-bob", "site-sh-01", plan.ChangeID, "jti-happy-1", 0, "mod:store.price.discount:approve")
	executed, err := h.engine.Confirm(ctx, plan.ChangeID, approvalToken, bob)
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if executed.Status != StatusExecuted || !executed.Dispatched {
		t.Fatalf("expected executed & dispatched plan, got %+v", executed)
	}
	if h.permHits.Load() <= hitsBeforeConfirm {
		t.Fatalf("Confirm MUST bypass permission cache and hit live provider; hits before=%d after=%d", hitsBeforeConfirm, h.permHits.Load())
	}
	if h.executor.WriteCalls() != 1 || h.executor.ReadbackCalls() != 1 {
		t.Fatalf("expected 1 write + 1 readback, got write=%d readback=%d", h.executor.WriteCalls(), h.executor.ReadbackCalls())
	}
	if executed.Readback["verified"] != true {
		t.Fatalf("expected readback stored on plan, got %+v", executed.Readback)
	}

	// Workspace must be archived on success.
	wsAfter, err := h.wsBus.Get(ctx, ws.ID, "user-alice", "store")
	if err != nil || wsAfter.Status != workspace.StatusArchived {
		t.Fatalf("expected workspace archived after Confirm, got %+v (err=%v)", wsAfter, err)
	}

	// Immutable audit record must carry trace_id and PII-sanitized payload (phone masked, token redacted).
	audits, err := h.engine.ListAudit(ctx, AuditFilter{ChangeID: plan.ChangeID, TraceID: "trace-happy-001"})
	if err != nil || len(audits) == 0 {
		t.Fatalf("expected audit records for trace-happy-001, got %+v (err=%v)", audits, err)
	}
	var execAudit *AuditRecord
	for i := range audits {
		if audits[i].Action == "confirm_execute" {
			execAudit = &audits[i]
			break
		}
	}
	if execAudit == nil {
		t.Fatalf("missing confirm_execute audit record: %+v", audits)
	}
	snap := execAudit.SanitizedPayload["frozen_snapshot"].(map[string]any)
	if snap["buyer_phone"] != "138****5678" {
		t.Fatalf("expected buyer_phone masked in audit, got %v", snap["buyer_phone"])
	}
	if snap["api_token"] != security.RedactedPlaceholder {
		t.Fatalf("expected api_token redacted in audit, got %v", snap["api_token"])
	}
}

func TestApproval_PermissionRevocationAndProviderFailureFailClosedAtConfirm(t *testing.T) {
	ctx := context.Background()
	h := newApprovalHarness(t)

	stagePlan := func(batchID string) *ChangePlan {
		ws, err := h.wsBus.Open(ctx, workspace.OpenRequest{
			Namespace:   "store",
			PackID:      "store-replenish",
			PackVersion: "1.4.0",
			OwnerID:     "user-alice",
			SiteID:      "site-sh-01",
			DataModel: map[string]any{
				"batch_id": batchID,
				"discount": 0.70,
				"items":    []any{map[string]any{"sku_id": "SKU-1", "sale_price": 350.0, "cost_price": 400.0}},
			},
		})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		p, err := h.engine.StageFromWorkspace(ctx, StageRequest{
			WorkspaceID:  ws.ID,
			CapabilityID: "store.price.discount",
			Actor:        &auth.Principal{Sub: "user-alice", SiteID: "site-sh-01"},
		})
		if err != nil {
			t.Fatalf("StageFromWorkspace: %v", err)
		}
		return p
	}

	bob := &auth.Principal{Sub: "manager-bob", SiteID: "site-sh-01"}

	// Pre-warm cache while manager-bob still has approve permission key.
	if _, err := h.permClient.FetchPermissions(ctx, h.pack.Connectors["finance-api"], bob, false); err != nil {
		t.Fatalf("pre-warm: %v", err)
	}

	// Subtest 1: Upstream revokes manager-bob's approve key right before Confirm -> bypass-cache check MUST reject!
	plan1 := stagePlan("BATCH-REVOKE")
	h.permMu.Lock()
	h.userPerms["manager-bob"] = []string{"store:discount:edit"} // approve key removed!
	h.permMu.Unlock()

	tok1 := h.signApprovalJWT("manager-bob", "site-sh-01", plan1.ChangeID, "jti-rev-1", 0, "mod:store.price.discount:approve")
	if _, err := h.engine.Confirm(ctx, plan1.ChangeID, tok1, bob); !errors.Is(err, auth.ErrPermissionDenied) {
		t.Fatalf("expected auth.ErrPermissionDenied after upstream key revocation, got %v", err)
	}
	if h.executor.WriteCalls() != 0 {
		t.Fatalf("ExecuteWrite must NOT be called when permission revoked, got %d", h.executor.WriteCalls())
	}

	// Subtest 2: Restore key & cache, then simulate upstream permission provider outage -> Fail-Closed!
	h.permMu.Lock()
	h.userPerms["manager-bob"] = []string{"store:discount:approve"}
	h.permMu.Unlock()
	_, _ = h.permClient.FetchPermissions(ctx, h.pack.Connectors["finance-api"], bob, true)

	plan2 := stagePlan("BATCH-OUTAGE")
	h.permOutage.Store(true)
	tok2 := h.signApprovalJWT("manager-bob", "site-sh-01", plan2.ChangeID, "jti-outage-1", 0, "mod:store.price.discount:approve")
	if _, err := h.engine.Confirm(ctx, plan2.ChangeID, tok2, bob); !errors.Is(err, auth.ErrPermissionProviderFailed) {
		t.Fatalf("expected Fail-Closed auth.ErrPermissionProviderFailed on outage, got %v", err)
	}
	if h.executor.WriteCalls() != 0 {
		t.Fatalf("ExecuteWrite must NOT be called during permission outage, got %d", h.executor.WriteCalls())
	}
}

func TestApproval_NonIdempotentTimeoutEntersManualReviewAndLocksObject(t *testing.T) {
	ctx := context.Background()
	h := newApprovalHarness(t)

	// Simulate non-idempotent downstream timeout + inconclusive readback (record not found).
	h.executor.writeFn = func(ctx context.Context, p *pack.Pack, cap pack.Capability, payload map[string]any, principal *auth.Principal) (map[string]any, error) {
		return nil, context.DeadlineExceeded
	}
	h.executor.readbackFn = func(ctx context.Context, p *pack.Pack, cap pack.Capability, payload map[string]any, principal *auth.Principal) (map[string]any, error) {
		return map[string]any{"found": false}, nil
	}

	ws, err := h.wsBus.Open(ctx, workspace.OpenRequest{
		Namespace:   "store",
		PackID:      "store-replenish",
		PackVersion: "1.4.0",
		OwnerID:     "user-alice",
		SiteID:      "site-sh-01",
		DataModel: map[string]any{
			"batch_id": "BATCH-LOCK-1",
			"discount": 0.70,
			"items":    []any{map[string]any{"sku_id": "SKU-1", "sale_price": 350.0, "cost_price": 400.0}},
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	plan, err := h.engine.StageFromWorkspace(ctx, StageRequest{
		WorkspaceID:  ws.ID,
		CapabilityID: "store.price.discount",
		Actor:        &auth.Principal{Sub: "user-alice", SiteID: "site-sh-01"},
	})
	if err != nil {
		t.Fatalf("StageFromWorkspace: %v", err)
	}

	bob := &auth.Principal{Sub: "manager-bob", SiteID: "site-sh-01"}
	tok := h.signApprovalJWT("manager-bob", "site-sh-01", plan.ChangeID, "jti-timeout-1", 0, "mod:store.price.discount:approve")
	res, err := h.engine.Confirm(ctx, plan.ChangeID, tok, bob)
	if err != nil {
		t.Fatalf("Confirm non-idempotent timeout should transition cleanly to manual_review, got err=%v", err)
	}
	if res.Status != StatusManualReview {
		t.Fatalf("expected StatusManualReview, got %q", res.Status)
	}
	// MUST NEVER retry non-idempotent write!
	if h.executor.WriteCalls() != 1 {
		t.Fatalf("non-idempotent write must NEVER retry, expected 1 call, got %d", h.executor.WriteCalls())
	}

	// Subsequent StageFromWorkspace on same business_object_key MUST fail with ErrBusinessObjectLocked.
	_, err = h.engine.StageFromWorkspace(ctx, StageRequest{
		WorkspaceID:  ws.ID,
		CapabilityID: "store.price.discount",
		Actor:        &auth.Principal{Sub: "user-alice", SiteID: "site-sh-01"},
	})
	if !errors.Is(err, ErrBusinessObjectLocked) {
		t.Fatalf("expected ErrBusinessObjectLocked for duplicate staging, got %v", err)
	}

	// Operator reconciles via ResolveManualReview -> unlocks object and writes immutable audit.
	resolved, err := h.engine.ResolveManualReview(ctx, plan.ChangeID, "confirmed_not_applied", "op-admin", "Verified absent in Java DB", map[string]any{"db_checked": true})
	if err != nil {
		t.Fatalf("ResolveManualReview failed: %v", err)
	}
	if resolved.Status != StatusResolved {
		t.Fatalf("expected StatusResolved, got %q", resolved.Status)
	}

	// Staging on the same business_object_key now succeeds again.
	reStaged, err := h.engine.StageFromWorkspace(ctx, StageRequest{
		WorkspaceID:  ws.ID,
		CapabilityID: "store.price.discount",
		Actor:        &auth.Principal{Sub: "user-alice", SiteID: "site-sh-01"},
	})
	if err != nil || reStaged.Status != StatusPendingApproval {
		t.Fatalf("expected StageFromWorkspace to succeed after unlock, got %+v (err=%v)", reStaged, err)
	}
}

func TestApproval_SingleUseTokenReplayAndPolicyEpochRevocation(t *testing.T) {
	ctx := context.Background()
	h := newApprovalHarness(t)

	stagePlan := func(batchID string) *ChangePlan {
		ws, _ := h.wsBus.Open(ctx, workspace.OpenRequest{
			Namespace:   "store",
			PackID:      "store-replenish",
			PackVersion: "1.4.0",
			OwnerID:     "user-alice",
			SiteID:      "site-sh-01",
			DataModel: map[string]any{
				"batch_id": batchID,
				"discount": 0.70,
				"items":    []any{map[string]any{"sku_id": "SKU-1", "sale_price": 350.0, "cost_price": 400.0}},
			},
		})
		p, err := h.engine.StageFromWorkspace(ctx, StageRequest{
			WorkspaceID:  ws.ID,
			CapabilityID: "store.price.discount",
			Actor:        &auth.Principal{Sub: "user-alice", SiteID: "site-sh-01"},
		})
		if err != nil {
			t.Fatalf("StageFromWorkspace(%s): %v", batchID, err)
		}
		return p
	}

	bob := &auth.Principal{Sub: "manager-bob", SiteID: "site-sh-01"}

	// 1. Single-use JTI replay protection.
	planA := stagePlan("BATCH-JTI-A")
	planB := stagePlan("BATCH-JTI-B")
	tokA := h.signApprovalJWT("manager-bob", "site-sh-01", planA.ChangeID, "jti-single-use", 0, "mod:store.price.discount:approve")
	if _, err := h.engine.Confirm(ctx, planA.ChangeID, tokA, bob); err != nil {
		t.Fatalf("first Confirm(planA) failed: %v", err)
	}

	// Replaying the same JTI on planB must fail with ErrTokenAlreadyUsed.
	tokBReplay := h.signApprovalJWT("manager-bob", "site-sh-01", planB.ChangeID, "jti-single-use", 0, "mod:store.price.discount:approve")
	if _, err := h.engine.Confirm(ctx, planB.ChangeID, tokBReplay, bob); !errors.Is(err, ErrTokenAlreadyUsed) {
		t.Fatalf("expected ErrTokenAlreadyUsed on JTI replay, got %v", err)
	}
	// Calling Confirm again on already-dispatched planA with fresh JTI must fail with ErrAlreadyDispatched.
	tokAFresh := h.signApprovalJWT("manager-bob", "site-sh-01", planA.ChangeID, "jti-fresh-2", 0, "mod:store.price.discount:approve")
	if _, err := h.engine.Confirm(ctx, planA.ChangeID, tokAFresh, bob); !errors.Is(err, ErrAlreadyDispatched) {
		t.Fatalf("expected ErrAlreadyDispatched on second Confirm(planA), got %v", err)
	}

	// 2. Policy Epoch (pe) revocation between stage and confirm.
	planC := stagePlan("BATCH-PE")
	tokC := h.signApprovalJWT("manager-bob", "site-sh-01", planC.ChangeID, "jti-pe-1", 0, "mod:store.price.discount:approve")
	if _, err := h.authStore.IncrementPolicyEpoch(ctx, "manager-bob"); err != nil {
		t.Fatalf("IncrementPolicyEpoch: %v", err)
	}
	if _, err := h.engine.Confirm(ctx, planC.ChangeID, tokC, bob); !errors.Is(err, auth.ErrTokenRevoked) {
		t.Fatalf("expected auth.ErrTokenRevoked after pe bump, got %v", err)
	}

	// 3. Kill-switch blocks staging and confirmation.
	if err := h.authStore.PutKillSwitch(ctx, auth.KillSwitchRule{
		ID:     "ks-store-ro",
		Level:  auth.KillSwitchLevelPack,
		Target: "store-replenish",
		Mode:   auth.KillSwitchModeReadonly,
	}); err != nil {
		t.Fatalf("PutKillSwitch: %v", err)
	}
	tokCNewPE := h.signApprovalJWT("manager-bob", "site-sh-01", planC.ChangeID, "jti-pe-2", 1, "mod:store.price.discount:approve")
	if _, err := h.engine.Confirm(ctx, planC.ChangeID, tokCNewPE, bob); !errors.Is(err, auth.ErrKillSwitchBlocked) {
		t.Fatalf("expected auth.ErrKillSwitchBlocked, got %v", err)
	}
}

func TestApproval_FrozenSnapshotACLAndReject(t *testing.T) {
	ctx := context.Background()
	h := newApprovalHarness(t)

	ws, err := h.wsBus.Open(ctx, workspace.OpenRequest{
		Namespace:   "store",
		PackID:      "store-replenish",
		PackVersion: "1.4.0",
		OwnerID:     "user-alice",
		SiteID:      "site-sh-01",
		DataModel: map[string]any{
			"batch_id": "BATCH-ACL",
			"discount": 0.72,
			"items":    []any{map[string]any{"sku_id": "SKU-1", "sale_price": 360.0, "cost_price": 400.0}},
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	plan, err := h.engine.StageFromWorkspace(ctx, StageRequest{
		WorkspaceID:  ws.ID,
		CapabilityID: "store.price.discount",
		Actor:        &auth.Principal{Sub: "user-alice", SiteID: "site-sh-01"},
	})
	if err != nil {
		t.Fatalf("StageFromWorkspace: %v", err)
	}

	// Owner can read frozen snapshot; mutating returned copy must not alter stored plan.
	ownerSnap, err := h.engine.GetFrozenSnapshot(ctx, plan.ChangeID, &auth.Principal{Sub: "user-alice"})
	if err != nil || ownerSnap["batch_id"] != "BATCH-ACL" {
		t.Fatalf("owner should read frozen snapshot, got %+v (err=%v)", ownerSnap, err)
	}
	ownerSnap["batch_id"] = "TAMPERED"

	// Authorized approver can read intact frozen snapshot.
	approverSnap, err := h.engine.GetFrozenSnapshot(ctx, plan.ChangeID, &auth.Principal{Sub: "manager-bob"})
	if err != nil || approverSnap["batch_id"] != "BATCH-ACL" {
		t.Fatalf("authorized approver should read intact frozen snapshot, got %+v (err=%v)", approverSnap, err)
	}

	// Unrelated user (no approval permission key, not owner) must receive ErrForbidden.
	if _, err := h.engine.GetFrozenSnapshot(ctx, plan.ChangeID, &auth.Principal{Sub: "user-eve"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for unrelated viewer, got %v", err)
	}

	// Unrelated user cannot reject.
	if _, err := h.engine.Reject(ctx, plan.ChangeID, "spam", &auth.Principal{Sub: "user-eve"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for unrelated rejector, got %v", err)
	}

	// Authorized approver can reject.
	rejected, err := h.engine.Reject(ctx, plan.ChangeID, "Margin too low for Q4", &auth.Principal{Sub: "manager-bob"})
	if err != nil || rejected.Status != StatusRejected || rejected.DecidedBy != "manager-bob" {
		t.Fatalf("expected rejected plan, got %+v (err=%v)", rejected, err)
	}
}
