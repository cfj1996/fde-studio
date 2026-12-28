package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/modelregistry"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func TestSceneRouting_ThinkingMappingAndFailover(t *testing.T) {
	var seenPrimaryBody map[string]any
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&seenPrimaryBody)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer primarySrv.Close()

	var seenBackupBody map[string]any
	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&seenBackupBody)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-1",
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "ok"}}},
			"usage":   map[string]any{"prompt_tokens": 1000, "completion_tokens": 500, "total_tokens": 1500},
		})
	}))
	defer backupSrv.Close()

	st := store.NewInMemoryStore()
	cipher, err := crypto.NewEnvelopeCipher(bytes.Repeat([]byte{0x11}, 32))
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	tenSvc := tenant.NewService(st)
	prov, err := tenSvc.ProvisionTenant(t.Context(), tenant.ProvisionRequest{
		Name:             "Scene Tenant",
		Plan:             store.PlanPro,
		SeatLimit:        5,
		KeyMode:          store.KeyModePlatformManaged,
		DailyBudgetUSD:   100,
		MonthlyBudgetUSD: 1000,
		ExpiresAt:        time.Now().UTC().Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("provision: %v", err)
	}

	enc1, v1, _ := cipher.Encrypt("gm-key-1")
	enc2, v2, _ := cipher.Encrypt("oa-key-2")
	now := time.Now().UTC()

	_ = st.UpsertProviderAccount(t.Context(), store.ProviderAccount{
		ID: "pa_gm", Name: "Gemini", Vendor: "gemini", Protocol: modelregistry.ProtocolGeminiNative,
		BaseURL: primarySrv.URL, EncryptedAPIKey: enc1, KeyVersion: v1, Enabled: true, CreatedAt: now, UpdatedAt: now,
	})
	_ = st.UpsertProviderAccount(t.Context(), store.ProviderAccount{
		ID: "pa_oa", Name: "OpenAI", Vendor: "openai", Protocol: modelregistry.ProtocolOpenAICompat,
		BaseURL: backupSrv.URL, EncryptedAPIKey: enc2, KeyVersion: v2, Enabled: true, CreatedAt: now, UpdatedAt: now,
	})
	_ = st.UpsertModelCatalogEntry(t.Context(), store.ModelCatalogEntry{
		ID: "mdl_gm", ProviderAccountID: "pa_gm", RemoteModelID: "models/gemini-2.5-pro",
		DisplayName: "Gemini 2.5 Pro", Modality: modelregistry.ModalityChat, Enabled: true, CreatedAt: now, UpdatedAt: now,
	})
	_ = st.UpsertModelCatalogEntry(t.Context(), store.ModelCatalogEntry{
		ID: "mdl_oa", ProviderAccountID: "pa_oa", RemoteModelID: "gpt-4.1",
		DisplayName: "GPT-4.1", Modality: modelregistry.ModalityChat, Enabled: true, CreatedAt: now, UpdatedAt: now,
	})
	_ = st.CreatePricingVersion(t.Context(), store.ModelPricingVersion{
		ID: "prc_oa_1", ModelCatalogID: "mdl_oa", Version: 1, Currency: "CNY", BillingUnit: "token",
		InputPer1M: 14.4, OutputPer1M: 57.6, EffectiveFrom: now.Add(-time.Hour), CreatedAt: now,
	})
	_ = st.UpsertScene(t.Context(), store.Scene{
		Code: "agent_reasoning", Name: "Agent Reasoning", Modality: modelregistry.ModalityChat,
		DefaultParams: map[string]any{"thinking_level": "medium"}, AllowThinkingOverride: true,
		AllowedThinkingLevels: []string{"low", "medium", "high"},
		TimeoutMs: 5000, FailoverOn429: true, FailoverOn5xx: true, Enabled: true,
		Bindings: []store.SceneBinding{
			{ID: "sb_1", SceneCode: "agent_reasoning", ModelCatalogID: "mdl_gm", Priority: 1, Enabled: true},
			{ID: "sb_2", SceneCode: "agent_reasoning", ModelCatalogID: "mdl_oa", Priority: 2, Enabled: true},
		},
	})

	gw := New(st, tenSvc, cipher, backupSrv.Client())
	body, _ := json.Marshal(map[string]any{
		"model":          "scene:agent_reasoning",
		"thinking_level": "high",
		"messages":       []map[string]string{{"role": "user", "content": "hi"}},
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Tenant-ID", prov.Tenant.ID)
	req.Header.Set("Authorization", "Bearer "+prov.GatewayKey)
	rec := httptest.NewRecorder()
	gw.HandleChatCompletions(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after failover, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Gateway-Scene") != "agent_reasoning" {
		t.Fatalf("expected X-Gateway-Scene=agent_reasoning, got %q", rec.Header().Get("X-Gateway-Scene"))
	}
	if rec.Header().Get("X-Gateway-Thinking-Level") != "high" {
		t.Fatalf("expected X-Gateway-Thinking-Level=high, got %q", rec.Header().Get("X-Gateway-Thinking-Level"))
	}
	if rec.Header().Get("X-Gateway-Failover") != "true" {
		t.Fatalf("expected X-Gateway-Failover=true")
	}

	// Verify Gemini received rewritten model name and thinking_budget=16384.
	if got := seenPrimaryBody["model"]; got != "gemini-2.5-pro" {
		t.Fatalf("expected gemini model stripped of models/, got %v", got)
	}
	rawEB, _ := json.Marshal(seenPrimaryBody["extra_body"])
	if !strings.Contains(string(rawEB), "16384") {
		t.Fatalf("expected gemini thinking_budget 16384, got %s", string(rawEB))
	}

	// Verify OpenAI backup received reasoning_effort=high.
	if got := seenBackupBody["reasoning_effort"]; got != "high" {
		t.Fatalf("expected backup reasoning_effort=high, got %v", got)
	}

	// Verify usage record persisted.
	recs, _ := st.ListUsageRecords(t.Context(), prov.Tenant.ID)
	if len(recs) != 1 || recs[0].TotalTokens != 1500 || !recs[0].FailoverUsed {
		t.Fatalf("unexpected usage records: %+v", recs)
	}
}
