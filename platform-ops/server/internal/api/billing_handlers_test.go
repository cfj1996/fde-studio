package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/api"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/billing"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/catalog"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/gateway"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func newBillingTestServer(t *testing.T, sharedSecret string) (*httptest.Server, *billing.Service, func()) {
	t.Helper()
	st := store.NewInMemoryStore()
	key, err := crypto.GenerateMasterKey()
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := crypto.NewEnvelopeCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	tenantSvc := tenant.NewService(st)
	catalogSvc := catalog.NewService(st)
	billingSvc := billing.NewService(billing.NewMemoryRepository())
	gw := gateway.New(st, tenantSvc, cipher, http.DefaultClient)
	gw.SetBilling(billingSvc)

	srv, err := api.NewServer(api.Config{
		Store:              st,
		Cipher:             cipher,
		Tenants:            tenantSvc,
		Catalog:            catalogSvc,
		Gateway:            gw,
		Billing:            billingSvc,
		OpsHubSharedSecret: sharedSecret,
		VendorTokens: map[string]api.VendorPrincipal{
			"super-tok":   {Actor: "super@ops", Role: api.RoleVendorSuperAdmin},
			"ops-tok":     {Actor: "ops@ops", Role: api.RoleVendorOps},
			"billing-tok": {Actor: "fin@ops", Role: api.RoleVendorBilling},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	return ts, billingSvc, ts.Close
}

func doSignedInternalReq(t *testing.T, baseURL, secret, method, path, tenantID, nonce string, tsSec int64, body any) *http.Response {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, baseURL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	tsStr := strconv.FormatInt(tsSec, 10)
	// Sign path without query string (r.URL.Path on server)
	signPath := strings.SplitN(path, "?", 2)[0]
	sig := api.ComputeHubBillingSignature(secret, tsStr, nonce, method, signPath, tenantID, raw)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Hub-Timestamp", tsStr)
	req.Header.Set("X-Hub-Nonce", nonce)
	req.Header.Set("X-Hub-Tenant-ID", tenantID)
	req.Header.Set("X-Hub-Signature", sig)
	req.Header.Set("X-Hub-Actor", "alice@acme.com")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestOpsBillingFlowAndHMACSecurity(t *testing.T) {
	secret := "test-ops-hub-hmac-secret"
	ts, billingSvc, cleanup := newBillingTestServer(t, secret)
	defer cleanup()

	// 1. Provision tenant -> automatically receives ¥50 onboarding trial gift
	createReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/platform/v1/tenants", strings.NewReader(`{"name":"Acme Corp","plan":"pro","key_mode":"platform_managed"}`))
	createReq.Header.Set("X-Vendor-Token", "super-tok")
	createResp, err := http.DefaultClient.Do(createReq)
	if err != nil {
		t.Fatal(err)
	}
	defer createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create tenant status = %d, want 201", createResp.StatusCode)
	}
	var prov struct {
		Tenant struct {
			ID string `json:"id"`
		} `json:"tenant"`
	}
	_ = json.NewDecoder(createResp.Body).Decode(&prov)
	tenantID := prov.Tenant.ID

	// 2. HMAC security checks: bad signature, expired timestamp, replay nonce
	nowSec := time.Now().UTC().Unix()
	badReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/internal/v1/billing/overview", nil)
	badReq.Header.Set("X-Hub-Timestamp", strconv.FormatInt(nowSec, 10))
	badReq.Header.Set("X-Hub-Nonce", "n-bad")
	badReq.Header.Set("X-Hub-Tenant-ID", tenantID)
	badReq.Header.Set("X-Hub-Signature", "deadbeef")
	badResp, _ := http.DefaultClient.Do(badReq)
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad sig status = %d, want 401", badResp.StatusCode)
	}
	badResp.Body.Close()

	expResp := doSignedInternalReq(t, ts.URL, secret, http.MethodGet, "/internal/v1/billing/overview", tenantID, "n-exp", nowSec-400, nil)
	if expResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired ts status = %d, want 401", expResp.StatusCode)
	}
	expResp.Body.Close()

	// Valid overview call shows ¥50 onboarding gift
	okResp := doSignedInternalReq(t, ts.URL, secret, http.MethodGet, "/internal/v1/billing/overview", tenantID, "n-1", nowSec, nil)
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("overview status = %d, want 200", okResp.StatusCode)
	}
	var ov struct {
		Summary billing.TenantBalanceSummary `json:"summary"`
		KeyMode string                       `json:"key_mode"`
	}
	_ = json.NewDecoder(okResp.Body).Decode(&ov)
	okResp.Body.Close()
	if ov.Summary.GiftMicros != 50_000_000 {
		t.Fatalf("gift_micros = %d, want 50000000", ov.Summary.GiftMicros)
	}

	// Replay same nonce n-1 -> 401
	replayResp := doSignedInternalReq(t, ts.URL, secret, http.MethodGet, "/internal/v1/billing/overview", tenantID, "n-1", nowSec, nil)
	if replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replay nonce status = %d, want 401", replayResp.StatusCode)
	}
	replayResp.Body.Close()

	// 3. Hub submits corporate transfer order via HMAC (even if body tries to pass fake tenant_id/price, Ops ignores them)
	ordResp := doSignedInternalReq(t, ts.URL, secret, http.MethodPost, "/internal/v1/billing/orders", tenantID, "n-2", nowSec, map[string]any{
		"package_id":       "pkg_starter_99",
		"tenant_id":        "spoofed_tenant",
		"transfer_voucher": "TXN-20260401-8899",
		"invoice_title":    "Acme Corp Ltd.",
		"idempotency_key":  "idem-1",
	})
	if ordResp.StatusCode != http.StatusCreated {
		t.Fatalf("create order status = %d, want 201", ordResp.StatusCode)
	}
	var ordRes struct {
		Order billing.BillingOrder `json:"order"`
	}
	_ = json.NewDecoder(ordResp.Body).Decode(&ordRes)
	ordResp.Body.Close()
	if ordRes.Order.TenantID != tenantID || ordRes.Order.AmountFen != 9900 || ordRes.Order.Status != billing.OrderStatusPendingReview {
		t.Fatalf("unexpected order: %+v", ordRes.Order)
	}

	// 4. RBAC: vendor_ops cannot approve corporate order (403); vendor_billing can (200)
	opsAppReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/platform/v1/billing/orders/%s/approve", ts.URL, ordRes.Order.OrderID), nil)
	opsAppReq.Header.Set("X-Vendor-Token", "ops-tok")
	opsAppResp, _ := http.DefaultClient.Do(opsAppReq)
	if opsAppResp.StatusCode != http.StatusForbidden {
		t.Fatalf("vendor_ops approve status = %d, want 403", opsAppResp.StatusCode)
	}
	opsAppResp.Body.Close()

	finAppReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/platform/v1/billing/orders/%s/approve", ts.URL, ordRes.Order.OrderID), nil)
	finAppReq.Header.Set("X-Vendor-Token", "billing-tok")
	finAppResp, _ := http.DefaultClient.Do(finAppReq)
	if finAppResp.StatusCode != http.StatusOK {
		t.Fatalf("vendor_billing approve status = %d, want 200", finAppResp.StatusCode)
	}
	finAppResp.Body.Close()

	// Duplicate approve is idempotent (returns 200 without double-crediting)
	dupAppReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/platform/v1/billing/orders/%s/approve", ts.URL, ordRes.Order.OrderID), nil)
	dupAppReq.Header.Set("X-Vendor-Token", "billing-tok")
	dupAppResp, _ := http.DefaultClient.Do(dupAppReq)
	if dupAppResp.StatusCode != http.StatusOK {
		t.Fatalf("duplicate approve status = %d, want 200 (idempotent)", dupAppResp.StatusCode)
	}
	dupAppResp.Body.Close()
	balAfterDup, err := billingSvc.GetTenantBalanceSummary(context.Background(), tenantID)
	if err != nil {
		t.Fatal(err)
	}
	// ¥50 onboarding gift + ¥99 purchased + ¥10 package bonus = ¥159 (159_000_000 micros), NOT double-credited
	if balAfterDup.TotalAvailableMicros != 159_000_000 {
		t.Fatalf("balance after idempotent approve = %d, want 159000000", balAfterDup.TotalAvailableMicros)
	}

	// 5. Usage endpoint strips procurement cost_cny_micros & fx_rate_snapshot_micros
	_, err = billingSvc.RecordAndDebitUsage(context.Background(), "platform_managed", billing.DebitRequest{
		TenantID: tenantID, RequestID: "req_cost_secret", SceneCode: "studio_map_plan",
		FDEUserID: "u1", ActorName: "Alice", PackID: "kp-mall", ClientApp: "studio",
		PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500,
		CostCNYMicros: 123456, RetailCostMicros: 200000, FxRateSnapshotMicros: 7250000,
	})
	if err != nil {
		t.Fatal(err)
	}
	usageResp := doSignedInternalReq(t, ts.URL, secret, http.MethodGet, "/internal/v1/billing/usage?days=30", tenantID, "n-3", nowSec, nil)
	if usageResp.StatusCode != http.StatusOK {
		t.Fatalf("usage status = %d, want 200", usageResp.StatusCode)
	}
	var rawBuf bytes.Buffer
	_, _ = rawBuf.ReadFrom(usageResp.Body)
	usageResp.Body.Close()
	bodyText := rawBuf.String()
	if strings.Contains(bodyText, "cost_cny_micros") || strings.Contains(bodyText, "fx_rate_snapshot_micros") || strings.Contains(bodyText, "123456") {
		t.Fatalf("internal usage leaked procurement cost/FX: %s", bodyText)
	}

	// 6. Customer self-service controls cannot escalate credit_limit_micros
	ctrlResp := doSignedInternalReq(t, ts.URL, secret, http.MethodPut, "/internal/v1/billing/controls", tenantID, "n-4", nowSec, map[string]any{
		"daily_alert_micros":       20_000_000,
		"actor_daily_limit_micros": 5_000_000,
		"credit_limit_micros":      999_000_000,
		"billing_mode":             "internal",
	})
	if ctrlResp.StatusCode != http.StatusOK {
		t.Fatalf("controls status = %d, want 200", ctrlResp.StatusCode)
	}
	var ctrlOut struct {
		Account billing.TenantBillingAccount `json:"account"`
	}
	_ = json.NewDecoder(ctrlResp.Body).Decode(&ctrlOut)
	ctrlResp.Body.Close()
	if ctrlOut.Account.CreditLimitMicros != 0 || ctrlOut.Account.BillingMode != billing.BillingModeCommercial {
		t.Fatalf("customer escalated account privileges: %+v", ctrlOut.Account)
	}
	if ctrlOut.Account.DailyAlertMicros != 20_000_000 || ctrlOut.Account.ActorDailyLimitMicros != 5_000_000 {
		t.Fatalf("customer limits not updated: %+v", ctrlOut.Account)
	}
}
