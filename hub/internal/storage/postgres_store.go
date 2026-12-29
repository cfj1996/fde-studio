package storage

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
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

// PostgresStores bundles all PostgreSQL-backed Enterprise Hub repositories sharing one pgxpool.Pool.
type PostgresStores struct {
	Pool         *pgxpool.Pool
	Packs        *PostgresPackStore
	Connectors   *PostgresConnectorStore
	UserMappings *PostgresUserMappingStore
	Submissions  *PostgresSubmissionStore
	Knowledge    *PostgresKnowledgeStore
	Widgets      *PostgresWidgetBundleStore
	Policies     *PostgresStudioPolicyStore
}

// NewPostgresStores creates all PostgreSQL repositories backed by pool.
func NewPostgresStores(pool *pgxpool.Pool, hubEnv string) *PostgresStores {
	if strings.TrimSpace(hubEnv) == "" {
		hubEnv = pack.EnvDev
	}
	return &PostgresStores{
		Pool:         pool,
		Packs:        &PostgresPackStore{pool: pool, hubEnv: hubEnv, tenantID: control.DefaultTenantID},
		Connectors:   &PostgresConnectorStore{pool: pool, tenantID: control.DefaultTenantID},
		UserMappings: &PostgresUserMappingStore{pool: pool, hubEnv: hubEnv, tenantID: control.DefaultTenantID},
		Submissions:  &PostgresSubmissionStore{pool: pool},
		Knowledge:    &PostgresKnowledgeStore{pool: pool},
		Widgets:      &PostgresWidgetBundleStore{pool: pool, hubEnv: hubEnv, tenantID: control.DefaultTenantID},
		Policies:     &PostgresStudioPolicyStore{pool: pool},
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

func defaultTenant(tid string) string {
	if s := strings.TrimSpace(tid); s != "" {
		return s
	}
	return control.DefaultTenantID
}

func defaultEnv(env string) string {
	if s := strings.ToLower(strings.TrimSpace(env)); s != "" {
		return s
	}
	return pack.EnvProd
}

// --- 1. PostgresPackStore ---

// PostgresPackStore implements control.PackStore against installed_packs(tenant_id, env, pack_id, version).
type PostgresPackStore struct {
	pool     *pgxpool.Pool
	hubEnv   string
	tenantID string
}

var _ control.PackStore = (*PostgresPackStore)(nil)

func (s *PostgresPackStore) InstallPack(ctx context.Context, p *pack.Pack, installedBy string, activate bool) (*control.InstalledPackRecord, error) {
	if p == nil || strings.TrimSpace(p.Manifest.ID) == "" || strings.TrimSpace(p.Manifest.Version) == "" {
		return nil, fmt.Errorf("%w: pack manifest id and version are required", control.ErrInvalidRequest)
	}
	rawJSON, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	manifestJSON, err := json.Marshal(p.Manifest)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(rawJSON)
	checksum := hex.EncodeToString(sum[:])

	tid := defaultTenant(s.tenantID)
	env := s.hubEnv
	if env == "" {
		for _, c := range p.Connectors {
			if c.Env != "" {
				env = c.Env
				break
			}
		}
	}
	if env == "" {
		env = pack.EnvDev
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var hasActive bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM installed_packs WHERE tenant_id = $1 AND env = $2 AND pack_id = $3 AND status = 'active')`, tid, env, p.Manifest.ID).Scan(&hasActive)

	status := control.PackStatusInactive
	if activate || !hasActive {
		status = control.PackStatusActive
		if _, err := tx.Exec(ctx, `UPDATE installed_packs SET status = 'inactive' WHERE tenant_id = $1 AND env = $2 AND pack_id = $3 AND status = 'active' AND version <> $4`, tid, env, p.Manifest.ID, p.Manifest.Version); err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC()
	_, err = tx.Exec(ctx, `
		INSERT INTO installed_packs (tenant_id, env, pack_id, version, namespace, status, pack_manifest, pack_yaml, checksum_sha256, installed_by, installed_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9, $10, $11)
		ON CONFLICT (tenant_id, env, pack_id, version) DO UPDATE SET
			namespace = EXCLUDED.namespace,
			status = EXCLUDED.status,
			pack_manifest = EXCLUDED.pack_manifest,
			pack_yaml = EXCLUDED.pack_yaml,
			checksum_sha256 = EXCLUDED.checksum_sha256,
			installed_by = EXCLUDED.installed_by,
			installed_at = EXCLUDED.installed_at
	`, tid, env, p.Manifest.ID, p.Manifest.Version, p.Manifest.Namespace, status, string(manifestJSON), string(rawJSON), checksum, installedBy, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	return &control.InstalledPackRecord{
		PackID:      p.Manifest.ID,
		Version:     p.Manifest.Version,
		Namespace:   p.Manifest.Namespace,
		Env:         env,
		Status:      status,
		InstalledBy: installedBy,
		InstalledAt: now,
		Pack:        p,
	}, nil
}

func (s *PostgresPackStore) RollbackPack(ctx context.Context, packID, targetVersion string) (*control.InstalledPackRecord, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tid := defaultTenant(s.tenantID)
	env := defaultEnv(s.hubEnv)
	target := strings.TrimSpace(targetVersion)
	if target == "" {
		err := tx.QueryRow(ctx, `
			SELECT version FROM installed_packs
			WHERE tenant_id = $1 AND env = $2 AND pack_id = $3 AND status <> 'active'
			ORDER BY installed_at DESC
			LIMIT 1
		`, tid, env, packID).Scan(&target)
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM installed_packs WHERE tenant_id = $1 AND env = $2 AND pack_id = $3)`, tid, env, packID).Scan(&exists)
			if !exists {
				return nil, fmt.Errorf("%w: %s", control.ErrPackNotFound, packID)
			}
			return nil, fmt.Errorf("%w: pack %s", control.ErrNoPreviousVersion, packID)
		}
		if err != nil {
			return nil, err
		}
	}

	var rec control.InstalledPackRecord
	var rawPack string
	err = tx.QueryRow(ctx, `
		SELECT pack_id, version, namespace, env, installed_by, installed_at, pack_yaml
		FROM installed_packs
		WHERE tenant_id = $1 AND env = $2 AND pack_id = $3 AND version = $4
	`, tid, env, packID, target).Scan(&rec.PackID, &rec.Version, &rec.Namespace, &rec.Env, &rec.InstalledBy, &rec.InstalledAt, &rawPack)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s@%s", control.ErrPackVersionNotFound, packID, target)
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `UPDATE installed_packs SET status = 'rolled_back' WHERE tenant_id = $1 AND env = $2 AND pack_id = $3 AND status = 'active' AND version <> $4`, tid, env, packID, target); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE installed_packs SET status = 'active' WHERE tenant_id = $1 AND env = $2 AND pack_id = $3 AND version = $4`, tid, env, packID, target); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	p, err := pack.LoadPackFromBytes([]byte(rawPack))
	if err != nil {
		return nil, err
	}
	rec.Status = control.PackStatusActive
	rec.Pack = p
	return &rec, nil
}

func (s *PostgresPackStore) GetPack(ctx context.Context, packID, packVersion string) (*pack.Pack, error) {
	tid := defaultTenant(s.tenantID)
	env := defaultEnv(s.hubEnv)
	ver := strings.TrimSpace(packVersion)
	var rawPack string
	var err error
	if ver == "" {
		err = s.pool.QueryRow(ctx, `SELECT pack_yaml FROM installed_packs WHERE tenant_id = $1 AND env = $2 AND pack_id = $3 AND status = 'active' LIMIT 1`, tid, env, packID).Scan(&rawPack)
	} else {
		err = s.pool.QueryRow(ctx, `SELECT pack_yaml FROM installed_packs WHERE tenant_id = $1 AND env = $2 AND pack_id = $3 AND version = $4`, tid, env, packID, ver).Scan(&rawPack)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		if ver == "" {
			return nil, fmt.Errorf("%w: %s", control.ErrPackNotFound, packID)
		}
		return nil, fmt.Errorf("%w: %s@%s", control.ErrPackVersionNotFound, packID, ver)
	}
	if err != nil {
		return nil, err
	}
	return pack.LoadPackFromBytes([]byte(rawPack))
}

func (s *PostgresPackStore) GetActivePack(ctx context.Context, packID string) (*pack.Pack, error) {
	return s.GetPack(ctx, packID, "")
}

func (s *PostgresPackStore) ListPacks(ctx context.Context) ([]control.PackSummary, error) {
	tid := defaultTenant(s.tenantID)
	env := defaultEnv(s.hubEnv)
	rows, err := s.pool.Query(ctx, `
		SELECT pack_id, version, namespace, env, status, installed_by, installed_at
		FROM installed_packs
		WHERE tenant_id = $1 AND env = $2
		ORDER BY pack_id ASC, version ASC
	`, tid, env)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byID := make(map[string]*control.PackSummary)
	var ids []string
	for rows.Next() {
		var packID, version, ns, rowEnv, status, installedBy string
		var installedAt time.Time
		if err := rows.Scan(&packID, &version, &ns, &rowEnv, &status, &installedBy, &installedAt); err != nil {
			return nil, err
		}
		sum, ok := byID[packID]
		if !ok {
			sum = &control.PackSummary{PackID: packID, Namespace: ns, Env: rowEnv}
			byID[packID] = sum
			ids = append(ids, packID)
		}
		sum.Versions = append(sum.Versions, version)
		if status == control.PackStatusActive {
			sum.ActiveVersion = version
			sum.Namespace = ns
			sum.Env = rowEnv
			sum.InstalledBy = installedBy
			sum.InstalledAt = installedAt
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(ids)
	out := make([]control.PackSummary, 0, len(ids))
	for _, id := range ids {
		out = append(out, *byID[id])
	}
	return out, nil
}

func (s *PostgresPackStore) ResolvePackVersion(ctx context.Context, packID, semverRange string) (*pack.Pack, error) {
	tid := defaultTenant(s.tenantID)
	env := defaultEnv(s.hubEnv)
	rows, err := s.pool.Query(ctx, `SELECT version FROM installed_packs WHERE tenant_id = $1 AND env = $2 AND pack_id = $3`, tid, env, strings.TrimSpace(packID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var versions []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("%w: %s", control.ErrPackNotFound, packID)
	}
	constraint := strings.TrimSpace(semverRange)
	if constraint == "" {
		constraint = "*"
	}
	bestVer, err := pack.SelectLatestMatchingVersion(versions, constraint)
	if err != nil {
		return nil, fmt.Errorf("%w: %s@%s: %v", control.ErrPackVersionNotFound, packID, constraint, err)
	}
	return s.GetPack(ctx, packID, bestVer)
}

func (s *PostgresPackStore) ValidateDependencyGraph(ctx context.Context, candidate *pack.Pack) error {
	return control.ValidatePackDependencyGraph(ctx, s, candidate)
}
