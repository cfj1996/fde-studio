package main

import (
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/httpapi"
)

const devFallbackHubToken = "dev-read-stage-token"

// isProductionEnv reports whether AGENT_ENV requires strict fail-fast security invariants.
func isProductionEnv(env string) bool {
	m := strings.ToLower(strings.TrimSpace(env))
	return m == "prod" || m == "production" || m == "staging"
}

// ValidateStartupConfig refuses silent in-memory fallback, plaintext token storage, or dev tokens in staging/prod.
func ValidateStartupConfig(cfg Config) error {
	if !isProductionEnv(cfg.Env) {
		return nil
	}
	var missing []string
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		missing = append(missing, "AGENT_DATABASE_URL")
	}
	if strings.TrimSpace(cfg.HubBaseURL) == "" {
		missing = append(missing, "HUB_BASE_URL")
	}
	if strings.TrimSpace(cfg.SessionKEKBase64) == "" {
		missing = append(missing, "AGENT_SESSION_KEK_BASE64")
	} else if _, err := httpapi.NewTokenCipherFromBase64(cfg.SessionKEKBase64); err != nil {
		missing = append(missing, "AGENT_SESSION_KEK_BASE64 (must be base64-encoded 32-byte key)")
	}
	if strings.TrimSpace(cfg.HubToken) == devFallbackHubToken {
		missing = append(missing, "HUB_ACCESS_TOKEN (cannot use dev fallback token in production)")
	}
	if len(missing) > 0 {
		return fmt.Errorf("agent-web: production startup blocked, missing or invalid %s", strings.Join(missing, ", "))
	}
	return nil
}
