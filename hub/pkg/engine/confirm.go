package engine

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// UnknownValueLabel is the mandatory display label when a pre-change field value is nil or unverified.
// It must never be coerced to "0".
const UnknownValueLabel = "未设置/未核实"

// MinConfirmSecretBytes is the minimum HMAC key size required for confirm_token signing.
const MinConfirmSecretBytes = 32

// ConfirmRecordStatus tracks the single-use CAS lifecycle of a server-issued confirm_token.
type ConfirmRecordStatus string

const (
	ConfirmStatusPending   ConfirmRecordStatus = "PENDING"
	ConfirmStatusExecuting ConfirmRecordStatus = "EXECUTING"
	ConfirmStatusFinished  ConfirmRecordStatus = "FINISHED"
)

// DiffRow represents one authoritative before/after change item shown in the conversation stream.
type DiffRow struct {
	SectionAspect string `json:"section_aspect"`
	Field         string `json:"field"`
	Label         string `json:"label"`
	Before        string `json:"before"`
	After         string `json:"after"`
	HighRisk      bool   `json:"high_risk"`
	RiskReason    string `json:"risk_reason,omitempty"`
}

// ConfirmMessage is the authoritative conversation confirmation card bound to a single-use confirm_token.
type ConfirmMessage struct {
	DraftID          string         `json:"draft_id"`
	DraftRevision    int64          `json:"draft_revision"`
	ConfirmToken     string         `json:"confirm_token"`
	ExpiresAt        time.Time      `json:"expires_at"`
	SummaryTitle     string         `json:"summary_title"`
	Rows             []DiffRow      `json:"rows"`
	CanonicalPayload map[string]any `json:"canonical_payload"`
	HasHighRisk      bool           `json:"has_high_risk"`
}

// ConfirmRecord is the server-side persisted single-use state for a confirm_token.
type ConfirmRecord struct {
	TokenID          string              `json:"token_id"`
	TenantID         string              `json:"tenant_id"`
	UserID           string              `json:"user_id"`
	UpstreamUser     string              `json:"upstream_user,omitempty"`
	SessionID        string              `json:"session_id"`
	PolicyEpoch      int64               `json:"policy_epoch"`
	PackID           string              `json:"pack_id"`
	PackDigest       string              `json:"pack_digest"`
	BundleDigest     string              `json:"bundle_digest"`
	OperationDigests map[string]string   `json:"operation_digests"`
	DraftID          string              `json:"draft_id"`
	DraftRevision    int64               `json:"draft_revision"`
	ExpiresAt        time.Time           `json:"expires_at"`
	Status           ConfirmRecordStatus `json:"status"`
	FinalDraftStatus DraftStatus         `json:"final_draft_status,omitempty"`
}

// ConfirmStore provides atomic single-use persistence for confirm_token records.
type ConfirmStore interface {
	SavePending(ctx context.Context, rec ConfirmRecord) error
	ClaimForExecution(ctx context.Context, tokenID string) (ConfirmRecord, error)
	MarkFinished(ctx context.Context, tokenID string, status DraftStatus) error
}

type memoryConfirmStore struct {
	mu      sync.Mutex
	records map[string]ConfirmRecord
}

// NewMemoryConfirmStore returns a concurrency-safe in-memory ConfirmStore for tests and Studio runs.
func NewMemoryConfirmStore() ConfirmStore {
	return &memoryConfirmStore{records: make(map[string]ConfirmRecord)}
}

func (s *memoryConfirmStore) SavePending(_ context.Context, rec ConfirmRecord) error {
	if strings.TrimSpace(rec.TokenID) == "" {
		return errors.New("engine: confirm record token_id must not be empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.records[rec.TokenID]; exists {
		return fmt.Errorf("engine: confirm token %q already exists", rec.TokenID)
	}
	cp := cloneConfirmRecord(rec)
	cp.Status = ConfirmStatusPending
	s.records[rec.TokenID] = cp
	return nil
}

func (s *memoryConfirmStore) ClaimForExecution(_ context.Context, tokenID string) (ConfirmRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[tokenID]
	if !ok {
		return ConfirmRecord{}, fmt.Errorf("engine: confirm token %q not found", tokenID)
	}
	if rec.Status != ConfirmStatusPending {
		return ConfirmRecord{}, fmt.Errorf("engine: confirm token %q already claimed (status=%s)", tokenID, rec.Status)
	}
	rec.Status = ConfirmStatusExecuting
	s.records[tokenID] = rec
	return cloneConfirmRecord(rec), nil
}

func (s *memoryConfirmStore) MarkFinished(_ context.Context, tokenID string, status DraftStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[tokenID]
	if !ok {
		return fmt.Errorf("engine: confirm token %q not found", tokenID)
	}
	rec.Status = ConfirmStatusFinished
	rec.FinalDraftStatus = status
	s.records[tokenID] = rec
	return nil
}

// ConfirmManager builds authoritative conversation diffs and issues/verifies single-use
// HMAC-SHA256 confirm_tokens locked to principal, pack/operation digests, policy epoch, and revision.
type ConfirmManager struct {
	pack        *bizpack.Pack
	digests     bizpack.Digests
	secret      []byte
	ttl         time.Duration
	store       ConfirmStore
	now         func() time.Time
	opsByID     map[string]*bizpack.Operation
	sharedTypes map[string]bizpack.SchemaDef
}

// NewConfirmManager constructs a ConfirmManager, enforcing >= 32-byte secret, non-nil pack/store, and positive TTL.
func NewConfirmManager(p *bizpack.Pack, digests bizpack.Digests, secret []byte, ttl time.Duration, store ConfirmStore, now func() time.Time) (*ConfirmManager, error) {
	if p == nil {
		return nil, errors.New("engine: pack must not be nil")
	}
	if len(secret) < MinConfirmSecretBytes {
		return nil, fmt.Errorf("engine: confirm secret must be at least %d bytes, got %d", MinConfirmSecretBytes, len(secret))
	}
	if ttl <= 0 {
		return nil, fmt.Errorf("engine: confirm ttl must be positive, got %s", ttl)
	}
	if store == nil {
		return nil, errors.New("engine: confirm store must not be nil")
	}
	if now == nil {
		now = time.Now
	}
	digCopy := digests
	digCopy.OperationDigests = cloneStringMap(digests.OperationDigests)
	m := &ConfirmManager{
		pack:        p,
		digests:     digCopy,
		secret:      append([]byte(nil), secret...),
		ttl:         ttl,
		store:       store,
		now:         now,
		opsByID:     make(map[string]*bizpack.Operation, len(p.Operations)),
		sharedTypes: make(map[string]bizpack.SchemaDef),
	}
	for i := range p.Operations {
		op := p.Operations[i]
		m.opsByID[op.ID] = &op
	}
	for _, s := range p.Shared {
		for name, def := range s.Types {
			m.sharedTypes[bizpack.SharedCanonicalID(s.ID, name)] = def
		}
	}
	return m, nil
}

type confirmTokenClaims struct {
	TokenID       string       `json:"tid"`
	TenantID      string       `json:"ten"`
	UserID        string       `json:"uid"`
	SessionID     string       `json:"sid"`
	PolicyEpoch   int64        `json:"pe"`
	PackID        string       `json:"pid"`
	PackDigest    string       `json:"pd"`
	BundleDigest  string       `json:"bd"`
	OpDigests     []opDigestKV `json:"ops"`
	DraftID       string       `json:"did"`
	DraftRevision int64        `json:"rev"`
	ExpiresAtNano int64        `json:"exp"`
}

type opDigestKV struct {
	OpID   string `json:"op"`
	Digest string `json:"d"`
}

// BuildConfirmMessage generates an authoritative conversation diff card and saves a single-use
// HMAC-signed confirm_token bound to the draft's exact revision and operation digests.
func (m *ConfirmManager) BuildConfirmMessage(ctx context.Context, principal Principal, draft *SessionPlanDraft) (*ConfirmMessage, error) {
	if err := m.validateDraftForConfirm(principal, draft); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opDigests, err := m.collectDraftOpDigests(draft, m.digests)
	if err != nil {
		return nil, err
	}
	rows, payload, summaryTitle, hasHighRisk := m.buildConfirmDiffAndPayload(draft)
	tokenID, err := newConfirmTokenID()
	if err != nil {
		return nil, err
	}
	expiresAt := m.now().UTC().Add(m.ttl)
	claims := m.buildTokenClaims(tokenID, principal, draft, opDigests, expiresAt)
	signedToken, err := m.signToken(claims)
	if err != nil {
		return nil, err
	}
	rec := ConfirmRecord{
		TokenID:          tokenID,
		TenantID:         principal.TenantID,
		UserID:           principal.FDEUserID,
		UpstreamUser:     principal.UpstreamUser,
		SessionID:        principal.SessionID,
		PolicyEpoch:      principal.PolicyEpoch,
		PackID:           m.pack.Manifest.ID,
		PackDigest:       m.digests.SemanticDigest,
		BundleDigest:     m.digests.BundleDigest,
		OperationDigests: opDigests,
		DraftID:          draft.ID,
		DraftRevision:    draft.Revision,
		ExpiresAt:        expiresAt,
		Status:           ConfirmStatusPending,
	}
	if err := m.store.SavePending(ctx, rec); err != nil {
		return nil, fmt.Errorf("engine: save pending confirm_token: %w", err)
	}
	draft.Status = DraftAwaitingConfirm
	return &ConfirmMessage{
		DraftID:          draft.ID,
		DraftRevision:    draft.Revision,
		ConfirmToken:     signedToken,
		ExpiresAt:        expiresAt,
		SummaryTitle:     summaryTitle,
		Rows:             rows,
		CanonicalPayload: payload,
		HasHighRisk:      hasHighRisk,
	}, nil
}

func (m *ConfirmManager) validateDraftForConfirm(principal Principal, draft *SessionPlanDraft) error {
	if m == nil {
		return errors.New("engine: confirm manager is nil")
	}
	if draft == nil {
		return errors.New("engine: draft must not be nil")
	}
	if !draft.Ready {
		return errors.New("engine: cannot issue confirm_token for unready draft")
	}
	if len(draft.Sections) == 0 {
		return errors.New("engine: draft has no sections to confirm")
	}
	if draft.Status != DraftEditing && draft.Status != DraftAwaitingConfirm {
		return fmt.Errorf("engine: draft %q in status %q cannot be confirmed", draft.ID, draft.Status)
	}
	if draft.PackID != "" && draft.PackID != m.pack.Manifest.ID {
		return fmt.Errorf("engine: draft pack %q does not match manager pack %q", draft.PackID, m.pack.Manifest.ID)
	}
	if draft.TenantID != principal.TenantID || draft.UserID != principal.FDEUserID || draft.SessionID != principal.SessionID {
		return errors.New("engine: principal does not own draft")
	}
	return nil
}

func (m *ConfirmManager) buildTokenClaims(tokenID string, principal Principal, draft *SessionPlanDraft, opDigests map[string]string, expiresAt time.Time) confirmTokenClaims {
	return confirmTokenClaims{
		TokenID:       tokenID,
		TenantID:      principal.TenantID,
		UserID:        principal.FDEUserID,
		SessionID:     principal.SessionID,
		PolicyEpoch:   principal.PolicyEpoch,
		PackID:        m.pack.Manifest.ID,
		PackDigest:    m.digests.SemanticDigest,
		BundleDigest:  m.digests.BundleDigest,
		OpDigests:     sortedOpDigestKVs(opDigests),
		DraftID:       draft.ID,
		DraftRevision: draft.Revision,
		ExpiresAtNano: expiresAt.UnixNano(),
	}
}

// VerifyAndClaim verifies the HMAC signature, expiry, principal, PolicyEpoch, draft revision,
// and active pack/operation digests, then atomically claims the token for single-use execution.
func (m *ConfirmManager) VerifyAndClaim(ctx context.Context, principal Principal, draft *SessionPlanDraft, token string, activeDigests bizpack.Digests) (*ConfirmRecord, error) {
	if m == nil {
		return nil, errors.New("engine: confirm manager is nil")
	}
	if draft == nil {
		return nil, errors.New("engine: draft must not be nil")
	}
	if !draft.Ready {
		return nil, errors.New("engine: draft is not ready for execution")
	}
	if draft.Status != DraftAwaitingConfirm && draft.Status != DraftEditing {
		return nil, fmt.Errorf("engine: draft %q in status %q cannot be executed", draft.ID, draft.Status)
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("engine: confirm_token is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	claims, err := m.verifyTokenSignature(token)
	if err != nil {
		return nil, err
	}
	now := m.now().UTC()
	if !now.Before(time.Unix(0, claims.ExpiresAtNano).UTC()) {
		return nil, errors.New("engine: confirm_token expired")
	}
	if err := m.validateClaimsBinding(claims, principal, draft, activeDigests); err != nil {
		return nil, err
	}
	rec, err := m.store.ClaimForExecution(ctx, claims.TokenID)
	if err != nil {
		return nil, err
	}
	if err := verifyStoredRecordMatchesClaims(rec, claims, now); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (m *ConfirmManager) validateClaimsBinding(claims confirmTokenClaims, principal Principal, draft *SessionPlanDraft, activeDigests bizpack.Digests) error {
	if claims.TenantID != principal.TenantID || claims.UserID != principal.FDEUserID || claims.SessionID != principal.SessionID {
		return errors.New("engine: confirm_token principal mismatch")
	}
	if draft.TenantID != principal.TenantID || draft.UserID != principal.FDEUserID || draft.SessionID != principal.SessionID {
		return errors.New("engine: draft ownership mismatch")
	}
	if claims.PolicyEpoch != principal.PolicyEpoch {
		return fmt.Errorf("engine: confirm_token policy_epoch %d does not match current %d", claims.PolicyEpoch, principal.PolicyEpoch)
	}
	if claims.DraftID != draft.ID || claims.DraftRevision != draft.Revision {
		return fmt.Errorf("engine: confirm_token draft/revision mismatch (token rev=%d, draft rev=%d)", claims.DraftRevision, draft.Revision)
	}
	if claims.PackID != draft.PackID {
		return fmt.Errorf("engine: confirm_token pack %q does not match draft pack %q", claims.PackID, draft.PackID)
	}
	if claims.BundleDigest != "" && activeDigests.BundleDigest != claims.BundleDigest {
		return errors.New("engine: confirm_token invalidated by bundle digest change")
	}
	if claims.PackDigest != "" && activeDigests.SemanticDigest != "" && activeDigests.SemanticDigest != claims.PackDigest {
		return errors.New("engine: confirm_token invalidated by pack semantic digest change")
	}
	claimedOps := opDigestKVsToMap(claims.OpDigests)
	activeOps, err := m.collectDraftOpDigests(draft, activeDigests)
	if err != nil {
		return err
	}
	if !equalStringMaps(claimedOps, activeOps) {
		return errors.New("engine: confirm_token invalidated by operation digest change")
	}
	return nil
}

func verifyStoredRecordMatchesClaims(rec ConfirmRecord, claims confirmTokenClaims, now time.Time) error {
	if rec.TokenID != claims.TokenID ||
		rec.TenantID != claims.TenantID ||
		rec.UserID != claims.UserID ||
		rec.SessionID != claims.SessionID ||
		rec.PolicyEpoch != claims.PolicyEpoch ||
		rec.DraftID != claims.DraftID ||
		rec.DraftRevision != claims.DraftRevision ||
		rec.PackDigest != claims.PackDigest ||
		rec.BundleDigest != claims.BundleDigest ||
		!equalStringMaps(rec.OperationDigests, opDigestKVsToMap(claims.OpDigests)) {
		return errors.New("engine: stored confirm record metadata mismatch")
	}
	if !now.Before(rec.ExpiresAt.UTC()) {
		return errors.New("engine: stored confirm record expired")
	}
	return nil
}

func (m *ConfirmManager) signToken(claims confirmTokenClaims) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("engine: marshal confirm_token claims: %w", err)
	}
	mac := computeConfirmMAC(m.secret, payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac), nil
}

func (m *ConfirmManager) verifyTokenSignature(token string) (confirmTokenClaims, error) {
	payloadB64, sigB64, ok := strings.Cut(token, ".")
	if !ok || payloadB64 == "" || sigB64 == "" || strings.Contains(sigB64, ".") {
		return confirmTokenClaims{}, errors.New("engine: malformed confirm_token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return confirmTokenClaims{}, errors.New("engine: invalid confirm_token payload encoding")
	}
	gotMAC, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return confirmTokenClaims{}, errors.New("engine: invalid confirm_token signature encoding")
	}
	wantMAC := computeConfirmMAC(m.secret, payload)
	if !hmac.Equal(gotMAC, wantMAC) {
		return confirmTokenClaims{}, errors.New("engine: invalid confirm_token signature")
	}
	var claims confirmTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return confirmTokenClaims{}, errors.New("engine: invalid confirm_token payload")
	}
	return claims, nil
}

func computeConfirmMAC(secret, payload []byte) []byte {
	h := hmac.New(sha256.New, secret)
	_, _ = h.Write(payload)
	return h.Sum(nil)
}

func newConfirmTokenID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("engine: generate confirm_token id: %w", err)
	}
	return "tok_" + hex.EncodeToString(buf[:]), nil
}
