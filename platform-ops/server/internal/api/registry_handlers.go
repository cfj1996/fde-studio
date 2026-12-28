package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/modelregistry"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

func (s *Server) registryStore() (store.CatalogRegistryStore, bool) {
	rs, ok := s.store.(store.CatalogRegistryStore)
	return rs, ok
}

func (s *Server) registerRegistryRoutes() {
	// Provider Accounts & Remote Model Discovery
	s.mux.HandleFunc("GET /platform/v1/provider-accounts", s.requireVendor(s.handleListProviderAccounts, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/provider-accounts", s.requireVendor(s.handleCreateProviderAccount, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/provider-accounts/test", s.requireVendor(s.handleTestProviderAccountDraft, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("PATCH /platform/v1/provider-accounts/{id}", s.requireVendor(s.handlePatchProviderAccount, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("DELETE /platform/v1/provider-accounts/{id}", s.requireVendor(s.handleDeleteProviderAccount, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/provider-accounts/{id}/test", s.requireVendor(s.handleTestProviderAccount, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/provider-accounts/{id}/sync-models", s.requireVendor(s.handleSyncProviderAccountModels, RoleVendorSuperAdmin, RoleVendorOps))

	// Model Catalog
	s.mux.HandleFunc("GET /platform/v1/models", s.requireVendor(s.handleListModels, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/models/manual", s.requireVendor(s.handleCreateManualModel, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("PATCH /platform/v1/models/{id}", s.requireVendor(s.handlePatchModel, RoleVendorSuperAdmin, RoleVendorOps))

	// Immutable Versioned Pricing & CNY-Base FX Rates
	s.mux.HandleFunc("GET /platform/v1/models/{id}/pricing", s.requireVendor(s.handleListModelPricing, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/models/{id}/pricing", s.requireVendor(s.handleCreateModelPricing, RoleVendorSuperAdmin, RoleVendorBilling))
	s.mux.HandleFunc("GET /platform/v1/fx-rates", s.requireVendor(s.handleListFxRates, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("PUT /platform/v1/fx-rates", s.requireVendor(s.handleUpsertFxRate, RoleVendorSuperAdmin, RoleVendorBilling))

	// Scenes & Ordered Candidate Bindings
	s.mux.HandleFunc("GET /platform/v1/scenes", s.requireVendor(s.handleListScenes, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/scenes", s.requireVendor(s.handleUpsertScene, RoleVendorSuperAdmin, RoleVendorOps))
	s.mux.HandleFunc("PUT /platform/v1/scenes/{code}", s.requireVendor(s.handleUpsertScene, RoleVendorSuperAdmin, RoleVendorOps))

	// Tenant-facing Safe Scene Catalog (NO upstream keys, URLs, or pricing)
	s.mux.HandleFunc("GET /catalog/v1/scenes", s.handleCatalogScenes)
}

func (s *Server) handleListProviderAccounts(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	items, err := rs.ListProviderAccounts(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "LIST_FAILED", "failed to list provider accounts")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider_accounts": items})
}

func (s *Server) handleCreateProviderAccount(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	var body struct {
		Name          string            `json:"name"`
		Vendor        string            `json:"vendor"`
		Protocol      string            `json:"protocol"`
		BaseURL       string            `json:"base_url"`
		Region        string            `json:"region"`
		APIKey        string            `json:"api_key"`
		ExtraHeaders  map[string]string `json:"extra_headers"`
		TenantOwnerID string            `json:"tenant_owner_id"`
		Enabled       *bool             `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAPIBodyBytes)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Vendor = strings.TrimSpace(body.Vendor)
	body.Protocol = strings.TrimSpace(body.Protocol)
	body.BaseURL = strings.TrimSpace(body.BaseURL)
	if body.Name == "" || body.Vendor == "" || body.Protocol == "" || body.BaseURL == "" {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "name, vendor, protocol, and base_url are required")
		return
	}
	if !isValidProtocol(body.Protocol) {
		writeJSONError(w, http.StatusBadRequest, "INVALID_PROTOCOL", "unsupported protocol")
		return
	}
	encKey := ""
	masked := ""
	keyVer := s.cipher.CurrentVersion()
	if strings.TrimSpace(body.APIKey) != "" {
		ct, ver, err := s.cipher.Encrypt(strings.TrimSpace(body.APIKey))
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "ENCRYPT_FAILED", "failed to encrypt api key")
			return
		}
		encKey = ct
		keyVer = ver
		masked = crypto.MaskSecret(strings.TrimSpace(body.APIKey))
	}
	id, err := crypto.GeneratePrefixedToken("pa_", 6)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "ID_GEN_FAILED", "failed to generate account id")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	now := s.now().UTC()
	acc := store.ProviderAccount{
		ID:              id,
		Name:            body.Name,
		Vendor:          body.Vendor,
		Protocol:        body.Protocol,
		BaseURL:         body.BaseURL,
		Region:          strings.TrimSpace(body.Region),
		EncryptedAPIKey: encKey,
		MaskedAPIKey:    masked,
		KeyVersion:      keyVer,
		ExtraHeaders:    body.ExtraHeaders,
		TenantOwnerID:   strings.TrimSpace(body.TenantOwnerID),
		Enabled:         enabled,
		SyncStatus:      modelregistry.SyncNever,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := rs.UpsertProviderAccount(r.Context(), acc); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "CREATE_FAILED", "failed to save provider account")
		return
	}
	s.appendAudit(r.Context(), p, "provider_account.create", "provider_account", acc.ID, "created provider account "+acc.Name, map[string]string{
		"vendor":   acc.Vendor,
		"protocol": acc.Protocol,
	})
	writeJSON(w, http.StatusCreated, acc)
}

func (s *Server) handlePatchProviderAccount(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	acc, err := rs.GetProviderAccount(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "NOT_FOUND", "provider account not found")
		return
	}
	var body struct {
		Name         *string           `json:"name"`
		BaseURL      *string           `json:"base_url"`
		Region       *string           `json:"region"`
		APIKey       *string           `json:"api_key"`
		ExtraHeaders map[string]string `json:"extra_headers"`
		Enabled      *bool             `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAPIBodyBytes)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		acc.Name = strings.TrimSpace(*body.Name)
	}
	if body.BaseURL != nil && strings.TrimSpace(*body.BaseURL) != "" {
		acc.BaseURL = strings.TrimSpace(*body.BaseURL)
	}
	if body.Region != nil {
		acc.Region = strings.TrimSpace(*body.Region)
	}
	if body.ExtraHeaders != nil {
		acc.ExtraHeaders = body.ExtraHeaders
	}
	if body.Enabled != nil {
		acc.Enabled = *body.Enabled
	}
	if body.APIKey != nil && strings.TrimSpace(*body.APIKey) != "" {
		raw := strings.TrimSpace(*body.APIKey)
		ct, ver, err := s.cipher.Encrypt(raw)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "ENCRYPT_FAILED", "failed to encrypt api key")
			return
		}
		acc.EncryptedAPIKey = ct
		acc.KeyVersion = ver
		acc.MaskedAPIKey = crypto.MaskSecret(raw)
	}
	acc.UpdatedAt = s.now().UTC()
	if err := rs.UpsertProviderAccount(r.Context(), acc); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "UPDATE_FAILED", "failed to update provider account")
		return
	}
	s.appendAudit(r.Context(), p, "provider_account.update", "provider_account", acc.ID, "updated provider account "+acc.Name, nil)
	writeJSON(w, http.StatusOK, acc)
}

func (s *Server) handleDeleteProviderAccount(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := rs.DeleteProviderAccount(r.Context(), id); err != nil {
		writeJSONError(w, http.StatusNotFound, "NOT_FOUND", "provider account not found")
		return
	}
	s.appendAudit(r.Context(), p, "provider_account.delete", "provider_account", id,
		"Deleted provider account "+id, nil)
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "id": id})
}

func (s *Server) handleTestProviderAccountDraft(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	var body struct {
		Vendor       string            `json:"vendor"`
		Protocol     string            `json:"protocol"`
		BaseURL      string            `json:"base_url"`
		Region       string            `json:"region"`
		APIKey       string            `json:"api_key"`
		ExtraHeaders map[string]string `json:"extra_headers"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAPIBodyBytes)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	body.Protocol = strings.TrimSpace(body.Protocol)
	body.BaseURL = strings.TrimSpace(body.BaseURL)
	if body.Protocol == "" || body.BaseURL == "" {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "protocol and base_url are required")
		return
	}
	if !isValidProtocol(body.Protocol) {
		writeJSONError(w, http.StatusBadRequest, "INVALID_PROTOCOL", "unsupported protocol")
		return
	}
	acc := store.ProviderAccount{
		Vendor:       strings.TrimSpace(body.Vendor),
		Protocol:     body.Protocol,
		BaseURL:      body.BaseURL,
		Region:       strings.TrimSpace(body.Region),
		ExtraHeaders: body.ExtraHeaders,
	}
	discovered, err := s.discoverer.Discover(r.Context(), toRegistryAccount(acc), strings.TrimSpace(body.APIKey))
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "UPSTREAM_TEST_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"discovered_count": len(discovered),
	})
}

func (s *Server) handleTestProviderAccount(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	acc, err := rs.GetProviderAccount(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "NOT_FOUND", "provider account not found")
		return
	}
	apiKey := ""
	if acc.EncryptedAPIKey != "" {
		dec, err := s.cipher.Decrypt(acc.EncryptedAPIKey, acc.KeyVersion)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "DECRYPT_FAILED", "failed to decrypt provider key")
			return
		}
		apiKey = dec
	}
	discovered, err := s.discoverer.Discover(r.Context(), toRegistryAccount(acc), apiKey)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "UPSTREAM_TEST_FAILED", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"discovered_count": len(discovered),
	})
}

func (s *Server) handleSyncProviderAccountModels(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	acc, err := rs.GetProviderAccount(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "NOT_FOUND", "provider account not found")
		return
	}
	apiKey := ""
	if acc.EncryptedAPIKey != "" {
		dec, err := s.cipher.Decrypt(acc.EncryptedAPIKey, acc.KeyVersion)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "DECRYPT_FAILED", "failed to decrypt provider key")
			return
		}
		apiKey = dec
	}

	now := s.now().UTC()
	discovered, err := s.discoverer.Discover(r.Context(), toRegistryAccount(acc), apiKey)
	if err != nil {
		acc.SyncStatus = modelregistry.SyncFailed
		acc.LastSyncError = err.Error()
		acc.UpdatedAt = now
		_ = rs.UpsertProviderAccount(r.Context(), acc)
		writeJSONError(w, http.StatusBadGateway, "SYNC_FAILED", err.Error())
		return
	}

	existingList, err := rs.ListModelCatalog(r.Context(), acc.ID, "", "", false)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "CATALOG_ERROR", "failed to load existing models")
		return
	}
	existingByRemote := make(map[string]store.ModelCatalogEntry, len(existingList))
	for _, m := range existingList {
		existingByRemote[m.RemoteModelID] = m
	}

	seen := make(map[string]struct{}, len(discovered))
	createdCount := 0
	updatedCount := 0
	removedCount := 0

	for _, dm := range discovered {
		seen[dm.RemoteModelID] = struct{}{}
		autoMap := capsToMap(dm.AutoCapabilities)
		if ex, exists := existingByRemote[dm.RemoteModelID]; exists {
			ex.DisplayName = dm.DisplayName
			ex.Modality = dm.Modality
			ex.ContextWindow = dm.ContextWindow
			ex.MaxOutputTokens = dm.MaxOutputTokens
			ex.AutoCapabilities = autoMap
			// Preserve ex.CapabilityOverrides and ex.Enabled!
			if ex.Enabled {
				ex.SyncStatus = modelregistry.ModelSyncActive
			} else if ex.SyncStatus == modelregistry.ModelSyncRemoved {
				ex.SyncStatus = modelregistry.ModelSyncDiscovered
			}
			ex.RawMetadata = dm.RawMetadata
			ex.LastSeenAt = &now
			ex.UpdatedAt = now
			_ = rs.UpsertModelCatalogEntry(r.Context(), ex)
			updatedCount++
			continue
		}

		mid, _ := crypto.GeneratePrefixedToken("mdl_", 6)
		entry := store.ModelCatalogEntry{
			ID:                  mid,
			ProviderAccountID:   acc.ID,
			RemoteModelID:       dm.RemoteModelID,
			DisplayName:         dm.DisplayName,
			Modality:            dm.Modality,
			Source:              modelregistry.SourceRemoteSync,
			SyncStatus:          modelregistry.ModelSyncDiscovered,
			Enabled:             false, // Newly discovered models stay disabled until Ops confirms pricing
			ContextWindow:       dm.ContextWindow,
			MaxOutputTokens:     dm.MaxOutputTokens,
			AutoCapabilities:    autoMap,
			CapabilityOverrides: map[string]any{},
			RawMetadata:         dm.RawMetadata,
			LastSeenAt:          &now,
			CreatedAt:           now,
			UpdatedAt:           now,
		}
		_ = rs.UpsertModelCatalogEntry(r.Context(), entry)
		createdCount++
	}

	// Soft-remove models that disappeared from the upstream catalog.
	for _, ex := range existingList {
		if ex.Source != modelregistry.SourceRemoteSync {
			continue
		}
		if _, stillPresent := seen[ex.RemoteModelID]; !stillPresent && ex.SyncStatus != modelregistry.ModelSyncRemoved {
			ex.SyncStatus = modelregistry.ModelSyncRemoved
			ex.UpdatedAt = now
			_ = rs.UpsertModelCatalogEntry(r.Context(), ex)
			removedCount++
		}
	}

	acc.SyncStatus = modelregistry.SyncOK
	acc.LastSyncedAt = &now
	acc.LastSyncError = ""
	acc.UpdatedAt = now
	_ = rs.UpsertProviderAccount(r.Context(), acc)

	s.appendAudit(r.Context(), p, "provider_account.sync_models", "provider_account", acc.ID, "synced remote models for "+acc.Name, nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"account_id":       acc.ID,
		"discovered_total": len(discovered),
		"created":          createdCount,
		"updated":          updatedCount,
		"removed":          removedCount,
		"synced_at":        now,
	})
}

func (s *Server) handleListModels(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	q := r.URL.Query()
	enabledOnly := strings.EqualFold(q.Get("enabled"), "true")
	items, err := rs.ListModelCatalog(r.Context(), q.Get("provider_account_id"), q.Get("modality"), q.Get("sync_status"), enabledOnly)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "LIST_FAILED", "failed to list models")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": items})
}

func (s *Server) handleCreateManualModel(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	var body struct {
		ProviderAccountID   string         `json:"provider_account_id"`
		RemoteModelID       string         `json:"remote_model_id"`
		DisplayName         string         `json:"display_name"`
		Modality            string         `json:"modality"`
		ContextWindow       int            `json:"context_window"`
		MaxOutputTokens     int            `json:"max_output_tokens"`
		CapabilityOverrides map[string]any `json:"capability_overrides"`
		Enabled             bool           `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAPIBodyBytes)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	if body.ProviderAccountID == "" || body.RemoteModelID == "" || !isValidModality(body.Modality) {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "provider_account_id, remote_model_id, and valid modality are required")
		return
	}
	if _, err := rs.GetProviderAccount(r.Context(), body.ProviderAccountID); err != nil {
		writeJSONError(w, http.StatusNotFound, "ACCOUNT_NOT_FOUND", "provider account not found")
		return
	}
	id, _ := crypto.GeneratePrefixedToken("mdl_", 6)
	now := s.now().UTC()
	display := strings.TrimSpace(body.DisplayName)
	if display == "" {
		display = body.RemoteModelID
	}
	entry := store.ModelCatalogEntry{
		ID:                  id,
		ProviderAccountID:   body.ProviderAccountID,
		RemoteModelID:       strings.TrimSpace(body.RemoteModelID),
		DisplayName:         display,
		Modality:            body.Modality,
		Source:              modelregistry.SourceManual,
		SyncStatus:          modelregistry.ModelSyncActive,
		Enabled:             body.Enabled,
		ContextWindow:       body.ContextWindow,
		MaxOutputTokens:     body.MaxOutputTokens,
		AutoCapabilities:    map[string]any{},
		CapabilityOverrides: nonNilMap(body.CapabilityOverrides),
		RawMetadata:         map[string]any{},
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	if err := rs.UpsertModelCatalogEntry(r.Context(), entry); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "CREATE_FAILED", "failed to create model")
		return
	}
	s.appendAudit(r.Context(), p, "model.create_manual", "model_catalog", entry.ID, "manually registered model "+entry.RemoteModelID, nil)
	writeJSON(w, http.StatusCreated, entry)
}

func (s *Server) handlePatchModel(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	entry, err := rs.GetModelCatalogEntry(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "NOT_FOUND", "model not found")
		return
	}
	var body struct {
		DisplayName         *string        `json:"display_name"`
		Enabled             *bool          `json:"enabled"`
		Modality            *string        `json:"modality"`
		CapabilityOverrides map[string]any `json:"capability_overrides"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAPIBodyBytes)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	if body.DisplayName != nil && strings.TrimSpace(*body.DisplayName) != "" {
		entry.DisplayName = strings.TrimSpace(*body.DisplayName)
	}
	if body.Modality != nil && isValidModality(*body.Modality) {
		entry.Modality = *body.Modality
	}
	if body.CapabilityOverrides != nil {
		entry.CapabilityOverrides = body.CapabilityOverrides
	}
	if body.Enabled != nil {
		entry.Enabled = *body.Enabled
		if *body.Enabled && entry.SyncStatus == modelregistry.ModelSyncDiscovered {
			entry.SyncStatus = modelregistry.ModelSyncActive
		}
	}
	entry.UpdatedAt = s.now().UTC()
	if err := rs.UpsertModelCatalogEntry(r.Context(), entry); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "UPDATE_FAILED", "failed to update model")
		return
	}
	s.appendAudit(r.Context(), p, "model.update", "model_catalog", entry.ID, "updated model "+entry.RemoteModelID, nil)
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleListModelPricing(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	versions, err := rs.ListPricingVersions(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "LIST_FAILED", "failed to list pricing versions")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pricing_versions": versions, "base_currency": "CNY"})
}

func (s *Server) handleCreateModelPricing(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	modelID := strings.TrimSpace(r.PathValue("id"))
	if _, err := rs.GetModelCatalogEntry(r.Context(), modelID); err != nil {
		writeJSONError(w, http.StatusNotFound, "NOT_FOUND", "model not found")
		return
	}
	var body struct {
		Currency         string         `json:"currency"`
		BillingUnit      string         `json:"billing_unit"`
		InputPer1M       float64        `json:"input_per_1m"`
		OutputPer1M      float64        `json:"output_per_1m"`
		CachedInputPer1M float64        `json:"cached_input_per_1m"`
		CacheWritePer1M  float64        `json:"cache_write_per_1m"`
		ReasoningPer1M   float64        `json:"reasoning_per_1m"`
		UnitPrice        float64        `json:"unit_price"`
		PricingRules     map[string]any `json:"pricing_rules"`
		EffectiveFrom    *time.Time     `json:"effective_from"`
		Notes            string         `json:"notes"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAPIBodyBytes)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	currency := strings.ToUpper(strings.TrimSpace(body.Currency))
	if currency == "" {
		currency = "CNY"
	}
	unit := strings.TrimSpace(body.BillingUnit)
	if unit == "" {
		unit = "token"
	}
	if !isValidBillingUnit(unit) {
		writeJSONError(w, http.StatusBadRequest, "INVALID_BILLING_UNIT", "unsupported billing_unit")
		return
	}
	if body.InputPer1M < 0 || body.OutputPer1M < 0 || body.UnitPrice < 0 {
		writeJSONError(w, http.StatusBadRequest, "INVALID_PRICE", "prices must be non-negative")
		return
	}
	now := s.now().UTC()
	eff := now
	if body.EffectiveFrom != nil {
		eff = body.EffectiveFrom.UTC()
	}
	pid, _ := crypto.GeneratePrefixedToken("prc_", 6)
	pv := store.ModelPricingVersion{
		ID:               pid,
		ModelCatalogID:   modelID,
		Currency:         currency,
		BillingUnit:      unit,
		InputPer1M:       body.InputPer1M,
		OutputPer1M:      body.OutputPer1M,
		CachedInputPer1M: body.CachedInputPer1M,
		CacheWritePer1M:  body.CacheWritePer1M,
		ReasoningPer1M:   body.ReasoningPer1M,
		UnitPrice:        body.UnitPrice,
		PricingRules:     nonNilMap(body.PricingRules),
		Source:           "manual",
		EffectiveFrom:    eff,
		Notes:            strings.TrimSpace(body.Notes),
		CreatedBy:        p.Actor,
		CreatedAt:        now,
	}
	if err := rs.CreatePricingVersion(r.Context(), pv); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "CREATE_FAILED", "failed to create pricing version")
		return
	}
	versions, _ := rs.ListPricingVersions(r.Context(), modelID)
	s.appendAudit(r.Context(), p, "model_pricing.create", "model_catalog", modelID, "created pricing version", map[string]string{"currency": currency, "unit": unit})
	writeJSON(w, http.StatusCreated, map[string]any{"pricing_versions": versions, "base_currency": "CNY"})
}

func (s *Server) handleListFxRates(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	rates, err := rs.ListFxRates(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "LIST_FAILED", "failed to list fx rates")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"base_currency": "CNY", "fx_rates": rates})
}

func (s *Server) handleUpsertFxRate(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	var body struct {
		Currency  string  `json:"currency"`
		RateToCNY float64 `json:"rate_to_cny"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAPIBodyBytes)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	cur := strings.ToUpper(strings.TrimSpace(body.Currency))
	if cur == "" || body.RateToCNY <= 0 {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "currency and positive rate_to_cny are required")
		return
	}
	if cur == "CNY" && body.RateToCNY != 1.0 {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "CNY base currency rate_to_cny must be 1.0")
		return
	}
	rate := store.FxRate{
		Currency:  cur,
		RateToCNY: body.RateToCNY,
		Source:    "manual",
		UpdatedAt: s.now().UTC(),
	}
	if err := rs.UpsertFxRate(r.Context(), rate); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "UPDATE_FAILED", "failed to update fx rate")
		return
	}
	s.appendAudit(r.Context(), p, "fx_rate.update", "fx_rate", cur, "updated FX rate to CNY", nil)
	writeJSON(w, http.StatusOK, rate)
}

func (s *Server) handleListScenes(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	q := r.URL.Query()
	items, err := rs.ListScenes(r.Context(), q.Get("modality"), strings.EqualFold(q.Get("enabled"), "true"))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "LIST_FAILED", "failed to list scenes")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scenes": items})
}

func (s *Server) handleUpsertScene(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	var body struct {
		Code                  string   `json:"code"`
		Name                  string   `json:"name"`
		Description           string   `json:"description"`
		Modality              string   `json:"modality"`
		DefaultParams         map[string]any `json:"default_params"`
		AllowThinkingOverride *bool    `json:"allow_thinking_override"`
		AllowedThinkingLevels []string `json:"allowed_thinking_levels"`
		TimeoutMs             int      `json:"timeout_ms"`
		FailoverOn429         *bool    `json:"failover_on_429"`
		FailoverOn5xx         *bool    `json:"failover_on_5xx"`
		Enabled               *bool    `json:"enabled"`
		Bindings              []struct {
			ModelCatalogID string         `json:"model_catalog_id"`
			Priority       int            `json:"priority"`
			Weight         int            `json:"weight"`
			OverrideParams map[string]any `json:"override_params"`
			Enabled        *bool          `json:"enabled"`
		} `json:"bindings"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxAPIBodyBytes)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
		return
	}
	code := strings.TrimSpace(r.PathValue("code"))
	if code == "" {
		code = strings.TrimSpace(body.Code)
	}
	if code == "" || strings.TrimSpace(body.Name) == "" || !isValidModality(body.Modality) {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "code, name, and valid modality are required")
		return
	}

	now := s.now().UTC()
	bindings := make([]store.SceneBinding, 0, len(body.Bindings))
	for i, b := range body.Bindings {
		mdl, err := rs.GetModelCatalogEntry(r.Context(), b.ModelCatalogID)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "INVALID_MODEL", "bound model not found: "+b.ModelCatalogID)
			return
		}
		if !mdl.Enabled {
			writeJSONError(w, http.StatusBadRequest, "MODEL_DISABLED", "cannot bind disabled model: "+b.ModelCatalogID)
			return
		}
		if mdl.Modality != body.Modality {
			writeJSONError(w, http.StatusBadRequest, "MODALITY_MISMATCH", "model modality does not match scene modality")
			return
		}
		bid, _ := crypto.GeneratePrefixedToken("sb_", 5)
		prio := b.Priority
		if prio <= 0 {
			prio = i + 1
		}
		weight := b.Weight
		if weight <= 0 {
			weight = 100
		}
		en := true
		if b.Enabled != nil {
			en = *b.Enabled
		}
		bindings = append(bindings, store.SceneBinding{
			ID:             bid,
			SceneCode:      code,
			ModelCatalogID: b.ModelCatalogID,
			Priority:       prio,
			Weight:         weight,
			OverrideParams: nonNilMap(b.OverrideParams),
			Enabled:        en,
			CreatedAt:      now,
		})
	}

	timeoutMs := body.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = 30000
	}
	allowThinking := true
	if body.AllowThinkingOverride != nil {
		allowThinking = *body.AllowThinkingOverride
	}
	fo429 := true
	if body.FailoverOn429 != nil {
		fo429 = *body.FailoverOn429
	}
	fo5xx := true
	if body.FailoverOn5xx != nil {
		fo5xx = *body.FailoverOn5xx
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	allowedLevels := body.AllowedThinkingLevels
	if len(allowedLevels) == 0 {
		allowedLevels = []string{"none", "low", "medium", "high"}
	}

	sc := store.Scene{
		Code:                  code,
		Name:                  strings.TrimSpace(body.Name),
		Description:           strings.TrimSpace(body.Description),
		Modality:              body.Modality,
		DefaultParams:         nonNilMap(body.DefaultParams),
		AllowThinkingOverride: allowThinking,
		AllowedThinkingLevels: allowedLevels,
		TimeoutMs:             timeoutMs,
		FailoverOn429:         fo429,
		FailoverOn5xx:         fo5xx,
		Enabled:               enabled,
		Bindings:              bindings,
		UpdatedAt:             now,
	}
	if err := rs.UpsertScene(r.Context(), sc); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "SAVE_FAILED", "failed to save scene")
		return
	}
	s.appendAudit(r.Context(), p, "scene.upsert", "scene", sc.Code, "updated scene "+sc.Code, nil)
	writeJSON(w, http.StatusOK, sc)
}

// handleCatalogScenes exposes ONLY safe semantic scene metadata to tenant apps.
// Upstream keys, provider URLs, model catalog IDs, and pricing are strictly omitted.
func (s *Server) handleCatalogScenes(w http.ResponseWriter, r *http.Request) {
	tenantID := strings.TrimSpace(r.Header.Get("X-Tenant-ID"))
	rawKey := extractBearer(r.Header.Get("Authorization"))
	if tenantID == "" || rawKey == "" {
		writeJSONError(w, http.StatusUnauthorized, "MISSING_CREDENTIALS", "X-Tenant-ID and Authorization Bearer token are required")
		return
	}
	if _, err := s.tenants.AuthenticateGatewayKey(r.Context(), tenantID, rawKey); err != nil {
		writeJSONError(w, http.StatusUnauthorized, "INVALID_GATEWAY_KEY", "invalid tenant gateway credentials")
		return
	}
	rs, ok := s.registryStore()
	if !ok {
		writeJSONError(w, http.StatusNotImplemented, "NOT_SUPPORTED", "registry store not configured")
		return
	}
	scenes, err := rs.ListScenes(r.Context(), r.URL.Query().Get("modality"), true)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "LIST_FAILED", "failed to list scenes")
		return
	}
	type safeScene struct {
		Code                  string         `json:"code"`
		Name                  string         `json:"name"`
		Description           string         `json:"description,omitempty"`
		Modality              string         `json:"modality"`
		DefaultParams         map[string]any `json:"default_params"`
		AllowThinkingOverride bool           `json:"allow_thinking_override"`
		AllowedThinkingLevels []string       `json:"allowed_thinking_levels"`
	}
	out := make([]safeScene, 0, len(scenes))
	for _, sc := range scenes {
		out = append(out, safeScene{
			Code:                  sc.Code,
			Name:                  sc.Name,
			Description:           sc.Description,
			Modality:              sc.Modality,
			DefaultParams:         sc.DefaultParams,
			AllowThinkingOverride: sc.AllowThinkingOverride,
			AllowedThinkingLevels: sc.AllowedThinkingLevels,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"scenes": out})
}

func toRegistryAccount(acc store.ProviderAccount) modelregistry.ProviderAccount {
	return modelregistry.ProviderAccount{
		ID:            acc.ID,
		Name:          acc.Name,
		Vendor:        acc.Vendor,
		Protocol:      acc.Protocol,
		BaseURL:       acc.BaseURL,
		Region:        acc.Region,
		ExtraHeaders:  acc.ExtraHeaders,
		TenantOwnerID: acc.TenantOwnerID,
		Enabled:       acc.Enabled,
	}
}

func capsToMap(c modelregistry.Capabilities) map[string]any {
	b, _ := json.Marshal(c)
	out := make(map[string]any)
	_ = json.Unmarshal(b, &out)
	return out
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func isValidProtocol(p string) bool {
	switch p {
	case modelregistry.ProtocolGeminiNative,
		modelregistry.ProtocolOpenAICompat,
		modelregistry.ProtocolAnthropicNative,
		modelregistry.ProtocolOpenRouter,
		modelregistry.ProtocolCustomHTTP:
		return true
	default:
		return false
	}
}

func isValidModality(m string) bool {
	switch m {
	case modelregistry.ModalityChat,
		modelregistry.ModalityImage,
		modelregistry.ModalityVideo,
		modelregistry.ModalityAudioTTS,
		modelregistry.ModalityAudioASR,
		modelregistry.ModalityEmbedding,
		modelregistry.ModalityRerank:
		return true
	default:
		return false
	}
}

func isValidBillingUnit(u string) bool {
	switch u {
	case "token", "image", "video_second", "audio_second", "audio_char", "request":
		return true
	default:
		return false
	}
}
