package bizruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

type batchCountingPackStore struct {
	PackStore
	batchReader          BatchPackVersionReader
	listSlotsCalls       atomic.Int32
	listSummariesCalls   atomic.Int32
	getVersionMetaCalls  atomic.Int32
	getVersionCalls      atomic.Int32
	getVersionsBatchCall atomic.Int32
}

func (c *batchCountingPackStore) ListSlots(ctx context.Context, tenantID string) ([]TenantPackSlot, error) {
	c.listSlotsCalls.Add(1)
	return c.PackStore.ListSlots(ctx, tenantID)
}

func (c *batchCountingPackStore) ListVersionSummaries(ctx context.Context, tenantID, packID string) ([]PackVersionSummary, error) {
	c.listSummariesCalls.Add(1)
	return c.PackStore.ListVersionSummaries(ctx, tenantID, packID)
}

func (c *batchCountingPackStore) GetVersionMeta(ctx context.Context, tenantID, packID, version string) (*PackVersionMeta, error) {
	c.getVersionMetaCalls.Add(1)
	return c.PackStore.GetVersionMeta(ctx, tenantID, packID, version)
}

func (c *batchCountingPackStore) GetVersion(ctx context.Context, tenantID, packID, version string) (*PackVersionRecord, error) {
	c.getVersionCalls.Add(1)
	return c.PackStore.GetVersion(ctx, tenantID, packID, version)
}

func (c *batchCountingPackStore) GetVersionsBatch(ctx context.Context, tenantID string, refs []PackVersionRef) ([]PackVersionRecord, error) {
	c.getVersionsBatchCall.Add(1)
	return c.batchReader.GetVersionsBatch(ctx, tenantID, refs)
}

type countingOAuthStore struct {
	OAuthStore
	getBindingCalls  atomic.Int32
	listByUserCalls  atomic.Int32
}

func (c *countingOAuthStore) GetBinding(ctx context.Context, tenantID, fdeUserID, packID string) (*EmployeeOAuthBinding, error) {
	c.getBindingCalls.Add(1)
	return c.OAuthStore.GetBinding(ctx, tenantID, fdeUserID, packID)
}

func (c *countingOAuthStore) ListBindingsByUser(ctx context.Context, tenantID, fdeUserID string) ([]EmployeeOAuthBinding, error) {
	c.listByUserCalls.Add(1)
	return c.OAuthStore.ListBindingsByUser(ctx, tenantID, fdeUserID)
}

func TestListAccessiblePacks_BatchO1QueriesAndCompactSummaries(t *testing.T) {
	h := newRuntimeTestHarness(t, nil)
	ctx := context.Background()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h.packs.trustedKeys["k-batch"] = pub

	// Seed 25 distinct packs (total 26 with kp-mall), each with 10 operations (> 8 cap) and domain tags.
	for i := 1; i <= 25; i++ {
		packID := fmt.Sprintf("pack-%02d", i)
		arch := buildSignedKpMallArchive(t, priv, "k-batch", "1.0.0", 1, func(p *bizpack.Pack) {
			p.Manifest.ID = packID
			p.Manifest.Title = fmt.Sprintf("业务包-%02d", i)
			p.Manifest.Description = "批量路由测试包"
			for j := 0; j < 10; j++ {
				p.Operations = append(p.Operations, bizpack.Operation{
					APIVersion:     bizpack.APIVersionV02,
					Kind:           bizpack.KindOperation,
					ID:             fmt.Sprintf("mall.item.read_%02d_%02d", i, j),
					Object:         "mall.product",
					Role:           "read",
					Domain:         fmt.Sprintf("domain_%02d", i),
					Title:          fmt.Sprintf("查询能力-%02d", j),
					WhenToUse:      "测试路由摘要",
					PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:read"}},
					ConfirmedBy:    "test",
				})
			}
		})
		if _, err := h.packs.UploadAndVerifyPack(ctx, "ten-1", arch, "admin"); err != nil {
			t.Fatalf("upload %s: %v", packID, err)
		}
		if _, err := h.packs.AssignCandidate(ctx, "ten-1", packID, "1.0.0", []string{"fde_alice"}, "admin"); err != nil {
			t.Fatalf("assign %s: %v", packID, err)
		}
		if _, err := h.packs.PromoteCandidate(ctx, "ten-1", packID, "admin"); err != nil {
			t.Fatalf("promote %s: %v", packID, err)
		}
	}

	// Wrap stores with counters and use a fresh PackService (cold LRU cache) to prove O(1) cold & warm queries!
	mem, ok := h.stores.Packs.(*MemoryStore)
	if !ok {
		t.Fatalf("expected *MemoryStore")
	}
	packCounter := &batchCountingPackStore{PackStore: mem, batchReader: mem}
	oauthCounter := &countingOAuthStore{OAuthStore: mem}
	countedStores := *h.stores
	countedStores.Packs = packCounter
	countedStores.OAuth = oauthCounter

	coldPacks := NewPackService(&countedStores, h.packs.trustedKeys, 1, nil)
	countedRuntime, err := NewRuntimeService(&countedStores, coldPacks, h.oauth, h.runtime.confirmSecret, nil)
	if err != nil {
		t.Fatalf("NewRuntimeService: %v", err)
	}

	// 1. Cold cache pass over 26 packs -> strictly O(1) queries (1 ListSlots + 1 ListVersionSummaries + 1 GetVersionsBatch + 1 ListBindingsByUser; 0 per-pack queries!).
	items, err := countedRuntime.ListAccessiblePacks(ctx, "ten-1", "fde_alice")
	if err != nil {
		t.Fatalf("ListAccessiblePacks(cold): %v", err)
	}
	if len(items) != 26 {
		t.Fatalf("expected 26 accessible packs, got %d", len(items))
	}
	if packCounter.listSlotsCalls.Load() != 1 || packCounter.listSummariesCalls.Load() != 1 || packCounter.getVersionsBatchCall.Load() != 1 {
		t.Fatalf("expected O(1) cold pack queries (1/1/1), got slots=%d summaries=%d batch=%d",
			packCounter.listSlotsCalls.Load(), packCounter.listSummariesCalls.Load(), packCounter.getVersionsBatchCall.Load())
	}
	if packCounter.getVersionMetaCalls.Load() != 0 || packCounter.getVersionCalls.Load() != 0 {
		t.Fatalf("N+1 regression: per-pack meta=%d version=%d (want 0/0)",
			packCounter.getVersionMetaCalls.Load(), packCounter.getVersionCalls.Load())
	}
	if oauthCounter.listByUserCalls.Load() != 1 || oauthCounter.getBindingCalls.Load() != 0 {
		t.Fatalf("N+1 OAuth regression: listByUser=%d getBinding=%d (want 1/0)",
			oauthCounter.listByUserCalls.Load(), oauthCounter.getBindingCalls.Load())
	}

	// Verify compact summaries: domain_tags populated, top_ops capped at <= 8!
	var checkedPack01 bool
	for _, it := range items {
		if len(it.TopOps) == 0 || len(it.TopOps) > maxAccessibleTopOps {
			t.Fatalf("pack %s top_ops len=%d out of range [1,%d]", it.PackID, len(it.TopOps), maxAccessibleTopOps)
		}
		if len(it.DomainTags) == 0 {
			t.Fatalf("pack %s missing domain_tags", it.PackID)
		}
		if it.PackID == "pack-01" {
			checkedPack01 = true
			if it.Title != "业务包-01" || len(it.TopOps) != maxAccessibleTopOps {
				t.Fatalf("unexpected pack-01 summary: %+v", it)
			}
		}
	}
	if !checkedPack01 {
		t.Fatal("pack-01 not found in accessible packs")
	}

	// 2. Warm cache pass -> ZERO GetVersionsBatch / GetVersion / GetBinding calls!
	if _, err := countedRuntime.ListAccessiblePacks(ctx, "ten-1", "fde_alice"); err != nil {
		t.Fatalf("ListAccessiblePacks(warm): %v", err)
	}
	if packCounter.getVersionsBatchCall.Load() != 1 || packCounter.getVersionMetaCalls.Load() != 0 || oauthCounter.getBindingCalls.Load() != 0 {
		t.Fatalf("warm cache should not re-fetch archives or per-pack oauth: batch=%d meta=%d getBinding=%d",
			packCounter.getVersionsBatchCall.Load(), packCounter.getVersionMetaCalls.Load(), oauthCounter.getBindingCalls.Load())
	}
}
