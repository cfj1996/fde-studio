package modelregistry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGeminiDiscoverer_ClassifiesMultimodalAndThinking(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("x-goog-api-key"); got != "gm-test-key" {
			t.Errorf("expected x-goog-api-key header, got %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"models": []map[string]any{
				{
					"name":                       "models/gemini-2.5-pro",
					"displayName":                "Gemini 2.5 Pro",
					"inputTokenLimit":            1048576,
					"outputTokenLimit":           65536,
					"supportedGenerationMethods": []string{"generateContent", "countTokens"},
					"thinking":                   true,
				},
				{
					"name":                       "models/gemini-3-flash-preview",
					"displayName":                "Gemini 3 Flash",
					"inputTokenLimit":            1048576,
					"outputTokenLimit":           65536,
					"supportedGenerationMethods": []string{"generateContent"},
				},
				{
					"name":                       "models/imagen-3.0-generate-002",
					"displayName":                "Imagen 3",
					"supportedGenerationMethods": []string{"predict"},
				},
				{
					"name":                       "models/veo-2.0-generate-001",
					"displayName":                "Veo 2",
					"supportedGenerationMethods": []string{"predictLongRunning"},
				},
				{
					"name":                       "models/text-embedding-004",
					"displayName":                "Text Embedding 004",
					"supportedGenerationMethods": []string{"embedContent", "batchEmbedContents"},
				},
				{
					"name":                       "models/gemini-2.5-flash-preview-tts",
					"displayName":                "Gemini 2.5 Flash TTS",
					"supportedGenerationMethods": []string{"generateContent"},
				},
			},
		})
	}))
	defer srv.Close()

	reg := NewDefaultRegistry(srv.Client())
	models, err := reg.Discover(context.Background(), ProviderAccount{
		Protocol: ProtocolGeminiNative,
		BaseURL:  srv.URL,
	}, "gm-test-key")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(models) != 6 {
		t.Fatalf("expected 6 models, got %d", len(models))
	}

	byID := make(map[string]DiscoveredModel, len(models))
	for _, m := range models {
		byID[m.RemoteModelID] = m
	}

	pro := byID["models/gemini-2.5-pro"]
	if pro.Modality != ModalityChat || pro.AutoCapabilities.SupportsThinking == nil || !*pro.AutoCapabilities.SupportsThinking {
		t.Fatalf("expected gemini-2.5-pro to be chat with thinking, got %+v", pro)
	}
	if pro.AutoCapabilities.ThinkingParamMode != ThinkingModeBudget {
		t.Fatalf("expected budget mode for gemini-2.5-pro, got %q", pro.AutoCapabilities.ThinkingParamMode)
	}

	g3 := byID["models/gemini-3-flash-preview"]
	if g3.AutoCapabilities.ThinkingParamMode != ThinkingModeLevel {
		t.Fatalf("expected level mode for gemini-3-flash-preview, got %q", g3.AutoCapabilities.ThinkingParamMode)
	}

	if got := byID["models/imagen-3.0-generate-002"].Modality; got != ModalityImage {
		t.Fatalf("expected imagen to be image, got %q", got)
	}
	if got := byID["models/veo-2.0-generate-001"].Modality; got != ModalityVideo {
		t.Fatalf("expected veo to be video, got %q", got)
	}
	if got := byID["models/text-embedding-004"].Modality; got != ModalityEmbedding {
		t.Fatalf("expected embedding, got %q", got)
	}
	if got := byID["models/gemini-2.5-flash-preview-tts"].Modality; got != ModalityAudioTTS {
		t.Fatalf("expected audio_tts, got %q", got)
	}
}

func TestOpenRouterDiscoverer_ExtractsPricingHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{
					"id":             "google/gemini-2.5-pro",
					"name":           "Google: Gemini 2.5 Pro",
					"context_length": 1000000,
					"architecture":   map[string]any{"modality": "text+image->text"},
					"pricing":        map[string]any{"prompt": "0.00000125", "completion": "0.00001"},
				},
			},
		})
	}))
	defer srv.Close()

	reg := NewDefaultRegistry(srv.Client())
	models, err := reg.Discover(context.Background(), ProviderAccount{
		Protocol: ProtocolOpenRouter,
		BaseURL:  srv.URL,
	}, "or-test")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}
	if len(models) != 1 || models[0].PricingHint == nil {
		t.Fatalf("expected 1 model with pricing hint, got %+v", models)
	}
	if got := models[0].PricingHint.InputPer1M; got != 1.25 {
		t.Fatalf("expected input 1.25/1M, got %v", got)
	}
	if got := models[0].PricingHint.OutputPer1M; got != 10.0 {
		t.Fatalf("expected output 10.0/1M, got %v", got)
	}
}

func TestMergeCapabilities_OverrideWins(t *testing.T) {
	entry := ModelCatalogEntry{
		AutoCapabilities: Capabilities{
			SupportsThinking: boolPtr(false),
			ThinkingLevels:   []string{"low"},
			SupportsVision:   boolPtr(true),
		},
		CapabilityOverrides: Capabilities{
			SupportsThinking: boolPtr(true),
			ThinkingLevels:   []string{"none", "low", "high"},
		},
	}
	eff := entry.EffectiveCapabilities()
	if eff.SupportsThinking == nil || !*eff.SupportsThinking {
		t.Fatalf("expected override SupportsThinking=true")
	}
	if eff.SupportsVision == nil || !*eff.SupportsVision {
		t.Fatalf("expected auto SupportsVision=true to be preserved")
	}
	if len(eff.ThinkingLevels) != 3 || eff.ThinkingLevels[2] != "high" {
		t.Fatalf("unexpected ThinkingLevels: %+v", eff.ThinkingLevels)
	}
}
