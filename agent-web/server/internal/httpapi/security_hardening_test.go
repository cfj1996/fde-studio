package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestChannelRBAC_MemberForbiddenAndCrossTenantPrincipalEnforced(t *testing.T) {
	env := newTestEnv(t, nil, "")

	// 1. Member role MUST get 403 on PUT /api/v1/channels and POST /api/v1/channels/{id}/test
	jarMember, _ := cookiejar.New(nil)
	clientMember := &http.Client{Jar: jarMember}
	r, _ := clientMember.Post(env.ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"user_id":"emp_member","tenant_id":"ten_a","role":"member"}`))
	r.Body.Close()

	putReq, _ := http.NewRequest(http.MethodPut, env.ts.URL+"/api/v1/channels/wecom-1", strings.NewReader(`{"channel_type":"wecom_ws","name":"Bot","app_id":"a1"}`))
	putResp, err := clientMember.Do(putReq)
	if err != nil {
		t.Fatalf("PUT channel as member: %v", err)
	}
	putResp.Body.Close()
	if putResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member PUT /api/v1/channels, got %d", putResp.StatusCode)
	}

	testResp, _ := clientMember.Post(env.ts.URL+"/api/v1/channels/wecom-1/test", "application/json", strings.NewReader(`{"channel_type":"wecom_ws","text":"hi"}`))
	testResp.Body.Close()
	if testResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member POST /api/v1/channels/test, got %d", testResp.StatusCode)
	}

	// 2. tenant_admin in ten_a MUST be blocked (403) if body tries to spoof tenant_id="ten_b"
	jarAdmin, _ := cookiejar.New(nil)
	clientAdmin := &http.Client{Jar: jarAdmin}
	r2, _ := clientAdmin.Post(env.ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"user_id":"admin_a","tenant_id":"ten_a","role":"tenant_admin"}`))
	r2.Body.Close()

	crossReq, _ := http.NewRequest(http.MethodPut, env.ts.URL+"/api/v1/channels/wecom-cross", strings.NewReader(`{"tenant_id":"ten_b","channel_type":"wecom_ws","name":"Spoof","app_id":"a2"}`))
	crossResp, _ := clientAdmin.Do(crossReq)
	crossResp.Body.Close()
	if crossResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 rejecting cross-tenant body tenant_id, got %d", crossResp.StatusCode)
	}

	// 3. tenant_admin in ten_a succeeds and channel is strictly stamped with principal tenant_id="ten_a"
	okReq, _ := http.NewRequest(http.MethodPut, env.ts.URL+"/api/v1/channels/wecom-ok", strings.NewReader(`{"channel_type":"wecom_ws","name":"OK Bot","app_id":"a3"}`))
	okResp, _ := clientAdmin.Do(okReq)
	var out struct {
		Channel struct {
			TenantID string `json:"tenant_id"`
		} `json:"channel"`
	}
	_ = json.NewDecoder(okResp.Body).Decode(&out)
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK || out.Channel.TenantID != "ten_a" {
		t.Fatalf("expected 200 with principal tenant_id=ten_a, got status=%d body=%+v", okResp.StatusCode, out)
	}
}

func TestStreamRun_FailClosedOnUnknownRunID(t *testing.T) {
	env := newTestEnv(t, nil, "")
	env.login(t, "u_alice")

	resp, err := env.client.Get(env.ts.URL + "/api/v1/assistant/runs/run_does_not_exist/stream")
	if err != nil {
		t.Fatalf("GET unknown run stream: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 404/403 fail-closed on unknown run_id, got %d", resp.StatusCode)
	}
}

type sharedMemSessionBackend struct {
	mu   sync.RWMutex
	rows map[string]SessionUser
}

func (b *sharedMemSessionBackend) SaveSession(_ context.Context, sid string, user SessionUser) error {
	b.mu.Lock()
	b.rows[sid] = user
	b.mu.Unlock()
	return nil
}

func (b *sharedMemSessionBackend) GetSession(_ context.Context, sid string) (SessionUser, bool, error) {
	b.mu.RLock()
	u, ok := b.rows[sid]
	b.mu.RUnlock()
	return u, ok, nil
}

func (b *sharedMemSessionBackend) DeleteSession(_ context.Context, sid string) error {
	b.mu.Lock()
	delete(b.rows, sid)
	b.mu.Unlock()
	return nil
}

type sharedDistLocker struct {
	mu    sync.Mutex
	locks map[string]time.Time
}

func (l *sharedDistLocker) AcquireKey(_ context.Context, key string, ttl time.Duration) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if exp, ok := l.locks[key]; ok && now.Before(exp) {
		return false, nil
	}
	l.locks[key] = now.Add(ttl)
	return true, nil
}

func (l *sharedDistLocker) ReleaseKey(_ context.Context, key string) error {
	l.mu.Lock()
	delete(l.locks, key)
	l.mu.Unlock()
	return nil
}

func TestDistributedRefreshLock_DualReplicaSingleFlightZeroReplay(t *testing.T) {
	var refreshCalls atomic.Int32
	var seenMu sync.Mutex
	usedRefresh := map[string]bool{}

	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/refresh" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			RefreshToken string `json:"refresh_token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// Simulate network latency so both replicas contend simultaneously
		time.Sleep(80 * time.Millisecond)

		seenMu.Lock()
		if usedRefresh[body.RefreshToken] {
			seenMu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"ERR_REFRESH_REPLAY","message":"family revoked"}}`))
			return
		}
		usedRefresh[body.RefreshToken] = true
		seenMu.Unlock()

		refreshCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "jwt_fresh_v2",
			"refresh_token": "rt_fresh_v2",
			"expires_at":    time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339),
		})
	}))
	defer hubSrv.Close()

	hubAuth := NewHubAuthClient(hubSrv.URL, hubSrv.Client())
	sharedBackend := &sharedMemSessionBackend{rows: map[string]SessionUser{}}
	sharedLocker := &sharedDistLocker{locks: map[string]time.Time{}}

	replica1 := NewSessionStoreWithBackend(time.Hour, nil, sharedBackend)
	replica1.SetRefreshLocker(sharedLocker)
	replica2 := NewSessionStoreWithBackend(time.Hour, nil, sharedBackend)
	replica2.SetRefreshLocker(sharedLocker)

	sid, _ := replica1.Create(SessionUser{
		UserID:            "emp_dual",
		TenantID:          "ten_1",
		Role:              "member",
		HubToken:          "jwt_expiring_v1",
		HubRefreshToken:   "rt_v1",
		HubTokenExpiresAt: time.Now().UTC().Add(10 * time.Second), // within 60s leeway
	})
	// Prime replica2's local cache with stale token too!
	if _, ok := replica2.Get(sid); !ok {
		t.Fatal("replica2 failed to load session")
	}

	var wg sync.WaitGroup
	results := make([]SessionUser, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		u, _ := replica1.EnsureFreshHubToken(context.Background(), sid, hubAuth, false)
		results[0] = u
	}()
	go func() {
		defer wg.Done()
		u, _ := replica2.EnsureFreshHubToken(context.Background(), sid, hubAuth, false)
		results[1] = u
	}()
	wg.Wait()

	if calls := refreshCalls.Load(); calls != 1 {
		t.Fatalf("expected EXACTLY 1 upstream refresh across 2 concurrent replicas, got %d", calls)
	}
	for i, u := range results {
		if u.HubToken != "jwt_fresh_v2" {
			t.Fatalf("replica %d expected rotated jwt_fresh_v2, got %q", i+1, u.HubToken)
		}
	}
	// Verify JSON serialization of SessionUser NEVER leaks HubToken or HubRefreshToken
	raw, _ := json.Marshal(results[0])
	if bytes.Contains(raw, []byte("jwt_fresh_v2")) || bytes.Contains(raw, []byte("rt_fresh_v2")) {
		t.Fatalf("SessionUser JSON MUST NOT leak Hub tokens: %s", string(raw))
	}
}
