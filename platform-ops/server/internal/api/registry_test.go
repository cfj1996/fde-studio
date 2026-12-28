package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/catalog"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/gateway"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/modelregistry"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func newRegistryTestServer(t *testing.T, disc *modelregistry.Registry) (*Server, *store.InMemoryStore, string, string) {
	t.Helper()
	st := store.NewInMemoryStore()
	masterKey := bytes.Repeat([]byte{0x42}, 32)
	cipher, err := crypto.NewEnvelopeCipher(masterKey)
	if err != nil {
		t.Fatalf("NewEnvelopeCipher: %v", err)
	}
	tenSvc := tenant.NewService(st)
	catSvc := catalog.NewService(st)
	gw := gateway.New(st, tenSvc, cipher, nil)

	srv, err := NewServer(Config{
		Store:      st,
		Cipher:     cipher,
		Tenants:    tenSvc,
		Catalog:    catSvc,
		Gateway:    gw,
		Discoverer: disc,
		VendorTokens: map[string]VendorPrincipal{
			"tok-super":   {Actor: "admin", Role: RoleVendorSuperAdmin},
			"tok-ops":     {Actor: "ops1", Role: RoleVendorOps},
			"tok-billing": {Actor: "bill1", Role: RoleVendorBilling},
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	provRes, err := tenSvc.ProvisionTenant(t.Context(), tenant.ProvisionRequest{
		Name:             "Acme Corp",
		Plan:             store.PlanPro,
		SeatLimit:        10,
		KeyMode:          store.KeyModePlatformManaged,
		DailyBudgetUSD:   100,
		MonthlyBudgetUSD: 1000,
		ExpiresAt:        time.Now().UTC().Add(30 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("ProvisionTenant: %v", err)
	}
	return srv, st, provRes.Tenant.ID, provRes.GatewayKey
}

func doRegReq(srv *Server, method, path, vendorTok string, body any) *httptest.ResponseRecorder {
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if vendorTok != "" {
		req.Header.Set("X-Vendor-Token", vendorTok)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestRegistryLifecycle_SyncSoftRemovePricingCNYAndSafeCatalog(t *testing.T) {
	var callNum atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if callNum.Add(1) == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{
						"name":                       "models/gemini-2.5-pro",
						"displayName":                "Gemini 2.5 Pro",
						"inputTokenLimit":            1048576,
						"outputTokenLimit":           65536,
						"supportedGenerationMethods": []string{"generateContent"},
						"thinking":                   true,
					},
					{
						"name":                       "models/veo-2.0-generate-001",
						"displayName":                "Veo 2",
						"supportedGenerationMethods": []string{"predictLongRunning"},
					},
				},
			})
			return
		}
		// Second sync drops veo-2.0 to test soft removal.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"models": []map[string]any{
				{
					"name":                       "models/gemini-2.5-pro",
					"displayName":                "Gemini 2.5 Pro",
					"inputTokenLimit":            1048576,
					"outputTokenLimit":           65536,
					"supportedGenerationMethods": []string{"generateContent"},
					"thinking":                   true,
				},
			},
		})
	}))
	defer upstream.Close()

	srv, _, tenID, gwKey := newRegistryTestServer(t, modelregistry.NewDefaultRegistry(upstream.Client()))

	// 1. Create Gemini provider account (vendor_billing must be forbidden).
	forbidRec := doRegReq(srv, http.MethodPost, "/platform/v1/provider-accounts", "tok-billing", map[string]any{
		"name":     "Gemini Primary",
		"vendor":   "gemini",
		"protocol": "gemini_native",
		"base_url": upstream.URL,
		"api_key":  "gm-secret-9999",
	})
	if forbidRec.Code != http.StatusForbidden {
		t.Fatalf("expected billing role 403 on provider-accounts, got %d", forbidRec.Code)
	}

	createRec := doRegReq(srv, http.MethodPost, "/platform/v1/provider-accounts", "tok-ops", map[string]any{
		"name":     "Gemini Primary",
		"vendor":   "gemini",
		"protocol": "gemini_native",
		"base_url": upstream.URL,
		"api_key":  "gm-secret-9999",
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", createRec.Code, createRec.Body.String())
	}
	if strings.Contains(createRec.Body.String(), "gm-secret-9999") {
		t.Fatalf("raw api key leaked in create response: %s", createRec.Body.String())
	}
	var acc store.ProviderAccount
	_ = json.Unmarshal(createRec.Body.Bytes(), &acc)

	// 2. Sync remote models (newly discovered models start disabled).
	syncRec := doRegReq(srv, http.MethodPost, "/platform/v1/provider-accounts/"+acc.ID+"/sync-models", "tok-ops", nil)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("expected sync 200, got %d: %s", syncRec.Code, syncRec.Body.String())
	}
	listRec := doRegReq(srv, http.MethodGet, "/platform/v1/models?provider_account_id="+acc.ID, "tok-ops", nil)
	var listResp struct {
		Models []store.ModelCatalogEntry `json:"models"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Models) != 2 {
		t.Fatalf("expected 2 discovered models, got %d", len(listResp.Models))
	}

	var proID, veoID string
	for _, m := range listResp.Models {
		if m.Enabled {
			t.Fatalf("newly discovered model %s should default to disabled", m.RemoteModelID)
		}
		if strings.Contains(m.RemoteModelID, "gemini-2.5-pro") {
			proID = m.ID
		} else {
			veoID = m.ID
		}
	}

	// 3. Binding disabled model to scene must fail.
	badSceneRec := doRegReq(srv, http.MethodPost, "/platform/v1/scenes", "tok-ops", map[string]any{
		"code":     "agent_reasoning",
		"name":     "Agent Reasoning",
		"modality": "chat",
		"bindings": []map[string]any{{"model_catalog_id": proID}},
	})
	if badSceneRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 binding disabled model, got %d", badSceneRec.Code)
	}

	// 4. Enable Gemini Pro and apply capability override.
	patchRec := doRegReq(srv, http.MethodPatch, "/platform/v1/models/"+proID, "tok-ops", map[string]any{
		"enabled":              true,
		"capability_overrides": map[string]any{"thinking_levels": []string{"low", "medium", "high"}},
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("expected patch 200, got %d: %s", patchRec.Code, patchRec.Body.String())
	}

	// 5. Re-sync: veo-2.0 becomes removed (soft-delete); gemini-2.5-pro keeps override & enabled.
	syncRec2 := doRegReq(srv, http.MethodPost, "/platform/v1/provider-accounts/"+acc.ID+"/sync-models", "tok-ops", nil)
	if syncRec2.Code != http.StatusOK {
		t.Fatalf("expected second sync 200, got %d", syncRec2.Code)
	}
	listRec2 := doRegReq(srv, http.MethodGet, "/platform/v1/models?provider_account_id="+acc.ID, "tok-ops", nil)
	_ = json.Unmarshal(listRec2.Body.Bytes(), &listResp)
	for _, m := range listResp.Models {
		if m.ID == veoID && m.SyncStatus != modelregistry.ModelSyncRemoved {
			t.Fatalf("expected veo to be soft-removed, got %s", m.SyncStatus)
		}
		if m.ID == proID && (!m.Enabled || len(m.CapabilityOverrides) == 0) {
			t.Fatalf("expected pro to preserve enabled & overrides, got %+v", m)
		}
	}

	// 6. Immutable pricing versions in CNY (vendor_ops cannot write pricing).
	if code := doRegReq(srv, http.MethodPost, "/platform/v1/models/"+proID+"/pricing", "tok-ops", map[string]any{
		"currency": "CNY", "billing_unit": "token", "input_per_1m": 9, "output_per_1m": 72,
	}).Code; code != http.StatusForbidden {
		t.Fatalf("expected ops role 403 on pricing, got %d", code)
	}
	if code := doRegReq(srv, http.MethodPost, "/platform/v1/models/"+proID+"/pricing", "tok-billing", map[string]any{
		"currency": "CNY", "billing_unit": "token", "input_per_1m": 9, "output_per_1m": 72,
	}).Code; code != http.StatusCreated {
		t.Fatalf("expected billing 201 on pricing v1, got %d", code)
	}
	pRec2 := doRegReq(srv, http.MethodPost, "/platform/v1/models/"+proID+"/pricing", "tok-billing", map[string]any{
		"currency": "USD", "billing_unit": "token", "input_per_1m": 1.25, "output_per_1m": 10,
	})
	if pRec2.Code != http.StatusCreated {
		t.Fatalf("expected billing 201 on pricing v2, got %d: %s", pRec2.Code, pRec2.Body.String())
	}
	var pvResp struct {
		BaseCurrency    string                      `json:"base_currency"`
		PricingVersions []store.ModelPricingVersion `json:"pricing_versions"`
	}
	_ = json.Unmarshal(pRec2.Body.Bytes(), &pvResp)
	if pvResp.BaseCurrency != "CNY" || len(pvResp.PricingVersions) != 2 {
		t.Fatalf("expected CNY base & 2 versions, got %+v", pvResp)
	}
	if pvResp.PricingVersions[1].EffectiveTo == nil {
		t.Fatalf("expected v1 EffectiveTo to be closed on v2 creation")
	}

	// 7. Create valid scene binding.
	scRec := doRegReq(srv, http.MethodPost, "/platform/v1/scenes", "tok-ops", map[string]any{
		"code":                    "agent_reasoning",
		"name":                    "Agent Reasoning",
		"modality":                "chat",
		"default_params":          map[string]any{"thinking_level": "medium"},
		"allow_thinking_override": true,
		"allowed_thinking_levels": []string{"low", "medium", "high"},
		"bindings":                []map[string]any{{"model_catalog_id": proID, "priority": 1}},
	})
	if scRec.Code != http.StatusOK {
		t.Fatalf("expected scene 200, got %d: %s", scRec.Code, scRec.Body.String())
	}

	// 8. Tenant-facing /catalog/v1/scenes must NEVER leak keys, URLs, model IDs, or pricing.
	catReq := httptest.NewRequest(http.MethodGet, "/catalog/v1/scenes", nil)
	catReq.Header.Set("X-Tenant-ID", tenID)
	catReq.Header.Set("Authorization", "Bearer "+gwKey)
	catRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(catRec, catReq)
	if catRec.Code != http.StatusOK {
		t.Fatalf("expected catalog scenes 200, got %d: %s", catRec.Code, catRec.Body.String())
	}
	bodyStr := catRec.Body.String()
	for _, forbidden := range []string{"gm-secret-9999", upstream.URL, proID, "input_per_1m", "bindings"} {
		if strings.Contains(bodyStr, forbidden) {
			t.Fatalf("tenant catalog leaked sensitive field %q: %s", forbidden, bodyStr)
		}
	}
	if !strings.Contains(bodyStr, "agent_reasoning") {
		t.Fatalf("expected scene code in catalog response, got %s", bodyStr)
	}
}
