package main

import (
	"context"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type hubSeedReport struct {
	SchemaApplied  bool
	OrgNodeCreated bool
	UsersCreated   int
	UsersSkipped   int
}

func seedHub(ctx context.Context, dsn string, cfg seedConfig) (hubSeedReport, error) {
	var rep hubSeedReport
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return rep, fmt.Errorf("connect fde_hub: %w", err)
	}
	defer pool.Close()

	// 1. Apply hub postgres schema if users table is missing (fresh DB on new machine).
	var hasUsersTable bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.users') IS NOT NULL`).Scan(&hasUsersTable); err != nil {
		return rep, fmt.Errorf("check fde_hub schema: %w", err)
	}
	if !hasUsersTable {
		sqlBytes, err := os.ReadFile(cfg.HubSchemaPath)
		if err != nil {
			return rep, fmt.Errorf("read hub schema %s: %w", cfg.HubSchemaPath, err)
		}
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			return rep, fmt.Errorf("apply hub schema: %w", err)
		}
		rep.SchemaApplied = true
	}

	// 2. Ensure tenant root org node.
	orgNodeID := "tenant:" + devTenantID
	tag, err := pool.Exec(ctx, `
		INSERT INTO org_nodes (id, name, type, parent_id)
		VALUES ($1, $2, 'company', NULL)
		ON CONFLICT (id) DO NOTHING
	`, orgNodeID, devTenantName)
	if err != nil {
		return rep, fmt.Errorf("insert hub org_node: %w", err)
	}
	rep.OrgNodeCreated = tag.RowsAffected() > 0

	// 3. Ensure default dev users (bcrypt password hash, zero plaintext).
	pwHash, err := bcrypt.GenerateFromPassword([]byte(cfg.DevUserPass), bcrypt.DefaultCost)
	if err != nil {
		return rep, fmt.Errorf("hash dev user password: %w", err)
	}

	devUsers := []struct {
		id    string
		email string
		name  string
		role  string
	}{
		{id: "usr_dev_tenant_admin", email: "test1@qq.com", name: "租户主管理员", role: "tenant_admin"},
		{id: "usr_dev_fde_developer", email: "fed-test1@qq.com", name: "测试1", role: "fde_developer"},
	}

	for _, u := range devUsers {
		tag, err := pool.Exec(ctx, `
			INSERT INTO users (user_id, tenant_id, email, display_name, password_hash, role, status, auth_source, org_node_id)
			VALUES ($1, $2, $3, $4, $5, $6, 'active', 'local', $7)
			ON CONFLICT (tenant_id, email) DO NOTHING
		`, u.id, devTenantID, u.email, u.name, string(pwHash), u.role, orgNodeID)
		if err != nil {
			return rep, fmt.Errorf("insert hub user %s: %w", u.email, err)
		}
		if tag.RowsAffected() > 0 {
			rep.UsersCreated++
		} else {
			rep.UsersSkipped++
		}
	}

	return rep, nil
}
