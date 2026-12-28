package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func setupTestAuthHTTP(t *testing.T) (*httptest.Server, *AccountService, *SessionManager, *InMemoryAuthStore) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	accStore := NewInMemoryAccountStore()
	sessStore := NewInMemorySessionStore()
	epochs := NewInMemoryAuthStore()
	accSvc := NewAccountService(accStore, epochs)
	accSvc.SetSessionStore(sessStore)
	sessMgr, err := NewSessionManager(sessStore, epochs, SessionConfig{
		PrivateKey: priv,
		Issuer:     "fde-hub-test",
	})
	if err != nil {
		t.Fatalf("NewSessionManager: %v", err)
	}
	h := NewAuthHTTPHandler(accSvc, sessMgr)
	h.RateLimiter = NewInMemoryLoginRateLimiter(3, 15*time.Minute)
	h.OpsHubSharedSecret = "shared-hmac-secret"

	mux := http.NewServeMux()
	h.RegisterPublicRoutes(mux)
	h.RegisterAdminRoutes(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, accSvc, sessMgr, epochs
}

func doJSON(t *testing.T, method, url, bearer string, body any, cookie *http.Cookie) *http.Response {
	t.Helper()
	var buf *bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewBuffer(b)
	} else {
		buf = &bytes.Buffer{}
	}
	req, err := http.NewRequest(method, url, buf)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do %s %s: %v", method, url, err)
	}
	return resp
}

func TestAuthHTTP_FullSecurityAndCrossTenantIsolation(t *testing.T) {
	ctx := context.Background()
	ts, accSvc, _, epochs := setupTestAuthHTTP(t)

	// 1. Seed tenant A admin via HMAC internal invite sync (idempotent!).
	tokenHash := HashToken("invtok_sync_test_123456")
	syncBody, _ := json.Marshal(map[string]any{
		"tenant_id":    "ten-a",
		"invite_id":    "inv_sync_a",
		"email":        "admin@tena.local",
		"display_name": "Admin A",
		"token_hash":   tokenHash,
		"expires_at":   time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
	})
	tsStr := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte("shared-hmac-secret"))
	mac.Write([]byte(tsStr + "."))
	mac.Write(syncBody)
	sig := hex.EncodeToString(mac.Sum(nil))

	sReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/internal/v1/onboarding/admin-invite", bytes.NewReader(syncBody))
	sReq.Header.Set("Content-Type", "application/json")
	sReq.Header.Set("X-Ops-Timestamp", tsStr)
	sReq.Header.Set("X-Ops-Signature", sig)
	sResp, err := http.DefaultClient.Do(sReq)
	if err != nil || sResp.StatusCode != http.StatusCreated {
		t.Fatalf("internal sync failed: err=%v status=%v", err, sResp.StatusCode)
	}
	sResp.Body.Close()

	// Bad HMAC rejected.
	badReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/internal/v1/onboarding/admin-invite", bytes.NewReader(syncBody))
	badReq.Header.Set("X-Ops-Timestamp", tsStr)
	badReq.Header.Set("X-Ops-Signature", "deadbeef")
	badResp, _ := http.DefaultClient.Do(badReq)
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on bad HMAC, got %d", badResp.StatusCode)
	}
	badResp.Body.Close()

	// Accept tenant A admin invite.
	accResp := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/invite/accept", "", map[string]any{
		"invite_id": "inv_sync_a",
		"token":     "invtok_sync_test_123456",
		"password":  "AdminPass123!",
	}, nil)
	if accResp.StatusCode != http.StatusCreated {
		t.Fatalf("accept invite failed: %d", accResp.StatusCode)
	}
	var accBody struct {
		User UserAccount `json:"user"`
	}
	_ = json.NewDecoder(accResp.Body).Decode(&accBody)
	accResp.Body.Close()

	// Seed tenant B user directly.
	invB, _ := accSvc.IssueInvite(ctx, IssueInviteInput{TenantID: "ten-b", Email: "user@tenb.local", Role: RoleMember, InvitedBy: "ops"})
	userB, _ := accSvc.AcceptInvite(ctx, invB.Invite.InviteID, invB.InviteToken, "User B", "PassB1234!")
	reqB, _ := accSvc.SubmitAccessRequest(ctx, userB.UserID, "mall.secret", []string{"read"}, "b req")

	// 2. Login as tenant A admin -> cookie Path is "/".
	loginResp := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
		"tenant_id": "ten-a",
		"email":     "admin@tena.local",
		"password":  "AdminPass123!",
	}, nil)
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %d", loginResp.StatusCode)
	}
	var loginData struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.NewDecoder(loginResp.Body).Decode(&loginData)
	var rtCookie *http.Cookie
	for _, c := range loginResp.Cookies() {
		if c.Name == RefreshCookieName {
			rtCookie = c
		}
	}
	loginResp.Body.Close()
	if rtCookie == nil || rtCookie.Path != "/" || !rtCookie.HttpOnly {
		t.Fatalf("unexpected cookie: %+v", rtCookie)
	}

	// 3. Self-disable forbidden.
	selfDis := doJSON(t, http.MethodPost, ts.URL+"/control/v1/accounts/users/"+accBody.User.UserID+"/disable", loginData.AccessToken, nil, nil)
	if selfDis.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on self-disable, got %d", selfDis.StatusCode)
	}
	selfDis.Body.Close()

	// 4. Cross-tenant IDOR blocked (404).
	idorDis := doJSON(t, http.MethodPost, ts.URL+"/control/v1/accounts/users/"+userB.UserID+"/disable", loginData.AccessToken, nil, nil)
	if idorDis.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-tenant disable, got %d", idorDis.StatusCode)
	}
	idorDis.Body.Close()

	idorTok := doJSON(t, http.MethodPost, ts.URL+"/control/v1/accounts/users/"+userB.UserID+"/developer-tokens", loginData.AccessToken, map[string]any{"name": "steal"}, nil)
	if idorTok.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-tenant token issue, got %d", idorTok.StatusCode)
	}
	idorTok.Body.Close()

	idorAR := doJSON(t, http.MethodPost, ts.URL+"/control/v1/accounts/access-requests/"+reqB.RequestID+"/decide", loginData.AccessToken, map[string]any{"approve": true}, nil)
	if idorAR.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-tenant access request decide, got %d", idorAR.StatusCode)
	}
	idorAR.Body.Close()

	// 5. Rate limiting triggers 429 after 3 bad attempts.
	for i := 0; i < 3; i++ {
		bad := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
			"tenant_id": "ten-a",
			"email":     "victim@tena.local",
			"password":  "wrong",
		}, nil)
		if bad.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 before limit, got %d", bad.StatusCode)
		}
		bad.Body.Close()
	}
	locked := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
		"tenant_id": "ten-a",
		"email":     "victim@tena.local",
		"password":  "wrong",
	}, nil)
	if locked.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after rate limit, got %d", locked.StatusCode)
	}
	locked.Body.Close()

	// 6. Refresh rotation + replay detection bumps pe.
	ref1 := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/refresh", "", nil, rtCookie)
	if ref1.StatusCode != http.StatusOK {
		t.Fatalf("refresh failed: %d", ref1.StatusCode)
	}
	ref1.Body.Close()

	replay := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/refresh", "", nil, rtCookie)
	if replay.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replay, got %d", replay.StatusCode)
	}
	replay.Body.Close()
	if pe, _ := epochs.GetPolicyEpoch(ctx, accBody.User.UserID); pe < 1 {
		t.Fatalf("expected pe>=1 after replay, got %d", pe)
	}
}

func TestAuthHTTP_InviteInspectDuplicateAndResend(t *testing.T) {
	ctx := context.Background()
	ts, accSvc, _, _ := setupTestAuthHTTP(t)

	// Seed tenant A admin and login.
	seedA, _ := accSvc.IssueInvite(ctx, IssueInviteInput{
		TenantID: "ten-a", Email: "admin@tena.local", Role: RoleTenantAdmin, InvitedBy: "ops",
	})
	_, _ = accSvc.AcceptInvite(ctx, seedA.Invite.InviteID, seedA.InviteToken, "Admin A", "AdminPass123!")

	seedB, _ := accSvc.IssueInvite(ctx, IssueInviteInput{
		TenantID: "ten-b", Email: "bob@tenb.local", Role: RoleMember, InvitedBy: "ops",
	})

	loginResp := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
		"tenant_id": "ten-a",
		"email":     "admin@tena.local",
		"password":  "AdminPass123!",
	}, nil)
	var loginData struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.NewDecoder(loginResp.Body).Decode(&loginData)
	loginResp.Body.Close()

	// 1. Invalid email rejected (400).
	badEmail := doJSON(t, http.MethodPost, ts.URL+"/control/v1/accounts/invites", loginData.AccessToken, map[string]any{
		"email": "not-an-email",
		"role":  "member",
	}, nil)
	if badEmail.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid email, got %d", badEmail.StatusCode)
	}
	badEmail.Body.Close()

	// 2. Inviting already registered email in same tenant returns 409.
	dupAcc := doJSON(t, http.MethodPost, ts.URL+"/control/v1/accounts/invites", loginData.AccessToken, map[string]any{
		"email": "ADMIN@tena.local",
		"role":  "operator",
	}, nil)
	if dupAcc.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on inviting existing email, got %d", dupAcc.StatusCode)
	}
	dupAcc.Body.Close()

	// 3. Create valid invite -> inspect returns metadata without token_hash.
	createResp := doJSON(t, http.MethodPost, ts.URL+"/control/v1/accounts/invites", loginData.AccessToken, map[string]any{
		"email":        "newbie@tena.local",
		"display_name": "Newbie",
		"role":         "fde_developer",
		"ttl_hours":    48,
	}, nil)
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create invite failed: %d", createResp.StatusCode)
	}
	var created InviteIssueResult
	_ = json.NewDecoder(createResp.Body).Decode(&created)
	createResp.Body.Close()

	inspectOK := doJSON(t, http.MethodGet,
		ts.URL+"/api/v1/auth/invite/inspect?invite_id="+created.Invite.InviteID+"&token="+created.InviteToken,
		"", nil, nil)
	if inspectOK.StatusCode != http.StatusOK {
		t.Fatalf("inspect valid invite failed: %d", inspectOK.StatusCode)
	}
	var inspectBody struct {
		InviteID    string `json:"invite_id"`
		TenantID    string `json:"tenant_id"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
		Status      string `json:"status"`
		TokenHash   string `json:"token_hash"`
	}
	_ = json.NewDecoder(inspectOK.Body).Decode(&inspectBody)
	inspectOK.Body.Close()
	if inspectBody.Email != "newbie@tena.local" || inspectBody.TenantID != "ten-a" || inspectBody.Status != "pending" || inspectBody.TokenHash != "" {
		t.Fatalf("unexpected inspect body: %+v", inspectBody)
	}

	// Wrong token rejected (401).
	inspectBad := doJSON(t, http.MethodGet,
		ts.URL+"/api/v1/auth/invite/inspect?invite_id="+created.Invite.InviteID+"&token=wrong",
		"", nil, nil)
	if inspectBad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token inspect, got %d", inspectBad.StatusCode)
	}
	inspectBad.Body.Close()

	// 4. Cross-tenant resend blocked (404).
	idorResend := doJSON(t, http.MethodPost,
		ts.URL+"/control/v1/accounts/invites/"+seedB.Invite.InviteID+"/resend",
		loginData.AccessToken, nil, nil)
	if idorResend.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-tenant resend, got %d", idorResend.StatusCode)
	}
	idorResend.Body.Close()

	// 5. Resend revokes old invite and issues a new working one.
	resendResp := doJSON(t, http.MethodPost,
		ts.URL+"/control/v1/accounts/invites/"+created.Invite.InviteID+"/resend",
		loginData.AccessToken, map[string]any{"ttl_hours": 24}, nil)
	if resendResp.StatusCode != http.StatusCreated {
		t.Fatalf("resend failed: %d", resendResp.StatusCode)
	}
	var resent InviteIssueResult
	_ = json.NewDecoder(resendResp.Body).Decode(&resent)
	resendResp.Body.Close()

	if resent.Invite.InviteID == created.Invite.InviteID || resent.InviteToken == created.InviteToken {
		t.Fatal("resend must issue a new invite_id and token")
	}
	// Old invite token must now fail inspect and accept.
	oldCheck := doJSON(t, http.MethodGet,
		ts.URL+"/api/v1/auth/invite/inspect?invite_id="+created.Invite.InviteID+"&token="+created.InviteToken,
		"", nil, nil)
	if oldCheck.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on revoked old invite, got %d", oldCheck.StatusCode)
	}
	oldCheck.Body.Close()

	// New invite works end-to-end.
	accResp := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/invite/accept", "", map[string]any{
		"invite_id": resent.Invite.InviteID,
		"token":     resent.InviteToken,
		"password":  "NewbiePass123!",
	}, nil)
	if accResp.StatusCode != http.StatusCreated {
		t.Fatalf("accept resent invite failed: %d", accResp.StatusCode)
	}
	accResp.Body.Close()

	// Accepted invite cannot be inspected as valid or resent.
	usedInspect := doJSON(t, http.MethodGet,
		ts.URL+"/api/v1/auth/invite/inspect?invite_id="+resent.Invite.InviteID+"&token="+resent.InviteToken,
		"", nil, nil)
	if usedInspect.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on accepted invite inspect, got %d", usedInspect.StatusCode)
	}
	usedInspect.Body.Close()

	usedResend := doJSON(t, http.MethodPost,
		ts.URL+"/control/v1/accounts/invites/"+resent.Invite.InviteID+"/resend",
		loginData.AccessToken, nil, nil)
	if usedResend.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on resending accepted invite, got %d", usedResend.StatusCode)
	}
	usedResend.Body.Close()
}

func TestAuthHTTP_InternalProvisionAdminAndLogin(t *testing.T) {
	ts, _, _, _ := setupTestAuthHTTP(t)

	// Simulate bcrypt hash sent from FDE Ops after registration approval.
	pwHash := HashToken("unused")
	_ = pwHash
	accSvc := NewAccountService(NewInMemoryAccountStore(), NewInMemoryAuthStore())
	inv, _ := accSvc.IssueInvite(context.Background(), IssueInviteInput{
		TenantID: "tmp", Email: "hash@example.com", Role: RoleMember, InvitedBy: "ops",
	})
	u, _ := accSvc.AcceptInvite(context.Background(), inv.Invite.InviteID, inv.InviteToken, "Hash", "ApprovedPass123!")

	body, _ := json.Marshal(map[string]any{
		"tenant_id":     "ten_nebula",
		"email":         "ceo@nebula.example.com",
		"display_name":  "张星云",
		"password_hash": u.PasswordHash,
	})
	tsStr := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte("shared-hmac-secret"))
	mac.Write([]byte(tsStr + "."))
	mac.Write(body)
	sig := hex.EncodeToString(mac.Sum(nil))

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/internal/v1/onboarding/provision-admin", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Ops-Timestamp", tsStr)
	req.Header.Set("X-Ops-Signature", sig)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("provision-admin failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	// Immediately log in with the registered email + password!
	loginResp := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
		"tenant_id": "ten_nebula",
		"email":     "ceo@nebula.example.com",
		"password":  "ApprovedPass123!",
	}, nil)
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login after provision-admin, got %d", loginResp.StatusCode)
	}
	loginResp.Body.Close()
}

func TestAuthHTTP_EmailOnlyLoginAndMultiTenantConflict(t *testing.T) {
	ctx := context.Background()
	ts, accSvc, _, _ := setupTestAuthHTTP(t)

	// Unique user in ten-alpha.
	inv1, _ := accSvc.IssueInvite(ctx, IssueInviteInput{
		TenantID: "ten-alpha", Email: "unique@alpha.local", Role: RoleMember, InvitedBy: "ops",
	})
	_, _ = accSvc.AcceptInvite(ctx, inv1.Invite.InviteID, inv1.InviteToken, "Alpha", "AlphaPass123!")

	// Shared email in ten-alpha and ten-beta.
	inv2, _ := accSvc.IssueInvite(ctx, IssueInviteInput{
		TenantID: "ten-alpha", Email: "shared@corp.local", Role: RoleMember, InvitedBy: "ops",
	})
	_, _ = accSvc.AcceptInvite(ctx, inv2.Invite.InviteID, inv2.InviteToken, "Shared A", "SharedPass123!")
	inv3, _ := accSvc.IssueInvite(ctx, IssueInviteInput{
		TenantID: "ten-beta", Email: "shared@corp.local", Role: RoleMember, InvitedBy: "ops",
	})
	_, _ = accSvc.AcceptInvite(ctx, inv3.Invite.InviteID, inv3.InviteToken, "Shared B", "SharedPass123!")

	// 1. Unique email logs in WITHOUT tenant_id.
	resp1 := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
		"email":    "unique@alpha.local",
		"password": "AlphaPass123!",
	}, nil)
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for unique email-only login, got %d", resp1.StatusCode)
	}
	resp1.Body.Close()

	// 2. Ambiguous multi-tenant email without tenant_id returns 409 tenant_required.
	resp2 := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
		"email":    "shared@corp.local",
		"password": "SharedPass123!",
	}, nil)
	if resp2.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for multi-tenant email-only login, got %d", resp2.StatusCode)
	}
	resp2.Body.Close()

	// 3. Ambiguous email WITH tenant_id succeeds.
	resp3 := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
		"tenant_id": "ten-beta",
		"email":     "shared@corp.local",
		"password":  "SharedPass123!",
	}, nil)
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with explicit tenant_id, got %d", resp3.StatusCode)
	}
	resp3.Body.Close()

	// 4. Unknown email without tenant_id returns 401 (anti-enumeration).
	resp4 := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
		"email":    "nobody@nowhere.local",
		"password": "AnyPassword123!",
	}, nil)
	if resp4.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unknown email-only login, got %d", resp4.StatusCode)
	}
	resp4.Body.Close()
}

func TestAuthHTTP_PasswordChangeAndResetFlow(t *testing.T) {
	ctx := context.Background()
	ts, accSvc, _, epochs := setupTestAuthHTTP(t)

	// Seed admin and member in ten-a, plus member in ten-b.
	invAdm, _ := accSvc.IssueInvite(ctx, IssueInviteInput{
		TenantID: "ten-a", Email: "admin@tena.local", Role: RoleTenantAdmin, InvitedBy: "ops",
	})
	_, _ = accSvc.AcceptInvite(ctx, invAdm.Invite.InviteID, invAdm.InviteToken, "Admin A", "AdminPass123!")

	invMem, _ := accSvc.IssueInvite(ctx, IssueInviteInput{
		TenantID: "ten-a", Email: "mem@tena.local", Role: RoleMember, InvitedBy: "admin",
	})
	memA, _ := accSvc.AcceptInvite(ctx, invMem.Invite.InviteID, invMem.InviteToken, "Mem A", "OldPass1234!")

	invB, _ := accSvc.IssueInvite(ctx, IssueInviteInput{
		TenantID: "ten-b", Email: "mem@tenb.local", Role: RoleMember, InvitedBy: "ops",
	})
	memB, _ := accSvc.AcceptInvite(ctx, invB.Invite.InviteID, invB.InviteToken, "Mem B", "BPass12345!")

	login := func(tenantID, email, password string) (string, *http.Response) {
		r := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/login", "", map[string]any{
			"tenant_id": tenantID, "email": email, "password": password,
		}, nil)
		var d struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&d)
		r.Body.Close()
		return d.AccessToken, r
	}

	adminAT, _ := login("ten-a", "admin@tena.local", "AdminPass123!")
	memAT, _ := login("ten-a", "mem@tena.local", "OldPass1234!")

	// 1. Wrong current password rejected.
	badChg := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/password/change", memAT, map[string]any{
		"current_password": "wrong",
		"new_password":     "NewPass1234!",
	}, nil)
	if badChg.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong current password, got %d", badChg.StatusCode)
	}
	badChg.Body.Close()

	// 2. Valid self-service password change succeeds & bumps pe.
	okChg := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/password/change", memAT, map[string]any{
		"current_password": "OldPass1234!",
		"new_password":     "NewPass1234!",
	}, nil)
	if okChg.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on password change, got %d", okChg.StatusCode)
	}
	okChg.Body.Close()
	if pe, _ := epochs.GetPolicyEpoch(ctx, memA.UserID); pe < 1 {
		t.Fatalf("expected pe>=1 after password change, got %d", pe)
	}

	// Old AT invalidated immediately.
	meAfter := doJSON(t, http.MethodGet, ts.URL+"/api/v1/auth/me", memAT, nil, nil)
	if meAfter.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for old AT after password change, got %d", meAfter.StatusCode)
	}
	meAfter.Body.Close()

	// 3. Cross-tenant admin password reset blocked (404).
	idorReset := doJSON(t, http.MethodPost, ts.URL+"/control/v1/accounts/users/"+memB.UserID+"/password-reset", adminAT, map[string]any{}, nil)
	if idorReset.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-tenant password reset, got %d", idorReset.StatusCode)
	}
	idorReset.Body.Close()

	// 4. Admin issues one-time reset link for memA.
	rstResp := doJSON(t, http.MethodPost, ts.URL+"/control/v1/accounts/users/"+memA.UserID+"/password-reset", adminAT, map[string]any{"ttl_hours": 12}, nil)
	if rstResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on issue password reset, got %d", rstResp.StatusCode)
	}
	var rst PasswordResetResult
	_ = json.NewDecoder(rstResp.Body).Decode(&rst)
	rstResp.Body.Close()

	// Inspect valid & invalid.
	badInsp := doJSON(t, http.MethodGet, ts.URL+"/api/v1/auth/password/reset/inspect?reset_id="+rst.Reset.ResetID+"&token=wrong", "", nil, nil)
	if badInsp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong reset token inspect, got %d", badInsp.StatusCode)
	}
	badInsp.Body.Close()

	okInsp := doJSON(t, http.MethodGet, ts.URL+"/api/v1/auth/password/reset/inspect?reset_id="+rst.Reset.ResetID+"&token="+rst.ResetToken, "", nil, nil)
	if okInsp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid reset token inspect, got %d", okInsp.StatusCode)
	}
	okInsp.Body.Close()

	// Confirm password reset.
	conf := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/password/reset/confirm", "", map[string]any{
		"reset_id":     rst.Reset.ResetID,
		"token":        rst.ResetToken,
		"new_password": "ResetFinal123!",
	}, nil)
	if conf.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on confirm password reset, got %d", conf.StatusCode)
	}
	conf.Body.Close()

	// Replay rejected.
	replay := doJSON(t, http.MethodPost, ts.URL+"/api/v1/auth/password/reset/confirm", "", map[string]any{
		"reset_id":     rst.Reset.ResetID,
		"token":        rst.ResetToken,
		"new_password": "AnotherPass123!",
	}, nil)
	if replay.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reset token replay, got %d", replay.StatusCode)
	}
	replay.Body.Close()

	// New password works!
	newAT, _ := login("ten-a", "mem@tena.local", "ResetFinal123!")
	if newAT == "" {
		t.Fatal("expected login to succeed with reset password")
	}
}
