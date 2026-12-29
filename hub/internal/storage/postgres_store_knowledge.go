package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresKnowledgeStore implements control.KnowledgeStore against rule_documents,
// rule_document_revisions, and rule_document_drafts with tenant_id composite key isolation.
type PostgresKnowledgeStore struct {
	pool *pgxpool.Pool
}

var _ control.KnowledgeStore = (*PostgresKnowledgeStore)(nil)

func normalizePGKnowledgeTenant(tenantID string) string {
	t := strings.TrimSpace(tenantID)
	if t == "" {
		return control.DefaultTenantID
	}
	return t
}

func (s *PostgresKnowledgeStore) UpsertDoc(ctx context.Context, doc control.RuleDocument, source, changeNote string) (*control.RuleDocument, error) {
	if err := control.NormalizeRuleDocument(&doc); err != nil {
		return nil, err
	}
	if strings.TrimSpace(source) == "" {
		source = control.KnowledgeSourceOnlineHotEdit
	}
	if doc.UpdatedAt.IsZero() {
		doc.UpdatedAt = time.Now().UTC()
	}

	reqPermsJSON, _ := json.Marshal(doc.RequiredPermissions)
	dataScopesJSON := marshalStringSliceJSON(doc.DataScopes)
	entitiesJSON := marshalStringSliceJSON(doc.LinkedEntities)
	capsJSON := marshalStringSliceJSON(doc.LinkedCapabilities)
	anchorsJSON := marshalStringSliceJSON(doc.Anchors)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var nextRev int
	err = tx.QueryRow(ctx, `
		INSERT INTO rule_documents (
			tenant_id, doc_id, scope, category, override_policy,
			title, revision, content, required_permissions, data_scopes,
			linked_entities, linked_capabilities, anchors, source_pack_id, updated_by, updated_at
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, 1, $7, $8::jsonb, $9::jsonb,
			$10::jsonb, $11::jsonb, $12::jsonb, $13, $14, $15
		)
		ON CONFLICT (tenant_id, doc_id) DO UPDATE SET
			scope = EXCLUDED.scope,
			category = EXCLUDED.category,
			override_policy = EXCLUDED.override_policy,
			title = EXCLUDED.title,
			revision = rule_documents.revision + 1,
			content = EXCLUDED.content,
			required_permissions = EXCLUDED.required_permissions,
			data_scopes = EXCLUDED.data_scopes,
			linked_entities = EXCLUDED.linked_entities,
			linked_capabilities = EXCLUDED.linked_capabilities,
			anchors = EXCLUDED.anchors,
			source_pack_id = CASE WHEN EXCLUDED.source_pack_id <> '' THEN EXCLUDED.source_pack_id ELSE rule_documents.source_pack_id END,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
		RETURNING revision
	`, doc.TenantID, doc.DocID, doc.Scope, doc.Category, doc.OverridePolicy,
		doc.Title, doc.Content, string(reqPermsJSON), dataScopesJSON,
		entitiesJSON, capsJSON, anchorsJSON, doc.SourcePackID, doc.UpdatedBy, doc.UpdatedAt).Scan(&nextRev)
	if err != nil {
		return nil, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO rule_document_revisions (
			tenant_id, doc_id, revision, title, content, required_permissions, data_scopes,
			linked_entities, linked_capabilities, anchors, source, change_note, updated_by, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6::jsonb, $7::jsonb,
			$8::jsonb, $9::jsonb, $10::jsonb, $11, $12, $13, $14
		)
	`, doc.TenantID, doc.DocID, nextRev, doc.Title, doc.Content, string(reqPermsJSON), dataScopesJSON,
		entitiesJSON, capsJSON, anchorsJSON, source, strings.TrimSpace(changeNote), doc.UpdatedBy, doc.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	doc.Revision = nextRev
	return &doc, nil
}

func (s *PostgresKnowledgeStore) GetDoc(ctx context.Context, docID string) (*control.RuleDocument, error) {
	return s.GetDocByTenant(ctx, control.DefaultTenantID, docID)
}

func (s *PostgresKnowledgeStore) GetDocByTenant(ctx context.Context, tenantID, docID string) (*control.RuleDocument, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT tenant_id, doc_id, scope, category, override_policy,
			title, revision, content, required_permissions, data_scopes,
			linked_entities, linked_capabilities, anchors, source_pack_id, updated_by, updated_at
		FROM rule_documents
		WHERE tenant_id = $1 AND doc_id = $2
	`, normalizePGKnowledgeTenant(tenantID), strings.TrimSpace(docID))
	doc, err := scanRuleDocRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", control.ErrKnowledgeDocNotFound, docID)
	}
	if err != nil {
		return nil, err
	}
	return &doc, nil
}

func (s *PostgresKnowledgeStore) ListDocs(ctx context.Context) ([]control.RuleDocument, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, doc_id, scope, category, override_policy,
			title, revision, content, required_permissions, data_scopes,
			linked_entities, linked_capabilities, anchors, source_pack_id, updated_by, updated_at
		FROM rule_documents
		ORDER BY tenant_id ASC, doc_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []control.RuleDocument
	for rows.Next() {
		doc, err := scanRuleDocRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}

func (s *PostgresKnowledgeStore) ListDocsByTenant(ctx context.Context, filter control.KnowledgeListFilter) ([]control.RuleDocument, error) {
	tid := normalizePGKnowledgeTenant(filter.TenantID)
	conds := []string{"tenant_id = $1"}
	args := []any{tid}
	argIdx := 2

	if sc := strings.TrimSpace(filter.Scope); sc != "" {
		conds = append(conds, fmt.Sprintf("scope = $%d", argIdx))
		args = append(args, sc)
		argIdx++
	}
	if cat := strings.TrimSpace(filter.Category); cat != "" {
		conds = append(conds, fmt.Sprintf("LOWER(category) = LOWER($%d)", argIdx))
		args = append(args, cat)
		argIdx++
	}
	queryStr := strings.TrimSpace(filter.Query)
	queryArgIdx := 0
	if queryStr != "" {
		queryArgIdx = argIdx
		likePattern := "%" + queryStr + "%"
		conds = append(conds, fmt.Sprintf("(search_tsv @@ plainto_tsquery('simple', $%d) OR title ILIKE $%d OR content ILIKE $%d OR doc_id ILIKE $%d)", argIdx, argIdx+1, argIdx+1, argIdx+1))
		args = append(args, queryStr, likePattern)
		argIdx += 2
	}

	sqlStr := `SELECT tenant_id, doc_id, scope, category, override_policy,
			title, revision, content, required_permissions, data_scopes,
			linked_entities, linked_capabilities, anchors, source_pack_id, updated_by, updated_at
		FROM rule_documents WHERE ` + strings.Join(conds, " AND ")
	if queryArgIdx > 0 {
		sqlStr += fmt.Sprintf(" ORDER BY ts_rank(search_tsv, plainto_tsquery('simple', $%d)) DESC, doc_id ASC", queryArgIdx)
	} else {
		sqlStr += " ORDER BY doc_id ASC"
	}

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]control.RuleDocument, 0)
	for rows.Next() {
		doc, err := scanRuleDocRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}

func (s *PostgresKnowledgeStore) ListRevisions(ctx context.Context, docID string) ([]control.RuleDocumentRevision, error) {
	return s.ListRevisionsByTenant(ctx, control.DefaultTenantID, docID)
}

func (s *PostgresKnowledgeStore) ListRevisionsByTenant(ctx context.Context, tenantID, docID string) ([]control.RuleDocumentRevision, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, doc_id, revision, title, content, required_permissions, data_scopes,
			linked_entities, linked_capabilities, anchors, source, change_note, updated_by, updated_at
		FROM rule_document_revisions
		WHERE tenant_id = $1 AND doc_id = $2
		ORDER BY revision ASC
	`, normalizePGKnowledgeTenant(tenantID), strings.TrimSpace(docID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []control.RuleDocumentRevision
	for rows.Next() {
		var rev control.RuleDocumentRevision
		var reqPermsBytes, dsBytes, entBytes, capBytes, ancBytes []byte
		if err := rows.Scan(
			&rev.TenantID, &rev.DocID, &rev.Revision, &rev.Title, &rev.Content, &reqPermsBytes, &dsBytes,
			&entBytes, &capBytes, &ancBytes, &rev.Source, &rev.ChangeNote, &rev.UpdatedBy, &rev.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(reqPermsBytes, &rev.RequiredPermissions)
		_ = json.Unmarshal(dsBytes, &rev.DataScopes)
		_ = json.Unmarshal(entBytes, &rev.LinkedEntities)
		_ = json.Unmarshal(capBytes, &rev.LinkedCapabilities)
		_ = json.Unmarshal(ancBytes, &rev.Anchors)
		out = append(out, rev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %s", control.ErrKnowledgeDocNotFound, docID)
	}
	return out, nil
}

// BuildRuleSearchSQL constructs the parameterized PostgreSQL full-text + tenant + entity + capability query for rule_documents.
func BuildRuleSearchSQL(q control.KnowledgeSearchQuery) (string, []any) {
	var conds []string
	var args []any
	argIdx := 1

	if tid := strings.TrimSpace(q.TenantID); tid != "" {
		conds = append(conds, fmt.Sprintf("tenant_id = $%d", argIdx))
		args = append(args, tid)
		argIdx++
	}

	queryStr := strings.TrimSpace(q.Query)
	queryArgIdx := 0
	if queryStr != "" {
		queryArgIdx = argIdx
		likePattern := "%" + queryStr + "%"
		conds = append(conds, fmt.Sprintf("(search_tsv @@ plainto_tsquery('simple', $%d) OR title ILIKE $%d OR content ILIKE $%d OR doc_id ILIKE $%d)", argIdx, argIdx+1, argIdx+1, argIdx+1))
		args = append(args, queryStr, likePattern)
		argIdx += 2
	}
	if ent := strings.TrimSpace(q.Entity); ent != "" {
		entJSON, _ := json.Marshal([]string{ent})
		conds = append(conds, fmt.Sprintf("linked_entities @> $%d::jsonb", argIdx))
		args = append(args, string(entJSON))
		argIdx++
	}
	if capID := strings.TrimSpace(q.CapabilityID); capID != "" {
		capJSON, _ := json.Marshal([]string{capID})
		conds = append(conds, fmt.Sprintf("linked_capabilities @> $%d::jsonb", argIdx))
		args = append(args, string(capJSON))
		argIdx++
	}

	sqlStr := `SELECT tenant_id, doc_id, scope, category, override_policy, title, revision, content, required_permissions, data_scopes, linked_entities, linked_capabilities, anchors, source_pack_id, updated_by, updated_at FROM rule_documents`
	if len(conds) > 0 {
		sqlStr += " WHERE " + strings.Join(conds, " AND ")
	}
	if queryArgIdx > 0 {
		sqlStr += fmt.Sprintf(" ORDER BY ts_rank(search_tsv, plainto_tsquery('simple', $%d)) DESC, doc_id ASC", queryArgIdx)
	} else {
		sqlStr += " ORDER BY doc_id ASC"
	}
	if q.Limit > 0 {
		sqlStr += fmt.Sprintf(" LIMIT $%d", argIdx)
		args = append(args, q.Limit)
	}
	return sqlStr, args
}

func (s *PostgresKnowledgeStore) SearchDocs(ctx context.Context, q control.KnowledgeSearchQuery) ([]control.RuleDocument, error) {
	sqlStr, args := BuildRuleSearchSQL(q)
	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []control.RuleDocument
	for rows.Next() {
		doc, err := scanRuleDocRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}

func (s *PostgresKnowledgeStore) CreateDraft(ctx context.Context, draft control.RuleDocumentDraft) (*control.RuleDocumentDraft, error) {
	draft.DraftID = strings.TrimSpace(draft.DraftID)
	draft.TenantID = normalizePGKnowledgeTenant(draft.TenantID)
	draft.DocID = strings.TrimSpace(draft.DocID)
	if draft.DraftID == "" || draft.DocID == "" {
		return nil, fmt.Errorf("%w: draft_id and doc_id are required", control.ErrInvalidRequest)
	}
	if draft.SubmittedAt.IsZero() {
		draft.SubmittedAt = time.Now().UTC()
	}
	if strings.TrimSpace(draft.Category) == "" {
		draft.Category = control.KnowledgeCategoryDefault
	}
	if strings.TrimSpace(draft.OverridePolicy) == "" {
		draft.OverridePolicy = control.KnowledgePolicyOverridable
	}
	if strings.TrimSpace(draft.Status) == "" {
		draft.Status = control.KnowledgeDraftStatusPending
	}

	reqPermsJSON, _ := json.Marshal(draft.RequiredPermissions)
	dataScopesJSON := marshalStringSliceJSON(draft.DataScopes)
	entitiesJSON := marshalStringSliceJSON(draft.LinkedEntities)
	capsJSON := marshalStringSliceJSON(draft.LinkedCapabilities)

	_, err := s.pool.Exec(ctx, `
		INSERT INTO rule_document_drafts (
			draft_id, tenant_id, doc_id, base_revision, title, category, override_policy,
			content, required_permissions, data_scopes, linked_entities, linked_capabilities,
			change_note, status, submitted_by, submitted_at, reviewed_by, reviewed_at, review_comment
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9::jsonb, $10::jsonb, $11::jsonb, $12::jsonb,
			$13, $14, $15, $16, NULLIF($17, ''), $18, NULLIF($19, '')
		)
	`, draft.DraftID, draft.TenantID, draft.DocID, draft.BaseRevision, draft.Title, draft.Category, draft.OverridePolicy,
		draft.Content, string(reqPermsJSON), dataScopesJSON, entitiesJSON, capsJSON,
		draft.ChangeNote, draft.Status, draft.SubmittedBy, draft.SubmittedAt, draft.ReviewedBy, draft.ReviewedAt, draft.ReviewComment)
	if err != nil {
		return nil, err
	}
	return &draft, nil
}

func (s *PostgresKnowledgeStore) GetDraft(ctx context.Context, tenantID, draftID string) (*control.RuleDocumentDraft, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT draft_id, tenant_id, doc_id, base_revision, title, category, override_policy,
			content, required_permissions, data_scopes, linked_entities, linked_capabilities,
			change_note, status, submitted_by, submitted_at,
			COALESCE(reviewed_by, ''), reviewed_at, COALESCE(review_comment, '')
		FROM rule_document_drafts
		WHERE tenant_id = $1 AND draft_id = $2
	`, normalizePGKnowledgeTenant(tenantID), strings.TrimSpace(draftID))
	d, err := scanRuleDocDraftRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", control.ErrKnowledgeDraftNotFound, draftID)
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *PostgresKnowledgeStore) ListDrafts(ctx context.Context, tenantID, status string) ([]control.RuleDocumentDraft, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT draft_id, tenant_id, doc_id, base_revision, title, category, override_policy,
			content, required_permissions, data_scopes, linked_entities, linked_capabilities,
			change_note, status, submitted_by, submitted_at,
			COALESCE(reviewed_by, ''), reviewed_at, COALESCE(review_comment, '')
		FROM rule_document_drafts
		WHERE tenant_id = $1 AND ($2 = '' OR status = $2)
		ORDER BY submitted_at DESC, draft_id ASC
	`, normalizePGKnowledgeTenant(tenantID), strings.TrimSpace(status))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]control.RuleDocumentDraft, 0)
	for rows.Next() {
		d, err := scanRuleDocDraftRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *PostgresKnowledgeStore) UpdateDraft(ctx context.Context, draft control.RuleDocumentDraft) (*control.RuleDocumentDraft, error) {
	tid := normalizePGKnowledgeTenant(draft.TenantID)
	tag, err := s.pool.Exec(ctx, `
		UPDATE rule_document_drafts
		SET status = $3,
			reviewed_by = NULLIF($4, ''),
			reviewed_at = $5,
			review_comment = NULLIF($6, '')
		WHERE tenant_id = $1 AND draft_id = $2
	`, tid, strings.TrimSpace(draft.DraftID), draft.Status, draft.ReviewedBy, draft.ReviewedAt, draft.ReviewComment)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, fmt.Errorf("%w: %s", control.ErrKnowledgeDraftNotFound, draft.DraftID)
	}
	draft.TenantID = tid
	return &draft, nil
}

func scanRuleDocRow(row rowScanner) (control.RuleDocument, error) {
	var doc control.RuleDocument
	var reqPermsBytes, dsBytes, entBytes, capBytes, ancBytes []byte
	if err := row.Scan(
		&doc.TenantID, &doc.DocID, &doc.Scope, &doc.Category, &doc.OverridePolicy,
		&doc.Title, &doc.Revision, &doc.Content, &reqPermsBytes, &dsBytes,
		&entBytes, &capBytes, &ancBytes, &doc.SourcePackID, &doc.UpdatedBy, &doc.UpdatedAt,
	); err != nil {
		return control.RuleDocument{}, err
	}
	_ = json.Unmarshal(reqPermsBytes, &doc.RequiredPermissions)
	_ = json.Unmarshal(dsBytes, &doc.DataScopes)
	_ = json.Unmarshal(entBytes, &doc.LinkedEntities)
	_ = json.Unmarshal(capBytes, &doc.LinkedCapabilities)
	_ = json.Unmarshal(ancBytes, &doc.Anchors)
	return doc, nil
}

func scanRuleDocDraftRow(row rowScanner) (control.RuleDocumentDraft, error) {
	var d control.RuleDocumentDraft
	var reqPermsBytes, dsBytes, entBytes, capBytes []byte
	if err := row.Scan(
		&d.DraftID, &d.TenantID, &d.DocID, &d.BaseRevision, &d.Title, &d.Category, &d.OverridePolicy,
		&d.Content, &reqPermsBytes, &dsBytes, &entBytes, &capBytes,
		&d.ChangeNote, &d.Status, &d.SubmittedBy, &d.SubmittedAt,
		&d.ReviewedBy, &d.ReviewedAt, &d.ReviewComment,
	); err != nil {
		return control.RuleDocumentDraft{}, err
	}
	_ = json.Unmarshal(reqPermsBytes, &d.RequiredPermissions)
	_ = json.Unmarshal(dsBytes, &d.DataScopes)
	_ = json.Unmarshal(entBytes, &d.LinkedEntities)
	_ = json.Unmarshal(capBytes, &d.LinkedCapabilities)
	return d, nil
}

func marshalStringSliceJSON(sl []string) string {
	if len(sl) == 0 {
		return "[]"
	}
	b, err := json.Marshal(sl)
	if err != nil {
		return "[]"
	}
	return string(b)
}
