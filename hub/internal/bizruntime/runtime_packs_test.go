package bizruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

type mapEmployeeAuth struct {
	tokens map[string]*EmployeePrincipal
}

func (m *mapEmployeeAuth) AuthenticateEmployee(r *http.Request) (*EmployeePrincipal, error) {
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(authz, "Bearer ") {
		return nil, ErrForbidden
	}
	tok := strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
	p, ok := m.tokens[tok]
	if !ok {
		return nil, ErrForbidden
	}
	return p, nil
}

func TestListAccessiblePacks_AuthTenantIsolationAndRouting(t *testing.T) {
	h := newRuntimeTestHarness(t, nil)
	ctx := context.Background()

	// Add a second key & pack for candidate-only testing in ten-1 and another pack in ten-2.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	h.packs.trustedKeys["k2"] = pub

	candArchive := buildSignedKpMallArchive(t, priv, "k2", "0.3.0-rc.1", 1, func(p *bizpack.Pack) {
		p.Manifest.ID = "kp-crm"
		p.Manifest.Title = "CRM 客户管理"
		p.Manifest.Description = "客户档案与跟进记录"
	})
	if _, err := h.packs.UploadAndVerifyPack(ctx, "ten-1", candArchive, "admin"); err != nil {
		t.Fatalf("upload ten-1 candidate pack: %v", err)
	}
	if _, err := h.packs.AssignCandidate(ctx, "ten-1", "kp-crm", "0.3.0-rc.1", []string{"fde_alice"}, "admin"); err != nil {
		t.Fatalf("assign candidate ten-1: %v", err)
	}

	ten2Archive := buildSignedKpMallArchive(t, priv, "k2", "1.0.0", 1, func(p *bizpack.Pack) {
		p.Manifest.ID = "erp-finance"
		p.Manifest.Title = "财务报销"
		p.Manifest.Description = "租户2专属财务包"
	})
	if _, err := h.packs.UploadAndVerifyPack(ctx, "ten-2", ten2Archive, "admin2"); err != nil {
		t.Fatalf("upload ten-2 pack: %v", err)
	}
	if _, err := h.packs.AssignCandidate(ctx, "ten-2", "erp-finance", "1.0.0", []string{"fde_bob"}, "admin2"); err != nil {
		t.Fatalf("assign ten-2: %v", err)
	}
	if _, err := h.packs.PromoteCandidate(ctx, "ten-2", "erp-finance", "admin2"); err != nil {
		t.Fatalf("promote ten-2: %v", err)
	}

	auth := &mapEmployeeAuth{
		tokens: map[string]*EmployeePrincipal{
			"tok-alice": {TenantID: "ten-1", UserID: "fde_alice"},
			"tok-carol": {TenantID: "ten-1", UserID: "fde_carol"},
			"tok-bob":   {TenantID: "ten-2", UserID: "fde_bob"},
		},
	}
	handler := NewRuntimeHandler(h.runtime, h.oauth, auth)
	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)

	// 1. Unauthenticated request returns 401.
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/v2/bizruntime/packs", nil)
	unauthRec := httptest.NewRecorder()
	mux.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d (%s)", unauthRec.Code, unauthRec.Body.String())
	}

	// 2. Tenant 1 tester fde_alice sees kp-crm (candidate, disconnected) + kp-mall (prod, connected).
	alicePacks := fetchPacksHTTP(t, mux, "tok-alice")
	if len(alicePacks) != 2 {
		t.Fatalf("expected 2 packs for fde_alice, got %d: %+v", len(alicePacks), alicePacks)
	}
	if alicePacks[0].PackID != "kp-crm" || alicePacks[0].Slot != SlotCandidate || alicePacks[0].Version != "0.3.0-rc.1" || alicePacks[0].Title != "CRM 客户管理" || alicePacks[0].Description != "客户档案与跟进记录" || alicePacks[0].OAuthConnected {
		t.Fatalf("unexpected candidate pack for fde_alice: %+v", alicePacks[0])
	}
	if alicePacks[1].PackID != "kp-mall" || alicePacks[1].Slot != SlotProd || alicePacks[1].Version != "0.2.0" || !alicePacks[1].OAuthConnected {
		t.Fatalf("unexpected prod pack for fde_alice: %+v", alicePacks[1])
	}

	// 3. Tenant 1 non-tester fde_carol sees ONLY kp-mall (prod, not connected), not kp-crm candidate-only.
	carolPacks := fetchPacksHTTP(t, mux, "tok-carol")
	if len(carolPacks) != 1 || carolPacks[0].PackID != "kp-mall" || carolPacks[0].OAuthConnected {
		t.Fatalf("expected only disconnected kp-mall for fde_carol, got %+v", carolPacks)
	}

	// 4. Tenant 2 employee fde_bob sees ONLY erp-finance and ZERO tenant-1 packs.
	bobPacks := fetchPacksHTTP(t, mux, "tok-bob")
	if len(bobPacks) != 1 || bobPacks[0].PackID != "erp-finance" || bobPacks[0].Title != "财务报销" || bobPacks[0].Version != "1.0.0" || bobPacks[0].Slot != SlotProd {
		t.Fatalf("expected strict tenant-2 isolation with only erp-finance, got %+v", bobPacks)
	}
}

func fetchPacksHTTP(t *testing.T, handler http.Handler, token string) []AccessiblePackItem {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v2/bizruntime/packs", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v2/bizruntime/packs failed: %d %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Packs []AccessiblePackItem `json:"packs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode packs JSON: %v", err)
	}
	return payload.Packs
}
