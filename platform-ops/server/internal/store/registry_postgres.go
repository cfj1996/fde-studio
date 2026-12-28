package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var _ CatalogRegistryStore = (*PostgresStore)(nil)

func (s *PostgresStore) UpsertProviderAccount(ctx context.Context, acc ProviderAccount) error {
	if acc.ID == "" {
		return ErrInvalidInput
	}
	hdrJSON, _ := json.Marshal(acc.ExtraHeaders)
	if len(hdrJSON) == 0 || string(hdrJSON) == "null" {
		hdrJSON = []byte("{}")
	}
	syncStatus := acc.SyncStatus
	if syncStatus == "" {
		syncStatus = "never"
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO provider_accounts (
			id, name, vendor, protocol, base_url, region,
			encrypted_api_key, masked_api_key, key_version, extra_headers,
			tenant_owner_id, enabled, sync_status, last_synced_at, last_sync_error,
			created_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,
			$7,$8,$9,$10,
			$11,$12,$13,$14,$15,
			$16,$17
		)
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			vendor = EXCLUDED.vendor,
			protocol = EXCLUDED.protocol,
			base_url = EXCLUDED.base_url,
			region = EXCLUDED.region,
			encrypted_api_key = EXCLUDED.encrypted_api_key,
			masked_api_key = EXCLUDED.masked_api_key,
			key_version = EXCLUDED.key_version,
			extra_headers = EXCLUDED.extra_headers,
			tenant_owner_id = EXCLUDED.tenant_owner_id,
			enabled = EXCLUDED.enabled,
			sync_status = EXCLUDED.sync_status,
			last_synced_at = EXCLUDED.last_synced_at,
			last_sync_error = EXCLUDED.last_sync_error,
			updated_at = EXCLUDED.updated_at
	`, acc.ID, acc.Name, acc.Vendor, acc.Protocol, acc.BaseURL, acc.Region,
		acc.EncryptedAPIKey, acc.MaskedAPIKey, acc.KeyVersion, hdrJSON,
		acc.TenantOwnerID, acc.Enabled, syncStatus, acc.LastSyncedAt, acc.LastSyncError,
		acc.CreatedAt.UTC(), acc.UpdatedAt.UTC())
	return err
}

func scanProviderAccount(row pgx.Row) (ProviderAccount, error) {
	var acc ProviderAccount
	var hdrRaw []byte
	err := row.Scan(
		&acc.ID, &acc.Name, &acc.Vendor, &acc.Protocol, &acc.BaseURL, &acc.Region,
		&acc.EncryptedAPIKey, &acc.MaskedAPIKey, &acc.KeyVersion, &hdrRaw,
		&acc.TenantOwnerID, &acc.Enabled, &acc.SyncStatus, &acc.LastSyncedAt, &acc.LastSyncError,
		&acc.CreatedAt, &acc.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProviderAccount{}, ErrNotFound
		}
		return ProviderAccount{}, err
	}
	if len(hdrRaw) > 0 {
		_ = json.Unmarshal(hdrRaw, &acc.ExtraHeaders)
	}
	return acc, nil
}

func (s *PostgresStore) GetProviderAccount(ctx context.Context, id string) (ProviderAccount, error) {
	return scanProviderAccount(s.pool.QueryRow(ctx, `
		SELECT id, name, vendor, protocol, base_url, region,
			encrypted_api_key, masked_api_key, key_version, extra_headers,
			tenant_owner_id, enabled, sync_status, last_synced_at, last_sync_error,
			created_at, updated_at
		FROM provider_accounts WHERE id = $1
	`, id))
}

func (s *PostgresStore) DeleteProviderAccount(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM provider_accounts WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) ListProviderAccounts(ctx context.Context) ([]ProviderAccount, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, vendor, protocol, base_url, region,
			encrypted_api_key, masked_api_key, key_version, extra_headers,
			tenant_owner_id, enabled, sync_status, last_synced_at, last_sync_error,
			created_at, updated_at
		FROM provider_accounts ORDER BY created_at ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProviderAccount, 0)
	for rows.Next() {
		acc, err := scanProviderAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, acc)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertModelCatalogEntry(ctx context.Context, e ModelCatalogEntry) error {
	if e.ID == "" || e.ProviderAccountID == "" || e.RemoteModelID == "" {
		return ErrInvalidInput
	}
	autoJSON := marshalObj(e.AutoCapabilities)
	overJSON := marshalObj(e.CapabilityOverrides)
	rawJSON := marshalObj(e.RawMetadata)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO model_catalog (
			id, provider_account_id, remote_model_id, display_name, modality,
			source, sync_status, enabled, context_window, max_output_tokens,
			auto_capabilities, capability_overrides, raw_metadata, last_seen_at,
			created_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,
			$6,$7,$8,$9,$10,
			$11,$12,$13,$14,
			$15,$16
		)
		ON CONFLICT (provider_account_id, remote_model_id) DO UPDATE SET
			display_name = EXCLUDED.display_name,
			modality = EXCLUDED.modality,
			sync_status = EXCLUDED.sync_status,
			enabled = EXCLUDED.enabled,
			context_window = EXCLUDED.context_window,
			max_output_tokens = EXCLUDED.max_output_tokens,
			auto_capabilities = EXCLUDED.auto_capabilities,
			capability_overrides = EXCLUDED.capability_overrides,
			raw_metadata = EXCLUDED.raw_metadata,
			last_seen_at = EXCLUDED.last_seen_at,
			updated_at = EXCLUDED.updated_at
	`, e.ID, e.ProviderAccountID, e.RemoteModelID, e.DisplayName, e.Modality,
		e.Source, e.SyncStatus, e.Enabled, nullableInt(e.ContextWindow), nullableInt(e.MaxOutputTokens),
		autoJSON, overJSON, rawJSON, e.LastSeenAt, e.CreatedAt.UTC(), e.UpdatedAt.UTC())
	return err
}

func scanModelCatalogEntry(row pgx.Row) (ModelCatalogEntry, error) {
	var e ModelCatalogEntry
	var ctxWin, maxOut *int
	var autoRaw, overRaw, rawRaw []byte
	err := row.Scan(
		&e.ID, &e.ProviderAccountID, &e.RemoteModelID, &e.DisplayName, &e.Modality,
		&e.Source, &e.SyncStatus, &e.Enabled, &ctxWin, &maxOut,
		&autoRaw, &overRaw, &rawRaw, &e.LastSeenAt, &e.CreatedAt, &e.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ModelCatalogEntry{}, ErrNotFound
		}
		return ModelCatalogEntry{}, err
	}
	if ctxWin != nil {
		e.ContextWindow = *ctxWin
	}
	if maxOut != nil {
		e.MaxOutputTokens = *maxOut
	}
	e.AutoCapabilities = unmarshalObj(autoRaw)
	e.CapabilityOverrides = unmarshalObj(overRaw)
	e.RawMetadata = unmarshalObj(rawRaw)
	return e, nil
}

func (s *PostgresStore) GetModelCatalogEntry(ctx context.Context, id string) (ModelCatalogEntry, error) {
	return scanModelCatalogEntry(s.pool.QueryRow(ctx, `
		SELECT id, provider_account_id, remote_model_id, display_name, modality,
			source, sync_status, enabled, context_window, max_output_tokens,
			auto_capabilities, capability_overrides, raw_metadata, last_seen_at,
			created_at, updated_at
		FROM model_catalog WHERE id = $1
	`, id))
}

func (s *PostgresStore) GetModelCatalogByRemoteID(ctx context.Context, accountID, remoteModelID string) (ModelCatalogEntry, error) {
	return scanModelCatalogEntry(s.pool.QueryRow(ctx, `
		SELECT id, provider_account_id, remote_model_id, display_name, modality,
			source, sync_status, enabled, context_window, max_output_tokens,
			auto_capabilities, capability_overrides, raw_metadata, last_seen_at,
			created_at, updated_at
		FROM model_catalog WHERE provider_account_id = $1 AND remote_model_id = $2
	`, accountID, remoteModelID))
}

func (s *PostgresStore) ListModelCatalog(ctx context.Context, accountID, modality, syncStatus string, enabledOnly bool) ([]ModelCatalogEntry, error) {
	clauses := []string{"1=1"}
	args := make([]any, 0, 4)
	idx := 1
	if accountID != "" {
		clauses = append(clauses, fmt.Sprintf("provider_account_id = $%d", idx))
		args = append(args, accountID)
		idx++
	}
	if modality != "" {
		clauses = append(clauses, fmt.Sprintf("modality = $%d", idx))
		args = append(args, modality)
		idx++
	}
	if syncStatus != "" {
		clauses = append(clauses, fmt.Sprintf("sync_status = $%d", idx))
		args = append(args, syncStatus)
		idx++
	}
	if enabledOnly {
		clauses = append(clauses, "enabled = TRUE")
	}
	q := `SELECT id, provider_account_id, remote_model_id, display_name, modality,
			source, sync_status, enabled, context_window, max_output_tokens,
			auto_capabilities, capability_overrides, raw_metadata, last_seen_at,
			created_at, updated_at
		FROM model_catalog WHERE ` + strings.Join(clauses, " AND ") + ` ORDER BY modality ASC, remote_model_id ASC`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ModelCatalogEntry, 0)
	for rows.Next() {
		e, err := scanModelCatalogEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertFxRate(ctx context.Context, rate FxRate) error {
	if rate.Currency == "" || rate.RateToCNY <= 0 {
		return ErrInvalidInput
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO fx_rates (currency, rate_to_cny, source, updated_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (currency) DO UPDATE SET
			rate_to_cny = EXCLUDED.rate_to_cny,
			source = EXCLUDED.source,
			updated_at = EXCLUDED.updated_at
	`, rate.Currency, rate.RateToCNY, rate.Source, rate.UpdatedAt.UTC())
	return err
}

func (s *PostgresStore) ListFxRates(ctx context.Context) ([]FxRate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT currency, rate_to_cny, source, updated_at FROM fx_rates ORDER BY currency ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]FxRate, 0)
	for rows.Next() {
		var r FxRate
		if err := rows.Scan(&r.Currency, &r.RateToCNY, &r.Source, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PostgresStore) CreatePricingVersion(ctx context.Context, pv ModelPricingVersion) error {
	if pv.ID == "" || pv.ModelCatalogID == "" {
		return ErrInvalidInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var maxVer int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM model_pricing_versions WHERE model_catalog_id = $1`, pv.ModelCatalogID).Scan(&maxVer)
	if pv.Version <= 0 {
		pv.Version = maxVer + 1
	}
	if pv.EffectiveFrom.IsZero() {
		pv.EffectiveFrom = time.Now().UTC()
	}
	if _, err := tx.Exec(ctx, `
		UPDATE model_pricing_versions SET effective_to = $2
		WHERE model_catalog_id = $1 AND effective_to IS NULL
	`, pv.ModelCatalogID, pv.EffectiveFrom.UTC()); err != nil {
		return err
	}
	rulesJSON := marshalObj(pv.PricingRules)
	if _, err := tx.Exec(ctx, `
		INSERT INTO model_pricing_versions (
			id, model_catalog_id, version, currency, billing_unit,
			input_per_1m, output_per_1m, cached_input_per_1m, cache_write_per_1m, reasoning_per_1m,
			unit_price, pricing_rules, source, effective_from, effective_to, notes, created_by, created_at
		) VALUES (
			$1,$2,$3,$4,$5,
			$6,$7,$8,$9,$10,
			$11,$12,$13,$14,$15,$16,$17,$18
		)
	`, pv.ID, pv.ModelCatalogID, pv.Version, pv.Currency, pv.BillingUnit,
		pv.InputPer1M, pv.OutputPer1M, pv.CachedInputPer1M, pv.CacheWritePer1M, pv.ReasoningPer1M,
		pv.UnitPrice, rulesJSON, pv.Source, pv.EffectiveFrom.UTC(), pv.EffectiveTo, pv.Notes, pv.CreatedBy, pv.CreatedAt.UTC()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) ListPricingVersions(ctx context.Context, modelCatalogID string) ([]ModelPricingVersion, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, model_catalog_id, version, currency, billing_unit,
			input_per_1m, output_per_1m, cached_input_per_1m, cache_write_per_1m, reasoning_per_1m,
			unit_price, pricing_rules, source, effective_from, effective_to, notes, created_by, created_at
		FROM model_pricing_versions WHERE model_catalog_id = $1 ORDER BY version DESC
	`, modelCatalogID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ModelPricingVersion, 0)
	for rows.Next() {
		var pv ModelPricingVersion
		var rulesRaw []byte
		if err := rows.Scan(
			&pv.ID, &pv.ModelCatalogID, &pv.Version, &pv.Currency, &pv.BillingUnit,
			&pv.InputPer1M, &pv.OutputPer1M, &pv.CachedInputPer1M, &pv.CacheWritePer1M, &pv.ReasoningPer1M,
			&pv.UnitPrice, &rulesRaw, &pv.Source, &pv.EffectiveFrom, &pv.EffectiveTo, &pv.Notes, &pv.CreatedBy, &pv.CreatedAt,
		); err != nil {
			return nil, err
		}
		pv.PricingRules = unmarshalObj(rulesRaw)
		out = append(out, pv)
	}
	return out, rows.Err()
}

func (s *PostgresStore) UpsertScene(ctx context.Context, sc Scene) error {
	if sc.Code == "" {
		return ErrInvalidInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	defJSON := marshalObj(sc.DefaultParams)
	allowedJSON, _ := json.Marshal(sc.AllowedThinkingLevels)
	if len(allowedJSON) == 0 || string(allowedJSON) == "null" {
		allowedJSON = []byte(`["none","low","medium","high"]`)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO scenes (
			code, name, description, modality, default_params,
			allow_thinking_override, allowed_thinking_levels,
			timeout_ms, failover_on_429, failover_on_5xx, enabled, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (code) DO UPDATE SET
			name = EXCLUDED.name,
			description = EXCLUDED.description,
			modality = EXCLUDED.modality,
			default_params = EXCLUDED.default_params,
			allow_thinking_override = EXCLUDED.allow_thinking_override,
			allowed_thinking_levels = EXCLUDED.allowed_thinking_levels,
			timeout_ms = EXCLUDED.timeout_ms,
			failover_on_429 = EXCLUDED.failover_on_429,
			failover_on_5xx = EXCLUDED.failover_on_5xx,
			enabled = EXCLUDED.enabled,
			updated_at = EXCLUDED.updated_at
	`, sc.Code, sc.Name, sc.Description, sc.Modality, defJSON,
		sc.AllowThinkingOverride, allowedJSON, sc.TimeoutMs, sc.FailoverOn429, sc.FailoverOn5xx, sc.Enabled, sc.UpdatedAt.UTC()); err != nil {
		return err
	}

	if sc.Bindings != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM scene_bindings WHERE scene_code = $1`, sc.Code); err != nil {
			return err
		}
		for _, b := range sc.Bindings {
			ovJSON := marshalObj(b.OverrideParams)
			if _, err := tx.Exec(ctx, `
				INSERT INTO scene_bindings (
					id, scene_code, model_catalog_id, priority, weight, override_params, enabled, created_at
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			`, b.ID, sc.Code, b.ModelCatalogID, b.Priority, b.Weight, ovJSON, b.Enabled, b.CreatedAt.UTC()); err != nil {
				return err
			}
		}
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) GetScene(ctx context.Context, code string) (Scene, error) {
	var sc Scene
	var defRaw, allowedRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT code, name, description, modality, default_params,
			allow_thinking_override, allowed_thinking_levels,
			timeout_ms, failover_on_429, failover_on_5xx, enabled, updated_at
		FROM scenes WHERE code = $1
	`, code).Scan(
		&sc.Code, &sc.Name, &sc.Description, &sc.Modality, &defRaw,
		&sc.AllowThinkingOverride, &allowedRaw,
		&sc.TimeoutMs, &sc.FailoverOn429, &sc.FailoverOn5xx, &sc.Enabled, &sc.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Scene{}, ErrNotFound
		}
		return Scene{}, err
	}
	sc.DefaultParams = unmarshalObj(defRaw)
	_ = json.Unmarshal(allowedRaw, &sc.AllowedThinkingLevels)
	bindings, err := s.listSceneBindings(ctx, sc.Code)
	if err != nil {
		return Scene{}, err
	}
	sc.Bindings = bindings
	return sc, nil
}

func (s *PostgresStore) ListScenes(ctx context.Context, modality string, enabledOnly bool) ([]Scene, error) {
	clauses := []string{"1=1"}
	args := make([]any, 0, 2)
	idx := 1
	if modality != "" {
		clauses = append(clauses, fmt.Sprintf("modality = $%d", idx))
		args = append(args, modality)
		idx++
	}
	if enabledOnly {
		clauses = append(clauses, "enabled = TRUE")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT code, name, description, modality, default_params,
			allow_thinking_override, allowed_thinking_levels,
			timeout_ms, failover_on_429, failover_on_5xx, enabled, updated_at
		FROM scenes WHERE `+strings.Join(clauses, " AND ")+` ORDER BY code ASC
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Scene, 0)
	for rows.Next() {
		var sc Scene
		var defRaw, allowedRaw []byte
		if err := rows.Scan(
			&sc.Code, &sc.Name, &sc.Description, &sc.Modality, &defRaw,
			&sc.AllowThinkingOverride, &allowedRaw,
			&sc.TimeoutMs, &sc.FailoverOn429, &sc.FailoverOn5xx, &sc.Enabled, &sc.UpdatedAt,
		); err != nil {
			return nil, err
		}
		sc.DefaultParams = unmarshalObj(defRaw)
		_ = json.Unmarshal(allowedRaw, &sc.AllowedThinkingLevels)
		out = append(out, sc)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		b, err := s.listSceneBindings(ctx, out[i].Code)
		if err != nil {
			return nil, err
		}
		out[i].Bindings = b
	}
	return out, nil
}

func (s *PostgresStore) listSceneBindings(ctx context.Context, sceneCode string) ([]SceneBinding, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, scene_code, model_catalog_id, priority, weight, override_params, enabled, created_at
		FROM scene_bindings WHERE scene_code = $1 ORDER BY priority ASC, id ASC
	`, sceneCode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SceneBinding, 0)
	for rows.Next() {
		var b SceneBinding
		var ovRaw []byte
		if err := rows.Scan(&b.ID, &b.SceneCode, &b.ModelCatalogID, &b.Priority, &b.Weight, &ovRaw, &b.Enabled, &b.CreatedAt); err != nil {
			return nil, err
		}
		b.OverrideParams = unmarshalObj(ovRaw)
		out = append(out, b)
	}
	return out, rows.Err()
}

func marshalObj(m map[string]any) []byte {
	if len(m) == 0 {
		return []byte("{}")
	}
	b, err := json.Marshal(m)
	if err != nil {
		return []byte("{}")
	}
	return b
}

func unmarshalObj(raw []byte) map[string]any {
	out := make(map[string]any)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func nullableInt(v int) *int {
	if v <= 0 {
		return nil
	}
	return &v
}
