package bizruntime

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

// PackStore manages immutable .fdepack archive versions and per-tenant prod/candidate rollout slots.
type PackStore interface {
	PutVersion(ctx context.Context, rec PackVersionRecord) error
	GetVersion(ctx context.Context, tenantID, packID, version string) (*PackVersionRecord, error)
	GetVersionMeta(ctx context.Context, tenantID, packID, version string) (*PackVersionMeta, error)
	RevokeVersion(ctx context.Context, tenantID, packID, version, actor, reason string, revokedAt time.Time) error
	ListVersions(ctx context.Context, tenantID, packID string) ([]PackVersionRecord, error)
	ListVersionSummaries(ctx context.Context, tenantID, packID string) ([]PackVersionSummary, error)
	GetSlot(ctx context.Context, tenantID, packID string) (*TenantPackSlot, error)
	ListSlots(ctx context.Context, tenantID string) ([]TenantPackSlot, error)
	SaveSlot(ctx context.Context, slot TenantPackSlot) error
}

// EnvConfigStore manages per-tenant production environment and encrypted OAuth client configurations.
type EnvConfigStore interface {
	GetEnvConfig(ctx context.Context, tenantID, packID string) (*ProdEnvConfig, error)
	SaveEnvConfig(ctx context.Context, cfg ProdEnvConfig) error
	ListEnvConfigs(ctx context.Context, tenantID string) ([]ProdEnvConfig, error)
}

// OAuthStore manages single-use OAuth PKCE states and encrypted employee OAuth token bindings.
type OAuthStore interface {
	SaveOAuthState(ctx context.Context, st OAuthStateRecord) error
	ConsumeOAuthState(ctx context.Context, stateHash string, now time.Time) (*OAuthStateRecord, error)
	GetBinding(ctx context.Context, tenantID, fdeUserID, packID string) (*EmployeeOAuthBinding, error)
	SaveBinding(ctx context.Context, b EmployeeOAuthBinding) error
	RevokeBinding(ctx context.Context, tenantID, fdeUserID, packID string, updatedAt time.Time) error
	MarkBindingStatus(ctx context.Context, tenantID, fdeUserID, packID, status string, updatedAt time.Time) error
	ListBindingsByUser(ctx context.Context, tenantID, fdeUserID string) ([]EmployeeOAuthBinding, error)
}

// KillSwitchStore manages pack-wide and operation-level manual or drift-triggered kill switches.
type KillSwitchStore interface {
	UpsertRule(ctx context.Context, rule KillSwitchRule) error
	DeleteRule(ctx context.Context, tenantID, packID, opID string) error
	ListRules(ctx context.Context, tenantID, packID string) ([]KillSwitchRule, error)
}

// ConfirmTokenStore persists single-use confirm tokens and satisfies engine.ConfirmStore.
type ConfirmTokenStore interface {
	engine.ConfirmStore
}

// DraftStore persists SessionPlanDraft records with optimistic revision CAS.
type DraftStore interface {
	GetDraft(ctx context.Context, tenantID, draftID string) (*SessionDraftRecord, error)
	SaveDraft(ctx context.Context, rec SessionDraftRecord, expectedRevision int64) error
}

// AuditStore appends and queries immutable two-phase write and readback audit records.
type AuditStore interface {
	AppendAudit(ctx context.Context, rec BizAuditRecord) error
	QueryAudits(ctx context.Context, q AuditQuery) ([]BizAuditRecord, int, error)
}

// Stores aggregates all BizPack v0.2 runtime and release governance repositories.
type Stores struct {
	Packs            PackStore
	EnvConfigs       EnvConfigStore
	MultiEnv         MultiEnvStore
	ReleaseApprovals ReleaseApprovalStore
	CapabilityGrants CapabilityGrantStore
	OAuth            OAuthStore
	KillSwitches     KillSwitchStore
	Confirm          ConfirmTokenStore
	Drafts           DraftStore
	Approvals        ApprovalPlanStore
	Audits           AuditStore
}

func normalizeAuditPage(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func jsonClone[T any](in T) (T, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		var zero T
		return zero, err
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}

func clonePtr[T any](in T) (*T, error) {
	cp, err := jsonClone(in)
	if err != nil {
		return nil, err
	}
	return &cp, nil
}

func marshalNullableEnvelope(env *security.EncryptedEnvelope) (*string, error) {
	if env == nil {
		return nil, nil
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	s := string(raw)
	return &s, nil
}

func unmarshalNullableEnvelope(raw []byte) (*security.EncryptedEnvelope, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var env security.EncryptedEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	return &env, nil
}

func nowOrUTC(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC()
	}
	return t.UTC()
}

func collectCloned[K comparable, V any](m map[K]V, keep func(V) bool) ([]V, error) {
	out := make([]V, 0)
	for _, v := range m {
		if !keep(v) {
			continue
		}
		cp, err := jsonClone(v)
		if err != nil {
			return nil, err
		}
		out = append(out, cp)
	}
	return out, nil
}

func matchesAuditQuery(ev BizAuditRecord, q AuditQuery) bool {
	return (q.TenantID == "" || ev.TenantID == q.TenantID) &&
		(q.PackID == "" || ev.PackID == q.PackID) &&
		(q.FDEUserID == "" || ev.FDEUserID == q.FDEUserID) &&
		(q.OpID == "" || ev.OpID == q.OpID) &&
		(q.Kind == "" || ev.Kind == q.Kind) &&
		(q.ConfirmTokenID == "" || ev.ConfirmTokenID == q.ConfirmTokenID)
}

func clonePackVersion(rec PackVersionRecord) (PackVersionRecord, error) {
	cp, err := jsonClone(rec)
	if err != nil {
		return PackVersionRecord{}, err
	}
	cp.ArchiveBytes = append([]byte(nil), rec.ArchiveBytes...)
	return cp, nil
}

func anyBlank(vals ...string) bool {
	for _, v := range vals {
		if strings.TrimSpace(v) == "" {
			return true
		}
	}
	return false
}

// NormalizeStringSlice trims, deduplicates, and preserves order of non-empty strings.
func NormalizeStringSlice(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

