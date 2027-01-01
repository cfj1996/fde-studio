package bizruntime

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// MaxPackArchiveBytes caps uploaded .fdepack binary size at 20 MiB.
const MaxPackArchiveBytes = 20 * 1024 * 1024

// PackSummaryItem combines a tenant pack slot with all its immutable uploaded versions.
type PackSummaryItem struct {
	PackID           string               `json:"pack_id"`
	ProdVersion      string               `json:"prod_version"`
	PrevProdVersion  string               `json:"prev_prod_version"`
	CandidateVersion string               `json:"candidate_version"`
	CandidateTesters []string             `json:"candidate_testers"`
	UpdatedBy        string               `json:"updated_by"`
	UpdatedAt        time.Time            `json:"updated_at"`
	Versions         []PackVersionSummary `json:"versions"`
}

// ResolvedPack holds the verified parsed BizPack and routing metadata for one employee.
type ResolvedPack struct {
	Pack         *bizpack.Pack
	Digests      bizpack.Digests
	Version      string
	Slot         string
	BundleSHA256 string
}

type packCacheKey struct {
	tenantID     string
	packID       string
	version      string
	bundleSHA256 string
}

type cachedVerifiedPack struct {
	pack    *bizpack.Pack
	digests bizpack.Digests
}

// PackService manages signed .fdepack uploads, candidate staging, promote/rollback, diff, and user routing.
type PackService struct {
	packs            PackStore
	trustedKeys      map[string]ed25519.PublicKey
	minSecurityEpoch int
	now              func() time.Time
	cache            *packLRUCache
	invalidator      *PackCacheInvalidator
}

// NewPackService constructs a PackService with defensively copied Ed25519 trusted keys and bounded LRU cache.
func NewPackService(stores *Stores, trustedKeys map[string]ed25519.PublicKey, minSecurityEpoch int, now func() time.Time) *PackService {
	var packStore PackStore
	if stores != nil {
		packStore = stores.Packs
	}
	if now == nil {
		now = time.Now
	}
	keysCopy := make(map[string]ed25519.PublicKey, len(trustedKeys))
	for kid, pub := range trustedKeys {
		keysCopy[kid] = append(ed25519.PublicKey(nil), pub...)
	}
	return &PackService{
		packs:            packStore,
		trustedKeys:      keysCopy,
		minSecurityEpoch: minSecurityEpoch,
		now:              now,
		cache:            newPackLRUCache(defaultPackCacheMaxEntries, defaultPackCacheMaxBytes),
	}
}

// SetInvalidator attaches a PackCacheInvalidator and registers local LRU eviction on receipt.
func (s *PackService) SetInvalidator(inv *PackCacheInvalidator) {
	s.invalidator = inv
	if inv != nil {
		inv.OnInvalidate(func(ev PackCacheInvalidationEvent) {
			s.EvictVersion(ev.TenantID, ev.PackID, ev.Version, ev.BundleSHA256)
		})
	}
}

// EvictVersion evicts matching entries from the local bounded LRU cache.
func (s *PackService) EvictVersion(tenantID, packID, version, bundleSHA256 string) {
	if s == nil || s.cache == nil {
		return
	}
	s.cache.EvictVersion(tenantID, packID, version, bundleSHA256)
}

// NotifyCacheInvalidation evicts local cache and publishes a multi-pod invalidation event if configured.
func (s *PackService) NotifyCacheInvalidation(ctx context.Context, ev PackCacheInvalidationEvent) {
	if s == nil {
		return
	}
	if ev.EmittedAt.IsZero() {
		ev.EmittedAt = s.now().UTC()
	}
	s.EvictVersion(ev.TenantID, ev.PackID, ev.Version, ev.BundleSHA256)
	if s.invalidator != nil {
		_ = s.invalidator.Publish(ctx, ev)
	}
}

// UploadAndVerifyPack verifies an Ed25519-signed .fdepack archive and stores it immutably per tenant.
func (s *PackService) UploadAndVerifyPack(ctx context.Context, tenantID string, archiveBytes []byte, uploadedBy string) (*PackVersionSummary, error) {
	return s.UploadAndVerifyPackWithNotes(ctx, tenantID, archiveBytes, "", uploadedBy)
}

// UploadAndVerifyPackWithNotes verifies an archive, attaches release notes & prerelease flag, and stores it immutably.
func (s *PackService) UploadAndVerifyPackWithNotes(ctx context.Context, tenantID string, archiveBytes []byte, releaseNotes, uploadedBy string) (*PackVersionSummary, error) {
	if anyBlank(tenantID) {
		return nil, fmt.Errorf("%w: tenant_id is required", ErrInvalidInput)
	}
	if len(archiveBytes) == 0 {
		return nil, fmt.Errorf("%w: archive payload is empty", ErrInvalidInput)
	}
	if len(archiveBytes) > MaxPackArchiveBytes {
		return nil, fmt.Errorf("%w: archive exceeds max size %d bytes", ErrInvalidInput, MaxPackArchiveBytes)
	}

	verified, err := bizpack.VerifyAndLoadArchive(archiveBytes, s.trustedKeys, s.minSecurityEpoch)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if _, err := ParseSemVer(verified.Pack.Manifest.Version); err != nil {
		return nil, err
	}

	rec := PackVersionRecord{
		TenantID:      tenantID,
		PackID:        verified.Pack.Manifest.ID,
		Version:       verified.Pack.Manifest.Version,
		ArchiveBytes:  append([]byte(nil), archiveBytes...),
		BundleSHA256:  verified.Digests.BundleDigest,
		SecurityEpoch: verified.Pack.Manifest.SecurityEpoch,
		Manifest: bizpack.ArchiveManifest{
			APIVersion:    verified.Pack.Manifest.APIVersion,
			PackID:        verified.Pack.Manifest.ID,
			Version:       verified.Pack.Manifest.Version,
			SecurityEpoch: verified.Pack.Manifest.SecurityEpoch,
			Digests:       verified.Digests,
			Features:      append([]string(nil), verified.Features...),
		},
		Attestation:  verified.Attestation,
		ReleaseNotes: strings.TrimSpace(releaseNotes),
		Prerelease:   IsPrerelease(verified.Pack.Manifest.Version),
		Status:       VersionStatusUploaded,
		UploadedBy:   uploadedBy,
		UploadedAt:   s.now().UTC(),
	}
	if err := s.packs.PutVersion(ctx, rec); err != nil {
		return nil, err
	}

	s.putCached(packCacheKey{tenantID, rec.PackID, rec.Version, rec.BundleSHA256}, verified.Pack, verified.Digests, int64(len(archiveBytes)))
	summary := rec.Summary()
	return &summary, nil
}

// ListPacks returns all packs (slot pointers + version metadata summaries without loading archive_bytes).
func (s *PackService) ListPacks(ctx context.Context, tenantID string) ([]PackSummaryItem, error) {
	if anyBlank(tenantID) {
		return nil, fmt.Errorf("%w: tenant_id is required", ErrInvalidInput)
	}
	slots, err := s.packs.ListSlots(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	versions, err := s.packs.ListVersionSummaries(ctx, tenantID, "")
	if err != nil {
		return nil, err
	}

	byPack := make(map[string]*PackSummaryItem, len(slots))
	for _, sl := range slots {
		testers := append([]string(nil), sl.CandidateTesters...)
		if testers == nil {
			testers = []string{}
		}
		byPack[sl.PackID] = &PackSummaryItem{
			PackID:           sl.PackID,
			ProdVersion:      sl.ProdVersion,
			PrevProdVersion:  sl.PrevProdVersion,
			CandidateVersion: sl.CandidateVersion,
			CandidateTesters: testers,
			UpdatedBy:        sl.UpdatedBy,
			UpdatedAt:        sl.UpdatedAt,
			Versions:         []PackVersionSummary{},
		}
	}
	for _, ver := range versions {
		item, ok := byPack[ver.PackID]
		if !ok {
			item = &PackSummaryItem{
				PackID:           ver.PackID,
				CandidateTesters: []string{},
				Versions:         []PackVersionSummary{},
			}
			byPack[ver.PackID] = item
		}
		item.Versions = append(item.Versions, ver)
	}

	out := make([]PackSummaryItem, 0, len(byPack))
	for _, item := range byPack {
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PackID < out[j].PackID })
	return out, nil
}

// AssignCandidate stages version in the candidate slot for explicit testers without affecting prod.
func (s *PackService) AssignCandidate(ctx context.Context, tenantID, packID, version string, testers []string, actor string) (*TenantPackSlot, error) {
	if anyBlank(tenantID, packID, version) {
		return nil, fmt.Errorf("%w: tenant_id, pack_id, and version are required", ErrInvalidInput)
	}
	normTesters := NormalizeStringSlice(testers)
	if len(normTesters) == 0 {
		return nil, fmt.Errorf("%w: at least one candidate tester is required", ErrInvalidInput)
	}
	meta, err := s.packs.GetVersionMeta(ctx, tenantID, packID, version)
	if err != nil {
		return nil, err
	}
	if meta.Status == VersionStatusRevoked {
		return nil, fmt.Errorf("%w: %s@%s", ErrVersionRevoked, packID, version)
	}

	slot, err := s.packs.GetSlot(ctx, tenantID, packID)
	if errors.Is(err, ErrNotFound) {
		slot = &TenantPackSlot{TenantID: tenantID, PackID: packID}
	} else if err != nil {
		return nil, err
	}
	slot.CandidateVersion = version
	slot.CandidateTesters = normTesters
	slot.UpdatedBy = actor
	slot.UpdatedAt = s.now().UTC()
	if err := s.packs.SaveSlot(ctx, *slot); err != nil {
		return nil, err
	}
	return slot, nil
}

// PromoteCandidate promotes candidate_version to prod_version, archiving prior prod in prev_prod_version.
func (s *PackService) PromoteCandidate(ctx context.Context, tenantID, packID, actor string) (*TenantPackSlot, error) {
	if anyBlank(tenantID, packID) {
		return nil, fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	slot, err := s.packs.GetSlot(ctx, tenantID, packID)
	if err != nil {
		return nil, err
	}
	cand := strings.TrimSpace(slot.CandidateVersion)
	if cand == "" {
		return nil, fmt.Errorf("%w: no candidate version to promote", ErrInvalidInput)
	}
	if IsPrerelease(cand) {
		return nil, ErrPrereleaseForbiddenInProd
	}
	meta, err := s.packs.GetVersionMeta(ctx, tenantID, packID, cand)
	if err != nil {
		return nil, err
	}
	if meta.Status == VersionStatusRevoked {
		return nil, fmt.Errorf("%w: %s@%s", ErrVersionRevoked, packID, cand)
	}
	if slot.ProdVersion != "" && slot.ProdVersion != cand {
		slot.PrevProdVersion = slot.ProdVersion
	}
	slot.ProdVersion = cand
	slot.CandidateVersion = ""
	slot.CandidateTesters = []string{}
	slot.UpdatedBy = actor
	slot.UpdatedAt = s.now().UTC()
	if err := s.packs.SaveSlot(ctx, *slot); err != nil {
		return nil, err
	}
	s.NotifyCacheInvalidation(ctx, PackCacheInvalidationEvent{
		TenantID: tenantID, PackID: packID, Version: cand, BundleSHA256: meta.BundleSHA256, Action: InvalidationActionActivate,
	})
	return slot, nil
}

// RollbackProd restores prev_prod_version to prod_version, returning ErrNoPreviousVersion if unavailable.
func (s *PackService) RollbackProd(ctx context.Context, tenantID, packID, actor string) (*TenantPackSlot, error) {
	if anyBlank(tenantID, packID) {
		return nil, fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	slot, err := s.packs.GetSlot(ctx, tenantID, packID)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNoPreviousVersion
	}
	if err != nil {
		return nil, err
	}
	prev := strings.TrimSpace(slot.PrevProdVersion)
	if prev == "" {
		return nil, ErrNoPreviousVersion
	}
	meta, err := s.packs.GetVersionMeta(ctx, tenantID, packID, prev)
	if err != nil {
		return nil, err
	}
	if meta.Status == VersionStatusRevoked {
		return nil, fmt.Errorf("%w: %s@%s", ErrVersionRevoked, packID, prev)
	}
	slot.ProdVersion = prev
	slot.PrevProdVersion = ""
	slot.UpdatedBy = actor
	slot.UpdatedAt = s.now().UTC()
	if err := s.packs.SaveSlot(ctx, *slot); err != nil {
		return nil, err
	}
	s.NotifyCacheInvalidation(ctx, PackCacheInvalidationEvent{
		TenantID: tenantID, PackID: packID, Version: prev, BundleSHA256: meta.BundleSHA256, Action: InvalidationActionRollback,
	})
	return slot, nil
}

// DiffVersions computes resource-level differences between two uploaded versions of a tenant pack.
func (s *PackService) DiffVersions(ctx context.Context, tenantID, packID, fromVer, toVer string) ([]bizpack.DiffChange, error) {
	if anyBlank(tenantID, packID, fromVer, toVer) {
		return nil, fmt.Errorf("%w: tenant_id, pack_id, from, and to versions are required", ErrInvalidInput)
	}
	fromPack, _, err := s.loadVerifiedPack(ctx, tenantID, packID, fromVer)
	if err != nil {
		return nil, err
	}
	toPack, _, err := s.loadVerifiedPack(ctx, tenantID, packID, toVer)
	if err != nil {
		return nil, err
	}
	changes := bizpack.Diff(fromPack.pack, toPack.pack)
	if changes == nil {
		return []bizpack.DiffChange{}, nil
	}
	return changes, nil
}

// DiffVersionsReport computes semantic changes and aggregate high-risk classification between two versions.
func (s *PackService) DiffVersionsReport(ctx context.Context, tenantID, packID, fromVer, toVer string) (bizpack.DiffReport, error) {
	changes, err := s.DiffVersions(ctx, tenantID, packID, fromVer, toVer)
	if err != nil {
		return bizpack.DiffReport{}, err
	}
	return bizpack.BuildDiffReport(changes), nil
}

// ResolvePackForUser resolves candidate vs prod slot for fdeUserID and returns the verified parsed pack.
func (s *PackService) ResolvePackForUser(ctx context.Context, tenantID, packID, fdeUserID string) (*ResolvedPack, error) {
	if anyBlank(tenantID, packID) {
		return nil, fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	slot, err := s.packs.GetSlot(ctx, tenantID, packID)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNoActiveVersion
	}
	if err != nil {
		return nil, err
	}
	ver, slotName, err := ResolveRoute(slot, fdeUserID)
	if err != nil {
		return nil, err
	}
	cached, sha, err := s.loadVerifiedPack(ctx, tenantID, packID, ver)
	if err != nil {
		return nil, err
	}
	return &ResolvedPack{
		Pack:         cached.pack,
		Digests:      cached.digests,
		Version:      ver,
		Slot:         slotName,
		BundleSHA256: sha,
	}, nil
}

// GetVerifiedVersion loads and verifies one specific pack version for tenantID (cache-backed).
func (s *PackService) GetVerifiedVersion(ctx context.Context, tenantID, packID, version string) (*ResolvedPack, error) {
	if anyBlank(tenantID, packID, version) {
		return nil, fmt.Errorf("%w: tenant_id, pack_id, and version are required", ErrInvalidInput)
	}
	cached, sha, err := s.loadVerifiedPack(ctx, tenantID, packID, version)
	if err != nil {
		return nil, err
	}
	return &ResolvedPack{
		Pack:         cached.pack,
		Digests:      cached.digests,
		Version:      version,
		BundleSHA256: sha,
	}, nil
}

func (s *PackService) loadVerifiedPack(ctx context.Context, tenantID, packID, version string) (*cachedVerifiedPack, string, error) {
	meta, err := s.packs.GetVersionMeta(ctx, tenantID, packID, version)
	if err != nil {
		return nil, "", err
	}
	if meta.Status == VersionStatusRevoked {
		s.EvictVersion(tenantID, packID, version, meta.BundleSHA256)
		return nil, "", fmt.Errorf("%w: %s@%s", ErrVersionRevoked, packID, version)
	}
	key := packCacheKey{tenantID, packID, version, meta.BundleSHA256}
	if cached := s.getCached(key); cached != nil {
		return cached, meta.BundleSHA256, nil
	}
	rec, err := s.packs.GetVersion(ctx, tenantID, packID, version)
	if err != nil {
		return nil, "", err
	}
	if rec.Status == VersionStatusRevoked {
		s.EvictVersion(tenantID, packID, version, rec.BundleSHA256)
		return nil, "", fmt.Errorf("%w: %s@%s", ErrVersionRevoked, packID, version)
	}
	verified, err := bizpack.VerifyAndLoadArchive(rec.ArchiveBytes, s.trustedKeys, s.minSecurityEpoch)
	if err != nil {
		return nil, "", fmt.Errorf("bizruntime: stored archive verification failed: %w", err)
	}
	cached := s.putCached(key, verified.Pack, verified.Digests, int64(len(rec.ArchiveBytes)))
	return cached, rec.BundleSHA256, nil
}

func (s *PackService) getCached(key packCacheKey) *cachedVerifiedPack {
	val, _ := s.cache.Get(key)
	return val
}

func (s *PackService) putCached(key packCacheKey, p *bizpack.Pack, d bizpack.Digests, sizeBytes int64) *cachedVerifiedPack {
	s.cache.Put(key, p, d, sizeBytes)
	val, _ := s.cache.Get(key)
	return val
}
