package multimodal

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPreprocessor_VoiceASR_EndToEndWithHTTPMocks(t *testing.T) {
	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cgi-bin/media/get" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("access_token") != "wecom-tok-1" || r.URL.Query().Get("media_id") != "voice-media-1" {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "audio/amr")
		w.Header().Set("Content-Disposition", `attachment; filename="voice01.amr"`)
		_, _ = w.Write([]byte("FAKE-AMR-AUDIO-BYTES"))
	}))
	defer wecomSrv.Close()

	asrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if string(body) != "FAKE-AMR-AUDIO-BYTES" {
			t.Errorf("unexpected audio bytes: %q", string(body))
		}
		if r.Header.Get("Authorization") != "Bearer asr-key" {
			t.Errorf("missing ASR auth header")
		}
		_ = json.NewEncoder(w).Encode(ASRResult{
			Transcript: "帮我查一下上海一号店临期牛奶库存并申请85折",
			Language:   "zh-CN",
			Confidence: 0.96,
		})
	}))
	defer asrSrv.Close()

	fetcher := NewWeComMediaFetcher(wecomSrv.URL, func(ctx context.Context) (string, error) {
		return "wecom-tok-1", nil
	}, wecomSrv.Client())
	asr := &HTTPASRProvider{Endpoint: asrSrv.URL, APIKey: "asr-key", HTTPClient: asrSrv.Client()}

	prep := NewPreprocessor(fetcher, asr, nil, nil)
	res, err := prep.ProcessVoice(context.Background(), VoiceRequest{
		MediaID: "voice-media-1",
		TraceID: "trace-voice-001",
	})
	if err != nil {
		t.Fatalf("ProcessVoice failed: %v", err)
	}
	if res.Kind != "voice" || !strings.Contains(res.Text, "临期牛奶库存") {
		t.Fatalf("unexpected ASR result: %+v", res)
	}
	if res.StructuredFields["language"] != "zh-CN" {
		t.Fatalf("expected zh-CN language metadata, got %+v", res.StructuredFields)
	}
}

func TestPreprocessor_ImageOCRBarcodeAndR2EvidenceUpload(t *testing.T) {
	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Content-Disposition", `attachment; filename="near_expiry.jpg"`)
		_, _ = w.Write([]byte("\xff\xd8\xff\xe0FAKE-JPEG-PHOTO-DATA"))
	}))
	defer wecomSrv.Close()

	visionSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(VisionResult{
			OCRText: "鲜牛奶 250ml 生产日期 2026-12-20 效期至 2026-12-29",
			Fields: map[string]string{
				"sku_name":    "鲜牛奶 250ml",
				"expiry_date": "2026-12-29",
				"batch_no":    "B20261220",
			},
			Barcodes: []Barcode{
				{Format: "EAN_13", Value: "6901234567892"},
			},
		})
	}))
	defer visionSrv.Close()

	var capturedAuth, capturedTrace, capturedNamespace, capturedWorkspace, capturedMediaID string
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/assets/upload" {
			http.NotFound(w, r)
			return
		}
		capturedAuth = r.Header.Get("Authorization")
		capturedTrace = r.Header.Get("X-Hub-Trace-Id")

		if err := r.ParseMultipartForm(4 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		capturedNamespace = r.FormValue("namespace")
		capturedWorkspace = r.FormValue("workspace_id")
		capturedMediaID = r.FormValue("source_media_id")

		file, hdr, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "missing file", http.StatusBadRequest)
			return
		}
		defer file.Close()
		raw, _ := io.ReadAll(file)
		if !strings.Contains(string(raw), "FAKE-JPEG-PHOTO-DATA") {
			http.Error(w, "corrupted file", http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(AssetRef{
			AssetID:     "ast_r2_9981",
			Mode:        "r2_hub_staging",
			Bucket:      "fde-hub-staging",
			ObjectKey:   "staging/" + capturedNamespace + "/" + capturedWorkspace + "/ast_r2_9981",
			MIME:        hdr.Header.Get("Content-Type"),
			SizeBytes:   int64(len(raw)),
			WorkspaceID: capturedWorkspace,
			Namespace:   capturedNamespace,
			OwnerID:     "store_mgr_01",
			ExpiresAt:   time.Now().Add(24 * time.Hour).UTC(),
		})
	}))
	defer hubSrv.Close()

	fetcher := NewWeComMediaFetcher(wecomSrv.URL, func(ctx context.Context) (string, error) {
		return "wecom-tok-2", nil
	}, wecomSrv.Client())
	vision := &HTTPVisionExtractor{Endpoint: visionSrv.URL, HTTPClient: visionSrv.Client()}
	uploader := NewHubR2Uploader(hubSrv.URL, hubSrv.Client())

	prep := NewPreprocessor(fetcher, nil, vision, uploader)
	res, err := prep.ProcessImage(context.Background(), ImageRequest{
		MediaID:          "wecom-photo-777",
		TraceID:          "trace-img-777",
		UploadEvidenceR2: true,
		HubToken:         "hub-jwt-stage-only",
		Namespace:        "store-replenish",
		WorkspaceID:      "ws_001",
		PolicyID:         "damage_evidence_r2",
	})
	if err != nil {
		t.Fatalf("ProcessImage failed: %v", err)
	}

	if capturedAuth != "Bearer hub-jwt-stage-only" {
		t.Fatalf("unexpected Hub auth header: %q", capturedAuth)
	}
	if capturedTrace != "trace-img-777" {
		t.Fatalf("expected X-Hub-Trace-Id propagated, got %q", capturedTrace)
	}
	if capturedNamespace != "store-replenish" || capturedWorkspace != "ws_001" || capturedMediaID != "wecom-photo-777" {
		t.Fatalf("unexpected upload form metadata: ns=%q ws=%q media=%q", capturedNamespace, capturedWorkspace, capturedMediaID)
	}
	if res.EvidenceAsset == nil || res.EvidenceAsset.AssetID != "ast_r2_9981" || res.EvidenceAsset.Mode != "r2_hub_staging" {
		t.Fatalf("expected durable R2 AssetRef, got %+v", res.EvidenceAsset)
	}
	if len(res.Barcodes) != 1 || res.Barcodes[0].Value != "6901234567892" {
		t.Fatalf("expected EAN_13 barcode, got %+v", res.Barcodes)
	}
	if res.StructuredFields["expiry_date"] != "2026-12-29" {
		t.Fatalf("expected structured OCR fields, got %+v", res.StructuredFields)
	}
}

type stubMediaFetcher struct {
	payload *MediaPayload
}

func (s stubMediaFetcher) FetchMedia(ctx context.Context, mediaID string) (*MediaPayload, error) {
	return s.payload, nil
}

type stubVision struct {
	res VisionResult
}

func (s stubVision) Extract(ctx context.Context, image []byte, contentType string) (VisionResult, error) {
	return s.res, nil
}

func TestPreprocessor_RejectsInlineBase64InStructuredOutput(t *testing.T) {
	prep := NewPreprocessor(
		stubMediaFetcher{payload: &MediaPayload{MediaID: "m1", Data: []byte("img"), ContentType: "image/png"}},
		nil,
		stubVision{res: VisionResult{
			OCRText: "ok",
			Fields: map[string]string{
				"raw_preview": "data:image/png;base64,iVBORw0KGgo=",
			},
		}},
		nil,
	)

	_, err := prep.ProcessImage(context.Background(), ImageRequest{MediaID: "m1"})
	if err != ErrBase64PayloadRejected {
		t.Fatalf("expected ErrBase64PayloadRejected, got %v", err)
	}
}
