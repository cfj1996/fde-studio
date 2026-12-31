package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestValidateHubStartupConfigRequiresKEKAndSigningSecretInProd(t *testing.T) {
	validKEK := bytes.Repeat([]byte{0x42}, 32)
	validSecret := strings.Repeat("s", 32)

	baseProd := AppConfig{
		Env:               "prod",
		DatabaseURL:       "postgres://fde:pw@127.0.0.1:5432/fde_studio",
		RedisURL:          "redis://127.0.0.1:6379/0",
		AuthEd25519KeyHex: strings.Repeat("ab", 32),
		KEK:               validKEK,
		SigningSecret:     validSecret,
	}

	if err := ValidateHubStartupConfig(baseProd, false); err != nil {
		t.Fatalf("expected fully configured prod config to pass, got %v", err)
	}

	missingKEK := baseProd
	missingKEK.KEK = nil
	if err := ValidateHubStartupConfig(missingKEK, false); err == nil || !strings.Contains(err.Error(), "HUB_KEK_BASE64") {
		t.Fatalf("expected error mentioning HUB_KEK_BASE64, got %v", err)
	}

	shortKEK := baseProd
	shortKEK.KEK = bytes.Repeat([]byte{0x01}, 16)
	if err := ValidateHubStartupConfig(shortKEK, false); err == nil || !strings.Contains(err.Error(), "HUB_KEK_BASE64") {
		t.Fatalf("expected 16-byte KEK to fail, got %v", err)
	}

	shortSecret := baseProd
	shortSecret.SigningSecret = "too-short"
	if err := ValidateHubStartupConfig(shortSecret, false); err == nil || !strings.Contains(err.Error(), "HUB_SIGNING_SECRET") {
		t.Fatalf("expected short SigningSecret to fail, got %v", err)
	}

	// Dev and demo modes remain permissive for local development
	if err := ValidateHubStartupConfig(AppConfig{Env: "dev"}, false); err != nil {
		t.Fatalf("dev mode should bypass prod secret checks, got %v", err)
	}
	if err := ValidateHubStartupConfig(missingKEK, true); err != nil {
		t.Fatalf("demo mode should bypass prod secret checks, got %v", err)
	}
}

func TestNormalizeAppConfigDefaultsToPort8090(t *testing.T) {
	cfg := AppConfig{}
	normalizeAppConfig(&cfg)
	if cfg.ListenAddr != ":8090" {
		t.Fatalf("expected default ListenAddr :8090, got %q", cfg.ListenAddr)
	}
	if cfg.BaseURL != "http://localhost:8090" {
		t.Fatalf("expected default BaseURL http://localhost:8090, got %q", cfg.BaseURL)
	}
}
