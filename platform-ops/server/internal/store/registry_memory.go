package store

import (
	"context"
	"sort"
	"time"
)

var _ CatalogRegistryStore = (*InMemoryStore)(nil)

func (s *InMemoryStore) ensureRegistryMapsLocked() {
	if s.providerAccounts == nil {
		s.providerAccounts = make(map[string]ProviderAccount)
	}
	if s.modelCatalog == nil {
		s.modelCatalog = make(map[string]ModelCatalogEntry)
	}
	if s.fxRates == nil {
		now := time.Now().UTC()
		s.fxRates = map[string]FxRate{
			"CNY": {Currency: "CNY", RateToCNY: 1.0, Source: "system", UpdatedAt: now},
			"USD": {Currency: "USD", RateToCNY: 7.20, Source: "default", UpdatedAt: now},
			"EUR": {Currency: "EUR", RateToCNY: 7.80, Source: "default", UpdatedAt: now},
		}
	}
	if s.pricingVersions == nil {
		s.pricingVersions = make(map[string][]ModelPricingVersion)
	}
	if s.scenes == nil {
		s.scenes = make(map[string]Scene)
	}
}

func (s *InMemoryStore) UpsertProviderAccount(_ context.Context, acc ProviderAccount) error {
	if acc.ID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureRegistryMapsLocked()
	s.providerAccounts[acc.ID] = acc
	return nil
}

func (s *InMemoryStore) GetProviderAccount(_ context.Context, id string) (ProviderAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.providerAccounts == nil {
		return ProviderAccount{}, ErrNotFound
	}
	acc, ok := s.providerAccounts[id]
	if !ok {
		return ProviderAccount{}, ErrNotFound
	}
	return acc, nil
}

func (s *InMemoryStore) DeleteProviderAccount(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.providerAccounts == nil {
		return ErrNotFound
	}
	if _, ok := s.providerAccounts[id]; !ok {
		return ErrNotFound
	}
	delete(s.providerAccounts, id)
	for mid, m := range s.modelCatalog {
		if m.ProviderAccountID == id {
			delete(s.modelCatalog, mid)
		}
	}
	return nil
}

func (s *InMemoryStore) ListProviderAccounts(_ context.Context) ([]ProviderAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ProviderAccount, 0, len(s.providerAccounts))
	for _, acc := range s.providerAccounts {
		out = append(out, acc)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *InMemoryStore) UpsertModelCatalogEntry(_ context.Context, entry ModelCatalogEntry) error {
	if entry.ID == "" || entry.ProviderAccountID == "" || entry.RemoteModelID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureRegistryMapsLocked()
	s.modelCatalog[entry.ID] = entry
	return nil
}

func (s *InMemoryStore) GetModelCatalogEntry(_ context.Context, id string) (ModelCatalogEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.modelCatalog == nil {
		return ModelCatalogEntry{}, ErrNotFound
	}
	m, ok := s.modelCatalog[id]
	if !ok {
		return ModelCatalogEntry{}, ErrNotFound
	}
	return m, nil
}

func (s *InMemoryStore) GetModelCatalogByRemoteID(_ context.Context, accountID, remoteModelID string) (ModelCatalogEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, m := range s.modelCatalog {
		if m.ProviderAccountID == accountID && m.RemoteModelID == remoteModelID {
			return m, nil
		}
	}
	return ModelCatalogEntry{}, ErrNotFound
}

func (s *InMemoryStore) ListModelCatalog(_ context.Context, accountID, modality, syncStatus string, enabledOnly bool) ([]ModelCatalogEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ModelCatalogEntry, 0, len(s.modelCatalog))
	for _, m := range s.modelCatalog {
		if accountID != "" && m.ProviderAccountID != accountID {
			continue
		}
		if modality != "" && m.Modality != modality {
			continue
		}
		if syncStatus != "" && m.SyncStatus != syncStatus {
			continue
		}
		if enabledOnly && !m.Enabled {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Modality != out[j].Modality {
			return out[i].Modality < out[j].Modality
		}
		return out[i].RemoteModelID < out[j].RemoteModelID
	})
	return out, nil
}

func (s *InMemoryStore) UpsertFxRate(_ context.Context, rate FxRate) error {
	if rate.Currency == "" || rate.RateToCNY <= 0 {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureRegistryMapsLocked()
	s.fxRates[rate.Currency] = rate
	return nil
}

func (s *InMemoryStore) ListFxRates(_ context.Context) ([]FxRate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureRegistryMapsLocked()
	out := make([]FxRate, 0, len(s.fxRates))
	for _, r := range s.fxRates {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Currency < out[j].Currency })
	return out, nil
}

func (s *InMemoryStore) CreatePricingVersion(_ context.Context, pv ModelPricingVersion) error {
	if pv.ID == "" || pv.ModelCatalogID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureRegistryMapsLocked()
	existing := s.pricingVersions[pv.ModelCatalogID]
	nextVer := len(existing) + 1
	if pv.Version <= 0 {
		pv.Version = nextVer
	}
	if pv.EffectiveFrom.IsZero() {
		pv.EffectiveFrom = time.Now().UTC()
	}
	// Close out previous open-ended version to preserve strict immutability.
	for i := range existing {
		if existing[i].EffectiveTo == nil {
			end := pv.EffectiveFrom.UTC()
			existing[i].EffectiveTo = &end
		}
	}
	s.pricingVersions[pv.ModelCatalogID] = append(existing, pv)
	return nil
}

func (s *InMemoryStore) ListPricingVersions(_ context.Context, modelCatalogID string) ([]ModelPricingVersion, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.pricingVersions[modelCatalogID]
	out := make([]ModelPricingVersion, len(src))
	copy(out, src)
	sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
	return out, nil
}

func (s *InMemoryStore) UpsertScene(_ context.Context, sc Scene) error {
	if sc.Code == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureRegistryMapsLocked()
	bindings := append([]SceneBinding(nil), sc.Bindings...)
	sort.Slice(bindings, func(i, j int) bool {
		if bindings[i].Priority != bindings[j].Priority {
			return bindings[i].Priority < bindings[j].Priority
		}
		return bindings[i].ID < bindings[j].ID
	})
	sc.Bindings = bindings
	s.scenes[sc.Code] = sc
	return nil
}

func (s *InMemoryStore) GetScene(_ context.Context, code string) (Scene, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sc, ok := s.scenes[code]
	if !ok {
		return Scene{}, ErrNotFound
	}
	return sc, nil
}

func (s *InMemoryStore) ListScenes(_ context.Context, modality string, enabledOnly bool) ([]Scene, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Scene, 0, len(s.scenes))
	for _, sc := range s.scenes {
		if modality != "" && sc.Modality != modality {
			continue
		}
		if enabledOnly && !sc.Enabled {
			continue
		}
		out = append(out, sc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}
