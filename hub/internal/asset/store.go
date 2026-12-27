package asset

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MaxPresignTTL caps R1 Direct-to-OSS presigned PUT URL lifetime (spec §6.7: <= 5m).
	MaxPresignTTL = 5 * time.Minute
	// MaxPreviewTTL caps R2 signed preview URL lifetime (spec §6.7: <= 60s).
	MaxPreviewTTL = 60 * time.Second
	// DefaultR2TTL is the default DLM expiration TTL for R2 ephemeral staging objects.
	DefaultR2TTL = 24 * time.Hour
)

var (
	// ErrAssetNotFound is returned when an asset ID or blob key does not exist.
	ErrAssetNotFound = errors.New("asset: not found")
	// ErrAssetExpired is returned when an asset's DLM TTL has elapsed.
	ErrAssetExpired = errors.New("asset: expired")
	// ErrForbiddenAssetOwner is returned (403) when a caller is neither the asset owner nor an authorized reviewer.
	ErrForbiddenAssetOwner = errors.New("asset: forbidden (caller is not owner or authorized reviewer)")
	// ErrPolicyNotFound is returned when a requested asset_policy is not declared in the pack.
	ErrPolicyNotFound = errors.New("asset: asset policy not found")
	// ErrInvalidAssetMode is returned when an endpoint is called with a policy configured for a different mode.
	ErrInvalidAssetMode = errors.New("asset: invalid asset mode for operation")
	// ErrDisallowedMIME is returned when the MIME type or sniffed content violates policy.AllowedMIMEs.
	ErrDisallowedMIME = errors.New("asset: MIME type not allowed by asset policy")
	// ErrAssetTooLarge is returned (413) when the asset exceeds policy.MaxSizeBytes or pack.MaxAssetSizeBytes.
	ErrAssetTooLarge = errors.New("asset: payload exceeds maximum allowed size")
	// ErrAssetCountExceeded is returned when a workspace reaches policy.MaxCount assets.
	ErrAssetCountExceeded = errors.New("asset: workspace asset count limit exceeded")
	// ErrInvalidRequest is returned for missing or malformed request fields.
	ErrInvalidRequest = errors.New("asset: invalid request")
	// ErrPresignFailed is returned when the downstream business OSS presign API fails.
	ErrPresignFailed = errors.New("asset: downstream presign request failed")
)

// AssetRef is the structured media metadata stored inside Workspace DataModel (never raw Base64).
type AssetRef struct {
	AssetID           string    `json:"asset_id"`
	Mode              string    `json:"mode"`
	Provider          string    `json:"provider,omitempty"`
	Bucket            string    `json:"bucket,omitempty"`
	ObjectKey         string    `json:"object_key"`
	MIME              string    `json:"mime"`
	SHA256            string    `json:"sha256,omitempty"`
	WorkspaceID       string    `json:"workspace_id"`
	Namespace         string    `json:"namespace"`
	OwnerID           string    `json:"owner_id"`
	SizeBytes         int64     `json:"size_bytes"`
	ExpiresAt         time.Time `json:"expires_at"`
	CreatedAt         time.Time `json:"created_at"`
	Confirmed         bool      `json:"confirmed"`
	DirectFinalBucket bool      `json:"direct_final_bucket,omitempty"`
	ApprovedReviewers []string  `json:"approved_reviewers,omitempty"`
}

// PresignRequest asks Hub to broker a short-lived (<=5m) R1 Direct-to-OSS presigned PUT URL.
type PresignRequest struct {
	PackID      string `json:"pack_id,omitempty"`
	PolicyID    string `json:"policy_id"`
	WorkspaceID string `json:"workspace_id"`
	FileName    string `json:"file_name,omitempty"`
	MIME        string `json:"mime"`
	SizeBytes   int64  `json:"size_bytes"`
}

// PresignResponse returns the short-lived presigned upload target and locked headers.
type PresignResponse struct {
	AssetID           string            `json:"asset_id"`
	Mode              string            `json:"mode"`
	UploadURL         string            `json:"upload_url"`
	Method            string            `json:"method"`
	Headers           map[string]string `json:"headers,omitempty"`
	ObjectKey         string            `json:"object_key"`
	ExpiresAt         time.Time         `json:"expires_at"`
	DirectFinalBucket bool              `json:"direct_final_bucket,omitempty"`
}

// UploadR2Request describes metadata for an R2 Hub Ephemeral Staging Bucket upload.
type UploadR2Request struct {
	PackID      string `json:"pack_id,omitempty"`
	PolicyID    string `json:"policy_id"`
	WorkspaceID string `json:"workspace_id"`
	FileName    string `json:"file_name,omitempty"`
	MIME        string `json:"mime"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
}

// AssetStore persists AssetRef metadata with DLM TTL and owner/reviewer ACLs.
type AssetStore interface {
	Save(ctx context.Context, ref *AssetRef) error
	Get(ctx context.Context, assetID string) (*AssetRef, error)
	CountByWorkspace(ctx context.Context, namespace, workspaceID string) (int, error)
	ListByWorkspace(ctx context.Context, namespace, workspaceID string) ([]*AssetRef, error)
	GrantReviewer(ctx context.Context, assetID, reviewerID string) error
	Delete(ctx context.Context, assetID string) error
}

// ObjectBlobStore is the S3/MinIO-compatible binary object storage contract for Mode R2 staging.
type ObjectBlobStore interface {
	Put(ctx context.Context, key, mime string, body io.Reader, size int64) (sha256Hex string, err error)
	Open(ctx context.Context, key string) (io.ReadCloser, string, int64, error)
	SignPreviewURL(ctx context.Context, key string, ttl time.Duration) (string, error)
	Delete(ctx context.Context, key string) error
}

// S3BucketConfig captures configuration parameters for an S3/MinIO/OSS ObjectBlobStore adapter.
type S3BucketConfig struct {
	Endpoint        string `json:"endpoint"`
	Region          string `json:"region"`
	Bucket          string `json:"bucket"`
	AccessKeyID     string `json:"access_key_id,omitempty"`
	SecretAccessKey string `json:"-"`
	UsePathStyle    bool   `json:"use_path_style"`
}

// InMemoryAssetStore is a thread-safe AssetStore for unit tests and local single-node dev mode.
type InMemoryAssetStore struct {
	mu    sync.RWMutex
	items map[string]*AssetRef
	now   func() time.Time
}

// NewInMemoryAssetStore constructs an InMemoryAssetStore using the system clock.
func NewInMemoryAssetStore() *InMemoryAssetStore {
	return NewInMemoryAssetStoreWithClock(time.Now)
}

// NewInMemoryAssetStoreWithClock constructs an InMemoryAssetStore with a custom clock function.
func NewInMemoryAssetStoreWithClock(now func() time.Time) *InMemoryAssetStore {
	if now == nil {
		now = time.Now
	}
	return &InMemoryAssetStore{
		items: make(map[string]*AssetRef),
		now:   now,
	}
}

func (s *InMemoryAssetStore) Save(_ context.Context, ref *AssetRef) error {
	if ref == nil || ref.AssetID == "" {
		return ErrInvalidRequest
	}
	s.mu.Lock()
	s.items[ref.AssetID] = cloneAssetRef(ref)
	s.mu.Unlock()
	return nil
}

func (s *InMemoryAssetStore) Get(_ context.Context, assetID string) (*AssetRef, error) {
	s.mu.RLock()
	ref, ok := s.items[assetID]
	s.mu.RUnlock()
	if !ok {
		return nil, ErrAssetNotFound
	}
	if !ref.ExpiresAt.IsZero() && s.now().After(ref.ExpiresAt) {
		return nil, ErrAssetExpired
	}
	return cloneAssetRef(ref), nil
}

func (s *InMemoryAssetStore) CountByWorkspace(_ context.Context, namespace, workspaceID string) (int, error) {
	now := s.now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, ref := range s.items {
		if ref.Namespace == namespace && ref.WorkspaceID == workspaceID {
			if !ref.ExpiresAt.IsZero() && now.After(ref.ExpiresAt) {
				continue
			}
			count++
		}
	}
	return count, nil
}

func (s *InMemoryAssetStore) ListByWorkspace(_ context.Context, namespace, workspaceID string) ([]*AssetRef, error) {
	now := s.now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*AssetRef
	for _, ref := range s.items {
		if ref.Namespace == namespace && ref.WorkspaceID == workspaceID {
			if !ref.ExpiresAt.IsZero() && now.After(ref.ExpiresAt) {
				continue
			}
			out = append(out, cloneAssetRef(ref))
		}
	}
	return out, nil
}

func (s *InMemoryAssetStore) GrantReviewer(_ context.Context, assetID, reviewerID string) error {
	if reviewerID == "" {
		return ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ref, ok := s.items[assetID]
	if !ok {
		return ErrAssetNotFound
	}
	for _, r := range ref.ApprovedReviewers {
		if r == reviewerID {
			return nil
		}
	}
	ref.ApprovedReviewers = append(ref.ApprovedReviewers, reviewerID)
	return nil
}

func (s *InMemoryAssetStore) Delete(_ context.Context, assetID string) error {
	s.mu.Lock()
	delete(s.items, assetID)
	s.mu.Unlock()
	return nil
}

func cloneAssetRef(r *AssetRef) *AssetRef {
	if r == nil {
		return nil
	}
	cp := *r
	if len(r.ApprovedReviewers) > 0 {
		cp.ApprovedReviewers = make([]string, len(r.ApprovedReviewers))
		copy(cp.ApprovedReviewers, r.ApprovedReviewers)
	}
	return &cp
}

type memBlobEntry struct {
	data   []byte
	mime   string
	sha256 string
}

// InMemoryBlobStore is a thread-safe in-memory ObjectBlobStore supporting HMAC-signed preview URLs.
type InMemoryBlobStore struct {
	baseURL       string
	signingSecret string
	now           func() time.Time

	mu    sync.RWMutex
	blobs map[string]memBlobEntry
}

// NewInMemoryBlobStore creates an InMemoryBlobStore with HMAC-SHA256 preview URL signing.
func NewInMemoryBlobStore(baseURL, signingSecret string, now func() time.Time) *InMemoryBlobStore {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://hub.local"
	}
	if strings.TrimSpace(signingSecret) == "" {
		signingSecret = "dev-ephemeral-preview-secret"
	}
	if now == nil {
		now = time.Now
	}
	return &InMemoryBlobStore{
		baseURL:       strings.TrimRight(baseURL, "/"),
		signingSecret: signingSecret,
		now:           now,
		blobs:         make(map[string]memBlobEntry),
	}
}

func (b *InMemoryBlobStore) Put(_ context.Context, key, mime string, body io.Reader, _ int64) (string, error) {
	if strings.TrimSpace(key) == "" || body == nil {
		return "", ErrInvalidRequest
	}
	h := sha256.New()
	var buf bytes.Buffer
	if _, err := io.Copy(io.MultiWriter(&buf, h), body); err != nil {
		return "", fmt.Errorf("asset: blob put %q: %w", key, err)
	}
	sumHex := hex.EncodeToString(h.Sum(nil))

	b.mu.Lock()
	b.blobs[key] = memBlobEntry{
		data:   buf.Bytes(),
		mime:   mime,
		sha256: sumHex,
	}
	b.mu.Unlock()
	return sumHex, nil
}

func (b *InMemoryBlobStore) Open(_ context.Context, key string) (io.ReadCloser, string, int64, error) {
	b.mu.RLock()
	entry, ok := b.blobs[key]
	b.mu.RUnlock()
	if !ok {
		return nil, "", 0, ErrAssetNotFound
	}
	cp := make([]byte, len(entry.data))
	copy(cp, entry.data)
	return io.NopCloser(bytes.NewReader(cp)), entry.mime, int64(len(cp)), nil
}

func (b *InMemoryBlobStore) SignPreviewURL(_ context.Context, key string, ttl time.Duration) (string, error) {
	b.mu.RLock()
	_, ok := b.blobs[key]
	b.mu.RUnlock()
	if !ok {
		return "", ErrAssetNotFound
	}
	if ttl <= 0 || ttl > MaxPreviewTTL {
		ttl = MaxPreviewTTL
	}
	exp := b.now().Add(ttl).UTC().Unix()
	sig := b.computeSignature(key, exp)
	escapedPath := escapeObjectKeyPath(key)
	return fmt.Sprintf("%s/blobs/%s?exp=%d&sig=%s", b.baseURL, escapedPath, exp, sig), nil
}

// VerifyPreviewSignature validates an HMAC-SHA256 preview URL signature and expiry.
func (b *InMemoryBlobStore) VerifyPreviewSignature(key string, expUnix int64, sig string) bool {
	if b.now().UTC().Unix() > expUnix {
		return false
	}
	expected := b.computeSignature(key, expUnix)
	return hmac.Equal([]byte(sig), []byte(expected))
}

func (b *InMemoryBlobStore) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	delete(b.blobs, key)
	b.mu.Unlock()
	return nil
}

func (b *InMemoryBlobStore) computeSignature(key string, expUnix int64) string {
	mac := hmac.New(sha256.New, []byte(b.signingSecret))
	mac.Write([]byte(key))
	mac.Write([]byte("\n"))
	mac.Write([]byte(strconv.FormatInt(expUnix, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

func escapeObjectKeyPath(key string) string {
	parts := strings.Split(strings.TrimLeft(key, "/"), "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}
