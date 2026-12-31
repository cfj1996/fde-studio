package storage_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/storage"
)

func TestPostgresSchemaEmbedAndInterfaces(t *testing.T) {
	sql := storage.EmbeddedSchemaSQL
	requiredTables := []string{
		"CREATE TABLE IF NOT EXISTS users",
		"CREATE TABLE IF NOT EXISTS user_sessions",
		"CREATE TABLE IF NOT EXISTS rule_documents",
		"CREATE TABLE IF NOT EXISTS rule_document_revisions",
		"CREATE TABLE IF NOT EXISTS rule_document_drafts",
		"CREATE TABLE IF NOT EXISTS studio_policies",
	}
	for _, tbl := range requiredTables {
		if !strings.Contains(sql, tbl) {
			t.Fatalf("EmbeddedSchemaSQL missing %q", tbl)
		}
	}

	stores := storage.NewPostgresStores(nil, "dev")
	var _ control.KnowledgeStore = stores.Knowledge
	var _ control.StudioPolicyStore = stores.Policies

	dsn := strings.TrimSpace(os.Getenv("HUB_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("HUB_TEST_DATABASE_URL not set; skipping live PostgreSQL round-trip test")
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
	live := storage.NewPostgresStores(pool, "dev")
	doc, err := live.Knowledge.UpsertDoc(ctx, control.RuleDocument{
		DocID:               "smoke-doc",
		Title:               "Smoke Policy",
		Content:             "Orders above 500 require finance approval.",
		RequiredPermissions: control.PermissionRequirement{Keys: []string{"order:read"}},
		UpdatedBy:           "test-admin",
	}, control.KnowledgeSourceOnlineHotEdit, "smoke")
	if err != nil || doc.Revision < 1 {
		t.Fatalf("UpsertDoc: doc=%+v err=%v", doc, err)
	}
}
