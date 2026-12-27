package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/callback"
)

func TestBuildApp_RoutesAndHealthz(t *testing.T) {
	cfg := LoadConfigFromEnv()
	cfg.WeComCallbackToken = "smoke-token"

	app, err := BuildApp(cfg, nil)
	if err != nil {
		t.Fatalf("BuildApp failed: %v", err)
	}
	defer app.Callback.Shutdown(context.Background())

	// 1. /healthz returns ok with L2_WECOM tier.
	reqHealth := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	recHealth := httptest.NewRecorder()
	app.Handler.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", recHealth.Code)
	}
	var health map[string]any
	if err := json.NewDecoder(recHealth.Body).Decode(&health); err != nil {
		t.Fatalf("decode healthz: %v", err)
	}
	if health["status"] != "ok" || health["client_tier"] != "L2_WECOM" {
		t.Fatalf("unexpected healthz payload: %+v", health)
	}

	// 2. /wecom/callback GET echo succeeds with valid signature.
	ts := "1735280000"
	nonce := "smoke-n"
	echo := "hello-wecom"
	sig := callback.ComputeSignature("smoke-token", ts, nonce, echo)
	q := url.Values{
		"msg_signature": {sig},
		"timestamp":     {ts},
		"nonce":         {nonce},
		"echostr":       {echo},
	}
	reqEcho := httptest.NewRequest(http.MethodGet, "/wecom/callback?"+q.Encode(), nil)
	recEcho := httptest.NewRecorder()
	app.Handler.ServeHTTP(recEcho, reqEcho)
	if recEcho.Code != http.StatusOK || recEcho.Body.String() != echo {
		t.Fatalf("unexpected echo response: code=%d body=%q", recEcho.Code, recEcho.Body.String())
	}

	// 3. /wecom/oauth2/callback rejects missing code with 400.
	reqOAuth := httptest.NewRequest(http.MethodGet, "/wecom/oauth2/callback", nil)
	recOAuth := httptest.NewRecorder()
	app.Handler.ServeHTTP(recOAuth, reqOAuth)
	if recOAuth.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on /wecom/oauth2/callback without code, got %d", recOAuth.Code)
	}
}
