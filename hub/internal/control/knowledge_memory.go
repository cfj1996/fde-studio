package control

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

func tenantDocKey(tenantID, docID string) string {
	return normalizeTenantID(tenantID) + "\x00" + strings.TrimSpace(docID)
}

// InMemoryKnowledgeStore is a thread-safe in-memory KnowledgeStore for unit tests and dev mode.
type InMemoryKnowledgeStore struct {
	mu        sync.RWMutex
	docs      map[string]RuleDocument
	revisions map[string][]RuleDocumentRevision
	drafts    map[string]RuleDocumentDraft
	now       func() time.Time
}

// NewInMemoryKnowledgeStore constructs an empty InMemoryKnowledgeStore.
func NewInMemoryKnowledgeStore() *InMemoryKnowledgeStore {
	return &InMemoryKnowledgeStore{
		docs:      make(map[string]RuleDocument),
		revisions: make(map[string][]RuleDocumentRevision),
		drafts:    make(map[string]RuleDocumentDraft),
		now:       time.Now,
	}
}

func (s *InMemoryKnowledgeStore) UpsertDoc(_ context.Context, doc RuleDocument, source, changeNote string) (*RuleDocument, error) {
	if err := NormalizeRuleDocument(&doc); err != nil {
		return nil, err
	}
	if strings.TrimSpace(source) == "" {
		source = KnowledgeSourceOnlineHotEdit
	}
	if doc.UpdatedAt.IsZero() {
		doc.UpdatedAt = s.now().UTC()
	}

	key := tenantDocKey(doc.TenantID, doc.DocID)

	s.mu.Lock()
	defer s.mu.Unlock()

	nextRev := 1
	if existing, ok := s.docs[key]; ok {
		nextRev = existing.Revision + 1
		if doc.SourcePackID == "" {
			doc.SourcePackID = existing.SourcePackID
		}
	}
	doc.Revision = nextRev
	cloned := cloneRuleDocument(doc)
	s.docs[key] = cloned

	revRec := RuleDocumentRevision{
		TenantID:            cloned.TenantID,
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
	s.revisions[key] = append(s.revisions[key], revRec)

	out := cloneRuleDocument(cloned)
	return &out, nil
}

func (s *InMemoryKnowledgeStore) GetDoc(ctx context.Context, docID string) (*RuleDocument, error) {
	return s.GetDocByTenant(ctx, DefaultTenantID, docID)
}

func (s *InMemoryKnowledgeStore) GetDocByTenant(_ context.Context, tenantID, docID string) (*RuleDocument, error) {
	key := tenantDocKey(tenantID, docID)
	s.mu.RLock()
	doc, ok := s.docs[key]
	s.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrKnowledgeDocNotFound, docID)
	}
	cp := cloneRuleDocument(doc)
	return &cp, nil
}

func (s *InMemoryKnowledgeStore) ListDocs(_ context.Context) ([]RuleDocument, error) {
	s.mu.RLock()
	out := make([]RuleDocument, 0, len(s.docs))
	for _, doc := range s.docs {
		out = append(out, cloneRuleDocument(doc))
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].TenantID != out[j].TenantID {
			return out[i].TenantID < out[j].TenantID
		}
		return out[i].DocID < out[j].DocID
	})
	return out, nil
}

func (s *InMemoryKnowledgeStore) ListDocsByTenant(_ context.Context, filter KnowledgeListFilter) ([]RuleDocument, error) {
	tid := normalizeTenantID(filter.TenantID)
	scopeFilter := strings.TrimSpace(filter.Scope)
	catFilter := strings.TrimSpace(filter.Category)

	s.mu.RLock()
	var filtered []RuleDocument
	for _, doc := range s.docs {
		if doc.TenantID != tid {
			continue
		}
		if scopeFilter != "" && doc.Scope != scopeFilter {
			continue
		}
		if catFilter != "" && !strings.EqualFold(doc.Category, catFilter) {
			continue
		}
		filtered = append(filtered, cloneRuleDocument(doc))
	}
	s.mu.RUnlock()

	if strings.TrimSpace(filter.Query) != "" {
		return FilterAndRankRuleDocs(filtered, KnowledgeSearchQuery{Query: filter.Query}), nil
	}
	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].DocID < filtered[j].DocID
	})
	if filtered == nil {
		return []RuleDocument{}, nil
	}
	return filtered, nil
}

func (s *InMemoryKnowledgeStore) ListRevisions(ctx context.Context, docID string) ([]RuleDocumentRevision, error) {
	return s.ListRevisionsByTenant(ctx, DefaultTenantID, docID)
}

func (s *InMemoryKnowledgeStore) ListRevisionsByTenant(_ context.Context, tenantID, docID string) ([]RuleDocumentRevision, error) {
	key := tenantDocKey(tenantID, docID)
	s.mu.RLock()
	revs, ok := s.revisions[key]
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

func (s *InMemoryKnowledgeStore) SearchDocs(ctx context.Context, q KnowledgeSearchQuery) ([]RuleDocument, error) {
	var all []RuleDocument
	var err error
	if strings.TrimSpace(q.TenantID) != "" {
		all, err = s.ListDocsByTenant(ctx, KnowledgeListFilter{TenantID: q.TenantID})
	} else {
		all, err = s.ListDocs(ctx)
	}
	if err != nil {
		return nil, err
	}
	return FilterAndRankRuleDocs(all, q), nil
}

func (s *InMemoryKnowledgeStore) CreateDraft(_ context.Context, draft RuleDocumentDraft) (*RuleDocumentDraft, error) {
	draft.DraftID = strings.TrimSpace(draft.DraftID)
	if draft.DraftID == "" {
		return nil, fmt.Errorf("%w: draft_id is required", ErrInvalidRequest)
	}
	draft.TenantID = normalizeTenantID(draft.TenantID)
	draft.DocID = strings.TrimSpace(draft.DocID)
	if draft.DocID == "" {
		return nil, fmt.Errorf("%w: doc_id is required", ErrInvalidRequest)
	}
	if draft.SubmittedAt.IsZero() {
		draft.SubmittedAt = s.now().UTC()
	}
	cp := cloneRuleDocumentDraft(draft)

	s.mu.Lock()
	s.drafts[cp.DraftID] = cp
	s.mu.Unlock()

	out := cloneRuleDocumentDraft(cp)
	return &out, nil
}

func (s *InMemoryKnowledgeStore) GetDraft(_ context.Context, tenantID, draftID string) (*RuleDocumentDraft, error) {
	tid := normalizeTenantID(tenantID)
	s.mu.RLock()
	d, ok := s.drafts[strings.TrimSpace(draftID)]
	s.mu.RUnlock()
	if !ok || d.TenantID != tid {
		return nil, fmt.Errorf("%w: %s", ErrKnowledgeDraftNotFound, draftID)
	}
	cp := cloneRuleDocumentDraft(d)
	return &cp, nil
}

func (s *InMemoryKnowledgeStore) ListDrafts(_ context.Context, tenantID, status string) ([]RuleDocumentDraft, error) {
	tid := normalizeTenantID(tenantID)
	st := strings.TrimSpace(status)

	s.mu.RLock()
	out := make([]RuleDocumentDraft, 0)
	for _, d := range s.drafts {
		if d.TenantID != tid {
			continue
		}
		if st != "" && d.Status != st {
			continue
		}
		out = append(out, cloneRuleDocumentDraft(d))
	}
	s.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if !out[i].SubmittedAt.Equal(out[j].SubmittedAt) {
			return out[i].SubmittedAt.After(out[j].SubmittedAt)
		}
		return out[i].DraftID < out[j].DraftID
	})
	return out, nil
}

func (s *InMemoryKnowledgeStore) UpdateDraft(_ context.Context, draft RuleDocumentDraft) (*RuleDocumentDraft, error) {
	tid := normalizeTenantID(draft.TenantID)
	id := strings.TrimSpace(draft.DraftID)

	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.drafts[id]
	if !ok || existing.TenantID != tid {
		return nil, fmt.Errorf("%w: %s", ErrKnowledgeDraftNotFound, id)
	}
	cp := cloneRuleDocumentDraft(draft)
	cp.TenantID = tid
	s.drafts[id] = cp

	out := cloneRuleDocumentDraft(cp)
	return &out, nil
}
