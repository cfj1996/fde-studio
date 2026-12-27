package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// MediaKind identifies the multimodal input type handled by the Agent-side preprocessor (spec §6.7).
type MediaKind string

const (
	MediaKindVoice   MediaKind = "voice"
	MediaKindPhoto   MediaKind = "photo"
	MediaKindBarcode MediaKind = "barcode"
	MediaKindFile    MediaKind = "file"
)

// MediaInput carries raw client-side media bytes for agent-side perception and optional Hub R2 upload.
// Raw bytes are NEVER placed into LLM prompts, message history, or Hub MCP tool payloads.
type MediaInput struct {
	Kind        MediaKind
	FileName    string
	MIME        string
	Data        []byte
	PackID      string
	PolicyID    string
	WorkspaceID string
	UserID      string
}

// PreprocessResult contains strictly structured text/fields plus an optional Hub AssetRef (zero Base64).
type PreprocessResult struct {
	TextSummary      string         `json:"text_summary"`
	StructuredFields map[string]any `json:"structured_fields,omitempty"`
	AssetRef         *store.AssetRef `json:"asset_ref,omitempty"`
}

// MultimodalPreprocessor performs agent-side voice ASR, photo OCR/barcode decoding,
// and optional Hub R2 /api/v1/assets/upload returning structured AssetRef (spec §6.7).
type MultimodalPreprocessor interface {
	Preprocess(ctx context.Context, input MediaInput) (*PreprocessResult, error)
}

// ASREngine transcribes voice audio into plain text.
type ASREngine interface {
	Transcribe(ctx context.Context, audio []byte, mime string) (string, error)
}

// OCREngine extracts text and structured key-value fields from an image.
type OCREngine interface {
	Extract(ctx context.Context, image []byte, mime string) (text string, fields map[string]any, err error)
}

// BarcodeEngine decodes a barcode or QR payload from an image.
type BarcodeEngine interface {
	Decode(ctx context.Context, image []byte, mime string) (code string, err error)
}

// AssetUploader uploads binary media to Enterprise Hub R2 staging (/api/v1/assets/upload)
// and returns a structured store.AssetRef.
type AssetUploader interface {
	UploadR2(ctx context.Context, input MediaInput) (*store.AssetRef, error)
}

// HubAssetUploaderConfig configures HubAssetUploader.
type HubAssetUploaderConfig struct {
	HubBaseURL     string
	TokenExchanger mcpclient.TokenExchanger
	HTTPClient     *http.Client
	Audience       string
}

// HubAssetUploader streams multipart uploads to Enterprise Hub POST /api/v1/assets/upload.
type HubAssetUploader struct {
	uploadURL  string
	exchanger  mcpclient.TokenExchanger
	httpClient *http.Client
	audience   string
}

// NewHubAssetUploader creates an AssetUploader targeting Enterprise Hub R2 /api/v1/assets/upload.
func NewHubAssetUploader(cfg HubAssetUploaderConfig) (*HubAssetUploader, error) {
	base := strings.TrimSpace(cfg.HubBaseURL)
	if base == "" {
		return nil, mcpclient.ErrMissingHubURL
	}
	if cfg.TokenExchanger == nil {
		return nil, mcpclient.ErrMissingTokenExchanger
	}
	uploadURL := strings.TrimRight(base, "/") + "/api/v1/assets/upload"
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &HubAssetUploader{
		uploadURL:  uploadURL,
		exchanger:  cfg.TokenExchanger,
		httpClient: hc,
		audience:   strings.TrimSpace(cfg.Audience),
	}, nil
}

// UploadR2 uploads media bytes via multipart/form-data to Hub /api/v1/assets/upload
// using a read/stage-capped token and propagating W3C trace headers.
func (u *HubAssetUploader) UploadR2(ctx context.Context, input MediaInput) (*store.AssetRef, error) {
	if len(input.Data) == 0 {
		return nil, errors.New("brain: media data is empty")
	}
	if strings.TrimSpace(input.PackID) == "" || strings.TrimSpace(input.PolicyID) == "" || strings.TrimSpace(input.WorkspaceID) == "" {
		return nil, errors.New("brain: pack_id, policy_id, and workspace_id are required for Hub R2 upload")
	}

	tok, err := u.exchanger.Exchange(ctx, mcpclient.TokenRequest{
		UserID:    strings.TrimSpace(input.UserID),
		Scopes:    mcpclient.DefaultScopes(),
		HostLevel: mcpclient.HostLevelL3Web,
		Audience:  u.audience,
	})
	if err != nil {
		return nil, err
	}
	if tok == nil || strings.TrimSpace(tok.AccessToken) == "" {
		return nil, errors.New("brain: empty token from TokenExchanger")
	}
	if len(tok.Scopes) > 0 {
		if _, err := mcpclient.ValidateScopes(tok.Scopes); err != nil {
			return nil, err
		}
	}
	if err := mcpclient.ValidateTokenJWTScopes(tok.AccessToken); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("pack_id", strings.TrimSpace(input.PackID))
	_ = mw.WriteField("policy_id", strings.TrimSpace(input.PolicyID))
	_ = mw.WriteField("workspace_id", strings.TrimSpace(input.WorkspaceID))
	mimeType := strings.TrimSpace(input.MIME)
	if mimeType == "" {
		mimeType = http.DetectContentType(input.Data)
	}
	_ = mw.WriteField("mime", mimeType)

	fileName := strings.TrimSpace(input.FileName)
	if fileName == "" {
		fileName = "upload.bin"
	}
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, fileName))
	hdr.Set("Content-Type", mimeType)
	part, err := mw.CreatePart(hdr)
	if err != nil {
		return nil, fmt.Errorf("brain: create multipart part: %w", err)
	}
	if _, err := part.Write(input.Data); err != nil {
		return nil, fmt.Errorf("brain: write multipart file: %w", err)
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("brain: close multipart writer: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.uploadURL, &buf)
	if err != nil {
		return nil, fmt.Errorf("brain: build R2 upload request: %w", err)
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(tok.AccessToken))
	traceID, traceparent := mcpclient.EnsureTraceHeaders(ctx)
	httpReq.Header.Set(mcpclient.HeaderHubTraceID, traceID)
	httpReq.Header.Set(mcpclient.HeaderTraceparent, traceparent)

	resp, err := u.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("brain: upload R2 asset: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("brain: read R2 upload response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("brain: Hub R2 upload returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var ref store.AssetRef
	if err := json.Unmarshal(respBytes, &ref); err != nil {
		return nil, fmt.Errorf("brain: decode Hub AssetRef: %w", err)
	}
	if ref.FileName == "" {
		ref.FileName = fileName
	}
	return &ref, nil
}

// DefaultMultimodalPreprocessor composes ASR, OCR, Barcode, and optional Hub R2 AssetUploader
// while strictly forbidding Base64 media blobs from leaking into message or tool state.
type DefaultMultimodalPreprocessor struct {
	ASR      ASREngine
	OCR      OCREngine
	Barcode  BarcodeEngine
	Uploader AssetUploader
}

// Preprocess converts raw media bytes into structured fields + optional AssetRef without Base64 leakage.
func (p *DefaultMultimodalPreprocessor) Preprocess(ctx context.Context, input MediaInput) (*PreprocessResult, error) {
	if len(input.Data) == 0 {
		return nil, errors.New("brain: media input data is required")
	}

	res := &PreprocessResult{
		StructuredFields: make(map[string]any),
	}

	switch input.Kind {
	case MediaKindVoice:
		if p.ASR == nil {
			return nil, errors.New("brain: ASR engine not configured for voice input")
		}
		transcript, err := p.ASR.Transcribe(ctx, input.Data, input.MIME)
		if err != nil {
			return nil, fmt.Errorf("brain: ASR transcribe: %w", err)
		}
		res.TextSummary = strings.TrimSpace(transcript)
		res.StructuredFields["transcript"] = res.TextSummary

	case MediaKindPhoto:
		var parts []string
		if p.OCR != nil {
			text, fields, err := p.OCR.Extract(ctx, input.Data, input.MIME)
			if err != nil {
				return nil, fmt.Errorf("brain: OCR extract: %w", err)
			}
			if strings.TrimSpace(text) != "" {
				parts = append(parts, "OCR: "+strings.TrimSpace(text))
			}
			for k, v := range fields {
				res.StructuredFields[k] = v
			}
		}
		if p.Barcode != nil {
			code, err := p.Barcode.Decode(ctx, input.Data, input.MIME)
			if err == nil && strings.TrimSpace(code) != "" {
				code = strings.TrimSpace(code)
				parts = append(parts, "Barcode: "+code)
				res.StructuredFields["barcode"] = code
			}
		}
		res.TextSummary = strings.Join(parts, " | ")

	case MediaKindBarcode:
		if p.Barcode == nil {
			return nil, errors.New("brain: Barcode engine not configured")
		}
		code, err := p.Barcode.Decode(ctx, input.Data, input.MIME)
		if err != nil {
			return nil, fmt.Errorf("brain: barcode decode: %w", err)
		}
		code = strings.TrimSpace(code)
		res.TextSummary = "Barcode: " + code
		res.StructuredFields["barcode"] = code

	case MediaKindFile:
		name := strings.TrimSpace(input.FileName)
		if name == "" {
			name = "attachment"
		}
		res.TextSummary = fmt.Sprintf("File attachment: %s (%s, %d bytes)", name, input.MIME, len(input.Data))

	default:
		return nil, fmt.Errorf("brain: unsupported media kind %q", input.Kind)
	}

	// Optional Hub R2 upload when uploader and R2 target metadata are provided.
	if p.Uploader != nil && strings.TrimSpace(input.PackID) != "" && strings.TrimSpace(input.PolicyID) != "" && strings.TrimSpace(input.WorkspaceID) != "" {
		ref, err := p.Uploader.UploadR2(ctx, input)
		if err != nil {
			return nil, err
		}
		res.AssetRef = ref
		res.StructuredFields["asset_id"] = ref.AssetID
	}

	// Strictly reject any inline Base64 data URI before returning to message/tool state.
	if mcpclient.ContainsInlineBase64Blob(res.TextSummary) || mcpclient.ContainsInlineBase64Blob(res.StructuredFields) {
		return nil, mcpclient.ErrRawMediaBlobForbidden
	}
	if len(res.StructuredFields) == 0 {
		res.StructuredFields = nil
	}
	return res, nil
}
