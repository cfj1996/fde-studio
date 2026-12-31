package bizsession

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestHandler(t *testing.T, hub *fakeRuntimeClient) (*http.ServeMux, *Handler) {
	t.Helper()
	orch := NewOrchestrator(hub, nil, nil)
	h := NewHandler(HandlerConfig{
		Client:       hub,
		Orchestrator: orch,
		SessionLookup: func(sid string) (*CallerIdentity, bool) {
			switch sid {
			case "cookie_emp_a":
				return &CallerIdentity{UserID: "emp_a", TenantID: "t1", DisplayName: "Alice", HubToken: "hub_tok_a"}, true
			case "cookie_emp_b":
				return &CallerIdentity{UserID: "emp_b", TenantID: "t1", DisplayName: "Bob", HubToken: "hub_tok_b"}, true
			default:
				return nil, false
			}
		},
	})
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)
	return mux, h
}

func doReq(t *testing.T, handler http.Handler, method, path string, body any, cookie, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: DefaultSessionCookieName, Value: cookie})
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr
}

func TestHandler_All12Routes_AuthAndNoStore(t *testing.T) {
	hub := newFakeRuntimeClient()
	mux, _ := newTestHandler(t, hub)

	// Unauthenticated request -> 401 unauthorized + Cache-Control: no-store
	unauth := doReq(t, mux, http.MethodGet, "/api/v2/agent/oauth/kp-mall/status", nil, "", "")
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthorized, got %d: %s", unauth.Code, unauth.Body.String())
	}
	if unauth.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", unauth.Header().Get("Cache-Control"))
	}

	// 1. GET oauth status (via Cookie)
	r1 := doReq(t, mux, http.MethodGet, "/api/v2/agent/oauth/kp-mall/status", nil, "cookie_emp_a", "")
	if r1.Code != http.StatusOK || r1.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("oauth status failed: %d %s", r1.Code, r1.Body.String())
	}
	// 2. POST oauth start (via Bearer)
	r2 := doReq(t, mux, http.MethodPost, "/api/v2/agent/oauth/kp-mall/start", map[string]string{"redirect_uri": "https://app.example/cb"}, "", "bearer_tok_1")
	if r2.Code != http.StatusOK {
		t.Fatalf("oauth start failed: %d %s", r2.Code, r2.Body.String())
	}
	// 3. POST oauth exchange
	r3 := doReq(t, mux, http.MethodPost, "/api/v2/agent/oauth/kp-mall/exchange", map[string]string{"code": "c1", "state": "st_123", "iss": "https://oauth.example"}, "cookie_emp_a", "")
	if r3.Code != http.StatusOK {
		t.Fatalf("oauth exchange failed: %d %s", r3.Code, r3.Body.String())
	}
	// 4. POST oauth disconnect
	r4 := doReq(t, mux, http.MethodPost, "/api/v2/agent/oauth/kp-mall/disconnect", nil, "cookie_emp_a", "")
	if r4.Code != http.StatusOK {
		t.Fatalf("oauth disconnect failed: %d %s", r4.Code, r4.Body.String())
	}
	// 5. GET capabilities
	r5 := doReq(t, mux, http.MethodGet, "/api/v2/agent/packs/kp-mall/capabilities", nil, "cookie_emp_a", "")
	if r5.Code != http.StatusOK {
		t.Fatalf("capabilities failed: %d %s", r5.Code, r5.Body.String())
	}
	// 6. POST sessions -> 201 Created
	r6 := doReq(t, mux, http.MethodPost, "/api/v2/agent/sessions", map[string]any{"pack_id": "kp-mall", "degraded": false}, "cookie_emp_a", "")
	if r6.Code != http.StatusCreated {
		t.Fatalf("create session expected 201, got %d: %s", r6.Code, r6.Body.String())
	}
	var sess BizSessionState
	if err := json.Unmarshal(r6.Body.Bytes(), &sess); err != nil || sess.SessionID == "" {
		t.Fatalf("decode session failed: %v body=%s", err, r6.Body.String())
	}

	// 7. GET session
	r7 := doReq(t, mux, http.MethodGet, "/api/v2/agent/sessions/"+sess.SessionID, nil, "cookie_emp_a", "")
	if r7.Code != http.StatusOK {
		t.Fatalf("get session failed: %d %s", r7.Code, r7.Body.String())
	}
	// Cross-user GET -> 403 forbidden
	rForbid := doReq(t, mux, http.MethodGet, "/api/v2/agent/sessions/"+sess.SessionID, nil, "cookie_emp_b", "")
	if rForbid.Code != http.StatusForbidden {
		t.Fatalf("expected 403 forbidden for user B, got %d: %s", rForbid.Code, rForbid.Body.String())
	}

	// 8. PATCH mode
	r8 := doReq(t, mux, http.MethodPatch, "/api/v2/agent/sessions/"+sess.SessionID+"/mode", map[string]bool{"degraded": false}, "cookie_emp_a", "")
	if r8.Code != http.StatusOK {
		t.Fatalf("patch mode failed: %d %s", r8.Code, r8.Body.String())
	}

	// 9. POST messages (open draft)
	r9 := doReq(t, mux, http.MethodPost, "/api/v2/agent/sessions/"+sess.SessionID+"/messages", map[string]any{"content": "创建商品，名称测试卫衣，原价 199"}, "cookie_emp_a", "")
	if r9.Code != http.StatusOK {
		t.Fatalf("post message failed: %d %s", r9.Code, r9.Body.String())
	}

	// 10. PATCH draft (stale revision -> 409 draft_revision_conflict; valid revision -> 200)
	rStale := doReq(t, mux, http.MethodPatch, "/api/v2/agent/sessions/"+sess.SessionID+"/draft", map[string]any{
		"expected_revision": 99, "section_aspect": "basic", "values": map[string]any{"price": "188.00"},
	}, "cookie_emp_a", "")
	if rStale.Code != http.StatusConflict {
		t.Fatalf("expected 409 draft_revision_conflict, got %d: %s", rStale.Code, rStale.Body.String())
	}
	assertErrorCode(t, rStale.Body.Bytes(), "draft_revision_conflict")

	r10 := doReq(t, mux, http.MethodPatch, "/api/v2/agent/sessions/"+sess.SessionID+"/draft", map[string]any{
		"expected_revision": 1, "section_aspect": "basic", "values": map[string]any{"price": "188.00"},
	}, "cookie_emp_a", "")
	if r10.Code != http.StatusOK {
		t.Fatalf("patch draft failed: %d %s", r10.Code, r10.Body.String())
	}

	// 11. POST draft/finish -> returns confirm_diff card
	r11 := doReq(t, mux, http.MethodPost, "/api/v2/agent/sessions/"+sess.SessionID+"/draft/finish", nil, "cookie_emp_a", "")
	if r11.Code != http.StatusOK {
		t.Fatalf("finish draft failed: %d %s", r11.Code, r11.Body.String())
	}
	var finished BizSessionState
	_ = json.Unmarshal(r11.Body.Bytes(), &finished)
	tok := finished.Messages[len(finished.Messages)-1].Confirm.ConfirmToken

	// 12. POST confirm -> executes once; replaying returns 409 confirm_token_replayed
	r12 := doReq(t, mux, http.MethodPost, "/api/v2/agent/sessions/"+sess.SessionID+"/confirm", map[string]string{"confirm_token": tok}, "cookie_emp_a", "")
	if r12.Code != http.StatusOK {
		t.Fatalf("confirm failed: %d %s", r12.Code, r12.Body.String())
	}

	// Re-open & replay same confirm_token -> 409 confirm_token_replayed
	_ = doReq(t, mux, http.MethodPost, "/api/v2/agent/sessions/"+sess.SessionID+"/messages", map[string]any{"content": "创建商品，名称测试卫衣2，原价 199"}, "cookie_emp_a", "")
	rReplay := doReq(t, mux, http.MethodPost, "/api/v2/agent/sessions/"+sess.SessionID+"/confirm", map[string]string{"confirm_token": tok}, "cookie_emp_a", "")
	if rReplay.Code != http.StatusConflict {
		t.Fatalf("expected 409 confirm_token_replayed, got %d: %s", rReplay.Code, rReplay.Body.String())
	}
	assertErrorCode(t, rReplay.Body.Bytes(), "confirm_token_replayed")
}

func TestHandler_OAuthReconnectErrorEnvelope(t *testing.T) {
	hub := newFakeRuntimeClient()
	hub.oauthErr = &APIError{Status: 401, Code: "oauth_reconnect_required", Message: "reauth needed", Err: ErrOAuthReconnectRequired}
	mux, _ := newTestHandler(t, hub)

	rr := doReq(t, mux, http.MethodGet, "/api/v2/agent/packs/kp-mall/capabilities", nil, "cookie_emp_a", "")
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", rr.Code, rr.Body.String())
	}
	assertErrorCode(t, rr.Body.Bytes(), "oauth_reconnect_required")
}

func TestHandler_BearerCannotSpoofSessionOwner(t *testing.T) {
	hub := newFakeRuntimeClient()
	hub.readResult = &ReadResultView{
		PackID: "kp-mall", Version: "0.2.1", OpID: "mall.product.get_detail", Status: "disambiguate",
		Candidates: []DisambiguateCandidate{
			{ID: "prod_001", Label: "春季风衣（卡其）"},
			{ID: "prod_002", Label: "春季风衣（黑色）"},
		},
	}
	mux, _ := newTestHandler(t, hub)

	created := doReq(t, mux, http.MethodPost, "/api/v2/agent/sessions", map[string]any{"pack_id": "kp-mall"}, "cookie_emp_a", "")
	if created.Code != http.StatusCreated {
		t.Fatalf("create session failed: %d %s", created.Code, created.Body.String())
	}
	var sess BizSessionState
	_ = json.Unmarshal(created.Body.Bytes(), &sess)

	// Spoofed X-User-ID header + arbitrary Bearer MUST receive 403 forbidden
	reqHeaderSpoof := httptest.NewRequest(http.MethodGet, "/api/v2/agent/sessions/"+sess.SessionID, nil)
	reqHeaderSpoof.Header.Set("Authorization", "Bearer fake-token")
	reqHeaderSpoof.Header.Set("X-User-ID", "emp_a")
	rrHeader := httptest.NewRecorder()
	mux.ServeHTTP(rrHeader, reqHeaderSpoof)
	if rrHeader.Code != http.StatusForbidden {
		t.Fatalf("spoofed X-User-ID must get 403, got %d: %s", rrHeader.Code, rrHeader.Body.String())
	}
	assertErrorCode(t, rrHeader.Body.Bytes(), "forbidden")

	// Unsigned forged JWT claiming user_id=emp_a / sub=emp_a MUST receive 403 forbidden on GET and PATCH /mode
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	pay := base64.RawURLEncoding.EncodeToString([]byte(`{"user_id":"emp_a","sub":"emp_a"}`))
	forgedJWT := hdr + "." + pay + ".forgedsig"

	rrJWTGet := doReq(t, mux, http.MethodGet, "/api/v2/agent/sessions/"+sess.SessionID, nil, "", forgedJWT)
	if rrJWTGet.Code != http.StatusForbidden {
		t.Fatalf("forged unsigned JWT GET must get 403, got %d: %s", rrJWTGet.Code, rrJWTGet.Body.String())
	}
	assertErrorCode(t, rrJWTGet.Body.Bytes(), "forbidden")

	rrJWTMode := doReq(t, mux, http.MethodPatch, "/api/v2/agent/sessions/"+sess.SessionID+"/mode", map[string]bool{"degraded": true}, "", forgedJWT)
	if rrJWTMode.Code != http.StatusForbidden {
		t.Fatalf("forged unsigned JWT PATCH /mode must get 403, got %d: %s", rrJWTMode.Code, rrJWTMode.Body.String())
	}
	assertErrorCode(t, rrJWTMode.Body.Bytes(), "forbidden")

	// Contract hygiene: DisambiguateCandidate.Fields marshals as {} (never omitted/null)
	rrDisambig := doReq(t, mux, http.MethodPost, "/api/v2/agent/sessions/"+sess.SessionID+"/messages", map[string]any{"content": "查询商品 春季风衣"}, "cookie_emp_a", "")
	if rrDisambig.Code != http.StatusOK {
		t.Fatalf("disambiguate query failed: %d %s", rrDisambig.Code, rrDisambig.Body.String())
	}
	if !strings.Contains(rrDisambig.Body.String(), `"fields":{}`) {
		t.Fatalf("expected non-nil empty candidate fields {}, got %s", rrDisambig.Body.String())
	}
}

func assertErrorCode(t *testing.T, body []byte, wantCode string) {
	t.Helper()
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("invalid error envelope %q: %v", string(body), err)
	}
	if env.Error.Code != wantCode {
		t.Fatalf("want error.code=%q, got %q (body=%s)", wantCode, env.Error.Code, string(body))
	}
}
