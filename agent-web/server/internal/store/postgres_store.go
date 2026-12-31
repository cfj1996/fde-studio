package store

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed postgres_schema.sql
var postgresSchemaSQL string

// PostgresSchemaSQL returns the embedded idempotent DDL for agent_db.
func PostgresSchemaSQL() string {
	return postgresSchemaSQL
}

// PostgresStore is a production PostgreSQL implementation of Store backed by pgxpool.
type PostgresStore struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

var _ Store = (*PostgresStore)(nil)

// OpenPostgresPool opens and pings a pgxpool.Pool for the given DSN.
func OpenPostgresPool(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, fmt.Errorf("%w: database DSN is required", ErrInvalidArgument)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("store: parse postgres DSN: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: connect postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping postgres: %w", err)
	}
	return pool, nil
}

// NewPostgresStore constructs a PostgresStore bound to an existing pgxpool.Pool.
func NewPostgresStore(pool *pgxpool.Pool, now func() time.Time) (*PostgresStore, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: pgxpool.Pool is required", ErrInvalidArgument)
	}
	if now == nil {
		now = time.Now
	}
	return &PostgresStore{pool: pool, now: now}, nil
}

// Pool exposes the underlying pgxpool.Pool for sibling repositories (bff_sessions, biz_sessions).
func (s *PostgresStore) Pool() *pgxpool.Pool {
	return s.pool
}

// EnsureSchema executes the embedded idempotent agent_db DDL.
func (s *PostgresStore) EnsureSchema(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, postgresSchemaSQL); err != nil {
		return fmt.Errorf("store: ensure schema: %w", err)
	}
	return nil
}

// GetOrCreateGlobalThread returns the user's single rolling global assistant thread, creating it if absent.
func (s *PostgresStore) GetOrCreateGlobalThread(ctx context.Context, userID string) (*Thread, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}
	now := s.now().UTC()
	id := newID("thr_global")
	row := s.pool.QueryRow(ctx, `
		INSERT INTO threads (id, user_id, scope_kind, workspace_id, domain, title, summary, status, metadata, created_at, updated_at)
		VALUES ($1, $2, 'global', '', '', 'Assistant', '', 'active', '{}'::jsonb, $3, $3)
		ON CONFLICT (user_id, scope_kind, workspace_id) DO UPDATE
		SET user_id = EXCLUDED.user_id
		RETURNING id, user_id, scope_kind, workspace_id, domain, title, summary, status, metadata, created_at, updated_at`,
		id, userID, now,
	)
	return scanThread(row)
}

// GetOrCreateWorkspaceThread returns the isolated sub-thread bound to (userID, workspaceID).
func (s *PostgresStore) GetOrCreateWorkspaceThread(ctx context.Context, userID, workspaceID, domain, title string) (*Thread, error) {
	userID = strings.TrimSpace(userID)
	workspaceID = strings.TrimSpace(workspaceID)
	if userID == "" || workspaceID == "" {
		return nil, fmt.Errorf("%w: user_id and workspace_id are required for workspace thread", ErrInvalidThreadScope)
	}
	domain = strings.TrimSpace(domain)
	title = strings.TrimSpace(title)
	now := s.now().UTC()
	id := newID("thr_ws")
	row := s.pool.QueryRow(ctx, `
		INSERT INTO threads (id, user_id, scope_kind, workspace_id, domain, title, summary, status, metadata, created_at, updated_at)
		VALUES ($1, $2, 'workspace', $3, $4, $5, '', 'active', '{}'::jsonb, $6, $6)
		ON CONFLICT (user_id, scope_kind, workspace_id) DO UPDATE
		SET domain = CASE WHEN threads.domain = '' AND EXCLUDED.domain <> '' THEN EXCLUDED.domain ELSE threads.domain END,
		    title  = CASE WHEN threads.title  = '' AND EXCLUDED.title  <> '' THEN EXCLUDED.title  ELSE threads.title  END,
		    updated_at = CASE
		        WHEN (threads.domain = '' AND EXCLUDED.domain <> '') OR (threads.title = '' AND EXCLUDED.title <> '')
		        THEN EXCLUDED.updated_at ELSE threads.updated_at END
		RETURNING id, user_id, scope_kind, workspace_id, domain, title, summary, status, metadata, created_at, updated_at`,
		id, userID, workspaceID, domain, title, now,
	)
	return scanThread(row)
}

// GetThread fetches a thread by its ID.
func (s *PostgresStore) GetThread(ctx context.Context, threadID string) (*Thread, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, user_id, scope_kind, workspace_id, domain, title, summary, status, metadata, created_at, updated_at
		FROM threads WHERE id = $1`, strings.TrimSpace(threadID))
	t, err := scanThread(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

// ListThreads lists threads belonging to userID, optionally filtered by scopeKind.
func (s *PostgresStore) ListThreads(ctx context.Context, userID string, scopeKind ThreadScopeKind) ([]*Thread, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}
	var (
		rows pgx.Rows
		err  error
	)
	if scopeKind != "" {
		rows, err = s.pool.Query(ctx, `
			SELECT id, user_id, scope_kind, workspace_id, domain, title, summary, status, metadata, created_at, updated_at
			FROM threads WHERE user_id = $1 AND scope_kind = $2
			ORDER BY updated_at DESC, id ASC`, userID, string(scopeKind))
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id, user_id, scope_kind, workspace_id, domain, title, summary, status, metadata, created_at, updated_at
			FROM threads WHERE user_id = $1
			ORDER BY updated_at DESC, id ASC`, userID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*Thread, 0)
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ArchiveWorkspaceThread marks a workspace sub-thread archived alongside its finalized business document.
func (s *PostgresStore) ArchiveWorkspaceThread(ctx context.Context, userID, workspaceID, summary string) (*Thread, error) {
	now := s.now().UTC()
	row := s.pool.QueryRow(ctx, `
		UPDATE threads
		SET status = 'archived',
		    summary = CASE WHEN $3 <> '' THEN $3 ELSE summary END,
		    updated_at = $4
		WHERE user_id = $1 AND scope_kind = 'workspace' AND workspace_id = $2
		RETURNING id, user_id, scope_kind, workspace_id, domain, title, summary, status, metadata, created_at, updated_at`,
		strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(summary), now,
	)
	t, err := scanThread(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

// AppendMessage appends a message to an existing thread and updates the thread's UpdatedAt timestamp.
func (s *PostgresStore) AppendMessage(ctx context.Context, msg *Message) (*Message, error) {
	if msg == nil || strings.TrimSpace(msg.ThreadID) == "" {
		return nil, fmt.Errorf("%w: thread_id is required", ErrInvalidArgument)
	}
	if msg.Role == "" {
		return nil, fmt.Errorf("%w: message role is required", ErrInvalidArgument)
	}
	cp := cloneMessage(msg)
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("msg")
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = s.now().UTC()
	}
	if cp.Channel == "" {
		cp.Channel = "web"
	}
	tcJSON, err := marshalJSONSlice(cp.ToolCalls)
	if err != nil {
		return nil, err
	}
	arJSON, err := marshalJSONSlice(cp.AssetRefs)
	if err != nil {
		return nil, err
	}
	wrJSON, err := marshalJSONSlice(cp.WorkspaceRefs)
	if err != nil {
		return nil, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `UPDATE threads SET updated_at = $2 WHERE id = $1`, cp.ThreadID, cp.CreatedAt)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO messages (id, thread_id, run_id, role, content, tool_calls, tool_call_id, tool_name, asset_refs, workspace_refs, channel, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		cp.ID, cp.ThreadID, cp.RunID, string(cp.Role), cp.Content, tcJSON, cp.ToolCallID, cp.ToolName, arJSON, wrJSON, cp.Channel, cp.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return cloneMessage(cp), nil
}

// ListMessages returns messages in chronological order (oldest first).
func (s *PostgresStore) ListMessages(ctx context.Context, threadID string, limit int) ([]*Message, error) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return nil, fmt.Errorf("%w: thread_id is required", ErrInvalidArgument)
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM threads WHERE id = $1)`, threadID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}

	var (
		rows pgx.Rows
		err  error
	)
	if limit > 0 {
		rows, err = s.pool.Query(ctx, `
			SELECT id, thread_id, run_id, role, content, tool_calls, tool_call_id, tool_name, asset_refs, workspace_refs, channel, created_at
			FROM (
				SELECT id, thread_id, run_id, role, content, tool_calls, tool_call_id, tool_name, asset_refs, workspace_refs, channel, created_at
				FROM messages WHERE thread_id = $1
				ORDER BY created_at DESC, id DESC LIMIT $2
			) sub
			ORDER BY created_at ASC, id ASC`, threadID, limit)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id, thread_id, run_id, role, content, tool_calls, tool_call_id, tool_name, asset_refs, workspace_refs, channel, created_at
			FROM messages WHERE thread_id = $1
			ORDER BY created_at ASC, id ASC`, threadID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*Message, 0)
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AppendStreamEvent appends an event with a strictly monotonic per-run sequence ID starting at 1.
func (s *PostgresStore) AppendStreamEvent(ctx context.Context, evt *StreamEvent) (*StreamEvent, error) {
	if evt == nil || strings.TrimSpace(evt.RunID) == "" || evt.Type == "" {
		return nil, fmt.Errorf("%w: run_id and type are required", ErrInvalidArgument)
	}
	cp := cloneStreamEvent(evt)
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = s.now().UTC()
	}
	var tcBytes []byte
	if cp.ToolCall != nil {
		var err error
		tcBytes, err = json.Marshal(cp.ToolCall)
		if err != nil {
			return nil, err
		}
	}
	metaBytes, err := marshalJSONObject(cp.Metadata)
	if err != nil {
		return nil, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, cp.RunID); err != nil {
		return nil, err
	}
	var maxSeq int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(seq_id), 0) FROM stream_events WHERE run_id = $1`, cp.RunID).Scan(&maxSeq); err != nil {
		return nil, err
	}
	nextID := maxSeq + 1
	if cp.ID > nextID {
		nextID = cp.ID
	}
	cp.ID = nextID

	_, err = tx.Exec(ctx, `
		INSERT INTO stream_events (run_id, seq_id, thread_id, event_type, delta, tool_call, tool_result, workspace_id, error_text, metadata, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		cp.RunID, cp.ID, cp.ThreadID, string(cp.Type), cp.Delta, tcBytes, cp.ToolResult, cp.WorkspaceID, cp.Error, metaBytes, cp.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return cloneStreamEvent(cp), nil
}

// ListStreamEvents returns all persisted stream events for runID with ID > afterEventID in sequence order.
func (s *PostgresStore) ListStreamEvents(ctx context.Context, runID string, afterEventID int64) ([]*StreamEvent, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return nil, fmt.Errorf("%w: run_id is required", ErrInvalidArgument)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT run_id, seq_id, thread_id, event_type, delta, tool_call, tool_result, workspace_id, error_text, metadata, created_at
		FROM stream_events
		WHERE run_id = $1 AND seq_id > $2
		ORDER BY seq_id ASC`, runID, afterEventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*StreamEvent, 0)
	for rows.Next() {
		ev, err := scanStreamEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// SaveUserMemory inserts or updates a long-term memory record for a user.
func (s *PostgresStore) SaveUserMemory(ctx context.Context, mem *UserMemory) (*UserMemory, error) {
	if mem == nil || strings.TrimSpace(mem.UserID) == "" || strings.TrimSpace(mem.Content) == "" {
		return nil, fmt.Errorf("%w: user_id and content are required", ErrInvalidArgument)
	}
	cp := *mem
	now := s.now().UTC()
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("mem")
	}
	if strings.TrimSpace(cp.Category) == "" {
		cp.Category = "preference"
	}
	if cp.Confidence == 0 {
		cp.Confidence = 1.0
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	row := s.pool.QueryRow(ctx, `
		INSERT INTO user_memories (id, user_id, category, content, source_thread_id, confidence, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE SET
		    category = EXCLUDED.category,
		    content = EXCLUDED.content,
		    source_thread_id = EXCLUDED.source_thread_id,
		    confidence = EXCLUDED.confidence,
		    updated_at = EXCLUDED.updated_at
		RETURNING id, user_id, category, content, source_thread_id, confidence, created_at, updated_at`,
		cp.ID, strings.TrimSpace(cp.UserID), cp.Category, cp.Content, cp.SourceThreadID, cp.Confidence, cp.CreatedAt, cp.UpdatedAt,
	)
	return scanUserMemory(row)
}

// ListUserMemories lists a user's long-term memories ordered by most recently updated first.
func (s *PostgresStore) ListUserMemories(ctx context.Context, userID string, limit int) ([]*UserMemory, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}
	query := `
		SELECT id, user_id, category, content, source_thread_id, confidence, created_at, updated_at
		FROM user_memories WHERE user_id = $1
		ORDER BY updated_at DESC, id ASC`
	var (
		rows pgx.Rows
		err  error
	)
	if limit > 0 {
		rows, err = s.pool.Query(ctx, query+" LIMIT $2", userID, limit)
	} else {
		rows, err = s.pool.Query(ctx, query, userID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*UserMemory, 0)
	for rows.Next() {
		m, err := scanUserMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteUserMemory deletes a memory owned by userID.
func (s *PostgresStore) DeleteUserMemory(ctx context.Context, userID, memoryID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM user_memories WHERE id = $1 AND user_id = $2`, strings.TrimSpace(memoryID), strings.TrimSpace(userID))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
