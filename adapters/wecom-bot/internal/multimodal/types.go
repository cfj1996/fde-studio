package multimodal

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	ErrMissingMediaID        = errors.New("multimodal: media_id is required")
	ErrBase64PayloadRejected = errors.New("multimodal: inline base64 data URI is forbidden in structured output")
	ErrProviderNotConfigured = errors.New("multimodal: provider is not configured")
	ErrUploadRejected        = errors.New("multimodal: hub R2 asset upload rejected")
)

// MediaPayload holds raw downloaded WeCom temporary media bytes (valid for 3 days in WeCom).
type MediaPayload struct {
	MediaID     string
	Data        []byte
	ContentType string
	Filename    string
}

// MediaFetcher downloads temporary media by WeCom MediaId.
type MediaFetcher interface {
	FetchMedia(ctx context.Context, mediaID string) (*MediaPayload, error)
}

// ASRResult is the structured output of front-end Voice ASR transcription.
type ASRResult struct {
	Transcript string  `json:"transcript"`
	Language   string  `json:"language,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
}

// ASRProvider transcribes raw audio bytes on the adapter/front-end side (never inside Enterprise Hub).
type ASRProvider interface {
	Transcribe(ctx context.Context, audio []byte, contentType string) (ASRResult, error)
}

// Barcode represents a single barcode or QR code decoded from an image.
type Barcode struct {
	Format string `json:"format"`
	Value  string `json:"value"`
}

// VisionResult is the structured output of front-end OCR and barcode extraction.
type VisionResult struct {
	OCRText  string            `json:"ocr_text,omitempty"`
	Fields   map[string]string `json:"fields,omitempty"`
	Barcodes []Barcode         `json:"barcodes,omitempty"`
}

// VisionExtractor extracts structured OCR fields and barcodes from raw image bytes.
type VisionExtractor interface {
	Extract(ctx context.Context, image []byte, contentType string) (VisionResult, error)
}

// AssetRef matches Enterprise Hub's canonical AssetRef contract (spec §6.7).
// Raw Base64 image data is never stored in Workspace Redis or sent to LLMs; only AssetRef is passed.
type AssetRef struct {
	AssetID           string    `json:"asset_id"`
	Mode              string    `json:"mode"` // "r2_hub_staging"
	Provider          string    `json:"provider,omitempty"`
	Bucket            string    `json:"bucket,omitempty"`
	ObjectKey         string    `json:"object_key"`
	MIME              string    `json:"mime"`
	SHA256            string    `json:"sha256,omitempty"`
	SizeBytes         int64     `json:"size_bytes"`
	WorkspaceID       string    `json:"workspace_id,omitempty"`
	Namespace         string    `json:"namespace,omitempty"`
	OwnerID           string    `json:"owner_id,omitempty"`
	ExpiresAt         time.Time `json:"expires_at,omitempty"`
	DirectFinalBucket bool      `json:"direct_final_bucket,omitempty"`
}

// R2UploadRequest carries metadata for preserving a temporary WeCom media file
// into Enterprise Hub's R2 Staging Bucket (/api/v1/assets/upload).
type R2UploadRequest struct {
	HubToken      string
	TraceID       string
	Namespace     string
	WorkspaceID   string
	PolicyID      string
	SourceMediaID string
	Filename      string
	ContentType   string
	Data          []byte
}

// AssetUploader uploads evidence media to Enterprise Hub's R2 staging endpoint.
type AssetUploader interface {
	UploadR2(ctx context.Context, req R2UploadRequest) (*AssetRef, error)
}

// VoiceRequest describes a voice preprocessing request from a WeCom callback.
type VoiceRequest struct {
	MediaID string
	TraceID string
}

// ImageRequest describes an image preprocessing request from a WeCom callback.
type ImageRequest struct {
	MediaID          string
	TraceID          string
	UploadEvidenceR2 bool
	HubToken         string
	Namespace        string
	WorkspaceID      string
	PolicyID         string
}

// PreprocessResult contains strictly structured front-end perception outputs + optional AssetRef.
// By design (spec §6.7), it NEVER carries raw image bytes or inline Base64 data URIs.
type PreprocessResult struct {
	Kind             string            `json:"kind"` // "voice" | "image"
	SourceMediaID    string            `json:"source_media_id"`
	Text             string            `json:"text"`
	StructuredFields map[string]string `json:"structured_fields,omitempty"`
	Barcodes         []Barcode         `json:"barcodes,omitempty"`
	EvidenceAsset    *AssetRef         `json:"evidence_asset,omitempty"`
}

// ContainsInlineBase64 detects inline data:*;base64,... blobs forbidden by spec §6.7.
func ContainsInlineBase64(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, "data:") && strings.Contains(lower, ";base64,")
}
