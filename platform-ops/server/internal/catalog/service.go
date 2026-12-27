package catalog

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

var (
	ErrInvalidPack = errors.New("catalog: invalid pack release")
	ErrPackUnknown = errors.New("catalog: pack_id not found")
)

// Service manages official FDE pack publishing and per-tenant entitlement gating.
type Service struct {
	store store.Store
	now   func() time.Time
}

// NewService creates a new catalog Service.
func NewService(st store.Store) *Service {
	return &Service{
		store: st,
		now:   func() time.Time { return time.Now().UTC() },
	}
}

// PublishPack publishes a new official FDE pack release version.
func (s *Service) PublishPack(ctx context.Context, rel store.OfficialPackRelease) (store.OfficialPackRelease, error) {
	rel.PackID = strings.TrimSpace(rel.PackID)
	rel.Version = strings.TrimSpace(rel.Version)
	rel.SHA256 = strings.ToLower(strings.TrimSpace(rel.SHA256))
	rel.MinHubVersion = strings.TrimSpace(rel.MinHubVersion)
	rel.Name = strings.TrimSpace(rel.Name)
	rel.Description = strings.TrimSpace(rel.Description)
	rel.ReleaseNotes = strings.TrimSpace(rel.ReleaseNotes)

	if rel.PackID == "" || rel.Version == "" || rel.MinHubVersion == "" {
		return store.OfficialPackRelease{}, fmt.Errorf("%w: pack_id, version, and min_hub_version are required", ErrInvalidPack)
	}
	if len(rel.SHA256) != 64 {
		return store.OfficialPackRelease{}, fmt.Errorf("%w: sha256 must be a 64-character hex digest", ErrInvalidPack)
	}
	if _, err := hex.DecodeString(rel.SHA256); err != nil {
		return store.OfficialPackRelease{}, fmt.Errorf("%w: sha256 must be valid hex", ErrInvalidPack)
	}
	if rel.Name == "" {
		rel.Name = rel.PackID
	}
	if rel.PublishedAt.IsZero() {
		rel.PublishedAt = s.now().UTC()
	}

	if err := s.store.PublishPackRelease(ctx, rel); err != nil {
		return store.OfficialPackRelease{}, err
	}
	return rel, nil
}

// ListPacks returns all vendor-published official pack releases.
func (s *Service) ListPacks(ctx context.Context) ([]store.OfficialPackRelease, error) {
	return s.store.ListPackReleases(ctx)
}

// SetTenantEntitlement grants or revokes a tenant's entitlement to an official pack.
func (s *Service) SetTenantEntitlement(ctx context.Context, tenantID, packID string, enabled bool, actor string) (store.TenantPackEntitlement, error) {
	tenantID = strings.TrimSpace(tenantID)
	packID = strings.TrimSpace(packID)
	if tenantID == "" || packID == "" {
		return store.TenantPackEntitlement{}, fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidPack)
	}
	if _, err := s.store.GetTenant(ctx, tenantID); err != nil {
		return store.TenantPackEntitlement{}, err
	}

	packs, err := s.store.ListPackReleases(ctx)
	if err != nil {
		return store.TenantPackEntitlement{}, err
	}
	packExists := false
	for _, p := range packs {
		if p.PackID == packID {
			packExists = true
			break
		}
	}
	if !packExists {
		return store.TenantPackEntitlement{}, fmt.Errorf("%w: %s", ErrPackUnknown, packID)
	}

	now := s.now().UTC()
	ent := store.TenantPackEntitlement{
		TenantID:  tenantID,
		PackID:    packID,
		Enabled:   enabled,
		GrantedBy: strings.TrimSpace(actor),
		GrantedAt: now,
		UpdatedAt: now,
	}
	if err := s.store.UpsertTenantEntitlement(ctx, ent); err != nil {
		return store.TenantPackEntitlement{}, err
	}
	return ent, nil
}

// ListTenantEntitlements lists entitlement entries for a tenant.
func (s *Service) ListTenantEntitlements(ctx context.Context, tenantID string) ([]store.TenantPackEntitlement, error) {
	if _, err := s.store.GetTenant(ctx, tenantID); err != nil {
		return nil, err
	}
	return s.store.ListTenantEntitlements(ctx, tenantID)
}

// ListEntitledPacks returns only official pack releases that the given active tenant is explicitly entitled to.
func (s *Service) ListEntitledPacks(ctx context.Context, tenantID string) ([]store.OfficialPackRelease, error) {
	ten, err := s.store.GetTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if ten.Status != store.TenantStatusActive {
		return []store.OfficialPackRelease{}, nil
	}
	ents, err := s.store.ListTenantEntitlements(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool)
	for _, e := range ents {
		if e.TenantID == tenantID && e.Enabled {
			allowed[e.PackID] = true
		}
	}
	if len(allowed) == 0 {
		return []store.OfficialPackRelease{}, nil
	}

	allPacks, err := s.store.ListPackReleases(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.OfficialPackRelease, 0)
	for _, p := range allPacks {
		if allowed[p.PackID] {
			out = append(out, p)
		}
	}
	return out, nil
}
