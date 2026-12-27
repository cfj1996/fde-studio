package storage_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/storage"
)

func TestPostgresSchemaAndStoreWiring(t *testing.T) {
	ddl := storage.EmbeddedSchemaSQL
	requiredSnippets := []string{
		"CREATE TABLE IF NOT EXISTS system_connectors",
		"CREATE TABLE IF NOT EXISTS installed_packs",
		"CREATE TABLE IF NOT EXISTS platform_admins",
		"'pack_submitter'",
		"CREATE TABLE IF NOT EXISTS pack_submissions",
		"CREATE TABLE IF NOT EXISTS rule_documents",
		"CREATE INDEX IF NOT EXISTS idx_rule_documents_search_tsv ON rule_documents USING GIN (search_tsv)",
		"CREATE TABLE IF NOT EXISTS rule_document_revisions",
		"CREATE TABLE IF NOT EXISTS widget_bundles",
		"CREATE TABLE IF NOT EXISTS studio_policies",
	}
	for _, snip := range requiredSnippets {
		if !strings.Contains(ddl, snip) {
			t.Fatalf("EmbeddedSchemaSQL missing required DDL snippet: %q", snip)
		}
	}

	// Verify SQL search query builder for FTS + entity + capability + limit.
	sqlStr, args := storage.BuildRuleSearchSQL(control.KnowledgeSearchQuery{
		Query:        "refund threshold",
		Entity:       "order",
		CapabilityID: "order.refund",
		Limit:        5,
	})
	if !strings.Contains(sqlStr, "search_tsv @@ plainto_tsquery('simple', $1)") {
		t.Fatalf("expected FTS tsquery clause in SQL, got: %s", sqlStr)
	}
	if !strings.Contains(sqlStr, "linked_entities @>") || !strings.Contains(sqlStr, "linked_capabilities @>") {
		t.Fatalf("expected entity and capability JSONB containment filters, got: %s", sqlStr)
	}
	if !strings.Contains(sqlStr, "LIMIT $5") || len(args) != 5 {
		t.Fatalf("expected 5 bound args with LIMIT $5, got sql=%s args=%v", sqlStr, args)
	}

	// Verify store bundle constructor compiles & satisfies every control store interface.
	stores := storage.NewPostgresStores(nil, pack.EnvDev)
	var _ control.PackStore = stores.Packs
	var _ control.ConnectorStore = stores.Connectors
	var _ control.UserMappingStore = stores.UserMappings
	var _ control.SubmissionStore = stores.Submissions
	var _ control.KnowledgeStore = stores.Knowledge
	var _ control.WidgetBundleStore = stores.Widgets
	var _ control.StudioPolicyStore = stores.Policies

	t.Run("live_postgres", func(t *testing.T) {
		// If TEST_POSTGRES_DSN is configured in CI/local environment, run live PostgreSQL migration & CRUD verification.
		dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN not set; skipping live PostgreSQL query execution")
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		pool, err := storage.OpenPool(ctx, dsn)
		if err != nil {
			t.Fatalf("OpenPool: %v", err)
		}
		defer pool.Close()

		if err := storage.ApplySchema(ctx, pool); err != nil {
			t.Fatalf("ApplySchema: %v", err)
		}

		live := storage.NewPostgresStores(pool, pack.EnvDev)
		docID := "pg-test-rule-" + time.Now().UTC().Format("20060102150405")
		created, err := live.Knowledge.UpsertDoc(ctx, control.RuleDocument{
			DocID:   docID,
			Title:   "Postgres FTS Policy",
			Content: "Orders above 500 require finance approval.",
			RequiredPermissions: pack.PermissionRequirement{
				ConnectorID: "order-api",
				Keys:        []string{"policy:read"},
			},
			LinkedEntities:     []string{"order"},
			LinkedCapabilities: []string{"order.refund"},
			UpdatedBy:          "pg-test",
		}, control.KnowledgeSourceOnlineHotEdit, "initial")
		if err != nil {
			t.Fatalf("UpsertDoc live: %v", err)
		}
		if created.Revision < 1 {
			t.Fatalf("expected revision >= 1, got %d", created.Revision)
		}

		hits, err := live.Knowledge.SearchDocs(ctx, control.KnowledgeSearchQuery{
			Query:  "finance approval",
			Entity: "order",
			Limit:  5,
		})
		if err != nil {
			t.Fatalf("SearchDocs live: %v", err)
		}
		found := false
		for _, h := range hits {
			if h.DocID == docID {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected live FTS search to find %q, got %+v", docID, hits)
		}
	})
}
