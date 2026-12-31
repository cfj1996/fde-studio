package bizsession

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStrictAuthRejectsRawBearerAndEmptyHubToken(t *testing.T) {
	client := newFakeRuntimeClient()
	h := NewHandler(HandlerConfig{
		Client:            client,
		SessionCookieName: DefaultSessionCookieName,
		DefaultHubToken:   "dev-fallback-should-never-be-used",
		StrictAuth:        true,
		SessionLookupCtx: func(_ context.Context, sid string) (*CallerIdentity, bool) {
			if sid == "sid-no-hub-token" {
				return &CallerIdentity{UserID: "u1", TenantID: "t1", HubToken: ""}, true
			}
			if sid == "sid-valid" {
				return &CallerIdentity{UserID: "u1", TenantID: "t1", HubToken: "real-hub-jwt"}, true
			}
			return nil, false
		},
	})
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	// 1. Raw unverified Authorization: Bearer must be rejected in strict mode
	req1 := httptest.NewRequest(http.MethodGet, "/api/v2/agent/packs/kp-mall/capabilities", nil)
	req1.Header.Set("Authorization", "Bearer arbitrary-unverified-token")
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for raw bearer in strict mode, got %d", rec1.Code)
	}

	// 2. Cookie session without HubToken must NOT fall back to DefaultHubToken
	req2 := httptest.NewRequest(http.MethodGet, "/api/v2/agent/packs/kp-mall/capabilities", nil)
	req2.AddCookie(&http.Cookie{Name: DefaultSessionCookieName, Value: "sid-no-hub-token"})
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when session has no HubToken in strict mode, got %d", rec2.Code)
	}

	// 3. Cookie session with real HubToken succeeds
	req3 := httptest.NewRequest(http.MethodGet, "/api/v2/agent/packs/kp-mall/capabilities", nil)
	req3.AddCookie(&http.Cookie{Name: DefaultSessionCookieName, Value: "sid-valid"})
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid strict session, got %d body=%s", rec3.Code, rec3.Body.String())
	}
}

func TestMultiReplicaOrchestratorsSyncViaRepoAndDetectStaleVersionConflict(t *testing.T) {
	sharedRepo := NewMemorySessionRepo()
	client := newFakeRuntimeClient()
	caller := CallerIdentity{UserID: "emp_multi", TenantID: "t1", HubToken: "jwt_1"}

	// Two independent orchestrators simulating Replica A and Replica B
	replicaA := NewOrchestratorWithRepo(client, nil, sharedRepo, time.Now)
	replicaB := NewOrchestratorWithRepo(client, nil, sharedRepo, time.Now)

	stA, err := replicaA.CreateSession(context.Background(), caller, "mall", false)
	if err != nil {
		t.Fatalf("Replica A CreateSession: %v", err)
	}

	// Replica B sends a message -> persists v2 to shared repo
	stB, err := replicaB.HandleMessage(context.Background(), caller, stA.SessionID, SendMessageRequest{Content: "你好"})
	if err != nil {
		t.Fatalf("Replica B HandleMessage: %v", err)
	}
	if len(stB.Messages) < 3 {
		t.Fatalf("expected >= 3 messages after Replica B turn, got %d", len(stB.Messages))
	}

	// Replica A reads the session -> MUST reload latest v2 from sharedRepo rather than returning stale v1
	stAReload, err := replicaA.GetSession(context.Background(), caller, stA.SessionID)
	if err != nil {
		t.Fatalf("Replica A GetSession: %v", err)
	}
	if len(stAReload.Messages) != len(stB.Messages) {
		t.Fatalf("Replica A saw stale message count %d vs Replica B %d", len(stAReload.Messages), len(stB.Messages))
	}

	// Direct stale version save must fail with ErrSessionConflict
	stale := &SessionSnapshot{ID: stA.SessionID, Version: 1, UserID: "emp_multi", TenantID: "t1", PackID: "mall"}
	if err := sharedRepo.Save(context.Background(), stale); !errors.Is(err, ErrSessionConflict) {
		t.Fatalf("expected ErrSessionConflict on stale version write, got %v", err)
	}
}
