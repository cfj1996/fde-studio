package storage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// --- 4. PostgresSubmissionStore ---

type persistedWidgetArtifact struct {
	SlotID        string `json:"slot_id"`
	SRIHash       string `json:"sri_hash"`
	GzipSizeBytes int    `json:"gzip_size_bytes"`
	BundleB64     string `json:"bundle_b64"`
}

// PostgresSubmissionStore implements control.SubmissionStore against pack_submissions.
type PostgresSubmissionStore struct {
	pool *pgxpool.Pool
}

var _ control.SubmissionStore = (*PostgresSubmissionStore)(nil)

func (s *PostgresSubmissionStore) CreateSubmission(ctx context.Context, sub control.PackSubmission) (*control.PackSubmission, error) {
	packJSON, err := json.Marshal(sub.Pack)
	if err != nil {
		return nil, err
	}
	widgetsJSON, err := marshalPersistedWidgets(sub.Widgets)
	if err != nil {
		return nil, err
	}
	simJSON, _ := json.Marshal(sub.SimulationSummary)
	if len(simJSON) == 0 || string(simJSON) == "null" {
		simJSON = []byte("{}")
	}
	conflictsJSON, _ := json.Marshal(sub.KnowledgeConflicts)
	if len(conflictsJSON) == 0 || string(conflictsJSON) == "null" {
		conflictsJSON = []byte("[]")
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO pack_submissions (
			submission_id, pack_id, namespace, draft_version, status, submitted_by, submitted_at,
			change_notes, archive_sha256, archive_size_bytes, archive_bytes, pack_json, widgets_json,
			simulation_summary, knowledge_conflicts, formal_version, target_env, reviewed_by, review_reason, reviewed_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11, $12::jsonb, $13::jsonb,
			$14::jsonb, $15::jsonb, $16, $17, $18, $19, $20
		)
	`, sub.SubmissionID, sub.PackID, sub.Namespace, sub.DraftVersion, sub.Status, sub.SubmittedBy, sub.SubmittedAt,
		sub.ChangeNotes, sub.ArchiveSHA256, sub.ArchiveSizeBytes, sub.ArchiveBytes, string(packJSON), string(widgetsJSON),
		string(simJSON), string(conflictsJSON), sub.FormalVersion, sub.TargetEnv, sub.ReviewedBy, sub.ReviewReason, sub.ReviewedAt)
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

func (s *PostgresSubmissionStore) GetSubmission(ctx context.Context, id string) (*control.PackSubmission, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT submission_id, pack_id, namespace, draft_version, status, submitted_by, submitted_at,
			change_notes, archive_sha256, archive_size_bytes, archive_bytes, pack_json, widgets_json,
			simulation_summary, knowledge_conflicts, formal_version, target_env, reviewed_by, review_reason, reviewed_at
		FROM pack_submissions
		WHERE submission_id = $1
	`, id)
	sub, err := scanSubmissionRow(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", control.ErrSubmissionNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

func (s *PostgresSubmissionStore) ListSubmissions(ctx context.Context, status string) ([]control.PackSubmission, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT submission_id, pack_id, namespace, draft_version, status, submitted_by, submitted_at,
			change_notes, archive_sha256, archive_size_bytes, archive_bytes, pack_json, widgets_json,
			simulation_summary, knowledge_conflicts, formal_version, target_env, reviewed_by, review_reason, reviewed_at
		FROM pack_submissions
		WHERE ($1 = '' OR status = $1)
		ORDER BY submitted_at DESC, submission_id ASC
	`, strings.TrimSpace(status))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []control.PackSubmission
	for rows.Next() {
		sub, err := scanSubmissionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

func (s *PostgresSubmissionStore) UpdateSubmission(ctx context.Context, sub control.PackSubmission) (*control.PackSubmission, error) {
	conflictsJSON, _ := json.Marshal(sub.KnowledgeConflicts)
	if len(conflictsJSON) == 0 || string(conflictsJSON) == "null" {
		conflictsJSON = []byte("[]")
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE pack_submissions
		SET status = $2, formal_version = $3, target_env = $4, reviewed_by = $5, review_reason = $6, reviewed_at = $7, knowledge_conflicts = $8::jsonb
		WHERE submission_id = $1
	`, sub.SubmissionID, sub.Status, sub.FormalVersion, sub.TargetEnv, sub.ReviewedBy, sub.ReviewReason, sub.ReviewedAt, string(conflictsJSON))
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, fmt.Errorf("%w: %s", control.ErrSubmissionNotFound, sub.SubmissionID)
	}
	return &sub, nil
}

func marshalPersistedWidgets(widgets []control.SubmissionWidgetArtifact) ([]byte, error) {
	wire := make([]persistedWidgetArtifact, 0, len(widgets))
	for _, w := range widgets {
		wire = append(wire, persistedWidgetArtifact{
			SlotID:        w.SlotID,
			SRIHash:       w.SRIHash,
			GzipSizeBytes: w.GzipSizeBytes,
			BundleB64:     base64.StdEncoding.EncodeToString(w.BundleJS),
		})
	}
	return json.Marshal(wire)
}

func scanSubmissionRow(row rowScanner) (control.PackSubmission, error) {
	var sub control.PackSubmission
	var packBytes, widgetsBytes, simBytes, conflictsBytes []byte
	if err := row.Scan(
		&sub.SubmissionID, &sub.PackID, &sub.Namespace, &sub.DraftVersion, &sub.Status, &sub.SubmittedBy, &sub.SubmittedAt,
		&sub.ChangeNotes, &sub.ArchiveSHA256, &sub.ArchiveSizeBytes, &sub.ArchiveBytes, &packBytes, &widgetsBytes,
		&simBytes, &conflictsBytes, &sub.FormalVersion, &sub.TargetEnv, &sub.ReviewedBy, &sub.ReviewReason, &sub.ReviewedAt,
	); err != nil {
		return control.PackSubmission{}, err
	}
	if len(packBytes) > 0 && string(packBytes) != "{}" && string(packBytes) != "null" {
		var p pack.Pack
		if err := json.Unmarshal(packBytes, &p); err == nil {
			sub.Pack = &p
		}
	}
	if len(widgetsBytes) > 0 {
		var wire []persistedWidgetArtifact
		if err := json.Unmarshal(widgetsBytes, &wire); err == nil && len(wire) > 0 {
			sub.Widgets = make([]control.SubmissionWidgetArtifact, 0, len(wire))
			for _, w := range wire {
				rawJS, _ := base64.StdEncoding.DecodeString(w.BundleB64)
				sub.Widgets = append(sub.Widgets, control.SubmissionWidgetArtifact{
					SlotID:        w.SlotID,
					SRIHash:       w.SRIHash,
					GzipSizeBytes: w.GzipSizeBytes,
					BundleJS:      rawJS,
				})
			}
		}
	}
	if len(simBytes) > 0 && string(simBytes) != "{}" && string(simBytes) != "null" {
		_ = json.Unmarshal(simBytes, &sub.SimulationSummary)
	}
	if len(conflictsBytes) > 0 {
		_ = json.Unmarshal(conflictsBytes, &sub.KnowledgeConflicts)
	}
	return sub, nil
}

// --- 6. PostgresWidgetBundleStore ---

// PostgresWidgetBundleStore implements control.WidgetBundleStore against widget_bundles(tenant_id, env, pack_id, version, slot_id).
type PostgresWidgetBundleStore struct {
	pool     *pgxpool.Pool
	hubEnv   string
	tenantID string
}

var _ control.WidgetBundleStore = (*PostgresWidgetBundleStore)(nil)

func (s *PostgresWidgetBundleStore) PutWidgetBundle(ctx context.Context, b control.WidgetBundle) error {
	createdAt := b.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO widget_bundles (tenant_id, env, pack_id, version, slot_id, bundle_js, sri_hash, gzip_size_bytes, uploaded_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (tenant_id, env, pack_id, version, slot_id) DO UPDATE SET
			bundle_js = EXCLUDED.bundle_js,
			sri_hash = EXCLUDED.sri_hash,
			gzip_size_bytes = EXCLUDED.gzip_size_bytes,
			uploaded_by = EXCLUDED.uploaded_by,
			created_at = EXCLUDED.created_at
	`, defaultTenant(s.tenantID), defaultEnv(s.hubEnv), b.PackID, b.Version, b.SlotID, b.BundleJS, b.SRIHash, b.GzipSizeBytes, b.UploadedBy, createdAt)
	return err
}

func (s *PostgresWidgetBundleStore) GetWidgetBundle(ctx context.Context, packID, version, slotID string) (*control.WidgetBundle, error) {
	var b control.WidgetBundle
	err := s.pool.QueryRow(ctx, `
		SELECT pack_id, version, slot_id, bundle_js, sri_hash, gzip_size_bytes, uploaded_by, created_at
		FROM widget_bundles
		WHERE tenant_id = $1 AND env = $2 AND pack_id = $3 AND version = $4 AND slot_id = $5
	`, defaultTenant(s.tenantID), defaultEnv(s.hubEnv), packID, version, slotID).Scan(&b.PackID, &b.Version, &b.SlotID, &b.BundleJS, &b.SRIHash, &b.GzipSizeBytes, &b.UploadedBy, &b.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s@%s/%s", control.ErrWidgetBundleNotFound, packID, version, slotID)
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// --- 7. PostgresStudioPolicyStore ---

// PostgresStudioPolicyStore implements control.StudioPolicyStore against studio_policies.
type PostgresStudioPolicyStore struct {
	pool *pgxpool.Pool
}

var _ control.StudioPolicyStore = (*PostgresStudioPolicyStore)(nil)

func (s *PostgresStudioPolicyStore) GetStudioPolicy(ctx context.Context) (*control.StudioPolicy, error) {
	var p control.StudioPolicy
	err := s.pool.QueryRow(ctx, `
		SELECT policy_id, allow_personal_byo_key, signature, updated_by, updated_at
		FROM studio_policies
		WHERE policy_id = 'default'
	`).Scan(&p.PolicyID, &p.AllowPersonalBYOKey, &p.Signature, &p.UpdatedBy, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *PostgresStudioPolicyStore) UpsertStudioPolicy(ctx context.Context, p control.StudioPolicy) error {
	if p.PolicyID == "" {
		p.PolicyID = "default"
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO studio_policies (policy_id, allow_personal_byo_key, signature, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (policy_id) DO UPDATE SET
			allow_personal_byo_key = EXCLUDED.allow_personal_byo_key,
			signature = EXCLUDED.signature,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
	`, p.PolicyID, p.AllowPersonalBYOKey, p.Signature, p.UpdatedBy, p.UpdatedAt)
	return err
}
