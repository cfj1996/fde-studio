package bizruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
)

type packEnvKey struct{ tenantID, packID, envID string }

// --- MemoryStore implementation of MultiEnvStore & ListVersionSummaries ---

func (m *MemoryStore) ListVersionSummaries(_ context.Context, tenantID, packID string) ([]PackVersionSummary, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PackVersionSummary, 0)
	for _, v := range m.versions {
		if v.TenantID != tenantID || (packID != "" && v.PackID != packID) {
			continue
		}
		out = append(out, v.Summary())
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UploadedAt.Equal(out[j].UploadedAt) {
			return out[i].UploadedAt.After(out[j].UploadedAt)
		}
		return out[i].Version > out[j].Version
	})
	return out, nil
}

func (m *MemoryStore) GetPackEnvConfig(_ context.Context, tenantID, packID, envID string) (*PackEnvConfig, error) {
	m.mu.RLock()
	cfg, ok := m.packEnvConfigs[packEnvKey{tenantID, packID, envID}]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	return clonePtr(cfg)
}

func (m *MemoryStore) SavePackEnvConfig(_ context.Context, cfg PackEnvConfig) error {
	if anyBlank(cfg.TenantID, cfg.PackID, cfg.EnvID) {
		return fmt.Errorf("%w: tenant_id, pack_id, and env_id are required", ErrInvalidInput)
	}
	cfg.UpdatedAt = nowOrUTC(cfg.UpdatedAt)
	cp, err := jsonClone(cfg)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.packEnvConfigs == nil {
		m.packEnvConfigs = make(map[packEnvKey]PackEnvConfig)
	}
	m.packEnvConfigs[packEnvKey{cfg.TenantID, cfg.PackID, cfg.EnvID}] = cp
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) ListPackEnvConfigs(_ context.Context, tenantID, packID string) ([]PackEnvConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return collectCloned(m.packEnvConfigs, func(c PackEnvConfig) bool {
		return c.TenantID == tenantID && (packID == "" || c.PackID == packID)
	})
}

func (m *MemoryStore) GetPackEnvRelease(_ context.Context, tenantID, packID, envID string) (*PackEnvRelease, error) {
	m.mu.RLock()
	rel, ok := m.packEnvReleases[packEnvKey{tenantID, packID, envID}]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	return clonePtr(rel)
}

func (m *MemoryStore) SavePackEnvRelease(_ context.Context, rel PackEnvRelease) error {
	if anyBlank(rel.TenantID, rel.PackID, rel.EnvID) {
		return fmt.Errorf("%w: tenant_id, pack_id, and env_id are required", ErrInvalidInput)
	}
	rel.UpdatedAt = nowOrUTC(rel.UpdatedAt)
	cp, err := jsonClone(rel)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.packEnvReleases == nil {
		m.packEnvReleases = make(map[packEnvKey]PackEnvRelease)
	}
	m.packEnvReleases[packEnvKey{rel.TenantID, rel.PackID, rel.EnvID}] = cp
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) ListPackEnvReleases(_ context.Context, tenantID, packID string) ([]PackEnvRelease, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return collectCloned(m.packEnvReleases, func(r PackEnvRelease) bool {
		return r.TenantID == tenantID && (packID == "" || r.PackID == packID)
	})
}

// --- PostgresStore implementation of ListVersionSummaries (ZERO archive_bytes) & MultiEnvStore ---

func (s *PostgresStore) ListVersionSummaries(ctx context.Context, tenantID, packID string) ([]PackVersionSummary, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if packID == "" {
		rows, err = s.pool.Query(ctx, `
			SELECT pack_id, version, bundle_sha256, security_epoch,
			       uploaded_by, uploaded_at, COALESCE(release_notes, ''), COALESCE(prerelease, FALSE)
			  FROM biz_pack_versions
			 WHERE tenant_id = $1
			 ORDER BY uploaded_at DESC, version DESC
		`, tenantID)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT pack_id, version, bundle_sha256, security_epoch,
			       uploaded_by, uploaded_at, COALESCE(release_notes, ''), COALESCE(prerelease, FALSE)
			  FROM biz_pack_versions
			 WHERE tenant_id = $1 AND pack_id = $2
			 ORDER BY uploaded_at DESC, version DESC
		`, tenantID, packID)
	}
	if err != nil {
		return nil, fmt.Errorf("bizruntime: list biz_pack_versions summaries: %w", err)
	}
	defer rows.Close()

	out := make([]PackVersionSummary, 0)
	for rows.Next() {
		var item PackVersionSummary
		if err := rows.Scan(
			&item.PackID, &item.Version, &item.BundleSHA256, &item.SecurityEpoch,
			&item.UploadedBy, &item.UploadedAt, &item.ReleaseNotes, &item.Prerelease,
		); err != nil {
			return nil, fmt.Errorf("bizruntime: scan version summary: %w", err)
		}
		if !item.Prerelease {
			item.Prerelease = IsPrerelease(item.Version)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetPackEnvConfig(ctx context.Context, tenantID, packID, envID string) (*PackEnvConfig, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT tenant_id, pack_id, env_id, env_class, base_url, allowed_hosts, auth_mode,
		       oauth_discovery_url, oauth_client_id, oauth_client_secret_env,
		       auth_header_name, auth_prefix, tenant_secret_env,
		       permission_keys_path, context_defaults, updated_by, updated_at
		  FROM biz_pack_env_configs
		 WHERE tenant_id = $1 AND pack_id = $2 AND env_id = $3
	`, tenantID, packID, envID)
	cfg, err := scanPackEnvConfig(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &cfg, err
}

func (s *PostgresStore) SavePackEnvConfig(ctx context.Context, cfg PackEnvConfig) error {
	hostsJSON, _ := json.Marshal(nonNilSlice(cfg.AllowedHosts))
	defaultsJSON, _ := json.Marshal(nonNilMap(cfg.ContextDefaults))
	oauthSec, err := marshalNullableEnvelope(cfg.OAuthClientSecretEnv)
	if err != nil {
		return err
	}
	tenantSec, err := marshalNullableEnvelope(cfg.TenantSecretEnv)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO biz_pack_env_configs (
			tenant_id, pack_id, env_id, env_class, base_url, allowed_hosts, auth_mode,
			oauth_discovery_url, oauth_client_id, oauth_client_secret_env,
			auth_header_name, auth_prefix, tenant_secret_env,
			permission_keys_path, context_defaults, updated_by, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7,$8,$9,$10::jsonb,$11,$12,$13::jsonb,$14,$15::jsonb,$16,$17)
		ON CONFLICT (tenant_id, pack_id, env_id) DO UPDATE SET
			env_class               = EXCLUDED.env_class,
			base_url                = EXCLUDED.base_url,
			allowed_hosts           = EXCLUDED.allowed_hosts,
			auth_mode               = EXCLUDED.auth_mode,
			oauth_discovery_url     = EXCLUDED.oauth_discovery_url,
			oauth_client_id         = EXCLUDED.oauth_client_id,
			oauth_client_secret_env = EXCLUDED.oauth_client_secret_env,
			auth_header_name        = EXCLUDED.auth_header_name,
			auth_prefix             = EXCLUDED.auth_prefix,
			tenant_secret_env       = EXCLUDED.tenant_secret_env,
			permission_keys_path    = EXCLUDED.permission_keys_path,
			context_defaults        = EXCLUDED.context_defaults,
			updated_by              = EXCLUDED.updated_by,
			updated_at              = EXCLUDED.updated_at
	`, cfg.TenantID, cfg.PackID, cfg.EnvID, cfg.EnvClass, cfg.BaseURL, string(hostsJSON), cfg.AuthMode,
		cfg.OAuthDiscoveryURL, cfg.OAuthClientID, oauthSec,
		cfg.AuthHeaderName, cfg.AuthPrefix, tenantSec,
		cfg.PermissionKeysPath, string(defaultsJSON), cfg.UpdatedBy, nowOrUTC(cfg.UpdatedAt))
	return err
}

func (s *PostgresStore) ListPackEnvConfigs(ctx context.Context, tenantID, packID string) ([]PackEnvConfig, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, pack_id, env_id, env_class, base_url, allowed_hosts, auth_mode,
		       oauth_discovery_url, oauth_client_id, oauth_client_secret_env,
		       auth_header_name, auth_prefix, tenant_secret_env,
		       permission_keys_path, context_defaults, updated_by, updated_at
		  FROM biz_pack_env_configs
		 WHERE tenant_id = $1 AND ($2 = '' OR pack_id = $2)
		 ORDER BY pack_id, env_id
	`, tenantID, packID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PackEnvConfig, 0)
	for rows.Next() {
		cfg, err := scanPackEnvConfig(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, cfg)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetPackEnvRelease(ctx context.Context, tenantID, packID, envID string) (*PackEnvRelease, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT tenant_id, pack_id, env_id, env_class, active_version, prev_version,
		       candidate_version, candidate_testers, release_notes, breaking_acknowledged,
		       updated_by, updated_at
		  FROM biz_pack_env_releases
		 WHERE tenant_id = $1 AND pack_id = $2 AND env_id = $3
	`, tenantID, packID, envID)
	rel, err := scanPackEnvRelease(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &rel, err
}

func (s *PostgresStore) SavePackEnvRelease(ctx context.Context, rel PackEnvRelease) error {
	testersJSON, _ := json.Marshal(nonNilSlice(rel.CandidateTesters))
	_, err := s.pool.Exec(ctx, `
		INSERT INTO biz_pack_env_releases (
			tenant_id, pack_id, env_id, env_class, active_version, prev_version,
			candidate_version, candidate_testers, release_notes, breaking_acknowledged,
			updated_by, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10,$11,$12)
		ON CONFLICT (tenant_id, pack_id, env_id) DO UPDATE SET
			env_class             = EXCLUDED.env_class,
			active_version        = EXCLUDED.active_version,
			prev_version          = EXCLUDED.prev_version,
			candidate_version     = EXCLUDED.candidate_version,
			candidate_testers     = EXCLUDED.candidate_testers,
			release_notes         = EXCLUDED.release_notes,
			breaking_acknowledged = EXCLUDED.breaking_acknowledged,
			updated_by            = EXCLUDED.updated_by,
			updated_at            = EXCLUDED.updated_at
	`, rel.TenantID, rel.PackID, rel.EnvID, rel.EnvClass, rel.ActiveVersion, rel.PrevVersion,
		rel.CandidateVersion, string(testersJSON), rel.ReleaseNotes, rel.BreakingAcknowledged,
		rel.UpdatedBy, nowOrUTC(rel.UpdatedAt))
	return err
}

func (s *PostgresStore) ListPackEnvReleases(ctx context.Context, tenantID, packID string) ([]PackEnvRelease, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, pack_id, env_id, env_class, active_version, prev_version,
		       candidate_version, candidate_testers, release_notes, breaking_acknowledged,
		       updated_by, updated_at
		  FROM biz_pack_env_releases
		 WHERE tenant_id = $1 AND ($2 = '' OR pack_id = $2)
		 ORDER BY pack_id, env_id
	`, tenantID, packID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PackEnvRelease, 0)
	for rows.Next() {
		rel, err := scanPackEnvRelease(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rel)
	}
	return out, rows.Err()
}

func scanPackEnvConfig(r pgx.Row) (PackEnvConfig, error) {
	var cfg PackEnvConfig
	var hostsRaw, oauthSecRaw, tenantSecRaw, defaultsRaw []byte
	err := r.Scan(
		&cfg.TenantID, &cfg.PackID, &cfg.EnvID, &cfg.EnvClass, &cfg.BaseURL, &hostsRaw, &cfg.AuthMode,
		&cfg.OAuthDiscoveryURL, &cfg.OAuthClientID, &oauthSecRaw,
		&cfg.AuthHeaderName, &cfg.AuthPrefix, &tenantSecRaw,
		&cfg.PermissionKeysPath, &defaultsRaw, &cfg.UpdatedBy, &cfg.UpdatedAt,
	)
	if err != nil {
		return PackEnvConfig{}, err
	}
	_ = json.Unmarshal(hostsRaw, &cfg.AllowedHosts)
	_ = json.Unmarshal(defaultsRaw, &cfg.ContextDefaults)
	cfg.OAuthClientSecretEnv, _ = unmarshalNullableEnvelope(oauthSecRaw)
	cfg.TenantSecretEnv, _ = unmarshalNullableEnvelope(tenantSecRaw)
	return cfg, nil
}

func scanPackEnvRelease(r pgx.Row) (PackEnvRelease, error) {
	var rel PackEnvRelease
	var testersRaw []byte
	err := r.Scan(
		&rel.TenantID, &rel.PackID, &rel.EnvID, &rel.EnvClass, &rel.ActiveVersion, &rel.PrevVersion,
		&rel.CandidateVersion, &testersRaw, &rel.ReleaseNotes, &rel.BreakingAcknowledged,
		&rel.UpdatedBy, &rel.UpdatedAt,
	)
	if err != nil {
		return PackEnvRelease{}, err
	}
	_ = json.Unmarshal(testersRaw, &rel.CandidateTesters)
	if rel.CandidateTesters == nil {
		rel.CandidateTesters = []string{}
	}
	return rel, nil
}

func nonNilSlice(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func nonNilMap(in map[string]string) map[string]string {
	if in == nil {
		return map[string]string{}
	}
	return in
}
