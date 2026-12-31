package control

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBillingProxySignsHMACAndScopesTenant(t *testing.T) {
	const secret = "hub-ops-billing-secret"
	var gotTenant, gotActor, gotSig, gotTS, gotNonce, gotPath, gotQuery string
	var gotBody []byte

	mockOps := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTenant = r.Header.Get(opsHeaderTenantID)
		gotActor = r.Header.Get(opsHeaderActor)
		gotSig = r.Header.Get(opsHeaderSignature)
		gotTS = r.Header.Get(opsHeaderTimestamp)
		gotNonce = r.Header.Get(opsHeaderNonce)
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotBody, _ = io.ReadAll(r.Body)

		// Verify exact HMAC-SHA256 canonical signature
		h := sha256.Sum256(gotBody)
		canonical := gotTS + "." + gotNonce + "." + r.Method + "." + gotPath + "." + gotTenant + "." + hex.EncodeToString(h[:])
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(canonical))
		want := hex.EncodeToString(mac.Sum(nil))
		if !hmac.Equal([]byte(gotSig), []byte(want)) {
			http.Error(w, `{"error":{"code":"INVALID_SIGNATURE"}}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"tenant_id":"` + gotTenant + `"}`))
	}))
	defer mockOps.Close()

	auth := NewStaticTokenAuthenticator(map[string]AdminPrincipal{
		"admin-tok":   {UserID: "u-admin", TenantID: "t_acme", Role: RolePlatformAdmin, DisplayName: "Alice Admin"},
		"auditor-tok": {UserID: "u-audit", TenantID: "t_acme", Role: RoleAuditor, DisplayName: "Bob Auditor"},
	})
	api, err := NewAPI(Config{
		Authenticator:      auth,
		OpsInternalURL:     mockOps.URL,
		OpsHubSharedSecret: secret,
		LLMHTTPClient:      mockOps.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Overview GET signed with admin's verified tenant_id
	req := httptest.NewRequest(http.MethodGet, "/control/v1/billing/overview", nil)
	req.Header.Set("Authorization", "Bearer admin-tok")
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("overview status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if gotTenant != "t_acme" || gotActor != "Alice Admin" || gotPath != "/internal/v1/billing/overview" {
		t.Fatalf("unexpected proxied headers: tenant=%q actor=%q path=%q", gotTenant, gotActor, gotPath)
	}

	// 2. Usage GET forwards ?days=7
	req2 := httptest.NewRequest(http.MethodGet, "/control/v1/billing/usage?days=7", nil)
	req2.Header.Set("Authorization", "Bearer auditor-tok")
	rec2 := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || gotQuery != "days=7" {
		t.Fatalf("usage status = %d query=%q", rec2.Code, gotQuery)
	}

	// 3. RBAC: auditor cannot submit corporate orders (403) or update controls (403)
	req3 := httptest.NewRequest(http.MethodPost, "/control/v1/billing/orders", strings.NewReader(`{"package_id":"pkg_pro_499"}`))
	req3.Header.Set("Authorization", "Bearer auditor-tok")
	rec3 := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusForbidden {
		t.Fatalf("auditor create order status = %d, want 403", rec3.Code)
	}

	// 4. Platform admin CAN submit corporate order with valid HMAC
	req4 := httptest.NewRequest(http.MethodPost, "/control/v1/billing/orders", strings.NewReader(`{"package_id":"pkg_pro_499","transfer_voucher":"BANK-9988"}`))
	req4.Header.Set("Authorization", "Bearer admin-tok")
	rec4 := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK || !strings.Contains(string(gotBody), "BANK-9988") {
		t.Fatalf("admin create order status = %d body=%s", rec4.Code, string(gotBody))
	}
}
