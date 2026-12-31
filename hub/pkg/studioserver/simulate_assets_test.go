package studioserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestStudioSimulateValueSetsAndUploadsOfflineAndLive(t *testing.T) {
	packDir, err := filepath.Abs(filepath.Join("..", "bizpack", "testdata", "kp-mall"))
	if err != nil {
		t.Fatalf("abs kp-mall dir: %v", err)
	}

	svc, err := NewService(Config{})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	handler := NewHandler(svc)

	// 1. Offline value-set query returns deterministic simulated items for declared value_set
	vsBody, _ := json.Marshal(SimulateValueSetRequest{
		PackDir:    packDir,
		ValueSetID: "mall.product_tags",
		Query:      "热卖",
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/studio/v2/simulate/value-sets", bytes.NewReader(vsBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("offline value-sets expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "热卖") {
		t.Fatalf("expected offline value-set response to include keyword match, got %s", rec.Body.String())
	}

	// 2. Undeclared value-set returns 404
	badVS, _ := json.Marshal(SimulateValueSetRequest{PackDir: packDir, ValueSetID: "nonexistent"})
	recBadVS := httptest.NewRecorder()
	handler.ServeHTTP(recBadVS, httptest.NewRequest(http.MethodPost, "/studio/v2/simulate/value-sets", bytes.NewReader(badVS)))
	if recBadVS.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown value_set, got %d", recBadVS.Code)
	}

	// 3. Offline upload rejects disguised HTML MIME even with .png filename
	badUpload, _ := json.Marshal(SimulateUploadRequest{
		PackDir:       packDir,
		ChannelID:     "mall.product_image_oss",
		Filename:      "evil.png",
		ContentBase64: base64.StdEncoding.EncodeToString([]byte("<html><script>alert(1)</script></html>")),
	})
	recBadUp := httptest.NewRecorder()
	handler.ServeHTTP(recBadUp, httptest.NewRequest(http.MethodPost, "/studio/v2/simulate/uploads", bytes.NewReader(badUpload)))
	if recBadUp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for rejected MIME, got %d body=%s", recBadUp.Code, recBadUp.Body.String())
	}

	// 4. Offline upload accepts valid PNG and returns safe https://sim.local URL (never data: URI)
	validPNG := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d}
	okUpload, _ := json.Marshal(SimulateUploadRequest{
		PackDir:       packDir,
		ChannelID:     "mall.product_image_oss",
		Filename:      "hero.png",
		ContentBase64: base64.StdEncoding.EncodeToString(validPNG),
	})
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, httptest.NewRequest(http.MethodPost, "/studio/v2/simulate/uploads", bytes.NewReader(okUpload)))
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid offline PNG upload, got %d body=%s", recOK.Code, recOK.Body.String())
	}
	if !strings.Contains(recOK.Body.String(), "https://sim.local/assets/mall.product_image_oss/") || strings.Contains(recOK.Body.String(), "data:") {
		t.Fatalf("expected safe https://sim.local URL without data: URI, got %s", recOK.Body.String())
	}

	// 5. Live upstream value-set query against local test server
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/admin/tag/list" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{"id": "t_live_1", "name": "Live Seasonal Tag"},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	liveVS, _ := json.Marshal(SimulateValueSetRequest{
		PackDir:    packDir,
		BaseURL:    upstream.URL,
		ValueSetID: "mall.product_tags",
	})
	liveReq := httptest.NewRequest(http.MethodPost, "/studio/v2/simulate/value-sets", bytes.NewReader(liveVS))
	liveReq.Header.Set(HeaderLocalToken, "local-dev-token")
	recLive := httptest.NewRecorder()
	handler.ServeHTTP(recLive, liveReq)
	if recLive.Code != http.StatusOK || !strings.Contains(recLive.Body.String(), "Live Seasonal Tag") {
		t.Fatalf("expected live upstream tag result, got %d body=%s", recLive.Code, recLive.Body.String())
	}
}
