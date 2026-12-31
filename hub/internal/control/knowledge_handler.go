package control

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

func (a *API) knowledgeService() *KnowledgeService {
	return NewKnowledgeService(a.cfg.KnowledgeStore, a.cfg.Now)
}

func parseKnowledgeListFilter(r *http.Request, admin *AdminPrincipal) KnowledgeListFilter {
	q := r.URL.Query()
	return KnowledgeListFilter{
		TenantID: normalizeTenantID(admin.TenantID),
		Scope:    strings.TrimSpace(q.Get("scope")),
		Category: strings.TrimSpace(q.Get("category")),
		Query:    strings.TrimSpace(q.Get("q")),
	}
}

func (a *API) handleCatalogKnowledgeTenant(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	docs, err := a.knowledgeService().ListDocs(r.Context(), parseKnowledgeListFilter(r, admin))
	if err != nil {
		if errors.Is(err, ErrInvalidRequest) {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hub_env":       a.cfg.HubEnv,
		"docs":          docs,
		"studio_policy": a.currentStudioPolicy(r.Context()),
	})
}

func (a *API) handleListKnowledgeDocs(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	docs, err := a.knowledgeService().ListDocs(r.Context(), parseKnowledgeListFilter(r, admin))
	if err != nil {
		if errors.Is(err, ErrInvalidRequest) {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"docs": docs})
}

func (a *API) handleGetKnowledgeDoc(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	docID := strings.TrimSpace(r.PathValue("doc_id"))
	if docID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "doc_id is required")
		return
	}
	doc, err := a.knowledgeService().GetDoc(r.Context(), admin.TenantID, docID)
	if err != nil {
		if errors.Is(err, ErrKnowledgeDocNotFound) {
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

type upsertKnowledgeDocRequest struct {
	Scope               string                `json:"scope,omitempty"`
	Category            string                `json:"category,omitempty"`
	OverridePolicy      string                `json:"override_policy,omitempty"`
	Title               string                `json:"title"`
	Content             string                `json:"content"`
	RequiredPermissions PermissionRequirement `json:"required_permissions"`
	DataScopes          []string              `json:"data_scopes,omitempty"`
	LinkedEntities      []string              `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string              `json:"linked_capabilities,omitempty"`
	Anchors             []string              `json:"anchors,omitempty"`
	ChangeNote          string                `json:"change_note,omitempty"`
}

func (a *API) handleUpsertKnowledgeDoc(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	docID := strings.TrimSpace(r.PathValue("doc_id"))
	if docID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "doc_id is required")
		return
	}
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req upsertKnowledgeDocRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}

	tenantID := normalizeTenantID(admin.TenantID)
	reqPerms := req.RequiredPermissions
	var existing *RuleDocument
	if ex, err := a.cfg.KnowledgeStore.GetDocByTenant(r.Context(), tenantID, docID); err == nil {
		existing = ex
	}
	if len(reqPerms.QualifiedKeys()) == 0 && existing != nil {
		reqPerms = existing.RequiredPermissions
	}
	if len(reqPerms.QualifiedKeys()) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, ErrCodeKnowledgeMissingPermissions, "knowledge doc must declare required_permissions")
		return
	}

	doc := mergeUpsertDocFields(tenantID, docID, admin.UserID, req, reqPerms, existing)
	doc.UpdatedAt = a.cfg.Now().UTC()
	updated, err := a.cfg.KnowledgeStore.UpsertDoc(r.Context(), doc, KnowledgeSourceOnlineHotEdit, req.ChangeNote)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "KNOWLEDGE_UPSERT_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func mergeUpsertDocFields(tenantID, docID, userID string, req upsertKnowledgeDocRequest, reqPerms PermissionRequirement, ex *RuleDocument) RuleDocument {
	pickStr := func(v, fallback string) string {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
		return fallback
	}
	pickSlice := func(v, fallback []string) []string {
		if v != nil {
			return v
		}
		return fallback
	}
	var exScope, exCat, exPol, exTitle string
	var exScopes, exEnt, exCaps, exAnch []string
	if ex != nil {
		exScope, exCat, exPol, exTitle = ex.Scope, ex.Category, ex.OverridePolicy, ex.Title
		exScopes, exEnt, exCaps, exAnch = ex.DataScopes, ex.LinkedEntities, ex.LinkedCapabilities, ex.Anchors
	}
	return RuleDocument{
		TenantID:            tenantID,
		DocID:               docID,
		Scope:               pickStr(req.Scope, exScope),
		Category:            pickStr(req.Category, exCat),
		OverridePolicy:      pickStr(req.OverridePolicy, exPol),
		Title:               pickStr(req.Title, exTitle),
		Content:             req.Content,
		RequiredPermissions: reqPerms,
		DataScopes:          pickSlice(req.DataScopes, exScopes),
		LinkedEntities:      pickSlice(req.LinkedEntities, exEnt),
		LinkedCapabilities:  pickSlice(req.LinkedCapabilities, exCaps),
		Anchors:             pickSlice(req.Anchors, exAnch),
		UpdatedBy:           userID,
	}
}

func (a *API) handleListKnowledgeRevisions(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	docID := strings.TrimSpace(r.PathValue("doc_id"))
	if docID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "doc_id is required")
		return
	}
	revs, err := a.knowledgeService().ListRevisions(r.Context(), admin.TenantID, docID)
	if err != nil {
		if errors.Is(err, ErrKnowledgeDocNotFound) {
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"doc_id": docID, "revisions": revs})
}

func (a *API) handleGetKnowledgeDocImpact(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	docID := strings.TrimSpace(r.PathValue("doc_id"))
	if docID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "doc_id is required")
		return
	}
	impact, err := a.knowledgeService().GetDocImpact(r.Context(), admin.TenantID, docID)
	if err != nil {
		if errors.Is(err, ErrKnowledgeDocNotFound) {
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, impact)
}

type createKnowledgeDraftRequest struct {
	DocID               string                `json:"doc_id"`
	BaseRevision        int                   `json:"base_revision"`
	Title               string                `json:"title"`
	Category            string                `json:"category,omitempty"`
	OverridePolicy      string                `json:"override_policy,omitempty"`
	Content             string                `json:"content"`
	RequiredPermissions PermissionRequirement `json:"required_permissions"`
	DataScopes          []string              `json:"data_scopes,omitempty"`
	LinkedEntities      []string              `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string              `json:"linked_capabilities,omitempty"`
	ChangeNote          string                `json:"change_note,omitempty"`
}

func (a *API) handleCreateKnowledgeDraft(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req createKnowledgeDraftRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	draft, err := a.knowledgeService().SubmitDraft(r.Context(), admin.TenantID, admin.UserID, SubmitDraftInput{
		DocID:               req.DocID,
		BaseRevision:        req.BaseRevision,
		Title:               req.Title,
		Category:            req.Category,
		OverridePolicy:      req.OverridePolicy,
		Content:             req.Content,
		RequiredPermissions: req.RequiredPermissions,
		DataScopes:          req.DataScopes,
		LinkedEntities:      req.LinkedEntities,
		LinkedCapabilities:  req.LinkedCapabilities,
		ChangeNote:          req.ChangeNote,
	})
	if err != nil {
		if errors.Is(err, ErrInvalidRequest) {
			code := "INVALID_REQUEST"
			if strings.Contains(err.Error(), ErrCodeKnowledgeMissingPermissions) {
				code = ErrCodeKnowledgeMissingPermissions
			}
			writeErrorJSON(w, http.StatusBadRequest, code, a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"draft_id":      draft.DraftID,
		"status":        draft.Status,
		"doc_id":        draft.DocID,
		"base_revision": draft.BaseRevision,
		"draft":         draft,
	})
}

func (a *API) handleListKnowledgeDrafts(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	drafts, err := a.knowledgeService().ListDrafts(r.Context(), admin.TenantID, strings.TrimSpace(r.URL.Query().Get("status")))
	if err != nil {
		if errors.Is(err, ErrInvalidRequest) {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"drafts": drafts})
}

func (a *API) handleApproveKnowledgeDraft(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	draftID := strings.TrimSpace(r.PathValue("draft_id"))
	if draftID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "draft_id is required")
		return
	}
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req struct {
		ReviewComment         string `json:"review_comment,omitempty"`
		ForceOverwriteIfStale bool   `json:"force_overwrite_if_stale,omitempty"`
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
			return
		}
	}
	doc, draft, err := a.knowledgeService().ApproveDraft(r.Context(), admin.TenantID, draftID, admin.UserID, req.ReviewComment, req.ForceOverwriteIfStale)
	if err != nil {
		var conflictErr *DraftConflictError
		switch {
		case errors.As(err, &conflictErr):
			writeJSON(w, http.StatusConflict, map[string]any{
				"code":          "KNOWLEDGE_DRAFT_CONFLICT",
				"error":         conflictErr.Error(),
				"base_revision": conflictErr.BaseRevision,
				"live_revision": conflictErr.LiveRevision,
				"live_content":  conflictErr.LiveContent,
			})
		case errors.Is(err, ErrKnowledgeDraftNotFound):
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
		case errors.Is(err, ErrKnowledgeDraftAlreadyReviewed):
			writeErrorJSON(w, http.StatusConflict, "DRAFT_ALREADY_REVIEWED", a.cfg.Sanitizer.SanitizeError(err))
		default:
			writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"doc": doc, "draft": draft})
}

func (a *API) handleRejectKnowledgeDraft(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	draftID := strings.TrimSpace(r.PathValue("draft_id"))
	if draftID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "draft_id is required")
		return
	}
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req struct {
		ReviewComment string `json:"review_comment,omitempty"`
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
			return
		}
	}
	draft, err := a.knowledgeService().RejectDraft(r.Context(), admin.TenantID, draftID, admin.UserID, req.ReviewComment)
	if err != nil {
		switch {
		case errors.Is(err, ErrKnowledgeDraftNotFound):
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
		case errors.Is(err, ErrKnowledgeDraftAlreadyReviewed):
			writeErrorJSON(w, http.StatusConflict, "DRAFT_ALREADY_REVIEWED", a.cfg.Sanitizer.SanitizeError(err))
		default:
			writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft_id": draft.DraftID, "status": draft.Status, "draft": draft})
}
