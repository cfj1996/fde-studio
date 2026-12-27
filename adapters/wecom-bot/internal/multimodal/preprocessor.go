package multimodal

import (
	"context"
	"fmt"
	"strings"
)

// Preprocessor orchestrates front-end Voice ASR, Photo OCR/Barcode extraction,
// and optional Hub R2 evidence upload (replacing 3-day-expiry WeCom MediaId with AssetRef).
type Preprocessor struct {
	fetcher  MediaFetcher
	asr      ASRProvider
	vision   VisionExtractor
	uploader AssetUploader
}

// NewPreprocessor wires together the multimodal front-end providers.
// Uploader may be nil if R2 evidence preservation is disabled.
func NewPreprocessor(fetcher MediaFetcher, asr ASRProvider, vision VisionExtractor, uploader AssetUploader) *Preprocessor {
	return &Preprocessor{
		fetcher:  fetcher,
		asr:      asr,
		vision:   vision,
		uploader: uploader,
	}
}

// ProcessVoice downloads WeCom voice media and transcribes it into structured text.
func (p *Preprocessor) ProcessVoice(ctx context.Context, req VoiceRequest) (*PreprocessResult, error) {
	if strings.TrimSpace(req.MediaID) == "" {
		return nil, ErrMissingMediaID
	}
	if p.fetcher == nil {
		return nil, fmt.Errorf("%w: media fetcher", ErrProviderNotConfigured)
	}
	if p.asr == nil {
		return nil, fmt.Errorf("%w: ASR provider", ErrProviderNotConfigured)
	}

	media, err := p.fetcher.FetchMedia(ctx, req.MediaID)
	if err != nil {
		return nil, err
	}

	asrRes, err := p.asr.Transcribe(ctx, media.Data, media.ContentType)
	if err != nil {
		return nil, err
	}
	if ContainsInlineBase64(asrRes.Transcript) {
		return nil, ErrBase64PayloadRejected
	}

	fields := map[string]string{
		"source_media_id": req.MediaID,
	}
	if asrRes.Language != "" {
		fields["language"] = asrRes.Language
	}
	if asrRes.Confidence > 0 {
		fields["confidence"] = fmt.Sprintf("%.2f", asrRes.Confidence)
	}

	return &PreprocessResult{
		Kind:             "voice",
		SourceMediaID:    req.MediaID,
		Text:             strings.TrimSpace(asrRes.Transcript),
		StructuredFields: fields,
	}, nil
}

// ProcessImage downloads a WeCom photo, runs front-end OCR + barcode extraction,
// and optionally uploads raw bytes to Enterprise Hub R2 staging (/api/v1/assets/upload)
// to obtain a durable AssetRef (strictly zero Base64 in structured output).
func (p *Preprocessor) ProcessImage(ctx context.Context, req ImageRequest) (*PreprocessResult, error) {
	if strings.TrimSpace(req.MediaID) == "" {
		return nil, ErrMissingMediaID
	}
	if p.fetcher == nil {
		return nil, fmt.Errorf("%w: media fetcher", ErrProviderNotConfigured)
	}
	if p.vision == nil {
		return nil, fmt.Errorf("%w: vision extractor", ErrProviderNotConfigured)
	}

	media, err := p.fetcher.FetchMedia(ctx, req.MediaID)
	if err != nil {
		return nil, err
	}

	visionRes, err := p.vision.Extract(ctx, media.Data, media.ContentType)
	if err != nil {
		return nil, err
	}
	if ContainsInlineBase64(visionRes.OCRText) {
		return nil, ErrBase64PayloadRejected
	}

	cleanFields := make(map[string]string, len(visionRes.Fields))
	for k, v := range visionRes.Fields {
		if ContainsInlineBase64(v) {
			return nil, ErrBase64PayloadRejected
		}
		cleanFields[k] = v
	}

	var assetRef *AssetRef
	if req.UploadEvidenceR2 {
		if p.uploader == nil {
			return nil, fmt.Errorf("%w: R2 asset uploader", ErrProviderNotConfigured)
		}
		ref, err := p.uploader.UploadR2(ctx, R2UploadRequest{
			HubToken:      req.HubToken,
			TraceID:       req.TraceID,
			Namespace:     req.Namespace,
			WorkspaceID:   req.WorkspaceID,
			PolicyID:      req.PolicyID,
			SourceMediaID: req.MediaID,
			Filename:      media.Filename,
			ContentType:   media.ContentType,
			Data:          media.Data,
		})
		if err != nil {
			return nil, err
		}
		assetRef = ref
	}

	summary := strings.TrimSpace(visionRes.OCRText)
	if summary == "" && len(visionRes.Barcodes) > 0 {
		vals := make([]string, 0, len(visionRes.Barcodes))
		for _, bc := range visionRes.Barcodes {
			vals = append(vals, bc.Value)
		}
		summary = "barcodes: " + strings.Join(vals, ", ")
	}

	return &PreprocessResult{
		Kind:             "image",
		SourceMediaID:    req.MediaID,
		Text:             summary,
		StructuredFields: cleanFields,
		Barcodes:         visionRes.Barcodes,
		EvidenceAsset:    assetRef,
	}, nil
}
