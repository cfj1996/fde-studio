package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

type staticSecretProvider struct {
	secrets map[string]string
}

func (s *staticSecretProvider) TenantSecret(_ context.Context, _, _, connectorID, key string) (string, error) {
	if v, ok := s.secrets[connectorID+":"+key]; ok {
		return v, nil
	}
	return s.secrets[key], nil
}

func TestConnectorAuthBindingAndFourLocationEnv(t *testing.T) {
	t.Run("injects custom x-c3-token header via connector and binds env/ctx across path, query, headers, body", func(t *testing.T) {
		var gotPath, gotQueryTenant, gotC3Token, gotAuth, gotConnHdr, gotReqHdr string
		var gotBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotQueryTenant = r.URL.Query().Get("tenant")
			gotC3Token = r.Header.Get("x-c3-token")
			gotAuth = r.Header.Get("Authorization")
			gotConnHdr = r.Header.Get("X-Conn-Shop")
			gotReqHdr = r.Header.Get("X-Req-Biz")
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"ok":true}}`))
		}))
		defer srv.Close()

		p := cloneKpMallPack(t)
		p.Manifest.Connectors = map[string]bizpack.ConnectorDef{
			"kp_legacy": {
				BaseURLSlot: "kp_legacy_api",
				Headers:     map[string]string{"X-Conn-Shop": "env.shop_id"},
				AuthBinding: &bizpack.AuthBinding{
					Source: "user_oauth",
					Key:    "token",
					In:     "header",
					Name:   "x-c3-token",
					Prefix: "",
				},
			},
		}
		p.Requests = append(p.Requests, bizpack.Request{
			APIVersion:  bizpack.APIVersionV02,
			Kind:        bizpack.KindRequest,
			ID:          "mall.custom.four_loc",
			Effect:      "read",
			Method:      "POST",
			Connector:   "kp_legacy",
			Path:        "/api/{ver}/shop/{shop_id}/probe",
			PathParams:  map[string]string{"ver": "env.api_ver", "shop_id": "ctx.shop_id"},
			Query:       map[string]string{"tenant": "env.tenant_code"},
			Headers:     map[string]string{"X-Req-Biz": "ctx.biz_line"},
			ContentType: "json",
			Body:        &bizpack.RequestBody{Fields: map[string]string{"shopId": "env.shop_id", "kw": "params.kw"}},
		})

		exec, err := NewRequestExecutor(p, RuntimeConfig{
			BaseURL:           "http://127.0.0.1:1",
			ConnectorBaseURLs: map[string]string{"kp_legacy_api": srv.URL},
			AllowPrivateNet:   true,
			Tokens:            &staticTokenProvider{token: "c3-live-tok-888"},
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor: %v", err)
		}

		envVars := map[string]any{"api_ver": "v2", "shop_id": "S009", "tenant_code": "kp_dev", "biz_line": "retail"}
		if _, err := exec.Execute(context.Background(), Principal{TenantID: "t1", FDEUserID: "u1"}, "mall.custom.four_loc", map[string]any{"kw": "coffee"}, envVars, ""); err != nil {
			t.Fatalf("Execute: %v", err)
		}

		if gotPath != "/api/v2/shop/S009/probe" {
			t.Fatalf("unexpected path: %q", gotPath)
		}
		if gotQueryTenant != "kp_dev" || gotConnHdr != "S009" || gotReqHdr != "retail" {
			t.Fatalf("unexpected env bindings: query=%q connHdr=%q reqHdr=%q", gotQueryTenant, gotConnHdr, gotReqHdr)
		}
		if gotC3Token != "c3-live-tok-888" || gotAuth != "" {
			t.Fatalf("expected x-c3-token without Authorization, got c3=%q auth=%q", gotC3Token, gotAuth)
		}
		if gotBody["shopId"] != "S009" || gotBody["kw"] != "coffee" {
			t.Fatalf("unexpected body: %+v", gotBody)
		}
	})

	t.Run("injects tenant_secret into body and fails closed when SecretProvider is nil", func(t *testing.T) {
		var gotBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"ok":true}}`))
		}))
		defer srv.Close()

		p := cloneKpMallPack(t)
		p.Requests = append(p.Requests, bizpack.Request{
			APIVersion:  bizpack.APIVersionV02,
			Kind:        bizpack.KindRequest,
			ID:          "mall.partner.body_auth",
			Effect:      "read",
			Method:      "POST",
			Path:        "/partner/check",
			ContentType: "json",
			AuthBinding: &bizpack.AuthBinding{
				Source: "tenant_secret",
				Key:    "partner_key",
				In:     "body",
				Name:   "api_token",
			},
			Body: &bizpack.RequestBody{Fields: map[string]string{"shop": "env.shop_id"}},
		})

		// Fail-closed when SecretProvider is nil (never falls back to TokenProvider)
		execNoSecret, err := NewRequestExecutor(p, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			Tokens:          &staticTokenProvider{token: "user-tok-must-not-be-used"},
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor: %v", err)
		}
		if _, err := execNoSecret.Execute(context.Background(), Principal{TenantID: "t1"}, "mall.partner.body_auth", nil, map[string]any{"shop_id": "S1"}, ""); err == nil || !strings.Contains(err.Error(), "SecretProvider") {
			t.Fatalf("expected fail-closed SecretProvider error, got %v", err)
		}

		// Succeeds with SecretProvider
		execWithSecret, err := NewRequestExecutor(p, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			Secrets:         &staticSecretProvider{secrets: map[string]string{"partner_key": "sec-tenant-999"}},
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor: %v", err)
		}
		if _, err := execWithSecret.Execute(context.Background(), Principal{TenantID: "t1"}, "mall.partner.body_auth", nil, map[string]any{"shop_id": "S1"}, ""); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if gotBody["api_token"] != "sec-tenant-999" || gotBody["shop"] != "S1" {
			t.Fatalf("unexpected body: %+v", gotBody)
		}
	})

	t.Run("redacts query credential from transport errors and rejects in=path fail-closed", func(t *testing.T) {
		p := cloneKpMallPack(t)
		p.Requests = append(p.Requests,
			bizpack.Request{
				APIVersion: bizpack.APIVersionV02,
				Kind:       bizpack.KindRequest,
				ID:         "mall.query.auth",
				Effect:     "read",
				Method:     "GET",
				Path:       "/legacy/ping",
				AuthBinding: &bizpack.AuthBinding{
					Source: "tenant_secret",
					Key:    "q_tok",
					In:     "query",
					Name:   "access_token",
				},
			},
			bizpack.Request{
				APIVersion: bizpack.APIVersionV02,
				Kind:       bizpack.KindRequest,
				ID:         "mall.path.auth",
				Effect:     "read",
				Method:     "GET",
				Path:       "/legacy/ping",
				AuthBinding: &bizpack.AuthBinding{
					Source: "tenant_secret",
					Key:    "q_tok",
					In:     "path",
					Name:   "token",
				},
			},
		)

		exec, err := NewRequestExecutor(p, RuntimeConfig{
			BaseURL:         "http://127.0.0.1:1",
			AllowPrivateNet: true,
			Secrets:         &staticSecretProvider{secrets: map[string]string{"q_tok": "ultra-secret-query-777"}},
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor: %v", err)
		}

		_, qErr := exec.Execute(context.Background(), Principal{TenantID: "t1"}, "mall.query.auth", nil, nil, "")
		if qErr == nil {
			t.Fatal("expected connection error to dead port")
		}
		if strings.Contains(qErr.Error(), "ultra-secret-query-777") {
			t.Fatalf("secret leaked in error message: %v", qErr)
		}
		if !strings.Contains(qErr.Error(), "[REDACTED]") {
			t.Fatalf("expected [REDACTED] in error message: %v", qErr)
		}

		_, pErr := exec.Execute(context.Background(), Principal{TenantID: "t1"}, "mall.path.auth", nil, nil, "")
		if pErr == nil || !strings.Contains(pErr.Error(), "in=path is forbidden") {
			t.Fatalf("expected in=path rejection, got %v", pErr)
		}
	})
}
