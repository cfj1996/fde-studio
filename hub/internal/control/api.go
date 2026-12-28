package control

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/security"
)

// AdminRole restricts the Enterprise Hub Admin Console strictly to minimal platform operations roles
// (spec §3.5 & §7.2: ZERO business RBAC role table in the Hub).
type AdminRole string

const (
	RolePlatformAdmin AdminRole = "platform_admin"
	RoleOperator      AdminRole = "operator"
	RoleAuditor       AdminRole = "auditor"
	RolePackSubmitter AdminRole = "pack_submitter"
	RoleMember        AdminRole = "member"

	DefaultTenantID = "default"

	PackStatusActive     = "active"
	PackStatusInactive   = "inactive"
	PackStatusRolledBack = "rolled_back"

	maxControlBodyBytes = 4 << 20 // 4 MiB safety cap for admin payloads
)

var (
	ErrUnauthorized               = errors.New("control: admin authentication required")
	ErrForbidden                  = errors.New("control: insufficient platform role")
	ErrPackNotFound               = errors.New("control: pack not found")
	ErrPackVersionNotFound        = errors.New("control: pack version not found")
	ErrNoPreviousVersion          = errors.New("control: no previous pack version available for rollback")
	ErrConnectorNotFound          = errors.New("control: connector not found")
	ErrCipherNotConfigured        = errors.New("control: envelope cipher not configured")
	ErrInvalidRequest             = errors.New("control: invalid request")
	ErrDependencyMissing          = errors.New("control: missing compatible dependency pack")
	ErrDependencyCycle            = errors.New("control: cross-pack dependency cycle detected")
	ErrSubmissionNotFound         = errors.New("control: submission not found")
	ErrSubmissionAlreadyReviewed  = errors.New("control: submission already reviewed")
	ErrKnowledgeDocNotFound          = errors.New("control: knowledge document not found")
	ErrKnowledgeDraftNotFound        = errors.New("control: knowledge draft not found")
	ErrKnowledgeDraftAlreadyReviewed = errors.New("control: knowledge draft already reviewed")
	ErrKnowledgeDraftConflict        = errors.New("control: knowledge draft base_revision is stale")
	ErrWidgetBundleNotFound          = errors.New("control: widget bundle not found")
)

// AdminPrincipal represents an authenticated platform administrator/operator/auditor/pack_submitter.
type AdminPrincipal struct {
	UserID      string    `json:"user_id"`
	TenantID    string    `json:"tenant_id,omitempty"`
	Role        AdminRole `json:"role"`
	DisplayName string    `json:"display_name,omitempty"`
}

func normalizeTenantID(tenantID string) string {
	t := strings.TrimSpace(tenantID)
	if t == "" {
		return DefaultTenantID
	}
	return t
}

// AdminAuthenticator verifies admin credentials presented to /control/v1/* endpoints.
type AdminAuthenticator interface {
	Authenticate(r *http.Request) (*AdminPrincipal, error)
}

// StaticTokenAuthenticator authenticates platform admins via Bearer or X-Admin-Token tokens.
type StaticTokenAuthenticator struct {
	mu     sync.RWMutex
	tokens map[string]AdminPrincipal
}

// NewStaticTokenAuthenticator creates a constant-time static token authenticator.
func NewStaticTokenAuthenticator(tokens map[string]AdminPrincipal) *StaticTokenAuthenticator {
	cp := make(map[string]AdminPrincipal, len(tokens))
	for k, v := range tokens {
		if strings.TrimSpace(k) != "" && isValidAdminRole(v.Role) {
			cp[k] = v
		}
	}
	return &StaticTokenAuthenticator{tokens: cp}
}

// Authenticate extracts the admin credential from Authorization: Bearer or X-Admin-Token.
func (a *StaticTokenAuthenticator) Authenticate(r *http.Request) (*AdminPrincipal, error) {
	if r == nil {
		return nil, ErrUnauthorized
	}
	token := strings.TrimSpace(r.Header.Get("X-Admin-Token"))
	if token == "" {
		rawAuth := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(rawAuth) >= 7 && strings.EqualFold(rawAuth[:7], "Bearer ") {
			token = strings.TrimSpace(rawAuth[7:])
		}
	}
	if token == "" {
		return nil, ErrUnauthorized
	}

	a.mu.RLock()
	defer a.mu.RUnlock()
	for expected, principal := range a.tokens {
		if subtle.ConstantTimeCompare([]byte(token), []byte(expected)) == 1 {
			p := principal
			p.TenantID = normalizeTenantID(p.TenantID)
			return &p, nil
		}
	}
	return nil, ErrUnauthorized
}

func isValidAdminRole(role AdminRole) bool {
	return role == RolePlatformAdmin || role == RoleOperator || role == RoleAuditor || role == RolePackSubmitter || role == RoleMember
}

// InstalledPackRecord captures a specific retained version of an installed BusinessPack.
type InstalledPackRecord struct {
	PackID      string     `json:"pack_id"`
	Version     string     `json:"version"`
	Namespace   string     `json:"namespace"`
	Env         string     `json:"env"`
	Status      string     `json:"status"`
	InstalledBy string     `json:"installed_by"`
	InstalledAt time.Time  `json:"installed_at"`
	Pack        *pack.Pack `json:"-"`
}

// PackSummary summarizes an installed BusinessPack, its active version, and all retained versions.
type PackSummary struct {
	PackID        string    `json:"pack_id"`
	Namespace     string    `json:"namespace"`
	ActiveVersion string    `json:"active_version"`
	Versions      []string  `json:"versions"`
	Env           string    `json:"env"`
	InstalledBy   string    `json:"installed_by"`
	InstalledAt   time.Time `json:"installed_at"`
}

// PackStore manages multi-version pack retention (Version Pinning), semver dispatch,
// cross-pack dependency graph verification, and active version switching.
// It satisfies approval.PackProvider via GetPack(ctx, packID, packVersion) and
// pipeline.PackVersionResolver via ResolvePackVersion(ctx, packID, semverRange).
type PackStore interface {
	InstallPack(ctx context.Context, p *pack.Pack, installedBy string, activate bool) (*InstalledPackRecord, error)
	RollbackPack(ctx context.Context, packID, targetVersion string) (*InstalledPackRecord, error)
	GetPack(ctx context.Context, packID, packVersion string) (*pack.Pack, error)
	GetActivePack(ctx context.Context, packID string) (*pack.Pack, error)
	ListPacks(ctx context.Context) ([]PackSummary, error)
	ResolvePackVersion(ctx context.Context, packID, semverRange string) (*pack.Pack, error)
	ValidateDependencyGraph(ctx context.Context, candidate *pack.Pack) error
}

type packSlot struct {
	activeVersion string
	history       []string // ordered activation history for default rollback
	versions      map[string]*InstalledPackRecord
}

// InMemoryPackStore is a concurrency-safe PackStore supporting multi-version pinning and rollback.
type InMemoryPackStore struct {
	mu    sync.RWMutex
	packs map[string]*packSlot
	now   func() time.Time
}

// NewInMemoryPackStore constructs an empty InMemoryPackStore.
func NewInMemoryPackStore() *InMemoryPackStore {
	return &InMemoryPackStore{
		packs: make(map[string]*packSlot),
		now:   time.Now,
	}
}

func (s *InMemoryPackStore) InstallPack(_ context.Context, p *pack.Pack, installedBy string, activate bool) (*InstalledPackRecord, error) {
	if p == nil || strings.TrimSpace(p.Manifest.ID) == "" || strings.TrimSpace(p.Manifest.Version) == "" {
		return nil, fmt.Errorf("%w: pack manifest id and version are required", ErrInvalidRequest)
	}
	cloned, err := clonePack(p)
	if err != nil {
		return nil, err
	}
	env := inferPackEnv(cloned)
	now := s.now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()

	slot, exists := s.packs[cloned.Manifest.ID]
	if !exists {
		slot = &packSlot{
			versions: make(map[string]*InstalledPackRecord),
		}
		s.packs[cloned.Manifest.ID] = slot
	}

	status := PackStatusInactive
	if activate || slot.activeVersion == "" {
		if slot.activeVersion != "" && slot.activeVersion != cloned.Manifest.Version {
			if prev, ok := slot.versions[slot.activeVersion]; ok {
				prev.Status = PackStatusInactive
			}
		}
		status = PackStatusActive
		slot.activeVersion = cloned.Manifest.Version
		slot.history = appendHistoryUnique(slot.history, cloned.Manifest.Version)
	}

	rec := &InstalledPackRecord{
		PackID:      cloned.Manifest.ID,
		Version:     cloned.Manifest.Version,
		Namespace:   cloned.Manifest.Namespace,
		Env:         env,
		Status:      status,
		InstalledBy: installedBy,
		InstalledAt: now,
		Pack:        cloned,
	}
	slot.versions[cloned.Manifest.Version] = rec

	cp := *rec
	return &cp, nil
}

func (s *InMemoryPackStore) RollbackPack(_ context.Context, packID, targetVersion string) (*InstalledPackRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	slot, ok := s.packs[packID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrPackNotFound, packID)
	}

	target := strings.TrimSpace(targetVersion)
	if target == "" {
		// Pick the most recent version in history different from current activeVersion.
		for i := len(slot.history) - 1; i >= 0; i-- {
			if slot.history[i] != slot.activeVersion {
				if _, exists := slot.versions[slot.history[i]]; exists {
					target = slot.history[i]
					break
				}
			}
		}
		if target == "" {
			return nil, fmt.Errorf("%w: pack %s", ErrNoPreviousVersion, packID)
		}
	}

	targetRec, exists := slot.versions[target]
	if !exists {
		return nil, fmt.Errorf("%w: %s@%s", ErrPackVersionNotFound, packID, target)
	}

	if slot.activeVersion != "" && slot.activeVersion != target {
		if prevRec, ok := slot.versions[slot.activeVersion]; ok {
			prevRec.Status = PackStatusRolledBack
		}
	}
	targetRec.Status = PackStatusActive
	slot.activeVersion = target
	slot.history = appendHistoryUnique(slot.history, target)

	cp := *targetRec
	return &cp, nil
}

// GetPack resolves an exact pinned version (even if inactive/rolled_back) or falls back to activeVersion when packVersion == "".
func (s *InMemoryPackStore) GetPack(_ context.Context, packID, packVersion string) (*pack.Pack, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	slot, ok := s.packs[packID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrPackNotFound, packID)
	}
	ver := strings.TrimSpace(packVersion)
	if ver == "" {
		ver = slot.activeVersion
	}
	rec, ok := slot.versions[ver]
	if !ok {
		return nil, fmt.Errorf("%w: %s@%s", ErrPackVersionNotFound, packID, ver)
	}
	return clonePack(rec.Pack)
}

func (s *InMemoryPackStore) GetActivePack(ctx context.Context, packID string) (*pack.Pack, error) {
	return s.GetPack(ctx, packID, "")
}

func (s *InMemoryPackStore) ListPacks(_ context.Context) ([]PackSummary, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	ids := make([]string, 0, len(s.packs))
	for id := range s.packs {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	out := make([]PackSummary, 0, len(ids))
	for _, id := range ids {
		slot := s.packs[id]
		vers := make([]string, 0, len(slot.versions))
		for v := range slot.versions {
			vers = append(vers, v)
		}
		sort.Strings(vers)

		active := slot.versions[slot.activeVersion]
		summary := PackSummary{
			PackID:        id,
			ActiveVersion: slot.activeVersion,
			Versions:      vers,
		}
		if active != nil {
			summary.Namespace = active.Namespace
			summary.Env = active.Env
			summary.InstalledBy = active.InstalledBy
			summary.InstalledAt = active.InstalledAt
		}
		out = append(out, summary)
	}
	return out, nil
}

// ResolvePackVersion resolves the highest installed semver version of packID satisfying semverRange.
func (s *InMemoryPackStore) ResolvePackVersion(_ context.Context, packID, semverRange string) (*pack.Pack, error) {
	s.mu.RLock()
	slot, ok := s.packs[strings.TrimSpace(packID)]
	if !ok || len(slot.versions) == 0 {
		s.mu.RUnlock()
		return nil, fmt.Errorf("%w: %s", ErrPackNotFound, packID)
	}
	versions := make([]string, 0, len(slot.versions))
	for v := range slot.versions {
		versions = append(versions, v)
	}
	constraint := strings.TrimSpace(semverRange)
	if constraint == "" {
		constraint = "*"
	}
	bestVer, err := pack.SelectLatestMatchingVersion(versions, constraint)
	if err != nil {
		s.mu.RUnlock()
		return nil, fmt.Errorf("%w: %s@%s: %v", ErrPackVersionNotFound, packID, constraint, err)
	}
	rec := slot.versions[bestVer]
	s.mu.RUnlock()
	if rec == nil || rec.Pack == nil {
		return nil, fmt.Errorf("%w: %s@%s", ErrPackVersionNotFound, packID, bestVer)
	}
	return clonePack(rec.Pack)
}

// ValidateDependencyGraph verifies every pack_ref in candidate resolves to an installed compatible semver
// and that adding candidate introduces zero transitive cross-pack dependency cycles.
func (s *InMemoryPackStore) ValidateDependencyGraph(ctx context.Context, candidate *pack.Pack) error {
	return ValidatePackDependencyGraph(ctx, s, candidate)
}

// ValidatePackDependencyGraph is a store-agnostic dependency & transitive cycle verifier shared by
// InMemoryPackStore and PostgresPackStore.
func ValidatePackDependencyGraph(ctx context.Context, store PackStore, candidate *pack.Pack) error {
	if candidate == nil {
		return nil
	}
	candID := strings.TrimSpace(candidate.Manifest.ID)
	if candID == "" {
		return nil
	}

	// Build full pack dependency graph across all currently active packs, overriding candID with candidate.
	adj := make(map[string][]string)

	summaries, err := store.ListPacks(ctx)
	if err != nil {
		return err
	}
	for _, s := range summaries {
		if s.PackID == candID {
			continue
		}
		p, err := store.GetActivePack(ctx, s.PackID)
		if err != nil || p == nil {
			continue
		}
		deps := make([]string, 0, len(p.PackRefs))
		for _, r := range p.PackRefs {
			if pid := strings.TrimSpace(r.PackID); pid != "" {
				deps = append(deps, pid)
			}
		}
		adj[s.PackID] = deps
	}

	candDeps := make([]string, 0, len(candidate.PackRefs))
	for _, ref := range candidate.PackRefs {
		depID := strings.TrimSpace(ref.PackID)
		if depID == "" {
			continue
		}
		if depID == candID {
			return fmt.Errorf("%w: pack %q cannot depend on itself", ErrDependencyCycle, candID)
		}
		constraint := ref.Constraint()
		if constraint == "" {
			constraint = "*"
		}
		targetPack, err := store.ResolvePackVersion(ctx, depID, constraint)
		if err != nil || targetPack == nil {
			return fmt.Errorf("%w: pack %q requires %s@%s", ErrDependencyMissing, candID, depID, constraint)
		}
		candDeps = append(candDeps, depID)
		// Ensure target's resolved version edges are reflected in graph.
		if _, exists := adj[depID]; !exists {
			tDeps := make([]string, 0, len(targetPack.PackRefs))
			for _, tr := range targetPack.PackRefs {
				if tpid := strings.TrimSpace(tr.PackID); tpid != "" {
					tDeps = append(tDeps, tpid)
				}
			}
			adj[depID] = tDeps
		}
	}
	adj[candID] = candDeps

	// 3-color DFS cycle detection across the graph (0=unvisited, 1=visiting, 2=done).
	color := make(map[string]int, len(adj))
	var path []string
	var dfs func(node string) error
	dfs = func(node string) error {
		color[node] = 1
		path = append(path, node)
		for _, nxt := range adj[node] {
			if color[nxt] == 1 {
				cycle := append(append([]string(nil), path...), nxt)
				return fmt.Errorf("%w: %s", ErrDependencyCycle, strings.Join(cycle, " -> "))
			}
			if color[nxt] == 0 {
				if err := dfs(nxt); err != nil {
					return err
				}
			}
		}
		path = path[:len(path)-1]
		color[node] = 2
		return nil
	}

	nodes := make([]string, 0, len(adj))
	for id := range adj {
		nodes = append(nodes, id)
	}
	sort.Strings(nodes)
	for _, id := range nodes {
		if color[id] == 0 {
			if err := dfs(id); err != nil {
				return err
			}
		}
	}
	return nil
}

// ConnectorRecord persists a Layer-1 SystemConnector alongside its AES-256-GCM envelope-encrypted secret.
type ConnectorRecord struct {
	Connector      pack.SystemConnector `json:"connector"`
	SecretEnvelope string               `json:"-"` // NEVER serialized to API responses
	KeyVersion     string               `json:"key_version,omitempty"`
	HasSecret      bool                 `json:"has_secret"`
	UpdatedBy      string               `json:"updated_by,omitempty"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

// ConnectorView is the public Admin Console view of a SystemConnector (guaranteed zero plaintext or ciphertext secret leakage).
type ConnectorView struct {
	Connector  pack.SystemConnector `json:"connector"`
	HasSecret  bool                 `json:"has_secret"`
	KeyVersion string               `json:"key_version,omitempty"`
	UpdatedBy  string               `json:"updated_by,omitempty"`
	UpdatedAt  time.Time            `json:"updated_at"`
}

// ConnectorStore persists reusable Layer-1 SystemConnectors and their envelope-encrypted secrets.
type ConnectorStore interface {
	UpsertConnector(ctx context.Context, rec ConnectorRecord) error
	GetConnector(ctx context.Context, id string) (*ConnectorRecord, error)
	ListConnectors(ctx context.Context) ([]ConnectorRecord, error)
}

// InMemoryConnectorStore is a thread-safe in-memory ConnectorStore.
type InMemoryConnectorStore struct {
	mu         sync.RWMutex
	connectors map[string]ConnectorRecord
}

// NewInMemoryConnectorStore constructs an empty InMemoryConnectorStore.
func NewInMemoryConnectorStore() *InMemoryConnectorStore {
	return &InMemoryConnectorStore{
		connectors: make(map[string]ConnectorRecord),
	}
}

func (s *InMemoryConnectorStore) UpsertConnector(_ context.Context, rec ConnectorRecord) error {
	if strings.TrimSpace(rec.Connector.ID) == "" {
		return fmt.Errorf("%w: connector id is required", ErrInvalidRequest)
	}
	cp, err := cloneConnectorRecord(rec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connectors[cp.Connector.ID] = cp
	return nil
}

func (s *InMemoryConnectorStore) GetConnector(_ context.Context, id string) (*ConnectorRecord, error) {
	s.mu.RLock()
	rec, ok := s.connectors[id]
	s.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrConnectorNotFound, id)
	}
	cp, err := cloneConnectorRecord(rec)
	if err != nil {
		return nil, err
	}
	return &cp, nil
}

func (s *InMemoryConnectorStore) ListConnectors(_ context.Context) ([]ConnectorRecord, error) {
	s.mu.RLock()
	ids := make([]string, 0, len(s.connectors))
	for id := range s.connectors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]ConnectorRecord, 0, len(ids))
	for _, id := range ids {
		cp, err := cloneConnectorRecord(s.connectors[id])
		if err != nil {
			s.mu.RUnlock()
			return nil, err
		}
		out = append(out, cp)
	}
	s.mu.RUnlock()
	return out, nil
}

// UserMapping binds an enterprise SSO user_id to a legacy system employee ID (Mode-2 X-Act-As-User).
type UserMapping struct {
	UserID       string    `json:"user_id"`
	SystemID     string    `json:"system_id"`
	LegacyUserID string    `json:"legacy_user_id"`
	SiteID       string    `json:"site_id,omitempty"`
	UpdatedBy    string    `json:"updated_by,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// UserMappingWriter is satisfied by auth.InMemoryAuthStore and auth.RedisAuthStore.
type UserMappingWriter interface {
	SetUserMapping(ctx context.Context, userID, systemID, legacyUserID string) error
}

// UserMappingStore stores and lists legacy user mappings for Admin Console management.
type UserMappingStore interface {
	UpsertUserMapping(ctx context.Context, m UserMapping) error
	ListUserMappings(ctx context.Context, userID, systemID string) ([]UserMapping, error)
}

// InMemoryUserMappingStore is a thread-safe in-memory UserMappingStore.
type InMemoryUserMappingStore struct {
	mu       sync.RWMutex
	mappings map[string]UserMapping
}

// NewInMemoryUserMappingStore constructs an empty InMemoryUserMappingStore.
func NewInMemoryUserMappingStore() *InMemoryUserMappingStore {
	return &InMemoryUserMappingStore{
		mappings: make(map[string]UserMapping),
	}
}

func (s *InMemoryUserMappingStore) UpsertUserMapping(_ context.Context, m UserMapping) error {
	if strings.TrimSpace(m.UserID) == "" || strings.TrimSpace(m.SystemID) == "" || strings.TrimSpace(m.LegacyUserID) == "" {
		return fmt.Errorf("%w: user_id, system_id, and legacy_user_id are required", ErrInvalidRequest)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mappings[m.UserID+"::"+m.SystemID] = m
	return nil
}

func (s *InMemoryUserMappingStore) ListUserMappings(_ context.Context, userID, systemID string) ([]UserMapping, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	keys := make([]string, 0, len(s.mappings))
	for k, m := range s.mappings {
		if userID != "" && m.UserID != userID {
			continue
		}
		if systemID != "" && m.SystemID != systemID {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]UserMapping, 0, len(keys))
	for _, k := range keys {
		out = append(out, s.mappings[k])
	}
	return out, nil
}

// Config configures the Enterprise Hub Control Plane & Admin Console HTTP API.
type Config struct {
	HubEnv               string
	Authenticator        AdminAuthenticator
	PackStore            PackStore
	ConnectorStore       ConnectorStore
	UserMappingStore     UserMappingStore
	SubmissionStore      SubmissionStore
	KnowledgeStore       KnowledgeStore
	WidgetBundleStore    WidgetBundleStore
	StudioPolicyStore    StudioPolicyStore
	AuthStore            auth.AuthStore
	ApprovalEngine       *approval.Engine
	ApprovalStore        approval.ApprovalStore
	PermissionClient     *auth.PermissionClient
	EnvelopeCipher       *security.EnvelopeCipher
	SecretResolver       *auth.EncryptedSecretResolver
	Resilience           *pipeline.ResilienceManager
	Sanitizer            *security.Sanitizer
	SigningSecret        string
	AllowPersonalBYOKey  *bool
	LLMGatewayURL        string
	LLMGatewayKey        string
	LLMHTTPClient        *http.Client
	Now                  func() time.Time
	RequireAuthOnMetrics bool
}

// API implements the Remote Control Plane & Admin Console HTTP API under /control/v1/, /assets/widgets/, and /metrics.
type API struct {
	cfg Config
}

// NewAPI constructs a validated Control Plane API server.
func NewAPI(cfg Config) (*API, error) {
	if !isValidEnv(cfg.HubEnv) {
		return nil, fmt.Errorf("%w: HubEnv must be dev, staging, or prod (got %q)", ErrInvalidRequest, cfg.HubEnv)
	}
	if cfg.PackStore == nil {
		cfg.PackStore = NewInMemoryPackStore()
	}
	if cfg.ConnectorStore == nil {
		cfg.ConnectorStore = NewInMemoryConnectorStore()
	}
	if cfg.UserMappingStore == nil {
		cfg.UserMappingStore = NewInMemoryUserMappingStore()
	}
	if cfg.SubmissionStore == nil {
		cfg.SubmissionStore = NewInMemorySubmissionStore()
	}
	if cfg.KnowledgeStore == nil {
		cfg.KnowledgeStore = NewInMemoryKnowledgeStore()
	}
	if cfg.WidgetBundleStore == nil {
		cfg.WidgetBundleStore = NewInMemoryWidgetBundleStore()
	}
	if cfg.StudioPolicyStore == nil {
		allow := true
		if cfg.AllowPersonalBYOKey != nil {
			allow = *cfg.AllowPersonalBYOKey
		}
		cfg.StudioPolicyStore = NewInMemoryStudioPolicyStore(&StudioPolicy{
			PolicyID:            "default",
			AllowPersonalBYOKey: allow,
		})
	}
	if cfg.AuthStore == nil {
		cfg.AuthStore = auth.NewInMemoryAuthStore()
	}
	if cfg.Sanitizer == nil {
		cfg.Sanitizer = security.NewSanitizer()
	}
	if strings.TrimSpace(cfg.SigningSecret) == "" {
		cfg.SigningSecret = "fde-hub-control-signing-key"
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &API{cfg: cfg}, nil
}

// PackStore returns the underlying PackStore (also usable as approval.PackProvider).
func (a *API) PackStore() PackStore {
	return a.cfg.PackStore
}

// ConnectorStore returns the underlying ConnectorStore.
func (a *API) ConnectorStore() ConnectorStore {
	return a.cfg.ConnectorStore
}

// SubmissionStore returns the underlying SubmissionStore.
func (a *API) SubmissionStore() SubmissionStore {
	return a.cfg.SubmissionStore
}

// KnowledgeStore returns the underlying KnowledgeStore.
func (a *API) KnowledgeStore() KnowledgeStore {
	return a.cfg.KnowledgeStore
}

// WidgetBundleStore returns the underlying WidgetBundleStore.
func (a *API) WidgetBundleStore() WidgetBundleStore {
	return a.cfg.WidgetBundleStore
}

// ResolveSecret implements auth.SecretResolver by decrypting the stored AES-256-GCM envelope for connectorID.
func (a *API) ResolveSecret(ctx context.Context, connectorID string) (string, error) {
	if a.cfg.EnvelopeCipher == nil {
		return "", ErrCipherNotConfigured
	}
	rec, err := a.cfg.ConnectorStore.GetConnector(ctx, connectorID)
	if err != nil {
		return "", fmt.Errorf("%w: %s", auth.ErrSecretNotFound, connectorID)
	}
	if rec.SecretEnvelope == "" {
		return "", fmt.Errorf("%w: %s", auth.ErrSecretNotFound, connectorID)
	}
	return a.cfg.EnvelopeCipher.DecryptString(rec.SecretEnvelope, "connector:"+connectorID)
}

// MetricsHandler returns the Prometheus text exposition handler delegating to pipeline.ResilienceManager.
func (a *API) MetricsHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if a.cfg.Resilience == nil {
			_, _ = w.Write([]byte("# Enterprise Hub resilience metrics not configured\n"))
			return
		}
		_, _ = io.WriteString(w, a.cfg.Resilience.PrometheusText())
	})
}

// Handler mounts all /control/v1/* endpoints (enforcing admin auth + minimal platform roles),
// hosted /assets/widgets/* bundle routes, and /metrics.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()

	if a.cfg.RequireAuthOnMetrics {
		mux.Handle("GET /metrics", a.requireRoles(func(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
			a.MetricsHandler().ServeHTTP(w, r)
		}, RolePlatformAdmin, RoleOperator, RoleAuditor))
	} else {
		mux.Handle("GET /metrics", a.MetricsHandler())
	}

	// Packs: list (all platform roles), install & rollback (platform_admin ONLY; pack_submitter is 403)
	mux.Handle("GET /control/v1/packs", a.requireRoles(a.handleListPacks, RolePlatformAdmin, RoleOperator, RoleAuditor))
	mux.Handle("POST /control/v1/packs/install", a.requireRoles(a.handleInstallPack, RolePlatformAdmin))
	mux.Handle("POST /control/v1/packs/{id}/rollback", a.requireRoles(a.handleRollbackPack, RolePlatformAdmin))

	// Connectors: list (all platform roles, zero secrets), upsert & key rotation (platform_admin ONLY), live probe (operator + platform_admin)
	mux.Handle("GET /control/v1/connectors", a.requireRoles(a.handleListConnectors, RolePlatformAdmin, RoleOperator, RoleAuditor))
	mux.Handle("PUT /control/v1/connectors", a.requireRoles(a.handleUpsertConnector, RolePlatformAdmin))
	mux.Handle("POST /control/v1/connectors/rotate-key", a.requireRoles(a.handleRotateKey, RolePlatformAdmin))
	mux.Handle("POST /control/v1/connectors/{id}/probe-permissions", a.requireRoles(a.handleProbePermissions, RolePlatformAdmin, RoleOperator))

	// Read-only Studio catalog (zero secrets + signed studio_policy; pack_submitter allowed)
	mux.Handle("GET /control/v1/catalog/connectors", a.requireRoles(a.handleCatalogConnectors, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("GET /control/v1/catalog/exports", a.requireRoles(a.handleCatalogExports, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("GET /control/v1/catalog/knowledge", a.requireRoles(a.handleCatalogKnowledgeTenant, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("GET /control/v1/studio-policy", a.requireRoles(a.handleGetStudioPolicy, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("PUT /control/v1/studio-policy", a.requireRoles(a.handleUpdateStudioPolicy, RolePlatformAdmin))

	// FDE Pack Submissions: submit (pack_submitter + platform_admin), inspect (all 4 roles), approve/reject (platform_admin ONLY)
	mux.Handle("POST /control/v1/submissions", a.requireRoles(a.handleCreateSubmission, RolePackSubmitter, RolePlatformAdmin))
	mux.Handle("GET /control/v1/submissions", a.requireRoles(a.handleListSubmissions, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("GET /control/v1/submissions/{id}", a.requireRoles(a.handleGetSubmission, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("POST /control/v1/submissions/{id}/approve", a.requireRoles(a.handleApproveSubmission, RolePlatformAdmin))
	mux.Handle("POST /control/v1/submissions/{id}/reject", a.requireRoles(a.handleRejectSubmission, RolePlatformAdmin))

	// Independent & Company Global Rule KB: tenant-isolated read/impact (all 4 control roles), hot-edit (platform_admin, operator), draft governance (D2)
	mux.Handle("GET /control/v1/knowledge/docs", a.requireRoles(a.handleListKnowledgeDocs, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("GET /control/v1/knowledge/docs/{doc_id}", a.requireRoles(a.handleGetKnowledgeDoc, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("PUT /control/v1/knowledge/docs/{doc_id}", a.requireRoles(a.handleUpsertKnowledgeDoc, RolePlatformAdmin, RoleOperator))
	mux.Handle("GET /control/v1/knowledge/docs/{doc_id}/revisions", a.requireRoles(a.handleListKnowledgeRevisions, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("GET /control/v1/knowledge/docs/{doc_id}/impact", a.requireRoles(a.handleGetKnowledgeDocImpact, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	mux.Handle("POST /control/v1/knowledge/drafts", a.requireRoles(a.handleCreateKnowledgeDraft, RolePackSubmitter, RolePlatformAdmin, RoleOperator))
	mux.Handle("GET /control/v1/knowledge/drafts", a.requireRoles(a.handleListKnowledgeDrafts, RolePlatformAdmin, RoleOperator, RolePackSubmitter))
	mux.Handle("POST /control/v1/knowledge/drafts/{draft_id}/approve", a.requireRoles(a.handleApproveKnowledgeDraft, RolePlatformAdmin, RoleOperator))
	mux.Handle("POST /control/v1/knowledge/drafts/{draft_id}/reject", a.requireRoles(a.handleRejectKnowledgeDraft, RolePlatformAdmin, RoleOperator))

	// Studio Company LLM Gateway Proxy (scene + thinking_level routing; server-held tenant tgw_ key, never exposed to clients)
	mux.Handle("GET /control/v1/llm/scenes", a.requireRoles(a.handleListStudioLLMScenes, RolePlatformAdmin, RoleOperator, RolePackSubmitter))
	mux.Handle("POST /control/v1/llm/chat", a.requireRoles(a.handleStudioLLMChat, RolePlatformAdmin, RoleOperator, RolePackSubmitter))

	// Hosted precompiled CustomWidgetSlot assets with strict CSP + SRI headers
	mux.HandleFunc("GET /assets/widgets/{pack_id}/{version}/{slot_id}/bundle.js", a.handleServeWidgetBundle)

	// Legacy Mode-2 user mappings: read (all platform roles), upsert (platform_admin ONLY)
	mux.Handle("GET /control/v1/user-mappings", a.requireRoles(a.handleListUserMappings, RolePlatformAdmin, RoleOperator, RoleAuditor))
	mux.Handle("PUT /control/v1/user-mappings", a.requireRoles(a.handleUpsertUserMapping, RolePlatformAdmin))

	// 3-level kill-switches: read (all platform roles), mutate (operator + platform_admin)
	mux.Handle("GET /control/v1/kill-switches", a.requireRoles(a.handleListKillSwitches, RolePlatformAdmin, RoleOperator, RoleAuditor))
	mux.Handle("POST /control/v1/kill-switches", a.requireRoles(a.handleCreateKillSwitch, RolePlatformAdmin, RoleOperator))
	mux.Handle("DELETE /control/v1/kill-switches/{id}", a.requireRoles(a.handleDeleteKillSwitch, RolePlatformAdmin, RoleOperator))

	// 3-second user pe revocation (operator + platform_admin)
	mux.Handle("POST /control/v1/users/{id}/revoke", a.requireRoles(a.handleRevokeUser, RolePlatformAdmin, RoleOperator))

	// Compliance audit query (auditor read-only + operator + platform_admin)
	mux.Handle("GET /control/v1/audit", a.requireRoles(a.handleListAudit, RolePlatformAdmin, RoleOperator, RoleAuditor))

	// Non-idempotent manual_review object-lock resolution (operator + platform_admin)
	mux.Handle("POST /control/v1/changes/{id}/resolve-manual", a.requireRoles(a.handleResolveManualReview, RolePlatformAdmin, RoleOperator))

	return mux
}

type authedHandler func(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal)

func (a *API) requireRoles(next authedHandler, allowed ...AdminRole) http.Handler {
	roleSet := make(map[AdminRole]struct{}, len(allowed))
	for _, r := range allowed {
		roleSet[r] = struct{}{}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.cfg.Authenticator == nil {
			writeErrorJSON(w, http.StatusUnauthorized, "UNAUTHORIZED", ErrUnauthorized.Error())
			return
		}
		admin, err := a.cfg.Authenticator.Authenticate(r)
		if err != nil || admin == nil || !isValidAdminRole(admin.Role) {
			writeErrorJSON(w, http.StatusUnauthorized, "UNAUTHORIZED", ErrUnauthorized.Error())
			return
		}
		if _, ok := roleSet[admin.Role]; !ok {
			writeErrorJSON(w, http.StatusForbidden, "FORBIDDEN", fmt.Sprintf("platform role %q is not permitted for this operation", admin.Role))
			return
		}
		next(w, r, admin)
	})
}

func (a *API) handleListPacks(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	packs, err := a.cfg.PackStore.ListPacks(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hub_env": a.cfg.HubEnv,
		"packs":   packs,
	})
}

type installPackEnvelope struct {
	PackYAML string          `json:"pack_yaml"`
	Pack     json.RawMessage `json:"pack"`
	Activate *bool           `json:"activate"`
}

func (a *API) handleInstallPack(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", "empty request body")
		return
	}

	var p *pack.Pack
	activate := true

	var envReq installPackEnvelope
	if json.Unmarshal(raw, &envReq) == nil && (strings.TrimSpace(envReq.PackYAML) != "" || len(envReq.Pack) > 0) {
		if envReq.Activate != nil {
			activate = *envReq.Activate
		}
		if strings.TrimSpace(envReq.PackYAML) != "" {
			p, err = pack.LoadPackFromBytes([]byte(envReq.PackYAML))
		} else {
			p, err = pack.LoadPackFromBytes(envReq.Pack)
		}
	} else {
		p, err = pack.LoadPackFromBytes(raw)
	}
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_PACK", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	if valErrs := pack.ValidatePack(p); len(valErrs) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":              "PACK_VALIDATION_FAILED",
			"error":             "pack failed static validation",
			"validation_errors": valErrs,
		})
		return
	}

	if err := pack.ValidateEnvMatch(p, a.cfg.HubEnv); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":    "ENV_MISMATCH",
			"error":   err.Error(),
			"hub_env": a.cfg.HubEnv,
		})
		return
	}

	if err := a.cfg.PackStore.ValidateDependencyGraph(r.Context(), p); err != nil {
		code := "DEPENDENCY_INVALID"
		if errors.Is(err, ErrDependencyCycle) {
			code = pack.ErrCodeCrossPackCycle
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":  code,
			"error": a.cfg.Sanitizer.SanitizeError(err),
		})
		return
	}

	rec, err := a.cfg.PackStore.InstallPack(r.Context(), p, admin.UserID, activate)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INSTALL_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace:   rec.Namespace,
		PackID:      rec.PackID,
		PackVersion: rec.Version,
		ActorID:     admin.UserID,
		Action:      "pack_install",
		Outcome:     rec.Status,
		SanitizedPayload: map[string]any{
			"env":      rec.Env,
			"activate": activate,
		},
	})

	writeJSON(w, http.StatusCreated, rec)
}

type rollbackPackRequest struct {
	TargetVersion string `json:"target_version"`
}

func (a *API) handleRollbackPack(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	packID := strings.TrimSpace(r.PathValue("id"))
	if packID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "pack id is required")
		return
	}

	var req rollbackPackRequest
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
			return
		}
	}

	rec, err := a.cfg.PackStore.RollbackPack(r.Context(), packID, req.TargetVersion)
	if err != nil {
		status := http.StatusInternalServerError
		code := "ROLLBACK_FAILED"
		switch {
		case errors.Is(err, ErrPackNotFound), errors.Is(err, ErrPackVersionNotFound):
			status = http.StatusNotFound
			code = "NOT_FOUND"
		case errors.Is(err, ErrNoPreviousVersion):
			status = http.StatusConflict
			code = "NO_PREVIOUS_VERSION"
		}
		writeErrorJSON(w, status, code, a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace:   rec.Namespace,
		PackID:      rec.PackID,
		PackVersion: rec.Version,
		ActorID:     admin.UserID,
		Action:      "pack_rollback",
		Outcome:     rec.Status,
		SanitizedPayload: map[string]any{
			"target_version": rec.Version,
		},
	})

	writeJSON(w, http.StatusOK, rec)
}

func (a *API) handleListConnectors(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	recs, err := a.cfg.ConnectorStore.ListConnectors(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	views := make([]ConnectorView, 0, len(recs))
	for _, rec := range recs {
		views = append(views, a.toConnectorView(rec))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"connectors": views,
	})
}

type upsertConnectorRequest struct {
	Connector pack.SystemConnector `json:"connector"`
	Secret    string               `json:"secret,omitempty"`
}

func (a *API) handleUpsertConnector(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req upsertConnectorRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	conn := req.Connector
	conn.ID = strings.TrimSpace(conn.ID)
	if conn.ID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_CONNECTOR", "connector.id is required")
		return
	}
	if !isValidEnv(conn.Env) {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_ENV", fmt.Sprintf("connector.env must be dev, staging, or prod (got %q)", conn.Env))
		return
	}
	if !isValidBaseURL(conn.BaseURL) {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_CONNECTOR", fmt.Sprintf("invalid connector.base_url %q", conn.BaseURL))
		return
	}
	if !isValidAuthMode(conn.AuthMode) {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_AUTH_MODE", fmt.Sprintf("invalid connector.auth_mode %q", conn.AuthMode))
		return
	}
	for epID, ep := range conn.Endpoints {
		if ep.ID == "" {
			ep.ID = epID
		}
		ep.Method = strings.ToUpper(strings.TrimSpace(ep.Method))
		conn.Endpoints[epID] = ep
	}

	var envelope string
	var keyVersion string
	var hasSecret bool

	if existing, err := a.cfg.ConnectorStore.GetConnector(r.Context(), conn.ID); err == nil && existing != nil {
		envelope = existing.SecretEnvelope
		keyVersion = existing.KeyVersion
		hasSecret = existing.HasSecret
	}

	if req.Secret != "" {
		if a.cfg.EnvelopeCipher == nil {
			writeErrorJSON(w, http.StatusInternalServerError, "CIPHER_NOT_CONFIGURED", ErrCipherNotConfigured.Error())
			return
		}
		enc, err := a.cfg.EnvelopeCipher.EncryptString(req.Secret, "connector:"+conn.ID)
		if err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "ENCRYPT_FAILED", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		envelope = enc
		keyVersion = a.cfg.EnvelopeCipher.ActiveKeyVersion()
		hasSecret = true
	}

	rec := ConnectorRecord{
		Connector:      conn,
		SecretEnvelope: envelope,
		KeyVersion:     keyVersion,
		HasSecret:      hasSecret,
		UpdatedBy:      admin.UserID,
		UpdatedAt:      a.cfg.Now().UTC(),
	}
	if err := a.cfg.ConnectorStore.UpsertConnector(r.Context(), rec); err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "UPSERT_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	if hasSecret && envelope != "" && a.cfg.SecretResolver != nil {
		a.cfg.SecretResolver.PutEncrypted(conn.ID, envelope)
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "control",
		ActorID:   admin.UserID,
		Action:    "connector_upsert",
		Outcome:   "ok",
		SanitizedPayload: map[string]any{
			"connector_id":   conn.ID,
			"env":            conn.Env,
			"auth_mode":      conn.AuthMode,
			"has_secret":     hasSecret,
			"key_version":    keyVersion,
			"secret_updated": req.Secret != "",
		},
	})

	writeJSON(w, http.StatusOK, a.toConnectorView(rec))
}

type rotateKeyRequest struct {
	NewVersion       string `json:"new_version"`
	NewKEKBase64     string `json:"new_kek_base64,omitempty"`
	RetireOldVersion string `json:"retire_old_version,omitempty"`
}

func (a *API) handleRotateKey(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	if a.cfg.EnvelopeCipher == nil {
		writeErrorJSON(w, http.StatusInternalServerError, "CIPHER_NOT_CONFIGURED", ErrCipherNotConfigured.Error())
		return
	}
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req rotateKeyRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	req.NewVersion = strings.TrimSpace(req.NewVersion)
	if req.NewVersion == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "new_version is required")
		return
	}

	var newKEK []byte
	if strings.TrimSpace(req.NewKEKBase64) != "" {
		newKEK, err = base64.StdEncoding.DecodeString(strings.TrimSpace(req.NewKEKBase64))
		if err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "INVALID_KEK", "new_kek_base64 must be valid base64")
			return
		}
	} else {
		newKEK = make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, newKEK); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "KEYGEN_FAILED", "failed to generate KEK")
			return
		}
	}

	if err := a.cfg.EnvelopeCipher.RotateKey(req.NewVersion, newKEK); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "ROTATE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	conns, err := a.cfg.ConnectorStore.ListConnectors(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "LIST_CONNECTORS_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	rewrapped := 0
	for _, rec := range conns {
		if rec.SecretEnvelope == "" {
			continue
		}
		var env security.EncryptedEnvelope
		if err := json.Unmarshal([]byte(rec.SecretEnvelope), &env); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "REWRAP_FAILED", fmt.Sprintf("connector %s: invalid envelope", rec.Connector.ID))
			return
		}
		updatedEnv, err := a.cfg.EnvelopeCipher.Rewrap(&env, []byte("connector:"+rec.Connector.ID))
		if err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "REWRAP_FAILED", fmt.Sprintf("connector %s: %s", rec.Connector.ID, a.cfg.Sanitizer.SanitizeError(err)))
			return
		}
		encoded, err := json.Marshal(updatedEnv)
		if err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "REWRAP_FAILED", "marshal rewrapped envelope failed")
			return
		}
		rec.SecretEnvelope = string(encoded)
		rec.KeyVersion = updatedEnv.KeyVersion
		rec.UpdatedBy = admin.UserID
		rec.UpdatedAt = a.cfg.Now().UTC()
		if err := a.cfg.ConnectorStore.UpsertConnector(r.Context(), rec); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "REWRAP_FAILED", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		if a.cfg.SecretResolver != nil {
			a.cfg.SecretResolver.PutEncrypted(rec.Connector.ID, rec.SecretEnvelope)
		}
		rewrapped++
	}

	retired := ""
	if oldVer := strings.TrimSpace(req.RetireOldVersion); oldVer != "" {
		if err := a.cfg.EnvelopeCipher.RetireKey(oldVer); err != nil {
			writeErrorJSON(w, http.StatusBadRequest, "RETIRE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
		retired = oldVer
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "control",
		ActorID:   admin.UserID,
		Action:    "connector_key_rotate",
		Outcome:   "ok",
		SanitizedPayload: map[string]any{
			"active_key_version": req.NewVersion,
			"rewrapped_count":    rewrapped,
			"retired_version":    retired,
		},
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"active_key_version": req.NewVersion,
		"rewrapped_count":    rewrapped,
		"retired_version":    retired,
	})
}

type probePermissionsRequest struct {
	UserID    string          `json:"user_id"`
	SiteID    string          `json:"site_id,omitempty"`
	Principal *auth.Principal `json:"principal,omitempty"`
}

func (a *API) handleProbePermissions(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	if a.cfg.PermissionClient == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "PERMISSION_CLIENT_UNAVAILABLE", "permission client is not configured")
		return
	}
	connID := strings.TrimSpace(r.PathValue("id"))
	if connID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "connector id is required")
		return
	}
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req probePermissionsRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	principal := req.Principal
	if principal == nil {
		principal = &auth.Principal{
			Sub:    strings.TrimSpace(req.UserID),
			SiteID: strings.TrimSpace(req.SiteID),
		}
	}
	if strings.TrimSpace(principal.Sub) == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "user_id is required for permission probe")
		return
	}

	conn, ok := a.resolveConnector(r.Context(), connID)
	if !ok {
		writeErrorJSON(w, http.StatusNotFound, "NOT_FOUND", fmt.Sprintf("connector %q not found", connID))
		return
	}

	// Mandatory live probe with bypassCache=true (Fail-Closed on upstream failure).
	permSet, err := a.cfg.PermissionClient.FetchPermissions(r.Context(), conn, principal, true)
	if err != nil {
		writeErrorJSON(w, http.StatusBadGateway, "PERMISSION_PROBE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "control",
		ActorID:   admin.UserID,
		Action:    "connector_probe_permissions",
		Outcome:   "ok",
		SanitizedPayload: map[string]any{
			"connector_id":     connID,
			"probed_user_id":   principal.Sub,
			"permission_count": len(permSet.Permissions),
		},
	})

	writeJSON(w, http.StatusOK, permSet)
}

func (a *API) resolveConnector(ctx context.Context, connID string) (pack.SystemConnector, bool) {
	if rec, err := a.cfg.ConnectorStore.GetConnector(ctx, connID); err == nil && rec != nil {
		return rec.Connector, true
	}
	// Fallback: inspect active installed packs if connector was defined inline.
	summaries, err := a.cfg.PackStore.ListPacks(ctx)
	if err != nil {
		return pack.SystemConnector{}, false
	}
	for _, s := range summaries {
		p, err := a.cfg.PackStore.GetActivePack(ctx, s.PackID)
		if err != nil || p == nil {
			continue
		}
		if c, ok := p.Connectors[connID]; ok {
			if c.ID == "" {
				c.ID = connID
			}
			return c, true
		}
	}
	return pack.SystemConnector{}, false
}

func (a *API) handleListUserMappings(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	q := r.URL.Query()
	userID := strings.TrimSpace(q.Get("user_id"))
	systemID := strings.TrimSpace(q.Get("system_id"))
	if systemID == "" {
		systemID = strings.TrimSpace(q.Get("connector_id"))
	}
	mappings, err := a.cfg.UserMappingStore.ListUserMappings(r.Context(), userID, systemID)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mappings": mappings,
	})
}

type upsertUserMappingRequest struct {
	UserID       string `json:"user_id"`
	SystemID     string `json:"system_id"`
	ConnectorID  string `json:"connector_id"`
	LegacyUserID string `json:"legacy_user_id"`
	SiteID       string `json:"site_id,omitempty"`
}

func (a *API) handleUpsertUserMapping(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req upsertUserMappingRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	systemID := strings.TrimSpace(req.SystemID)
	if systemID == "" {
		systemID = strings.TrimSpace(req.ConnectorID)
	}
	m := UserMapping{
		UserID:       strings.TrimSpace(req.UserID),
		SystemID:     systemID,
		LegacyUserID: strings.TrimSpace(req.LegacyUserID),
		SiteID:       strings.TrimSpace(req.SiteID),
		UpdatedBy:    admin.UserID,
		UpdatedAt:    a.cfg.Now().UTC(),
	}
	if m.UserID == "" || m.SystemID == "" || m.LegacyUserID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "user_id, system_id (or connector_id), and legacy_user_id are required")
		return
	}
	if err := a.cfg.UserMappingStore.UpsertUserMapping(r.Context(), m); err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "UPSERT_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	if writer, ok := a.cfg.AuthStore.(UserMappingWriter); ok {
		if err := writer.SetUserMapping(r.Context(), m.UserID, m.SystemID, m.LegacyUserID); err != nil {
			writeErrorJSON(w, http.StatusInternalServerError, "AUTH_STORE_SYNC_FAILED", a.cfg.Sanitizer.SanitizeError(err))
			return
		}
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "control",
		ActorID:   admin.UserID,
		Action:    "user_mapping_upsert",
		Outcome:   "ok",
		SanitizedPayload: map[string]any{
			"user_id":        m.UserID,
			"system_id":      m.SystemID,
			"legacy_user_id": m.LegacyUserID,
			"site_id":        m.SiteID,
		},
	})

	writeJSON(w, http.StatusOK, m)
}

func (a *API) handleListKillSwitches(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	rules, err := a.cfg.AuthStore.ListKillSwitches(r.Context())
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kill_switches": rules,
	})
}

type createKillSwitchRequest struct {
	ID     string               `json:"id,omitempty"`
	Level  auth.KillSwitchLevel `json:"level"`
	Target string               `json:"target,omitempty"`
	Mode   auth.KillSwitchMode  `json:"mode"`
	Reason string               `json:"reason,omitempty"`
}

func (a *API) handleCreateKillSwitch(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req createKillSwitchRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if !isValidKillSwitchLevel(req.Level) {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_LEVEL", fmt.Sprintf("invalid kill-switch level %q (must be global, pack, module, or capability)", req.Level))
		return
	}
	if req.Mode != auth.KillSwitchModeReadonly && req.Mode != auth.KillSwitchModeDisabled {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_MODE", fmt.Sprintf("invalid kill-switch mode %q (must be readonly or disabled)", req.Mode))
		return
	}
	target := strings.TrimSpace(req.Target)
	if req.Level != auth.KillSwitchLevelGlobal && target == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_TARGET", "target is required for non-global kill-switches")
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = generateControlID("ks")
	}
	rule := auth.KillSwitchRule{
		ID:        id,
		Level:     req.Level,
		Target:    target,
		Mode:      req.Mode,
		Reason:    strings.TrimSpace(req.Reason),
		CreatedBy: admin.UserID,
		CreatedAt: a.cfg.Now().UTC(),
	}
	if err := a.cfg.AuthStore.PutKillSwitch(r.Context(), rule); err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "KILL_SWITCH_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "control",
		ActorID:   admin.UserID,
		Action:    "kill_switch_create",
		Outcome:   string(rule.Mode),
		SanitizedPayload: map[string]any{
			"id":     rule.ID,
			"level":  rule.Level,
			"target": rule.Target,
			"mode":   rule.Mode,
			"reason": rule.Reason,
		},
	})

	writeJSON(w, http.StatusCreated, rule)
}

func (a *API) handleDeleteKillSwitch(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "kill-switch id is required")
		return
	}
	if err := a.cfg.AuthStore.DeleteKillSwitch(r.Context(), id); err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "DELETE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "control",
		ActorID:   admin.UserID,
		Action:    "kill_switch_delete",
		Outcome:   "deleted",
		SanitizedPayload: map[string]any{
			"id": id,
		},
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      id,
	})
}

func (a *API) handleRevokeUser(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	userID := strings.TrimSpace(r.PathValue("id"))
	if userID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "user id is required")
		return
	}
	epoch, err := a.cfg.AuthStore.IncrementPolicyEpoch(r.Context(), userID)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "REVOKE_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	a.recordAudit(r.Context(), r, approval.AuditRecord{
		Namespace: "control",
		ActorID:   admin.UserID,
		Action:    "user_revoke_pe",
		Outcome:   "revoked",
		SanitizedPayload: map[string]any{
			"target_user_id": userID,
			"policy_epoch":   epoch,
		},
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":      userID,
		"policy_epoch": epoch,
	})
}

func (a *API) handleListAudit(w http.ResponseWriter, r *http.Request, _ *AdminPrincipal) {
	q := r.URL.Query()
	actorID := strings.TrimSpace(q.Get("actor_id"))
	if actorID == "" {
		actorID = strings.TrimSpace(q.Get("actor"))
	}
	packID := strings.TrimSpace(q.Get("pack_id"))
	if packID == "" {
		packID = strings.TrimSpace(q.Get("pack"))
	}
	limit := 100
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	filter := approval.AuditFilter{
		Namespace:    strings.TrimSpace(q.Get("namespace")),
		CapabilityID: strings.TrimSpace(q.Get("capability_id")),
		ChangeID:     strings.TrimSpace(q.Get("change_id")),
		ActorID:      actorID,
		TraceID:      strings.TrimSpace(q.Get("trace_id")),
	}
	if packID == "" {
		filter.Limit = limit
	}

	var (
		records []approval.AuditRecord
		err     error
	)
	switch {
	case a.cfg.ApprovalStore != nil:
		records, err = a.cfg.ApprovalStore.ListAudit(r.Context(), filter)
	case a.cfg.ApprovalEngine != nil:
		records, err = a.cfg.ApprovalEngine.ListAudit(r.Context(), filter)
	default:
		records = []approval.AuditRecord{}
	}
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "AUDIT_QUERY_FAILED", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	filtered := make([]approval.AuditRecord, 0, len(records))
	for _, rec := range records {
		if packID != "" && rec.PackID != packID {
			continue
		}
		if rec.SanitizedPayload != nil {
			rec.SanitizedPayload = a.cfg.Sanitizer.SanitizeMap(rec.SanitizedPayload)
		}
		filtered = append(filtered, rec)
		if limit > 0 && len(filtered) >= limit {
			break
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"records": filtered,
	})
}

type resolveManualRequest struct {
	Resolution string         `json:"resolution"`
	Reason     string         `json:"reason,omitempty"`
	Readback   map[string]any `json:"readback,omitempty"`
}

func (a *API) handleResolveManualReview(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	if a.cfg.ApprovalEngine == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "APPROVAL_ENGINE_UNAVAILABLE", "approval engine is not configured")
		return
	}
	changeID := strings.TrimSpace(r.PathValue("id"))
	if changeID == "" {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_REQUEST", "change id is required")
		return
	}
	raw, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	var req resolveManualRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}

	plan, err := a.cfg.ApprovalEngine.ResolveManualReview(
		r.Context(),
		changeID,
		strings.TrimSpace(req.Resolution),
		admin.UserID,
		strings.TrimSpace(req.Reason),
		req.Readback,
	)
	if err != nil {
		status := http.StatusInternalServerError
		code := "RESOLVE_FAILED"
		switch {
		case errors.Is(err, approval.ErrChangePlanNotFound):
			status = http.StatusNotFound
			code = "NOT_FOUND"
		case errors.Is(err, approval.ErrInvalidStateTransition):
			status = http.StatusConflict
			code = "INVALID_STATE_TRANSITION"
		case errors.Is(err, approval.ErrInvalidRequest):
			status = http.StatusBadRequest
			code = "INVALID_REQUEST"
		case errors.Is(err, approval.ErrForbidden):
			status = http.StatusForbidden
			code = "FORBIDDEN"
		}
		writeErrorJSON(w, status, code, a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	writeJSON(w, http.StatusOK, plan)
}

func (a *API) toConnectorView(rec ConnectorRecord) ConnectorView {
	conn := rec.Connector
	if len(conn.AuthConfig) > 0 {
		safeCfg := make(map[string]string, len(conn.AuthConfig))
		for k, v := range conn.AuthConfig {
			sanitized := a.cfg.Sanitizer.SanitizeMap(map[string]any{k: v})
			if sv, ok := sanitized[k].(string); ok {
				safeCfg[k] = sv
			}
		}
		conn.AuthConfig = safeCfg
	}
	return ConnectorView{
		Connector:  conn,
		HasSecret:  rec.HasSecret,
		KeyVersion: rec.KeyVersion,
		UpdatedBy:  rec.UpdatedBy,
		UpdatedAt:  rec.UpdatedAt,
	}
}

func (a *API) recordAudit(ctx context.Context, r *http.Request, rec approval.AuditRecord) {
	if a.cfg.ApprovalStore == nil {
		return
	}
	if rec.AuditID == "" {
		rec.AuditID = generateControlID("aud")
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = a.cfg.Now().UTC()
	}
	if rec.TraceID == "" {
		if r != nil {
			rec.TraceID = strings.TrimSpace(r.Header.Get(pipeline.HeaderHubTraceID))
		}
		if rec.TraceID == "" {
			rec.TraceID = generateControlID("trc")
		}
	}
	if rec.SanitizedPayload != nil {
		rec.SanitizedPayload = a.cfg.Sanitizer.SanitizeMap(rec.SanitizedPayload)
	}
	_ = a.cfg.ApprovalStore.AppendAudit(ctx, rec)
}

func readLimitedBody(r *http.Request) ([]byte, error) {
	if r == nil || r.Body == nil {
		return nil, nil
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, maxControlBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxControlBodyBytes {
		return nil, fmt.Errorf("request body exceeds %d bytes", maxControlBodyBytes)
	}
	return data, nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErrorJSON(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"code":  code,
		"error": msg,
	})
}

func isValidEnv(env string) bool {
	return env == pack.EnvDev || env == pack.EnvStaging || env == pack.EnvProd
}

func isValidAuthMode(mode pack.ConnectorAuthMode) bool {
	return mode == pack.AuthModeOAuthOBO || mode == pack.AuthModeHubSignedHeader || mode == pack.AuthModeServiceAccount
}

func isValidBaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func isValidKillSwitchLevel(level auth.KillSwitchLevel) bool {
	return level == auth.KillSwitchLevelGlobal ||
		level == auth.KillSwitchLevelPack ||
		level == auth.KillSwitchLevelModule ||
		level == auth.KillSwitchLevelCapability
}

func inferPackEnv(p *pack.Pack) string {
	for _, c := range p.Connectors {
		if c.Env != "" {
			return c.Env
		}
	}
	return ""
}

func appendHistoryUnique(hist []string, ver string) []string {
	out := make([]string, 0, len(hist)+1)
	for _, h := range hist {
		if h != ver {
			out = append(out, h)
		}
	}
	return append(out, ver)
}

func clonePack(p *pack.Pack) (*pack.Pack, error) {
	if p == nil {
		return nil, nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	var cp pack.Pack
	if err := json.Unmarshal(b, &cp); err != nil {
		return nil, err
	}
	return &cp, nil
}

func cloneConnectorRecord(rec ConnectorRecord) (ConnectorRecord, error) {
	b, err := json.Marshal(rec.Connector)
	if err != nil {
		return ConnectorRecord{}, err
	}
	var connCopy pack.SystemConnector
	if err := json.Unmarshal(b, &connCopy); err != nil {
		return ConnectorRecord{}, err
	}
	rec.Connector = connCopy
	return rec, nil
}

func generateControlID(prefix string) string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return prefix + "_" + hex.EncodeToString(buf)
}
