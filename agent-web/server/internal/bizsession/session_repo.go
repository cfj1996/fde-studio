package bizsession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const maxCachedBizSessions = 2048

// SessionSnapshot is the durable JSON-serializable state of a BizPack conversation session.
type SessionSnapshot struct {
	ID                  string                  `json:"id"`
	Version             int64                   `json:"version"`
	UserID              string                  `json:"user_id"`
	TenantID            string                  `json:"tenant_id"`
	PackID              string                  `json:"pack_id"`
	PackVersion         string                  `json:"pack_version"`
	Slot                string                  `json:"slot"`
	UpstreamUserID      string                  `json:"upstream_user_id,omitempty"`
	Degraded            bool                    `json:"degraded"`
	OAuthRequired       bool                    `json:"oauth_required"`
	Operations          []OperationSummary      `json:"operations,omitempty"`
	ActiveFocus         *FocusItem              `json:"active_focus,omitempty"`
	ActiveDraft         *DraftView              `json:"active_draft,omitempty"`
	PendingDisambigOpID string                  `json:"pending_disambig_op_id,omitempty"`
	PendingCandidates   []DisambiguateCandidate `json:"pending_candidates,omitempty"`
	Messages            []BizSessionMessage     `json:"messages"`
	UpdatedAt           time.Time               `json:"updated_at"`
}

// SessionRepo persists BizSession snapshots with optimistic concurrency control across replicas.
type SessionRepo interface {
	Save(ctx context.Context, snap *SessionSnapshot) error
	Load(ctx context.Context, sessionID string) (*SessionSnapshot, error)
	Delete(ctx context.Context, sessionID string) error
}

// MemorySessionRepo is a thread-safe in-memory SessionRepo with optimistic version checks for tests.
type MemorySessionRepo struct {
	mu       sync.RWMutex
	rows     map[string][]byte
	versions map[string]int64
}

var _ SessionRepo = (*MemorySessionRepo)(nil)

// NewMemorySessionRepo constructs an in-memory SessionRepo backed by JSON snapshots.
func NewMemorySessionRepo() *MemorySessionRepo {
	return &MemorySessionRepo{
		rows:     make(map[string][]byte),
		versions: make(map[string]int64),
	}
}

func (m *MemorySessionRepo) Save(_ context.Context, snap *SessionSnapshot) error {
	if snap == nil || strings.TrimSpace(snap.ID) == "" {
		return fmt.Errorf("%w: session snapshot id is required", ErrBadRequest)
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	curVer, exists := m.versions[snap.ID]
	if exists && snap.Version > 0 && curVer != snap.Version {
		return ErrSessionConflict
	}
	nextVer := curVer + 1
	if nextVer <= 0 {
		nextVer = 1
	}
	snap.Version = nextVer
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	m.rows[snap.ID] = raw
	m.versions[snap.ID] = nextVer
	return nil
}

func (m *MemorySessionRepo) Load(_ context.Context, sessionID string) (*SessionSnapshot, error) {
	m.mu.RLock()
	raw, ok := m.rows[strings.TrimSpace(sessionID)]
	ver := m.versions[strings.TrimSpace(sessionID)]
	m.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	var snap SessionSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, err
	}
	snap.Version = ver
	return &snap, nil
}

func (m *MemorySessionRepo) Delete(_ context.Context, sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	m.mu.Lock()
	delete(m.rows, sid)
	delete(m.versions, sid)
	m.mu.Unlock()
	return nil
}

// PostgresSessionRepo persists BizSession snapshots in PostgreSQL with optimistic version CAS.
type PostgresSessionRepo struct {
	pool *pgxpool.Pool
}

var _ SessionRepo = (*PostgresSessionRepo)(nil)

// NewPostgresSessionRepo constructs a PostgreSQL-backed SessionRepo.
func NewPostgresSessionRepo(pool *pgxpool.Pool) *PostgresSessionRepo {
	if pool == nil {
		return nil
	}
	return &PostgresSessionRepo{pool: pool}
}

func (p *PostgresSessionRepo) Save(ctx context.Context, snap *SessionSnapshot) error {
	if snap == nil || strings.TrimSpace(snap.ID) == "" {
		return fmt.Errorf("%w: session snapshot id is required", ErrBadRequest)
	}
	tenantID := strings.TrimSpace(snap.TenantID)
	if tenantID == "" {
		tenantID = "default"
	}
	updatedAt := snap.UpdatedAt.UTC()
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}

	expectedVer := snap.Version
	nextVer := expectedVer + 1
	if nextVer <= 0 {
		nextVer = 1
	}
	snap.Version = nextVer
	raw, err := json.Marshal(snap)
	if err != nil {
		snap.Version = expectedVer
		return err
	}

	if expectedVer <= 0 {
		_, err = p.pool.Exec(ctx, `
			INSERT INTO biz_sessions (id, tenant_id, user_id, pack_id, version, snapshot, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
			ON CONFLICT (id) DO UPDATE SET
			    tenant_id = EXCLUDED.tenant_id,
			    user_id = EXCLUDED.user_id,
			    pack_id = EXCLUDED.pack_id,
			    version = biz_sessions.version + 1,
			    snapshot = EXCLUDED.snapshot,
			    updated_at = EXCLUDED.updated_at`,
			snap.ID, tenantID, strings.TrimSpace(snap.UserID), strings.TrimSpace(snap.PackID), nextVer, raw, updatedAt,
		)
		if err != nil {
			snap.Version = expectedVer
		}
		return err
	}

	tag, err := p.pool.Exec(ctx, `
		UPDATE biz_sessions
		SET tenant_id = $2,
		    user_id = $3,
		    pack_id = $4,
		    version = $5,
		    snapshot = $6,
		    updated_at = $7
		WHERE id = $1 AND version = $8`,
		snap.ID, tenantID, strings.TrimSpace(snap.UserID), strings.TrimSpace(snap.PackID), nextVer, raw, updatedAt, expectedVer,
	)
	if err != nil {
		snap.Version = expectedVer
		return err
	}
	if tag.RowsAffected() == 0 {
		snap.Version = expectedVer
		return ErrSessionConflict
	}
	return nil
}

func (p *PostgresSessionRepo) Load(ctx context.Context, sessionID string) (*SessionSnapshot, error) {
	var raw []byte
	var ver int64
	err := p.pool.QueryRow(ctx, `SELECT snapshot, version FROM biz_sessions WHERE id = $1`, strings.TrimSpace(sessionID)).Scan(&raw, &ver)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var snap SessionSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, err
	}
	snap.Version = ver
	return &snap, nil
}

func (p *PostgresSessionRepo) Delete(ctx context.Context, sessionID string) error {
	_, err := p.pool.Exec(ctx, `DELETE FROM biz_sessions WHERE id = $1`, strings.TrimSpace(sessionID))
	return err
}

func toSnapshotLocked(rec *sessionRecord, updatedAt time.Time) *SessionSnapshot {
	msgs := make([]BizSessionMessage, len(rec.messages))
	copy(msgs, rec.messages)
	ops := make([]OperationSummary, len(rec.operations))
	copy(ops, rec.operations)
	return &SessionSnapshot{
		ID:                  rec.id,
		Version:             rec.version,
		UserID:              rec.userID,
		TenantID:            rec.tenantID,
		PackID:              rec.packID,
		PackVersion:         rec.packVersion,
		Slot:                rec.slot,
		UpstreamUserID:      rec.upstreamUserID,
		Degraded:            rec.degraded,
		OAuthRequired:       rec.oauthRequired,
		Operations:          ops,
		ActiveFocus:         rec.activeFocus,
		ActiveDraft:         rec.activeDraft,
		PendingDisambigOpID: rec.pendingDisambigOpID,
		PendingCandidates:   cloneCandidates(rec.pendingCandidates),
		Messages:            msgs,
		UpdatedAt:           updatedAt.UTC(),
	}
}

func applySnapshotLocked(rec *sessionRecord, snap *SessionSnapshot) {
	msgs := make([]BizSessionMessage, len(snap.Messages))
	copy(msgs, snap.Messages)
	ops := make([]OperationSummary, len(snap.Operations))
	copy(ops, snap.Operations)
	rec.version = snap.Version
	rec.userID = snap.UserID
	rec.tenantID = snap.TenantID
	rec.packID = snap.PackID
	rec.packVersion = snap.PackVersion
	rec.slot = snap.Slot
	rec.upstreamUserID = snap.UpstreamUserID
	rec.degraded = snap.Degraded
	rec.oauthRequired = snap.OAuthRequired
	rec.operations = ops
	rec.activeFocus = snap.ActiveFocus
	rec.activeDraft = snap.ActiveDraft
	rec.pendingDisambigOpID = snap.PendingDisambigOpID
	rec.pendingCandidates = cloneCandidates(snap.PendingCandidates)
	rec.messages = msgs
}

func recordFromSnapshot(snap *SessionSnapshot) *sessionRecord {
	rec := &sessionRecord{id: snap.ID}
	applySnapshotLocked(rec, snap)
	return rec
}

func (o *Orchestrator) evictSessionsLocked() {
	if len(o.sessions) < maxCachedBizSessions {
		return
	}
	// Evict oldest quarter when cap reached; SessionRepo remains authoritative.
	drop := len(o.sessions) / 4
	for k := range o.sessions {
		delete(o.sessions, k)
		drop--
		if drop <= 0 {
			break
		}
	}
}
