package multimodal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"
)

const defaultHTTPTimeout = 15 * time.Second

// TokenFunc returns a valid WeCom access_token for media download.
type TokenFunc func(ctx context.Context) (string, error)

// WeComMediaFetcher downloads temporary media files from WeCom's /cgi-bin/media/get API.
type WeComMediaFetcher struct {
	BaseURL    string
	TokenFn    TokenFunc
	HTTPClient *http.Client
	MaxBytes   int64
}

// NewWeComMediaFetcher creates a WeCom media fetcher.
func NewWeComMediaFetcher(baseURL string, tokenFn TokenFunc, client *http.Client) *WeComMediaFetcher {
	if baseURL == "" {
		baseURL = "https://qyapi.weixin.qq.com"
	}
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return &WeComMediaFetcher{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		TokenFn:    tokenFn,
		HTTPClient: client,
		MaxBytes:   20 << 20, // 20 MiB hard cap
	}
}

func (f *WeComMediaFetcher) FetchMedia(ctx context.Context, mediaID string) (*MediaPayload, error) {
	if strings.TrimSpace(mediaID) == "" {
		return nil, ErrMissingMediaID
	}
	if f.TokenFn == nil {
		return nil, fmt.Errorf("%w: wecom token provider", ErrProviderNotConfigured)
	}
	accessToken, err := f.TokenFn(ctx)
	if err != nil {
		return nil, fmt.Errorf("multimodal: fetch wecom access_token: %w", err)
	}

	endpoint := fmt.Sprintf("%s/cgi-bin/media/get?access_token=%s&media_id=%s",
		f.BaseURL, url.QueryEscape(accessToken), url.QueryEscape(mediaID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	resp, err := f.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("multimodal: media/get request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("multimodal: media/get http %d", resp.StatusCode)
	}

	maxBytes := f.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 20 << 20
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("multimodal: read media body: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("multimodal: media exceeds max size %d bytes", maxBytes)
	}

	ct := resp.Header.Get("Content-Type")
	// WeCom returns JSON error body with HTTP 200 when media_id is expired or invalid.
	if strings.Contains(strings.ToLower(ct), "application/json") || strings.Contains(strings.ToLower(ct), "text/plain") {
		var apiErr struct {
			ErrCode int    `json:"errcode"`
			ErrMsg  string `json:"errmsg"`
		}
		if json.Unmarshal(data, &apiErr) == nil && apiErr.ErrCode != 0 {
			return nil, fmt.Errorf("multimodal: wecom media/get errcode=%d errmsg=%s", apiErr.ErrCode, apiErr.ErrMsg)
		}
	}

	filename := mediaID
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil && params["filename"] != "" {
			filename = params["filename"]
		}
	}
	if ct == "" {
		ct = http.DetectContentType(data)
	}

	return &MediaPayload{
		MediaID:     mediaID,
		Data:        data,
		ContentType: ct,
		Filename:    filename,
	}, nil
}

// HTTPASRProvider delegates voice transcription to an external front-end ASR HTTP endpoint.
type HTTPASRProvider struct {
	Endpoint   string
	APIKey     string
	HTTPClient *http.Client
}

func (p *HTTPASRProvider) Transcribe(ctx context.Context, audio []byte, contentType string) (ASRResult, error) {
	if p == nil || strings.TrimSpace(p.Endpoint) == "" {
		return ASRResult{}, fmt.Errorf("%w: ASR endpoint", ErrProviderNotConfigured)
	}
	client := p.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	if contentType == "" {
		contentType = "audio/amr"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint, bytes.NewReader(audio))
	if err != nil {
		return ASRResult{}, err
	}
	req.Header.Set("Content-Type", contentType)
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return ASRResult{}, fmt.Errorf("multimodal: ASR request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ASRResult{}, fmt.Errorf("multimodal: ASR endpoint returned http %d", resp.StatusCode)
	}

	var out ASRResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return ASRResult{}, fmt.Errorf("multimodal: decode ASR response: %w", err)
	}
	return out, nil
}

// HTTPVisionExtractor delegates OCR & barcode extraction to an external front-end vision HTTP service.
type HTTPVisionExtractor struct {
	Endpoint   string
	APIKey     string
	HTTPClient *http.Client
}

func (p *HTTPVisionExtractor) Extract(ctx context.Context, image []byte, contentType string) (VisionResult, error) {
	if p == nil || strings.TrimSpace(p.Endpoint) == "" {
		return VisionResult{}, fmt.Errorf("%w: vision endpoint", ErrProviderNotConfigured)
	}
	client := p.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	if contentType == "" {
		contentType = http.DetectContentType(image)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint, bytes.NewReader(image))
	if err != nil {
		return VisionResult{}, err
	}
	req.Header.Set("Content-Type", contentType)
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return VisionResult{}, fmt.Errorf("multimodal: vision request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return VisionResult{}, fmt.Errorf("multimodal: vision endpoint returned http %d", resp.StatusCode)
	}

	var out VisionResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return VisionResult{}, fmt.Errorf("multimodal: decode vision response: %w", err)
	}
	return out, nil
}

// HubR2Uploader streams raw WeCom evidence media to Enterprise Hub's R2 Staging Bucket
// (/api/v1/assets/upload) using io.Pipe so WeCom's 3-day-expiry MediaId becomes a durable AssetRef.
type HubR2Uploader struct {
	HubBaseURL string
	HTTPClient *http.Client
}

// NewHubR2Uploader constructs an uploader targeting Hub's /api/v1/assets/upload endpoint.
func NewHubR2Uploader(hubBaseURL string, client *http.Client) *HubR2Uploader {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &HubR2Uploader{
		HubBaseURL: strings.TrimRight(hubBaseURL, "/"),
		HTTPClient: client,
	}
}

func (u *HubR2Uploader) UploadR2(ctx context.Context, req R2UploadRequest) (*AssetRef, error) {
	if u == nil || u.HubBaseURL == "" {
		return nil, fmt.Errorf("%w: hub base URL", ErrProviderNotConfigured)
	}
	if len(req.Data) == 0 {
		return nil, fmt.Errorf("%w: empty media payload", ErrUploadRejected)
	}
	if strings.TrimSpace(req.HubToken) == "" {
		return nil, fmt.Errorf("%w: missing hub bearer token", ErrUploadRejected)
	}

	ct := req.ContentType
	if ct == "" {
		ct = http.DetectContentType(req.Data)
	}
	filename := req.Filename
	if filename == "" {
		filename = "evidence.bin"
	}

	sum := sha256.Sum256(req.Data)
	shaHex := hex.EncodeToString(sum[:])

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)

	go func() {
		defer pw.Close()
		writeField := func(name, val string) error {
			if val == "" {
				return nil
			}
			return mw.WriteField(name, val)
		}
		if err := writeField("namespace", req.Namespace); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err := writeField("workspace_id", req.WorkspaceID); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err := writeField("policy_id", req.PolicyID); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err := writeField("source_media_id", req.SourceMediaID); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err := writeField("sha256", shaHex); err != nil {
			_ = pw.CloseWithError(err)
			return
		}

		hdr := make(textproto.MIMEHeader)
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
		hdr.Set("Content-Type", ct)
		part, err := mw.CreatePart(hdr)
		if err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if _, err := part.Write(req.Data); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err := mw.Close(); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
	}()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.HubBaseURL+"/api/v1/assets/upload", pr)
	if err != nil {
		_ = pr.Close()
		return nil, err
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	httpReq.Header.Set("Authorization", "Bearer "+req.HubToken)
	if req.TraceID != "" {
		httpReq.Header.Set("X-Hub-Trace-Id", req.TraceID)
	}

	resp, err := u.HTTPClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("multimodal: hub R2 upload: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("%w: status=%d body=%s", ErrUploadRejected, resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	var ref AssetRef
	if err := json.NewDecoder(resp.Body).Decode(&ref); err != nil {
		return nil, fmt.Errorf("multimodal: decode AssetRef: %w", err)
	}
	if ref.AssetID == "" {
		return nil, fmt.Errorf("%w: hub returned empty asset_id", ErrUploadRejected)
	}
	if ref.SHA256 == "" {
		ref.SHA256 = shaHex
	}
	if ref.SizeBytes == 0 {
		ref.SizeBytes = int64(len(req.Data))
	}
	return &ref, nil
}
