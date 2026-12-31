package control

import (
	"context"
	"fmt"
	"strings"
	"time"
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

	ErrCodeKnowledgeMissingPermissions = "KNOWLEDGE_MISSING_PERMISSIONS"
)

// PermissionRequirement specifies permission keys required to read a RuleDocument.
type PermissionRequirement struct {
	ConnectorID string   `json:"connector_id,omitempty"`
	Match       string   `json:"match,omitempty"` // "ALL" | "ANY"
	Keys        []string `json:"keys,omitempty"`
}

// QualifiedKeys returns normalized non-empty permission keys (namespaced when ConnectorID is set).
func (r PermissionRequirement) QualifiedKeys() []string {
	out := make([]string, 0, len(r.Keys))
	conn := strings.TrimSpace(r.ConnectorID)
	for _, raw := range r.Keys {
		k := strings.TrimSpace(raw)
		if k == "" {
			continue
		}
		if conn != "" && !strings.Contains(k, "::") {
			out = append(out, conn+"::"+k)
		} else {
			out = append(out, k)
		}
	}
	return out
}

// RuleDocument is an independently versioned, tenant-isolated, permission-governed Rule KB Markdown document.
type RuleDocument struct {
	TenantID            string                `json:"tenant_id,omitempty"`
	DocID               string                `json:"doc_id"`
	Scope               string                `json:"scope,omitempty"`
	Category            string                `json:"category,omitempty"`
	OverridePolicy      string                `json:"override_policy,omitempty"`
	Title               string                `json:"title"`
	Revision            int                   `json:"revision"`
	Content             string                `json:"content"`
	RequiredPermissions PermissionRequirement `json:"required_permissions"`
	DataScopes          []string              `json:"data_scopes,omitempty"`
	LinkedEntities      []string              `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string              `json:"linked_capabilities,omitempty"`
	Anchors             []string              `json:"anchors,omitempty"`
	SourcePackID        string                `json:"source_pack_id,omitempty"`
	UpdatedBy           string                `json:"updated_by,omitempty"`
	UpdatedAt           time.Time             `json:"updated_at"`
}

// RuleDocumentRevision captures an immutable audit snapshot of a single RuleDocument revision.
type RuleDocumentRevision struct {
	TenantID            string                `json:"tenant_id,omitempty"`
	DocID               string                `json:"doc_id"`
	Revision            int                   `json:"revision"`
	Title               string                `json:"title"`
	Content             string                `json:"content"`
	RequiredPermissions PermissionRequirement `json:"required_permissions"`
	DataScopes          []string              `json:"data_scopes,omitempty"`
	LinkedEntities      []string              `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string              `json:"linked_capabilities,omitempty"`
	Anchors             []string              `json:"anchors,omitempty"`
	Source              string                `json:"source"`
	ChangeNote          string                `json:"change_note,omitempty"`
	UpdatedBy           string                `json:"updated_by,omitempty"`
	UpdatedAt           time.Time             `json:"updated_at"`
}

// RuleDocumentDraft represents a pending/reviewed company global KB change submitted by a developer or admin.
type RuleDocumentDraft struct {
	DraftID             string                `json:"draft_id"`
	TenantID            string                `json:"tenant_id"`
	DocID               string                `json:"doc_id"`
	BaseRevision        int                   `json:"base_revision"`
	Title               string                `json:"title"`
	Category            string                `json:"category"`
	OverridePolicy      string                `json:"override_policy"`
	Content             string                `json:"content"`
	RequiredPermissions PermissionRequirement `json:"required_permissions"`
	DataScopes          []string              `json:"data_scopes,omitempty"`
	LinkedEntities      []string              `json:"linked_entities,omitempty"`
	LinkedCapabilities  []string              `json:"linked_capabilities,omitempty"`
	ChangeNote          string                `json:"change_note,omitempty"`
	Status              string                `json:"status"`
	SubmittedBy         string                `json:"submitted_by"`
	SubmittedAt         time.Time             `json:"submitted_at"`
	ReviewedBy          string                `json:"reviewed_by,omitempty"`
	ReviewedAt          *time.Time            `json:"reviewed_at,omitempty"`
	ReviewComment       string                `json:"review_comment,omitempty"`
}

// KnowledgeDocImpactRef describes one installed pack referencing a company global RuleDocument.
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

// KnowledgeStore persists independently versioned Rule KB documents, immutable revision history,
// and tenant-isolated company knowledge drafts.
type KnowledgeStore interface {
	UpsertDoc(ctx context.Context, doc RuleDocument, source, changeNote string) (*RuleDocument, error)
	GetDoc(ctx context.Context, docID string) (*RuleDocument, error)
	ListDocs(ctx context.Context) ([]RuleDocument, error)
	ListRevisions(ctx context.Context, docID string) ([]RuleDocumentRevision, error)
	SearchDocs(ctx context.Context, q KnowledgeSearchQuery) ([]RuleDocument, error)

	GetDocByTenant(ctx context.Context, tenantID, docID string) (*RuleDocument, error)
	ListDocsByTenant(ctx context.Context, filter KnowledgeListFilter) ([]RuleDocument, error)
	ListRevisionsByTenant(ctx context.Context, tenantID, docID string) ([]RuleDocumentRevision, error)
	CreateDraft(ctx context.Context, draft RuleDocumentDraft) (*RuleDocumentDraft, error)
	GetDraft(ctx context.Context, tenantID, draftID string) (*RuleDocumentDraft, error)
	ListDrafts(ctx context.Context, tenantID, status string) ([]RuleDocumentDraft, error)
	UpdateDraft(ctx context.Context, draft RuleDocumentDraft) (*RuleDocumentDraft, error)
}
