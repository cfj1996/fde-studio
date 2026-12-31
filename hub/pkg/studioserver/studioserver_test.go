package studioserver_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/fde-studio/hub/pkg/mockauth"
	"github.com/cfj1996/fde-studio/hub/pkg/oauthconformance"
	"github.com/cfj1996/fde-studio/hub/pkg/studioserver"
)

func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copyDir(%s -> %s): %v", src, dst, err)
	}
}

func kpMallSourceDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "bizpack", "testdata", "kp-mall"))
	if err != nil {
		t.Fatalf("abs kp-mall dir: %v", err)
	}
	return dir
}

func newTestHandler(t *testing.T, allowedRoot string) (http.Handler, ed25519.PublicKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	keyID := "studio-test-key-1"
	svc, err := studioserver.NewService(studioserver.Config{
		AllowedRoot:  allowedRoot,
		SigningKeyID: keyID,
		SigningKey:   priv,
		Now:          func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return studioserver.NewHandler(svc), pub, keyID
}

func postJSON(t *testing.T, h http.Handler, path string, payload any, headers map[string]string) (*httptest.ResponseRecorder, []byte) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("%s Cache-Control = %q, want %q", path, cc, "no-store")
	}
	return rec, rec.Body.Bytes()
}

func assertNoSecretInDir(t *testing.T, dir, secret string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), secret) {
			t.Errorf("secret token leaked into file %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
}

func TestValidateAndPackS4(t *testing.T) {
	root := t.TempDir()
	packV1 := filepath.Join(root, "kp-v1")
	packV2 := filepath.Join(root, "kp-v2")
	badPack := filepath.Join(root, "kp-bad-yaml")
	copyDir(t, kpMallSourceDir(t), packV1)
	copyDir(t, kpMallSourceDir(t), packV2)
	copyDir(t, kpMallSourceDir(t), badPack)

	h, pubKey, keyID := newTestHandler(t, root)

	// 1. Valid pack passes validate.
	rec, body := postJSON(t, h, "/studio/v2/validate", map[string]any{"pack_dir": packV2}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("validate valid pack status = %d, body=%s", rec.Code, body)
	}
	var valResp studioserver.ValidateResponse
	if err := json.Unmarshal(body, &valResp); err != nil {
		t.Fatalf("decode validate response: %v", err)
	}
	if !valResp.Valid || !valResp.Publishable || valResp.PackID != "kp-mall" || valResp.Version != "1.0.0" || valResp.UnresolvedConflicts != 0 {
		t.Fatalf("unexpected validate response: %+v", valResp)
	}

	// 2. Syntax error returns structured issues with publishable=false.
	if err := os.WriteFile(filepath.Join(badPack, "operations", "product.yaml"), []byte("apiVersion: [\nbad yaml"), 0o644); err != nil {
		t.Fatalf("write bad yaml: %v", err)
	}
	rec, body = postJSON(t, h, "/studio/v2/validate", map[string]any{"pack_dir": badPack}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("validate syntax error status = %d, body=%s", rec.Code, body)
	}
	var badVal studioserver.ValidateResponse
	if err := json.Unmarshal(body, &badVal); err != nil {
		t.Fatalf("decode bad validate: %v", err)
	}
	if badVal.Valid || badVal.Publishable || len(badVal.Issues) == 0 {
		t.Fatalf("expected invalid & unpublishable with issues, got %+v", badVal)
	}

	// 3. Open conflict blocks publish (S4).
	evPath := filepath.Join(packV2, "evidence", "product.yaml")
	evOrig, err := os.ReadFile(evPath)
	if err != nil {
		t.Fatalf("read evidence: %v", err)
	}
	openYAML := strings.Replace(string(evOrig), "status: resolved", "status: open", 1)
	if err := os.WriteFile(evPath, []byte(openYAML), 0o644); err != nil {
		t.Fatalf("write open conflict: %v", err)
	}

	rec, body = postJSON(t, h, "/studio/v2/validate", map[string]any{"pack_dir": packV2}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("validate open conflict status = %d, body=%s", rec.Code, body)
	}
	var openVal studioserver.ValidateResponse
	if err := json.Unmarshal(body, &openVal); err != nil {
		t.Fatalf("decode open validate: %v", err)
	}
	if openVal.Publishable || openVal.UnresolvedConflicts != 1 {
		t.Fatalf("expected publishable=false & unresolved_conflicts=1, got %+v", openVal)
	}

	// Pack MUST be blocked with 400 when conflict is open.
	rec, body = postJSON(t, h, "/studio/v2/pack", map[string]any{"pack_dir": packV2}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("pack with open conflict status = %d, want 400; body=%s", rec.Code, body)
	}
	var errEnv studioserver.ErrorEnvelope
	if err := json.Unmarshal(body, &errEnv); err != nil || errEnv.Error.Code == "" {
		t.Fatalf("expected error envelope, got %s", body)
	}

	// 4. Resolve conflict & bump version -> pack succeeds with Diff + verifiable Ed25519 archive.
	if err := os.WriteFile(evPath, evOrig, 0o644); err != nil {
		t.Fatalf("restore resolved conflict: %v", err)
	}
	manifestPath := filepath.Join(packV2, "pack.yaml")
	manifestOrig, _ := os.ReadFile(manifestPath)
	manifestV2 := strings.Replace(string(manifestOrig), "version: 1.0.0", "version: 1.1.0", 1)
	if err := os.WriteFile(manifestPath, []byte(manifestV2), 0o644); err != nil {
		t.Fatalf("write manifest v1.1.0: %v", err)
	}
	opPath := filepath.Join(packV2, "operations", "product.yaml")
	opOrig, _ := os.ReadFile(opPath)
	opV2 := strings.Replace(string(opOrig), "title: 配置等级价格", "title: 配置会员等级价格", 1)
	if err := os.WriteFile(opPath, []byte(opV2), 0o644); err != nil {
		t.Fatalf("write modified op: %v", err)
	}

	rec, body = postJSON(t, h, "/studio/v2/pack", map[string]any{
		"pack_dir":          packV2,
		"previous_pack_dir": packV1,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("pack resolved status = %d, body=%s", rec.Code, body)
	}
	var packResp studioserver.PackResponse
	if err := json.Unmarshal(body, &packResp); err != nil {
		t.Fatalf("decode pack response: %v", err)
	}
	if packResp.PackID != "kp-mall" || packResp.Version != "1.1.0" || packResp.Filename != "kp-mall-1.1.0.fdepack" {
		t.Fatalf("unexpected pack metadata: %+v", packResp)
	}
	if !strings.HasPrefix(packResp.BundleSHA256, "sha256:") || packResp.SizeBytes <= 0 {
		t.Fatalf("unexpected bundle_sha256/size_bytes: %+v", packResp)
	}
	if len(packResp.Diff) == 0 {
		t.Fatalf("expected non-empty diff between v1.0.0 and v1.1.0")
	}

	archiveBytes, err := base64.StdEncoding.DecodeString(packResp.ArchiveBase64)
	if err != nil {
		t.Fatalf("base64 decode archive: %v", err)
	}
	if len(archiveBytes) != packResp.SizeBytes {
		t.Fatalf("decoded size %d != reported %d", len(archiveBytes), packResp.SizeBytes)
	}
	verified, err := bizpack.VerifyAndLoadArchive(archiveBytes, map[string]ed25519.PublicKey{keyID: pubKey}, 1)
	if err != nil {
		t.Fatalf("VerifyAndLoadArchive failed: %v", err)
	}
	if verified.Pack.Manifest.ID != "kp-mall" || verified.Pack.Manifest.Version != "1.1.0" {
		t.Fatalf("verified archive mismatch: %+v", verified.Pack.Manifest)
	}

	// 5. Path traversal outside AllowedRoot MUST be rejected with 400.
	rec, _ = postJSON(t, h, "/studio/v2/validate", map[string]any{"pack_dir": filepath.Join(root, "..", "etc")}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("path traversal status = %d, want 400", rec.Code)
	}
}

func makeNumberedLines(prefix string, count int, markerLine int, marker string) string {
	lines := make([]string, count)
	for i := 0; i < count; i++ {
		if i+1 == markerLine {
			lines[i] = marker
		} else {
			lines[i] = fmt.Sprintf("// %s line %d", prefix, i+1)
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

func TestRescanS5(t *testing.T) {
	root := t.TempDir()
	packDir := filepath.Join(root, "pack")
	srcRoot := filepath.Join(root, "kp-backend")
	copyDir(t, kpMallSourceDir(t), packDir)

	skuFileRel := "src/main/java/com/kp/mall/validator/SkuPriceValidator.java"
	prodValRel := "src/main/java/com/kp/mall/validator/ProductValidator.java"
	prodDORel := "src/main/java/com/kp/mall/entity/ProductDO.java"

	skuOrig := makeNumberedLines("sku", 65, 42, "public void validateLevelPrice(BigDecimal price) {")
	prodValOrig := makeNumberedLines("prodval", 60, 21, "public void validateBasePrice(BigDecimal price) {")
	prodValOrig = strings.Replace(prodValOrig, "// prodval line 40", "public void validateTags(List<String> tags) {", 1)
	prodDOOrig := makeNumberedLines("proddo", 85, 12, "public class ProductDO {")

	writeSrc := func(rel, content string) {
		full := filepath.Join(srcRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	// Write with CRLF initially to prove LF normalization works!
	writeSrc(skuFileRel, strings.ReplaceAll(skuOrig, "\n", "\r\n"))
	writeSrc(prodValRel, strings.ReplaceAll(prodValOrig, "\n", "\r\n"))
	writeSrc(prodDORel, prodDOOrig)

	skuHash, _, err := bizpack.NormalizeAndHashSlice([]byte(skuOrig), "42-58", "SkuPriceValidator.validateLevelPrice", "")
	if err != nil {
		t.Fatalf("hash sku: %v", err)
	}
	prodValHash, _, err := bizpack.NormalizeAndHashSlice([]byte(prodValOrig), "21-38", "ProductValidator.validateBasePrice", "")
	if err != nil {
		t.Fatalf("hash prodVal: %v", err)
	}
	prodTagHash, _, err := bizpack.NormalizeAndHashSlice([]byte(prodValOrig), "40-55", "ProductValidator.validateTags", "")
	if err != nil {
		t.Fatalf("hash prodTag: %v", err)
	}
	prodDOHash, _, err := bizpack.NormalizeAndHashSlice([]byte(prodDOOrig), "12-78", "ProductDO", "")
	if err != nil {
		t.Fatalf("hash prodDO: %v", err)
	}

	evPath := filepath.Join(packDir, "evidence", "product.yaml")
	evRaw, _ := os.ReadFile(evPath)
	evUpdated := string(evRaw)
	evUpdated = strings.Replace(evUpdated, "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", skuHash, 1)
	evUpdated = strings.Replace(evUpdated, "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", prodValHash, 1)
	evUpdated = strings.Replace(evUpdated, "sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", prodTagHash, 1)
	evUpdated = strings.Replace(evUpdated, "sha256:8888888888888888888888888888888888888888888888888888888888888888", prodDOHash, 1)
	if err := os.WriteFile(evPath, []byte(evUpdated), 0o644); err != nil {
		t.Fatalf("update evidence hashes: %v", err)
	}

	h, _, _ := newTestHandler(t, root)

	// 1. Clean baseline: all 3 created files are "ok".
	rec, body := postJSON(t, h, "/studio/v2/rescan", map[string]any{
		"pack_dir":     packDir,
		"source_roots": map[string]string{"kp-backend": srcRoot},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rescan baseline status = %d, body=%s", rec.Code, body)
	}
	var baseResp studioserver.RescanResponse
	if err := json.Unmarshal(body, &baseResp); err != nil {
		t.Fatalf("decode rescan baseline: %v", err)
	}
	if baseResp.DriftedCount != 0 || baseResp.ShiftedCount != 0 || baseResp.TotalEvidence == 0 {
		t.Fatalf("expected 0 drifted and 0 shifted at baseline, got %+v", baseResp)
	}

	// 2. Introduce a pure line-offset shift in ProductValidator.java and genuine content edits in SkuPriceValidator.java & ProductDO.java.
	writeSrc(prodValRel, "// prepended 1\n// prepended 2\n// prepended 3\n"+prodValOrig)
	writeSrc(skuFileRel, strings.Replace(skuOrig, "// sku line 45", "// sku line 45 MODIFIED RULE", 1))
	writeSrc(prodDORel, strings.Replace(prodDOOrig, "// proddo line 20", "// proddo line 20 NEW COLUMN", 1))

	rec, body = postJSON(t, h, "/studio/v2/rescan", map[string]any{
		"pack_dir":     packDir,
		"source_roots": map[string]string{"kp-backend": srcRoot},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rescan drifted status = %d, body=%s", rec.Code, body)
	}
	var driftResp studioserver.RescanResponse
	if err := json.Unmarshal(body, &driftResp); err != nil {
		t.Fatalf("decode rescan drifted: %v", err)
	}
	if driftResp.ShiftedCount != 2 {
		t.Fatalf("shifted_count = %d, want 2; entries=%+v", driftResp.ShiftedCount, driftResp.Entries)
	}
	if driftResp.DriftedCount < 2 {
		t.Fatalf("drifted_count = %d, want >= 2; entries=%+v", driftResp.DriftedCount, driftResp.Entries)
	}

	statusByID := make(map[string]string)
	for _, e := range driftResp.Entries {
		statusByID[e.EvidenceID] = e.Status
	}
	if statusByID["mall.ev.product_save_validator"] != "shifted" {
		t.Errorf("product_save_validator status = %q, want shifted", statusByID["mall.ev.product_save_validator"])
	}
	if statusByID["mall.ev.sku_price_validator"] != "drifted" {
		t.Errorf("sku_price_validator status = %q, want drifted", statusByID["mall.ev.sku_price_validator"])
	}
	if statusByID["mall.ev.product_entity"] != "drifted" {
		t.Errorf("product_entity status = %q, want drifted", statusByID["mall.ev.product_entity"])
	}
	if !slices.Contains(driftResp.AffectedOperations, "mall.product.set_level_price") {
		t.Errorf("affected_operations %v missing mall.product.set_level_price", driftResp.AffectedOperations)
	}
	if !slices.Contains(driftResp.AffectedObjects, "mall.product") {
		t.Errorf("affected_objects %v missing mall.product", driftResp.AffectedObjects)
	}
}

func TestOAuthConformanceAgainstMockAuth(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	issuer := "http://" + srv.Listener.Addr().String()
	cfg := mockauth.DefaultKPConfig(issuer)
	cfg.AutoApproveUser = "op_alice"
	mockSrv, err := mockauth.NewServer(cfg)
	if err != nil {
		t.Fatalf("mockauth.NewServer: %v", err)
	}
	srv.Config.Handler = mockSrv
	srv.Start()
	t.Cleanup(srv.Close)

	h, _, _ := newTestHandler(t, t.TempDir())
	secretVal := "never-echo-this-client-secret-999"
	rec, body := postJSON(t, h, "/studio/v2/oauth-conformance", map[string]any{
		"discovery_url":        issuer + "/.well-known/oauth-authorization-server",
		"base_url":             issuer,
		"client_id":            cfg.Clients[0].ClientID,
		"client_secret":        secretVal,
		"permission_keys_path": "/api/permission-keys",
		"redirect_uri":         cfg.Clients[0].RedirectURIs[0],
		"test_username":        "op_alice",
		"allow_private_net":    true,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("oauth-conformance status = %d, body=%s", rec.Code, body)
	}
	if strings.Contains(string(body), secretVal) {
		t.Fatalf("client_secret leaked in response body")
	}
	var report oauthconformance.Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if !report.Passed || len(report.Checks) != 6 {
		t.Fatalf("expected Passed=true with 6 checks, got %+v", report)
	}
	for _, c := range report.Checks {
		if c.Status != oauthconformance.StatusPassed {
			t.Errorf("check %s status=%q detail=%s", c.ID, c.Status, c.Detail)
		}
	}
}

type mockKPServer struct {
	server    *httptest.Server
	mu        sync.Mutex
	nextID    int64
	products  map[string]map[string]any
	saveHits  atomic.Int32
	lastAuth  string
}

func newMockKPServer(t *testing.T) *mockKPServer {
	t.Helper()
	m := &mockKPServer{
		nextID:   1874938291047281665,
		products: make(map[string]map[string]any),
	}
	m.products["1874938291047281664"] = map[string]any{
		"prod_id":     "1874938291047281664",
		"spu_cd":      "SPU-1664",
		"prod_nm":     "羊绒大衣",
		"min_prc":     int64(19900),
		"cost_prc":    int64(6500),
		"sale_sts":    int64(1),
		"cat_id":      "cat-10",
		"detail_html": "<article>KEEP-DETAIL-HTML-50KB</article>",
		"img_list": []any{
			map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": int64(1)},
			map[string]any{"url": "https://cdn.example.com/2.png", "is_cover": false, "sort": int64(2)},
		},
		"tag_id_lst":  []any{"10"},
		"levelPrices": []any{},
		"ver":         int64(1),
	}
	m.server = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockKPServer) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	m.mu.Lock()
	m.lastAuth = r.Header.Get("Authorization")
	m.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/admin/auth/permission-keys":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"user_id":         "kp-op-1",
				"permission_keys": []string{"product:create", "price:set", "product:edit"},
			},
		})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/product/"):
		id := strings.TrimPrefix(r.URL.Path, "/admin/product/")
		m.mu.Lock()
		rec, ok := m.products[id]
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "not found"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": rec})
	case r.Method == http.MethodPost && r.URL.Path == "/admin/product/save":
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.saveHits.Add(1)
		id, _ := payload["prod_id"].(string)
		if strings.TrimSpace(id) == "" {
			id = fmt.Sprintf("%d", m.nextID)
			m.nextID++
			payload["prod_id"] = id
			payload["spu_cd"] = "SPU-NEW"
			payload["sale_sts"] = int64(1)
			payload["cost_prc"] = int64(5000)
			if _, ok := payload["detail_html"]; !ok {
				payload["detail_html"] = "<article>NEW-DETAIL</article>"
			}
			if _, ok := payload["img_list"]; !ok {
				payload["img_list"] = []any{}
			}
			payload["ver"] = int64(1)
		} else {
			if tags, ok := payload["tagIdLst"]; ok {
				payload["tag_id_lst"] = tags
			}
			if v, ok := payload["ver"].(float64); ok {
				payload["ver"] = int64(v) + 1
			} else {
				payload["ver"] = int64(2)
			}
		}
		m.products[id] = payload
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": id}})
	default:
		http.NotFound(w, r)
	}
}

func TestTestRunOfflineAndOnline(t *testing.T) {
	root := t.TempDir()
	packDir := filepath.Join(root, "kp-mall")
	copyDir(t, kpMallSourceDir(t), packDir)
	testsDir := filepath.Join(packDir, "tests")
	if err := os.MkdirAll(testsDir, 0o755); err != nil {
		t.Fatalf("mkdir tests: %v", err)
	}

	samplesYAML := `- name: raw_detail_decode
  request_id: mall.product.raw_detail
  status: 200
  headers:
    Content-Type: application/json
  raw_body: '{"code":0,"data":{"prod_id":"1874938291047281664","prod_nm":"T恤","min_prc":19900,"sale_sts":1,"ver":3}}'
  expect_decoded:
    id: "1874938291047281664"
    name: "T恤"
    price: "199.00"
    status: "on_sale"
- name: auth_expired_401
  request_id: mall.product.raw_detail
  status: 200
  headers:
    Content-Type: application/json
  raw_body: '{"code":401,"msg":"expired"}'
  expect_error: auth_expired
`
	if err := os.WriteFile(filepath.Join(testsDir, "samples.yaml"), []byte(samplesYAML), 0o644); err != nil {
		t.Fatalf("write samples.yaml: %v", err)
	}

	fixturesYAML := `apiVersion: bizpack.fde.dev/v0.2
kind: test_suite
cases:
  - id: normal_set_tags
    op_id: mall.product.set_tags
    kind: normal
    input:
      product_id: "1874938291047281664"
      tag_ids: ["10", "20"]
  - id: negative_rule_price_exceeds
    op_id: mall.product.set_level_price
    kind: negative_rule
    rule_id: r_not_exceed_base
    input:
      product_id: "1874938291047281664"
      items:
        - { sku_id: sku_1, level: vip, price: "250.00" }
`
	if err := os.WriteFile(filepath.Join(testsDir, "fixtures.yaml"), []byte(fixturesYAML), 0o644); err != nil {
		t.Fatalf("write fixtures.yaml: %v", err)
	}

	h, _, _ := newTestHandler(t, root)
	mockKP := newMockKPServer(t)
	localTok := "studio-local-secret-token-testrun"

	// Offline only
	rec, body := postJSON(t, h, "/studio/v2/test-run", map[string]any{
		"pack_dir":   packDir,
		"run_online": false,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("offline test-run status = %d, body=%s", rec.Code, body)
	}
	var offResp studioserver.TestRunResponse
	if err := json.Unmarshal(body, &offResp); err != nil {
		t.Fatalf("decode offline resp: %v", err)
	}
	if !offResp.Passed || len(offResp.OfflineResults) != 2 || len(offResp.OnlineResults) != 0 {
		t.Fatalf("unexpected offline test-run response: %+v", offResp)
	}

	// Offline + Online with in-memory token header
	rec, body = postJSON(t, h, "/studio/v2/test-run", map[string]any{
		"pack_dir":   packDir,
		"run_online": true,
		"base_url":   mockKP.server.URL,
	}, map[string]string{"X-Studio-Local-Token": localTok})
	if rec.Code != http.StatusOK {
		t.Fatalf("online test-run status = %d, body=%s", rec.Code, body)
	}
	if strings.Contains(string(body), localTok) {
		t.Fatalf("local token leaked in test-run response")
	}
	var onResp studioserver.TestRunResponse
	if err := json.Unmarshal(body, &onResp); err != nil {
		t.Fatalf("decode online resp: %v", err)
	}
	if !onResp.Passed || len(onResp.OfflineResults) != 2 || len(onResp.OnlineResults) != 2 {
		t.Fatalf("unexpected online test-run response: %+v", onResp)
	}
	mockKP.mu.Lock()
	gotAuth := mockKP.lastAuth
	mockKP.mu.Unlock()
	if gotAuth != "Bearer "+localTok {
		t.Errorf("upstream Authorization = %q, want Bearer <token>", gotAuth)
	}
	assertNoSecretInDir(t, packDir, localTok)
}

func hasTraceStage(trace []studioserver.TraceStep, stage, status string) bool {
	for _, s := range trace {
		if s.Stage == stage && (status == "" || s.Status == status) {
			return true
		}
	}
	return false
}

func TestSimulateTurnS7(t *testing.T) {
	root := t.TempDir()
	packDir := filepath.Join(root, "kp-mall")
	copyDir(t, kpMallSourceDir(t), packDir)
	mockKP := newMockKPServer(t)
	h, _, _ := newTestHandler(t, root)
	localTok := "studio-sim-token-never-persist"
	headers := map[string]string{"X-Studio-Local-Token": localTok}

	// Permission pruning check: missing price:set blocks Scenario 1.
	rec, body := postJSON(t, h, "/studio/v2/simulate/turn", map[string]any{
		"pack_dir":        packDir,
		"message":         "配置等级价",
		"base_url":        mockKP.server.URL,
		"permission_keys": []string{"product:view"},
	}, headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("sim perm-pruned status = %d, body=%s", rec.Code, body)
	}
	var deniedResp studioserver.SimulateTurnResponse
	_ = json.Unmarshal(body, &deniedResp)
	if deniedResp.A2UIForm != nil || !hasTraceStage(deniedResp.Trace, "permission_prune", "blocked") {
		t.Fatalf("expected permission_prune blocked, got %+v", deniedResp)
	}

	// =========================================================================
	// Scenario 1: 配置等级价 (open -> invalid CEL -> valid + finish_draft -> confirm_token)
	// =========================================================================
	rec, body = postJSON(t, h, "/studio/v2/simulate/turn", map[string]any{
		"pack_dir":       packDir,
		"message":        "配置等级价",
		"base_url":       mockKP.server.URL,
		"context_params": map[string]string{"mall.product.id": "1874938291047281664", "shop_id": "shop-01"},
	}, headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("S1 turn 1 status = %d, body=%s", rec.Code, body)
	}
	if strings.Contains(string(body), localTok) {
		t.Fatalf("token echoed in S1 turn 1")
	}
	var s1Turn1 studioserver.SimulateTurnResponse
	if err := json.Unmarshal(body, &s1Turn1); err != nil {
		t.Fatalf("decode S1 turn 1: %v", err)
	}
	if s1Turn1.SessionID == "" || s1Turn1.A2UIForm == nil || s1Turn1.Confirm != nil || s1Turn1.ExecutionReport != nil {
		t.Fatalf("S1 turn 1 unexpected: %+v", s1Turn1)
	}
	if mockKP.saveHits.Load() != 0 {
		t.Fatalf("S1 turn 1 must not write")
	}
	if !hasTraceStage(s1Turn1.Trace, "permission_prune", "ok") || !hasTraceStage(s1Turn1.Trace, "draft_compose", "ok") || !hasTraceStage(s1Turn1.Trace, "cel_rules", "") {
		t.Fatalf("S1 turn 1 missing trace stages: %+v", s1Turn1.Trace)
	}

	// S1 Turn 2: invalid VIP price (250 > 199) + finish_draft -> CEL blocks confirm card!
	rec, body = postJSON(t, h, "/studio/v2/simulate/turn", map[string]any{
		"pack_dir":     packDir,
		"session_id":   s1Turn1.SessionID,
		"message":      "提交等级价",
		"base_url":     mockKP.server.URL,
		"finish_draft": true,
		"draft_patch": map[string]any{
			"section_aspect": "level_price",
			"values": map[string]any{
				"items": []any{
					map[string]any{"sku_id": "sku_1", "level": "vip", "price": "250.00"},
				},
			},
		},
	}, headers)
	var s1Turn2 studioserver.SimulateTurnResponse
	_ = json.Unmarshal(body, &s1Turn2)
	if s1Turn2.Confirm != nil || !hasTraceStage(s1Turn2.Trace, "cel_rules", "blocked") || mockKP.saveHits.Load() != 0 {
		t.Fatalf("S1 turn 2 should block invalid CEL without writing: %+v", s1Turn2)
	}

	// S1 Turn 3: valid VIP=99, SVIP=88 + finish_draft -> emits confirm diff card, still 0 writes!
	rec, body = postJSON(t, h, "/studio/v2/simulate/turn", map[string]any{
		"pack_dir":     packDir,
		"session_id":   s1Turn1.SessionID,
		"message":      "确认提交等级价",
		"base_url":     mockKP.server.URL,
		"finish_draft": true,
		"draft_patch": map[string]any{
			"section_aspect": "level_price",
			"values": map[string]any{
				"items": []any{
					map[string]any{"sku_id": "sku_1", "level": "vip", "price": "99.00"},
					map[string]any{"sku_id": "sku_1", "level": "svip", "price": "88.00"},
				},
			},
		},
	}, headers)
	var s1Turn3 studioserver.SimulateTurnResponse
	_ = json.Unmarshal(body, &s1Turn3)
	if s1Turn3.Confirm == nil || s1Turn3.Confirm.ConfirmToken == "" || !s1Turn3.Confirm.HasHighRisk {
		t.Fatalf("S1 turn 3 expected confirm diff card with high risk, got %+v", s1Turn3)
	}
	if mockKP.saveHits.Load() != 0 {
		t.Fatalf("finish_draft MUST NEVER write directly!")
	}
	if !hasTraceStage(s1Turn3.Trace, "confirm_diff", "ok") {
		t.Fatalf("S1 turn 3 missing confirm_diff trace: %+v", s1Turn3.Trace)
	}

	// S1 Turn 4: confirm_token -> executes RMW write + readback!
	rec, body = postJSON(t, h, "/studio/v2/simulate/turn", map[string]any{
		"pack_dir":      packDir,
		"session_id":    s1Turn1.SessionID,
		"message":       "确认执行",
		"base_url":      mockKP.server.URL,
		"confirm_token": s1Turn3.Confirm.ConfirmToken,
	}, headers)
	if strings.Contains(string(body), localTok) {
		t.Fatalf("token echoed in S1 turn 4")
	}
	var s1Turn4 studioserver.SimulateTurnResponse
	_ = json.Unmarshal(body, &s1Turn4)
	if s1Turn4.ExecutionReport == nil || s1Turn4.ExecutionReport.Status != engine.DraftCompleted {
		t.Fatalf("S1 turn 4 expected completed execution report, got %+v", s1Turn4)
	}
	if mockKP.saveHits.Load() != 1 {
		t.Fatalf("S1 saveHits = %d, want 1", mockKP.saveHits.Load())
	}
	if !hasTraceStage(s1Turn4.Trace, "http_commit", "ok") || !hasTraceStage(s1Turn4.Trace, "readback", "ok") {
		t.Fatalf("S1 turn 4 missing http_commit/readback trace: %+v", s1Turn4.Trace)
	}
	mockKP.mu.Lock()
	savedP1 := mockKP.products["1874938291047281664"]
	mockKP.mu.Unlock()
	if savedP1["detail_html"] != "<article>KEEP-DETAIL-HTML-50KB</article>" {
		t.Fatalf("S1 RMW did not preserve detail_html: %#v", savedP1["detail_html"])
	}

	// =========================================================================
	// Scenario 2: 创建商品并带等级价格 (composed 2-section A2UI -> patch -> finish -> confirm)
	// =========================================================================
	rec, body = postJSON(t, h, "/studio/v2/simulate/turn", map[string]any{
		"pack_dir":       packDir,
		"message":        "创建商品并带等级价格",
		"base_url":       mockKP.server.URL,
		"context_params": map[string]string{"shop_id": "shop-01"},
	}, headers)
	var s2Turn1 studioserver.SimulateTurnResponse
	_ = json.Unmarshal(body, &s2Turn1)
	if s2Turn1.A2UIForm == nil || len(s2Turn1.A2UIForm.Sections) != 2 {
		t.Fatalf("S2 turn 1 expected 2-section composed A2UI form, got %+v", s2Turn1)
	}
	if s2Turn1.A2UIForm.Sections[0].Aspect != "basic" || s2Turn1.A2UIForm.Sections[1].Aspect != "level_price" {
		t.Fatalf("S2 sections order wrong: %+v", s2Turn1.A2UIForm.Sections)
	}

	// Patch basic section
	rec, body = postJSON(t, h, "/studio/v2/simulate/turn", map[string]any{
		"pack_dir":   packDir,
		"session_id": s2Turn1.SessionID,
		"message":    "填写基础信息",
		"base_url":   mockKP.server.URL,
		"draft_patch": map[string]any{
			"section_aspect": "basic",
			"values": map[string]any{
				"name":        "春季风衣",
				"category_id": "cat-20",
				"price":       "199.00",
				"images": []any{
					map[string]any{"url": "https://cdn.example.com/a.png", "is_cover": true, "sort": 1},
				},
			},
		},
	}, headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("S2 patch basic status = %d, body=%s", rec.Code, body)
	}

	// Patch level_price + finish_draft -> confirm card
	rec, body = postJSON(t, h, "/studio/v2/simulate/turn", map[string]any{
		"pack_dir":     packDir,
		"session_id":   s2Turn1.SessionID,
		"message":      "填写等级价并完成草稿",
		"base_url":     mockKP.server.URL,
		"finish_draft": true,
		"draft_patch": map[string]any{
			"section_aspect": "level_price",
			"values": map[string]any{
				"items": []any{
					map[string]any{"sku_id": "sku_1", "level": "vip", "price": "129.00"},
					map[string]any{"sku_id": "sku_1", "level": "svip", "price": "99.00"},
				},
			},
		},
	}, headers)
	var s2Turn3 studioserver.SimulateTurnResponse
	_ = json.Unmarshal(body, &s2Turn3)
	if s2Turn3.Confirm == nil || s2Turn3.Confirm.ConfirmToken == "" {
		t.Fatalf("S2 turn 3 expected confirm card, got %+v", s2Turn3)
	}
	if mockKP.saveHits.Load() != 1 {
		t.Fatalf("S2 finish_draft must not write before confirm_token")
	}

	// Confirm & execute both steps topologically!
	rec, body = postJSON(t, h, "/studio/v2/simulate/turn", map[string]any{
		"pack_dir":      packDir,
		"session_id":    s2Turn1.SessionID,
		"message":       "确认创建并设置等级价",
		"base_url":      mockKP.server.URL,
		"confirm_token": s2Turn3.Confirm.ConfirmToken,
	}, headers)
	var s2Turn4 studioserver.SimulateTurnResponse
	_ = json.Unmarshal(body, &s2Turn4)
	if s2Turn4.ExecutionReport == nil || s2Turn4.ExecutionReport.Status != engine.DraftCompleted || len(s2Turn4.ExecutionReport.Steps) != 2 {
		t.Fatalf("S2 turn 4 expected 2 completed steps, got %+v", s2Turn4)
	}
	for _, st := range s2Turn4.ExecutionReport.Steps {
		if st.Status != engine.StepSucceeded || !st.ReadbackVerified {
			t.Errorf("S2 step failed/unverified: %+v", st)
		}
	}
	if mockKP.saveHits.Load() != 3 {
		t.Fatalf("S2 saveHits = %d, want 3 total", mockKP.saveHits.Load())
	}
	if !hasTraceStage(s2Turn4.Trace, "http_commit", "ok") || !hasTraceStage(s2Turn4.Trace, "readback", "ok") {
		t.Fatalf("S2 turn 4 missing trace: %+v", s2Turn4.Trace)
	}

	// Zero token files ever written to pack_dir!
	assertNoSecretInDir(t, packDir, localTok)
}
