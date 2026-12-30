package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func samplePNGBytes() []byte {
	// Minimal valid PNG signature + IHDR chunk header bytes.
	return []byte{
		0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	}
}

func sampleJPEGBytes() []byte {
	return []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
}

func sampleWebPBytes() []byte {
	return []byte{
		'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00,
		'W', 'E', 'B', 'P', 'V', 'P', '8', ' ',
	}
}

func hostOfURL(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse url %q: %v", raw, err)
	}
	return u.Host
}

func TestUploadStripsBearerAndChecksMagicBytes(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "up1", SessionID: "s1"}

	t.Run("post_policy_204_strips_bearer_and_builds_object_url", func(t *testing.T) {
		var ossHits atomic.Int32
		var apiHits atomic.Int32
		var gotOSSAuth string
		var gotOSSCookie string
		var gotFormKey string
		var gotPolicy string
		var gotAccessID string
		var gotSignature string
		var gotFileContent []byte
		var gotFileContentType string

		ossSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ossHits.Add(1)
			gotOSSAuth = r.Header.Get("Authorization")
			gotOSSCookie = r.Header.Get("Cookie")
			if r.Method != http.MethodPost {
				t.Errorf("OSS expected POST, got %s", r.Method)
			}
			mr, err := r.MultipartReader()
			if err != nil {
				t.Errorf("OSS MultipartReader error: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var fieldOrder []string
			for {
				part, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Errorf("OSS NextPart error: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				name := part.FormName()
				fieldOrder = append(fieldOrder, name)
				body, _ := io.ReadAll(part)
				switch name {
				case "key":
					gotFormKey = string(body)
				case "policy":
					gotPolicy = string(body)
				case "OSSAccessKeyId":
					gotAccessID = string(body)
				case "signature":
					gotSignature = string(body)
				case "file":
					gotFileContent = body
					gotFileContentType = part.Header.Get("Content-Type")
				}
			}
			if len(fieldOrder) == 0 || fieldOrder[len(fieldOrder)-1] != "file" {
				t.Errorf("OSS expects file field last, got order %v", fieldOrder)
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		defer ossSrv.Close()

		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apiHits.Add(1)
			if r.URL.Path != "/admin/oss/policy" {
				http.NotFound(w, r)
				return
			}
			if got := r.Header.Get("Authorization"); got != "Bearer biz-secret-token-123" {
				t.Errorf("presign API expected business bearer token, got %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"host":      ossSrv.URL,
					"dir":       "products/2026",
					"policy":    "eyJleHBpcmF0aW9uIjoiMjAyNiJ9",
					"accessId":  "LTAI_TEST_KEY",
					"signature": "sig_test_value",
				},
			})
		}))
		defer apiSrv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowedHosts:    []string{hostOfURL(t, ossSrv.URL)},
			AllowPrivateNet: true,
			Tokens:          &staticTokenProvider{token: "biz-secret-token-123"},
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		png := samplePNGBytes()
		asset, err := exec.UploadAsset(ctx, principal, "mall.product_image_oss", UploadInput{
			Filename: "../dir/cover.png",
			Data:     png,
		}, nil)
		if err != nil {
			t.Fatalf("UploadAsset failed: %v", err)
		}
		if apiHits.Load() != 1 || ossHits.Load() != 1 {
			t.Fatalf("expected 1 api hit and 1 oss hit, got api=%d oss=%d", apiHits.Load(), ossHits.Load())
		}
		if gotOSSAuth != "" {
			t.Fatalf("OSS MUST NOT receive Authorization header, got %q", gotOSSAuth)
		}
		if gotOSSCookie != "" {
			t.Fatalf("OSS MUST NOT receive Cookie header, got %q", gotOSSCookie)
		}
		if asset.AssetID == "" {
			t.Fatalf("expected non-empty AssetID")
		}
		wantKey := "products/2026/" + asset.AssetID + ".png"
		if gotFormKey != wantKey {
			t.Fatalf("form key = %q, want %q", gotFormKey, wantKey)
		}
		if gotPolicy != "eyJleHBpcmF0aW9uIjoiMjAyNiJ9" || gotAccessID != "LTAI_TEST_KEY" || gotSignature != "sig_test_value" {
			t.Fatalf("unexpected OSS policy fields: policy=%q accessId=%q sig=%q", gotPolicy, gotAccessID, gotSignature)
		}
		if !bytes.Equal(gotFileContent, png) {
			t.Fatalf("uploaded file bytes mismatch")
		}
		if gotFileContentType != "image/png" {
			t.Fatalf("uploaded file part Content-Type = %q, want image/png", gotFileContentType)
		}
		wantURL := ossSrv.URL + "/" + wantKey
		if asset.ObjectURL != wantURL {
			t.Fatalf("ObjectURL = %q, want %q", asset.ObjectURL, wantURL)
		}
		if asset.MIMEType != "image/png" {
			t.Fatalf("MIMEType = %q, want image/png", asset.MIMEType)
		}
		if asset.SizeBytes != int64(len(png)) {
			t.Fatalf("SizeBytes = %d, want %d", asset.SizeBytes, len(png))
		}
	})

	t.Run("rejects_svg_and_html_disguised_as_png", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowedHosts:    []string{hostOfURL(t, srv.URL)},
			AllowPrivateNet: true,
			Tokens:          &staticTokenProvider{token: "tok"},
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		disguised := []UploadInput{
			{Filename: "evil.png", Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
			{Filename: "evil2.png", Data: []byte(`<?xml version="1.0"?><svg onload="alert(1)"/>`)},
			{Filename: "evil.jpg", Data: []byte(`<!DOCTYPE html><html><script>alert(1)</script></html>`)},
			{Filename: "empty.png", Data: nil},
		}
		for _, in := range disguised {
			if _, err := exec.UploadAsset(ctx, principal, "mall.product_image_oss", in, nil); err == nil {
				t.Fatalf("expected disguised upload %q to be rejected", in.Filename)
			}
		}
		if hits.Load() != 0 {
			t.Fatalf("expected 0 upstream hits for rejected magic bytes, got %d", hits.Load())
		}
	})

	t.Run("rejects_file_exceeding_max_mb_before_network", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		for i := range pack.UploadChannels {
			if pack.UploadChannels[i].ID == "mall.product_image_oss" {
				pack.UploadChannels[i].MaxMB = 1
			}
		}
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowedHosts:    []string{hostOfURL(t, srv.URL)},
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		oversized := make([]byte, 1*1024*1024+1)
		copy(oversized, samplePNGBytes())
		if _, err := exec.UploadAsset(ctx, principal, "mall.product_image_oss", UploadInput{
			Filename: "big.png",
			Data:     oversized,
		}, nil); err == nil {
			t.Fatalf("expected oversized upload to be rejected")
		}
		if hits.Load() != 0 {
			t.Fatalf("expected 0 upstream hits for oversized file, got %d", hits.Load())
		}
	})

	t.Run("rejects_disallowed_host_and_redacts_upload_url_in_errors", func(t *testing.T) {
		secretURL := "https://evil-bucket.attacker.example/upload?X-Amz-Signature=TOPSECRET_SIG_999"
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"host":      secretURL,
					"dir":       "products",
					"policy":    "p",
					"accessId":  "a",
					"signature": "s",
				},
			})
		}))
		defer apiSrv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowedHosts:    []string{"oss.trusted.example"},
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		_, err = exec.UploadAsset(ctx, principal, "mall.product_image_oss", UploadInput{
			Filename: "a.png",
			Data:     samplePNGBytes(),
		}, nil)
		if err == nil {
			t.Fatalf("expected disallowed upload host to be rejected")
		}
		if strings.Contains(err.Error(), "TOPSECRET_SIG_999") || strings.Contains(err.Error(), secretURL) {
			t.Fatalf("error leaked upload_url or signature: %v", err)
		}
	})

	t.Run("rejects_non_read_presign_request_and_non_https_without_private_net", func(t *testing.T) {
		var hits atomic.Int32
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer apiSrv.Close()

		pack := cloneKpMallPack(t)
		for i := range pack.Requests {
			if pack.Requests[i].ID == "mall.oss.policy" {
				pack.Requests[i].Effect = "write"
			}
		}
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowedHosts:    []string{"oss.trusted.example"},
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		if _, err := exec.UploadAsset(ctx, principal, "mall.product_image_oss", UploadInput{
			Filename: "a.png",
			Data:     samplePNGBytes(),
		}, nil); err == nil {
			t.Fatalf("expected non-read presign_request to be rejected")
		}
		if hits.Load() != 0 {
			t.Fatalf("expected 0 hits when presign_request is not effect:read, got %d", hits.Load())
		}

		// Direct check: http:// upload target rejected when AllowPrivateNet=false, and URL scrubbed.
		plainHTTP := "http://oss.trusted.example/put?sig=PLAIN_SECRET_123"
		_, err = validateUploadTargetURL("mall.product_image_oss", plainHTTP, []string{"oss.trusted.example"}, false)
		if err == nil {
			t.Fatalf("expected http:// upload target to be rejected when AllowPrivateNet=false")
		}
		if strings.Contains(err.Error(), "PLAIN_SECRET_123") || strings.Contains(err.Error(), plainHTTP) {
			t.Fatalf("error leaked upload_url: %v", err)
		}
	})

	t.Run("readonly_kill_switch_blocks_external_upload_with_zero_hits", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		ks := &toggleKillSwitch{}
		ks.set(KillSwitchReadOnly)
		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowedHosts:    []string{hostOfURL(t, srv.URL)},
			AllowPrivateNet: true,
			KillSwitch:      ks,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}
		if _, err := exec.UploadAsset(ctx, principal, "mall.product_image_oss", UploadInput{
			Filename: "a.png",
			Data:     samplePNGBytes(),
		}, nil); err == nil {
			t.Fatalf("expected KillSwitchReadOnly to block post_policy upload")
		}
		if hits.Load() != 0 {
			t.Fatalf("expected 0 HTTP hits under KillSwitchReadOnly, got %d", hits.Load())
		}
	})
}

func TestUploadMultipartAndPresignedPut(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "up1", SessionID: "s1"}

	t.Run("multipart_proxy_uploads_with_platform_auth_and_envelope", func(t *testing.T) {
		var gotAuth string
		var gotBizType string
		var gotFile []byte
		var gotFilename string

		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/admin/files/upload" {
				http.NotFound(w, r)
				return
			}
			gotAuth = r.Header.Get("Authorization")
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				t.Errorf("ParseMultipartForm failed: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			gotBizType = r.FormValue("bizType")
			f, fh, err := r.FormFile("uploadFile")
			if err != nil {
				t.Errorf("FormFile failed: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer f.Close()
			gotFilename = fh.Filename
			gotFile, _ = io.ReadAll(f)

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"fileUrl": "https://cdn.example.com/uploads/item.jpg",
				},
			})
		}))
		defer apiSrv.Close()

		pack := cloneKpMallPack(t)
		pack.Requests = append(pack.Requests, bizpack.Request{
			APIVersion: bizpack.APIVersionV02,
			Kind:       bizpack.KindRequest,
			ID:         "mall.file.upload",
			Effect:     "write",
			Method:     "POST",
			Path:       "/admin/files/upload",
		})
		pack.UploadChannels = append(pack.UploadChannels, bizpack.UploadChannel{
			APIVersion:    bizpack.APIVersionV02,
			Kind:          bizpack.KindUploadChannel,
			ID:            "mall.product_image_proxy",
			Style:         "multipart_proxy",
			UploadRequest: "mall.file.upload",
			Accept:        []string{"image/jpeg", "image/png"},
			MaxMB:         5,
			FormFields: map[string]string{
				"bizType": "'product'",
			},
			FileField:     "uploadFile",
			ObjectURLExpr: "data.fileUrl",
		})

		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowPrivateNet: true,
			Tokens:          &staticTokenProvider{token: "biz-proxy-token"},
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		jpeg := sampleJPEGBytes()
		asset, err := exec.UploadAsset(ctx, principal, "mall.product_image_proxy", UploadInput{
			Filename: "photo.jpg",
			Data:     jpeg,
		}, nil)
		if err != nil {
			t.Fatalf("multipart_proxy UploadAsset failed: %v", err)
		}
		if gotAuth != "Bearer biz-proxy-token" {
			t.Fatalf("multipart_proxy expected platform Bearer token, got %q", gotAuth)
		}
		if gotBizType != "product" {
			t.Fatalf("bizType = %q, want product", gotBizType)
		}
		if gotFilename != "photo.jpg" {
			t.Fatalf("filename = %q, want photo.jpg", gotFilename)
		}
		if !bytes.Equal(gotFile, jpeg) {
			t.Fatalf("multipart_proxy file bytes mismatch")
		}
		if asset.ObjectURL != "https://cdn.example.com/uploads/item.jpg" {
			t.Fatalf("ObjectURL = %q", asset.ObjectURL)
		}
		if asset.MIMEType != "image/jpeg" || asset.SizeBytes != int64(len(jpeg)) {
			t.Fatalf("unexpected asset metadata: %+v", asset)
		}
	})

	t.Run("presigned_put_strips_bearer_handles_200_empty_and_scrubs_transport_err", func(t *testing.T) {
		var gotAuth string
		var gotACL string
		var gotCT string
		var gotBody []byte
		var redirectMode atomic.Bool

		ossSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if redirectMode.Load() {
				http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
				return
			}
			if r.Method != http.MethodPut {
				t.Errorf("presigned_put expected PUT, got %s", r.Method)
			}
			gotAuth = r.Header.Get("Authorization")
			gotACL = r.Header.Get("X-Amz-Acl")
			gotCT = r.Header.Get("Content-Type")
			gotBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK) // empty 200 response
		}))
		defer ossSrv.Close()

		signedPutURL := ossSrv.URL + "/put/obj1.webp?X-Amz-Signature=PUT_SECRET_TOKEN_777"
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/admin/oss/presign-put" {
				http.NotFound(w, r)
				return
			}
			if r.Header.Get("Authorization") != "Bearer biz-platform-secret" {
				t.Errorf("presign API missing platform bearer")
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"upload_url": signedPutURL,
					"object_url": "https://cdn.example.com/put/obj1.webp",
				},
			})
		}))
		defer apiSrv.Close()

		pack := cloneKpMallPack(t)
		pack.Requests = append(pack.Requests, bizpack.Request{
			APIVersion: bizpack.APIVersionV02,
			Kind:       bizpack.KindRequest,
			ID:         "mall.oss.presign_put",
			Effect:     "read",
			Method:     "GET",
			Path:       "/admin/oss/presign-put",
		})
		pack.UploadChannels = append(pack.UploadChannels, bizpack.UploadChannel{
			APIVersion:     bizpack.APIVersionV02,
			Kind:           bizpack.KindUploadChannel,
			ID:             "mall.product_image_put",
			Style:          "presigned_put",
			PresignRequest: "mall.oss.presign_put",
			Accept:         []string{"image/webp"},
			MaxMB:          5,
			UploadURLExpr:  "data.upload_url",
			Headers: map[string]string{
				"X-Amz-Acl": "'public-read'",
			},
			ObjectURLExpr: "data.object_url",
		})

		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowedHosts:    []string{hostOfURL(t, ossSrv.URL)},
			AllowPrivateNet: true,
			Tokens:          &staticTokenProvider{token: "biz-platform-secret"},
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		webp := sampleWebPBytes()
		asset, err := exec.UploadAsset(ctx, principal, "mall.product_image_put", UploadInput{
			Filename: "banner.webp",
			Data:     webp,
		}, nil)
		if err != nil {
			t.Fatalf("presigned_put UploadAsset failed: %v", err)
		}
		if gotAuth != "" {
			t.Fatalf("presigned_put MUST strip Authorization header, got %q", gotAuth)
		}
		if gotACL != "public-read" {
			t.Fatalf("X-Amz-Acl = %q, want public-read", gotACL)
		}
		if gotCT != "image/webp" {
			t.Fatalf("Content-Type = %q, want image/webp", gotCT)
		}
		if !bytes.Equal(gotBody, webp) {
			t.Fatalf("presigned_put body mismatch")
		}
		if asset.ObjectURL != "https://cdn.example.com/put/obj1.webp" {
			t.Fatalf("ObjectURL = %q", asset.ObjectURL)
		}
		if strings.Contains(asset.ObjectURL, "PUT_SECRET_TOKEN_777") {
			t.Fatalf("ObjectURL leaked presign signature: %q", asset.ObjectURL)
		}

		// When OSS redirects (transport error), upload_url MUST NOT appear in returned error.
		redirectMode.Store(true)
		_, err = exec.UploadAsset(ctx, principal, "mall.product_image_put", UploadInput{
			Filename: "banner.webp",
			Data:     webp,
		}, nil)
		if err == nil {
			t.Fatalf("expected redirect error from OSS")
		}
		if strings.Contains(err.Error(), "PUT_SECRET_TOKEN_777") || strings.Contains(err.Error(), signedPutURL) {
			t.Fatalf("transport error leaked presigned upload_url: %v", err)
		}

		// Misconfigured object_url_expr exposing presigned upload_url must be rejected.
		redirectMode.Store(false)
		for i := range pack.UploadChannels {
			if pack.UploadChannels[i].ID == "mall.product_image_put" {
				pack.UploadChannels[i].ObjectURLExpr = "data.upload_url"
			}
		}
		if _, err := exec.UploadAsset(ctx, principal, "mall.product_image_put", UploadInput{
			Filename: "banner.webp",
			Data:     webp,
		}, nil); err == nil {
			t.Fatalf("expected object_url exposing presigned upload_url to be rejected")
		}
	})
}

func TestValueSetCacheTTLAndTenantIsolation(t *testing.T) {
	ctx := context.Background()

	t.Run("caches_within_ttl_refreshes_on_expiry_and_clones_output", func(t *testing.T) {
		var calls atomic.Int32
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/admin/tag/list" {
				http.NotFound(w, r)
				return
			}
			n := calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": []map[string]any{
						{"id": "10", "name": "爆款"},
						{"id": "20", "name": "新品"},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{"id": "10", "name": "爆款"},
					{"id": "30", "name": "清仓"},
				},
			})
		}))
		defer apiSrv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		curTime := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		nowFn := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return curTime
		}

		cache := NewValueSetCache(pack, exec, nowFn)
		p1 := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "up1"}

		opts1, err := cache.Options(ctx, p1, "mall.product_tags", nil)
		if err != nil {
			t.Fatalf("Options call 1 failed: %v", err)
		}
		if len(opts1) != 2 || opts1[0].Value != "10" || opts1[0].Label != "爆款" {
			t.Fatalf("unexpected opts1: %+v", opts1)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected 1 upstream call, got %d", calls.Load())
		}

		// Mutating caller slice must not poison cache.
		opts1[0].Label = "POISONED"

		clockMu.Lock()
		curTime = curTime.Add(30 * time.Second)
		clockMu.Unlock()

		opts2, err := cache.Options(ctx, p1, "mall.product_tags", nil)
		if err != nil {
			t.Fatalf("Options call 2 failed: %v", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected cached hit (1 upstream call), got %d", calls.Load())
		}
		if opts2[0].Label != "爆款" {
			t.Fatalf("cache was mutated by caller: got %q, want 爆款", opts2[0].Label)
		}

		// Expire TTL (cache_ttl_s is 60s).
		clockMu.Lock()
		curTime = curTime.Add(30 * time.Second)
		clockMu.Unlock()

		opts3, err := cache.Options(ctx, p1, "mall.product_tags", nil)
		if err != nil {
			t.Fatalf("Options call 3 failed: %v", err)
		}
		if calls.Load() != 2 {
			t.Fatalf("expected cache refresh (2 upstream calls), got %d", calls.Load())
		}
		if len(opts3) != 2 || opts3[1].Value != "30" || opts3[1].Label != "清仓" {
			t.Fatalf("unexpected refreshed opts3: %+v", opts3)
		}
	})

	t.Run("isolates_cache_by_tenant_and_user_and_race_safe", func(t *testing.T) {
		var calls atomic.Int32
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{"id": "1", "name": r.Header.Get("X-Shop-Id") + ":" + string(rune('A'+n-1))},
				},
			})
		}))
		defer apiSrv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		fixedNow := func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) }
		cache := NewValueSetCache(pack, exec, fixedNow)

		pT1U1 := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "up1"}
		pT2U1 := Principal{TenantID: "t2", FDEUserID: "u1", UpstreamUser: "up1"}
		pT1U2 := Principal{TenantID: "t1", FDEUserID: "u2", UpstreamUser: "up2"}

		o1, err := cache.Options(ctx, pT1U1, "mall.product_tags", map[string]any{"shop_id": "s1"})
		if err != nil {
			t.Fatalf("t1/u1 failed: %v", err)
		}
		o2, err := cache.Options(ctx, pT2U1, "mall.product_tags", map[string]any{"shop_id": "s2"})
		if err != nil {
			t.Fatalf("t2/u1 failed: %v", err)
		}
		o3, err := cache.Options(ctx, pT1U2, "mall.product_tags", map[string]any{"shop_id": "s1"})
		if err != nil {
			t.Fatalf("t1/u2 failed: %v", err)
		}
		if calls.Load() != 3 {
			t.Fatalf("expected 3 isolated upstream calls, got %d", calls.Load())
		}
		if o1[0].Label == o2[0].Label || o1[0].Label == o3[0].Label {
			t.Fatalf("expected isolated options across tenant/user, got %v / %v / %v", o1, o2, o3)
		}

		// Concurrent reads hit cache safely under -race.
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, err := cache.Options(ctx, pT1U1, "mall.product_tags", map[string]any{"shop_id": "s1"})
				if err != nil || len(got) != 1 || got[0].Label != o1[0].Label {
					t.Errorf("concurrent Options mismatch: got=%v err=%v", got, err)
				}
			}()
		}
		wg.Wait()
		if calls.Load() != 3 {
			t.Fatalf("expected concurrent cache hits without extra upstream calls, got %d", calls.Load())
		}
	})

	t.Run("enforces_load_request_effect_read", func(t *testing.T) {
		var hits atomic.Int32
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer apiSrv.Close()

		pack := cloneKpMallPack(t)
		for i := range pack.Requests {
			if pack.Requests[i].ID == "mall.tag.list_all" {
				pack.Requests[i].Effect = "write"
			}
		}
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		cache := NewValueSetCache(pack, exec, nil)
		if _, err := cache.Options(ctx, Principal{TenantID: "t1", FDEUserID: "u1"}, "mall.product_tags", nil); err == nil {
			t.Fatalf("expected non-read load_request to be rejected")
		}
		if hits.Load() != 0 {
			t.Fatalf("expected 0 upstream hits for non-read load_request, got %d", hits.Load())
		}
	})

	t.Run("supports_items_expr_extraction", func(t *testing.T) {
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"records": []map[string]any{
						{"code": "vip", "title": "VIP会员"},
						{"code": "svip", "title": "超级会员"},
					},
				},
			})
		}))
		defer apiSrv.Close()

		pack := cloneKpMallPack(t)
		pack.Requests = append(pack.Requests, bizpack.Request{
			APIVersion: bizpack.APIVersionV02,
			Kind:       bizpack.KindRequest,
			ID:         "mall.level.list",
			Effect:     "read",
			Method:     "GET",
			Path:       "/admin/level/list",
		})
		pack.ValueSets = append(pack.ValueSets, bizpack.ValueSet{
			APIVersion:  bizpack.APIVersionV02,
			Kind:        bizpack.KindValueSet,
			ID:          "mall.member_levels",
			LoadRequest: "mall.level.list",
			ItemsExpr:   "data.records",
			ValueExpr:   "item.code",
			LabelExpr:   "item.title",
			CacheTTLS:   30,
		})

		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}
		cache := NewValueSetCache(pack, exec, nil)
		opts, err := cache.Options(ctx, Principal{TenantID: "t1", FDEUserID: "u1"}, "mall.member_levels", nil)
		if err != nil {
			t.Fatalf("Options with items_expr failed: %v", err)
		}
		if len(opts) != 2 || opts[0].Value != "vip" || opts[1].Label != "超级会员" {
			t.Fatalf("unexpected items_expr options: %+v", opts)
		}
	})

	t.Run("kill_switch_disabled_blocks_warm_cache_and_policy_epoch_isolates", func(t *testing.T) {
		var calls atomic.Int32
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": []map[string]any{{"id": "1", "name": string(rune('A' + n - 1))}},
			})
		}))
		defer apiSrv.Close()

		ks := &toggleKillSwitch{}
		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         apiSrv.URL,
			AllowPrivateNet: true,
			KillSwitch:      ks,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		fixedNow := func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) }
		cache := NewValueSetCache(pack, exec, fixedNow)
		p := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "up1", PolicyEpoch: 1}

		opts, err := cache.Options(ctx, p, "mall.product_tags", nil)
		if err != nil || len(opts) != 1 || calls.Load() != 1 {
			t.Fatalf("warm load failed: opts=%v err=%v calls=%d", opts, err, calls.Load())
		}

		// ReadOnly still allows read-only value_set (and serves warm cache).
		ks.set(KillSwitchReadOnly)
		optsRO, err := cache.Options(ctx, p, "mall.product_tags", nil)
		if err != nil || len(optsRO) != 1 || calls.Load() != 1 {
			t.Fatalf("expected KillSwitchReadOnly to allow warm cache hit, got opts=%v err=%v calls=%d", optsRO, err, calls.Load())
		}

		// Disabled MUST block even a warm cache hit.
		ks.set(KillSwitchDisabled)
		if _, err := cache.Options(ctx, p, "mall.product_tags", nil); err == nil {
			t.Fatalf("expected KillSwitchDisabled to block warm value_set cache hit")
		}

		// PolicyEpoch bump isolates cache key.
		ks.set(KillSwitchNone)
		p.PolicyEpoch = 2
		optsPE2, err := cache.Options(ctx, p, "mall.product_tags", nil)
		if err != nil || calls.Load() != 2 || optsPE2[0].Label == opts[0].Label {
			t.Fatalf("expected PolicyEpoch bump to miss old cache: opts=%v err=%v calls=%d", optsPE2, err, calls.Load())
		}
	})
}

type toggleKillSwitch struct {
	mu   sync.Mutex
	mode KillSwitchMode
}

func (k *toggleKillSwitch) set(m KillSwitchMode) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.mode = m
}

func (k *toggleKillSwitch) Check(_ context.Context, _, _, _ string) KillSwitchMode {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.mode
}

