package main

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidateAgentStartupConfigEnforcesProdSecretsAndDB(t *testing.T) {
	validKEK := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x55}, 32))
	baseProd := Config{
		Env:              "prod",
		DatabaseURL:      "postgres://fde:pw@127.0.0.1:5432/fde_studio",
		HubBaseURL:       "https://hub.example.com",
		HubToken:         "real-service-token-not-dev",
		SessionKEKBase64: validKEK,
	}

	if err := ValidateStartupConfig(baseProd); err != nil {
		t.Fatalf("expected valid prod config to pass, got %v", err)
	}

	noDB := baseProd
	noDB.DatabaseURL = ""
	if err := ValidateStartupConfig(noDB); err == nil || !strings.Contains(err.Error(), "AGENT_DATABASE_URL") {
		t.Fatalf("expected missing AGENT_DATABASE_URL error, got %v", err)
	}

	noKEK := baseProd
	noKEK.SessionKEKBase64 = ""
	if err := ValidateStartupConfig(noKEK); err == nil || !strings.Contains(err.Error(), "AGENT_SESSION_KEK_BASE64") {
		t.Fatalf("expected missing AGENT_SESSION_KEK_BASE64 error, got %v", err)
	}

	devTok := baseProd
	devTok.HubToken = devFallbackHubToken
	if err := ValidateStartupConfig(devTok); err == nil || !strings.Contains(err.Error(), "HUB_ACCESS_TOKEN") {
		t.Fatalf("expected dev fallback token error in prod, got %v", err)
	}

	// Dev mode remains permissive
	if err := ValidateStartupConfig(Config{Env: "dev"}); err != nil {
		t.Fatalf("dev mode should bypass prod startup checks, got %v", err)
	}
}
