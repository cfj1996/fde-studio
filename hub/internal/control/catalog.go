package control

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

// StudioPolicy carries Hub-governed desktop Studio compliance flags (e.g. disabling personal BYO AI keys).
// The HMAC-SHA256 Signature allows Studio to verify and enforce cached policy even when offline.
type StudioPolicy struct {
	PolicyID            string    `json:"policy_id,omitempty"`
	AllowPersonalBYOKey bool      `json:"allow_personal_byo_key"`
	Signature           string    `json:"signature"`
	UpdatedBy           string    `json:"updated_by,omitempty"`
	UpdatedAt           time.Time `json:"updated_at,omitempty"`
}

// SignStudioPolicy computes a deterministic HMAC-SHA256 signature over the policy payload.
func SignStudioPolicy(allowPersonalBYOKey bool, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("studio_policy:allow_personal_byo_key=" + strconv.FormatBool(allowPersonalBYOKey)))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyStudioPolicy verifies a StudioPolicy's HMAC-SHA256 signature.
func VerifyStudioPolicy(policy StudioPolicy, secret string) bool {
	if strings.TrimSpace(policy.Signature) == "" || strings.TrimSpace(secret) == "" {
		return false
	}
	expected := SignStudioPolicy(policy.AllowPersonalBYOKey, secret)
	return hmac.Equal([]byte(strings.TrimSpace(policy.Signature)), []byte(expected))
}

// StudioPolicyStore persists the active Hub-wide StudioPolicy.
type StudioPolicyStore interface {
	GetStudioPolicy(ctx context.Context) (*StudioPolicy, error)
	UpsertStudioPolicy(ctx context.Context, policy StudioPolicy) error
}

// InMemoryStudioPolicyStore is a thread-safe in-memory StudioPolicyStore.
type InMemoryStudioPolicyStore struct {
	mu     sync.RWMutex
	policy *StudioPolicy
}

// NewInMemoryStudioPolicyStore constructs an InMemoryStudioPolicyStore with an optional initial policy.
func NewInMemoryStudioPolicyStore(initial *StudioPolicy) *InMemoryStudioPolicyStore {
	var cp *StudioPolicy
	if initial != nil {
		p := *initial
		cp = &p
	}
	return &InMemoryStudioPolicyStore{policy: cp}
}

func (s *InMemoryStudioPolicyStore) GetStudioPolicy(_ context.Context) (*StudioPolicy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.policy == nil {
		return nil, nil
	}
	cp := *s.policy
	return &cp, nil
}

func (s *InMemoryStudioPolicyStore) UpsertStudioPolicy(_ context.Context, policy StudioPolicy) error {
	cp := policy
	if cp.PolicyID == "" {
		cp.PolicyID = "default"
	}
	s.mu.Lock()
	s.policy = &cp
	s.mu.Unlock()
	return nil
}

// CatalogExportItem describes a read-only cross-pack ExportedNode advertised by Hub's read-only catalog.
type CatalogExportItem struct {
	PackID              string                     `json:"pack_id"`
	Version             string                     `json:"version"`
	ExportID            string                     `json:"export_id"`
	Name                string                     `json:"name,omitempty"`
	Description         string                     `json:"description,omitempty"`
	InputSchema         map[string]any             `json:"input_schema,omitempty"`
	OutputSchema        map[string]any             `json:"output_schema,omitempty"`
	RequiredPermissions pack.PermissionRequirement `json:"required_permissions,omitempty"`
	SampleResponse      map[string]any             `json:"sample_response,omitempty"`
	Dependencies        []string                   `json:"dependencies,omitempty"`
}

func (a *API) currentStudioPolicy(ctx context.Context) StudioPolicy {
	allowBYO := true
	if a.cfg.AllowPersonalBYOKey != nil {
		allowBYO = *a.cfg.AllowPersonalBYOKey
	}
	var updatedBy string
	var updatedAt time.Time
	if a.cfg.StudioPolicyStore != nil {
		if stored, err := a.cfg.StudioPolicyStore.GetStudioPolicy(ctx); err == nil && stored != nil {
			allowBYO = stored.AllowPersonalBYOKey
			updatedBy = stored.UpdatedBy
			updatedAt = stored.UpdatedAt
		}
	}
	return StudioPolicy{
		PolicyID:            "default",
		AllowPersonalBYOKey: allowBYO,
		Signature:           SignStudioPolicy(allowBYO, a.cfg.SigningSecret),
		UpdatedBy:           updatedBy,
		UpdatedAt:           updatedAt,
	}
}

// handleCatalogConnectors serves GET /control/v1/catalog/connectors (read-only, zero secrets + signed studio_policy).
func (a *API) handleCatalogConnectors(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	recs, err := a.cfg.ConnectorStore.ListConnectors(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	views := make([]ConnectorView, 0, len(recs))
	for _, rec := range recs {
		views = append(views, a.toConnectorView(rec))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hub_env":       a.cfg.HubEnv,
		"connectors":    views,
		"studio_policy": a.currentStudioPolicy(r.Context()),
	})
}

// handleCatalogExports serves GET /control/v1/catalog/exports (read-only cross-pack exports + lockfile metadata + signed studio_policy).
func (a *API) handleCatalogExports(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	summaries, err := a.cfg.PackStore.ListPacks(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	exports := make([]CatalogExportItem, 0)
	lockedPacks := make(map[string]pack.LockedPack)

	for _, s := range summaries {
		p, err := a.cfg.PackStore.GetActivePack(r.Context(), s.PackID)
		if err != nil || p == nil {
			continue
		}
		deps := make([]string, 0, len(p.PackRefs))
		for _, ref := range p.PackRefs {
			if pid := strings.TrimSpace(ref.PackID); pid != "" {
				deps = append(deps, pid)
			}
		}
		sort.Strings(deps)

		lp := pack.LockedPack{
			PackID:       p.Manifest.ID,
			Version:      p.Manifest.Version,
			Dependencies: deps,
			PackRefs:     p.PackRefs,
			Exports:      make(map[string]pack.LockedExport, len(p.Exports)),
		}

		expIDs := make([]string, 0, len(p.Exports))
		for id := range p.Exports {
			expIDs = append(expIDs, id)
		}
		sort.Strings(expIDs)
		for _, expID := range expIDs {
			exp := p.Exports[expID]
			if exp.ID == "" {
				exp.ID = expID
			}
			exports = append(exports, CatalogExportItem{
				PackID:              p.Manifest.ID,
				Version:             p.Manifest.Version,
				ExportID:            exp.ID,
				Name:                exp.Name,
				Description:         exp.Description,
				InputSchema:         exp.InputSchema,
				OutputSchema:        exp.OutputSchema,
				RequiredPermissions: exp.RequiredPermissions,
				SampleResponse:      exp.SampleResponse,
				Dependencies:        deps,
			})
			lp.Exports[exp.ID] = pack.LockedExport{
				PackID:              p.Manifest.ID,
				ExportID:            exp.ID,
				Version:             p.Manifest.Version,
				Name:                exp.Name,
				Description:         exp.Description,
				InputSchema:         exp.InputSchema,
				OutputSchema:        exp.OutputSchema,
				RequiredPermissions: exp.RequiredPermissions,
				SampleResponse:      exp.SampleResponse,
				Dependencies:        deps,
			}
		}
		lockedPacks[p.Manifest.ID] = lp
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"hub_env":       a.cfg.HubEnv,
		"exports":       exports,
		"packs":         lockedPacks,
		"studio_policy": a.currentStudioPolicy(r.Context()),
	})
}

// handleCatalogKnowledge serves GET /control/v1/catalog/knowledge (read-only live Rule KB docs + revisions + signed studio_policy).
func (a *API) handleCatalogKnowledge(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	docs, err := a.cfg.KnowledgeStore.ListDocs(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hub_env":       a.cfg.HubEnv,
		"docs":          docs,
		"studio_policy": a.currentStudioPolicy(r.Context()),
	})
}

func (a *API) handleGetStudioPolicy(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	writeJSON(w, http.StatusOK, a.currentStudioPolicy(r.Context()))
}

type updateStudioPolicyRequest struct {
	AllowPersonalBYOKey bool `json:"allow_personal_byo_key"`
}

func (a *API) handleUpdateStudioPolicy(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req updateStudioPolicyRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}

	policy := StudioPolicy{
		PolicyID:            "default",
		AllowPersonalBYOKey: req.AllowPersonalBYOKey,
		Signature:           SignStudioPolicy(req.AllowPersonalBYOKey, a.cfg.SigningSecret),
		UpdatedBy:           admin.UserID,
		UpdatedAt:           a.cfg.Now().UTC(),
	}
	if a.cfg.StudioPolicyStore != nil {
		if err := a.cfg.StudioPolicyStore.UpsertStudioPolicy(r.Context(), policy); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "POLICY_UPDATE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "control",
		ActorID:   admin.UserID,
		Action:    "studio_policy_update",
		Outcome:   "ok",
		SanitizedPayload: map[string]any{
			"allow_personal_byo_key": policy.AllowPersonalBYOKey,
		},
	})

	writeJSON(w, http.StatusOK, policy)
}
