package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	KnowledgeSourceDraftApprove  = "draft_approve"

	KnowledgeScopeGlobal = "global"
	KnowledgeScopePack   = "pack"

	KnowledgeCategoryDefault = "general"

	KnowledgePolicyLocked      = "locked"
	KnowledgePolicyOverridable = "overridable"

	KnowledgeDraftStatusPending  = "pending"
	KnowledgeDraftStatusApproved = "approved"
	KnowledgeDraftStatusRejected = "rejected"
)

// --- Domain Models & Validation ---

// RuleDocument is an independently versioned, tenant-isolated, permission-governed Rule KB Markdown document.
// Its lifecycle is decoupled from BusinessPack code versions so pack rollbacks NEVER revert online hot-edits.
type RuleDocument struct {
	TenantID            string                     `json:"tenant_id,omitempty"`
	DocID               string                     `json:"doc_id"`
	Scope               string                     `json:"scope,omitempty"`
	Category            string                     `json:"category,omitempty"`
	OverridePolicy      string                     `json:"override_policy,omitempty"`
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
	TenantID            string                     `json:"tenant_id,omitempty"`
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

// RuleDocumentDraft represents a pending/reviewed company global KB change submitted by a developer or admin.
type RuleDocumentDraft struct {
	DraftID             string                     `json:"draft_id"`
	TenantID            string                     `json:"tenant_id"`
	DocID               string                     `json:"doc_id"`
	BaseRevision        int                        `json:"base_revision"`
	Title               string                     `json:"title"`
	Category            string                     `json:"category"`
	OverridePolicy      string                     `json:"override_policy"`
	Content             string                     `json:"content"`
	RequiredPermissions pack.PermissionRequirement `json:"required_permissions"`
	DataScopes          []string                   `json:"data_scopes,omitempty"`
	LinkedEntities      []string                   `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string                   `json:"linked_capabilities,omitempty"`
	ChangeNote          string                     `json:"change_note,omitempty"`
	Status              string                     `json:"status"`
	SubmittedBy         string                     `json:"submitted_by"`
	SubmittedAt         time.Time                  `json:"submitted_at"`
	ReviewedBy          string                     `json:"reviewed_by,omitempty"`
	ReviewedAt          *time.Time                 `json:"reviewed_at,omitempty"`
	ReviewComment       string                     `json:"review_comment,omitempty"`
}

// KnowledgeDocImpactRef describes one installed BusinessPack referencing a company global RuleDocument.
type KnowledgeDocImpactRef struct {
	PackID       string   `json:"pack_id"`
	PackVersion  string   `json:"pack_version"`
	BaseRevision int      `json:"base_revision"`
	Stale        bool     `json:"stale"`
	Capabilities []string `json:"capabilities"`
}

// KnowledgeDocImpact summarizes live document metadata and every referencing pack/capability.
type KnowledgeDocImpact struct {
	DocID          string                  `json:"doc_id"`
	LiveRevision   int                     `json:"live_revision"`
	OverridePolicy string                  `json:"override_policy"`
	References     []KnowledgeDocImpactRef `json:"references"`
}

// KnowledgeSearchQuery specifies full-text / entity / capability search parameters over Rule KB docs.
// Callers (such as mcp.Server) MUST apply Fail-Closed permission filtering before returning results.
type KnowledgeSearchQuery struct {
	TenantID     string
	Query        string
	Entity       string
	CapabilityID string
	Limit        int
}

// KnowledgeListFilter filters tenant-scoped RuleDocument listing queries.
type KnowledgeListFilter struct {
	TenantID string
	Scope    string
	Category string
	Query    string
}

// ValidateKnowledgeScope validates a RuleDocument scope value ("global" or "pack").
func ValidateKnowledgeScope(scope string) (string, error) {
	s := strings.TrimSpace(scope)
	if s == "" {
		return KnowledgeScopeGlobal, nil
	}
	if s != KnowledgeScopeGlobal && s != KnowledgeScopePack {
		return "", fmt.Errorf("%w: invalid scope %q (must be global or pack)", ErrInvalidRequest, s)
	}
	return s, nil
}

// ValidateKnowledgeOverridePolicy validates an override_policy value ("locked" or "overridable").
func ValidateKnowledgeOverridePolicy(policy string) (string, error) {
	p := strings.TrimSpace(policy)
	if p == "" {
		return KnowledgePolicyOverridable, nil
	}
	if p != KnowledgePolicyLocked && p != KnowledgePolicyOverridable {
		return "", fmt.Errorf("%w: invalid override_policy %q (must be locked or overridable)", ErrInvalidRequest, p)
	}
	return p, nil
}

// NormalizeRuleDocument normalizes tenant, scope, category, and override_policy defaults and validates invariants.
func NormalizeRuleDocument(doc *RuleDocument) error {
	doc.TenantID = normalizeTenantID(doc.TenantID)
	doc.DocID = strings.TrimSpace(doc.DocID)
	if doc.DocID == "" {
		return fmt.Errorf("%w: doc_id is required", ErrInvalidRequest)
	}
	scope, err := ValidateKnowledgeScope(doc.Scope)
	if err != nil {
		return err
	}
	doc.Scope = scope

	cat := strings.TrimSpace(doc.Category)
	if cat == "" {
		cat = KnowledgeCategoryDefault
	}
	doc.Category = cat

	pol, err := ValidateKnowledgeOverridePolicy(doc.OverridePolicy)
	if err != nil {
		return err
	}
	doc.OverridePolicy = pol

	if len(doc.RequiredPermissions.QualifiedKeys()) == 0 {
		return fmt.Errorf("%w: knowledge doc %q must declare required_permissions", ErrInvalidRequest, doc.DocID)
	}
	return nil
}

// --- Repository Interface & In-Memory Test Implementation ---

// KnowledgeStore persists independently versioned Rule KB documents, immutable revision history,
// and tenant-isolated company knowledge drafts.
type KnowledgeStore interface {
	UpsertDoc(ctx context.Context, doc RuleDocument, source, changeNote string) (*RuleDocument, error)
	GetDoc(ctx context.Context, docID string) (*RuleDocument, error)
	ListDocs(ctx context.Context) ([]RuleDocument, error)
	ListRevisions(ctx context.Context, docID string) ([]RuleDocumentRevision, error)
	SearchDocs(ctx context.Context, q KnowledgeSearchQuery) ([]RuleDocument, error)

	// Multi-tenant & Global KB Draft Governance (004-studio-map-workbench)
	GetDocByTenant(ctx context.Context, tenantID, docID string) (*RuleDocument, error)
	ListDocsByTenant(ctx context.Context, filter KnowledgeListFilter) ([]RuleDocument, error)
	ListRevisionsByTenant(ctx context.Context, tenantID, docID string) ([]RuleDocumentRevision, error)
	CreateDraft(ctx context.Context, draft RuleDocumentDraft) (*RuleDocumentDraft, error)
	GetDraft(ctx context.Context, tenantID, draftID string) (*RuleDocumentDraft, error)
	ListDrafts(ctx context.Context, tenantID, status string) ([]RuleDocumentDraft, error)
	UpdateDraft(ctx context.Context, draft RuleDocumentDraft) (*RuleDocumentDraft, error)
}

func tenantDocKey(tenantID, docID string) string {
	return normalizeTenantID(tenantID) + "\x00" + strings.TrimSpace(docID)
}

// InMemoryKnowledgeStore is a thread-safe in-memory KnowledgeStore for unit tests ONLY.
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

// --- Service Layer (DDD use-case orchestration) ---

// KnowledgeService orchestrates tenant-isolated global Rule KB governance, draft approval, and impact analysis.
type KnowledgeService struct {
	store KnowledgeStore
	packs PackStore
	now   func() time.Time
}

// NewKnowledgeService constructs a KnowledgeService backed by store and optional packStore.
func NewKnowledgeService(store KnowledgeStore, packs PackStore, now func() time.Time) *KnowledgeService {
	if now == nil {
		now = time.Now
	}
	return &KnowledgeService{
		store: store,
		packs: packs,
		now:   now,
	}
}

// SubmitDraftInput captures validated parameters for submitting a company knowledge draft.
type SubmitDraftInput struct {
	DocID               string
	BaseRevision        int
	Title               string
	Category            string
	OverridePolicy      string
	Content             string
	RequiredPermissions pack.PermissionRequirement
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

func (e *DraftConflictError) Unwrap() error {
	return ErrKnowledgeDraftConflict
}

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
		return nil, fmt.Errorf("%w: %s", ErrInvalidRequest, pack.ErrCodeKnowledgeMissingPermissions)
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

	draft := RuleDocumentDraft{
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
	}
	return s.store.CreateDraft(ctx, draft)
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

	// Check optimistic concurrency against current live revision in this tenant.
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
	tid := normalizeTenantID(tenantID)
	liveDoc, err := s.store.GetDocByTenant(ctx, tid, docID)
	if err != nil {
		return nil, err
	}

	impact := &KnowledgeDocImpact{
		DocID:          liveDoc.DocID,
		LiveRevision:   liveDoc.Revision,
		OverridePolicy: liveDoc.OverridePolicy,
		References:     []KnowledgeDocImpactRef{},
	}
	if s.packs == nil {
		return impact, nil
	}

	summaries, err := s.packs.ListPacks(ctx)
	if err != nil {
		return nil, err
	}
	for _, summary := range summaries {
		p, err := s.packs.GetActivePack(ctx, summary.PackID)
		if err != nil || p == nil {
			continue
		}
		capSet := make(map[string]struct{})
		matched := false
		baseRev := 0

		if ref, ok := p.ResolveGlobalKBRef(liveDoc.DocID); ok {
			matched = true
			baseRev = ref.BaseRevision
			for _, cid := range ref.LinkedCapabilities {
				if c := strings.TrimSpace(cid); c != "" {
					capSet[c] = struct{}{}
				}
			}
		}

		for capKey, capSpec := range p.Capabilities {
			capID := capSpec.ID
			if capID == "" {
				capID = capKey
			}
			for _, gr := range capSpec.Guardrails {
				scope, refDocID, _, parseErr := pack.ParseSourceDocRef(gr.SourceDocRef)
				if parseErr == nil && scope == KnowledgeScopeGlobal && refDocID == liveDoc.DocID {
					matched = true
					capSet[capID] = struct{}{}
				}
			}
		}

		if !matched {
			continue
		}
		caps := make([]string, 0, len(capSet))
		for cid := range capSet {
			caps = append(caps, cid)
		}
		sort.Strings(caps)

		impact.References = append(impact.References, KnowledgeDocImpactRef{
			PackID:       p.Manifest.ID,
			PackVersion:  p.Manifest.Version,
			BaseRevision: baseRev,
			Stale:        baseRev < liveDoc.Revision,
			Capabilities: caps,
		})
	}

	sort.Slice(impact.References, func(i, j int) bool {
		return impact.References[i].PackID < impact.References[j].PackID
	})
	return impact, nil
}

func (a *API) knowledgeService() *KnowledgeService {
	return NewKnowledgeService(a.cfg.KnowledgeStore, a.cfg.PackStore, a.cfg.Now)
}

// --- HTTP Handlers for Tenant-Isolated Rule KB & Draft Governance (/control/v1/knowledge/*) ---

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
	writeJSON(w, http.StatusOK, map[string]any{
		"docs": docs,
	})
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
	Scope               string                     `json:"scope,omitempty"`
	Category            string                     `json:"category,omitempty"`
	OverridePolicy      string                     `json:"override_policy,omitempty"`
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

	tenantID := normalizeTenantID(admin.TenantID)

	// Preserve existing metadata if omitted during a content-only hot-edit within the same tenant.
	reqPerms := req.RequiredPermissions
	var existing *RuleDocument
	if ex, err := a.cfg.KnowledgeStore.GetDocByTenant(r.Context(), tenantID, docID); err == nil {
		existing = ex
	}
	if len(reqPerms.QualifiedKeys()) == 0 && existing != nil {
		reqPerms = existing.RequiredPermissions
	}
	if len(reqPerms.QualifiedKeys()) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, pack.ErrCodeKnowledgeMissingPermissions, "knowledge doc must declare required_permissions")
		return
	}

	scope := strings.TrimSpace(req.Scope)
	if scope == "" && existing != nil {
		scope = existing.Scope
	}
	category := strings.TrimSpace(req.Category)
	if category == "" && existing != nil {
		category = existing.Category
	}
	overridePolicy := strings.TrimSpace(req.OverridePolicy)
	if overridePolicy == "" && existing != nil {
		overridePolicy = existing.OverridePolicy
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
		TenantID:            tenantID,
		DocID:               docID,
		Scope:               scope,
		Category:            category,
		OverridePolicy:      overridePolicy,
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
			"tenant_id":       updated.TenantID,
			"doc_id":          updated.DocID,
			"revision":        updated.Revision,
			"scope":           updated.Scope,
			"category":        updated.Category,
			"override_policy": updated.OverridePolicy,
			"change_note":     req.ChangeNote,
		},
	})

	writeJSON(w, http.StatusOK, updated)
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
	writeJSON(w, http.StatusOK, map[string]any{
		"doc_id":    docID,
		"revisions": revs,
	})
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
	DocID               string                     `json:"doc_id"`
	BaseRevision        int                        `json:"base_revision"`
	Title               string                     `json:"title"`
	Category            string                     `json:"category,omitempty"`
	OverridePolicy      string                     `json:"override_policy,omitempty"`
	Content             string                     `json:"content"`
	RequiredPermissions pack.PermissionRequirement `json:"required_permissions"`
	DataScopes          []string                   `json:"data_scopes,omitempty"`
	LinkedEntities      []string                   `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string                   `json:"linked_capabilities,omitempty"`
	ChangeNote          string                     `json:"change_note,omitempty"`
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
			if strings.Contains(err.Error(), pack.ErrCodeKnowledgeMissingPermissions) {
				code = pack.ErrCodeKnowledgeMissingPermissions
			}
			writeErrorJSON(w, http.StatusBadRequest, code, a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "knowledge",
		ActorID:   admin.UserID,
		Action:    "knowledge_draft_submit",
		Outcome:   "ok",
		SanitizedPayload: map[string]any{
			"tenant_id":     draft.TenantID,
			"draft_id":      draft.DraftID,
			"doc_id":        draft.DocID,
			"base_revision": draft.BaseRevision,
		},
	})

	writeJSON(w, http.StatusCreated, map[string]any{
		"draft_id":      draft.DraftID,
		"status":        draft.Status,
		"doc_id":        draft.DocID,
		"base_revision": draft.BaseRevision,
		"draft":         draft,
	})
}

func (a *API) handleListKnowledgeDrafts(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	drafts, err := a.knowledgeService().ListDrafts(r.Context(), admin.TenantID, status)
	if err != nil {
		if errors.Is(err, ErrInvalidRequest) {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"drafts": drafts,
	})
}

type approveKnowledgeDraftRequest struct {
	ReviewComment         string `json:"review_comment,omitempty"`
	ForceOverwriteIfStale bool   `json:"force_overwrite_if_stale,omitempty"`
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
	var req approveKnowledgeDraftRequest
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
			return
		}
	}

	doc, draft, err := a.knowledgeService().ApproveDraft(
		r.Context(),
		admin.TenantID,
		draftID,
		admin.UserID,
		req.ReviewComment,
		req.ForceOverwriteIfStale,
	)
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
			return
		case errors.Is(err, ErrKnowledgeDraftNotFound):
			writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", a.cfg.Sanitizer.SanitizeError(err))
			return
		case errors.Is(err, ErrKnowledgeDraftAlreadyReviewed):
			writeErrorJSON(w, http.StatusConflict, "DRAFT_ALREADY_REVIEWED", a.cfg.Sanitizer.SanitizeError(err))
			return
		default:
			writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "knowledge",
		ActorID:   admin.UserID,
		Action:    "knowledge_draft_approve",
		Outcome:   "ok",
		SanitizedPayload: map[string]any{
			"tenant_id":       doc.TenantID,
			"draft_id":        draft.DraftID,
			"doc_id":          doc.DocID,
			"revision":        doc.Revision,
			"override_policy": doc.OverridePolicy,
		},
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"doc":   doc,
		"draft": draft,
	})
}

type rejectKnowledgeDraftRequest struct {
	ReviewComment string `json:"review_comment,omitempty"`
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
	var req rejectKnowledgeDraftRequest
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
			return
		case errors.Is(err, ErrKnowledgeDraftAlreadyReviewed):
			writeErrorJSON(w, http.StatusConflict, "DRAFT_ALREADY_REVIEWED", a.cfg.Sanitizer.SanitizeError(err))
			return
		default:
			writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "knowledge",
		ActorID:   admin.UserID,
		Action:    "knowledge_draft_reject",
		Outcome:   "ok",
		SanitizedPayload: map[string]any{
			"tenant_id":      draft.TenantID,
			"draft_id":       draft.DraftID,
			"doc_id":         draft.DocID,
			"review_comment": draft.ReviewComment,
		},
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"draft_id": draft.DraftID,
		"status":   draft.Status,
		"draft":    draft,
	})
}
