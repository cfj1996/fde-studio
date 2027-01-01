package bizruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore implements all seven BizPack v0.2 repositories backed by PostgreSQL.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore creates a PostgresStore backed by pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

// NewPostgresStores returns a Stores bundle backed by one shared PostgresStore.
func NewPostgresStores(pool *pgxpool.Pool) *Stores {
	pg := NewPostgresStore(pool)
	return &Stores{
		Packs:            pg,
		EnvConfigs:       pg,
		MultiEnv:         pg,
		ReleaseApprovals: pg,
		CapabilityGrants: pg,
		OAuth:            pg,
		KillSwitches:     pg,
		Confirm:          pg,
		Drafts:           pg,
		Approvals:        pg,
		Audits:           pg,
	}
}

var (
	_ PackStore            = (*PostgresStore)(nil)
	_ EnvConfigStore       = (*PostgresStore)(nil)
	_ MultiEnvStore        = (*PostgresStore)(nil)
	_ ReleaseApprovalStore = (*PostgresStore)(nil)
	_ CapabilityGrantStore = (*PostgresStore)(nil)
	_ OAuthStore           = (*PostgresStore)(nil)
	_ KillSwitchStore      = (*PostgresStore)(nil)
	_ ConfirmTokenStore    = (*PostgresStore)(nil)
	_ DraftStore           = (*PostgresStore)(nil)
	_ AuditStore           = (*PostgresStore)(nil)
)

type pgRowScanner interface {
	Scan(dest ...any) error
}

// --- PackStore ---

func (s *PostgresStore) PutVersion(ctx context.Context, rec PackVersionRecord) error {
	if strings.TrimSpace(rec.TenantID) == "" || strings.TrimSpace(rec.PackID) == "" || strings.TrimSpace(rec.Version) == "" {
		return fmt.Errorf("%w: tenant_id, pack_id, and version are required", ErrInvalidInput)
	}
	if rec.UploadedAt.IsZero() {
		rec.UploadedAt = time.Now().UTC()
	}
	manifestJSON, err := json.Marshal(rec.Manifest)
	if err != nil {
		return fmt.Errorf("bizruntime: marshal manifest: %w", err)
	}
	attJSON, err := json.Marshal(rec.Attestation)
	if err != nil {
		return fmt.Errorf("bizruntime: marshal attestation: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO biz_pack_versions (
			tenant_id, pack_id, version, archive_bytes, bundle_sha256,
			security_epoch, manifest_json, attestation_json, release_notes, prerelease, status, uploaded_by, uploaded_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8::jsonb, $9, $10, $11, $12, $13)
		ON CONFLICT (tenant_id, pack_id, version) DO NOTHING
	`, rec.TenantID, rec.PackID, rec.Version, rec.ArchiveBytes, rec.BundleSHA256,
		rec.SecurityEpoch, string(manifestJSON), string(attJSON), rec.ReleaseNotes,
		rec.Prerelease || IsPrerelease(rec.Version), normalizeVersionStatus(rec.Status), rec.UploadedBy, rec.UploadedAt.UTC())
	if err != nil {
		return fmt.Errorf("bizruntime: insert biz_pack_versions: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s/%s@%s", ErrVersionImmutable, rec.TenantID, rec.PackID, rec.Version)
	}
	return nil
}

func (s *PostgresStore) GetVersion(ctx context.Context, tenantID, packID, version string) (*PackVersionRecord, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT tenant_id, pack_id, version, archive_bytes, bundle_sha256,
		       security_epoch, manifest_json, attestation_json,
		       COALESCE(release_notes, ''), COALESCE(prerelease, FALSE),
		       COALESCE(status, 'uploaded'), revoked_at, COALESCE(revoked_by, ''), COALESCE(revoked_reason, ''),
		       uploaded_by, uploaded_at
		  FROM biz_pack_versions
		 WHERE tenant_id = $1 AND pack_id = $2 AND version = $3
	`, tenantID, packID, version)
	rec, err := scanPackVersion(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("bizruntime: get biz_pack_versions: %w", err)
	}
	return &rec, nil
}

func (s *PostgresStore) ListVersions(ctx context.Context, tenantID, packID string) ([]PackVersionRecord, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, pack_id, version, archive_bytes, bundle_sha256,
		       security_epoch, manifest_json, attestation_json,
		       COALESCE(release_notes, ''), COALESCE(prerelease, FALSE),
		       COALESCE(status, 'uploaded'), revoked_at, COALESCE(revoked_by, ''), COALESCE(revoked_reason, ''),
		       uploaded_by, uploaded_at
		  FROM biz_pack_versions
		 WHERE tenant_id = $1 AND ($2 = '' OR pack_id = $2)
		 ORDER BY uploaded_at DESC, version DESC
	`, tenantID, packID)
	if err != nil {
		return nil, fmt.Errorf("bizruntime: list biz_pack_versions: %w", err)
	}
	defer rows.Close()

	out := make([]PackVersionRecord, 0)
	for rows.Next() {
		rec, err := scanPackVersion(rows)
		if err != nil {
			return nil, fmt.Errorf("bizruntime: scan biz_pack_versions: %w", err)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func scanPackVersion(sc pgRowScanner) (PackVersionRecord, error) {
	var (
		rec         PackVersionRecord
		manifestRaw []byte
		attRaw      []byte
	)
	err := sc.Scan(
		&rec.TenantID, &rec.PackID, &rec.Version, &rec.ArchiveBytes, &rec.BundleSHA256,
		&rec.SecurityEpoch, &manifestRaw, &attRaw,
		&rec.ReleaseNotes, &rec.Prerelease,
		&rec.Status, &rec.RevokedAt, &rec.RevokedBy, &rec.RevokedReason,
		&rec.UploadedBy, &rec.UploadedAt,
	)
	if err != nil {
		return PackVersionRecord{}, err
	}
	rec.Status = normalizeVersionStatus(rec.Status)
	if len(manifestRaw) > 0 {
		if err := json.Unmarshal(manifestRaw, &rec.Manifest); err != nil {
			return PackVersionRecord{}, err
		}
	}
	if len(attRaw) > 0 {
		if err := json.Unmarshal(attRaw, &rec.Attestation); err != nil {
			return PackVersionRecord{}, err
		}
	}
	return rec, nil
}

func (s *PostgresStore) GetSlot(ctx context.Context, tenantID, packID string) (*TenantPackSlot, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT tenant_id, pack_id, prod_version, prev_prod_version,
		       candidate_version, candidate_testers, updated_by, updated_at
		  FROM biz_pack_slots
		 WHERE tenant_id = $1 AND pack_id = $2
	`, tenantID, packID)
	slot, err := scanSlot(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("bizruntime: get biz_pack_slots: %w", err)
	}
	return &slot, nil
}

func (s *PostgresStore) ListSlots(ctx context.Context, tenantID string) ([]TenantPackSlot, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, pack_id, prod_version, prev_prod_version,
		       candidate_version, candidate_testers, updated_by, updated_at
		  FROM biz_pack_slots
		 WHERE tenant_id = $1
		 ORDER BY pack_id ASC
	`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("bizruntime: list biz_pack_slots: %w", err)
	}
	defer rows.Close()

	out := make([]TenantPackSlot, 0)
	for rows.Next() {
		slot, err := scanSlot(rows)
		if err != nil {
			return nil, fmt.Errorf("bizruntime: scan biz_pack_slots: %w", err)
		}
		out = append(out, slot)
	}
	return out, rows.Err()
}

func (s *PostgresStore) SaveSlot(ctx context.Context, slot TenantPackSlot) error {
	if strings.TrimSpace(slot.TenantID) == "" || strings.TrimSpace(slot.PackID) == "" {
		return fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	if slot.UpdatedAt.IsZero() {
		slot.UpdatedAt = time.Now().UTC()
	}
	testers := slot.CandidateTesters
	if testers == nil {
		testers = []string{}
	}
	testersJSON, err := json.Marshal(testers)
	if err != nil {
		return fmt.Errorf("bizruntime: marshal candidate_testers: %w", err)
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO biz_pack_slots (
			tenant_id, pack_id, prod_version, prev_prod_version,
			candidate_version, candidate_testers, updated_by, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8)
		ON CONFLICT (tenant_id, pack_id) DO UPDATE SET
			prod_version = EXCLUDED.prod_version,
			prev_prod_version = EXCLUDED.prev_prod_version,
			candidate_version = EXCLUDED.candidate_version,
			candidate_testers = EXCLUDED.candidate_testers,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
	`, slot.TenantID, slot.PackID, slot.ProdVersion, slot.PrevProdVersion,
		slot.CandidateVersion, string(testersJSON), slot.UpdatedBy, slot.UpdatedAt.UTC())
	if err != nil {
		return fmt.Errorf("bizruntime: upsert biz_pack_slots: %w", err)
	}
	return nil
}

func scanSlot(sc pgRowScanner) (TenantPackSlot, error) {
	var (
		slot       TenantPackSlot
		testersRaw []byte
	)
	err := sc.Scan(
		&slot.TenantID, &slot.PackID, &slot.ProdVersion, &slot.PrevProdVersion,
		&slot.CandidateVersion, &testersRaw, &slot.UpdatedBy, &slot.UpdatedAt,
	)
	if err != nil {
		return TenantPackSlot{}, err
	}
	slot.CandidateTesters = []string{}
	if len(testersRaw) > 0 {
		if err := json.Unmarshal(testersRaw, &slot.CandidateTesters); err != nil {
			return TenantPackSlot{}, err
		}
	}
	return slot, nil
}

// --- EnvConfigStore ---

func (s *PostgresStore) GetEnvConfig(ctx context.Context, tenantID, packID string) (*ProdEnvConfig, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT tenant_id, pack_id, base_url, allowed_hosts, oauth_discovery_url,
		       oauth_client_id, oauth_client_secret_env, permission_keys_path,
		       context_defaults, allow_private_net, updated_by, updated_at
		  FROM biz_prod_env_configs
		 WHERE tenant_id = $1 AND pack_id = $2
	`, tenantID, packID)
	cfg, err := scanEnvConfig(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("bizruntime: get biz_prod_env_configs: %w", err)
	}
	return &cfg, nil
}

func (s *PostgresStore) SaveEnvConfig(ctx context.Context, cfg ProdEnvConfig) error {
	if strings.TrimSpace(cfg.TenantID) == "" || strings.TrimSpace(cfg.PackID) == "" {
		return fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	if cfg.UpdatedAt.IsZero() {
		cfg.UpdatedAt = time.Now().UTC()
	}
	hostsJSON, defaultsJSON, secretParam, err := marshalEnvConfigFields(cfg)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO biz_prod_env_configs (
			tenant_id, pack_id, base_url, allowed_hosts, oauth_discovery_url,
			oauth_client_id, oauth_client_secret_env, permission_keys_path,
			context_defaults, allow_private_net, updated_by, updated_at
		) VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7::jsonb, $8, $9::jsonb, $10, $11, $12)
		ON CONFLICT (tenant_id, pack_id) DO UPDATE SET
			base_url = EXCLUDED.base_url,
			allowed_hosts = EXCLUDED.allowed_hosts,
			oauth_discovery_url = EXCLUDED.oauth_discovery_url,
			oauth_client_id = EXCLUDED.oauth_client_id,
			oauth_client_secret_env = EXCLUDED.oauth_client_secret_env,
			permission_keys_path = EXCLUDED.permission_keys_path,
			context_defaults = EXCLUDED.context_defaults,
			allow_private_net = EXCLUDED.allow_private_net,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
	`, cfg.TenantID, cfg.PackID, cfg.BaseURL, hostsJSON, cfg.OAuthDiscoveryURL,
		cfg.OAuthClientID, secretParam, cfg.PermissionKeysPath,
		defaultsJSON, cfg.AllowPrivateNet, cfg.UpdatedBy, cfg.UpdatedAt.UTC())
	if err != nil {
		return fmt.Errorf("bizruntime: upsert biz_prod_env_configs: %w", err)
	}
	return nil
}

func (s *PostgresStore) ListEnvConfigs(ctx context.Context, tenantID string) ([]ProdEnvConfig, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, pack_id, base_url, allowed_hosts, oauth_discovery_url,
		       oauth_client_id, oauth_client_secret_env, permission_keys_path,
		       context_defaults, allow_private_net, updated_by, updated_at
		  FROM biz_prod_env_configs
		 WHERE tenant_id = $1
		 ORDER BY pack_id ASC
	`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("bizruntime: list biz_prod_env_configs: %w", err)
	}
	defer rows.Close()

	out := make([]ProdEnvConfig, 0)
	for rows.Next() {
		cfg, err := scanEnvConfig(rows)
		if err != nil {
			return nil, fmt.Errorf("bizruntime: scan biz_prod_env_configs: %w", err)
		}
		out = append(out, cfg)
	}
	return out, rows.Err()
}

func marshalEnvConfigFields(cfg ProdEnvConfig) (string, string, *string, error) {
	hosts := cfg.AllowedHosts
	if hosts == nil {
		hosts = []string{}
	}
	hostsBytes, err := json.Marshal(hosts)
	if err != nil {
		return "", "", nil, fmt.Errorf("bizruntime: marshal allowed_hosts: %w", err)
	}
	defaults := cfg.ContextDefaults
	if defaults == nil {
		defaults = map[string]string{}
	}
	defaultsBytes, err := json.Marshal(defaults)
	if err != nil {
		return "", "", nil, fmt.Errorf("bizruntime: marshal context_defaults: %w", err)
	}
	var secretParam *string
	if cfg.OAuthClientSecretEnv != nil {
		b, err := json.Marshal(cfg.OAuthClientSecretEnv)
		if err != nil {
			return "", "", nil, fmt.Errorf("bizruntime: marshal oauth_client_secret_env: %w", err)
		}
		str := string(b)
		secretParam = &str
	}
	return string(hostsBytes), string(defaultsBytes), secretParam, nil
}

func scanEnvConfig(sc pgRowScanner) (ProdEnvConfig, error) {
	var (
		cfg         ProdEnvConfig
		hostsRaw    []byte
		secretRaw   []byte
		defaultsRaw []byte
	)
	err := sc.Scan(
		&cfg.TenantID, &cfg.PackID, &cfg.BaseURL, &hostsRaw, &cfg.OAuthDiscoveryURL,
		&cfg.OAuthClientID, &secretRaw, &cfg.PermissionKeysPath,
		&defaultsRaw, &cfg.AllowPrivateNet, &cfg.UpdatedBy, &cfg.UpdatedAt,
	)
	if err != nil {
		return ProdEnvConfig{}, err
	}
	cfg.AllowedHosts = []string{}
	if len(hostsRaw) > 0 {
		if err := json.Unmarshal(hostsRaw, &cfg.AllowedHosts); err != nil {
			return ProdEnvConfig{}, err
		}
	}
	cfg.ContextDefaults = map[string]string{}
	if len(defaultsRaw) > 0 {
		if err := json.Unmarshal(defaultsRaw, &cfg.ContextDefaults); err != nil {
			return ProdEnvConfig{}, err
		}
	}
	if len(secretRaw) > 0 {
		var env security.EncryptedEnvelope
		if err := json.Unmarshal(secretRaw, &env); err != nil {
			return ProdEnvConfig{}, err
		}
		cfg.OAuthClientSecretEnv = &env
	}
	return cfg, nil
}

// --- KillSwitchStore ---

func (s *PostgresStore) UpsertRule(ctx context.Context, rule KillSwitchRule) error {
	if strings.TrimSpace(rule.TenantID) == "" || strings.TrimSpace(rule.PackID) == "" {
		return fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	if rule.Mode != engine.KillSwitchReadOnly && rule.Mode != engine.KillSwitchDisabled {
		return fmt.Errorf("%w: invalid kill switch mode %q", ErrInvalidInput, rule.Mode)
	}
	if rule.Source == "" {
		rule.Source = KillSwitchSourceManual
	}
	if rule.UpdatedAt.IsZero() {
		rule.UpdatedAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO biz_kill_switches (
			tenant_id, pack_id, op_id, mode, source, reason, updated_by, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (tenant_id, pack_id, op_id) DO UPDATE SET
			mode = EXCLUDED.mode,
			source = EXCLUDED.source,
			reason = EXCLUDED.reason,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
	`, rule.TenantID, rule.PackID, rule.OpID, string(rule.Mode), rule.Source, rule.Reason, rule.UpdatedBy, rule.UpdatedAt.UTC())
	if err != nil {
		return fmt.Errorf("bizruntime: upsert biz_kill_switches: %w", err)
	}
	return nil
}

func (s *PostgresStore) DeleteRule(ctx context.Context, tenantID, packID, opID string) error {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM biz_kill_switches
		 WHERE tenant_id = $1 AND pack_id = $2 AND op_id = $3
	`, tenantID, packID, opID)
	if err != nil {
		return fmt.Errorf("bizruntime: delete biz_kill_switches: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) ListRules(ctx context.Context, tenantID, packID string) ([]KillSwitchRule, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, pack_id, op_id, mode, source, reason, updated_by, updated_at
		  FROM biz_kill_switches
		 WHERE tenant_id = $1 AND ($2 = '' OR pack_id = $2)
		 ORDER BY pack_id ASC, op_id ASC
	`, tenantID, packID)
	if err != nil {
		return nil, fmt.Errorf("bizruntime: list biz_kill_switches: %w", err)
	}
	defer rows.Close()

	out := make([]KillSwitchRule, 0)
	for rows.Next() {
		var (
			rule KillSwitchRule
			mode string
		)
		if err := rows.Scan(&rule.TenantID, &rule.PackID, &rule.OpID, &mode, &rule.Source, &rule.Reason, &rule.UpdatedBy, &rule.UpdatedAt); err != nil {
			return nil, fmt.Errorf("bizruntime: scan biz_kill_switches: %w", err)
		}
		rule.Mode = engine.KillSwitchMode(mode)
		out = append(out, rule)
	}
	return out, rows.Err()
}
