package asset_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/asset"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

func newAssetTestDownstreamAuth(secrets map[string]string) auth.DownstreamAuthProvider {
	return auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{
		Secrets: auth.NewStaticSecretResolver(secrets),
	})
}

func testPrincipal(sub string) *auth.Principal {
	return &auth.Principal{
		Sub:       sub,
		ClientID:  "mcp-client",
		TrustTier: "INTERNAL",
		SiteID:    "S001",
		RawToken:  "inbound-mcp-token-never-passthrough",
	}
}

func makeJPEGPayload(size int) []byte {
	buf := make([]byte, size)
	// Valid JPEG SOI + JFIF header bytes so MIME sniffing identifies image/jpeg.
	header := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
	copy(buf, header)
	if size > len(header) {
		_, _ = rand.Read(buf[len(header):])
	}
	return buf
}

func TestAssetService_R1DirectToOSSPresignAndConfirm(t *testing.T) {
	var ossBytesReceived int64
	var presignSawAuthHeader string
	var presignSawHubSig string
	var presignReqBody map[string]any

	// Mock business OSS PUT target
	ossSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Content-Type") != "image/jpeg" {
			http.Error(w, "wrong content-type", http.StatusBadRequest)
			return
		}
		n, _ := io.Copy(io.Discard, r.Body)
		atomic.AddInt64(&ossBytesReceived, n)
		w.WriteHeader(http.StatusOK)
	}))
	defer ossSrv.Close()

	// Mock legacy business presign API (issues presigned PUT URL for ossSrv)
	bizSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		presignSawAuthHeader = r.Header.Get("Authorization")
		presignSawHubSig = r.Header.Get(auth.HeaderHubSig)
		_ = json.NewDecoder(r.Body).Decode(&presignReqBody)

		objKey, _ := presignReqBody["object_key"].(string)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"provider":           "aliyun-oss",
			"bucket":             "mall-staging-bucket",
			"object_key":         objKey,
			"upload_url":         ossSrv.URL + "/" + objKey + "?sig=presigned",
			"method":             "PUT",
			"expires_in_seconds": 600, // intentionally > 5m to verify Hub clamps to <= 5m
			"headers": map[string]string{
				"Content-Type": "image/jpeg",
			},
		})
	}))
	defer bizSrv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "mall-listing", Namespace: "mall", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"mall_oss": {
				ID:       "mall_oss",
				Env:      pack.EnvDev,
				BaseURL:  bizSrv.URL,
				AuthMode: pack.AuthModeHubSignedHeader,
				Endpoints: map[string]pack.EndpointSpec{
					"presign_upload": {ID: "presign_upload", Method: "POST", Path: "/oss/presign", Kind: pack.EndpointKindQuery},
				},
			},
		},
		AssetPolicies: map[string]pack.AssetPolicy{
			"product_image": {
				ID:                "product_image",
				Mode:              pack.AssetModeR1DirectOSS,
				ConnectorID:       "mall_oss",
				PresignEndpointID: "presign_upload",
				StagingPrefix:     "staging",
				AllowedMIMEs:      []string{"image/jpeg", "image/png"},
				MaxSizeBytes:      5 * 1024 * 1024,
				MaxCount:          1,
				TTLSeconds:        3600,
			},
		},
	}

	now := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	svc := asset.NewService(asset.ServiceConfig{
		HTTPClient:     bizSrv.Client(),
		DownstreamAuth: newAssetTestDownstreamAuth(map[string]string{"mall_oss": "oss-hmac-secret"}),
		Now:            func() time.Time { return now },
	})

	alice := testPrincipal("alice")
	bob := testPrincipal("bob")

	// Reject disallowed MIME
	_, err := svc.PresignR1(context.Background(), p, asset.PresignRequest{
		PolicyID:    "product_image",
		WorkspaceID: "ws-100",
		MIME:        "application/x-sh",
		SizeBytes:   100,
	}, alice)
	if !errors.Is(err, asset.ErrDisallowedMIME) {
		t.Fatalf("expected ErrDisallowedMIME, got %v", err)
	}

	// Valid presign
	resp, err := svc.PresignR1(context.Background(), p, asset.PresignRequest{
		PolicyID:    "product_image",
		WorkspaceID: "ws-100",
		FileName:    "hero.jpg",
		MIME:        "image/jpeg",
		SizeBytes:   1024,
	}, alice)
	if err != nil {
		t.Fatalf("PresignR1 failed: %v", err)
	}
	if resp.Mode != string(pack.AssetModeR1DirectOSS) {
		t.Fatalf("expected mode r1_direct_oss, got %s", resp.Mode)
	}
	if !strings.HasPrefix(resp.ObjectKey, "staging/mall/ws-100/") {
		t.Fatalf("expected object_key under staging/mall/ws-100/, got %s", resp.ObjectKey)
	}
	if resp.ExpiresAt.Sub(now) > asset.MaxPresignTTL {
		t.Fatalf("expected presign expiry <= 5m, got %s", resp.ExpiresAt.Sub(now))
	}
	if resp.Headers["Content-Type"] != "image/jpeg" {
		t.Fatalf("expected Content-Type header locked to image/jpeg, got %v", resp.Headers)
	}
	if strings.Contains(presignSawAuthHeader, "inbound-mcp-token") {
		t.Fatalf("inbound MCP bearer token leaked to business presign API!")
	}
	if !strings.HasPrefix(presignSawHubSig, "sha256=") {
		t.Fatalf("expected hub_signed_header signature on presign call, got %q", presignSawHubSig)
	}

	// MaxCount=1 blocks second presign in same workspace
	_, err = svc.PresignR1(context.Background(), p, asset.PresignRequest{
		PolicyID:    "product_image",
		WorkspaceID: "ws-100",
		MIME:        "image/jpeg",
		SizeBytes:   512,
	}, alice)
	if !errors.Is(err, asset.ErrAssetCountExceeded) {
		t.Fatalf("expected ErrAssetCountExceeded, got %v", err)
	}

	// Client uploads directly to business OSS (bytes NEVER touch Hub)
	payload := makeJPEGPayload(1024)
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	putReq, _ := http.NewRequest(resp.Method, resp.UploadURL, bytes.NewReader(payload))
	for k, v := range resp.Headers {
		putReq.Header.Set(k, v)
	}
	putResp, err := ossSrv.Client().Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("direct OSS PUT failed: err=%v resp=%v", err, putResp)
	}
	_ = putResp.Body.Close()
	if atomic.LoadInt64(&ossBytesReceived) != 1024 {
		t.Fatalf("expected 1024 bytes uploaded directly to OSS, got %d", atomic.LoadInt64(&ossBytesReceived))
	}

	// Unrelated user cannot confirm Alice's asset
	if _, err := svc.ConfirmR1(context.Background(), resp.AssetID, sumHex, 1024, bob); !errors.Is(err, asset.ErrForbiddenAssetOwner) {
		t.Fatalf("expected ErrForbiddenAssetOwner for bob, got %v", err)
	}

	// Alice confirms R1 AssetRef
	ref, err := svc.ConfirmR1(context.Background(), resp.AssetID, sumHex, 1024, alice)
	if err != nil {
		t.Fatalf("ConfirmR1 failed: %v", err)
	}
	if !ref.Confirmed || ref.SHA256 != sumHex || ref.SizeBytes != 1024 || ref.OwnerID != "alice" || ref.Namespace != "mall" {
		t.Fatalf("unexpected confirmed AssetRef: %+v", ref)
	}
}

func TestAssetService_R2StagingUploadEnforcesMIMEAndSizeLimits(t *testing.T) {
	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-replenish", Namespace: "store", Version: "1.0.0"},
		AssetPolicies: map[string]pack.AssetPolicy{
			"damage_photo": {
				ID:           "damage_photo",
				Mode:         pack.AssetModeR2HubStaging,
				AllowedMIMEs: []string{"image/jpeg", "image/png"},
				MaxSizeBytes: 2048,
				MaxCount:     2,
				TTLSeconds:   1800,
			},
		},
	}

	now := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	svc := asset.NewService(asset.ServiceConfig{
		Now: func() time.Time { return now },
	})
	alice := testPrincipal("alice")

	// 1. Disallowed MIME
	_, err := svc.UploadR2(context.Background(), p, asset.UploadR2Request{
		PolicyID:    "damage_photo",
		WorkspaceID: "ws-200",
		MIME:        "application/x-sh",
	}, bytes.NewReader([]byte("#!/bin/sh\nrm -rf /")), alice)
	if !errors.Is(err, asset.ErrDisallowedMIME) {
		t.Fatalf("expected ErrDisallowedMIME, got %v", err)
	}

	// 2. Spoofed shell script claiming image/jpeg
	_, err = svc.UploadR2(context.Background(), p, asset.UploadR2Request{
		PolicyID:    "damage_photo",
		WorkspaceID: "ws-200",
		MIME:        "image/jpeg",
	}, bytes.NewReader([]byte("#!/bin/sh\necho pwned")), alice)
	if !errors.Is(err, asset.ErrDisallowedMIME) {
		t.Fatalf("expected ErrDisallowedMIME for spoofed script, got %v", err)
	}

	// 3. Oversized payload (> 2048 bytes) rejected via io.LimitReader hard cap
	bigPayload := makeJPEGPayload(4096)
	_, err = svc.UploadR2(context.Background(), p, asset.UploadR2Request{
		PolicyID:    "damage_photo",
		WorkspaceID: "ws-200",
		MIME:        "image/jpeg",
	}, bytes.NewReader(bigPayload), alice)
	if !errors.Is(err, asset.ErrAssetTooLarge) {
		t.Fatalf("expected ErrAssetTooLarge, got %v", err)
	}

	// 4. Valid JPEG stored under staging/<namespace>/<workspaceID>/<assetID> with DLM TTL
	validPayload := makeJPEGPayload(1024)
	wantHash := sha256.Sum256(validPayload)
	ref, err := svc.UploadR2(context.Background(), p, asset.UploadR2Request{
		PolicyID:    "damage_photo",
		WorkspaceID: "ws-200",
		FileName:    "expiry.jpg",
		MIME:        "image/jpeg",
	}, bytes.NewReader(validPayload), alice)
	if err != nil {
		t.Fatalf("UploadR2 failed: %v", err)
	}
	wantPrefix := "staging/store/ws-200/"
	if !strings.HasPrefix(ref.ObjectKey, wantPrefix) {
		t.Fatalf("expected object key prefix %q, got %q", wantPrefix, ref.ObjectKey)
	}
	if ref.SHA256 != hex.EncodeToString(wantHash[:]) {
		t.Fatalf("SHA-256 mismatch: got %s", ref.SHA256)
	}
	if ref.SizeBytes != 1024 || ref.OwnerID != "alice" || ref.Namespace != "store" {
		t.Fatalf("unexpected AssetRef fields: %+v", ref)
	}
	if !ref.ExpiresAt.Equal(now.Add(1800 * time.Second)) {
		t.Fatalf("expected DLM TTL ExpiresAt=%v, got %v", now.Add(1800*time.Second), ref.ExpiresAt)
	}
}

func TestAssetService_PreviewURLRequiresOwnerOrApproverAndExpiresWithin60s(t *testing.T) {
	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-replenish", Namespace: "store", Version: "1.0.0"},
		AssetPolicies: map[string]pack.AssetPolicy{
			"damage_photo": {
				ID:           "damage_photo",
				Mode:         pack.AssetModeR2HubStaging,
				AllowedMIMEs: []string{"image/jpeg"},
				MaxSizeBytes: 10 * 1024,
				TTLSeconds:   3600,
			},
		},
	}

	now := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	blobStore := asset.NewInMemoryBlobStore("https://hub.internal", "preview-hmac-secret", func() time.Time { return now })
	svc := asset.NewService(asset.ServiceConfig{
		BlobStore:  blobStore,
		Now:        func() time.Time { return now },
		PreviewTTL: 5 * time.Minute, // intentionally > 60s; service MUST clamp to <= 60s
	})

	alice := testPrincipal("alice")
	bob := testPrincipal("bob")
	approver := testPrincipal("finance-approver")

	ref, err := svc.UploadR2(context.Background(), p, asset.UploadR2Request{
		PolicyID:    "damage_photo",
		WorkspaceID: "ws-300",
		MIME:        "image/jpeg",
	}, bytes.NewReader(makeJPEGPayload(512)), alice)
	if err != nil {
		t.Fatalf("UploadR2 failed: %v", err)
	}

	// Owner receives <= 60s signed URL
	previewURL, err := svc.GetPreviewURL(context.Background(), ref.AssetID, alice)
	if err != nil {
		t.Fatalf("GetPreviewURL for owner failed: %v", err)
	}
	parsed, err := url.Parse(previewURL)
	if err != nil {
		t.Fatalf("invalid preview URL %q: %v", previewURL, err)
	}
	expUnix, err := strconv.ParseInt(parsed.Query().Get("exp"), 10, 64)
	if err != nil {
		t.Fatalf("missing/invalid exp query param in %q", previewURL)
	}
	ttlSec := expUnix - now.Unix()
	if ttlSec <= 0 || ttlSec > 60 {
		t.Fatalf("expected preview URL expiry within (0, 60] seconds, got %ds", ttlSec)
	}
	if !blobStore.VerifyPreviewSignature(ref.ObjectKey, expUnix, parsed.Query().Get("sig")) {
		t.Fatalf("preview URL signature failed verification")
	}

	// Unrelated User B MUST get ErrForbiddenAssetOwner (403)
	if _, err := svc.GetPreviewURL(context.Background(), ref.AssetID, bob); !errors.Is(err, asset.ErrForbiddenAssetOwner) {
		t.Fatalf("expected ErrForbiddenAssetOwner for unrelated user, got %v", err)
	}

	// Explicit authorized approver receives valid <= 60s preview URL
	if err := svc.GrantPreviewAccess(context.Background(), ref.AssetID, approver.Sub); err != nil {
		t.Fatalf("GrantPreviewAccess failed: %v", err)
	}
	if _, err := svc.GetPreviewURL(context.Background(), ref.AssetID, approver); err != nil {
		t.Fatalf("expected authorized approver to get preview URL, got %v", err)
	}
}

func TestAssetService_R2StreamForwardMultipartUsesPipe(t *testing.T) {
	var gotFieldName string
	var gotPartSHA256 string
	var gotCustomHeader string
	var gotSize int64

	legacyJavaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCustomHeader = r.Header.Get("X-Legacy-Auth")
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, "not multipart: "+err.Error(), http.StatusBadRequest)
			return
		}
		part, err := mr.NextPart()
		if err != nil {
			http.Error(w, "missing part: "+err.Error(), http.StatusBadRequest)
			return
		}
		defer part.Close()
		gotFieldName = part.FormName()
		h := sha256.New()
		n, err := io.Copy(h, part)
		if err != nil {
			http.Error(w, "read failed: "+err.Error(), http.StatusInternalServerError)
			return
		}
		gotSize = n
		gotPartSHA256 = hex.EncodeToString(h.Sum(nil))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"uploaded":true}`))
	}))
	defer legacyJavaSrv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "store-replenish", Namespace: "store", Version: "1.0.0"},
		AssetPolicies: map[string]pack.AssetPolicy{
			"damage_photo": {
				ID:           "damage_photo",
				Mode:         pack.AssetModeR2HubStaging,
				AllowedMIMEs: []string{"image/jpeg"},
				MaxSizeBytes: 512 * 1024,
				TTLSeconds:   3600,
			},
		},
	}

	svc := asset.NewService(asset.ServiceConfig{HTTPClient: legacyJavaSrv.Client()})
	payload := makeJPEGPayload(256 * 1024)
	wantHash := sha256.Sum256(payload)
	wantHex := hex.EncodeToString(wantHash[:])

	ref, err := svc.UploadR2(context.Background(), p, asset.UploadR2Request{
		PolicyID:    "damage_photo",
		WorkspaceID: "ws-400",
		FileName:    "evidence.jpg",
		MIME:        "image/jpeg",
	}, bytes.NewReader(payload), testPrincipal("alice"))
	if err != nil {
		t.Fatalf("UploadR2 failed: %v", err)
	}

	resp, err := svc.StreamForwardMultipart(
		context.Background(),
		ref.AssetID,
		legacyJavaSrv.URL+"/legacy/upload",
		"evidence_file",
		func(req *http.Request) error {
			req.Header.Set("X-Legacy-Auth", "signed-ok")
			return nil
		},
	)
	if err != nil {
		t.Fatalf("StreamForwardMultipart failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from legacy Java server, got %d", resp.StatusCode)
	}
	if gotFieldName != "evidence_file" {
		t.Fatalf("expected multipart field evidence_file, got %q", gotFieldName)
	}
	if gotCustomHeader != "signed-ok" {
		t.Fatalf("expected mutator header signed-ok, got %q", gotCustomHeader)
	}
	if gotSize != int64(len(payload)) || gotPartSHA256 != wantHex {
		t.Fatalf("streamed multipart bytes mismatch: size=%d want=%d sha=%s want=%s", gotSize, len(payload), gotPartSHA256, wantHex)
	}
}

func TestAssetService_HTTPHandlerEndpoints(t *testing.T) {
	bizSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"upload_url": "https://oss.example.com/" + req["object_key"].(string),
			"method":     "PUT",
			"object_key": req["object_key"],
		})
	}))
	defer bizSrv.Close()

	p := &pack.Pack{
		Manifest: pack.Manifest{ID: "demo-pack", Namespace: "demo", Version: "1.0.0"},
		Connectors: map[string]pack.Connector{
			"oss": {
				ID:       "oss",
				Env:      pack.EnvDev,
				BaseURL:  bizSrv.URL,
				AuthMode: pack.AuthModeServiceAccount,
				Endpoints: map[string]pack.EndpointSpec{
					"presign": {ID: "presign", Method: "POST", Path: "/presign", Kind: pack.EndpointKindQuery},
				},
			},
		},
		AssetPolicies: map[string]pack.AssetPolicy{
			"r1_img": {
				ID:                "r1_img",
				Mode:              pack.AssetModeR1DirectOSS,
				ConnectorID:       "oss",
				PresignEndpointID: "presign",
				AllowedMIMEs:      []string{"image/jpeg"},
				MaxSizeBytes:      4096,
			},
			"r2_img": {
				ID:           "r2_img",
				Mode:         pack.AssetModeR2HubStaging,
				AllowedMIMEs: []string{"image/jpeg"},
				MaxSizeBytes: 2048,
			},
		},
	}

	svc := asset.NewService(asset.ServiceConfig{
		HTTPClient:     bizSrv.Client(),
		DownstreamAuth: newAssetTestDownstreamAuth(map[string]string{"oss": "svc-secret"}),
		PackResolver: func(_ context.Context, packID string) (*pack.Pack, error) {
			if packID == "demo-pack" {
				return p, nil
			}
			return nil, errors.New("pack not found")
		},
		PrincipalResolver: func(r *http.Request) (*auth.Principal, error) {
			u := r.Header.Get("X-Test-User")
			if u == "" {
				return nil, auth.ErrMissingToken
			}
			return testPrincipal(u), nil
		},
	})

	apiSrv := httptest.NewServer(svc.Handler())
	defer apiSrv.Close()

	// 1. POST /api/v1/assets/presign
	presignBody := `{"pack_id":"demo-pack","policy_id":"r1_img","workspace_id":"ws-1","mime":"image/jpeg","size_bytes":512}`
	req, _ := http.NewRequest(http.MethodPost, apiSrv.URL+"/api/v1/assets/presign", strings.NewReader(presignBody))
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Content-Type", "application/json")
	resp, err := apiSrv.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("presign HTTP failed: err=%v status=%v", err, resp)
	}
	var presignOut asset.PresignResponse
	_ = json.NewDecoder(resp.Body).Decode(&presignOut)
	_ = resp.Body.Close()

	// 2. POST /api/v1/assets/confirm
	confirmBody := `{"asset_id":"` + presignOut.AssetID + `","sha256":"abc123","size_bytes":512}`
	req, _ = http.NewRequest(http.MethodPost, apiSrv.URL+"/api/v1/assets/confirm", strings.NewReader(confirmBody))
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Content-Type", "application/json")
	resp, err = apiSrv.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("confirm HTTP failed: err=%v status=%v", err, resp)
	}
	_ = resp.Body.Close()

	// 3. POST /api/v1/assets/upload (multipart R2)
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("pack_id", "demo-pack")
	_ = mw.WriteField("policy_id", "r2_img")
	_ = mw.WriteField("workspace_id", "ws-1")
	_ = mw.WriteField("mime", "image/jpeg")
	fw, _ := mw.CreateFormFile("file", "photo.jpg")
	_, _ = fw.Write(makeJPEGPayload(512))
	_ = mw.Close()

	req, _ = http.NewRequest(http.MethodPost, apiSrv.URL+"/api/v1/assets/upload", &mpBuf)
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err = apiSrv.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("upload HTTP failed: err=%v status=%v", err, resp)
	}
	var uploaded asset.AssetRef
	_ = json.NewDecoder(resp.Body).Decode(&uploaded)
	_ = resp.Body.Close()

	// 4. GET /api/v1/assets/{id}/preview — 200 for owner, 403 for Bob, 401 for anonymous
	req, _ = http.NewRequest(http.MethodGet, apiSrv.URL+"/api/v1/assets/"+uploaded.AssetID+"/preview", nil)
	req.Header.Set("X-Test-User", "alice")
	resp, err = apiSrv.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("owner preview HTTP failed: err=%v status=%v", err, resp)
	}
	_ = resp.Body.Close()

	req, _ = http.NewRequest(http.MethodGet, apiSrv.URL+"/api/v1/assets/"+uploaded.AssetID+"/preview", nil)
	req.Header.Set("X-Test-User", "bob")
	resp, err = apiSrv.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bob preview, got err=%v status=%v", err, resp)
	}
	_ = resp.Body.Close()

	req, _ = http.NewRequest(http.MethodGet, apiSrv.URL+"/api/v1/assets/"+uploaded.AssetID+"/preview", nil)
	resp, err = apiSrv.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated preview, got err=%v status=%v", err, resp)
	}
	_ = resp.Body.Close()

	// 5. POST /api/v1/assets/upload oversized payload returns 413
	req, _ = http.NewRequest(http.MethodPost, apiSrv.URL+"/api/v1/assets/upload?pack_id=demo-pack&policy_id=r2_img&workspace_id=ws-1", bytes.NewReader(makeJPEGPayload(4096)))
	req.Header.Set("X-Test-User", "alice")
	req.Header.Set("Content-Type", "image/jpeg")
	resp, err = apiSrv.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized upload, got err=%v status=%v", err, resp)
	}
	_ = resp.Body.Close()
}
