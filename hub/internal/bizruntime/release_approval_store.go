package bizruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// --- MemoryStore: GetVersionMeta, RevokeVersion & ReleaseApprovalStore ---

func (m *MemoryStore) GetVersionMeta(_ context.Context, tenantID, packID, version string) (*PackVersionMeta, error) {
	m.mu.RLock()
	rec, ok := m.versions[versionKey{tenantID, packID, version}]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	var revAt *time.Time
	if rec.RevokedAt != nil {
		t := rec.RevokedAt.UTC()
		revAt = &t
	}
	return &PackVersionMeta{
		TenantID:      rec.TenantID,
		PackID:        rec.PackID,
		Version:       rec.Version,
		BundleSHA256:  rec.BundleSHA256,
		SecurityEpoch: rec.SecurityEpoch,
		ReleaseNotes:  rec.ReleaseNotes,
		Prerelease:    rec.Prerelease || IsPrerelease(rec.Version),
		Status:        normalizeVersionStatus(rec.Status),
		RevokedAt:     revAt,
		RevokedBy:     rec.RevokedBy,
		RevokedReason: rec.RevokedReason,
		UploadedBy:    rec.UploadedBy,
		UploadedAt:    rec.UploadedAt,
	}, nil
}

func (m *MemoryStore) RevokeVersion(_ context.Context, tenantID, packID, version, actor, reason string, revokedAt time.Time) error {
	ts := nowOrUTC(revokedAt)
	key := versionKey{tenantID, packID, version}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.versions[key]
	if !ok {
		return ErrNotFound
	}
	rec.Status = VersionStatusRevoked
	rec.RevokedAt = &ts
	rec.RevokedBy = strings.TrimSpace(actor)
	rec.RevokedReason = strings.TrimSpace(reason)
	m.versions[key] = rec
	return nil
}

func (m *MemoryStore) CreateReleaseRequest(_ context.Context, req ReleaseRequest) error {
	if anyBlank(req.ID, req.TenantID, req.PackID, req.Version, req.EnvID) {
		return fmt.Errorf("%w: id, tenant_id, pack_id, version, and env_id are required", ErrInvalidInput)
	}
	req.RequestedAt = nowOrUTC(req.RequestedAt)
	req.CandidateTesters = nonNilSlice(req.CandidateTesters)
	cp, err := jsonClone(req)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.releaseRequests == nil {
		m.releaseRequests = make(map[string]ReleaseRequest)
	}
	m.releaseRequests[req.ID] = cp
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) GetReleaseRequest(_ context.Context, tenantID, id string) (*ReleaseRequest, error) {
	m.mu.RLock()
	req, ok := m.releaseRequests[id]
	m.mu.RUnlock()
	if !ok || req.TenantID != tenantID {
		return nil, ErrNotFound
	}
	return clonePtr(req)
}

func (m *MemoryStore) UpdateReleaseRequest(_ context.Context, req ReleaseRequest) error {
	cp, err := jsonClone(req)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.releaseRequests[req.ID]
	if !ok || existing.TenantID != req.TenantID {
		return ErrNotFound
	}
	m.releaseRequests[req.ID] = cp
	return nil
}

func (m *MemoryStore) ListReleaseRequests(_ context.Context, filter ReleaseRequestFilter) ([]ReleaseRequest, error) {
	m.mu.RLock()
	out, err := collectCloned(m.releaseRequests, func(r ReleaseRequest) bool {
		return r.TenantID == filter.TenantID &&
			(filter.Status == "" || r.Status == filter.Status) &&
			(filter.PackID == "" || r.PackID == filter.PackID) &&
			(filter.EnvID == "" || r.EnvID == filter.EnvID)
	})
	m.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].RequestedAt.Equal(out[j].RequestedAt) {
			return out[i].RequestedAt.After(out[j].RequestedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func (m *MemoryStore) SupersedePendingRequests(_ context.Context, tenantID, packID, envID, exceptID string, reviewedAt time.Time) error {
	ts := nowOrUTC(reviewedAt)
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.releaseRequests {
		if r.TenantID == tenantID && r.PackID == packID && r.EnvID == envID &&
			r.Status == ReleaseStatusPendingReview && r.ID != exceptID {
			r.Status = ReleaseStatusSuperseded
			r.ReviewedAt = &ts
			m.releaseRequests[id] = r
		}
	}
	return nil
}

func (m *MemoryStore) CancelPendingRequestsForVersion(_ context.Context, tenantID, packID, version, reason string, reviewedAt time.Time) error {
	ts := nowOrUTC(reviewedAt)
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.releaseRequests {
		if r.TenantID == tenantID && r.PackID == packID && r.Version == version &&
			r.Status == ReleaseStatusPendingReview {
			r.Status = ReleaseStatusCancelled
			r.ReviewedAt = &ts
			r.DecisionNote = reason
			m.releaseRequests[id] = r
		}
	}
	return nil
}

func (m *MemoryStore) AppendReleaseAudit(_ context.Context, ev ReleaseAuditEvent) error {
	if ev.EventID == "" {
		ev.EventID = newReleaseAuditID()
	}
	ev.CreatedAt = nowOrUTC(ev.CreatedAt)
	cp, err := jsonClone(ev)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.releaseAudits = append(m.releaseAudits, cp)
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) ListReleaseAudits(_ context.Context, filter ReleaseAuditFilter) ([]ReleaseAuditEvent, error) {
	m.mu.RLock()
	out := make([]ReleaseAuditEvent, 0, len(m.releaseAudits))
	for _, ev := range m.releaseAudits {
		if ev.TenantID != filter.TenantID {
			continue
		}
		if filter.PackID != "" && ev.PackID != filter.PackID {
			continue
		}
		cp, err := jsonClone(ev)
		if err != nil {
			m.mu.RUnlock()
			return nil, err
		}
		out = append(out, cp)
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].EventID > out[j].EventID
	})
	limit := filter.Limit
	if limit <= 0 {
		limit = 200
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// --- PostgresStore: GetVersionMeta (ZERO archive_bytes), RevokeVersion & ReleaseApprovalStore ---

func (s *PostgresStore) GetVersionMeta(ctx context.Context, tenantID, packID, version string) (*PackVersionMeta, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT tenant_id, pack_id, version, bundle_sha256, security_epoch,
		       COALESCE(release_notes, ''), COALESCE(prerelease, FALSE),
		       COALESCE(status, 'uploaded'), revoked_at, COALESCE(revoked_by, ''), COALESCE(revoked_reason, ''),
		       uploaded_by, uploaded_at
		  FROM biz_pack_versions
		 WHERE tenant_id = $1 AND pack_id = $2 AND version = $3
	`, tenantID, packID, version)
	var meta PackVersionMeta
	err := row.Scan(
		&meta.TenantID, &meta.PackID, &meta.Version, &meta.BundleSHA256, &meta.SecurityEpoch,
		&meta.ReleaseNotes, &meta.Prerelease,
		&meta.Status, &meta.RevokedAt, &meta.RevokedBy, &meta.RevokedReason,
		&meta.UploadedBy, &meta.UploadedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("bizruntime: get biz_pack_versions meta: %w", err)
	}
	meta.Status = normalizeVersionStatus(meta.Status)
	if !meta.Prerelease {
		meta.Prerelease = IsPrerelease(meta.Version)
	}
	return &meta, nil
}

func (s *PostgresStore) RevokeVersion(ctx context.Context, tenantID, packID, version, actor, reason string, revokedAt time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE biz_pack_versions
		   SET status = 'revoked', revoked_at = $4, revoked_by = $5, revoked_reason = $6
		 WHERE tenant_id = $1 AND pack_id = $2 AND version = $3
	`, tenantID, packID, version, nowOrUTC(revokedAt), strings.TrimSpace(actor), strings.TrimSpace(reason))
	if err != nil {
		return fmt.Errorf("bizruntime: revoke biz_pack_versions: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) CreateReleaseRequest(ctx context.Context, req ReleaseRequest) error {
	testersJSON, _ := json.Marshal(nonNilSlice(req.CandidateTesters))
	diffJSON, _ := json.Marshal(req.DiffSummary)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO biz_release_requests (
			id, tenant_id, pack_id, version, env_id, bundle_sha256, status,
			candidate_only, candidate_testers_json, release_notes, risk_level,
			diff_summary_json, staging_verified, emergency_override, override_reason,
			requested_by, requested_at, reviewed_by, reviewed_at, decision_note
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11,$12::jsonb,$13,$14,$15,$16,$17,$18,$19,$20)
	`, req.ID, req.TenantID, req.PackID, req.Version, req.EnvID, req.BundleSHA256, req.Status,
		req.CandidateOnly, string(testersJSON), req.ReleaseNotes, req.RiskLevel,
		string(diffJSON), req.StagingVerified, req.EmergencyOverride, req.OverrideReason,
		req.RequestedBy, nowOrUTC(req.RequestedAt), req.ReviewedBy, req.ReviewedAt, req.DecisionNote)
	return err
}

func (s *PostgresStore) GetReleaseRequest(ctx context.Context, tenantID, id string) (*ReleaseRequest, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, tenant_id, pack_id, version, env_id, bundle_sha256, status,
		       candidate_only, candidate_testers_json, release_notes, risk_level,
		       diff_summary_json, staging_verified, emergency_override, override_reason,
		       requested_by, requested_at, reviewed_by, reviewed_at, decision_note
		  FROM biz_release_requests
		 WHERE tenant_id = $1 AND id = $2
	`, tenantID, id)
	req, err := scanReleaseRequest(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &req, err
}

func (s *PostgresStore) UpdateReleaseRequest(ctx context.Context, req ReleaseRequest) error {
	testersJSON, _ := json.Marshal(nonNilSlice(req.CandidateTesters))
	diffJSON, _ := json.Marshal(req.DiffSummary)
	tag, err := s.pool.Exec(ctx, `
		UPDATE biz_release_requests
		   SET status = $3, candidate_only = $4, candidate_testers_json = $5::jsonb,
		       release_notes = $6, risk_level = $7, diff_summary_json = $8::jsonb,
		       staging_verified = $9, emergency_override = $10, override_reason = $11,
		       reviewed_by = $12, reviewed_at = $13, decision_note = $14
		 WHERE tenant_id = $1 AND id = $2
	`, req.TenantID, req.ID, req.Status, req.CandidateOnly, string(testersJSON),
		req.ReleaseNotes, req.RiskLevel, string(diffJSON),
		req.StagingVerified, req.EmergencyOverride, req.OverrideReason,
		req.ReviewedBy, req.ReviewedAt, req.DecisionNote)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) ListReleaseRequests(ctx context.Context, filter ReleaseRequestFilter) ([]ReleaseRequest, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, tenant_id, pack_id, version, env_id, bundle_sha256, status,
		       candidate_only, candidate_testers_json, release_notes, risk_level,
		       diff_summary_json, staging_verified, emergency_override, override_reason,
		       requested_by, requested_at, reviewed_by, reviewed_at, decision_note
		  FROM biz_release_requests
		 WHERE tenant_id = $1
		   AND ($2 = '' OR status = $2)
		   AND ($3 = '' OR pack_id = $3)
		   AND ($4 = '' OR env_id = $4)
		 ORDER BY requested_at DESC, id DESC
	`, filter.TenantID, filter.Status, filter.PackID, filter.EnvID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ReleaseRequest, 0)
	for rows.Next() {
		req, err := scanReleaseRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, rows.Err()
}

func (s *PostgresStore) SupersedePendingRequests(ctx context.Context, tenantID, packID, envID, exceptID string, reviewedAt time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE biz_release_requests
		   SET status = 'superseded', reviewed_at = $5
		 WHERE tenant_id = $1 AND pack_id = $2 AND env_id = $3
		   AND status = 'pending_review' AND id <> $4
	`, tenantID, packID, envID, exceptID, nowOrUTC(reviewedAt))
	return err
}

func (s *PostgresStore) CancelPendingRequestsForVersion(ctx context.Context, tenantID, packID, version, reason string, reviewedAt time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE biz_release_requests
		   SET status = 'cancelled', decision_note = $4, reviewed_at = $5
		 WHERE tenant_id = $1 AND pack_id = $2 AND version = $3
		   AND status = 'pending_review'
	`, tenantID, packID, version, reason, nowOrUTC(reviewedAt))
	return err
}

func (s *PostgresStore) AppendReleaseAudit(ctx context.Context, ev ReleaseAuditEvent) error {
	if ev.EventID == "" {
		ev.EventID = newReleaseAuditID()
	}
	detailJSON, _ := json.Marshal(ev.Detail)
	if ev.Detail == nil {
		detailJSON = []byte("{}")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO biz_release_audit_events (
			event_id, tenant_id, pack_id, version, env_id, request_id,
			action, actor, bundle_sha256, risk_level, detail_json, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12)
	`, ev.EventID, ev.TenantID, ev.PackID, ev.Version, ev.EnvID, ev.RequestID,
		ev.Action, ev.Actor, ev.BundleSHA256, ev.RiskLevel, string(detailJSON), nowOrUTC(ev.CreatedAt))
	return err
}

func (s *PostgresStore) ListReleaseAudits(ctx context.Context, filter ReleaseAuditFilter) ([]ReleaseAuditEvent, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT event_id, tenant_id, pack_id, version, env_id, request_id,
		       action, actor, bundle_sha256, risk_level, detail_json, created_at
		  FROM biz_release_audit_events
		 WHERE tenant_id = $1 AND ($2 = '' OR pack_id = $2)
		 ORDER BY created_at DESC, event_id DESC
		 LIMIT $3
	`, filter.TenantID, filter.PackID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ReleaseAuditEvent, 0)
	for rows.Next() {
		var ev ReleaseAuditEvent
		var detailRaw []byte
		if err := rows.Scan(
			&ev.EventID, &ev.TenantID, &ev.PackID, &ev.Version, &ev.EnvID, &ev.RequestID,
			&ev.Action, &ev.Actor, &ev.BundleSHA256, &ev.RiskLevel, &detailRaw, &ev.CreatedAt,
		); err != nil {
			return nil, err
		}
		if len(detailRaw) > 0 {
			_ = json.Unmarshal(detailRaw, &ev.Detail)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func scanReleaseRequest(sc pgRowScanner) (ReleaseRequest, error) {
	var (
		req        ReleaseRequest
		testersRaw []byte
		diffRaw    []byte
	)
	err := sc.Scan(
		&req.ID, &req.TenantID, &req.PackID, &req.Version, &req.EnvID, &req.BundleSHA256, &req.Status,
		&req.CandidateOnly, &testersRaw, &req.ReleaseNotes, &req.RiskLevel,
		&diffRaw, &req.StagingVerified, &req.EmergencyOverride, &req.OverrideReason,
		&req.RequestedBy, &req.RequestedAt, &req.ReviewedBy, &req.ReviewedAt, &req.DecisionNote,
	)
	if err != nil {
		return ReleaseRequest{}, err
	}
	_ = json.Unmarshal(testersRaw, &req.CandidateTesters)
	if req.CandidateTesters == nil {
		req.CandidateTesters = []string{}
	}
	if len(diffRaw) > 0 {
		_ = json.Unmarshal(diffRaw, &req.DiffSummary)
	}
	return req, nil
}
