package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// SaveAutomation creates or updates a cloud scheduled automation.
func (s *PostgresStore) SaveAutomation(ctx context.Context, auto *Automation) (*Automation, error) {
	if auto == nil || strings.TrimSpace(auto.UserID) == "" || strings.TrimSpace(auto.Name) == "" ||
		strings.TrimSpace(auto.CronExpr) == "" || strings.TrimSpace(auto.Prompt) == "" {
		return nil, fmt.Errorf("%w: user_id, name, cron_expr, and prompt are required", ErrInvalidArgument)
	}
	if auto.NotifyChannel != "" && !ValidIMChannelType(auto.NotifyChannel) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidIMChannelType, auto.NotifyChannel)
	}
	cp := cloneAutomation(auto)
	now := s.now().UTC()
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("auto")
	}
	if strings.TrimSpace(cp.Timezone) == "" {
		cp.Timezone = "UTC"
	}
	if cp.Status == "" {
		cp.Status = AutomationStatusActive
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now

	row := s.pool.QueryRow(ctx, `
		INSERT INTO automations (id, user_id, name, description, cron_expr, timezone, domain, prompt, capability_hint, status, pause_reason, notify_channel, last_run_at, next_run_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		ON CONFLICT (id) DO UPDATE SET
		    name = EXCLUDED.name, description = EXCLUDED.description, cron_expr = EXCLUDED.cron_expr,
		    timezone = EXCLUDED.timezone, domain = EXCLUDED.domain, prompt = EXCLUDED.prompt,
		    capability_hint = EXCLUDED.capability_hint, status = EXCLUDED.status,
		    pause_reason = EXCLUDED.pause_reason, notify_channel = EXCLUDED.notify_channel,
		    last_run_at = EXCLUDED.last_run_at, next_run_at = EXCLUDED.next_run_at,
		    updated_at = EXCLUDED.updated_at
		RETURNING id, user_id, name, description, cron_expr, timezone, domain, prompt, capability_hint, status, pause_reason, notify_channel, last_run_at, next_run_at, created_at, updated_at`,
		cp.ID, strings.TrimSpace(cp.UserID), cp.Name, cp.Description, cp.CronExpr, cp.Timezone, cp.Domain,
		cp.Prompt, cp.CapabilityHint, string(cp.Status), cp.PauseReason, string(cp.NotifyChannel),
		cp.LastRunAt, cp.NextRunAt, cp.CreatedAt, cp.UpdatedAt,
	)
	return scanAutomation(row)
}

// GetAutomation retrieves an automation by ID.
func (s *PostgresStore) GetAutomation(ctx context.Context, automationID string) (*Automation, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, user_id, name, description, cron_expr, timezone, domain, prompt, capability_hint, status, pause_reason, notify_channel, last_run_at, next_run_at, created_at, updated_at
		FROM automations WHERE id = $1`, strings.TrimSpace(automationID))
	a, err := scanAutomation(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// ListAutomations returns all automations owned by userID.
func (s *PostgresStore) ListAutomations(ctx context.Context, userID string) ([]*Automation, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, name, description, cron_expr, timezone, domain, prompt, capability_hint, status, pause_reason, notify_channel, last_run_at, next_run_at, created_at, updated_at
		FROM automations WHERE user_id = $1 ORDER BY id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectAutomations(rows)
}

// ListActiveAutomations returns all automations currently in active status across all users.
func (s *PostgresStore) ListActiveAutomations(ctx context.Context) ([]*Automation, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, name, description, cron_expr, timezone, domain, prompt, capability_hint, status, pause_reason, notify_channel, last_run_at, next_run_at, created_at, updated_at
		FROM automations WHERE status = 'active' ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectAutomations(rows)
}

// UpdateAutomationStatus updates an automation's status and pause_reason.
func (s *PostgresStore) UpdateAutomationStatus(ctx context.Context, automationID string, status AutomationStatus, pauseReason string) (*Automation, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE automations SET status = $2, pause_reason = $3, updated_at = $4
		WHERE id = $1
		RETURNING id, user_id, name, description, cron_expr, timezone, domain, prompt, capability_hint, status, pause_reason, notify_channel, last_run_at, next_run_at, created_at, updated_at`,
		strings.TrimSpace(automationID), string(status), strings.TrimSpace(pauseReason), s.now().UTC(),
	)
	a, err := scanAutomation(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// SaveAutomationRun persists or updates an execution run for (automation_id, time_slot).
func (s *PostgresStore) SaveAutomationRun(ctx context.Context, run *AutomationRun) (*AutomationRun, error) {
	if run == nil || strings.TrimSpace(run.AutomationID) == "" || strings.TrimSpace(run.TimeSlot) == "" {
		return nil, fmt.Errorf("%w: automation_id and time_slot are required", ErrInvalidArgument)
	}
	cp := cloneAutomationRun(run)
	if cp.StartedAt.IsZero() {
		cp.StartedAt = s.now().UTC()
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var ownerID string
	if err := tx.QueryRow(ctx, `SELECT user_id FROM automations WHERE id = $1`, cp.AutomationID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if cp.UserID == "" {
		cp.UserID = ownerID
	}

	var existingID string
	err = tx.QueryRow(ctx, `SELECT id FROM automation_runs WHERE automation_id = $1 AND time_slot = $2`, cp.AutomationID, cp.TimeSlot).Scan(&existingID)
	if err == nil {
		if cp.ID != "" && cp.ID != existingID {
			return nil, fmt.Errorf("%w: run already recorded for slot %s", ErrConflict, cp.TimeSlot)
		}
		cp.ID = existingID
		_, err = tx.Exec(ctx, `
			UPDATE automation_runs
			SET status = $2, summary = $3, findings_count = $4, workspace_id = $5, inbox_item_id = $6, error_message = $7, finished_at = $8
			WHERE id = $1`,
			cp.ID, string(cp.Status), cp.Summary, cp.FindingsCount, cp.WorkspaceID, cp.InboxItemID, cp.ErrorMessage, cp.FinishedAt,
		)
	} else if errors.Is(err, pgx.ErrNoRows) {
		if strings.TrimSpace(cp.ID) == "" {
			cp.ID = newID("arun")
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO automation_runs (id, automation_id, user_id, time_slot, status, summary, findings_count, workspace_id, inbox_item_id, error_message, started_at, finished_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			cp.ID, cp.AutomationID, cp.UserID, cp.TimeSlot, string(cp.Status), cp.Summary, cp.FindingsCount,
			cp.WorkspaceID, cp.InboxItemID, cp.ErrorMessage, cp.StartedAt, cp.FinishedAt,
		)
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE automations SET last_run_at = $2, updated_at = $3 WHERE id = $1`, cp.AutomationID, cp.StartedAt, s.now().UTC()); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return cloneAutomationRun(cp), nil
}

// ListAutomationRuns lists runs for an automation ordered newest-first.
func (s *PostgresStore) ListAutomationRuns(ctx context.Context, automationID string, limit int) ([]*AutomationRun, error) {
	automationID = strings.TrimSpace(automationID)
	if automationID == "" {
		return nil, fmt.Errorf("%w: automation_id is required", ErrInvalidArgument)
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM automations WHERE id = $1)`, automationID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	query := `
		SELECT id, automation_id, user_id, time_slot, status, summary, findings_count, workspace_id, inbox_item_id, error_message, started_at, finished_at
		FROM automation_runs WHERE automation_id = $1 ORDER BY started_at DESC, id DESC`
	var (
		rows pgx.Rows
		err  error
	)
	if limit > 0 {
		rows, err = s.pool.Query(ctx, query+" LIMIT $2", automationID, limit)
	} else {
		rows, err = s.pool.Query(ctx, query, automationID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*AutomationRun, 0)
	for rows.Next() {
		r, err := scanAutomationRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateInboxItem creates a new Triage Inbox item for a user.
func (s *PostgresStore) CreateInboxItem(ctx context.Context, item *InboxItem) (*InboxItem, error) {
	if item == nil || strings.TrimSpace(item.UserID) == "" || strings.TrimSpace(item.Title) == "" || item.Kind == "" {
		return nil, fmt.Errorf("%w: user_id, kind, and title are required", ErrInvalidArgument)
	}
	cp := cloneInboxItem(item)
	now := s.now().UTC()
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("inbox")
	}
	if cp.Status == "" {
		cp.Status = InboxStatusUnread
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	payloadJSON, err := marshalJSONObject(cp.Payload)
	if err != nil {
		return nil, err
	}
	row := s.pool.QueryRow(ctx, `
		INSERT INTO inbox_items (id, user_id, kind, title, summary, status, workspace_id, thread_id, automation_id, automation_run_id, deep_link, payload, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING id, user_id, kind, title, summary, status, workspace_id, thread_id, automation_id, automation_run_id, deep_link, payload, created_at, updated_at`,
		cp.ID, strings.TrimSpace(cp.UserID), string(cp.Kind), cp.Title, cp.Summary, string(cp.Status),
		cp.WorkspaceID, cp.ThreadID, cp.AutomationID, cp.AutomationRunID, cp.DeepLink, payloadJSON, cp.CreatedAt, cp.UpdatedAt,
	)
	return scanInboxItem(row)
}

// GetInboxItem retrieves an inbox item by ID.
func (s *PostgresStore) GetInboxItem(ctx context.Context, itemID string) (*InboxItem, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, user_id, kind, title, summary, status, workspace_id, thread_id, automation_id, automation_run_id, deep_link, payload, created_at, updated_at
		FROM inbox_items WHERE id = $1`, strings.TrimSpace(itemID))
	it, err := scanInboxItem(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return it, err
}

// ListInboxItems lists a user's inbox items newest-first, optionally filtered by status.
func (s *PostgresStore) ListInboxItems(ctx context.Context, userID string, status InboxItemStatus) ([]*InboxItem, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user_id is required", ErrInvalidArgument)
	}
	var (
		rows pgx.Rows
		err  error
	)
	if status != "" {
		rows, err = s.pool.Query(ctx, `
			SELECT id, user_id, kind, title, summary, status, workspace_id, thread_id, automation_id, automation_run_id, deep_link, payload, created_at, updated_at
			FROM inbox_items WHERE user_id = $1 AND status = $2 ORDER BY created_at DESC, id DESC`, userID, string(status))
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id, user_id, kind, title, summary, status, workspace_id, thread_id, automation_id, automation_run_id, deep_link, payload, created_at, updated_at
			FROM inbox_items WHERE user_id = $1 ORDER BY created_at DESC, id DESC`, userID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*InboxItem, 0)
	for rows.Next() {
		it, err := scanInboxItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// UpdateInboxItemStatus transitions the status of a user's inbox item.
func (s *PostgresStore) UpdateInboxItemStatus(ctx context.Context, userID, itemID string, status InboxItemStatus) (*InboxItem, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE inbox_items SET status = $3, updated_at = $4
		WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, kind, title, summary, status, workspace_id, thread_id, automation_id, automation_run_id, deep_link, payload, created_at, updated_at`,
		strings.TrimSpace(itemID), strings.TrimSpace(userID), string(status), s.now().UTC(),
	)
	it, err := scanInboxItem(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return it, err
}

// SaveIMChannelConfig stores a two-way long-connection IM channel configuration.
func (s *PostgresStore) SaveIMChannelConfig(ctx context.Context, cfg *IMChannelConfig) (*IMChannelConfig, error) {
	if cfg == nil || strings.TrimSpace(cfg.AppID) == "" || strings.TrimSpace(cfg.Name) == "" {
		return nil, fmt.Errorf("%w: name and app_id are required", ErrInvalidArgument)
	}
	if !ValidIMChannelType(cfg.ChannelType) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidIMChannelType, cfg.ChannelType)
	}
	cp := cloneIMChannelConfig(cfg)
	now := s.now().UTC()
	if strings.TrimSpace(cp.TenantID) == "" {
		cp.TenantID = "default"
	}
	if strings.TrimSpace(cp.ID) == "" {
		cp.ID = newID("imcfg")
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	optsJSON, err := marshalJSONObject(cp.Options)
	if err != nil {
		return nil, err
	}
	row := s.pool.QueryRow(ctx, `
		INSERT INTO im_channel_configs (id, tenant_id, channel_type, name, enabled, app_id, bot_id, secret_ref, ws_endpoint, options, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO UPDATE SET
		    tenant_id = EXCLUDED.tenant_id, channel_type = EXCLUDED.channel_type, name = EXCLUDED.name,
		    enabled = EXCLUDED.enabled, app_id = EXCLUDED.app_id, bot_id = EXCLUDED.bot_id,
		    secret_ref = EXCLUDED.secret_ref, ws_endpoint = EXCLUDED.ws_endpoint,
		    options = EXCLUDED.options, updated_at = EXCLUDED.updated_at
		RETURNING id, tenant_id, channel_type, name, enabled, app_id, bot_id, secret_ref, ws_endpoint, options, created_at, updated_at`,
		cp.ID, cp.TenantID, string(cp.ChannelType), cp.Name, cp.Enabled, cp.AppID, cp.BotID, cp.SecretRef, cp.WSEndpoint, optsJSON, cp.CreatedAt, cp.UpdatedAt,
	)
	return scanIMChannelConfig(row)
}

// GetIMChannelConfig retrieves an IM channel configuration by ID.
func (s *PostgresStore) GetIMChannelConfig(ctx context.Context, configID string) (*IMChannelConfig, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, tenant_id, channel_type, name, enabled, app_id, bot_id, secret_ref, ws_endpoint, options, created_at, updated_at
		FROM im_channel_configs WHERE id = $1`, strings.TrimSpace(configID))
	c, err := scanIMChannelConfig(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// ListIMChannelConfigs returns IM channel configs optionally filtered by channelType and enabled status.
func (s *PostgresStore) ListIMChannelConfigs(ctx context.Context, channelType IMChannelType, enabledOnly bool) ([]*IMChannelConfig, error) {
	if channelType != "" && !ValidIMChannelType(channelType) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidIMChannelType, channelType)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, tenant_id, channel_type, name, enabled, app_id, bot_id, secret_ref, ws_endpoint, options, created_at, updated_at
		FROM im_channel_configs
		WHERE ($1 = '' OR channel_type = $1) AND (NOT $2 OR enabled = TRUE)
		ORDER BY id ASC`, string(channelType), enabledOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*IMChannelConfig, 0)
	for rows.Next() {
		c, err := scanIMChannelConfig(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteIMChannelConfig deletes an IM channel configuration by ID.
func (s *PostgresStore) DeleteIMChannelConfig(ctx context.Context, configID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM im_channel_configs WHERE id = $1`, strings.TrimSpace(configID))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
