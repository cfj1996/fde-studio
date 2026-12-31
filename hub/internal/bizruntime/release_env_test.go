package bizruntime

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func buildSignedTestPack(t *testing.T, priv ed25519.PrivateKey, _ string, version string, dropLastOp bool) []byte {
	t.Helper()
	var mutate func(*bizpack.Pack)
	if dropLastOp {
		mutate = func(p *bizpack.Pack) {
			if len(p.Operations) > 1 {
				removedID := p.Operations[len(p.Operations)-1].ID
				p.Operations = p.Operations[:len(p.Operations)-1]
				for i := range p.Operations {
					filtered := p.Operations[i].Recommend[:0]
					for _, rec := range p.Operations[i].Recommend {
						if rec.Op != removedID {
							filtered = append(filtered, rec)
						}
					}
					p.Operations[i].Recommend = filtered
				}
			}
		}
	}
	return buildSignedKpMallArchive(t, priv, "dev-k1", version, 1, mutate)
}

func TestPackLRUCacheBoundsMemory(t *testing.T) {
	c := newPackLRUCache(2, 1024)
	k1 := packCacheKey{"t1", "p1", "1.0.0", "sha1"}
	k2 := packCacheKey{"t1", "p1", "1.1.0", "sha2"}
	k3 := packCacheKey{"t1", "p1", "1.2.0", "sha3"}
	c.Put(k1, nil, bizpack.Digests{}, 400)
	c.Put(k2, nil, bizpack.Digests{}, 400)
	// Touch k1 so k2 becomes least-recently-used
	if _, ok := c.Get(k1); !ok {
		t.Fatal("expected k1 in cache")
	}
	c.Put(k3, nil, bizpack.Digests{}, 400)
	if c.Len() != 2 {
		t.Fatalf("cache len = %d, want 2", c.Len())
	}
	if _, ok := c.Get(k2); ok {
		t.Fatal("expected LRU entry k2 to be evicted")
	}
	if _, ok := c.Get(k1); !ok {
		t.Fatal("expected MRU entry k1 to remain")
	}
}

func TestMultiEnvReleaseGatesSSRFAndUploadGuardrails(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kek := bytes.Repeat([]byte{0x42}, 32)
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatal(err)
	}
	stores := NewMemoryStores()
	packs := NewPackService(stores, map[string]ed25519.PublicKey{"dev-k1": pub}, 1, nil)
	oauth := NewOAuthService(stores, cipher, OAuthServiceOptions{})
	relSvc := NewReleaseService(stores, packs, cipher, true, nil)

	auth := control.NewStaticTokenAuthenticator(map[string]control.AdminPrincipal{
		"admin-tok": {UserID: "u-admin", TenantID: "t_acme", Role: control.RolePlatformAdmin},
	})
	handler := NewControlHandler(packs, oauth, stores, auth)
	handler.SetReleaseService(relSvc)
	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)

	// 1. Upload with target_env=local -> 400 LOCAL_ENV_FORBIDDEN
	v1Beta := buildSignedTestPack(t, priv, "kp-mall", "1.0.0-beta.1", false)
	reqLocal := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload?target_env=local", bytes.NewReader(v1Beta))
	reqLocal.Header.Set("Authorization", "Bearer admin-tok")
	recLocal := httptest.NewRecorder()
	mux.ServeHTTP(recLocal, reqLocal)
	if recLocal.Code != http.StatusBadRequest {
		t.Fatalf("upload target_env=local status = %d, want 400: %s", recLocal.Code, recLocal.Body.String())
	}

	// 2. Upload with target_env=prod&auto_deploy=true -> 403 PROD_AUTO_DEPLOY_FORBIDDEN
	reqProdAuto := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload?target_env=prod&auto_deploy=true", bytes.NewReader(v1Beta))
	reqProdAuto.Header.Set("Authorization", "Bearer admin-tok")
	recProdAuto := httptest.NewRecorder()
	mux.ServeHTTP(recProdAuto, reqProdAuto)
	if recProdAuto.Code != http.StatusForbidden {
		t.Fatalf("upload prod auto_deploy status = %d, want 403: %s", recProdAuto.Code, recProdAuto.Body.String())
	}

	// 3. Upload beta with target_env=test&auto_deploy=true -> 201 and deploys to test env!
	reqTest := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/upload?target_env=test&auto_deploy=true&release_notes=initial+beta", bytes.NewReader(v1Beta))
	reqTest.Header.Set("Authorization", "Bearer admin-tok")
	recTest := httptest.NewRecorder()
	mux.ServeHTTP(recTest, reqTest)
	if recTest.Code != http.StatusCreated {
		t.Fatalf("upload test auto_deploy status = %d, want 201: %s", recTest.Code, recTest.Body.String())
	}

	// 4. Deploy prerelease 1.0.0-beta.1 to prod -> 400 prerelease_forbidden_in_prod
	reqBetaProd := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/envs/prod/deploy", strings.NewReader(`{"version":"1.0.0-beta.1"}`))
	reqBetaProd.Header.Set("Authorization", "Bearer admin-tok")
	recBetaProd := httptest.NewRecorder()
	mux.ServeHTTP(recBetaProd, reqBetaProd)
	if recBetaProd.Code != http.StatusBadRequest || !strings.Contains(recBetaProd.Body.String(), "prerelease_forbidden_in_prod") {
		t.Fatalf("beta to prod status = %d body = %s", recBetaProd.Code, recBetaProd.Body.String())
	}

	// 5. Upload stable 1.0.0 (2 ops) and deploy to prod -> 200
	v1Stable := buildSignedTestPack(t, priv, "kp-mall", "1.0.0", false)
	if _, err := packs.UploadAndVerifyPack(context.Background(), "t_acme", v1Stable, "u-admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := relSvc.DeployToEnv(context.Background(), "t_acme", "kp-mall", "prod", DeployEnvRequest{Version: "1.0.0"}, "u-admin"); err != nil {
		t.Fatalf("deploy 1.0.0 to prod: %v", err)
	}

	// 6. Upload 2.0.0 with removed op (Breaking=true): deploy without confirm_breaking -> 409; with confirm_breaking=true -> 200!
	v2Breaking := buildSignedTestPack(t, priv, "kp-mall", "2.0.0", true)
	if _, err := packs.UploadAndVerifyPack(context.Background(), "t_acme", v2Breaking, "u-admin"); err != nil {
		t.Fatal(err)
	}
	reqBrk := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/envs/prod/deploy", strings.NewReader(`{"version":"2.0.0"}`))
	reqBrk.Header.Set("Authorization", "Bearer admin-tok")
	recBrk := httptest.NewRecorder()
	mux.ServeHTTP(recBrk, reqBrk)
	if recBrk.Code != http.StatusConflict || !strings.Contains(recBrk.Body.String(), "breaking_change_confirm_required") {
		t.Fatalf("breaking deploy without confirm status = %d body = %s", recBrk.Code, recBrk.Body.String())
	}

	reqBrkOK := httptest.NewRequest(http.MethodPost, "/control/v2/bizruntime/packs/kp-mall/envs/prod/deploy", strings.NewReader(`{"version":"2.0.0","confirm_breaking":true}`))
	reqBrkOK.Header.Set("Authorization", "Bearer admin-tok")
	recBrkOK := httptest.NewRecorder()
	mux.ServeHTTP(recBrkOK, reqBrkOK)
	if recBrkOK.Code != http.StatusOK {
		t.Fatalf("breaking deploy with confirm status = %d body = %s", recBrkOK.Code, recBrkOK.Body.String())
	}

	// 7. P0 SSRF Guard: prod rejects allow_private_net=true AND private loopback URL; custom_header mode works & masks secret!
	_, err = relSvc.SavePackEnvConfig(context.Background(), "t_acme", "kp-mall", "prod", SavePackEnvRequest{
		BaseURL: "https://mall.example.com", AuthMode: AuthModeCustomHeader, AuthHeaderName: "x-c3-token", TenantSecret: "super-secret", AllowPrivateNet: true,
	}, "u-admin")
	if !errors.Is(err, ErrPrivateNetForbidden) {
		t.Fatalf("expected ErrPrivateNetForbidden, got %v", err)
	}
	saved, err := relSvc.SavePackEnvConfig(context.Background(), "t_acme", "kp-mall", "prod", SavePackEnvRequest{
		BaseURL: "https://mall.example.com", AuthMode: AuthModeCustomHeader, AuthHeaderName: "x-c3-token", TenantSecret: "super-secret",
	}, "u-admin")
	if err != nil {
		t.Fatalf("save custom_header prod env: %v", err)
	}
	if !saved.HasTenantSecret || saved.AuthHeaderName != "x-c3-token" {
		t.Fatalf("unexpected saved view: %+v", saved)
	}
	rawJSON, _ := json.Marshal(saved)
	if strings.Contains(string(rawJSON), "super-secret") {
		t.Fatalf("plaintext secret leaked in view JSON: %s", string(rawJSON))
	}
}
