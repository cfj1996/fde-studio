package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/vendorauth"
)

const (
	devTenantID     = "ten_dev_default"
	devTenantName   = "长沙测试公司1"
	devGeminiAccID  = "pa_dev_gemini"
	devDeepSeekID   = "pa_dev_deepseek"
	devGeminiChatID = "mdl_dev_gemini_4_neon"
	devDSFlashID    = "mdl_dev_deepseek_flash"
	devDSProID      = "mdl_dev_deepseek_v4_pro"
)

type opsSeedStore interface {
	store.Store
	store.VendorAuthStore
	store.CatalogRegistryStore
}

type opsSeedReport struct {
	AdminCreated       bool
	TenantCreated      bool
	ProvidersUpserted  int
	ProvidersSkipped   int
	ModelsUpserted     int
	ScenesUpserted     int
	FxRatesUpserted    int
	MissingAPIKeyHints []string
}

func seedOps(ctx context.Context, st opsSeedStore, cipher *crypto.EnvelopeCipher, cfg seedConfig) (opsSeedReport, error) {
	var rep opsSeedReport
	now := time.Now().UTC()

	// 1. Bootstrap vendor_super_admin
	_, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return rep, fmt.Errorf("generate temp ed25519: %w", err)
	}
	va, err := vendorauth.NewService(st, vendorauth.Config{PrivateKey: edPriv, Issuer: "fde-ops"})
	if err != nil {
		return rep, fmt.Errorf("init vendorauth: %w", err)
	}
	if _, err := st.GetOperatorByUsername(ctx, cfg.VendorAdminUser); errors.Is(err, store.ErrNotFound) {
		if _, err := va.EnsureBootstrapAdmin(ctx, cfg.VendorAdminUser, cfg.VendorAdminEmail, cfg.VendorAdminPass); err != nil {
			return rep, fmt.Errorf("bootstrap admin: %w", err)
		}
		rep.AdminCreated = true
	}

	// 2. Default dev tenant
	if _, err := st.GetTenant(ctx, devTenantID); errors.Is(err, store.ErrNotFound) {
		sum := sha256.Sum256([]byte(cfg.TenantGatewayKey))
		ten := store.Tenant{
			ID:               devTenantID,
			Name:             devTenantName,
			Status:           store.TenantStatusActive,
			Plan:             store.PlanEnterprise,
			SeatLimit:        100,
			KeyMode:          store.KeyModePlatformManaged,
			DailyBudgetUSD:   100,
			MonthlyBudgetUSD: 2000,
			DailyTokenLimit:  10_000_000,
			GatewayKeyHash:   hex.EncodeToString(sum[:]),
			GatewayKeyMasked: crypto.MaskSecret(cfg.TenantGatewayKey),
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if err := st.CreateTenant(ctx, ten); err != nil && !errors.Is(err, store.ErrAlreadyExists) {
			return rep, fmt.Errorf("create dev tenant: %w", err)
		}
		rep.TenantCreated = true
	}

	// 3. FX Rates (CNY base)
	for _, r := range []store.FxRate{
		{Currency: "CNY", RateToCNY: 1.0, Source: "system", UpdatedAt: now},
		{Currency: "USD", RateToCNY: 7.2, Source: "default", UpdatedAt: now},
		{Currency: "EUR", RateToCNY: 7.8, Source: "default", UpdatedAt: now},
	} {
		if err := st.UpsertFxRate(ctx, r); err != nil {
			return rep, fmt.Errorf("upsert fx rate %s: %w", r.Currency, err)
		}
		rep.FxRatesUpserted++
	}

	// 4. Provider accounts (Gemini & DeepSeek)
	if err := seedProviderAccounts(ctx, st, cipher, cfg, now, &rep); err != nil {
		return rep, err
	}

	// 5. Enabled core models
	for _, m := range defaultDevModels(now) {
		if _, err := st.GetModelCatalogEntry(ctx, m.ID); errors.Is(err, store.ErrNotFound) || cfg.Force {
			if err := st.UpsertModelCatalogEntry(ctx, m); err != nil {
				return rep, fmt.Errorf("upsert model %s: %w", m.ID, err)
			}
			rep.ModelsUpserted++
		}
	}

	// 6. Studio scenes & bindings
	for _, sc := range defaultDevScenes(now) {
		if _, err := st.GetScene(ctx, sc.Code); errors.Is(err, store.ErrNotFound) || cfg.Force {
			if err := st.UpsertScene(ctx, sc); err != nil {
				return rep, fmt.Errorf("upsert scene %s: %w", sc.Code, err)
			}
			rep.ScenesUpserted++
		}
	}

	return rep, nil
}

func seedProviderAccounts(ctx context.Context, st store.CatalogRegistryStore, cipher *crypto.EnvelopeCipher, cfg seedConfig, now time.Time, rep *opsSeedReport) error {
	specs := []struct {
		id       string
		name     string
		vendor   string
		protocol string
		baseURL  string
		apiKey   string
		envVar   string
	}{
		{
			id: devGeminiAccID, name: "FDE studio", vendor: "gemini", protocol: "gemini_native",
			baseURL: "https://generativelanguage.googleapis.com", apiKey: cfg.GeminiAPIKey, envVar: "DEV_GEMINI_API_KEY",
		},
		{
			id: devDeepSeekID, name: "DeepSeek 官方", vendor: "deepseek", protocol: "openai_compat",
			baseURL: "https://api.deepseek.com/v1", apiKey: cfg.DeepSeekAPIKey, envVar: "DEV_DEEPSEEK_API_KEY",
		},
	}

	for _, sp := range specs {
		_, err := st.GetProviderAccount(ctx, sp.id)
		exists := err == nil
		if exists && !cfg.UpdateKeys && !cfg.Force {
			rep.ProvidersSkipped++
			continue
		}
		rawKey := sp.apiKey
		enabled := rawKey != ""
		if rawKey == "" {
			rawKey = "placeholder-configure-" + sp.envVar
			rep.MissingAPIKeyHints = append(rep.MissingAPIKeyHints, sp.envVar)
		}
		enc, ver, err := cipher.Encrypt(rawKey)
		if err != nil {
			return fmt.Errorf("encrypt %s api key: %w", sp.id, err)
		}
		masked := "(not-configured)"
		if enabled {
			masked = crypto.MaskSecret(rawKey)
		}
		acc := store.ProviderAccount{
			ID:              sp.id,
			Name:            sp.name,
			Vendor:          sp.vendor,
			Protocol:        sp.protocol,
			BaseURL:         sp.baseURL,
			EncryptedAPIKey: enc,
			MaskedAPIKey:    masked,
			KeyVersion:      ver,
			Enabled:         enabled,
			SyncStatus:      "ok",
			LastSyncedAt:    &now,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		if err := st.UpsertProviderAccount(ctx, acc); err != nil {
			return fmt.Errorf("upsert provider %s: %w", sp.id, err)
		}
		rep.ProvidersUpserted++
	}
	return nil
}

func defaultDevModels(now time.Time) []store.ModelCatalogEntry {
	mk := func(id, accID, remoteID, display, modality string, ctxWin, maxOut int) store.ModelCatalogEntry {
		return store.ModelCatalogEntry{
			ID: id, ProviderAccountID: accID, RemoteModelID: remoteID, DisplayName: display,
			Modality: modality, Source: "remote_sync", SyncStatus: "active", Enabled: true,
			ContextWindow: ctxWin, MaxOutputTokens: maxOut,
			AutoCapabilities: map[string]any{}, CapabilityOverrides: map[string]any{},
			LastSeenAt: &now, CreatedAt: now, UpdatedAt: now,
		}
	}
	return []store.ModelCatalogEntry{
		mk(devDSFlashID, devDeepSeekID, "deepseek-flash", "deepseek-flash", "chat", 131072, 8192),
		mk(devDSProID, devDeepSeekID, "deepseek-v4-pro", "deepseek-v4-pro", "chat", 131072, 16384),
		mk(devGeminiChatID, devGeminiAccID, "models/gemini-4-neon", "Gemini 4 Neon", "chat", 1048576, 65536),
		mk("mdl_dev_nano_banana_2", devGeminiAccID, "models/gemini-3.1-flash-image-preview", "Nano Banana 2", "image", 65536, 65536),
		mk("mdl_dev_gemini_25_flash_tts", devGeminiAccID, "models/gemini-2.5-flash-preview-tts", "Gemini 2.5 Flash Preview TTS", "audio_tts", 8192, 16384),
		mk("mdl_dev_gemini_25_pro_tts", devGeminiAccID, "models/gemini-2.5-pro-preview-tts", "Gemini 2.5 Pro Preview TTS", "audio_tts", 8192, 16384),
		mk("mdl_dev_gemini_31_flash_tts", devGeminiAccID, "models/gemini-3.1-flash-tts-preview", "Gemini 3.1 Flash TTS Preview", "audio_tts", 8192, 16384),
		mk("mdl_dev_gemini_35_transcribe", devGeminiAccID, "models/gemini-3.5-transcribe", "Gemini 3.5 Transcribe", "audio_asr", 98304, 32768),
		mk("mdl_dev_gemini_35_transcribe_live", devGeminiAccID, "models/gemini-3.5-transcribe-live", "Gemini 3.5 Transcribe Live", "audio_asr", 131072, 65536),
		mk("mdl_dev_gemini_38_flash_lite_tts", devGeminiAccID, "models/gemini-3.8-flash-lite-tts", "Gemini 3.8 Flash Lite TTS", "audio_tts", 8192, 16384),
		mk("mdl_dev_gemini_38_flash_tts", devGeminiAccID, "models/gemini-3.8-flash-tts", "Gemini 3.8 Flash TTS", "audio_tts", 8192, 16384),
		mk("mdl_dev_gemini_transcribe_1", devGeminiAccID, "models/gemini-transcribe-1", "Gemini Transcribe 1", "audio_asr", 1048576, 262144),
		mk("mdl_dev_gemini_transcribe_live_1", devGeminiAccID, "models/gemini-transcribe-live-1", "Gemini Transcribe Live 1", "audio_asr", 32768, 8192),
	}
}

func defaultDevScenes(now time.Time) []store.Scene {
	return []store.Scene{
		{
			Code: "studio_map_plan", Name: "Studio 能力地图语义规划",
			Description: "结合源码图谱、API 文档与自然语言意图生成中文业务域、模块与能力地图",
			Modality: "chat", DefaultParams: map[string]any{"thinking_level": "medium"},
			AllowThinkingOverride: true, AllowedThinkingLevels: []string{"low", "medium", "high"},
			TimeoutMs: 60000, FailoverOn429: true, FailoverOn5xx: true, Enabled: true, UpdatedAt: now,
			Bindings: []store.SceneBinding{
				{ID: "sb_dev_map_gemini", SceneCode: "studio_map_plan", ModelCatalogID: devGeminiChatID, Priority: 10, Weight: 100, Enabled: true, CreatedAt: now},
				{ID: "sb_dev_map_deepseek", SceneCode: "studio_map_plan", ModelCatalogID: devDSProID, Priority: 20, Weight: 100, Enabled: true, CreatedAt: now},
			},
		},
		{
			Code: "studio_edge_verify", Name: "Studio 源码调用边复核",
			Description: "复核静态 AST 中低置信度的跨文件调用边与回读关系",
			Modality: "chat", DefaultParams: map[string]any{"thinking_level": "low"},
			AllowThinkingOverride: true, AllowedThinkingLevels: []string{"none", "low", "medium"},
			TimeoutMs: 45000, FailoverOn429: true, FailoverOn5xx: true, Enabled: true, UpdatedAt: now,
			Bindings: []store.SceneBinding{
				{ID: "sb_dev_edge_dsflash", SceneCode: "studio_edge_verify", ModelCatalogID: devDSFlashID, Priority: 10, Weight: 100, Enabled: true, CreatedAt: now},
				{ID: "sb_dev_edge_gemini", SceneCode: "studio_edge_verify", ModelCatalogID: devGeminiChatID, Priority: 20, Weight: 100, Enabled: true, CreatedAt: now},
			},
		},
		{
			Code: "studio_vision_extract", Name: "Studio 原型与架构图解析",
			Description: "解析业务流程图与原型截图提取页面与表单线索",
			Modality: "chat", DefaultParams: map[string]any{"thinking_level": "low"},
			AllowThinkingOverride: true, AllowedThinkingLevels: []string{"none", "low", "medium"},
			TimeoutMs: 60000, FailoverOn429: true, FailoverOn5xx: true, Enabled: true, UpdatedAt: now,
			Bindings: []store.SceneBinding{
				{ID: "sb_dev_vision_gemini", SceneCode: "studio_vision_extract", ModelCatalogID: devGeminiChatID, Priority: 10, Weight: 100, Enabled: true, CreatedAt: now},
			},
		},
	}
}
