package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

type versionKey struct{ tenantID, packID, version string }
type tenantPackKey struct{ tenantID, packID string }
type bindingKey struct{ tenantID, fdeUserID, packID string }
type killSwitchKey struct{ tenantID, packID, opID string }
type draftKey struct{ tenantID, draftID string }

// MemoryStore is a concurrency-safe in-memory implementation of all seven BizPack v0.2 stores.
type MemoryStore struct {
	mu              sync.RWMutex
	versions        map[versionKey]PackVersionRecord
	slots           map[tenantPackKey]TenantPackSlot
	envConfigs      map[tenantPackKey]ProdEnvConfig
	packEnvConfigs  map[packEnvKey]PackEnvConfig
	packEnvReleases map[packEnvKey]PackEnvRelease
	releaseRequests  map[string]ReleaseRequest
	releaseAudits    []ReleaseAuditEvent
	capabilityGrants map[string]CapabilityGrant
	oauthStates      map[string]OAuthStateRecord
	oauthBindings    map[bindingKey]EmployeeOAuthBinding
	killSwitches     map[killSwitchKey]KillSwitchRule
	confirmTokens    map[string]engine.ConfirmRecord
	drafts           map[draftKey]SessionDraftRecord
	approvalPlans    map[approvalKey]ApprovalPlan
	approvalJTIs     map[approvalJTIKey]struct{}
	audits           []BizAuditRecord
	auditIDs         map[string]struct{}
}

// NewMemoryStore constructs an initialized concurrency-safe MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		versions:         make(map[versionKey]PackVersionRecord),
		slots:            make(map[tenantPackKey]TenantPackSlot),
		envConfigs:       make(map[tenantPackKey]ProdEnvConfig),
		packEnvConfigs:   make(map[packEnvKey]PackEnvConfig),
		packEnvReleases:  make(map[packEnvKey]PackEnvRelease),
		releaseRequests:  make(map[string]ReleaseRequest),
		capabilityGrants: make(map[string]CapabilityGrant),
		oauthStates:      make(map[string]OAuthStateRecord),
		oauthBindings:    make(map[bindingKey]EmployeeOAuthBinding),
		killSwitches:     make(map[killSwitchKey]KillSwitchRule),
		confirmTokens:    make(map[string]engine.ConfirmRecord),
		drafts:           make(map[draftKey]SessionDraftRecord),
		approvalPlans:    make(map[approvalKey]ApprovalPlan),
		approvalJTIs:     make(map[approvalJTIKey]struct{}),
		auditIDs:         make(map[string]struct{}),
	}
}

// NewMemoryStores returns a Stores bundle backed by one shared MemoryStore.
func NewMemoryStores() *Stores {
	m := NewMemoryStore()
	return &Stores{Packs: m, EnvConfigs: m, MultiEnv: m, ReleaseApprovals: m, CapabilityGrants: m, OAuth: m, KillSwitches: m, Confirm: m, Drafts: m, Approvals: m, Audits: m}
}

var (
	_ PackStore            = (*MemoryStore)(nil)
	_ EnvConfigStore       = (*MemoryStore)(nil)
	_ MultiEnvStore        = (*MemoryStore)(nil)
	_ ReleaseApprovalStore = (*MemoryStore)(nil)
	_ CapabilityGrantStore = (*MemoryStore)(nil)
	_ OAuthStore           = (*MemoryStore)(nil)
	_ KillSwitchStore      = (*MemoryStore)(nil)
	_ ConfirmTokenStore    = (*MemoryStore)(nil)
	_ DraftStore           = (*MemoryStore)(nil)
	_ AuditStore           = (*MemoryStore)(nil)
)

// --- PackStore ---

func (m *MemoryStore) PutVersion(_ context.Context, rec PackVersionRecord) error {
	if anyBlank(rec.TenantID, rec.PackID, rec.Version) {
		return fmt.Errorf("%w: tenant_id, pack_id, and version are required", ErrInvalidInput)
	}
	rec.UploadedAt = nowOrUTC(rec.UploadedAt)
	cp, err := clonePackVersion(rec)
	if err != nil {
		return err
	}
	key := versionKey{rec.TenantID, rec.PackID, rec.Version}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.versions[key]; exists {
		return fmt.Errorf("%w: %s/%s@%s", ErrVersionImmutable, rec.TenantID, rec.PackID, rec.Version)
	}
	m.versions[key] = cp
	return nil
}

func (m *MemoryStore) GetVersion(_ context.Context, tenantID, packID, version string) (*PackVersionRecord, error) {
	m.mu.RLock()
	rec, ok := m.versions[versionKey{tenantID, packID, version}]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	cp, err := clonePackVersion(rec)
	return &cp, err
}

func (m *MemoryStore) ListVersions(_ context.Context, tenantID, packID string) ([]PackVersionRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PackVersionRecord, 0)
	for _, rec := range m.versions {
		if rec.TenantID != tenantID || (packID != "" && rec.PackID != packID) {
			continue
		}
		cp, err := clonePackVersion(rec)
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UploadedAt.Equal(out[j].UploadedAt) {
			return out[i].UploadedAt.After(out[j].UploadedAt)
		}
		return out[i].Version > out[j].Version
	})
	return out, nil
}

func (m *MemoryStore) GetSlot(_ context.Context, tenantID, packID string) (*TenantPackSlot, error) {
	m.mu.RLock()
	slot, ok := m.slots[tenantPackKey{tenantID, packID}]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	return clonePtr(slot)
}

func (m *MemoryStore) ListSlots(_ context.Context, tenantID string) ([]TenantPackSlot, error) {
	m.mu.RLock()
	out, err := collectCloned(m.slots, func(s TenantPackSlot) bool { return s.TenantID == tenantID })
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].PackID < out[j].PackID })
	return out, err
}

func (m *MemoryStore) SaveSlot(_ context.Context, slot TenantPackSlot) error {
	if anyBlank(slot.TenantID, slot.PackID) {
		return fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	slot.UpdatedAt = nowOrUTC(slot.UpdatedAt)
	if slot.CandidateTesters == nil {
		slot.CandidateTesters = []string{}
	}
	cp, err := jsonClone(slot)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.slots[tenantPackKey{slot.TenantID, slot.PackID}] = cp
	m.mu.Unlock()
	return nil
}

// --- EnvConfigStore ---

func (m *MemoryStore) GetEnvConfig(_ context.Context, tenantID, packID string) (*ProdEnvConfig, error) {
	m.mu.RLock()
	cfg, ok := m.envConfigs[tenantPackKey{tenantID, packID}]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	return clonePtr(cfg)
}

func (m *MemoryStore) SaveEnvConfig(_ context.Context, cfg ProdEnvConfig) error {
	if anyBlank(cfg.TenantID, cfg.PackID) {
		return fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	cfg.UpdatedAt = nowOrUTC(cfg.UpdatedAt)
	if cfg.AllowedHosts == nil {
		cfg.AllowedHosts = []string{}
	}
	if cfg.ContextDefaults == nil {
		cfg.ContextDefaults = map[string]string{}
	}
	cp, err := jsonClone(cfg)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.envConfigs[tenantPackKey{cfg.TenantID, cfg.PackID}] = cp
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) ListEnvConfigs(_ context.Context, tenantID string) ([]ProdEnvConfig, error) {
	m.mu.RLock()
	out, err := collectCloned(m.envConfigs, func(c ProdEnvConfig) bool { return c.TenantID == tenantID })
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].PackID < out[j].PackID })
	return out, err
}

// --- OAuthStore ---

func (m *MemoryStore) SaveOAuthState(_ context.Context, st OAuthStateRecord) error {
	if anyBlank(st.StateHash) {
		return fmt.Errorf("%w: state_hash is required", ErrInvalidInput)
	}
	cp, err := jsonClone(st)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.oauthStates[st.StateHash]; exists {
		return fmt.Errorf("%w: duplicate state_hash", ErrInvalidInput)
	}
	m.oauthStates[st.StateHash] = cp
	return nil
}

func (m *MemoryStore) ConsumeOAuthState(_ context.Context, stateHash string, now time.Time) (*OAuthStateRecord, error) {
	now = nowOrUTC(now)
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.oauthStates[stateHash]
	if !ok {
		return nil, ErrNotFound
	}
	if st.ConsumedAt != nil {
		return nil, ErrStateConsumed
	}
	if !now.Before(st.ExpiresAt) {
		return nil, ErrStateExpired
	}
	st.ConsumedAt = &now
	m.oauthStates[stateHash] = st
	return clonePtr(st)
}

func (m *MemoryStore) GetBinding(_ context.Context, tenantID, fdeUserID, packID string) (*EmployeeOAuthBinding, error) {
	m.mu.RLock()
	b, ok := m.oauthBindings[bindingKey{tenantID, fdeUserID, packID}]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	return clonePtr(b)
}

func (m *MemoryStore) SaveBinding(_ context.Context, b EmployeeOAuthBinding) error {
	if anyBlank(b.TenantID, b.FDEUserID, b.PackID) {
		return fmt.Errorf("%w: tenant_id, fde_user_id, and pack_id are required", ErrInvalidInput)
	}
	b.UpdatedAt = nowOrUTC(b.UpdatedAt)
	if b.Status == "" {
		b.Status = BindingStatusActive
	}
	cp, err := jsonClone(b)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.oauthBindings[bindingKey{b.TenantID, b.FDEUserID, b.PackID}] = cp
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) RevokeBinding(ctx context.Context, tenantID, fdeUserID, packID string, updatedAt time.Time) error {
	return m.MarkBindingStatus(ctx, tenantID, fdeUserID, packID, BindingStatusRevoked, updatedAt)
}

func (m *MemoryStore) MarkBindingStatus(_ context.Context, tenantID, fdeUserID, packID, status string, updatedAt time.Time) error {
	key := bindingKey{tenantID, fdeUserID, packID}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.oauthBindings[key]
	if !ok {
		return ErrNotFound
	}
	b.Status, b.UpdatedAt = status, nowOrUTC(updatedAt)
	if status == BindingStatusRevoked {
		b.AccessTokenEnv, b.RefreshTokenEnv = nil, nil
	}
	m.oauthBindings[key] = b
	return nil
}

func (m *MemoryStore) ListBindingsByUser(_ context.Context, tenantID, fdeUserID string) ([]EmployeeOAuthBinding, error) {
	m.mu.RLock()
	out, err := collectCloned(m.oauthBindings, func(b EmployeeOAuthBinding) bool {
		return b.TenantID == tenantID && b.FDEUserID == fdeUserID
	})
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].PackID < out[j].PackID })
	return out, err
}

// --- KillSwitchStore & ConfirmTokenStore ---

func (m *MemoryStore) UpsertRule(_ context.Context, rule KillSwitchRule) error {
	if anyBlank(rule.TenantID, rule.PackID) {
		return fmt.Errorf("%w: tenant_id and pack_id are required", ErrInvalidInput)
	}
	if rule.Mode != engine.KillSwitchReadOnly && rule.Mode != engine.KillSwitchDisabled {
		return fmt.Errorf("%w: invalid kill switch mode %q", ErrInvalidInput, rule.Mode)
	}
	if rule.Source == "" {
		rule.Source = KillSwitchSourceManual
	}
	rule.UpdatedAt = nowOrUTC(rule.UpdatedAt)
	m.mu.Lock()
	m.killSwitches[killSwitchKey{rule.TenantID, rule.PackID, rule.OpID}] = rule
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) DeleteRule(_ context.Context, tenantID, packID, opID string) error {
	key := killSwitchKey{tenantID, packID, opID}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.killSwitches[key]; !ok {
		return ErrNotFound
	}
	delete(m.killSwitches, key)
	return nil
}

func (m *MemoryStore) ListRules(_ context.Context, tenantID, packID string) ([]KillSwitchRule, error) {
	m.mu.RLock()
	out := make([]KillSwitchRule, 0)
	for _, rule := range m.killSwitches {
		if rule.TenantID == tenantID && (packID == "" || rule.PackID == packID) {
			out = append(out, rule)
		}
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].PackID != out[j].PackID {
			return out[i].PackID < out[j].PackID
		}
		return out[i].OpID < out[j].OpID
	})
	return out, nil
}

func (m *MemoryStore) SavePending(_ context.Context, rec engine.ConfirmRecord) error {
	if anyBlank(rec.TokenID) {
		return errors.New("bizruntime: confirm token_id must not be empty")
	}
	cp, err := jsonClone(rec)
	if err != nil {
		return err
	}
	cp.Status = engine.ConfirmStatusPending
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.confirmTokens[rec.TokenID]; exists {
		return fmt.Errorf("bizruntime: confirm token %q already exists", rec.TokenID)
	}
	m.confirmTokens[rec.TokenID] = cp
	return nil
}

func (m *MemoryStore) ClaimForExecution(_ context.Context, tokenID string) (engine.ConfirmRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.confirmTokens[tokenID]
	if !ok {
		return engine.ConfirmRecord{}, fmt.Errorf("%w: confirm token %q", ErrNotFound, tokenID)
	}
	if rec.Status != engine.ConfirmStatusPending {
		return engine.ConfirmRecord{}, fmt.Errorf("bizruntime: confirm token %q already claimed (status=%s)", tokenID, rec.Status)
	}
	rec.Status = engine.ConfirmStatusExecuting
	m.confirmTokens[tokenID] = rec
	return jsonClone(rec)
}

func (m *MemoryStore) MarkFinished(_ context.Context, tokenID string, status engine.DraftStatus) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.confirmTokens[tokenID]
	if !ok {
		return fmt.Errorf("%w: confirm token %q", ErrNotFound, tokenID)
	}
	rec.Status, rec.FinalDraftStatus = engine.ConfirmStatusFinished, status
	m.confirmTokens[tokenID] = rec
	return nil
}

// --- DraftStore & AuditStore ---

func (m *MemoryStore) GetDraft(_ context.Context, tenantID, draftID string) (*SessionDraftRecord, error) {
	m.mu.RLock()
	rec, ok := m.drafts[draftKey{tenantID, draftID}]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	return clonePtr(rec)
}

func (m *MemoryStore) SaveDraft(_ context.Context, rec SessionDraftRecord, expectedRevision int64) error {
	if anyBlank(rec.TenantID, rec.DraftID) {
		return fmt.Errorf("%w: tenant_id and draft_id are required", ErrInvalidInput)
	}
	rec.UpdatedAt = nowOrUTC(rec.UpdatedAt)
	if rec.Revision <= 0 {
		rec.Revision = 1
	}
	cp, err := jsonClone(rec)
	if err != nil {
		return err
	}
	key := draftKey{rec.TenantID, rec.DraftID}
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, exists := m.drafts[key]
	if expectedRevision == 0 {
		if exists {
			return ErrDraftRevisionConflict
		}
		m.drafts[key] = cp
		return nil
	}
	if !exists {
		return ErrNotFound
	}
	if existing.Revision != expectedRevision {
		return ErrDraftRevisionConflict
	}
	m.drafts[key] = cp
	return nil
}

func (m *MemoryStore) AppendAudit(_ context.Context, rec BizAuditRecord) error {
	if anyBlank(rec.TenantID) {
		return fmt.Errorf("%w: tenant_id is required for audit", ErrInvalidInput)
	}
	if strings.TrimSpace(rec.AuditID) == "" {
		rec.AuditID = NewAuditID()
	}
	rec.CreatedAt = nowOrUTC(rec.CreatedAt)
	cp, err := jsonClone(rec)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.auditIDs[cp.AuditID]; dup {
		return fmt.Errorf("%w: duplicate audit_id %q", ErrInvalidInput, cp.AuditID)
	}
	m.auditIDs[cp.AuditID] = struct{}{}
	m.audits = append(m.audits, cp)
	return nil
}

func (m *MemoryStore) QueryAudits(_ context.Context, q AuditQuery) ([]BizAuditRecord, int, error) {
	m.mu.RLock()
	matched := make([]BizAuditRecord, 0)
	for _, ev := range m.audits {
		if !matchesAuditQuery(ev, q) {
			continue
		}
		cp, err := jsonClone(ev)
		if err != nil {
			m.mu.RUnlock()
			return nil, 0, err
		}
		matched = append(matched, cp)
	}
	m.mu.RUnlock()
	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].AuditID > matched[j].AuditID
	})
	total := len(matched)
	limit, offset := normalizeAuditPage(q.Limit, q.Offset)
	if offset >= total {
		return []BizAuditRecord{}, total, nil
	}
	return matched[offset:min(offset+limit, total)], total, nil
}
