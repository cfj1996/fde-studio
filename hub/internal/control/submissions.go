package control

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

const (
	SubmissionStatusPending  = "pending_review"
	SubmissionStatusApproved = "approved"
	SubmissionStatusRejected = "rejected"

	KnowledgeResolutionKeepLive  = "keep_live"
	KnowledgeResolutionOverwrite = "overwrite"

	// MaxSubmissionArchiveBytes enforces the 20 MiB multipart submission ceiling.
	MaxSubmissionArchiveBytes = pack.MaxAssetSizeBytes
	maxUnpackedArchiveBytes   = 64 * 1024 * 1024 // 64 MiB decompression bomb guard
)

// KnowledgeConflict flags a Rule KB document whose submitted base_revision lags behind the live online revision.
type KnowledgeConflict struct {
	DocID             string `json:"doc_id"`
	Title             string `json:"title,omitempty"`
	BaseRevision      int    `json:"base_revision"`
	LiveRevision      int    `json:"live_revision"`
	LiveContent       string `json:"live_content"`
	SubmittedContent  string `json:"submitted_content"`
	DefaultResolution string `json:"default_resolution"`
}

// SubmissionWidgetArtifact captures a verified precompiled widget bundle extracted from a submitted archive.
type SubmissionWidgetArtifact struct {
	SlotID        string `json:"slot_id"`
	SRIHash       string `json:"sri_hash"`
	GzipSizeBytes int    `json:"gzip_size_bytes"`
	BundleJS      []byte `json:"-"`
}

// PackSubmission represents an FDE draft pack bundle submitted to Hub Admin Console for review and formal versioning.
type PackSubmission struct {
	SubmissionID       string                     `json:"submission_id"`
	PackID             string                     `json:"pack_id"`
	Namespace          string                     `json:"namespace"`
	DraftVersion       string                     `json:"draft_version"`
	Status             string                     `json:"status"`
	SubmittedBy        string                     `json:"submitted_by"`
	SubmittedAt        time.Time                  `json:"submitted_at"`
	ChangeNotes        string                     `json:"change_notes,omitempty"`
	ArchiveSHA256      string                     `json:"archive_sha256"`
	ArchiveSizeBytes   int64                      `json:"archive_size_bytes"`
	ArchiveBytes       []byte                     `json:"-"`
	Pack               *pack.Pack                 `json:"pack,omitempty"`
	Widgets            []SubmissionWidgetArtifact `json:"widgets,omitempty"`
	SimulationSummary  map[string]any             `json:"simulation_summary,omitempty"`
	KnowledgeConflicts []KnowledgeConflict        `json:"knowledge_conflicts,omitempty"`
	FormalVersion      string                     `json:"formal_version,omitempty"`
	TargetEnv          string                     `json:"target_env,omitempty"`
	ReviewedBy         string                     `json:"reviewed_by,omitempty"`
	ReviewReason       string                     `json:"review_reason,omitempty"`
	ReviewedAt         *time.Time                 `json:"reviewed_at,omitempty"`
}

// SubmissionStore persists FDE pack submission records.
type SubmissionStore interface {
	CreateSubmission(ctx context.Context, sub PackSubmission) (*PackSubmission, error)
	GetSubmission(ctx context.Context, id string) (*PackSubmission, error)
	ListSubmissions(ctx context.Context, status string) ([]PackSubmission, error)
	UpdateSubmission(ctx context.Context, sub PackSubmission) (*PackSubmission, error)
}

// InMemorySubmissionStore is a concurrency-safe in-memory SubmissionStore.
type InMemorySubmissionStore struct {
	mu          sync.RWMutex
	submissions map[string]PackSubmission
}

// NewInMemorySubmissionStore constructs an empty InMemorySubmissionStore.
func NewInMemorySubmissionStore() *InMemorySubmissionStore {
	return &InMemorySubmissionStore{
		submissions: make(map[string]PackSubmission),
	}
}

func (s *InMemorySubmissionStore) CreateSubmission(_ context.Context, sub PackSubmission) (*PackSubmission, error) {
	if strings.TrimSpace(sub.SubmissionID) == "" {
		sub.SubmissionID = generateControlID("sub")
	}
	cp, err := cloneSubmission(sub)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.submissions[cp.SubmissionID] = cp
	s.mu.Unlock()
	out, _ := cloneSubmission(cp)
	return &out, nil
}

func (s *InMemorySubmissionStore) GetSubmission(_ context.Context, id string) (*PackSubmission, error) {
	s.mu.RLock()
	sub, ok := s.submissions[strings.TrimSpace(id)]
	s.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrSubmissionNotFound, id)
	}
	cp, err := cloneSubmission(sub)
	if err != nil {
		return nil, err
	}
	return &cp, nil
}

func (s *InMemorySubmissionStore) ListSubmissions(_ context.Context, status string) ([]PackSubmission, error) {
	statusFilter := strings.TrimSpace(status)
	s.mu.RLock()
	list := make([]PackSubmission, 0, len(s.submissions))
	for _, sub := range s.submissions {
		if statusFilter != "" && sub.Status != statusFilter {
			continue
		}
		cp, err := cloneSubmission(sub)
		if err != nil {
			s.mu.RUnlock()
			return nil, err
		}
		list = append(list, cp)
	}
	s.mu.RUnlock()
	sort.Slice(list, func(i, j int) bool {
		if !list[i].SubmittedAt.Equal(list[j].SubmittedAt) {
			return list[i].SubmittedAt.After(list[j].SubmittedAt)
		}
		return list[i].SubmissionID < list[j].SubmissionID
	})
	return list, nil
}

func (s *InMemorySubmissionStore) UpdateSubmission(_ context.Context, sub PackSubmission) (*PackSubmission, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.submissions[sub.SubmissionID]; !ok {
		return nil, fmt.Errorf("%w: %s", ErrSubmissionNotFound, sub.SubmissionID)
	}
	cp, err := cloneSubmission(sub)
	if err != nil {
		return nil, err
	}
	s.submissions[cp.SubmissionID] = cp
	out, _ := cloneSubmission(cp)
	return &out, nil
}

func cloneSubmission(sub PackSubmission) (PackSubmission, error) {
	cp := sub
	if sub.ArchiveBytes != nil {
		cp.ArchiveBytes = append([]byte(nil), sub.ArchiveBytes...)
	}
	if sub.Pack != nil {
		p, err := clonePack(sub.Pack)
		if err != nil {
			return PackSubmission{}, err
		}
		cp.Pack = p
	}
	if sub.Widgets != nil {
		cp.Widgets = make([]SubmissionWidgetArtifact, len(sub.Widgets))
		for i, w := range sub.Widgets {
			cp.Widgets[i] = w
			cp.Widgets[i].BundleJS = append([]byte(nil), w.BundleJS...)
		}
	}
	if sub.KnowledgeConflicts != nil {
		cp.KnowledgeConflicts = append([]KnowledgeConflict(nil), sub.KnowledgeConflicts...)
	}
	if sub.SimulationSummary != nil {
		b, _ := json.Marshal(sub.SimulationSummary)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		cp.SimulationSummary = m
	}
	if sub.ReviewedAt != nil {
		t := *sub.ReviewedAt
		cp.ReviewedAt = &t
	}
	return cp, nil
}

// --- HTTP Handlers for FDE Submissions (/control/v1/submissions/*) ---

func (a *API) handleCreateSubmission(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	// Cap total multipart body to slightly above 20 MiB so metadata fields fit alongside a 20 MiB archive.
	r.Body = http.MaxBytesReader(w, r.Body, MaxSubmissionArchiveBytes+(1<<20))
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErrorJSON(w, http.StatusRequestEntityTooLarge, "SUBMISSION_TOO_LARGE", "submission archive exceeds 20 MiB limit")
			return
		}
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_MULTIPART", "multipart/form-data required: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	var file io.ReadCloser
	var err error
	for _, fieldName := range []string{"bundle", "archive", "file"} {
		f, _, fErr := r.FormFile(fieldName)
		if fErr == nil {
			file = f
			break
		}
	}
	if file == nil {
		writeErrorJSON(w, http.StatusBadRequest, "MISSING_ARCHIVE", "multipart file field 'bundle' (or 'archive'/'file') is required")
		return
	}
	defer file.Close()

	archiveBytes, err := io.ReadAll(io.LimitReader(file, MaxSubmissionArchiveBytes+1))
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "READ_ARCHIVE_FAILED", err.Error())
		return
	}
	if int64(len(archiveBytes)) > MaxSubmissionArchiveBytes {
		writeErrorJSON(w, http.StatusRequestEntityTooLarge, "SUBMISSION_TOO_LARGE", "submission archive exceeds 20 MiB limit")
		return
	}
	if len(archiveBytes) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, "EMPTY_ARCHIVE", "submission archive is empty")
		return
	}

	sum := sha256.Sum256(archiveBytes)
	actualSHA := hex.EncodeToString(sum[:])
	if declaredSHA := strings.TrimSpace(r.FormValue("sha256")); declaredSHA != "" && !strings.EqualFold(declaredSHA, actualSHA) {
		writeErrorJSON(w, http.StatusBadRequest, "CHECKSUM_MISMATCH", fmt.Sprintf("archive sha256 mismatch (declared=%s actual=%s)", declaredSHA, actualSHA))
		return
	}

	tmpDir, err := os.MkdirTemp("", "fde-submission-*")
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "EXTRACT_FAILED", "failed to create temp extraction dir")
		return
	}
	defer os.RemoveAll(tmpDir)

	if err := extractSubmissionTarGz(archiveBytes, tmpDir); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_ARCHIVE", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	p, err := pack.LoadPackFromDir(tmpDir)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_PACK", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	var lock *pack.PackDepsLock
	if l, lErr := pack.LoadPackDepsLock(tmpDir); lErr == nil {
		lock = l
	} else if !errors.Is(lErr, os.ErrNotExist) {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_DEPS_LOCK", a.cfg.Sanitizer.SanitizeError(lErr))
		return
	}

	// Validate submitted draft pack (draft version allowed; formal semver stamped by admin on approve).
	if valErrs := pack.ValidatePackWithOptions(p, pack.ValidateOptions{DraftMode: true, DepsLock: lock}); len(valErrs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":              "PACK_VALIDATION_FAILED",
			"error":             "submitted pack failed static validation",
			"validation_errors": valErrs,
		})
		return
	}

	// Extract and verify any declared CustomWidgetSlot bundles.
	widgets, err := extractAndVerifySubmissionWidgets(p, tmpDir)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "WIDGET_VERIFICATION_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	var simSummary map[string]any
	if rawSim := strings.TrimSpace(r.FormValue("simulation_summary")); rawSim != "" {
		if err := json.Unmarshal([]byte(rawSim), &simSummary); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_SIMULATION_SUMMARY", "simulation_summary must be valid JSON")
			return
		}
	}

	conflicts := a.detectKnowledgeConflicts(r.Context(), p)

	draftVer := strings.TrimSpace(p.Manifest.Version)
	if draftVer == "" {
		draftVer = pack.DraftVersionSentinel
	}

	sub := PackSubmission{
		SubmissionID:       generateControlID("sub"),
		PackID:             p.Manifest.ID,
		Namespace:          p.Manifest.Namespace,
		DraftVersion:       draftVer,
		Status:             SubmissionStatusPending,
		SubmittedBy:        admin.UserID,
		SubmittedAt:        a.cfg.Now().UTC(),
		ChangeNotes:        strings.TrimSpace(r.FormValue("change_notes")),
		ArchiveSHA256:      actualSHA,
		ArchiveSizeBytes:   int64(len(archiveBytes)),
		ArchiveBytes:       archiveBytes,
		Pack:               p,
		Widgets:            widgets,
		SimulationSummary:  simSummary,
		KnowledgeConflicts: conflicts,
	}

	created, err := a.cfg.SubmissionStore.CreateSubmission(r.Context(), sub)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "SUBMISSION_SAVE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace:   created.Namespace,
		PackID:      created.PackID,
		PackVersion: created.DraftVersion,
		ActorID:     admin.UserID,
		Action:      "pack_submission_create",
		Outcome:     created.Status,
		SanitizedPayload: map[string]any{
			"submission_id":  created.SubmissionID,
			"archive_sha256": created.ArchiveSHA256,
			"widget_count":   len(created.Widgets),
			"conflict_count": len(created.KnowledgeConflicts),
		},
	})

	writeJSON(w, http.StatusCreated, map[string]any{
		"submission": created,
		"review_url": "/admin/submissions/" + created.SubmissionID,
	})
}

func (a *API) handleListSubmissions(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	subs, err := a.cfg.SubmissionStore.ListSubmissions(r.Context(), statusFilter)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	for i := range subs {
		if subs[i].Status == SubmissionStatusPending && subs[i].Pack != nil {
			subs[i].KnowledgeConflicts = a.detectKnowledgeConflicts(r.Context(), subs[i].Pack)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"submissions": subs,
	})
}

func (a *API) handleGetSubmission(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "submission id is required")
		return
	}
	sub, err := a.cfg.SubmissionStore.GetSubmission(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrSubmissionNotFound) {
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	if sub.Status == SubmissionStatusPending && sub.Pack != nil {
		sub.KnowledgeConflicts = a.detectKnowledgeConflicts(r.Context(), sub.Pack)
	}
	writeJSON(w, http.StatusOK, sub)
}

type approveSubmissionRequest struct {
	FormalVersion        string            `json:"formal_version"`
	Env                  string            `json:"env,omitempty"`
	Activate             *bool             `json:"activate,omitempty"`
	KnowledgeResolutions map[string]string `json:"knowledge_resolutions,omitempty"`
}

func (a *API) handleApproveSubmission(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "submission id is required")
		return
	}
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req approveSubmissionRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}

	req.FormalVersion = strings.TrimSpace(req.FormalVersion)
	if !pack.IsFormalSemver(req.FormalVersion) {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_VERSION", fmt.Sprintf("formal_version %q must be a valid formal semver (e.g. 1.0.0)", req.FormalVersion))
		return
	}

	targetEnv := strings.TrimSpace(req.Env)
	if targetEnv == "" {
		targetEnv = a.cfg.HubEnv
	}
	if targetEnv != a.cfg.HubEnv {
		writeErrorJSON(w, http.StatusBadRequest, "ENV_MISMATCH", fmt.Sprintf("target env %q does not match hub env %q", targetEnv, a.cfg.HubEnv))
		return
	}

	sub, err := a.cfg.SubmissionStore.GetSubmission(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrSubmissionNotFound) {
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	if sub.Status != SubmissionStatusPending {
		writeErrorJSON(w, http.StatusConflict, "SUBMISSION_ALREADY_REVIEWED", fmt.Sprintf("submission %q is already %s", sub.SubmissionID, sub.Status))
		return
	}
	if sub.Pack == nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INVALID_SUBMISSION", "submission pack payload is missing")
		return
	}

	// Stamp formal semver onto a fresh clone of the submitted pack.
	installPack, err := clonePack(sub.Pack)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "CLONE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	installPack.Manifest.Version = req.FormalVersion

	// Dynamically bind connectors from Hub ConnectorStore when present; otherwise verify inline env match.
	boundPack, bindErr := a.bindPackConnectorsIfPresent(r.Context(), installPack)
	if bindErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":    "CONNECTOR_BINDING_FAILED",
			"error":   a.cfg.Sanitizer.SanitizeError(bindErr),
			"hub_env": a.cfg.HubEnv,
		})
		return
	}
	installPack = boundPack

	// Strict formal install validation (DraftMode: false).
	if valErrs := pack.ValidatePack(installPack); len(valErrs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":              "PACK_VALIDATION_FAILED",
			"error":             "pack failed strict install validation",
			"validation_errors": valErrs,
		})
		return
	}

	// Enforce live cross-pack semver dependency & cycle checks.
	if err := a.cfg.PackStore.ValidateDependencyGraph(r.Context(), installPack); err != nil {
		code := "DEPENDENCY_INVALID"
		if errors.Is(err, ErrDependencyCycle) {
			code = pack.ErrCodeCrossPackCycle
		}
		writeErrorJSON(w, http.StatusBadRequest, code, a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	// Apply Rule KB documents with online-hot-edit precedence (defaulting conflicts to "keep_live").
	knowledgeApplied := make(map[string]string)
	docIDs := make([]string, 0, len(installPack.KnowledgeDocs))
	for docID := range installPack.KnowledgeDocs {
		docIDs = append(docIDs, docID)
	}
	sort.Strings(docIDs)
	for _, docID := range docIDs {
		docSpec := installPack.KnowledgeDocs[docID]
		if docSpec.DocID == "" {
			docSpec.DocID = docID
		}
		liveDoc, getErr := a.cfg.KnowledgeStore.GetDoc(r.Context(), docSpec.DocID)
		resolution := strings.ToLower(strings.TrimSpace(req.KnowledgeResolutions[docSpec.DocID]))

		if getErr != nil {
			// New Rule KB document -> create revision 1.
			_, upErr := a.cfg.KnowledgeStore.UpsertDoc(r.Context(), RuleDocument{
				DocID:               docSpec.DocID,
				Title:               docSpec.Title,
				Content:             docSpec.Content,
				RequiredPermissions: docSpec.RequiredPermissions,
				DataScopes:          docSpec.DataScopes,
				LinkedEntities:      docSpec.LinkedEntities,
				LinkedCapabilities:  docSpec.LinkedCapabilities,
				Anchors:             docSpec.Anchors,
				SourcePackID:        installPack.Manifest.ID,
				UpdatedBy:           admin.UserID,
				UpdatedAt:           a.cfg.Now().UTC(),
			}, KnowledgeSourcePackApprove, fmt.Sprintf("approved from %s@%s", installPack.Manifest.ID, installPack.Manifest.Version))
			if upErr != nil {
				writeErrorJSON(w, http.StatusInternalServerError, "KNOWLEDGE_APPLY_FAILED", a.cfg.Sanitizer.SanitizeError(upErr))
				return
			}
			knowledgeApplied[docSpec.DocID] = "created"
			continue
		}

		// Conflict condition: submitted base_revision lags behind live revision.
		if docSpec.BaseRevision < liveDoc.Revision {
			if resolution == "" {
				resolution = KnowledgeResolutionKeepLive
			}
			if resolution == KnowledgeResolutionOverwrite {
				_, upErr := a.cfg.KnowledgeStore.UpsertDoc(r.Context(), RuleDocument{
					DocID:               docSpec.DocID,
					Title:               docSpec.Title,
					Content:             docSpec.Content,
					RequiredPermissions: docSpec.RequiredPermissions,
					DataScopes:          docSpec.DataScopes,
					LinkedEntities:      docSpec.LinkedEntities,
					LinkedCapabilities:  docSpec.LinkedCapabilities,
					Anchors:             docSpec.Anchors,
					SourcePackID:        installPack.Manifest.ID,
					UpdatedBy:           admin.UserID,
					UpdatedAt:           a.cfg.Now().UTC(),
				}, KnowledgeSourcePackOverwrite, fmt.Sprintf("admin overwrite from %s@%s", installPack.Manifest.ID, installPack.Manifest.Version))
				if upErr != nil {
					writeErrorJSON(w, http.StatusInternalServerError, "KNOWLEDGE_APPLY_FAILED", a.cfg.Sanitizer.SanitizeError(upErr))
					return
				}
				knowledgeApplied[docSpec.DocID] = KnowledgeResolutionOverwrite
			} else {
				// Default: Keep Live online hot-edit untouched!
				knowledgeApplied[docSpec.DocID] = KnowledgeResolutionKeepLive
			}
			continue
		}

		// Non-conflicting update (base_revision >= live.Revision): apply unless explicitly kept live.
		if resolution == KnowledgeResolutionKeepLive {
			knowledgeApplied[docSpec.DocID] = KnowledgeResolutionKeepLive
			continue
		}
		if liveDoc.Content != docSpec.Content || liveDoc.Title != docSpec.Title {
			_, upErr := a.cfg.KnowledgeStore.UpsertDoc(r.Context(), RuleDocument{
				DocID:               docSpec.DocID,
				Title:               docSpec.Title,
				Content:             docSpec.Content,
				RequiredPermissions: docSpec.RequiredPermissions,
				DataScopes:          docSpec.DataScopes,
				LinkedEntities:      docSpec.LinkedEntities,
				LinkedCapabilities:  docSpec.LinkedCapabilities,
				Anchors:             docSpec.Anchors,
				SourcePackID:        installPack.Manifest.ID,
				UpdatedBy:           admin.UserID,
				UpdatedAt:           a.cfg.Now().UTC(),
			}, KnowledgeSourcePackApprove, fmt.Sprintf("updated from %s@%s", installPack.Manifest.ID, installPack.Manifest.Version))
			if upErr != nil {
				writeErrorJSON(w, http.StatusInternalServerError, "KNOWLEDGE_APPLY_FAILED", a.cfg.Sanitizer.SanitizeError(upErr))
				return
			}
			knowledgeApplied[docSpec.DocID] = "updated"
		} else {
			knowledgeApplied[docSpec.DocID] = "unchanged"
		}
	}

	// Store precompiled widget bundles for runtime hosting.
	widgetsStored := make([]string, 0, len(sub.Widgets))
	for _, wa := range sub.Widgets {
		if err := a.cfg.WidgetBundleStore.PutWidgetBundle(r.Context(), WidgetBundle{
			PackID:        installPack.Manifest.ID,
			Version:       installPack.Manifest.Version,
			SlotID:        wa.SlotID,
			BundleJS:      wa.BundleJS,
			SRIHash:       wa.SRIHash,
			GzipSizeBytes: wa.GzipSizeBytes,
			UploadedBy:    admin.UserID,
			CreatedAt:     a.cfg.Now().UTC(),
		}); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "WIDGET_STORE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		widgetsStored = append(widgetsStored, fmt.Sprintf("/assets/widgets/%s/%s/%s/bundle.js", installPack.Manifest.ID, installPack.Manifest.Version, wa.SlotID))
	}

	activate := true
	if req.Activate != nil {
		activate = *req.Activate
	}
	installedRec, err := a.cfg.PackStore.InstallPack(r.Context(), installPack, admin.UserID, activate)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INSTALL_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	reviewedAt := a.cfg.Now().UTC()
	sub.Status = SubmissionStatusApproved
	sub.FormalVersion = installPack.Manifest.Version
	sub.TargetEnv = targetEnv
	sub.ReviewedBy = admin.UserID
	sub.ReviewedAt = &reviewedAt
	updatedSub, err := a.cfg.SubmissionStore.UpdateSubmission(r.Context(), *sub)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "SUBMISSION_UPDATE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace:   installedRec.Namespace,
		PackID:      installedRec.PackID,
		PackVersion: installedRec.Version,
		ActorID:     admin.UserID,
		Action:      "pack_submission_approve",
		Outcome:     "approved",
		SanitizedPayload: map[string]any{
			"submission_id":     updatedSub.SubmissionID,
			"formal_version":    installedRec.Version,
			"env":               targetEnv,
			"knowledge_applied": knowledgeApplied,
			"widgets_stored":    widgetsStored,
		},
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"submission":        updatedSub,
		"installed_pack":    installedRec,
		"knowledge_applied": knowledgeApplied,
		"widgets_stored":    widgetsStored,
	})
}

type rejectSubmissionRequest struct {
	Reason string `json:"reason"`
}

func (a *API) handleRejectSubmission(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "submission id is required")
		return
	}
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req rejectSubmissionRequest
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
			return
		}
	}

	sub, err := a.cfg.SubmissionStore.GetSubmission(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrSubmissionNotFound) {
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	if sub.Status != SubmissionStatusPending {
		writeErrorJSON(w, http.StatusConflict, "SUBMISSION_ALREADY_REVIEWED", fmt.Sprintf("submission %q is already %s", sub.SubmissionID, sub.Status))
		return
	}

	reviewedAt := a.cfg.Now().UTC()
	sub.Status = SubmissionStatusRejected
	sub.ReviewedBy = admin.UserID
	sub.ReviewReason = strings.TrimSpace(req.Reason)
	sub.ReviewedAt = &reviewedAt
	updated, err := a.cfg.SubmissionStore.UpdateSubmission(r.Context(), *sub)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "SUBMISSION_UPDATE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace:   updated.Namespace,
		PackID:      updated.PackID,
		PackVersion: updated.DraftVersion,
		ActorID:     admin.UserID,
		Action:      "pack_submission_reject",
		Outcome:     "rejected",
		SanitizedPayload: map[string]any{
			"submission_id": updated.SubmissionID,
			"reason":        updated.ReviewReason,
		},
	})

	writeJSON(w, http.StatusOK, updated)
}

func (a *API) bindPackConnectorsIfPresent(ctx context.Context, p *pack.Pack) (*pack.Pack, error) {
	// If any connector_ref or inline connector exists in Hub's ConnectorStore, bind via pack.BindPackConnectors.
	hasLive := false
	lookup := func(connectorID string) (pack.SystemConnector, bool) {
		if rec, err := a.cfg.ConnectorStore.GetConnector(ctx, connectorID); err == nil && rec != nil {
			hasLive = true
			return rec.Connector, true
		}
		if c, ok := p.Connectors[connectorID]; ok {
			return c, true
		}
		return pack.SystemConnector{}, false
	}

	// Probe whether any referenced connector is managed in ConnectorStore.
	for _, ref := range p.ConnectorRefs {
		if _, err := a.cfg.ConnectorStore.GetConnector(ctx, strings.TrimSpace(ref)); err == nil {
			hasLive = true
		}
	}
	for id := range p.Connectors {
		if _, err := a.cfg.ConnectorStore.GetConnector(ctx, id); err == nil {
			hasLive = true
		}
	}
	if hasLive || len(p.ConnectorRefs) > 0 {
		return pack.BindPackConnectors(p, a.cfg.HubEnv, lookup)
	}
	if err := pack.ValidateEnvMatch(p, a.cfg.HubEnv); err != nil {
		return nil, err
	}
	return p, nil
}

func (a *API) detectKnowledgeConflicts(ctx context.Context, p *pack.Pack) []KnowledgeConflict {
	if p == nil || a.cfg.KnowledgeStore == nil || len(p.KnowledgeDocs) == 0 {
		return nil
	}
	docIDs := make([]string, 0, len(p.KnowledgeDocs))
	for id := range p.KnowledgeDocs {
		docIDs = append(docIDs, id)
	}
	sort.Strings(docIDs)

	var conflicts []KnowledgeConflict
	for _, id := range docIDs {
		subDoc := p.KnowledgeDocs[id]
		if subDoc.DocID == "" {
			subDoc.DocID = id
		}
		liveDoc, err := a.cfg.KnowledgeStore.GetDoc(ctx, subDoc.DocID)
		if err != nil || liveDoc == nil {
			continue
		}
		if subDoc.BaseRevision < liveDoc.Revision {
			title := subDoc.Title
			if title == "" {
				title = liveDoc.Title
			}
			conflicts = append(conflicts, KnowledgeConflict{
				DocID:             subDoc.DocID,
				Title:             title,
				BaseRevision:      subDoc.BaseRevision,
				LiveRevision:      liveDoc.Revision,
				LiveContent:       liveDoc.Content,
				SubmittedContent:  subDoc.Content,
				DefaultResolution: KnowledgeResolutionKeepLive,
			})
		}
	}
	return conflicts
}

func extractSubmissionTarGz(archiveBytes []byte, destDir string) error {
	gzr, err := gzip.NewReader(bytes.NewReader(archiveBytes))
	if err != nil {
		return fmt.Errorf("open gzip stream: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	cleanDest := filepath.Clean(destDir)
	var totalWritten int64

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}
		name := filepath.ToSlash(strings.TrimSpace(hdr.Name))
		if name == "" || name == "." || name == "./" {
			continue
		}
		// Reject symlinks, absolute paths, path traversal, and local override leakage.
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			return fmt.Errorf("symlinks are forbidden in pack submissions: %q", name)
		}
		if strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
			return fmt.Errorf("illegal archive path %q", name)
		}
		baseLower := strings.ToLower(filepath.Base(name))
		if baseLower == ".fde-local.json" || strings.Contains(baseLower, ".secret") {
			return fmt.Errorf("forbidden local override or secret file %q in submission archive", name)
		}

		target := filepath.Join(cleanDest, filepath.FromSlash(name))
		if !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) && target != cleanDest {
			return fmt.Errorf("archive path escapes destination: %q", name)
		}

		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}

		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		outFile, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		remaining := maxUnpackedArchiveBytes - totalWritten
		if remaining <= 0 {
			_ = outFile.Close()
			return fmt.Errorf("unpacked archive exceeds %d bytes safety cap", maxUnpackedArchiveBytes)
		}
		n, copyErr := io.Copy(outFile, io.LimitReader(tr, remaining+1))
		_ = outFile.Close()
		if copyErr != nil {
			return copyErr
		}
		totalWritten += n
		if totalWritten > maxUnpackedArchiveBytes {
			return fmt.Errorf("unpacked archive exceeds %d bytes safety cap", maxUnpackedArchiveBytes)
		}
	}
	return nil
}

var forbiddenWidgetTokenRes = []struct {
	name string
	re   *regexp.Regexp
}{
	{"fetch", regexp.MustCompile(`\bfetch\s*\(`)},
	{"XMLHttpRequest", regexp.MustCompile(`\bXMLHttpRequest\b`)},
	{"WebSocket", regexp.MustCompile(`\bWebSocket\b`)},
	{"eval", regexp.MustCompile(`\beval\s*\(`)},
	{"new Function", regexp.MustCompile(`\bnew\s+Function\s*\(`)},
}

func extractAndVerifySubmissionWidgets(p *pack.Pack, dir string) ([]SubmissionWidgetArtifact, error) {
	if p == nil || len(p.Surfaces) == 0 {
		return nil, nil
	}
	surfIDs := make([]string, 0, len(p.Surfaces))
	for id := range p.Surfaces {
		surfIDs = append(surfIDs, id)
	}
	sort.Strings(surfIDs)

	seenSlots := make(map[string]bool)
	var artifacts []SubmissionWidgetArtifact

	for _, surfID := range surfIDs {
		surf := p.Surfaces[surfID]
		if surf.CustomWidget == nil {
			continue
		}
		cw := surf.CustomWidget
		rawURL := strings.TrimSpace(cw.URL)
		if !strings.HasPrefix(rawURL, "widget://") {
			return nil, fmt.Errorf("surface %q custom_widget.url %q must start with widget://", surfID, rawURL)
		}
		trimmed := strings.TrimPrefix(rawURL, "widget://")
		parts := strings.SplitN(trimmed, "/", 2)
		slotID := strings.TrimSpace(parts[0])
		fileRel := "bundle.js"
		if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			fileRel = strings.TrimSpace(parts[1])
		}
		if slotID == "" || seenSlots[slotID] {
			continue
		}
		seenSlots[slotID] = true

		candidates := []string{
			filepath.Join(dir, "widgets", slotID, "dist", fileRel),
			filepath.Join(dir, "widgets", slotID, fileRel),
		}
		var bundleBytes []byte
		var found bool
		for _, c := range candidates {
			if b, err := os.ReadFile(c); err == nil {
				bundleBytes = b
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("surface %q widget bundle not found in archive under widgets/%s/dist/%s", surfID, slotID, fileRel)
		}

		// 1. Verify SHA-256 SRI hash
		sum := sha256.Sum256(bundleBytes)
		actualSRI := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
		if strings.TrimSpace(cw.SRIHash) == "" || strings.TrimSpace(cw.SRIHash) != actualSRI {
			return nil, fmt.Errorf("surface %q widget SRI mismatch (declared=%q actual=%q)", surfID, cw.SRIHash, actualSRI)
		}

		// 2. Verify gzip <= 300KB
		var gzBuf bytes.Buffer
		gzw := gzip.NewWriter(&gzBuf)
		_, _ = gzw.Write(bundleBytes)
		_ = gzw.Close()
		limit := int64(MaxWidgetGzipBytes)
		if cw.MaxGzipBytes > 0 && cw.MaxGzipBytes < limit {
			limit = cw.MaxGzipBytes
		}
		if int64(gzBuf.Len()) > limit {
			return nil, fmt.Errorf("surface %q widget gzip size %d exceeds %d bytes", surfID, gzBuf.Len(), limit)
		}

		// 3. Verify zero forbidden APIs
		src := string(bundleBytes)
		for _, pat := range forbiddenWidgetTokenRes {
			if pat.re.MatchString(src) {
				return nil, fmt.Errorf("surface %q widget bundle uses forbidden API %s", surfID, pat.name)
			}
		}

		artifacts = append(artifacts, SubmissionWidgetArtifact{
			SlotID:        slotID,
			SRIHash:       actualSRI,
			GzipSizeBytes: gzBuf.Len(),
			BundleJS:      bundleBytes,
		})
	}
	return artifacts, nil
}
