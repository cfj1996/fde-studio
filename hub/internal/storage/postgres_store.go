package storage

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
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
	return &PostgresStores{
		Pool:         pool,
		Packs:        &PostgresPackStore{pool: pool, hubEnv: hubEnv},
		Connectors:   &PostgresConnectorStore{pool: pool},
		UserMappings: &PostgresUserMappingStore{pool: pool},
		Submissions:  &PostgresSubmissionStore{pool: pool},
		Knowledge:    &PostgresKnowledgeStore{pool: pool},
		Widgets:      &PostgresWidgetBundleStore{pool: pool},
		Policies:     &PostgresStudioPolicyStore{pool: pool},
	}
}

// Close releases the underlying pgxpool.Pool.
func (s *PostgresStores) Close() {
	if s != nil && s.Pool != nil {
		s.Pool.Close()
	}
}

// --- 1. PostgresPackStore ---

// PostgresPackStore implements control.PackStore against installed_packs.
type PostgresPackStore struct {
	pool   *pgxpool.Pool
	hubEnv string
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
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM installed_packs WHERE pack_id = $1 AND status = 'active')`, p.Manifest.ID).Scan(&hasActive)

	status := control.PackStatusInactive
	if activate || !hasActive {
		status = control.PackStatusActive
		if _, err := tx.Exec(ctx, `UPDATE installed_packs SET status = 'inactive' WHERE pack_id = $1 AND status = 'active' AND version <> $2`, p.Manifest.ID, p.Manifest.Version); err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC()
	_, err = tx.Exec(ctx, `
		INSERT INTO installed_packs (pack_id, version, namespace, env, status, pack_manifest, pack_yaml, checksum_sha256, installed_by, installed_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, $10)
		ON CONFLICT (pack_id, version) DO UPDATE SET
			namespace = EXCLUDED.namespace,
			env = EXCLUDED.env,
			status = EXCLUDED.status,
			pack_manifest = EXCLUDED.pack_manifest,
			pack_yaml = EXCLUDED.pack_yaml,
			checksum_sha256 = EXCLUDED.checksum_sha256,
			installed_by = EXCLUDED.installed_by,
			installed_at = EXCLUDED.installed_at
	`, p.Manifest.ID, p.Manifest.Version, p.Manifest.Namespace, env, status, string(manifestJSON), string(rawJSON), checksum, installedBy, now)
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

	target := strings.TrimSpace(targetVersion)
	if target == "" {
		err := tx.QueryRow(ctx, `
			SELECT version FROM installed_packs
			WHERE pack_id = $1 AND status <> 'active'
			ORDER BY installed_at DESC
			LIMIT 1
		`, packID).Scan(&target)
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM installed_packs WHERE pack_id = $1)`, packID).Scan(&exists)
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
		WHERE pack_id = $1 AND version = $2
	`, packID, target).Scan(&rec.PackID, &rec.Version, &rec.Namespace, &rec.Env, &rec.InstalledBy, &rec.InstalledAt, &rawPack)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s@%s", control.ErrPackVersionNotFound, packID, target)
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `UPDATE installed_packs SET status = 'rolled_back' WHERE pack_id = $1 AND status = 'active' AND version <> $2`, packID, target); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE installed_packs SET status = 'active' WHERE pack_id = $1 AND version = $2`, packID, target); err != nil {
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
	ver := strings.TrimSpace(packVersion)
	var rawPack string
	var err error
	if ver == "" {
		err = s.pool.QueryRow(ctx, `SELECT pack_yaml FROM installed_packs WHERE pack_id = $1 AND status = 'active' LIMIT 1`, packID).Scan(&rawPack)
	} else {
		err = s.pool.QueryRow(ctx, `SELECT pack_yaml FROM installed_packs WHERE pack_id = $1 AND version = $2`, packID, ver).Scan(&rawPack)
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
	rows, err := s.pool.Query(ctx, `
		SELECT pack_id, version, namespace, env, status, installed_by, installed_at
		FROM installed_packs
		ORDER BY pack_id ASC, version ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byID := make(map[string]*control.PackSummary)
	var ids []string
	for rows.Next() {
		var packID, version, ns, env, status, installedBy string
		var installedAt time.Time
		if err := rows.Scan(&packID, &version, &ns, &env, &status, &installedBy, &installedAt); err != nil {
			return nil, err
		}
		sum, ok := byID[packID]
		if !ok {
			sum = &control.PackSummary{PackID: packID, Namespace: ns, Env: env}
			byID[packID] = sum
			ids = append(ids, packID)
		}
		sum.Versions = append(sum.Versions, version)
		if status == control.PackStatusActive {
			sum.ActiveVersion = version
			sum.Namespace = ns
			sum.Env = env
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
	rows, err := s.pool.Query(ctx, `SELECT version FROM installed_packs WHERE pack_id = $1`, strings.TrimSpace(packID))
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

// --- 2. PostgresConnectorStore ---

// PostgresConnectorStore implements control.ConnectorStore against system_connectors.
type PostgresConnectorStore struct {
	pool *pgxpool.Pool
}

var _ control.ConnectorStore = (*PostgresConnectorStore)(nil)

func (s *PostgresConnectorStore) UpsertConnector(ctx context.Context, rec control.ConnectorRecord) error {
	if strings.TrimSpace(rec.Connector.ID) == "" {
		return fmt.Errorf("%w: connector id is required", control.ErrInvalidRequest)
	}
	permJSON, _ := json.Marshal(rec.Connector.PermissionProvider)
	resJSON, _ := json.Marshal(rec.Connector.Resilience)
	epJSON, _ := json.Marshal(rec.Connector.Endpoints)
	secretEnv := rec.SecretEnvelope
	if strings.TrimSpace(secretEnv) == "" {
		secretEnv = "{}"
	}
	updatedAt := rec.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}

	_, err := s.pool.Exec(ctx, `
		INSERT INTO system_connectors (connector_id, name, env, base_url, auth_mode, secret_envelope, key_version, permission_provider, resilience, endpoints, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8::jsonb, $9::jsonb, $10::jsonb, $11)
		ON CONFLICT (connector_id) DO UPDATE SET
			name = EXCLUDED.name,
			env = EXCLUDED.env,
			base_url = EXCLUDED.base_url,
			auth_mode = EXCLUDED.auth_mode,
			secret_envelope = EXCLUDED.secret_envelope,
			key_version = EXCLUDED.key_version,
			permission_provider = EXCLUDED.permission_provider,
			resilience = EXCLUDED.resilience,
			endpoints = EXCLUDED.endpoints,
			updated_at = EXCLUDED.updated_at
	`, rec.Connector.ID, rec.Connector.Name, rec.Connector.Env, rec.Connector.BaseURL, string(rec.Connector.AuthMode),
		secretEnv, rec.KeyVersion, string(permJSON), string(resJSON), string(epJSON), updatedAt)
	return err
}

func (s *PostgresConnectorStore) GetConnector(ctx context.Context, id string) (*control.ConnectorRecord, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT connector_id, name, env, base_url, auth_mode, secret_envelope::text, key_version, permission_provider, resilience, endpoints, updated_at
		FROM system_connectors
		WHERE connector_id = $1
	`, id)
	rec, err := scanConnectorRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", control.ErrConnectorNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (s *PostgresConnectorStore) ListConnectors(ctx context.Context) ([]control.ConnectorRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT connector_id, name, env, base_url, auth_mode, secret_envelope::text, key_version, permission_provider, resilience, endpoints, updated_at
		FROM system_connectors
		ORDER BY connector_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []control.ConnectorRecord
	for rows.Next() {
		rec, err := scanConnectorRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanConnectorRow(row rowScanner) (control.ConnectorRecord, error) {
	var conn pack.SystemConnector
	var authMode, secretEnv, keyVer string
	var permBytes, resBytes, epBytes []byte
	var updatedAt time.Time
	if err := row.Scan(&conn.ID, &conn.Name, &conn.Env, &conn.BaseURL, &authMode, &secretEnv, &keyVer, &permBytes, &resBytes, &epBytes, &updatedAt); err != nil {
		return control.ConnectorRecord{}, err
	}
	conn.AuthMode = pack.ConnectorAuthMode(authMode)
	if len(permBytes) > 0 && string(permBytes) != "null" && string(permBytes) != "{}" {
		var pp pack.PermissionProviderSpec
		if err := json.Unmarshal(permBytes, &pp); err == nil && pp.EndpointID != "" {
			conn.PermissionProvider = &pp
		}
	}
	if len(resBytes) > 0 {
		_ = json.Unmarshal(resBytes, &conn.Resilience)
	}
	if len(epBytes) > 0 {
		_ = json.Unmarshal(epBytes, &conn.Endpoints)
	}
	trimmedEnv := strings.TrimSpace(secretEnv)
	hasSecret := trimmedEnv != "" && trimmedEnv != "{}" && trimmedEnv != "null"
	if !hasSecret {
		trimmedEnv = ""
	}
	return control.ConnectorRecord{
		Connector:      conn,
		SecretEnvelope: trimmedEnv,
		KeyVersion:     keyVer,
		HasSecret:      hasSecret,
		UpdatedAt:      updatedAt,
	}, nil
}

// --- 3. PostgresUserMappingStore ---

// PostgresUserMappingStore implements control.UserMappingStore against user_mappings.
type PostgresUserMappingStore struct {
	pool *pgxpool.Pool
}

var _ control.UserMappingStore = (*PostgresUserMappingStore)(nil)

func (s *PostgresUserMappingStore) UpsertUserMapping(ctx context.Context, m control.UserMapping) error {
	updatedAt := m.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO user_mappings (user_id, connector_id, legacy_user_id, site_id, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, connector_id) DO UPDATE SET
			legacy_user_id = EXCLUDED.legacy_user_id,
			site_id = EXCLUDED.site_id,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
	`, m.UserID, m.SystemID, m.LegacyUserID, m.SiteID, m.UpdatedBy, updatedAt)
	return err
}

func (s *PostgresUserMappingStore) ListUserMappings(ctx context.Context, userID, systemID string) ([]control.UserMapping, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT user_id, connector_id, legacy_user_id, site_id, updated_by, updated_at
		FROM user_mappings
		WHERE ($1 = '' OR user_id = $1) AND ($2 = '' OR connector_id = $2)
		ORDER BY user_id ASC, connector_id ASC
	`, userID, systemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []control.UserMapping
	for rows.Next() {
		var m control.UserMapping
		if err := rows.Scan(&m.UserID, &m.SystemID, &m.LegacyUserID, &m.SiteID, &m.UpdatedBy, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// --- 4. PostgresSubmissionStore ---

type persistedWidgetArtifact struct {
	SlotID        string `json:"slot_id"`
	SRIHash       string `json:"sri_hash"`
	GzipSizeBytes int    `json:"gzip_size_bytes"`
	BundleB64     string `json:"bundle_b64"`
}

// PostgresSubmissionStore implements control.SubmissionStore against pack_submissions.
type PostgresSubmissionStore struct {
	pool *pgxpool.Pool
}

var _ control.SubmissionStore = (*PostgresSubmissionStore)(nil)

func (s *PostgresSubmissionStore) CreateSubmission(ctx context.Context, sub control.PackSubmission) (*control.PackSubmission, error) {
	packJSON, err := json.Marshal(sub.Pack)
	if err != nil {
		return nil, err
	}
	widgetsJSON, err := marshalPersistedWidgets(sub.Widgets)
	if err != nil {
		return nil, err
	}
	simJSON, _ := json.Marshal(sub.SimulationSummary)
	if len(simJSON) == 0 || string(simJSON) == "null" {
		simJSON = []byte("{}")
	}
	conflictsJSON, _ := json.Marshal(sub.KnowledgeConflicts)
	if len(conflictsJSON) == 0 || string(conflictsJSON) == "null" {
		conflictsJSON = []byte("[]")
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO pack_submissions (
			submission_id, pack_id, namespace, draft_version, status, submitted_by, submitted_at,
			change_notes, archive_sha256, archive_size_bytes, archive_bytes, pack_json, widgets_json,
			simulation_summary, knowledge_conflicts, formal_version, target_env, reviewed_by, review_reason, reviewed_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11, $12::jsonb, $13::jsonb,
			$14::jsonb, $15::jsonb, $16, $17, $18, $19, $20
		)
	`, sub.SubmissionID, sub.PackID, sub.Namespace, sub.DraftVersion, sub.Status, sub.SubmittedBy, sub.SubmittedAt,
		sub.ChangeNotes, sub.ArchiveSHA256, sub.ArchiveSizeBytes, sub.ArchiveBytes, string(packJSON), string(widgetsJSON),
		string(simJSON), string(conflictsJSON), sub.FormalVersion, sub.TargetEnv, sub.ReviewedBy, sub.ReviewReason, sub.ReviewedAt)
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

func (s *PostgresSubmissionStore) GetSubmission(ctx context.Context, id string) (*control.PackSubmission, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT submission_id, pack_id, namespace, draft_version, status, submitted_by, submitted_at,
			change_notes, archive_sha256, archive_size_bytes, archive_bytes, pack_json, widgets_json,
			simulation_summary, knowledge_conflicts, formal_version, target_env, reviewed_by, review_reason, reviewed_at
		FROM pack_submissions
		WHERE submission_id = $1
	`, id)
	sub, err := scanSubmissionRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", control.ErrSubmissionNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

func (s *PostgresSubmissionStore) ListSubmissions(ctx context.Context, status string) ([]control.PackSubmission, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT submission_id, pack_id, namespace, draft_version, status, submitted_by, submitted_at,
			change_notes, archive_sha256, archive_size_bytes, archive_bytes, pack_json, widgets_json,
			simulation_summary, knowledge_conflicts, formal_version, target_env, reviewed_by, review_reason, reviewed_at
		FROM pack_submissions
		WHERE ($1 = '' OR status = $1)
		ORDER BY submitted_at DESC, submission_id ASC
	`, strings.TrimSpace(status))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []control.PackSubmission
	for rows.Next() {
		sub, err := scanSubmissionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

func (s *PostgresSubmissionStore) UpdateSubmission(ctx context.Context, sub control.PackSubmission) (*control.PackSubmission, error) {
	conflictsJSON, _ := json.Marshal(sub.KnowledgeConflicts)
	if len(conflictsJSON) == 0 || string(conflictsJSON) == "null" {
		conflictsJSON = []byte("[]")
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE pack_submissions
		SET status = $2, formal_version = $3, target_env = $4, reviewed_by = $5, review_reason = $6, reviewed_at = $7, knowledge_conflicts = $8::jsonb
		WHERE submission_id = $1
	`, sub.SubmissionID, sub.Status, sub.FormalVersion, sub.TargetEnv, sub.ReviewedBy, sub.ReviewReason, sub.ReviewedAt, string(conflictsJSON))
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, fmt.Errorf("%w: %s", control.ErrSubmissionNotFound, sub.SubmissionID)
	}
	return &sub, nil
}

func marshalPersistedWidgets(widgets []control.SubmissionWidgetArtifact) ([]byte, error) {
	wire := make([]persistedWidgetArtifact, 0, len(widgets))
	for _, w := range widgets {
		wire = append(wire, persistedWidgetArtifact{
			SlotID:        w.SlotID,
			SRIHash:       w.SRIHash,
			GzipSizeBytes: w.GzipSizeBytes,
			BundleB64:     base64.StdEncoding.EncodeToString(w.BundleJS),
		})
	}
	return json.Marshal(wire)
}

func scanSubmissionRow(row rowScanner) (control.PackSubmission, error) {
	var sub control.PackSubmission
	var packBytes, widgetsBytes, simBytes, conflictsBytes []byte
	if err := row.Scan(
		&sub.SubmissionID, &sub.PackID, &sub.Namespace, &sub.DraftVersion, &sub.Status, &sub.SubmittedBy, &sub.SubmittedAt,
		&sub.ChangeNotes, &sub.ArchiveSHA256, &sub.ArchiveSizeBytes, &sub.ArchiveBytes, &packBytes, &widgetsBytes,
		&simBytes, &conflictsBytes, &sub.FormalVersion, &sub.TargetEnv, &sub.ReviewedBy, &sub.ReviewReason, &sub.ReviewedAt,
	); err != nil {
		return control.PackSubmission{}, err
	}
	if len(packBytes) > 0 && string(packBytes) != "{}" && string(packBytes) != "null" {
		var p pack.Pack
		if err := json.Unmarshal(packBytes, &p); err == nil {
			sub.Pack = &p
		}
	}
	if len(widgetsBytes) > 0 {
		var wire []persistedWidgetArtifact
		if err := json.Unmarshal(widgetsBytes, &wire); err == nil && len(wire) > 0 {
			sub.Widgets = make([]control.SubmissionWidgetArtifact, 0, len(wire))
			for _, w := range wire {
				rawJS, _ := base64.StdEncoding.DecodeString(w.BundleB64)
				sub.Widgets = append(sub.Widgets, control.SubmissionWidgetArtifact{
					SlotID:        w.SlotID,
					SRIHash:       w.SRIHash,
					GzipSizeBytes: w.GzipSizeBytes,
					BundleJS:      rawJS,
				})
			}
		}
	}
	if len(simBytes) > 0 && string(simBytes) != "{}" && string(simBytes) != "null" {
		_ = json.Unmarshal(simBytes, &sub.SimulationSummary)
	}
	if len(conflictsBytes) > 0 {
		_ = json.Unmarshal(conflictsBytes, &sub.KnowledgeConflicts)
	}
	return sub, nil
}

// --- 5. PostgresKnowledgeStore ---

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
	limit := q.Limit
	if limit > 0 {
		sqlStr += fmt.Sprintf(" LIMIT $%d", argIdx)
		args = append(args, limit)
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

// --- 6. PostgresWidgetBundleStore ---

// PostgresWidgetBundleStore implements control.WidgetBundleStore against widget_bundles.
type PostgresWidgetBundleStore struct {
	pool *pgxpool.Pool
}

var _ control.WidgetBundleStore = (*PostgresWidgetBundleStore)(nil)

func (s *PostgresWidgetBundleStore) PutWidgetBundle(ctx context.Context, b control.WidgetBundle) error {
	createdAt := b.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO widget_bundles (pack_id, version, slot_id, bundle_js, sri_hash, gzip_size_bytes, uploaded_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (pack_id, version, slot_id) DO UPDATE SET
			bundle_js = EXCLUDED.bundle_js,
			sri_hash = EXCLUDED.sri_hash,
			gzip_size_bytes = EXCLUDED.gzip_size_bytes,
			uploaded_by = EXCLUDED.uploaded_by,
			created_at = EXCLUDED.created_at
	`, b.PackID, b.Version, b.SlotID, b.BundleJS, b.SRIHash, b.GzipSizeBytes, b.UploadedBy, createdAt)
	return err
}

func (s *PostgresWidgetBundleStore) GetWidgetBundle(ctx context.Context, packID, version, slotID string) (*control.WidgetBundle, error) {
	var b control.WidgetBundle
	err := s.pool.QueryRow(ctx, `
		SELECT pack_id, version, slot_id, bundle_js, sri_hash, gzip_size_bytes, uploaded_by, created_at
		FROM widget_bundles
		WHERE pack_id = $1 AND version = $2 AND slot_id = $3
	`, packID, version, slotID).Scan(&b.PackID, &b.Version, &b.SlotID, &b.BundleJS, &b.SRIHash, &b.GzipSizeBytes, &b.UploadedBy, &b.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s@%s/%s", control.ErrWidgetBundleNotFound, packID, version, slotID)
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// --- 7. PostgresStudioPolicyStore ---

// PostgresStudioPolicyStore implements control.StudioPolicyStore against studio_policies.
type PostgresStudioPolicyStore struct {
	pool *pgxpool.Pool
}

var _ control.StudioPolicyStore = (*PostgresStudioPolicyStore)(nil)

func (s *PostgresStudioPolicyStore) GetStudioPolicy(ctx context.Context) (*control.StudioPolicy, error) {
	var p control.StudioPolicy
	err := s.pool.QueryRow(ctx, `
		SELECT policy_id, allow_personal_byo_key, signature, updated_by, updated_at
		FROM studio_policies
		WHERE policy_id = 'default'
	`).Scan(&p.PolicyID, &p.AllowPersonalBYOKey, &p.Signature, &p.UpdatedBy, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *PostgresStudioPolicyStore) UpsertStudioPolicy(ctx context.Context, p control.StudioPolicy) error {
	if p.PolicyID == "" {
		p.PolicyID = "default"
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO studio_policies (policy_id, allow_personal_byo_key, signature, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (policy_id) DO UPDATE SET
			allow_personal_byo_key = EXCLUDED.allow_personal_byo_key,
			signature = EXCLUDED.signature,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
	`, p.PolicyID, p.AllowPersonalBYOKey, p.Signature, p.UpdatedBy, p.UpdatedAt)
	return err
}
