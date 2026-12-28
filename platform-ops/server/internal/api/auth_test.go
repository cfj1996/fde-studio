package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/catalog"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/gateway"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/vendorauth"
)

func TestVendorAuthHTTP_LoginCookieRefreshRBACAndHMACSync(t *testing.T) {
	ctx := context.Background()
	masterKey, _ := crypto.GenerateMasterKey()
	cipher, _ := crypto.NewEnvelopeCipher(masterKey)
	_, edPriv, _ := ed25519.GenerateKey(rand.Reader)

	st := store.NewInMemoryStore()
	va, err := vendorauth.NewService(st, vendorauth.Config{PrivateKey: edPriv, Issuer: "fde-ops"})
	if err != nil {
		t.Fatalf("vendorauth.NewService: %v", err)
	}
	if _, err := va.EnsureBootstrapAdmin(ctx, "root", "root@ops.local", "StrongPass123!"); err != nil {
		t.Fatalf("EnsureBootstrapAdmin: %v", err)
	}
	if _, err := va.CreateOperator(ctx, vendorauth.CreateOperatorInput{
		Username: "billing1", Email: "b@ops.local", Password: "StrongPass123!", Role: RoleVendorBilling,
	}); err != nil {
		t.Fatalf("CreateOperator: %v", err)
	}

	const sharedSecret = "test-ops-hub-hmac-secret"
	var gotHMACValid bool
	var gotRawTokenLeaked bool
	mockHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/onboarding/admin-invite" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "invtok_") {
			gotRawTokenLeaked = true
		}
		ts := r.Header.Get("X-Ops-Timestamp")
		mac := hmac.New(sha256.New, []byte(sharedSecret))
		mac.Write([]byte(ts + "."))
		mac.Write(raw)
		gotHMACValid = hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(r.Header.Get("X-Ops-Signature")))
		w.WriteHeader(http.StatusCreated)
	}))
	defer mockHub.Close()

	tenantSvc := tenant.NewService(st)
	tenantSvc.ConfigureHubInviteSync(mockHub.URL, sharedSecret, mockHub.Client())
	catalogSvc := catalog.NewService(st)
	gw := gateway.New(st, tenantSvc, cipher, &http.Client{Timeout: 5 * time.Second})

	srv, err := NewServer(Config{
		Store:      st,
		Cipher:     cipher,
		Tenants:    tenantSvc,
		Catalog:    catalogSvc,
		Gateway:    gw,
		VendorAuth: va,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Login as root -> sets HttpOnly SameSite=Lax cookie with Path=/
	resp, err := http.Post(ts.URL+"/platform/v1/auth/login", "application/json",
		bytes.NewBufferString(`{"username":"root","password":"StrongPass123!"}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("root login failed: err=%v status=%v", err, resp.StatusCode)
	}
	var loginBody struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginBody)
	resp.Body.Close()
	if loginBody.AccessToken == "" {
		t.Fatal("expected access_token")
	}
	var rtCookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == RefreshCookieName {
			rtCookie = c
		}
	}
	if rtCookie == nil || !rtCookie.HttpOnly || rtCookie.Path != "/" || rtCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected refresh cookie: %+v", rtCookie)
	}

	// 2. Create tenant -> triggers HMAC sync to Hub without leaking raw invtok_*
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/platform/v1/tenants",
		bytes.NewBufferString(`{"name":"Acme Corp","plan":"pro","admin_email":"admin@acme.com"}`))
	req.Header.Set("Authorization", "Bearer "+loginBody.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	createResp, err := http.DefaultClient.Do(req)
	if err != nil || createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create tenant failed: err=%v status=%v", err, createResp.StatusCode)
	}
	var provRes tenant.ProvisionResult
	_ = json.NewDecoder(createResp.Body).Decode(&provRes)
	createResp.Body.Close()
	if !gotHMACValid || gotRawTokenLeaked {
		t.Fatalf("HMAC sync invalid: valid=%v rawLeaked=%v", gotHMACValid, gotRawTokenLeaked)
	}
	if provRes.AdminInvite == nil || !strings.HasPrefix(provRes.AdminInvite.InviteURL, "/hub/?tenant_id=") {
		t.Fatalf("unexpected invite URL: %+v", provRes.AdminInvite)
	}

	// 3. Refresh rotates cookie; replaying old cookie returns 401
	refReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/platform/v1/auth/refresh", nil)
	refReq.AddCookie(rtCookie)
	refResp, err := http.DefaultClient.Do(refReq)
	if err != nil || refResp.StatusCode != http.StatusOK {
		t.Fatalf("refresh failed: err=%v status=%v", err, refResp.StatusCode)
	}
	refResp.Body.Close()

	replayReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/platform/v1/auth/refresh", nil)
	replayReq.AddCookie(rtCookie)
	replayResp, err := http.DefaultClient.Do(replayReq)
	if err != nil || replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed cookie, got err=%v status=%v", err, replayResp.StatusCode)
	}
	replayResp.Body.Close()

	// 4. vendor_billing gets 403 on /platform/v1/operators
	bResp, err := http.Post(ts.URL+"/platform/v1/auth/login", "application/json",
		bytes.NewBufferString(`{"username":"billing1","password":"StrongPass123!"}`))
	if err != nil || bResp.StatusCode != http.StatusOK {
		t.Fatalf("billing login failed: err=%v status=%v", err, bResp.StatusCode)
	}
	var bBody struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.NewDecoder(bResp.Body).Decode(&bBody)
	bResp.Body.Close()

	opReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/platform/v1/operators", nil)
	opReq.Header.Set("Authorization", "Bearer "+bBody.AccessToken)
	opResp, err := http.DefaultClient.Do(opReq)
	if err != nil || opResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for vendor_billing on operators, got err=%v status=%v", err, opResp.StatusCode)
	}
	opResp.Body.Close()
}
