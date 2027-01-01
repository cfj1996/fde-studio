package bizsession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresTimelineRepo persists unique per-(tenant_id, user_id) timelines and append-only messages in PostgreSQL.
type PostgresTimelineRepo struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

var _ TimelineRepo = (*PostgresTimelineRepo)(nil)

// NewPostgresTimelineRepo constructs a PostgreSQL-backed TimelineRepo.
func NewPostgresTimelineRepo(pool *pgxpool.Pool, now func() time.Time) *PostgresTimelineRepo {
	if pool == nil {
		return nil
	}
	if now == nil {
		now = time.Now
	}
	return &PostgresTimelineRepo{pool: pool, now: now}
}

func (p *PostgresTimelineRepo) GetOrCreateTimeline(ctx context.Context, tenantID, userID string) (*EmployeeTimeline, error) {
	tid, uid := strings.TrimSpace(tenantID), strings.TrimSpace(userID)
	if tid == "" || uid == "" {
		return nil, ErrUnauthorized
	}
	now := p.now().UTC()
	_, err := p.pool.Exec(ctx, `
		INSERT INTO timelines (timeline_id, tenant_id, user_id, focus_by_pack, active_run_id, last_topic_seq, version, updated_at)
		VALUES ($1, $2, $3, '{}'::jsonb, '', 0, 1, $4)
		ON CONFLICT (tenant_id, user_id) DO NOTHING`,
		newID("tl"), tid, uid, now,
	)
	if err != nil {
		return nil, fmt.Errorf("bizsession: ensure timeline: %w", err)
	}
	return p.loadByTenantUser(ctx, tid, uid)
}

func (p *PostgresTimelineRepo) loadByTenantUser(ctx context.Context, tenantID, userID string) (*EmployeeTimeline, error) {
	var (
		tl        EmployeeTimeline
		draftRaw  []byte
		focusRaw  []byte
	)
	err := p.pool.QueryRow(ctx, `
		SELECT timeline_id, tenant_id, user_id, active_draft_ref, focus_by_pack, active_run_id, last_topic_seq, version, updated_at
		FROM timelines WHERE tenant_id = $1 AND user_id = $2`,
		tenantID, userID,
	).Scan(&tl.TimelineID, &tl.TenantID, &tl.UserID, &draftRaw, &focusRaw, &tl.ActiveRunID, &tl.LastTopicSeq, &tl.Version, &tl.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if len(draftRaw) > 0 && string(draftRaw) != "null" {
		var ref TimelineDraftRef
		if err := json.Unmarshal(draftRaw, &ref); err == nil {
			tl.ActiveDraftRef = &ref
		}
	}
	tl.FocusByPack = map[string]*FocusItem{}
	if len(focusRaw) > 0 && string(focusRaw) != "null" {
		_ = json.Unmarshal(focusRaw, &tl.FocusByPack)
	}
	return &tl, nil
}

func (p *PostgresTimelineRepo) UpdateTimelineCAS(ctx context.Context, tl *EmployeeTimeline) error {
	if tl == nil || strings.TrimSpace(tl.TimelineID) == "" {
		return fmt.Errorf("%w: timeline_id is required", ErrBadRequest)
	}
	var draftJSON []byte
	if tl.ActiveDraftRef != nil {
		var err error
		draftJSON, err = json.Marshal(tl.ActiveDraftRef)
		if err != nil {
			return err
		}
	}
	focus := tl.FocusByPack
	if focus == nil {
		focus = map[string]*FocusItem{}
	}
	focusJSON, err := json.Marshal(focus)
	if err != nil {
		return err
	}
	now := p.now().UTC()
	nextVer := tl.Version + 1
	tag, err := p.pool.Exec(ctx, `
		UPDATE timelines
		SET active_draft_ref = $2,
		    focus_by_pack = $3,
		    active_run_id = $4,
		    last_topic_seq = $5,
		    version = $6,
		    updated_at = $7
		WHERE timeline_id = $1 AND version = $8`,
		tl.TimelineID, draftJSON, focusJSON, strings.TrimSpace(tl.ActiveRunID),
		tl.LastTopicSeq, nextVer, now, tl.Version,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrSessionConflict
	}
	tl.Version = nextVer
	tl.UpdatedAt = now
	return nil
}

func (p *PostgresTimelineRepo) AppendMessage(ctx context.Context, msg *TimelineMessage) (*TimelineMessage, error) {
	if msg == nil || strings.TrimSpace(msg.TimelineID) == "" {
		return nil, fmt.Errorf("%w: timeline_id is required", ErrBadRequest)
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var dummy int64
	if err := tx.QueryRow(ctx, `SELECT version FROM timelines WHERE timeline_id = $1 FOR UPDATE`, msg.TimelineID).Scan(&dummy); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var nextSeq int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM timeline_messages WHERE timeline_id = $1`, msg.TimelineID).Scan(&nextSeq); err != nil {
		return nil, err
	}

	out := cloneTimelineMessage(*msg)
	out.Seq = nextSeq
	if strings.TrimSpace(out.MsgID) == "" {
		out.MsgID = newID("msg")
	}
	if strings.TrimSpace(out.OriginChannel) == "" {
		out.OriginChannel = "web"
	}
	if out.CreatedAt.IsZero() {
		out.CreatedAt = p.now().UTC()
	}
	payloadJSON, err := json.Marshal(out.Payload)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO timeline_messages (timeline_id, seq, msg_id, role, kind, origin_channel, pack_id, run_id, payload, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		out.TimelineID, out.Seq, out.MsgID, out.Role, out.Kind,
		out.OriginChannel, out.PackID, out.RunID, payloadJSON, out.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &out, nil
}

func (p *PostgresTimelineRepo) ListMessages(ctx context.Context, timelineID string, beforeSeq, afterSeq int64, limit int) ([]TimelineMessage, bool, int64, error) {
	limit = normalizeTimelineLimit(limit)
	tid := strings.TrimSpace(timelineID)
	var latestSeq int64
	_ = p.pool.QueryRow(ctx, `SELECT COALESCE(MAX(seq), 0) FROM timeline_messages WHERE timeline_id = $1`, tid).Scan(&latestSeq)

	var (
		rows pgx.Rows
		err  error
		asc  bool
	)
	if afterSeq > 0 {
		asc = true
		rows, err = p.pool.Query(ctx, `
			SELECT timeline_id, seq, msg_id, role, kind, origin_channel, pack_id, run_id, payload, created_at
			FROM timeline_messages
			WHERE timeline_id = $1 AND seq > $2
			ORDER BY seq ASC
			LIMIT $3`, tid, afterSeq, limit+1)
	} else if beforeSeq > 0 {
		rows, err = p.pool.Query(ctx, `
			SELECT timeline_id, seq, msg_id, role, kind, origin_channel, pack_id, run_id, payload, created_at
			FROM timeline_messages
			WHERE timeline_id = $1 AND seq < $2
			ORDER BY seq DESC
			LIMIT $3`, tid, beforeSeq, limit+1)
	} else {
		rows, err = p.pool.Query(ctx, `
			SELECT timeline_id, seq, msg_id, role, kind, origin_channel, pack_id, run_id, payload, created_at
			FROM timeline_messages
			WHERE timeline_id = $1
			ORDER BY seq DESC
			LIMIT $2`, tid, limit+1)
	}
	if err != nil {
		return nil, false, latestSeq, err
	}
	defer rows.Close()

	msgs, err := scanTimelineMessages(rows)
	if err != nil {
		return nil, false, latestSeq, err
	}
	hasMore := len(msgs) > limit
	if hasMore {
		msgs = msgs[:limit]
	}
	if !asc {
		reverseMessages(msgs)
	}
	return msgs, hasMore, latestSeq, nil
}

func (p *PostgresTimelineRepo) ListContextMessages(ctx context.Context, timelineID string, afterSeq int64, maxTurns int) ([]TimelineMessage, error) {
	if maxTurns <= 0 || maxTurns > MaxLLMContextTurns {
		maxTurns = MaxLLMContextTurns
	}
	rows, err := p.pool.Query(ctx, `
		SELECT timeline_id, seq, msg_id, role, kind, origin_channel, pack_id, run_id, payload, created_at
		FROM timeline_messages
		WHERE timeline_id = $1 AND seq > $2 AND kind <> $3
		ORDER BY seq DESC
		LIMIT $4`, strings.TrimSpace(timelineID), afterSeq, KindTopicBoundary, maxTurns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs, err := scanTimelineMessages(rows)
	if err != nil {
		return nil, err
	}
	reverseMessages(msgs)
	return msgs, nil
}

func scanTimelineMessages(rows pgx.Rows) ([]TimelineMessage, error) {
	out := make([]TimelineMessage, 0)
	for rows.Next() {
		var m TimelineMessage
		var payloadRaw []byte
		if err := rows.Scan(
			&m.TimelineID, &m.Seq, &m.MsgID, &m.Role, &m.Kind,
			&m.OriginChannel, &m.PackID, &m.RunID, &payloadRaw, &m.CreatedAt,
		); err != nil {
			return nil, err
		}
		m.Payload = map[string]any{}
		if len(payloadRaw) > 0 {
			_ = json.Unmarshal(payloadRaw, &m.Payload)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func reverseMessages(msgs []TimelineMessage) {
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
}
