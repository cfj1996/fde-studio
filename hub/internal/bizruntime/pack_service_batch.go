package bizruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// PackVersionRef identifies one tenant pack version for batch loading.
type PackVersionRef struct {
	PackID  string
	Version string
}

// BatchPackVersionReader is an optional fast-path interface implemented by PackStore backends
// to fetch multiple pack version archives in a single query.
type BatchPackVersionReader interface {
	GetVersionsBatch(ctx context.Context, tenantID string, refs []PackVersionRef) ([]PackVersionRecord, error)
}

// GetVersionsBatch loads the requested versions in one locked read pass on MemoryStore.
func (m *MemoryStore) GetVersionsBatch(_ context.Context, tenantID string, refs []PackVersionRef) ([]PackVersionRecord, error) {
	if anyBlank(tenantID) || len(refs) == 0 {
		return []PackVersionRecord{}, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PackVersionRecord, 0, len(refs))
	seen := make(map[versionKey]struct{}, len(refs))
	for _, ref := range refs {
		k := versionKey{tenantID, ref.PackID, ref.Version}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		rec, ok := m.versions[k]
		if !ok {
			continue
		}
		cp, err := clonePackVersion(rec)
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	return out, nil
}

// GetVersionsBatch fetches all requested (pack_id, version) archives for tenantID in one SQL query.
func (s *PostgresStore) GetVersionsBatch(ctx context.Context, tenantID string, refs []PackVersionRef) ([]PackVersionRecord, error) {
	if anyBlank(tenantID) || len(refs) == 0 {
		return []PackVersionRecord{}, nil
	}
	packIDs := make([]string, 0, len(refs))
	versions := make([]string, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		p := strings.TrimSpace(ref.PackID)
		v := strings.TrimSpace(ref.Version)
		if p == "" || v == "" {
			continue
		}
		key := p + "\x00" + v
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		packIDs = append(packIDs, p)
		versions = append(versions, v)
	}
	if len(packIDs) == 0 {
		return []PackVersionRecord{}, nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT v.tenant_id, v.pack_id, v.version, v.archive_bytes, v.bundle_sha256,
		       v.security_epoch, v.manifest_json, v.attestation_json, v.release_notes, v.prerelease,
		       v.status, v.revoked_at, v.revoked_by, v.revoked_reason, v.uploaded_by, v.uploaded_at
		  FROM biz_pack_versions v
		  JOIN unnest($2::text[], $3::text[]) AS req(pack_id, version)
		    ON v.pack_id = req.pack_id AND v.version = req.version
		 WHERE v.tenant_id = $1
	`, tenantID, packIDs, versions)
	if err != nil {
		return nil, fmt.Errorf("bizruntime: batch query biz_pack_versions: %w", err)
	}
	defer rows.Close()

	out := make([]PackVersionRecord, 0, len(packIDs))
	for rows.Next() {
		rec, err := scanPackVersionRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("bizruntime: scan batch pack version: %w", err)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func scanPackVersionRecord(row pgRowScanner) (PackVersionRecord, error) {
	var rec PackVersionRecord
	var manifestRaw, attRaw []byte
	if err := row.Scan(
		&rec.TenantID, &rec.PackID, &rec.Version, &rec.ArchiveBytes, &rec.BundleSHA256,
		&rec.SecurityEpoch, &manifestRaw, &attRaw, &rec.ReleaseNotes, &rec.Prerelease,
		&rec.Status, &rec.RevokedAt, &rec.RevokedBy, &rec.RevokedReason, &rec.UploadedBy, &rec.UploadedAt,
	); err != nil {
		return PackVersionRecord{}, err
	}
	if len(manifestRaw) > 0 {
		_ = json.Unmarshal(manifestRaw, &rec.Manifest)
	}
	if len(attRaw) > 0 {
		_ = json.Unmarshal(attRaw, &rec.Attestation)
	}
	rec.Status = normalizeVersionStatus(rec.Status)
	return rec, nil
}

// GetVerifiedVersionsBatch resolves a set of (packID, version) pairs for tenantID in O(1) DB round-trips
// using ListVersionSummaries + local LRU cache + a single batched archive fetch for cache misses.
func (s *PackService) GetVerifiedVersionsBatch(ctx context.Context, tenantID string, refs []PackVersionRef) (map[PackVersionRef]*ResolvedPack, error) {
	out := make(map[PackVersionRef]*ResolvedPack, len(refs))
	if anyBlank(tenantID) || len(refs) == 0 {
		return out, nil
	}
	summaries, err := s.packs.ListVersionSummaries(ctx, tenantID, "")
	if err != nil {
		return nil, err
	}
	byRef := make(map[PackVersionRef]PackVersionSummary, len(summaries))
	for _, sum := range summaries {
		byRef[PackVersionRef{PackID: sum.PackID, Version: sum.Version}] = sum
	}

	var misses []PackVersionRef
	for _, ref := range refs {
		sum, ok := byRef[ref]
		if !ok {
			continue
		}
		if sum.Status == VersionStatusRevoked {
			s.EvictVersion(tenantID, ref.PackID, ref.Version, sum.BundleSHA256)
			continue
		}
		key := packCacheKey{tenantID, ref.PackID, ref.Version, sum.BundleSHA256}
		if cached := s.getCached(key); cached != nil {
			out[ref] = &ResolvedPack{
				Pack:         cached.pack,
				Digests:      cached.digests,
				Version:      ref.Version,
				BundleSHA256: sum.BundleSHA256,
			}
			continue
		}
		misses = append(misses, ref)
	}
	if len(misses) == 0 {
		return out, nil
	}

	records, err := s.loadMissingVersionRecords(ctx, tenantID, misses)
	if err != nil {
		return nil, err
	}
	for _, rec := range records {
		if rec.Status == VersionStatusRevoked {
			s.EvictVersion(tenantID, rec.PackID, rec.Version, rec.BundleSHA256)
			continue
		}
		verified, err := bizpack.VerifyAndLoadArchive(rec.ArchiveBytes, s.trustedKeys, s.minSecurityEpoch)
		if err != nil {
			return nil, fmt.Errorf("bizruntime: stored archive verification failed for %s@%s: %w", rec.PackID, rec.Version, err)
		}
		key := packCacheKey{tenantID, rec.PackID, rec.Version, rec.BundleSHA256}
		cached := s.putCached(key, verified.Pack, verified.Digests, int64(len(rec.ArchiveBytes)))
		out[PackVersionRef{PackID: rec.PackID, Version: rec.Version}] = &ResolvedPack{
			Pack:         cached.pack,
			Digests:      cached.digests,
			Version:      rec.Version,
			BundleSHA256: rec.BundleSHA256,
		}
	}
	return out, nil
}

func (s *PackService) loadMissingVersionRecords(ctx context.Context, tenantID string, misses []PackVersionRef) ([]PackVersionRecord, error) {
	if batchReader, ok := s.packs.(BatchPackVersionReader); ok {
		return batchReader.GetVersionsBatch(ctx, tenantID, misses)
	}
	out := make([]PackVersionRecord, 0, len(misses))
	for _, ref := range misses {
		rec, err := s.packs.GetVersion(ctx, tenantID, ref.PackID, ref.Version)
		if err != nil {
			continue
		}
		out = append(out, *rec)
	}
	return out, nil
}
