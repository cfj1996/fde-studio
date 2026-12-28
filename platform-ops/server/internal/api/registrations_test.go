package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/catalog"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/gateway"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func TestRegistrationFullFlow_RegisterLinkCompleteApproveReject(t *testing.T) {
	const sharedSecret = "ops-hub-reg-secret"
	var syncedTenantID, syncedEmail, syncedDisplayName, syncedPwHash string

	mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/onboarding/provision-admin" {
			t.Errorf("unexpected hub path: %s", r.URL.Path)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		ts := r.Header.Get("X-Ops-Timestamp")
		sig := r.Header.Get("X-Ops-Signature")
		mac := hmac.New(sha256.New, []byte(sharedSecret))
		mac.Write([]byte(ts + "."))
		mac.Write(raw)
		if hex.EncodeToString(mac.Sum(nil)) != sig {
			t.Errorf("invalid HMAC signature")
			http.Error(w, "bad sig", http.StatusUnauthorized)
			return
		}
		var payload struct {
			TenantID     string `json:"tenant_id"`
			Email        string `json:"email"`
			DisplayName  string `json:"display_name"`
			PasswordHash string `json:"password_hash"`
		}
		_ = json.Unmarshal(raw, &payload)
		syncedTenantID = payload.TenantID
		syncedEmail = payload.Email
		syncedDisplayName = payload.DisplayName
		syncedPwHash = payload.PasswordHash
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"created":true}`))
	}))
	defer mockHub.Close()

	st := store.NewInMemoryStore()
	masterKey := bytes.Repeat([]byte{0x42}, 32)
	cipher, err := crypto.NewEnvelopeCipher(masterKey)
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	tenantSvc := tenant.NewService(st)
	tenantSvc.ConfigureHubInviteSync(mockHub.URL, sharedSecret, mockHub.Client())
	catSvc := catalog.NewService(st)
	gw := gateway.New(st, tenantSvc, cipher, nil)

	srv, err := NewServer(Config{
		Store:   st,
		Cipher:  cipher,
		Tenants: tenantSvc,
		Catalog: catSvc,
		Gateway: gw,
		VendorTokens: map[string]VendorPrincipal{
			"tok-ops":     {Actor: "ops1", Role: RoleVendorOps},
			"tok-billing": {Actor: "bill1", Role: RoleVendorBilling},
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	doReq := func(method, path, token string, body any) *http.Response {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, ts.URL+path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	// 1. Public self-service registration (company_name + email).
	createResp := doReq(http.MethodPost, "/platform/v1/registrations", "", map[string]any{
		"company_name": "星云科技有限公司",
		"email":        "CEO@nebula.example.com",
	})
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on create registration, got %d", createResp.StatusCode)
	}
	var created struct {
		Registration  store.EnterpriseRegistration `json:"registration"`
		RegisterToken string                       `json:"register_token"`
		RegisterURL   string                       `json:"register_url"`
	}
	_ = json.NewDecoder(createResp.Body).Decode(&created)
	createResp.Body.Close()

	if created.Registration.Status != store.RegistrationStatusLinkIssued {
		t.Fatalf("expected link_issued, got %s", created.Registration.Status)
	}
	if !strings.HasPrefix(created.RegisterURL, "/hub/?reg_id=") {
		t.Fatalf("unexpected register_url: %s", created.RegisterURL)
	}

	// 2. Inspect link (wrong token -> 401, valid token -> 200 without hashes).
	badInspect := doReq(http.MethodGet, "/platform/v1/registrations/inspect?reg_id="+created.Registration.RegID+"&token=wrong", "", nil)
	if badInspect.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token inspect, got %d", badInspect.StatusCode)
	}
	badInspect.Body.Close()

	okInspect := doReq(http.MethodGet, "/platform/v1/registrations/inspect?reg_id="+created.Registration.RegID+"&token="+created.RegisterToken, "", nil)
	if okInspect.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid inspect, got %d", okInspect.StatusCode)
	}
	okInspectRaw, _ := io.ReadAll(okInspect.Body)
	okInspect.Body.Close()
	if strings.Contains(string(okInspectRaw), "token_hash") || strings.Contains(string(okInspectRaw), "password_hash") {
		t.Fatalf("inspect leaked sensitive hash: %s", string(okInspectRaw))
	}

	// 3. Complete registration (display_name + password) -> status pending_review.
	compResp := doReq(http.MethodPost, "/platform/v1/registrations/complete", "", map[string]any{
		"reg_id":       created.Registration.RegID,
		"token":        created.RegisterToken,
		"display_name": "张星云",
		"password":     "NebulaPass123!",
	})
	if compResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on complete, got %d", compResp.StatusCode)
	}
	compResp.Body.Close()

	// Reusing completed link fails (401).
	reuseResp := doReq(http.MethodPost, "/platform/v1/registrations/complete", "", map[string]any{
		"reg_id":       created.Registration.RegID,
		"token":        created.RegisterToken,
		"display_name": "Hacker",
		"password":     "HackPass123!",
	})
	if reuseResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reusing completed link, got %d", reuseResp.StatusCode)
	}
	reuseResp.Body.Close()

	// 4. vendor_billing cannot approve (403).
	forbid := doReq(http.MethodPost, "/platform/v1/registrations/"+created.Registration.RegID+"/approve", "tok-billing", map[string]any{})
	if forbid.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for vendor_billing approve, got %d", forbid.StatusCode)
	}
	forbid.Body.Close()

	// 5. vendor_ops approves -> tenant provisioned + HMAC synced to Hub with bcrypt hash.
	appResp := doReq(http.MethodPost, "/platform/v1/registrations/"+created.Registration.RegID+"/approve", "tok-ops", map[string]any{
		"plan":               "pro",
		"seat_limit":         50,
		"daily_budget_usd":   50,
		"monthly_budget_usd": 1000,
	})
	if appResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(appResp.Body)
		t.Fatalf("expected 200 on approve, got %d: %s", appResp.StatusCode, string(body))
	}
	var approved struct {
		Registration store.EnterpriseRegistration `json:"registration"`
		Tenant       store.Tenant                 `json:"tenant"`
		GatewayKey   string                       `json:"gateway_key"`
	}
	_ = json.NewDecoder(appResp.Body).Decode(&approved)
	appResp.Body.Close()

	if approved.Registration.Status != store.RegistrationStatusApproved || approved.Registration.TenantID != approved.Tenant.ID {
		t.Fatalf("unexpected approved registration: %+v", approved.Registration)
	}
	if !strings.HasPrefix(approved.GatewayKey, "tgw_") {
		t.Fatalf("expected tgw_ gateway key, got %q", approved.GatewayKey)
	}
	if syncedTenantID != approved.Tenant.ID || syncedEmail != "ceo@nebula.example.com" || syncedDisplayName != "张星云" {
		t.Fatalf("unexpected hub sync: tid=%s email=%s name=%s", syncedTenantID, syncedEmail, syncedDisplayName)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(syncedPwHash), []byte("NebulaPass123!")); err != nil {
		t.Fatalf("synced bcrypt hash does not match chosen password: %v", err)
	}

	// 6. Ops-assisted registration -> complete -> reject branch.
	opsCreate := doReq(http.MethodPost, "/platform/v1/registrations/create", "tok-ops", map[string]any{
		"company_name": "测试拒审公司",
		"email":        "bad@reject.example.com",
	})
	var opsCreated struct {
		Registration  store.EnterpriseRegistration `json:"registration"`
		RegisterToken string                       `json:"register_token"`
	}
	_ = json.NewDecoder(opsCreate.Body).Decode(&opsCreated)
	opsCreate.Body.Close()

	// Resend rotates token.
	resend := doReq(http.MethodPost, "/platform/v1/registrations/"+opsCreated.Registration.RegID+"/resend", "tok-ops", map[string]any{"ttl_hours": 24})
	if resend.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on resend, got %d", resend.StatusCode)
	}
	var resent struct {
		RegisterToken string `json:"register_token"`
	}
	_ = json.NewDecoder(resend.Body).Decode(&resent)
	resend.Body.Close()

	comp2 := doReq(http.MethodPost, "/platform/v1/registrations/complete", "", map[string]any{
		"reg_id":       opsCreated.Registration.RegID,
		"token":        resent.RegisterToken,
		"display_name": "李四",
		"password":     "RejectPass123!",
	})
	if comp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on complete2, got %d", comp2.StatusCode)
	}
	comp2.Body.Close()

	rej := doReq(http.MethodPost, "/platform/v1/registrations/"+opsCreated.Registration.RegID+"/reject", "tok-ops", map[string]any{
		"reason": "资质核验未通过",
	})
	if rej.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on reject, got %d", rej.StatusCode)
	}
	rej.Body.Close()
}
