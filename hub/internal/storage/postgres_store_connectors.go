package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// --- 2. PostgresConnectorStore ---

// PostgresConnectorStore implements control.ConnectorStore against system_connectors(tenant_id, env, connector_id).
type PostgresConnectorStore struct {
	pool     *pgxpool.Pool
	tenantID string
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
	tid := defaultTenant(s.tenantID)

	_, err := s.pool.Exec(ctx, `
		INSERT INTO system_connectors (tenant_id, env, connector_id, name, base_url, auth_mode, secret_envelope, key_version, permission_provider, resilience, endpoints, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, $9::jsonb, $10::jsonb, $11::jsonb, $12)
		ON CONFLICT (tenant_id, env, connector_id) DO UPDATE SET
			name = EXCLUDED.name,
			base_url = EXCLUDED.base_url,
			auth_mode = EXCLUDED.auth_mode,
			secret_envelope = EXCLUDED.secret_envelope,
			key_version = EXCLUDED.key_version,
			permission_provider = EXCLUDED.permission_provider,
			resilience = EXCLUDED.resilience,
			endpoints = EXCLUDED.endpoints,
			updated_at = EXCLUDED.updated_at
	`, tid, rec.Connector.Env, rec.Connector.ID, rec.Connector.Name, rec.Connector.BaseURL, string(rec.Connector.AuthMode),
		secretEnv, rec.KeyVersion, string(permJSON), string(resJSON), string(epJSON), updatedAt)
	return err
}

func (s *PostgresConnectorStore) GetConnector(ctx context.Context, id string) (*control.ConnectorRecord, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT connector_id, name, env, base_url, auth_mode, secret_envelope::text, key_version, permission_provider, resilience, endpoints, updated_at
		FROM system_connectors
		WHERE tenant_id = $1 AND connector_id = $2
		LIMIT 1
	`, defaultTenant(s.tenantID), id)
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
		WHERE tenant_id = $1
		ORDER BY connector_id ASC
	`, defaultTenant(s.tenantID))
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

// PostgresUserMappingStore implements control.UserMappingStore against user_mappings(tenant_id, env, user_id, connector_id).
type PostgresUserMappingStore struct {
	pool     *pgxpool.Pool
	hubEnv   string
	tenantID string
}

var _ control.UserMappingStore = (*PostgresUserMappingStore)(nil)

func (s *PostgresUserMappingStore) UpsertUserMapping(ctx context.Context, m control.UserMapping) error {
	updatedAt := m.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	tid := defaultTenant(s.tenantID)
	env := defaultEnv(s.hubEnv)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO user_mappings (tenant_id, env, user_id, connector_id, legacy_user_id, site_id, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (tenant_id, env, user_id, connector_id) DO UPDATE SET
			legacy_user_id = EXCLUDED.legacy_user_id,
			site_id = EXCLUDED.site_id,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
	`, tid, env, m.UserID, m.SystemID, m.LegacyUserID, m.SiteID, m.UpdatedBy, updatedAt)
	return err
}

func (s *PostgresUserMappingStore) ListUserMappings(ctx context.Context, userID, systemID string) ([]control.UserMapping, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT user_id, connector_id, legacy_user_id, site_id, updated_by, updated_at
		FROM user_mappings
		WHERE tenant_id = $1 AND env = $2 AND ($3 = '' OR user_id = $3) AND ($4 = '' OR connector_id = $4)
		ORDER BY user_id ASC, connector_id ASC
	`, defaultTenant(s.tenantID), defaultEnv(s.hubEnv), userID, systemID)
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
