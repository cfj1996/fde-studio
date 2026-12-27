package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// WidgetCSPHeader enforces strict zero-network isolation for hosted CustomWidgetSlot bundles.
	WidgetCSPHeader = "default-src 'none'; script-src 'self'; connect-src 'none'"
	// MaxWidgetGzipBytes is the hard gzip size ceiling (300 KB) for CustomWidgetSlot bundles.
	MaxWidgetGzipBytes = 300 * 1024
)

// WidgetBundle holds a precompiled, SRI-verified CustomWidgetSlot JS asset hosted by Enterprise Hub.
type WidgetBundle struct {
	PackID        string    `json:"pack_id"`
	Version       string    `json:"version"`
	SlotID        string    `json:"slot_id"`
	BundleJS      []byte    `json:"-"`
	SRIHash       string    `json:"sri_hash"`
	GzipSizeBytes int       `json:"gzip_size_bytes"`
	UploadedBy    string    `json:"uploaded_by,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// WidgetBundleStore persists precompiled widget bundles keyed by (pack_id, version, slot_id).
type WidgetBundleStore interface {
	PutWidgetBundle(ctx context.Context, b WidgetBundle) error
	GetWidgetBundle(ctx context.Context, packID, version, slotID string) (*WidgetBundle, error)
}

// InMemoryWidgetBundleStore is a concurrency-safe in-memory WidgetBundleStore.
type InMemoryWidgetBundleStore struct {
	mu      sync.RWMutex
	bundles map[string]WidgetBundle
}

// NewInMemoryWidgetBundleStore constructs an empty InMemoryWidgetBundleStore.
func NewInMemoryWidgetBundleStore() *InMemoryWidgetBundleStore {
	return &InMemoryWidgetBundleStore{
		bundles: make(map[string]WidgetBundle),
	}
}

func widgetBundleKey(packID, version, slotID string) string {
	return strings.TrimSpace(packID) + "@" + strings.TrimSpace(version) + "/" + strings.TrimSpace(slotID)
}

func (s *InMemoryWidgetBundleStore) PutWidgetBundle(_ context.Context, b WidgetBundle) error {
	if strings.TrimSpace(b.PackID) == "" || strings.TrimSpace(b.Version) == "" || strings.TrimSpace(b.SlotID) == "" {
		return fmt.Errorf("%w: pack_id, version, and slot_id are required", ErrInvalidRequest)
	}
	cp := b
	cp.BundleJS = append([]byte(nil), b.BundleJS...)
	s.mu.Lock()
	s.bundles[widgetBundleKey(b.PackID, b.Version, b.SlotID)] = cp
	s.mu.Unlock()
	return nil
}

func (s *InMemoryWidgetBundleStore) GetWidgetBundle(_ context.Context, packID, version, slotID string) (*WidgetBundle, error) {
	s.mu.RLock()
	b, ok := s.bundles[widgetBundleKey(packID, version, slotID)]
	s.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s@%s/%s", ErrWidgetBundleNotFound, packID, version, slotID)
	}
	cp := b
	cp.BundleJS = append([]byte(nil), b.BundleJS...)
	return &cp, nil
}

// handleServeWidgetBundle serves GET /assets/widgets/{pack_id}/{version}/{slot_id}/bundle.js
// with strict zero-network CSP, nosniff, and SHA-256 SRI integrity headers.
func (a *API) handleServeWidgetBundle(w http.ResponseWriter, r *http.Request) {
	packID := strings.TrimSpace(r.PathValue("pack_id"))
	version := strings.TrimSpace(r.PathValue("version"))
	slotID := strings.TrimSpace(r.PathValue("slot_id"))
	if packID == "" || version == "" || slotID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "pack_id, version, and slot_id are required")
		return
	}

	bundle, err := a.cfg.WidgetBundleStore.GetWidgetBundle(r.Context(), packID, version, slotID)
	if err != nil {
		if errors.Is(err, ErrWidgetBundleNotFound) {
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", "widget bundle not found")
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Content-Security-Policy", WidgetCSPHeader)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Widget-SRI", bundle.SRIHash)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(bundle.BundleJS)
}
