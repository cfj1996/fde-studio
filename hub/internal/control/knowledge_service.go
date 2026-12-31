package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// KnowledgeService orchestrates tenant-isolated global Rule KB governance, draft approval, and impact analysis.
type KnowledgeService struct {
	store KnowledgeStore
	now   func() time.Time
}

// NewKnowledgeService constructs a KnowledgeService backed by store.
func NewKnowledgeService(store KnowledgeStore, now func() time.Time) *KnowledgeService {
	if now == nil {
		now = time.Now
	}
	return &KnowledgeService{store: store, now: now}
}

// SubmitDraftInput captures validated parameters for submitting a company knowledge draft.
type SubmitDraftInput struct {
	DocID               string
	BaseRevision        int
	Title               string
	Category            string
	OverridePolicy      string
	Content             string
	RequiredPermissions PermissionRequirement
	DataScopes          []string
	LinkedEntities      []string
	LinkedCapabilities  []string
	ChangeNote          string
}

// DraftConflictError carries live document details when approving a stale draft without force_overwrite_if_stale.
type DraftConflictError struct {
	BaseRevision int
	LiveRevision int
	LiveContent  string
}

func (e *DraftConflictError) Error() string {
	return fmt.Sprintf("%s: base_revision %d < live_revision %d", ErrKnowledgeDraftConflict.Error(), e.BaseRevision, e.LiveRevision)
}

func (e *DraftConflictError) Unwrap() error { return ErrKnowledgeDraftConflict }

func (s *KnowledgeService) ListDocs(ctx context.Context, filter KnowledgeListFilter) ([]RuleDocument, error) {
	filter.TenantID = normalizeTenantID(filter.TenantID)
	if filter.Scope != "" {
		if _, err := ValidateKnowledgeScope(filter.Scope); err != nil {
			return nil, err
		}
	}
	docs, err := s.store.ListDocsByTenant(ctx, filter)
	if err != nil {
		return nil, err
	}
	if docs == nil {
		return []RuleDocument{}, nil
	}
	return docs, nil
}

func (s *KnowledgeService) GetDoc(ctx context.Context, tenantID, docID string) (*RuleDocument, error) {
	return s.store.GetDocByTenant(ctx, normalizeTenantID(tenantID), docID)
}

func (s *KnowledgeService) ListRevisions(ctx context.Context, tenantID, docID string) ([]RuleDocumentRevision, error) {
	return s.store.ListRevisionsByTenant(ctx, normalizeTenantID(tenantID), docID)
}

func (s *KnowledgeService) SubmitDraft(ctx context.Context, tenantID, actorID string, in SubmitDraftInput) (*RuleDocumentDraft, error) {
	tid := normalizeTenantID(tenantID)
	docID := strings.TrimSpace(in.DocID)
	if docID == "" {
		return nil, fmt.Errorf("%w: doc_id is required", ErrInvalidRequest)
	}
	if len(in.RequiredPermissions.QualifiedKeys()) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrInvalidRequest, ErrCodeKnowledgeMissingPermissions)
	}
	policy, err := ValidateKnowledgeOverridePolicy(in.OverridePolicy)
	if err != nil {
		return nil, err
	}
	category := strings.TrimSpace(in.Category)
	if category == "" {
		category = KnowledgeCategoryDefault
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = docID
	}
	if in.BaseRevision < 0 {
		return nil, fmt.Errorf("%w: base_revision must be >= 0", ErrInvalidRequest)
	}
	return s.store.CreateDraft(ctx, RuleDocumentDraft{
		DraftID:             generateKnowledgeDraftID(),
		TenantID:            tid,
		DocID:               docID,
		BaseRevision:        in.BaseRevision,
		Title:               title,
		Category:            category,
		OverridePolicy:      policy,
		Content:             in.Content,
		RequiredPermissions: in.RequiredPermissions,
		DataScopes:          in.DataScopes,
		LinkedEntities:      in.LinkedEntities,
		LinkedCapabilities:  in.LinkedCapabilities,
		ChangeNote:          strings.TrimSpace(in.ChangeNote),
		Status:              KnowledgeDraftStatusPending,
		SubmittedBy:         actorID,
		SubmittedAt:         s.now().UTC(),
	})
}

func (s *KnowledgeService) ListDrafts(ctx context.Context, tenantID, status string) ([]RuleDocumentDraft, error) {
	st := strings.TrimSpace(status)
	if st != "" && st != KnowledgeDraftStatusPending && st != KnowledgeDraftStatusApproved && st != KnowledgeDraftStatusRejected {
		return nil, fmt.Errorf("%w: invalid draft status %q", ErrInvalidRequest, st)
	}
	drafts, err := s.store.ListDrafts(ctx, normalizeTenantID(tenantID), st)
	if err != nil {
		return nil, err
	}
	if drafts == nil {
		return []RuleDocumentDraft{}, nil
	}
	return drafts, nil
}

func (s *KnowledgeService) ApproveDraft(ctx context.Context, tenantID, draftID, reviewerID, reviewComment string, forceOverwriteIfStale bool) (*RuleDocument, *RuleDocumentDraft, error) {
	tid := normalizeTenantID(tenantID)
	draft, err := s.store.GetDraft(ctx, tid, draftID)
	if err != nil {
		return nil, nil, err
	}
	if draft.Status != KnowledgeDraftStatusPending {
		return nil, nil, fmt.Errorf("%w: draft %s is already %s", ErrKnowledgeDraftAlreadyReviewed, draft.DraftID, draft.Status)
	}
	liveDoc, err := s.store.GetDocByTenant(ctx, tid, draft.DocID)
	if err != nil && !errors.Is(err, ErrKnowledgeDocNotFound) {
		return nil, nil, err
	}
	if liveDoc != nil && draft.BaseRevision < liveDoc.Revision && !forceOverwriteIfStale {
		return nil, nil, &DraftConflictError{
			BaseRevision: draft.BaseRevision,
			LiveRevision: liveDoc.Revision,
			LiveContent:  liveDoc.Content,
		}
	}
	now := s.now().UTC()
	changeNote := strings.TrimSpace(draft.ChangeNote)
	if rc := strings.TrimSpace(reviewComment); rc != "" {
		if changeNote != "" {
			changeNote += " | " + rc
		} else {
			changeNote = rc
		}
	}
	updatedDoc, err := s.store.UpsertDoc(ctx, RuleDocument{
		TenantID:            tid,
		DocID:               draft.DocID,
		Scope:               KnowledgeScopeGlobal,
		Category:            draft.Category,
		OverridePolicy:      draft.OverridePolicy,
		Title:               draft.Title,
		Content:             draft.Content,
		RequiredPermissions: draft.RequiredPermissions,
		DataScopes:          draft.DataScopes,
		LinkedEntities:      draft.LinkedEntities,
		LinkedCapabilities:  draft.LinkedCapabilities,
		UpdatedBy:           reviewerID,
		UpdatedAt:           now,
	}, KnowledgeSourceDraftApprove, changeNote)
	if err != nil {
		return nil, nil, err
	}
	draft.Status = KnowledgeDraftStatusApproved
	draft.ReviewedBy = reviewerID
	draft.ReviewedAt = &now
	draft.ReviewComment = strings.TrimSpace(reviewComment)
	updatedDraft, err := s.store.UpdateDraft(ctx, *draft)
	if err != nil {
		return nil, nil, err
	}
	return updatedDoc, updatedDraft, nil
}

func (s *KnowledgeService) RejectDraft(ctx context.Context, tenantID, draftID, reviewerID, reviewComment string) (*RuleDocumentDraft, error) {
	tid := normalizeTenantID(tenantID)
	draft, err := s.store.GetDraft(ctx, tid, draftID)
	if err != nil {
		return nil, err
	}
	if draft.Status != KnowledgeDraftStatusPending {
		return nil, fmt.Errorf("%w: draft %s is already %s", ErrKnowledgeDraftAlreadyReviewed, draft.DraftID, draft.Status)
	}
	now := s.now().UTC()
	draft.Status = KnowledgeDraftStatusRejected
	draft.ReviewedBy = reviewerID
	draft.ReviewedAt = &now
	draft.ReviewComment = strings.TrimSpace(reviewComment)
	return s.store.UpdateDraft(ctx, *draft)
}

func (s *KnowledgeService) GetDocImpact(ctx context.Context, tenantID, docID string) (*KnowledgeDocImpact, error) {
	liveDoc, err := s.store.GetDocByTenant(ctx, normalizeTenantID(tenantID), docID)
	if err != nil {
		return nil, err
	}
	return &KnowledgeDocImpact{
		DocID:          liveDoc.DocID,
		LiveRevision:   liveDoc.Revision,
		OverridePolicy: liveDoc.OverridePolicy,
		References:     []KnowledgeDocImpactRef{},
	}, nil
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
			hit := scoreDocQuery(doc, queryLower, tokens)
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
	if q.Limit > 0 && len(matched) > q.Limit {
		matched = matched[:q.Limit]
	}
	out := make([]RuleDocument, 0, len(matched))
	for _, m := range matched {
		out = append(out, m.doc)
	}
	return out
}

func scoreDocQuery(doc RuleDocument, queryLower string, tokens []string) int {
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
	return hit
}

func containsFold(slice []string, targetLower string) bool {
	for _, s := range slice {
		if strings.ToLower(strings.TrimSpace(s)) == targetLower {
			return true
		}
	}
	return false
}

func clonePermissionReq(r PermissionRequirement) PermissionRequirement {
	return PermissionRequirement{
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

func cloneRuleDocumentDraft(d RuleDocumentDraft) RuleDocumentDraft {
	cp := d
	cp.RequiredPermissions = clonePermissionReq(d.RequiredPermissions)
	cp.DataScopes = append([]string(nil), d.DataScopes...)
	cp.LinkedEntities = append([]string(nil), d.LinkedEntities...)
	cp.LinkedCapabilities = append([]string(nil), d.LinkedCapabilities...)
	if d.ReviewedAt != nil {
		t := *d.ReviewedAt
		cp.ReviewedAt = &t
	}
	return cp
}

func generateKnowledgeDraftID() string {
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	return "kbd_" + hex.EncodeToString(buf)
}
