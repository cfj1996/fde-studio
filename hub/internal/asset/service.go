package asset

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
)

// ServiceConfig configures the dual-mode Resource & Asset Service (spec §6.7).
type ServiceConfig struct {
	AssetStore         AssetStore
	BlobStore          ObjectBlobStore
	HTTPClient         *http.Client
	DownstreamAuth     auth.DownstreamAuthProvider
	PackResolver       func(ctx context.Context, packID string) (*pack.Pack, error)
	PrincipalResolver  func(r *http.Request) (*auth.Principal, error)
	ApproverAuthorizer func(ctx context.Context, ref *AssetRef, viewer *auth.Principal) bool
	Now                func() time.Time
	PresignTTL         time.Duration
	PreviewTTL         time.Duration
}

// Service implements Mode R1 (Direct-to-OSS Presigned PUT) and Mode R2 (Hub Ephemeral Staging Bucket).
type Service struct {
	store      AssetStore
	blobStore  ObjectBlobStore
	httpClient *http.Client
	downstream auth.DownstreamAuthProvider
	cfg        ServiceConfig
}

// NewService constructs a dual-mode Resource & Asset Service with safe defaults.
func NewService(cfg ServiceConfig) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.AssetStore == nil {
		cfg.AssetStore = NewInMemoryAssetStoreWithClock(cfg.Now)
	}
	if cfg.BlobStore == nil {
		cfg.BlobStore = NewInMemoryBlobStore("https://hub.local", "", cfg.Now)
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if cfg.PresignTTL <= 0 || cfg.PresignTTL > MaxPresignTTL {
		cfg.PresignTTL = MaxPresignTTL
	}
	if cfg.PreviewTTL <= 0 || cfg.PreviewTTL > MaxPreviewTTL {
		cfg.PreviewTTL = MaxPreviewTTL
	}
	return &Service{
		store:      cfg.AssetStore,
		blobStore:  cfg.BlobStore,
		httpClient: cfg.HTTPClient,
		downstream: cfg.DownstreamAuth,
		cfg:        cfg,
	}
}

// Get returns the stored AssetRef after checking ownership or authorized reviewer ACL.
func (s *Service) Get(ctx context.Context, assetID string, viewer *auth.Principal) (*AssetRef, error) {
	ref, err := s.store.Get(ctx, assetID)
	if err != nil {
		return nil, err
	}
	if !s.canView(ctx, ref, viewer) {
		return nil, ErrForbiddenAssetOwner
	}
	return ref, nil
}

// GrantPreviewAccess explicitly authorizes a designated approver/reviewer to preview an asset.
func (s *Service) GrantPreviewAccess(ctx context.Context, assetID, reviewerID string) error {
	return s.store.GrantReviewer(ctx, assetID, reviewerID)
}

// PresignR1 validates the pack's R1 AssetPolicy and brokers a <=5m Presigned PUT URL from
// the business system's PresignEndpointID without media bytes ever traversing Hub.
func (s *Service) PresignR1(ctx context.Context, p *pack.Pack, req PresignRequest, principal *auth.Principal) (*PresignResponse, error) {
	if p == nil || principal == nil || strings.TrimSpace(principal.Sub) == "" {
		return nil, ErrInvalidRequest
	}
	if strings.TrimSpace(req.PolicyID) == "" || strings.TrimSpace(req.WorkspaceID) == "" {
		return nil, fmt.Errorf("%w: policy_id and workspace_id are required", ErrInvalidRequest)
	}
	policy, ok := p.AssetPolicies[req.PolicyID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrPolicyNotFound, req.PolicyID)
	}
	if policy.Mode != pack.AssetModeR1DirectOSS {
		return nil, fmt.Errorf("%w: policy %q has mode %q, expected %q", ErrInvalidAssetMode, req.PolicyID, policy.Mode, pack.AssetModeR1DirectOSS)
	}

	normMIME := normalizeMIME(req.MIME)
	if normMIME == "" || !isMIMEAllowed(normMIME, policy.AllowedMIMEs) {
		return nil, fmt.Errorf("%w: %q", ErrDisallowedMIME, req.MIME)
	}

	maxSize := effectiveMaxSize(policy)
	if req.SizeBytes <= 0 {
		return nil, fmt.Errorf("%w: size_bytes must be > 0", ErrInvalidRequest)
	}
	if req.SizeBytes > maxSize {
		return nil, fmt.Errorf("%w: %d > %d", ErrAssetTooLarge, req.SizeBytes, maxSize)
	}

	if policy.MaxCount > 0 {
		cnt, err := s.store.CountByWorkspace(ctx, p.Manifest.Namespace, req.WorkspaceID)
		if err != nil {
			return nil, err
		}
		if cnt >= policy.MaxCount {
			return nil, fmt.Errorf("%w: workspace %q reached max_count=%d", ErrAssetCountExceeded, req.WorkspaceID, policy.MaxCount)
		}
	}

	conn, ep, ok := p.ResolveEndpoint(policy.ConnectorID, policy.PresignEndpointID, "")
	if !ok {
		return nil, fmt.Errorf("%w: undeclared presign endpoint %s.%s", ErrPresignFailed, policy.ConnectorID, policy.PresignEndpointID)
	}

	assetID := generateAssetID()
	prefix := strings.Trim(strings.TrimSpace(policy.StagingPrefix), "/")
	if prefix == "" {
		if policy.DirectFinalBucket {
			prefix = "assets"
		} else {
			prefix = "staging"
		}
	}
	objectKey := fmt.Sprintf("%s/%s/%s/%s", prefix, p.Manifest.Namespace, sanitizeSegment(req.WorkspaceID), assetID)

	presignTTL := s.cfg.PresignTTL
	if presignTTL <= 0 || presignTTL > MaxPresignTTL {
		presignTTL = MaxPresignTTL
	}

	payload := map[string]any{
		"asset_id":            assetID,
		"object_key":          objectKey,
		"file_name":           req.FileName,
		"content_type":        normMIME,
		"content_length":      req.SizeBytes,
		"expires_in_seconds":  int64(presignTTL.Seconds()),
		"staging_prefix":      prefix,
		"direct_final_bucket": policy.DirectFinalBucket,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal request: %v", ErrPresignFailed, err)
	}

	targetURL := strings.TrimRight(strings.TrimSpace(conn.BaseURL), "/") + ep.Path
	method := strings.ToUpper(strings.TrimSpace(ep.Method))
	if method == "" {
		method = http.MethodPost
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", ErrPresignFailed, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	// Apply downstream connector auth (strictly strips inbound bearer token).
	if s.downstream != nil {
		if err := s.downstream.Apply(ctx, httpReq, conn, principal); err != nil {
			return nil, fmt.Errorf("%w: downstream auth: %v", ErrPresignFailed, err)
		}
	} else {
		httpReq.Header.Del("Authorization")
	}

	// Propagate W3C traceparent + X-Hub-Trace-Id on outbound presign call.
	traceID := pipeline.TraceIDFromContext(ctx)
	if len(traceID) != 32 {
		traceID = randomHexBytes(16)
	}
	httpReq.Header.Set(pipeline.HeaderTraceparent, fmt.Sprintf("00-%s-%s-01", traceID, randomHexBytes(8)))
	httpReq.Header.Set(pipeline.HeaderHubTraceID, traceID)

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("%w: upstream request: %v", ErrPresignFailed, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: read response: %v", ErrPresignFailed, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: upstream status %d", ErrPresignFailed, resp.StatusCode)
	}

	var upResp struct {
		UploadURL        string            `json:"upload_url"`
		Method           string            `json:"method"`
		Headers          map[string]string `json:"headers"`
		ObjectKey        string            `json:"object_key"`
		Bucket           string            `json:"bucket"`
		Provider         string            `json:"provider"`
		ExpiresAt        *time.Time        `json:"expires_at"`
		ExpiresInSeconds int64             `json:"expires_in_seconds"`
	}
	if err := json.Unmarshal(respBytes, &upResp); err != nil {
		return nil, fmt.Errorf("%w: decode response: %v", ErrPresignFailed, err)
	}
	if strings.TrimSpace(upResp.UploadURL) == "" {
		return nil, fmt.Errorf("%w: upstream returned empty upload_url", ErrPresignFailed)
	}

	now := s.cfg.Now().UTC()
	maxExp := now.Add(MaxPresignTTL)
	exp := now.Add(presignTTL)
	if upResp.ExpiresAt != nil && !upResp.ExpiresAt.IsZero() {
		exp = upResp.ExpiresAt.UTC()
	} else if upResp.ExpiresInSeconds > 0 {
		exp = now.Add(time.Duration(upResp.ExpiresInSeconds) * time.Second)
	}
	if exp.After(maxExp) {
		exp = maxExp
	}
	if !exp.After(now) {
		exp = maxExp
	}

	uploadMethod := strings.ToUpper(strings.TrimSpace(upResp.Method))
	if uploadMethod == "" {
		uploadMethod = http.MethodPut
	}
	finalKey := strings.TrimSpace(upResp.ObjectKey)
	if finalKey == "" {
		finalKey = objectKey
	}

	headers := make(map[string]string, len(upResp.Headers)+1)
	for k, v := range upResp.Headers {
		headers[k] = v
	}
	// Lock Content-Type to the validated MIME type.
	headers["Content-Type"] = normMIME

	dlmTTL := DefaultR2TTL
	if policy.TTLSeconds > 0 {
		dlmTTL = time.Duration(policy.TTLSeconds) * time.Second
	}

	ref := &AssetRef{
		AssetID:           assetID,
		Mode:              string(pack.AssetModeR1DirectOSS),
		Provider:          upResp.Provider,
		Bucket:            upResp.Bucket,
		ObjectKey:         finalKey,
		MIME:              normMIME,
		WorkspaceID:       req.WorkspaceID,
		Namespace:         p.Manifest.Namespace,
		OwnerID:           principal.Sub,
		SizeBytes:         req.SizeBytes,
		ExpiresAt:         now.Add(dlmTTL),
		CreatedAt:         now,
		Confirmed:         false,
		DirectFinalBucket: policy.DirectFinalBucket,
	}
	if err := s.store.Save(ctx, ref); err != nil {
		return nil, err
	}

	return &PresignResponse{
		AssetID:           assetID,
		Mode:              string(pack.AssetModeR1DirectOSS),
		UploadURL:         upResp.UploadURL,
		Method:            uploadMethod,
		Headers:           headers,
		ObjectKey:         finalKey,
		ExpiresAt:         exp,
		DirectFinalBucket: policy.DirectFinalBucket,
	}, nil
}

// ConfirmR1 finalizes an R1 Direct-to-OSS upload by registering the confirmed AssetRef metadata
// without any media bytes passing through Hub.
func (s *Service) ConfirmR1(ctx context.Context, assetID, sha256Hex string, size int64, principal *auth.Principal) (*AssetRef, error) {
	if principal == nil || strings.TrimSpace(principal.Sub) == "" {
		return nil, ErrForbiddenAssetOwner
	}
	ref, err := s.store.Get(ctx, assetID)
	if err != nil {
		return nil, err
	}
	if ref.OwnerID != principal.Sub {
		return nil, ErrForbiddenAssetOwner
	}
	if ref.Mode != string(pack.AssetModeR1DirectOSS) {
		return nil, fmt.Errorf("%w: asset %q is mode %q, not %q", ErrInvalidAssetMode, assetID, ref.Mode, pack.AssetModeR1DirectOSS)
	}
	if size <= 0 {
		return nil, fmt.Errorf("%w: confirmed size must be > 0", ErrInvalidRequest)
	}
	if ref.SizeBytes > 0 && size > ref.SizeBytes {
		return nil, fmt.Errorf("%w: confirmed size %d exceeds presigned limit %d", ErrAssetTooLarge, size, ref.SizeBytes)
	}

	ref.SHA256 = strings.TrimSpace(sha256Hex)
	ref.SizeBytes = size
	ref.Confirmed = true
	if err := s.store.Save(ctx, ref); err != nil {
		return nil, err
	}
	return ref, nil
}

// UploadR2 stores an asset in Hub's isolated ephemeral staging bucket under
// staging/<namespace>/<workspaceID>/<assetID>, enforcing io.LimitReader hard size cap,
// MIME allowlist + dangerous-magic check, MaxCount, ownerId/namespace ACL, and DLM TTL.
func (s *Service) UploadR2(ctx context.Context, p *pack.Pack, req UploadR2Request, body io.Reader, principal *auth.Principal) (*AssetRef, error) {
	if p == nil || principal == nil || strings.TrimSpace(principal.Sub) == "" || body == nil {
		return nil, ErrInvalidRequest
	}
	if strings.TrimSpace(req.PolicyID) == "" || strings.TrimSpace(req.WorkspaceID) == "" {
		return nil, fmt.Errorf("%w: policy_id and workspace_id are required", ErrInvalidRequest)
	}
	policy, ok := p.AssetPolicies[req.PolicyID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrPolicyNotFound, req.PolicyID)
	}
	if policy.Mode != pack.AssetModeR2HubStaging {
		return nil, fmt.Errorf("%w: policy %q has mode %q, expected %q", ErrInvalidAssetMode, req.PolicyID, policy.Mode, pack.AssetModeR2HubStaging)
	}

	maxSize := effectiveMaxSize(policy)
	if req.SizeBytes > maxSize {
		return nil, fmt.Errorf("%w: declared size %d > %d", ErrAssetTooLarge, req.SizeBytes, maxSize)
	}

	normMIME := normalizeMIME(req.MIME)
	if normMIME != "" && !isMIMEAllowed(normMIME, policy.AllowedMIMEs) {
		return nil, fmt.Errorf("%w: %q", ErrDisallowedMIME, req.MIME)
	}

	if policy.MaxCount > 0 {
		cnt, err := s.store.CountByWorkspace(ctx, p.Manifest.Namespace, req.WorkspaceID)
		if err != nil {
			return nil, err
		}
		if cnt >= policy.MaxCount {
			return nil, fmt.Errorf("%w: workspace %q reached max_count=%d", ErrAssetCountExceeded, req.WorkspaceID, policy.MaxCount)
		}
	}

	// Hard cap via io.LimitReader(maxSize+1) so oversized bodies can never exhaust Hub RAM.
	limited := io.LimitReader(body, maxSize+1)

	sniffBuf := make([]byte, 512)
	sniffN, sniffErr := io.ReadFull(limited, sniffBuf)
	if sniffErr != nil && !errors.Is(sniffErr, io.EOF) && !errors.Is(sniffErr, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("asset: read upload header: %w", sniffErr)
	}
	sniffBuf = sniffBuf[:sniffN]
	if sniffN == 0 {
		return nil, fmt.Errorf("%w: empty upload body", ErrInvalidRequest)
	}

	if isDangerousPayload(sniffBuf, policy.AllowedMIMEs) {
		return nil, fmt.Errorf("%w: disallowed executable/script content detected", ErrDisallowedMIME)
	}

	if normMIME == "" {
		detected := normalizeMIME(http.DetectContentType(sniffBuf))
		if !isMIMEAllowed(detected, policy.AllowedMIMEs) {
			return nil, fmt.Errorf("%w: detected %q", ErrDisallowedMIME, detected)
		}
		normMIME = detected
	}

	assetID := generateAssetID()
	objectKey := fmt.Sprintf("staging/%s/%s/%s", p.Manifest.Namespace, sanitizeSegment(req.WorkspaceID), assetID)

	cr := &countingReader{r: io.MultiReader(bytes.NewReader(sniffBuf), limited)}
	shaHex, err := s.blobStore.Put(ctx, objectKey, normMIME, cr, -1)
	if err != nil {
		return nil, err
	}
	if cr.n > maxSize {
		_ = s.blobStore.Delete(ctx, objectKey)
		return nil, fmt.Errorf("%w: stream exceeded %d bytes", ErrAssetTooLarge, maxSize)
	}

	now := s.cfg.Now().UTC()
	dlmTTL := DefaultR2TTL
	if policy.TTLSeconds > 0 {
		dlmTTL = time.Duration(policy.TTLSeconds) * time.Second
	}

	ref := &AssetRef{
		AssetID:     assetID,
		Mode:        string(pack.AssetModeR2HubStaging),
		Provider:    "hub-staging",
		ObjectKey:   objectKey,
		MIME:        normMIME,
		SHA256:      shaHex,
		WorkspaceID: req.WorkspaceID,
		Namespace:   p.Manifest.Namespace,
		OwnerID:     principal.Sub,
		SizeBytes:   cr.n,
		ExpiresAt:   now.Add(dlmTTL),
		CreatedAt:   now,
		Confirmed:   true,
	}
	if err := s.store.Save(ctx, ref); err != nil {
		_ = s.blobStore.Delete(ctx, objectKey)
		return nil, err
	}
	return ref, nil
}

// GetPreviewURL issues a <=60s signed preview URL after strictly checking that viewer is
// either the asset owner or an explicitly authorized approver/reviewer.
func (s *Service) GetPreviewURL(ctx context.Context, assetID string, viewer *auth.Principal) (string, error) {
	ref, err := s.store.Get(ctx, assetID)
	if err != nil {
		return "", err
	}
	if !s.canView(ctx, ref, viewer) {
		return "", ErrForbiddenAssetOwner
	}

	ttl := s.cfg.PreviewTTL
	if ttl <= 0 || ttl > MaxPreviewTTL {
		ttl = MaxPreviewTTL
	}
	return s.blobStore.SignPreviewURL(ctx, ref.ObjectKey, ttl)
}

// StreamForwardMultipart streams an R2 staged file directly to a legacy Java multipart/form-data
// endpoint using io.Pipe + multipart.NewWriter without buffering the entire file in memory.
func (s *Service) StreamForwardMultipart(
	ctx context.Context,
	assetID, targetURL, fieldName string,
	targetReqMutator func(*http.Request) error,
) (*http.Response, error) {
	if strings.TrimSpace(targetURL) == "" {
		return nil, fmt.Errorf("%w: targetURL is required", ErrInvalidRequest)
	}
	if strings.TrimSpace(fieldName) == "" {
		fieldName = "file"
	}

	ref, err := s.store.Get(ctx, assetID)
	if err != nil {
		return nil, err
	}
	rc, mimeType, _, err := s.blobStore.Open(ctx, ref.ObjectKey)
	if err != nil {
		return nil, err
	}
	if mimeType == "" {
		mimeType = ref.MIME
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	contentType := mw.FormDataContentType()
	fileName := path.Base(ref.ObjectKey)

	pipeErrCh := make(chan error, 1)
	go func() {
		defer rc.Close()

		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, fieldName, fileName))
		h.Set("Content-Type", mimeType)

		part, pErr := mw.CreatePart(h)
		if pErr != nil {
			_ = pw.CloseWithError(pErr)
			pipeErrCh <- pErr
			return
		}
		if _, cErr := io.Copy(part, rc); cErr != nil {
			_ = pw.CloseWithError(cErr)
			pipeErrCh <- cErr
			return
		}
		if cErr := mw.Close(); cErr != nil {
			_ = pw.CloseWithError(cErr)
			pipeErrCh <- cErr
			return
		}
		_ = pw.Close()
		pipeErrCh <- nil
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, pr)
	if err != nil {
		_ = pr.Close()
		<-pipeErrCh
		return nil, fmt.Errorf("asset: build multipart forward request: %w", err)
	}
	req.Header.Set("Content-Type", contentType)

	if targetReqMutator != nil {
		if err := targetReqMutator(req); err != nil {
			_ = pr.Close()
			<-pipeErrCh
			return nil, fmt.Errorf("asset: mutate forward request: %w", err)
		}
	}

	resp, err := s.httpClient.Do(req)
	_ = pr.Close()
	pipeErr := <-pipeErrCh
	if err != nil {
		return nil, err
	}
	if pipeErr != nil && !(resp.StatusCode >= 400 && errors.Is(pipeErr, io.ErrClosedPipe)) {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("asset: multipart stream write failed: %w", pipeErr)
	}
	return resp, nil
}

// Handler returns an http.Handler serving:
//   - POST /api/v1/assets/presign
//   - POST /api/v1/assets/confirm
//   - POST /api/v1/assets/upload
//   - GET  /api/v1/assets/{id}/preview
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/assets/presign", s.handlePresign)
	mux.HandleFunc("POST /api/v1/assets/confirm", s.handleConfirm)
	mux.HandleFunc("POST /api/v1/assets/upload", s.handleUpload)
	mux.HandleFunc("GET /api/v1/assets/{id}/preview", s.handlePreview)
	return mux
}

func (s *Service) handlePresign(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.resolvePrincipal(w, r)
	if !ok {
		return
	}
	var req PresignRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAssetError(w, fmt.Errorf("%w: invalid json body", ErrInvalidRequest))
		return
	}
	packID := req.PackID
	if packID == "" {
		packID = r.Header.Get("X-Pack-Id")
	}
	p, err := s.resolvePack(r.Context(), packID)
	if err != nil {
		writeAssetError(w, err)
		return
	}
	out, err := s.PresignR1(r.Context(), p, req, principal)
	if err != nil {
		writeAssetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) handleConfirm(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.resolvePrincipal(w, r)
	if !ok {
		return
	}
	var req struct {
		AssetID   string `json:"asset_id"`
		SHA256    string `json:"sha256"`
		SizeBytes int64  `json:"size_bytes"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeAssetError(w, fmt.Errorf("%w: invalid json body", ErrInvalidRequest))
		return
	}
	ref, err := s.ConfirmR1(r.Context(), req.AssetID, req.SHA256, req.SizeBytes, principal)
	if err != nil {
		writeAssetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ref)
}

func (s *Service) handleUpload(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.resolvePrincipal(w, r)
	if !ok {
		return
	}

	ct := r.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)

	var (
		packID string
		upReq  UploadR2Request
		body   io.Reader
	)

	if strings.HasPrefix(mediaType, "multipart/") {
		mr, err := r.MultipartReader()
		if err != nil {
			writeAssetError(w, fmt.Errorf("%w: invalid multipart stream", ErrInvalidRequest))
			return
		}
		var filePart *multipart.Part
		for {
			part, pErr := mr.NextPart()
			if errors.Is(pErr, io.EOF) {
				break
			}
			if pErr != nil {
				writeAssetError(w, fmt.Errorf("%w: read multipart: %v", ErrInvalidRequest, pErr))
				return
			}
			switch part.FormName() {
			case "pack_id":
				b, _ := io.ReadAll(io.LimitReader(part, 1024))
				packID = strings.TrimSpace(string(b))
				_ = part.Close()
			case "policy_id":
				b, _ := io.ReadAll(io.LimitReader(part, 1024))
				upReq.PolicyID = strings.TrimSpace(string(b))
				_ = part.Close()
			case "workspace_id":
				b, _ := io.ReadAll(io.LimitReader(part, 1024))
				upReq.WorkspaceID = strings.TrimSpace(string(b))
				_ = part.Close()
			case "mime":
				b, _ := io.ReadAll(io.LimitReader(part, 1024))
				upReq.MIME = strings.TrimSpace(string(b))
				_ = part.Close()
			case "file":
				filePart = part
				upReq.FileName = part.FileName()
				if upReq.MIME == "" {
					partCT := normalizeMIME(part.Header.Get("Content-Type"))
					if partCT != "" && partCT != "application/octet-stream" {
						upReq.MIME = partCT
					}
				}
			default:
				_ = part.Close()
			}
			if filePart != nil {
				break
			}
		}
		if filePart == nil {
			writeAssetError(w, fmt.Errorf("%w: missing multipart file field", ErrInvalidRequest))
			return
		}
		defer filePart.Close()
		body = filePart
	} else {
		packID = firstNonEmpty(r.URL.Query().Get("pack_id"), r.Header.Get("X-Pack-Id"))
		upReq = UploadR2Request{
			PackID:      packID,
			PolicyID:    firstNonEmpty(r.URL.Query().Get("policy_id"), r.Header.Get("X-Policy-Id")),
			WorkspaceID: firstNonEmpty(r.URL.Query().Get("workspace_id"), r.Header.Get("X-Workspace-Id")),
			FileName:    firstNonEmpty(r.URL.Query().Get("file_name"), r.Header.Get("X-File-Name")),
			MIME:        firstNonEmpty(r.URL.Query().Get("mime"), mediaType),
			SizeBytes:   r.ContentLength,
		}
		body = r.Body
	}

	if packID == "" {
		packID = firstNonEmpty(r.URL.Query().Get("pack_id"), r.Header.Get("X-Pack-Id"))
	}
	if upReq.PolicyID == "" {
		upReq.PolicyID = firstNonEmpty(r.URL.Query().Get("policy_id"), r.Header.Get("X-Policy-Id"))
	}
	if upReq.WorkspaceID == "" {
		upReq.WorkspaceID = firstNonEmpty(r.URL.Query().Get("workspace_id"), r.Header.Get("X-Workspace-Id"))
	}
	p, err := s.resolvePack(r.Context(), packID)
	if err != nil {
		writeAssetError(w, err)
		return
	}

	ref, err := s.UploadR2(r.Context(), p, upReq, body, principal)
	if err != nil {
		writeAssetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ref)
}

func (s *Service) handlePreview(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.resolvePrincipal(w, r)
	if !ok {
		return
	}
	assetID := r.PathValue("id")
	if strings.TrimSpace(assetID) == "" {
		writeAssetError(w, fmt.Errorf("%w: missing asset id", ErrInvalidRequest))
		return
	}
	previewURL, err := s.GetPreviewURL(r.Context(), assetID, principal)
	if err != nil {
		writeAssetError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"asset_id":           assetID,
		"preview_url":        previewURL,
		"expires_in_seconds": int64(s.cfg.PreviewTTL.Seconds()),
	})
}

func (s *Service) resolvePrincipal(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	if s.cfg.PrincipalResolver == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "principal resolver not configured"})
		return nil, false
	}
	p, err := s.cfg.PrincipalResolver(r)
	if err != nil || p == nil || strings.TrimSpace(p.Sub) == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return nil, false
	}
	return p, true
}

func (s *Service) resolvePack(ctx context.Context, packID string) (*pack.Pack, error) {
	if s.cfg.PackResolver == nil {
		return nil, fmt.Errorf("%w: pack resolver not configured", ErrPolicyNotFound)
	}
	if strings.TrimSpace(packID) == "" {
		return nil, fmt.Errorf("%w: pack_id is required", ErrInvalidRequest)
	}
	p, err := s.cfg.PackResolver(ctx, packID)
	if err != nil || p == nil {
		return nil, fmt.Errorf("%w: pack %q", ErrPolicyNotFound, packID)
	}
	return p, nil
}

func (s *Service) canView(ctx context.Context, ref *AssetRef, viewer *auth.Principal) bool {
	if ref == nil || viewer == nil || strings.TrimSpace(viewer.Sub) == "" {
		return false
	}
	if ref.OwnerID == viewer.Sub {
		return true
	}
	for _, r := range ref.ApprovedReviewers {
		if r == viewer.Sub {
			return true
		}
	}
	if s.cfg.ApproverAuthorizer != nil && s.cfg.ApproverAuthorizer(ctx, ref, viewer) {
		return true
	}
	return false
}

func writeAssetError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrForbiddenAssetOwner):
		status = http.StatusForbidden
	case errors.Is(err, ErrAssetNotFound), errors.Is(err, ErrPolicyNotFound):
		status = http.StatusNotFound
	case errors.Is(err, ErrAssetExpired):
		status = http.StatusGone
	case errors.Is(err, ErrAssetTooLarge):
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, ErrDisallowedMIME),
		errors.Is(err, ErrAssetCountExceeded),
		errors.Is(err, ErrInvalidAssetMode),
		errors.Is(err, ErrInvalidRequest):
		status = http.StatusBadRequest
	case errors.Is(err, ErrPresignFailed):
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func effectiveMaxSize(policy pack.AssetPolicy) int64 {
	if policy.MaxSizeBytes <= 0 || policy.MaxSizeBytes > pack.MaxAssetSizeBytes {
		return pack.MaxAssetSizeBytes
	}
	return policy.MaxSizeBytes
}

func normalizeMIME(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	mediaType, _, err := mime.ParseMediaType(trimmed)
	if err != nil {
		if idx := strings.IndexByte(trimmed, ';'); idx >= 0 {
			trimmed = trimmed[:idx]
		}
		return strings.ToLower(strings.TrimSpace(trimmed))
	}
	return strings.ToLower(strings.TrimSpace(mediaType))
}

func isMIMEAllowed(target string, allowlist []string) bool {
	norm := normalizeMIME(target)
	if norm == "" {
		return false
	}
	for _, allowed := range allowlist {
		a := normalizeMIME(allowed)
		if a == "" {
			continue
		}
		if a == norm {
			return true
		}
		if strings.HasSuffix(a, "/*") {
			prefix := strings.TrimSuffix(a, "*")
			if strings.HasPrefix(norm, prefix) {
				return true
			}
		}
	}
	return false
}

func isDangerousPayload(head []byte, allowlist []string) bool {
	if len(head) >= 2 && head[0] == '#' && head[1] == '!' {
		return true
	}
	if len(head) >= 4 && head[0] == 0x7f && head[1] == 'E' && head[2] == 'L' && head[3] == 'F' {
		return true
	}
	if len(head) >= 2 && head[0] == 'M' && head[1] == 'Z' {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(string(head)))
	if (strings.HasPrefix(lower, "<!doctype html") || strings.HasPrefix(lower, "<html") || strings.Contains(lower, "<script")) &&
		!isMIMEAllowed("text/html", allowlist) {
		return true
	}
	return false
}

func sanitizeSegment(s string) string {
	cleaned := strings.TrimSpace(s)
	cleaned = strings.ReplaceAll(cleaned, "/", "_")
	cleaned = strings.ReplaceAll(cleaned, "\\", "_")
	cleaned = strings.ReplaceAll(cleaned, "..", "_")
	return cleaned
}

func generateAssetID() string {
	return "ast_" + randomHexBytes(12)
}

func randomHexBytes(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strings.Repeat("0", n*2)
	}
	return hex.EncodeToString(b)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
