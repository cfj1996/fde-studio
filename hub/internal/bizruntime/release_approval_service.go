package bizruntime

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// ReleaseApprovalService orchestrates SoD release approval workflows, staging promotion gates,
// high-risk semantic diff acknowledgement, version revocation, and release audit trails.
type ReleaseApprovalService struct {
	stores   *Stores
	packs    *PackService
	releases *ReleaseService
	now      func() time.Time
}

// NewReleaseApprovalService constructs a ReleaseApprovalService.
func NewReleaseApprovalService(stores *Stores, packs *PackService, releases *ReleaseService, now func() time.Time) *ReleaseApprovalService {
	if now == nil {
		now = time.Now
	}
	return &ReleaseApprovalService{
		stores:   stores,
		packs:    packs,
		releases: releases,
		now:      now,
	}
}

// SetReleaseService updates the underlying ReleaseService reference.
func (s *ReleaseApprovalService) SetReleaseService(rel *ReleaseService) {
	if s != nil {
		s.releases = rel
	}
}

// RecordUploadAudit appends an upload event to biz_release_audit_events.
func (s *ReleaseApprovalService) RecordUploadAudit(ctx context.Context, tenantID string, summary *PackVersionSummary, actor string) {
	if s == nil || s.stores == nil || s.stores.ReleaseApprovals == nil || summary == nil {
		return
	}
	_ = s.stores.ReleaseApprovals.AppendReleaseAudit(ctx, ReleaseAuditEvent{
		TenantID:     tenantID,
		PackID:       summary.PackID,
		Version:      summary.Version,
		Action:       ReleaseAuditUpload,
		Actor:        actor,
		BundleSHA256: summary.BundleSHA256,
		Detail: map[string]any{
			"prerelease":    summary.Prerelease,
			"release_notes": summary.ReleaseNotes,
		},
		CreatedAt: s.now().UTC(),
	})
}

// SubmitReleaseRequest creates a pending_review release request with pre-flight diff and staging check.
func (s *ReleaseApprovalService) SubmitReleaseRequest(ctx context.Context, tenantID string, in SubmitReleaseRequestInput, actor string) (*ReleaseRequest, error) {
	if s.stores == nil || s.stores.ReleaseApprovals == nil || s.packs == nil {
		return nil, fmt.Errorf("%w: release approval store not configured", ErrInvalidInput)
	}
	packID := strings.TrimSpace(in.PackID)
	ver := strings.TrimSpace(in.Version)
	if anyBlank(tenantID, packID, ver) {
		return nil, fmt.Errorf("%w: tenant_id, pack_id, and version are required", ErrInvalidInput)
	}
	rawEnv := strings.TrimSpace(in.EnvID)
	if rawEnv == "" {
		rawEnv = EnvClassProd
	}
	envID, envClass, err := NormalizeEnvIDAndClass(rawEnv, "")
	if err != nil {
		return nil, err
	}
	if _, err := ParseSemVer(ver); err != nil {
		return nil, err
	}
	if envClass == EnvClassProd && IsPrerelease(ver) {
		return nil, ErrPrereleaseForbiddenInProd
	}

	meta, err := s.stores.Packs.GetVersionMeta(ctx, tenantID, packID, ver)
	if err != nil {
		return nil, err
	}
	if meta.Status == VersionStatusRevoked {
		return nil, fmt.Errorf("%w: %s@%s", ErrVersionRevoked, packID, ver)
	}

	diffReport, err := s.computePreflightDiff(ctx, tenantID, packID, envID, ver)
	if err != nil {
		return nil, err
	}
	stagingVerified := s.isBundleStagingVerified(ctx, tenantID, packID, meta.BundleSHA256)

	now := s.now().UTC()
	notes := firstNonBlank(in.ReleaseNotes, meta.ReleaseNotes)
	req := ReleaseRequest{
		ID:               newReleaseRequestID(),
		TenantID:         tenantID,
		PackID:           packID,
		Version:          ver,
		EnvID:            envID,
		BundleSHA256:     meta.BundleSHA256,
		Status:           ReleaseStatusPendingReview,
		CandidateOnly:    in.CandidateOnly,
		CandidateTesters: NormalizeStringSlice(in.CandidateTesters),
		ReleaseNotes:     notes,
		RiskLevel:        diffReport.HighestRisk,
		DiffSummary:      diffReport,
		StagingVerified:  stagingVerified,
		RequestedBy:      strings.TrimSpace(actor),
		RequestedAt:      now,
	}
	if err := s.stores.ReleaseApprovals.CreateReleaseRequest(ctx, req); err != nil {
		return nil, err
	}
	_ = s.stores.ReleaseApprovals.AppendReleaseAudit(ctx, ReleaseAuditEvent{
		TenantID:     tenantID,
		PackID:       packID,
		Version:      ver,
		EnvID:        envID,
		RequestID:    req.ID,
		Action:       ReleaseAuditSubmitReview,
		Actor:        req.RequestedBy,
		BundleSHA256: meta.BundleSHA256,
		RiskLevel:    req.RiskLevel,
		Detail: map[string]any{
			"staging_verified": stagingVerified,
			"high_risk_count":  diffReport.HighRiskCount,
			"breaking_count":   diffReport.BreakingCount,
		},
		CreatedAt: now,
	})
	return &req, nil
}

// ApproveReleaseRequest enforces SoD, notes, staging promotion gate, fail-closed diff,
// high-risk confirmation, atomic activation, superseding prior pending requests, and cache invalidation.
func (s *ReleaseApprovalService) ApproveReleaseRequest(ctx context.Context, tenantID, requestID string, in ApproveReleaseInput, reviewer string) (*ReleaseRequest, *PackEnvRelease, error) {
	if s.stores == nil || s.stores.ReleaseApprovals == nil || s.releases == nil {
		return nil, nil, fmt.Errorf("%w: release approval service not configured", ErrInvalidInput)
	}
	if anyBlank(tenantID, requestID, reviewer) {
		return nil, nil, fmt.Errorf("%w: tenant_id, request_id, and reviewer are required", ErrInvalidInput)
	}
	req, err := s.stores.ReleaseApprovals.GetReleaseRequest(ctx, tenantID, requestID)
	if err != nil {
		return nil, nil, err
	}
	if req.Status != ReleaseStatusPendingReview {
		return nil, nil, fmt.Errorf("%w: current status is %q", ErrReleaseStateInvalid, req.Status)
	}

	// Gate 1: Strict Separation of Duties (SoD).
	if strings.EqualFold(strings.TrimSpace(reviewer), strings.TrimSpace(req.RequestedBy)) {
		return nil, nil, ErrSoDViolation
	}

	// Gate 2: Require non-empty release_notes or decision_note.
	effectiveNotes := firstNonBlank(in.ReleaseNotes, req.ReleaseNotes)
	decisionNote := strings.TrimSpace(in.DecisionNote)
	if effectiveNotes == "" && decisionNote == "" {
		return nil, nil, fmt.Errorf("%w: non-empty release_notes or decision_note is required for approval", ErrInvalidInput)
	}

	// Verify immutable version metadata and non-revoked status.
	meta, err := s.stores.Packs.GetVersionMeta(ctx, tenantID, req.PackID, req.Version)
	if err != nil {
		return nil, nil, err
	}
	if meta.Status == VersionStatusRevoked {
		return nil, nil, fmt.Errorf("%w: %s@%s", ErrVersionRevoked, req.PackID, req.Version)
	}
	if req.BundleSHA256 != "" && meta.BundleSHA256 != req.BundleSHA256 {
		return nil, nil, fmt.Errorf("%w: bundle digest mismatch for %s@%s", ErrInvalidInput, req.PackID, req.Version)
	}

	envID, envClass, err := NormalizeEnvIDAndClass(req.EnvID, "")
	if err != nil {
		return nil, nil, err
	}
	if envClass == EnvClassProd && IsPrerelease(req.Version) {
		return nil, nil, ErrPrereleaseForbiddenInProd
	}

	// Gate 3: Staging promotion gate for prod (unless explicit emergency_override with reason).
	stagingVerified := req.StagingVerified || s.isBundleStagingVerified(ctx, tenantID, req.PackID, meta.BundleSHA256)
	if envClass == EnvClassProd && !stagingVerified {
		if !in.EmergencyOverride || strings.TrimSpace(in.OverrideReason) == "" {
			return nil, nil, ErrStagingVerificationNeeded
		}
	}

	// Gate 4: Fail-closed live pre-flight diff against current active version.
	curActive := s.currentActiveVersion(ctx, tenantID, req.PackID, envID)
	diffReport, err := s.computePreflightDiff(ctx, tenantID, req.PackID, envID, req.Version)
	if err != nil {
		return nil, nil, err
	}

	// Gate 5: High-risk changes require explicit confirm_high_risk: true.
	if diffReport.HighRiskCount > 0 && !in.ConfirmHighRisk {
		return nil, nil, &HighRiskConfirmError{
			FromVersion: curActive,
			ToVersion:   req.Version,
			Report:      diffReport,
		}
	}

	// Gate 5.5: Prod capability dependency gate (active provider in prod + lock digest + tenant grant).
	if envClass == EnvClassProd {
		if err := s.verifyProdCapabilityDependencies(ctx, tenantID, req.PackID, req.Version); err != nil {
			return nil, nil, err
		}
	}

	// Gate 6: Atomic activation / candidate deployment + supersede + audit + cache invalidation.
	candidateOnly := req.CandidateOnly
	if in.CandidateOnly != nil {
		candidateOnly = *in.CandidateOnly
	}
	testers := req.CandidateTesters
	if len(in.CandidateTesters) > 0 {
		testers = NormalizeStringSlice(in.CandidateTesters)
	}
	rel, err := s.releases.DeployToEnv(ctx, tenantID, req.PackID, envID, DeployEnvRequest{
		Version:          req.Version,
		CandidateOnly:    candidateOnly,
		CandidateTesters: testers,
		ReleaseNotes:     effectiveNotes,
		ConfirmBreaking:  true,
	}, reviewer)
	if err != nil {
		return nil, nil, err
	}

	now := s.now().UTC()
	req.Status = ReleaseStatusActive
	if candidateOnly {
		req.Status = ReleaseStatusApproved
	}
	req.CandidateOnly = candidateOnly
	req.CandidateTesters = nonNilSlice(testers)
	req.ReleaseNotes = effectiveNotes
	req.RiskLevel = diffReport.HighestRisk
	req.DiffSummary = diffReport
	req.StagingVerified = stagingVerified
	req.EmergencyOverride = in.EmergencyOverride
	req.OverrideReason = strings.TrimSpace(in.OverrideReason)
	req.ReviewedBy = strings.TrimSpace(reviewer)
	req.ReviewedAt = &now
	req.DecisionNote = decisionNote

	if err := s.stores.ReleaseApprovals.UpdateReleaseRequest(ctx, *req); err != nil {
		return nil, nil, err
	}
	_ = s.stores.ReleaseApprovals.SupersedePendingRequests(ctx, tenantID, req.PackID, envID, req.ID, now)
	_ = s.stores.ReleaseApprovals.AppendReleaseAudit(ctx, ReleaseAuditEvent{
		TenantID:     tenantID,
		PackID:       req.PackID,
		Version:      req.Version,
		EnvID:        envID,
		RequestID:    req.ID,
		Action:       ReleaseAuditApprove,
		Actor:        req.ReviewedBy,
		BundleSHA256: meta.BundleSHA256,
		RiskLevel:    req.RiskLevel,
		Detail: map[string]any{
			"requested_by":       req.RequestedBy,
			"staging_verified":   stagingVerified,
			"emergency_override": req.EmergencyOverride,
			"override_reason":    req.OverrideReason,
			"decision_note":      decisionNote,
			"high_risk_count":    diffReport.HighRiskCount,
		},
		CreatedAt: now,
	})
	return req, rel, nil
}

// RejectReleaseRequest transitions a pending release request to rejected with mandatory decision_note.
func (s *ReleaseApprovalService) RejectReleaseRequest(ctx context.Context, tenantID, requestID string, in RejectReleaseInput, reviewer string) (*ReleaseRequest, error) {
	if s.stores == nil || s.stores.ReleaseApprovals == nil {
		return nil, fmt.Errorf("%w: release approval store not configured", ErrInvalidInput)
	}
	note := strings.TrimSpace(in.DecisionNote)
	if note == "" {
		return nil, fmt.Errorf("%w: decision_note is required when rejecting a release request", ErrInvalidInput)
	}
	req, err := s.stores.ReleaseApprovals.GetReleaseRequest(ctx, tenantID, requestID)
	if err != nil {
		return nil, err
	}
	if req.Status != ReleaseStatusPendingReview {
		return nil, fmt.Errorf("%w: current status is %q", ErrReleaseStateInvalid, req.Status)
	}
	now := s.now().UTC()
	req.Status = ReleaseStatusRejected
	req.ReviewedBy = strings.TrimSpace(reviewer)
	req.ReviewedAt = &now
	req.DecisionNote = note
	if err := s.stores.ReleaseApprovals.UpdateReleaseRequest(ctx, *req); err != nil {
		return nil, err
	}
	_ = s.stores.ReleaseApprovals.AppendReleaseAudit(ctx, ReleaseAuditEvent{
		TenantID:     tenantID,
		PackID:       req.PackID,
		Version:      req.Version,
		EnvID:        req.EnvID,
		RequestID:    req.ID,
		Action:       ReleaseAuditReject,
		Actor:        req.ReviewedBy,
		BundleSHA256: req.BundleSHA256,
		RiskLevel:    req.RiskLevel,
		Detail:       map[string]any{"decision_note": note},
		CreatedAt:    now,
	})
	return req, nil
}

// RevokeVersion marks a pack version revoked, cancels pending requests, evicts caches, and audits the revocation.
func (s *ReleaseApprovalService) RevokeVersion(ctx context.Context, tenantID, packID, version string, in RevokeVersionInput, actor string) (*PackVersionMeta, error) {
	reason := strings.TrimSpace(in.Reason)
	if anyBlank(tenantID, packID, version) || reason == "" {
		return nil, fmt.Errorf("%w: tenant_id, pack_id, version, and reason are required", ErrInvalidInput)
	}
	meta, err := s.stores.Packs.GetVersionMeta(ctx, tenantID, packID, version)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	if err := s.stores.Packs.RevokeVersion(ctx, tenantID, packID, version, actor, reason, now); err != nil {
		return nil, err
	}
	if s.stores.ReleaseApprovals != nil {
		_ = s.stores.ReleaseApprovals.CancelPendingRequestsForVersion(ctx, tenantID, packID, version, "version revoked: "+reason, now)
		_ = s.stores.ReleaseApprovals.AppendReleaseAudit(ctx, ReleaseAuditEvent{
			TenantID:     tenantID,
			PackID:       packID,
			Version:      version,
			Action:       ReleaseAuditRevoke,
			Actor:        strings.TrimSpace(actor),
			BundleSHA256: meta.BundleSHA256,
			Detail:       map[string]any{"reason": reason},
			CreatedAt:    now,
		})
	}
	if s.packs != nil {
		s.packs.NotifyCacheInvalidation(ctx, PackCacheInvalidationEvent{
			TenantID:     tenantID,
			PackID:       packID,
			Version:      version,
			BundleSHA256: meta.BundleSHA256,
			Action:       InvalidationActionRevoke,
			EmittedAt:    now,
		})
	}
	return s.stores.Packs.GetVersionMeta(ctx, tenantID, packID, version)
}

// ListReleaseRequests returns release requests matching filter.
func (s *ReleaseApprovalService) ListReleaseRequests(ctx context.Context, filter ReleaseRequestFilter) ([]ReleaseRequest, error) {
	if s.stores == nil || s.stores.ReleaseApprovals == nil {
		return []ReleaseRequest{}, nil
	}
	return s.stores.ReleaseApprovals.ListReleaseRequests(ctx, filter)
}

// ListReleaseAudits returns append-only release audit events matching filter.
func (s *ReleaseApprovalService) ListReleaseAudits(ctx context.Context, filter ReleaseAuditFilter) ([]ReleaseAuditEvent, error) {
	if s.stores == nil || s.stores.ReleaseApprovals == nil {
		return []ReleaseAuditEvent{}, nil
	}
	return s.stores.ReleaseApprovals.ListReleaseAudits(ctx, filter)
}

func (s *ReleaseApprovalService) currentActiveVersion(ctx context.Context, tenantID, packID, envID string) string {
	if s.stores.MultiEnv != nil {
		if rel, err := s.stores.MultiEnv.GetPackEnvRelease(ctx, tenantID, packID, envID); err == nil && rel != nil && rel.ActiveVersion != "" {
			return rel.ActiveVersion
		}
	}
	if envID == EnvClassProd && s.stores.Packs != nil {
		if sl, err := s.stores.Packs.GetSlot(ctx, tenantID, packID); err == nil && sl != nil {
			return sl.ProdVersion
		}
	}
	return ""
}

func (s *ReleaseApprovalService) computePreflightDiff(ctx context.Context, tenantID, packID, envID, targetVersion string) (bizpack.DiffReport, error) {
	curActive := s.currentActiveVersion(ctx, tenantID, packID, envID)
	if curActive == "" || curActive == targetVersion {
		return bizpack.BuildDiffReport(nil), nil
	}
	report, err := s.packs.DiffVersionsReport(ctx, tenantID, packID, curActive, targetVersion)
	if err != nil {
		return bizpack.DiffReport{}, fmt.Errorf("bizruntime: pre-flight diff %s -> %s failed: %w", curActive, targetVersion, err)
	}
	return report, nil
}

func (s *ReleaseApprovalService) isBundleStagingVerified(ctx context.Context, tenantID, packID, bundleSHA256 string) bool {
	if bundleSHA256 == "" {
		return false
	}
	if s.stores.MultiEnv != nil {
		rels, err := s.stores.MultiEnv.ListPackEnvReleases(ctx, tenantID, packID)
		if err == nil {
			for _, rel := range rels {
				if rel.EnvClass != EnvClassStaging && rel.EnvID != EnvClassStaging {
					continue
				}
				for _, ver := range []string{rel.ActiveVersion, rel.PrevVersion} {
					if ver == "" {
						continue
					}
					meta, mErr := s.stores.Packs.GetVersionMeta(ctx, tenantID, packID, ver)
					if mErr == nil && meta != nil && meta.BundleSHA256 == bundleSHA256 && meta.Status != VersionStatusRevoked {
						return true
					}
				}
			}
		}
	}
	if s.stores.ReleaseApprovals != nil {
		audits, err := s.stores.ReleaseApprovals.ListReleaseAudits(ctx, ReleaseAuditFilter{
			TenantID: tenantID, PackID: packID, Limit: 200,
		})
		if err == nil {
			for _, ev := range audits {
				if ev.Action != ReleaseAuditDeploy || ev.BundleSHA256 != bundleSHA256 {
					continue
				}
				_, envClass, nErr := NormalizeEnvIDAndClass(ev.EnvID, "")
				if nErr == nil && envClass == EnvClassStaging {
					return true
				}
			}
		}
	}
	return false
}
