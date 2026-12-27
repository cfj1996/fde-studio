package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

const (
	KnowledgeSourcePackApprove   = "pack_approve"
	KnowledgeSourceOnlineHotEdit = "online_hot_edit"
	KnowledgeSourcePackOverwrite = "pack_overwrite"
)

// RuleDocument is an independently versioned, permission-governed Rule KB Markdown document.
// Its lifecycle is decoupled from BusinessPack code versions so pack rollbacks NEVER revert online hot-edits.
type RuleDocument struct {
	DocID               string                     `json:"doc_id"`
	Title               string                     `json:"title"`
	Revision            int                        `json:"revision"`
	Content             string                     `json:"content"`
	RequiredPermissions pack.PermissionRequirement `json:"required_permissions"`
	DataScopes          []string                   `json:"data_scopes,omitempty"`
	LinkedEntities      []string                   `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string                   `json:"linked_capabilities,omitempty"`
	Anchors             []string                   `json:"anchors,omitempty"`
	SourcePackID        string                     `json:"source_pack_id,omitempty"`
	UpdatedBy           string                     `json:"updated_by,omitempty"`
	UpdatedAt           time.Time                  `json:"updated_at"`
}

// RuleDocumentRevision captures an immutable audit snapshot of a single RuleDocument revision.
type RuleDocumentRevision struct {
	DocID               string                     `json:"doc_id"`
	Revision            int                        `json:"revision"`
	Title               string                     `json:"title"`
	Content             string                     `json:"content"`
	RequiredPermissions pack.PermissionRequirement `json:"required_permissions"`
	DataScopes          []string                   `json:"data_scopes,omitempty"`
	LinkedEntities      []string                   `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string                   `json:"linked_capabilities,omitempty"`
	Anchors             []string                   `json:"anchors,omitempty"`
	Source              string                     `json:"source"`
	ChangeNote          string                     `json:"change_note,omitempty"`
	UpdatedBy           string                     `json:"updated_by,omitempty"`
	UpdatedAt           time.Time                  `json:"updated_at"`
}

// KnowledgeSearchQuery specifies full-text / entity / capability search parameters over Rule KB docs.
// Callers (such as mcp.Server) MUST apply Fail-Closed permission filtering before returning results.
type KnowledgeSearchQuery struct {
	Query        string
	Entity       string
	CapabilityID string
	Limit        int
}

// KnowledgeStore persists independently versioned Rule KB documents and their immutable revision history.
type KnowledgeStore interface {
	UpsertDoc(ctx context.Context, doc RuleDocument, source, changeNote string) (*RuleDocument, error)
	GetDoc(ctx context.Context, docID string) (*RuleDocument, error)
	ListDocs(ctx context.Context) ([]RuleDocument, error)
	ListRevisions(ctx context.Context, docID string) ([]RuleDocumentRevision, error)
	SearchDocs(ctx context.Context, q KnowledgeSearchQuery) ([]RuleDocument, error)
}

// InMemoryKnowledgeStore is a thread-safe in-memory KnowledgeStore for tests and zero-config local runs.
type InMemoryKnowledgeStore struct {
	mu        sync.RWMutex
	docs      map[string]RuleDocument
	revisions map[string][]RuleDocumentRevision
	now       func() time.Time
}

// NewInMemoryKnowledgeStore constructs an empty InMemoryKnowledgeStore.
func NewInMemoryKnowledgeStore() *InMemoryKnowledgeStore {
	return &InMemoryKnowledgeStore{
		docs:      make(map[string]RuleDocument),
		revisions: make(map[string][]RuleDocumentRevision),
		now:       time.Now,
	}
}

func (s *InMemoryKnowledgeStore) UpsertDoc(_ context.Context, doc RuleDocument, source, changeNote string) (*RuleDocument, error) {
	doc.DocID = strings.TrimSpace(doc.DocID)
	if doc.DocID == "" {
		return nil, fmt.Errorf("%w: doc_id is required", ErrInvalidRequest)
	}
	if len(doc.RequiredPermissions.QualifiedKeys()) == 0 {
		return nil, fmt.Errorf("%w: knowledge doc %q must declare required_permissions", ErrInvalidRequest, doc.DocID)
	}
	if strings.TrimSpace(source) == "" {
		source = KnowledgeSourceOnlineHotEdit
	}
	if doc.UpdatedAt.IsZero() {
		doc.UpdatedAt = s.now().UTC()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	nextRev := 1
	if existing, ok := s.docs[doc.DocID]; ok {
		nextRev = existing.Revision + 1
		if doc.SourcePackID == "" {
			doc.SourcePackID = existing.SourcePackID
		}
	}
	doc.Revision = nextRev
	cloned := cloneRuleDocument(doc)
	s.docs[doc.DocID] = cloned

	revRec := RuleDocumentRevision{
		DocID:               cloned.DocID,
		Revision:            cloned.Revision,
		Title:               cloned.Title,
		Content:             cloned.Content,
		RequiredPermissions: clonePermissionReq(cloned.RequiredPermissions),
		DataScopes:          append([]string(nil), cloned.DataScopes...),
		LinkedEntities:      append([]string(nil), cloned.LinkedEntities...),
		LinkedCapabilities:  append([]string(nil), cloned.LinkedCapabilities...),
		Anchors:             append([]string(nil), cloned.Anchors...),
		Source:              source,
		ChangeNote:          strings.TrimSpace(changeNote),
		UpdatedBy:           cloned.UpdatedBy,
		UpdatedAt:           cloned.UpdatedAt,
	}
	s.revisions[doc.DocID] = append(s.revisions[doc.DocID], revRec)

	out := cloneRuleDocument(cloned)
	return &out, nil
}

func (s *InMemoryKnowledgeStore) GetDoc(_ context.Context, docID string) (*RuleDocument, error) {
	s.mu.RLock()
	doc, ok := s.docs[strings.TrimSpace(docID)]
	s.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrKnowledgeDocNotFound, docID)
	}
	cp := cloneRuleDocument(doc)
	return &cp, nil
}

func (s *InMemoryKnowledgeStore) ListDocs(_ context.Context) ([]RuleDocument, error) {
	s.mu.RLock()
	ids := make([]string, 0, len(s.docs))
	for id := range s.docs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]RuleDocument, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneRuleDocument(s.docs[id]))
	}
	s.mu.RUnlock()
	return out, nil
}

func (s *InMemoryKnowledgeStore) ListRevisions(_ context.Context, docID string) ([]RuleDocumentRevision, error) {
	s.mu.RLock()
	revs, ok := s.revisions[strings.TrimSpace(docID)]
	if !ok {
		s.mu.RUnlock()
		return nil, fmt.Errorf("%w: %s", ErrKnowledgeDocNotFound, docID)
	}
	out := make([]RuleDocumentRevision, len(revs))
	for i := range revs {
		out[i] = revs[i]
		out[i].RequiredPermissions = clonePermissionReq(revs[i].RequiredPermissions)
		out[i].DataScopes = append([]string(nil), revs[i].DataScopes...)
		out[i].LinkedEntities = append([]string(nil), revs[i].LinkedEntities...)
		out[i].LinkedCapabilities = append([]string(nil), revs[i].LinkedCapabilities...)
		out[i].Anchors = append([]string(nil), revs[i].Anchors...)
	}
	s.mu.RUnlock()
	return out, nil
}

func (s *InMemoryKnowledgeStore) SearchDocs(_ context.Context, q KnowledgeSearchQuery) ([]RuleDocument, error) {
	all, err := s.ListDocs(context.Background())
	if err != nil {
		return nil, err
	}
	return FilterAndRankRuleDocs(all, q), nil
}

// FilterAndRankRuleDocs performs deterministic entity, capability, and keyword matching over RuleDocuments.
func FilterAndRankRuleDocs(docs []RuleDocument, q KnowledgeSearchQuery) []RuleDocument {
	queryLower := strings.ToLower(strings.TrimSpace(q.Query))
	tokens := strings.Fields(queryLower)
	entityLower := strings.ToLower(strings.TrimSpace(q.Entity))
	capLower := strings.ToLower(strings.TrimSpace(q.CapabilityID))

	type scoredDoc struct {
		doc   RuleDocument
		score int
	}
	var matched []scoredDoc

	for _, doc := range docs {
		if entityLower != "" && !containsFold(doc.LinkedEntities, entityLower) {
			continue
		}
		if capLower != "" && !containsFold(doc.LinkedCapabilities, capLower) {
			continue
		}

		score := 1
		if queryLower != "" {
			hayTitle := strings.ToLower(doc.Title)
			hayBody := strings.ToLower(doc.Content)
			hayID := strings.ToLower(doc.DocID)
			hit := 0
			if strings.Contains(hayTitle, queryLower) {
				hit += 5
			}
			if strings.Contains(hayBody, queryLower) {
				hit += 3
			}
			if strings.Contains(hayID, queryLower) {
				hit += 4
			}
			for _, tok := range tokens {
				if strings.Contains(hayTitle, tok) {
					hit += 2
				}
				if strings.Contains(hayBody, tok) {
					hit++
				}
				if containsFold(doc.LinkedEntities, tok) || containsFold(doc.LinkedCapabilities, tok) {
					hit += 2
				}
			}
			if hit == 0 {
				continue
			}
			score += hit
		}
		matched = append(matched, scoredDoc{doc: doc, score: score})
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].score != matched[j].score {
			return matched[i].score > matched[j].score
		}
		return matched[i].doc.DocID < matched[j].doc.DocID
	})

	limit := q.Limit
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]RuleDocument, 0, len(matched))
	for _, m := range matched {
		out = append(out, m.doc)
	}
	return out
}

func containsFold(slice []string, targetLower string) bool {
	for _, s := range slice {
		if strings.ToLower(strings.TrimSpace(s)) == targetLower {
			return true
		}
	}
	return false
}

func clonePermissionReq(r pack.PermissionRequirement) pack.PermissionRequirement {
	return pack.PermissionRequirement{
		ConnectorID: r.ConnectorID,
		Match:       r.Match,
		Keys:        append([]string(nil), r.Keys...),
	}
}

func cloneRuleDocument(d RuleDocument) RuleDocument {
	cp := d
	cp.RequiredPermissions = clonePermissionReq(d.RequiredPermissions)
	cp.DataScopes = append([]string(nil), d.DataScopes...)
	cp.LinkedEntities = append([]string(nil), d.LinkedEntities...)
	cp.LinkedCapabilities = append([]string(nil), d.LinkedCapabilities...)
	cp.Anchors = append([]string(nil), d.Anchors...)
	return cp
}

// --- HTTP Handlers for Independent Rule KB (/control/v1/knowledge/*) ---

func (a *API) handleListKnowledgeDocs(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	docs, err := a.cfg.KnowledgeStore.ListDocs(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"docs": docs,
	})
}

func (a *API) handleGetKnowledgeDoc(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	docID := strings.TrimSpace(r.PathValue("doc_id"))
	if docID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "doc_id is required")
		return
	}
	doc, err := a.cfg.KnowledgeStore.GetDoc(r.Context(), docID)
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
	Title               string                     `json:"title"`
	Content             string                     `json:"content"`
	RequiredPermissions pack.PermissionRequirement `json:"required_permissions"`
	DataScopes          []string                   `json:"data_scopes,omitempty"`
	LinkedEntities      []string                   `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string                   `json:"linked_capabilities,omitempty"`
	Anchors             []string                   `json:"anchors,omitempty"`
	ChangeNote          string                     `json:"change_note,omitempty"`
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

	// Preserve existing required_permissions if omitted during a content-only hot-edit.
	reqPerms := req.RequiredPermissions
	var existing *RuleDocument
	if ex, err := a.cfg.KnowledgeStore.GetDoc(r.Context(), docID); err == nil {
		existing = ex
	}
	if len(reqPerms.QualifiedKeys()) == 0 && existing != nil {
		reqPerms = existing.RequiredPermissions
	}
	if len(reqPerms.QualifiedKeys()) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, pack.ErrCodeKnowledgeMissingPermissions, "knowledge doc must declare required_permissions")
		return
	}

	title := strings.TrimSpace(req.Title)
	if title == "" && existing != nil {
		title = existing.Title
	}
	dataScopes := req.DataScopes
	if dataScopes == nil && existing != nil {
		dataScopes = existing.DataScopes
	}
	linkedEntities := req.LinkedEntities
	if linkedEntities == nil && existing != nil {
		linkedEntities = existing.LinkedEntities
	}
	linkedCaps := req.LinkedCapabilities
	if linkedCaps == nil && existing != nil {
		linkedCaps = existing.LinkedCapabilities
	}
	anchors := req.Anchors
	if anchors == nil && existing != nil {
		anchors = existing.Anchors
	}

	updated, err := a.cfg.KnowledgeStore.UpsertDoc(r.Context(), RuleDocument{
		DocID:               docID,
		Title:               title,
		Content:             req.Content,
		RequiredPermissions: reqPerms,
		DataScopes:          dataScopes,
		LinkedEntities:      linkedEntities,
		LinkedCapabilities:  linkedCaps,
		Anchors:             anchors,
		UpdatedBy:           admin.UserID,
		UpdatedAt:           a.cfg.Now().UTC(),
	}, KnowledgeSourceOnlineHotEdit, req.ChangeNote)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "KNOWLEDGE_UPSERT_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "knowledge",
		ActorID:   admin.UserID,
		Action:    "knowledge_doc_hot_edit",
		Outcome:   "ok",
		SanitizedPayload: map[string]any{
			"doc_id":      updated.DocID,
			"revision":    updated.Revision,
			"change_note": req.ChangeNote,
		},
	})

	writeJSON(w, http.StatusOK, updated)
}

func (a *API) handleListKnowledgeRevisions(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	docID := strings.TrimSpace(r.PathValue("doc_id"))
	if docID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "doc_id is required")
		return
	}
	revs, err := a.cfg.KnowledgeStore.ListRevisions(r.Context(), docID)
	if err != nil {
		if errors.Is(err, ErrKnowledgeDocNotFound) {
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"doc_id":    docID,
		"revisions": revs,
	})
}
