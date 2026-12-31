package storage

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed postgres_schema.sql
var EmbeddedSchemaSQL string

// OpenPool connects to PostgreSQL using pgxpool and verifies connectivity.
func OpenPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf("storage: empty postgres dsn")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("storage: parse postgres dsn: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("storage: open postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("storage: ping postgres: %w", err)
	}
	return pool, nil
}

// ApplySchema executes the embedded greenfield DDL idempotently against pool.
func ApplySchema(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("storage: nil postgres pool")
	}
	if _, err := pool.Exec(ctx, EmbeddedSchemaSQL); err != nil {
		return fmt.Errorf("storage: apply postgres schema: %w", err)
	}
	return nil
}

// PostgresStores bundles PostgreSQL-backed Enterprise Hub repositories sharing one pgxpool.Pool.
type PostgresStores struct {
	Pool      *pgxpool.Pool
	Knowledge *PostgresKnowledgeStore
	Policies  *PostgresStudioPolicyStore
}

// NewPostgresStores creates PostgreSQL repositories backed by pool.
func NewPostgresStores(pool *pgxpool.Pool, _ string) *PostgresStores {
	return &PostgresStores{
		Pool:      pool,
		Knowledge: &PostgresKnowledgeStore{pool: pool},
		Policies:  &PostgresStudioPolicyStore{pool: pool},
	}
}

// Close releases the underlying pgxpool.Pool.
func (s *PostgresStores) Close() {
	if s != nil && s.Pool != nil {
		s.Pool.Close()
	}
}

type rowScanner interface {
	Scan(dest ...any) error
}

// PostgresStudioPolicyStore implements control.StudioPolicyStore against studio_policies.
type PostgresStudioPolicyStore struct {
	pool *pgxpool.Pool
}

var _ control.StudioPolicyStore = (*PostgresStudioPolicyStore)(nil)

func (s *PostgresStudioPolicyStore) GetStudioPolicy(ctx context.Context) (*control.StudioPolicy, error) {
	var raw string
	err := s.pool.QueryRow(ctx, `SELECT policy_json::text FROM studio_policies WHERE id = 1`).Scan(&raw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	var p control.StudioPolicy
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *PostgresStudioPolicyStore) UpsertStudioPolicy(ctx context.Context, p control.StudioPolicy) error {
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now().UTC()
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO studio_policies (id, policy_json, updated_by, updated_at)
		VALUES (1, $1::jsonb, $2, $3)
		ON CONFLICT (id) DO UPDATE SET
			policy_json = EXCLUDED.policy_json,
			updated_by  = EXCLUDED.updated_by,
			updated_at  = EXCLUDED.updated_at
	`, string(b), p.UpdatedBy, p.UpdatedAt)
	return err
}
