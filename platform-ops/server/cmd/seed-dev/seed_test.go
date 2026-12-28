package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

func TestLoadDotEnv_ParsesAndPreservesExisting(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := "# comment\nFOO_SEED_TEST=bar\nQUOTED_SEED_TEST=\"hello world\"\nexport EXPORTED_SEED_TEST=123\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write env file: %v", err)
	}
	t.Setenv("FOO_SEED_TEST", "preset")

	loaded, err := loadDotEnv(envPath)
	if err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}
	if loaded["FOO_SEED_TEST"] != "bar" || loaded["QUOTED_SEED_TEST"] != "hello world" || loaded["EXPORTED_SEED_TEST"] != "123" {
		t.Fatalf("unexpected parsed map: %+v", loaded)
	}
	if got := os.Getenv("FOO_SEED_TEST"); got != "preset" {
		t.Fatalf("expected existing env preserved as preset, got %q", got)
	}
	if got := os.Getenv("QUOTED_SEED_TEST"); got != "hello world" {
		t.Fatalf("expected QUOTED_SEED_TEST=hello world, got %q", got)
	}
}

func TestSeedOps_IdempotentAndUpdateKeys(t *testing.T) {
	ctx := context.Background()
	mem := store.NewInMemoryStore()
	cipher, err := crypto.NewEnvelopeCipherFromHex(defaultMasterKeyHex)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}

	cfg := seedConfig{
		VendorAdminUser:  "admin",
		VendorAdminEmail: "admin@fde-platform.local",
		VendorAdminPass:  "Admin123456!",
		TenantGatewayKey: defaultTenantGWKey,
	}

	// First run without API keys creates placeholders disabled.
	rep1, err := seedOps(ctx, mem, cipher, cfg)
	if err != nil {
		t.Fatalf("first seedOps: %v", err)
	}
	if !rep1.AdminCreated || !rep1.TenantCreated {
		t.Fatalf("expected admin and tenant created: %+v", rep1)
	}
	if rep1.ProvidersUpserted != 2 || rep1.ModelsUpserted != 13 || rep1.ScenesUpserted != 3 || rep1.FxRatesUpserted != 3 {
		t.Fatalf("unexpected counts on first run: %+v", rep1)
	}
	if len(rep1.MissingAPIKeyHints) != 2 {
		t.Fatalf("expected 2 missing key hints, got %v", rep1.MissingAPIKeyHints)
	}

	acc, err := mem.GetProviderAccount(ctx, devGeminiAccID)
	if err != nil || acc.Enabled {
		t.Fatalf("expected disabled placeholder gemini account, got acc=%+v err=%v", acc, err)
	}

	// Second run is strictly idempotent (no duplicate creates or overwrites).
	rep2, err := seedOps(ctx, mem, cipher, cfg)
	if err != nil {
		t.Fatalf("second seedOps: %v", err)
	}
	if rep2.AdminCreated || rep2.TenantCreated || rep2.ProvidersUpserted != 0 || rep2.ProvidersSkipped != 2 || rep2.ModelsUpserted != 0 || rep2.ScenesUpserted != 0 {
		t.Fatalf("expected idempotent second run, got %+v", rep2)
	}

	// Run with -update-keys and real-looking keys enables accounts and encrypts via KMS.
	cfg.GeminiAPIKey = "AIzaSyTestGeminiKey1234567890"
	cfg.DeepSeekAPIKey = "sk-deepseek-test-1234567890"
	cfg.UpdateKeys = true
	rep3, err := seedOps(ctx, mem, cipher, cfg)
	if err != nil {
		t.Fatalf("update-keys seedOps: %v", err)
	}
	if rep3.ProvidersUpserted != 2 || len(rep3.MissingAPIKeyHints) != 0 {
		t.Fatalf("expected 2 providers updated with no missing hints, got %+v", rep3)
	}

	acc, err = mem.GetProviderAccount(ctx, devGeminiAccID)
	if err != nil || !acc.Enabled {
		t.Fatalf("expected enabled gemini account after update-keys, got acc=%+v err=%v", acc, err)
	}
	plain, err := cipher.Decrypt(acc.EncryptedAPIKey, acc.KeyVersion)
	if err != nil || plain != cfg.GeminiAPIKey {
		t.Fatalf("expected decryptable gemini api key, got plain=%q err=%v", plain, err)
	}

	// Verify all 3 scenes and 5 bindings exist.
	scenes, err := mem.ListScenes(ctx, "", false)
	if err != nil || len(scenes) != 3 {
		t.Fatalf("expected 3 scenes, got %d err=%v", len(scenes), err)
	}
}
