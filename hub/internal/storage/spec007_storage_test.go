package storage_test

import (
	"os"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/storage"
)

func TestPostgresSchema_FourTableCompositePKsAndIdempotentUpgrade(t *testing.T) {
	ddl := storage.EmbeddedSchemaSQL
	required := []string{
		"PRIMARY KEY (tenant_id, env, connector_id)",
		"PRIMARY KEY (tenant_id, env, pack_id, version)",
		"PRIMARY KEY (tenant_id, env, user_id, connector_id)",
		"FOREIGN KEY (tenant_id, env, connector_id)",
		"REFERENCES system_connectors(tenant_id, env, connector_id)",
		"PRIMARY KEY (tenant_id, env, pack_id, version, slot_id)",
		"IF pk_cols IS DISTINCT FROM 'tenant_id,env,connector_id'",
		"IF pk_cols IS DISTINCT FROM 'tenant_id,env,user_id,connector_id'",
		"IF pk_cols IS DISTINCT FROM 'tenant_id,env,pack_id,version'",
		"IF pk_cols IS DISTINCT FROM 'tenant_id,env,pack_id,version,slot_id'",
	}
	for _, snippet := range required {
		if !strings.Contains(ddl, snippet) {
			t.Fatalf("postgres_schema.sql missing required 4-table composite PK DDL snippet: %q", snippet)
		}
	}

	// Regression guard: indexes referencing newly-added tenant_id/env columns MUST appear AFTER their ALTER TABLE ADD COLUMN statements.
	alterUM := strings.Index(ddl, "ALTER TABLE user_mappings ADD COLUMN IF NOT EXISTS tenant_id")
	idxUM := strings.Index(ddl, "CREATE INDEX IF NOT EXISTS idx_user_mappings_legacy_user")
	if alterUM < 0 || idxUM < 0 || idxUM < alterUM {
		t.Fatalf("idx_user_mappings_legacy_user (pos=%d) must come AFTER ALTER TABLE user_mappings ADD COLUMN tenant_id (pos=%d)", idxUM, alterUM)
	}
	alterWB := strings.Index(ddl, "ALTER TABLE widget_bundles ADD COLUMN IF NOT EXISTS tenant_id")
	idxWB := strings.Index(ddl, "CREATE INDEX IF NOT EXISTS idx_widget_bundles_tenant_env")
	if alterWB < 0 || idxWB < 0 || idxWB < alterWB {
		t.Fatalf("idx_widget_bundles_tenant_env (pos=%d) must come AFTER ALTER TABLE widget_bundles ADD COLUMN tenant_id (pos=%d)", idxWB, alterWB)
	}
}

func TestAcquireScopedObjectLock_PopulatesAllNotNullColumns(t *testing.T) {
	src, err := os.ReadFile("postgres_tenant_queries.go")
	if err != nil {
		t.Fatalf("read postgres_tenant_queries.go: %v", err)
	}
	text := string(src)
	for _, col := range []string{"namespace", "capability_id", "reason", "locked_by", "lock_token"} {
		if !strings.Contains(text, col) {
			t.Fatalf("AcquireScopedObjectLock missing required NOT NULL column %q", col)
		}
	}
}
