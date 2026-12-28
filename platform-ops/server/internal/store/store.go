package store

import (
	"context"
	"sort"
	"sync"
	"time"
)

// ProviderHealthEvent records an upstream LLM call outcome for provider health tracking.
type ProviderHealthEvent struct {
	ProviderID   string
	Success      bool
	StatusCode   int
	LatencyMs    int64
	FailoverOut  bool
	ErrorMessage string
	At           time.Time
}

// Store defines the persistence contract for the Vendor Control Plane & Model Gateway.
type Store interface {
	// Tenants
	CreateTenant(ctx context.Context, t Tenant) error
	GetTenant(ctx context.Context, id string) (Tenant, error)
	UpdateTenant(ctx context.Context, t Tenant) error
	ListTenants(ctx context.Context) ([]Tenant, error)

	// Tenant Admin Invites
	CreateAdminInvite(ctx context.Context, inv TenantAdminInvite) error
	ListAdminInvites(ctx context.Context, tenantID string) ([]TenantAdminInvite, error)

	// LLM Providers
	UpsertProvider(ctx context.Context, p LLMProvider) error
	GetProvider(ctx context.Context, id string) (LLMProvider, error)
	ListProviders(ctx context.Context) ([]LLMProvider, error)

	// Provider Health
	RecordProviderHealth(ctx context.Context, ev ProviderHealthEvent) error
	ListProviderHealth(ctx context.Context) ([]ProviderHealth, error)

	// Routing Policies
	UpsertRoutingPolicy(ctx context.Context, rp RoutingPolicy) error
	GetRoutingPolicyByTier(ctx context.Context, tier string) (RoutingPolicy, error)
	ListRoutingPolicies(ctx context.Context) ([]RoutingPolicy, error)

	// Usage Metering (aggregated tokens & USD only, zero raw prompts)
	AppendUsageRecord(ctx context.Context, rec UsageRecord) error
	ListUsageRecords(ctx context.Context, tenantID string) ([]UsageRecord, error)
	AggregateTenantUsage(ctx context.Context, tenantID string, dayStart, dayEnd, monthStart, monthEnd time.Time) (dailyTokens int64, dailyCost float64, monthlyTokens int64, monthlyCost float64, totalReqs int64, failoverReqs int64, err error)

	// Official Pack Releases & Tenant Entitlements
	PublishPackRelease(ctx context.Context, rel OfficialPackRelease) error
	ListPackReleases(ctx context.Context) ([]OfficialPackRelease, error)
	UpsertTenantEntitlement(ctx context.Context, ent TenantPackEntitlement) error
	ListTenantEntitlements(ctx context.Context, tenantID string) ([]TenantPackEntitlement, error)

	// Append-only Vendor Audit Log
	AppendAuditLog(ctx context.Context, entry VendorAuditLog) error
	ListAuditLogs(ctx context.Context, limit int) ([]VendorAuditLog, error)
}

// VendorAuthStore abstracts persistence for FDE Ops vendor operators and rotating sessions.
type VendorAuthStore interface {
	CreateOperator(ctx context.Context, op VendorOperator) error
	GetOperator(ctx context.Context, operatorID string) (VendorOperator, error)
	GetOperatorByUsername(ctx context.Context, username string) (VendorOperator, error)
	ListOperators(ctx context.Context) ([]VendorOperator, error)
	UpdateOperator(ctx context.Context, op VendorOperator) error

	CreateVendorSession(ctx context.Context, s VendorSession) error
	GetVendorSession(ctx context.Context, sessionID string) (VendorSession, error)
	GetVendorSessionByRefreshHash(ctx context.Context, hash string) (VendorSession, error)
	UpdateVendorSession(ctx context.Context, s VendorSession) error
	RevokeVendorSessionFamily(ctx context.Context, familyID string, now time.Time) error
	RevokeAllVendorSessions(ctx context.Context, operatorID string, now time.Time) error
}

// RegistrationStore abstracts persistence for enterprise registration & review records.
type RegistrationStore interface {
	CreateRegistration(ctx context.Context, reg EnterpriseRegistration) error
	GetRegistration(ctx context.Context, regID string) (EnterpriseRegistration, error)
	ListRegistrations(ctx context.Context, status string) ([]EnterpriseRegistration, error)
	UpdateRegistration(ctx context.Context, reg EnterpriseRegistration) error
}

type healthAccumulator struct {
	totalRequests     int64
	successCount      int64
	failureCount      int64
	rateLimit429Count int64
	server5xxCount    int64
	failoverCount     int64
	totalLatencyMs    int64
	consecutiveFails  int
	lastError         string
	lastErrorAt       *time.Time
	lastSuccessAt     *time.Time
}

// InMemoryStore is a concurrency-safe in-memory implementation of Store and VendorAuthStore.
type InMemoryStore struct {
	mu             sync.RWMutex
	tenants        map[string]Tenant
	invites        map[string][]TenantAdminInvite
	providers      map[string]LLMProvider
	health         map[string]*healthAccumulator
	policies       map[string]RoutingPolicy // keyed by tier
	usage          []UsageRecord
	packs          map[string]OfficialPackRelease            // keyed by packID + "@" + version
	entitlements   map[string]map[string]TenantPackEntitlement // tenantID -> packID -> entitlement
	auditLogs        []VendorAuditLog
	operators        map[string]VendorOperator
	vendorSessions   map[string]VendorSession
	registrations    map[string]EnterpriseRegistration
	providerAccounts map[string]ProviderAccount
	modelCatalog     map[string]ModelCatalogEntry
	fxRates          map[string]FxRate
	pricingVersions  map[string][]ModelPricingVersion
	scenes           map[string]Scene
}

// NewInMemoryStore initializes an empty thread-safe InMemoryStore with default routing policies.
func NewInMemoryStore() *InMemoryStore {
	now := time.Now().UTC()
	return &InMemoryStore{
		tenants:   make(map[string]Tenant),
		invites:   make(map[string][]TenantAdminInvite),
		providers: make(map[string]LLMProvider),
		health:    make(map[string]*healthAccumulator),
		policies: map[string]RoutingPolicy{
			TierStrong: {
				ID:            "policy-strong",
				Tier:          TierStrong,
				ProviderOrder: []string{},
				TimeoutMs:     30000,
				FailoverOn429: true,
				FailoverOn5xx: true,
				UpdatedAt:     now,
			},
			TierFast: {
				ID:            "policy-fast",
				Tier:          TierFast,
				ProviderOrder: []string{},
				TimeoutMs:     15000,
				FailoverOn429: true,
				FailoverOn5xx: true,
				UpdatedAt:     now,
			},
			TierPrivate: {
				ID:            "policy-private",
				Tier:          TierPrivate,
				ProviderOrder: []string{},
				TimeoutMs:     30000,
				FailoverOn429: true,
				FailoverOn5xx: true,
				UpdatedAt:     now,
			},
		},
		usage:          make([]UsageRecord, 0),
		packs:          make(map[string]OfficialPackRelease),
		entitlements:   make(map[string]map[string]TenantPackEntitlement),
		auditLogs:      make([]VendorAuditLog, 0),
		operators:      make(map[string]VendorOperator),
		vendorSessions: make(map[string]VendorSession),
		registrations:  make(map[string]EnterpriseRegistration),
	}
}

func (s *InMemoryStore) CreateTenant(_ context.Context, t Tenant) error {
	if t.ID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.tenants[t.ID]; exists {
		return ErrAlreadyExists
	}
	s.tenants[t.ID] = t
	return nil
}

func (s *InMemoryStore) GetTenant(_ context.Context, id string) (Tenant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tenants[id]
	if !ok {
		return Tenant{}, ErrNotFound
	}
	return t, nil
}

func (s *InMemoryStore) UpdateTenant(_ context.Context, t Tenant) error {
	if t.ID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.tenants[t.ID]; !exists {
		return ErrNotFound
	}
	s.tenants[t.ID] = t
	return nil
}

func (s *InMemoryStore) ListTenants(_ context.Context) ([]Tenant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Tenant, 0, len(s.tenants))
	for _, t := range s.tenants {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

func (s *InMemoryStore) CreateAdminInvite(_ context.Context, inv TenantAdminInvite) error {
	if inv.InviteID == "" || inv.TenantID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tenants[inv.TenantID]; !ok {
		return ErrNotFound
	}
	s.invites[inv.TenantID] = append(s.invites[inv.TenantID], inv)
	return nil
}

func (s *InMemoryStore) ListAdminInvites(_ context.Context, tenantID string) ([]TenantAdminInvite, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := s.invites[tenantID]
	out := make([]TenantAdminInvite, len(list))
	copy(out, list)
	return out, nil
}

func (s *InMemoryStore) UpsertProvider(_ context.Context, p LLMProvider) error {
	if p.ID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.providers[p.ID] = p
	if _, exists := s.health[p.ID]; !exists {
		s.health[p.ID] = &healthAccumulator{}
	}
	return nil
}

func (s *InMemoryStore) GetProvider(_ context.Context, id string) (LLMProvider, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.providers[id]
	if !ok {
		return LLMProvider{}, ErrNotFound
	}
	return p, nil
}

func (s *InMemoryStore) ListProviders(_ context.Context) ([]LLMProvider, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]LLMProvider, 0, len(s.providers))
	for _, p := range s.providers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tier != out[j].Tier {
			return out[i].Tier < out[j].Tier
		}
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *InMemoryStore) RecordProviderHealth(_ context.Context, ev ProviderHealthEvent) error {
	if ev.ProviderID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.health[ev.ProviderID]
	if !ok {
		acc = &healthAccumulator{}
		s.health[ev.ProviderID] = acc
	}
	at := ev.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	acc.totalRequests++
	acc.totalLatencyMs += ev.LatencyMs
	if ev.FailoverOut {
		acc.failoverCount++
	}
	if ev.Success {
		acc.successCount++
		acc.consecutiveFails = 0
		tCopy := at
		acc.lastSuccessAt = &tCopy
	} else {
		acc.failureCount++
		acc.consecutiveFails++
		if ev.StatusCode == 429 {
			acc.rateLimit429Count++
		} else if ev.StatusCode >= 500 && ev.StatusCode <= 599 {
			acc.server5xxCount++
		}
		acc.lastError = ev.ErrorMessage
		tCopy := at
		acc.lastErrorAt = &tCopy
	}
	return nil
}

func (s *InMemoryStore) ListProviderHealth(_ context.Context) ([]ProviderHealth, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ProviderHealth, 0, len(s.providers))
	for _, p := range s.providers {
		acc := s.health[p.ID]
		h := ProviderHealth{
			ProviderID:    p.ID,
			Name:          p.Name,
			Vendor:        p.Vendor,
			Model:         p.Model,
			Tier:          p.Tier,
			Enabled:       p.Enabled,
			TenantOwnerID: p.TenantOwnerID,
			Status:        "healthy",
		}
		if acc != nil {
			h.TotalRequests = acc.totalRequests
			h.SuccessCount = acc.successCount
			h.FailureCount = acc.failureCount
			h.RateLimit429Count = acc.rateLimit429Count
			h.Server5xxCount = acc.server5xxCount
			h.FailoverCount = acc.failoverCount
			if acc.totalRequests > 0 {
				h.AvgLatencyMs = float64(acc.totalLatencyMs) / float64(acc.totalRequests)
			}
			h.LastError = acc.lastError
			if acc.lastErrorAt != nil {
				tCopy := *acc.lastErrorAt
				h.LastErrorAt = &tCopy
			}
			if acc.lastSuccessAt != nil {
				tCopy := *acc.lastSuccessAt
				h.LastSuccessAt = &tCopy
			}
			if acc.consecutiveFails >= 3 {
				h.Status = "down"
			} else if acc.consecutiveFails > 0 || acc.rateLimit429Count > 0 || acc.server5xxCount > 0 {
				h.Status = "degraded"
			}
		}
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tier != out[j].Tier {
			return out[i].Tier < out[j].Tier
		}
		return out[i].ProviderID < out[j].ProviderID
	})
	return out, nil
}

func (s *InMemoryStore) UpsertRoutingPolicy(_ context.Context, rp RoutingPolicy) error {
	if rp.Tier == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	orderCopy := make([]string, len(rp.ProviderOrder))
	copy(orderCopy, rp.ProviderOrder)
	rp.ProviderOrder = orderCopy
	s.policies[rp.Tier] = rp
	return nil
}

func (s *InMemoryStore) GetRoutingPolicyByTier(_ context.Context, tier string) (RoutingPolicy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rp, ok := s.policies[tier]
	if !ok {
		return RoutingPolicy{}, ErrNotFound
	}
	orderCopy := make([]string, len(rp.ProviderOrder))
	copy(orderCopy, rp.ProviderOrder)
	rp.ProviderOrder = orderCopy
	return rp, nil
}

func (s *InMemoryStore) ListRoutingPolicies(_ context.Context) ([]RoutingPolicy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RoutingPolicy, 0, len(s.policies))
	for _, rp := range s.policies {
		orderCopy := make([]string, len(rp.ProviderOrder))
		copy(orderCopy, rp.ProviderOrder)
		rp.ProviderOrder = orderCopy
		out = append(out, rp)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Tier < out[j].Tier
	})
	return out, nil
}

func (s *InMemoryStore) AppendUsageRecord(_ context.Context, rec UsageRecord) error {
	if rec.TenantID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage = append(s.usage, rec)
	return nil
}

func (s *InMemoryStore) ListUsageRecords(_ context.Context, tenantID string) ([]UsageRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]UsageRecord, 0)
	for _, r := range s.usage {
		if tenantID == "" || r.TenantID == tenantID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *InMemoryStore) AggregateTenantUsage(_ context.Context, tenantID string, dayStart, dayEnd, monthStart, monthEnd time.Time) (int64, float64, int64, float64, int64, int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var dailyTokens, monthlyTokens, totalReqs, failoverReqs int64
	var dailyCost, monthlyCost float64
	for _, r := range s.usage {
		if r.TenantID != tenantID {
			continue
		}
		if !r.CreatedAt.Before(monthStart) && r.CreatedAt.Before(monthEnd) {
			monthlyTokens += r.TotalTokens
			monthlyCost += r.CostUSD
			totalReqs++
			if r.FailoverUsed {
				failoverReqs++
			}
		}
		if !r.CreatedAt.Before(dayStart) && r.CreatedAt.Before(dayEnd) {
			dailyTokens += r.TotalTokens
			dailyCost += r.CostUSD
		}
	}
	return dailyTokens, dailyCost, monthlyTokens, monthlyCost, totalReqs, failoverReqs, nil
}

func (s *InMemoryStore) PublishPackRelease(_ context.Context, rel OfficialPackRelease) error {
	if rel.PackID == "" || rel.Version == "" {
		return ErrInvalidInput
	}
	key := rel.PackID + "@" + rel.Version
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.packs[key]; exists {
		return ErrAlreadyExists
	}
	s.packs[key] = rel
	return nil
}

func (s *InMemoryStore) ListPackReleases(_ context.Context) ([]OfficialPackRelease, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]OfficialPackRelease, 0, len(s.packs))
	for _, p := range s.packs {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PackID != out[j].PackID {
			return out[i].PackID < out[j].PackID
		}
		return out[i].Version < out[j].Version
	})
	return out, nil
}

func (s *InMemoryStore) UpsertTenantEntitlement(_ context.Context, ent TenantPackEntitlement) error {
	if ent.TenantID == "" || ent.PackID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tenants[ent.TenantID]; !ok {
		return ErrNotFound
	}
	perTenant, ok := s.entitlements[ent.TenantID]
	if !ok {
		perTenant = make(map[string]TenantPackEntitlement)
		s.entitlements[ent.TenantID] = perTenant
	}
	perTenant[ent.PackID] = ent
	return nil
}

func (s *InMemoryStore) ListTenantEntitlements(_ context.Context, tenantID string) ([]TenantPackEntitlement, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	perTenant := s.entitlements[tenantID]
	out := make([]TenantPackEntitlement, 0, len(perTenant))
	for _, ent := range perTenant {
		out = append(out, ent)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].PackID < out[j].PackID
	})
	return out, nil
}

func (s *InMemoryStore) AppendAuditLog(_ context.Context, entry VendorAuditLog) error {
	if entry.ID == "" || entry.Action == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry.Metadata != nil {
		metaCopy := make(map[string]string, len(entry.Metadata))
		for k, v := range entry.Metadata {
			metaCopy[k] = v
		}
		entry.Metadata = metaCopy
	}
	s.auditLogs = append(s.auditLogs, entry)
	return nil
}

func (s *InMemoryStore) ListAuditLogs(_ context.Context, limit int) ([]VendorAuditLog, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := len(s.auditLogs)
	if limit <= 0 || limit > n {
		limit = n
	}
	// Return newest first for operator inspection.
	out := make([]VendorAuditLog, 0, limit)
	for i := n - 1; i >= n-limit; i-- {
		entry := s.auditLogs[i]
		if entry.Metadata != nil {
			metaCopy := make(map[string]string, len(entry.Metadata))
			for k, v := range entry.Metadata {
				metaCopy[k] = v
			}
			entry.Metadata = metaCopy
		}
		out = append(out, entry)
	}
	return out, nil
}

// --- VendorAuthStore (InMemoryStore) ---

func (s *InMemoryStore) CreateOperator(_ context.Context, op VendorOperator) error {
	if op.OperatorID == "" || op.Username == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.operators {
		if existing.Username == op.Username {
			return ErrAlreadyExists
		}
	}
	s.operators[op.OperatorID] = op
	return nil
}

func (s *InMemoryStore) GetOperator(_ context.Context, operatorID string) (VendorOperator, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	op, ok := s.operators[operatorID]
	if !ok {
		return VendorOperator{}, ErrNotFound
	}
	return op, nil
}

func (s *InMemoryStore) GetOperatorByUsername(_ context.Context, username string) (VendorOperator, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, op := range s.operators {
		if op.Username == username {
			return op, nil
		}
	}
	return VendorOperator{}, ErrNotFound
}

func (s *InMemoryStore) ListOperators(_ context.Context) ([]VendorOperator, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]VendorOperator, 0, len(s.operators))
	for _, op := range s.operators {
		out = append(out, op)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *InMemoryStore) UpdateOperator(_ context.Context, op VendorOperator) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.operators[op.OperatorID]; !ok {
		return ErrNotFound
	}
	s.operators[op.OperatorID] = op
	return nil
}

func (s *InMemoryStore) CreateVendorSession(_ context.Context, sess VendorSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vendorSessions[sess.SessionID] = sess
	return nil
}

func (s *InMemoryStore) GetVendorSession(_ context.Context, sessionID string) (VendorSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.vendorSessions[sessionID]
	if !ok {
		return VendorSession{}, ErrNotFound
	}
	return sess, nil
}

func (s *InMemoryStore) GetVendorSessionByRefreshHash(_ context.Context, hash string) (VendorSession, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.vendorSessions {
		if sess.RefreshTokenHash == hash {
			return sess, nil
		}
	}
	return VendorSession{}, ErrNotFound
}

func (s *InMemoryStore) UpdateVendorSession(_ context.Context, sess VendorSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.vendorSessions[sess.SessionID]; !ok {
		return ErrNotFound
	}
	s.vendorSessions[sess.SessionID] = sess
	return nil
}

func (s *InMemoryStore) RevokeVendorSessionFamily(_ context.Context, familyID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.vendorSessions {
		if sess.FamilyID == familyID && sess.RevokedAt == nil {
			t := now
			sess.RevokedAt = &t
			s.vendorSessions[id] = sess
		}
	}
	return nil
}

func (s *InMemoryStore) RevokeAllVendorSessions(_ context.Context, operatorID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.vendorSessions {
		if sess.OperatorID == operatorID && sess.RevokedAt == nil {
			t := now
			sess.RevokedAt = &t
			s.vendorSessions[id] = sess
		}
	}
	return nil
}

func (s *InMemoryStore) CreateRegistration(_ context.Context, reg EnterpriseRegistration) error {
	if reg.RegID == "" {
		return ErrInvalidInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.registrations[reg.RegID]; exists {
		return ErrAlreadyExists
	}
	s.registrations[reg.RegID] = reg
	return nil
}

func (s *InMemoryStore) GetRegistration(_ context.Context, regID string) (EnterpriseRegistration, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	reg, ok := s.registrations[regID]
	if !ok {
		return EnterpriseRegistration{}, ErrNotFound
	}
	return reg, nil
}

func (s *InMemoryStore) ListRegistrations(_ context.Context, status string) ([]EnterpriseRegistration, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]EnterpriseRegistration, 0, len(s.registrations))
	for _, reg := range s.registrations {
		if status != "" && reg.Status != status {
			continue
		}
		out = append(out, reg)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (s *InMemoryStore) UpdateRegistration(_ context.Context, reg EnterpriseRegistration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.registrations[reg.RegID]; !exists {
		return ErrNotFound
	}
	s.registrations[reg.RegID] = reg
	return nil
}
