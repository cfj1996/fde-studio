package studioserver

import (
	"crypto/ed25519"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

// HeaderLocalToken is the request header carrying an ephemeral local-override
// access token strictly in memory (never written to disk or echoed).
const HeaderLocalToken = "X-Studio-Local-Token"

// Config configures the built-in Go Studio Service.
type Config struct {
	// AllowedRoot, when non-empty, confines pack_dir, previous_pack_dir,
	// and rescan source_roots strictly under this directory.
	AllowedRoot string

	// SigningKeyID and SigningKey sign .fdepack archives on /studio/v2/pack.
	SigningKeyID string
	SigningKey   ed25519.PrivateKey

	// Now overrides wall-clock time for deterministic tests.
	Now func() time.Time
}

// ErrorBody is the inner payload of the standard Studio error envelope.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorEnvelope is the frozen error response envelope for /studio/v2/*.
type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

// ServiceError carries an HTTP status code and structured error code.
type ServiceError struct {
	Status  int
	Code    string
	Message string
}

func (e *ServiceError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// ValidateRequest is the request body for POST /studio/v2/validate.
type ValidateRequest struct {
	PackDir               string            `json:"pack_dir"`
	ApprovedLocalEvidence map[string]string `json:"approved_local_evidence,omitempty"`
}

// ValidationIssue represents one static or publish-gate diagnostic issue.
type ValidationIssue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // "error" | "warning"
	Path     string `json:"path"`
	Message  string `json:"message"`
}

// ValidateResponse is the response body for POST /studio/v2/validate.
type ValidateResponse struct {
	Valid               bool              `json:"valid"`
	Publishable         bool              `json:"publishable"`
	PackID              string            `json:"pack_id"`
	Version             string            `json:"version"`
	Issues              []ValidationIssue `json:"issues"`
	UnresolvedConflicts int               `json:"unresolved_conflicts"`
}

// RescanRequest is the request body for POST /studio/v2/rescan.
type RescanRequest struct {
	PackDir     string            `json:"pack_dir"`
	SourceRoot  string            `json:"source_root,omitempty"`
	SourceRoots map[string]string `json:"source_roots,omitempty"`
}

// RescanEntry captures the hash verification status for a single Evidence item.
type RescanEntry struct {
	EvidenceID   string `json:"evidence_id"`
	File         string `json:"file"`
	Symbol       string `json:"symbol"`
	Status       string `json:"status"` // "ok" | "shifted" | "drifted" | "missing"
	ExpectedHash string `json:"expected_hash"`
	ActualHash   string `json:"actual_hash"`
}

// RescanResponse is the response body for POST /studio/v2/rescan.
type RescanResponse struct {
	ScannedAt          string        `json:"scanned_at"`
	TotalEvidence      int           `json:"total_evidence"`
	DriftedCount       int           `json:"drifted_count"`
	ShiftedCount       int           `json:"shifted_count"`
	Entries            []RescanEntry `json:"entries"`
	AffectedObjects    []string      `json:"affected_objects"`
	AffectedOperations []string      `json:"affected_operations"`
	AffectedRules      []string      `json:"affected_rules,omitempty"`
}

// TestRunRequest is the request body for POST /studio/v2/test-run.
type TestRunRequest struct {
	PackDir        string            `json:"pack_dir"`
	RunOnline      bool              `json:"run_online,omitempty"`
	BaseURL        string            `json:"base_url,omitempty"`
	PermissionKeys []string          `json:"permission_keys,omitempty"`
	ContextParams  map[string]string `json:"context_params,omitempty"`
}

// OfflineTestResult captures the outcome of one offline sample case.
type OfflineTestResult struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Error  string `json:"error,omitempty"`
}

// OnlineTestResult captures the outcome of one online fixture case.
type OnlineTestResult struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Passed  bool   `json:"passed"`
	Error   string `json:"error,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// TestRunResponse is the response body for POST /studio/v2/test-run.
type TestRunResponse struct {
	Passed         bool                `json:"passed"`
	OfflineResults []OfflineTestResult `json:"offline_results"`
	OnlineResults  []OnlineTestResult  `json:"online_results"`
}

// OAuthConformanceRequest is the request body for POST /studio/v2/oauth-conformance.
type OAuthConformanceRequest struct {
	DiscoveryURL       string   `json:"discovery_url"`
	BaseURL            string   `json:"base_url"`
	ClientID           string   `json:"client_id"`
	ClientSecret       string   `json:"client_secret,omitempty"`
	PermissionKeysPath string   `json:"permission_keys_path,omitempty"`
	RedirectURI        string   `json:"redirect_uri,omitempty"`
	TestUsername       string   `json:"test_username,omitempty"`
	Scopes             []string `json:"scopes,omitempty"`
	AllowPrivateNet    bool     `json:"allow_private_net,omitempty"`
}

// PackRequest is the request body for POST /studio/v2/pack.
type PackRequest struct {
	PackDir               string            `json:"pack_dir"`
	PreviousPackDir       string            `json:"previous_pack_dir,omitempty"`
	KeyID                 string            `json:"key_id,omitempty"`
	ApprovedLocalEvidence map[string]string `json:"approved_local_evidence,omitempty"`
}

// PackResponse is the response body for POST /studio/v2/pack.
type PackResponse struct {
	PackID        string               `json:"pack_id"`
	Version       string               `json:"version"`
	Filename      string               `json:"filename"`
	BundleSHA256  string               `json:"bundle_sha256"`
	ArchiveBase64 string               `json:"archive_base64"`
	SizeBytes     int                  `json:"size_bytes"`
	Diff          []bizpack.DiffChange `json:"diff"`
}

// SimulateDraftPatch patches one draft section's field values or explicit row patches in memory.
type SimulateDraftPatch struct {
	SectionAspect string              `json:"section_aspect,omitempty"`
	Values        map[string]any      `json:"values,omitempty"`
	Patches       []engine.DraftPatch `json:"patches,omitempty"`
}

// SimulateTurnRequest is the request body for POST /studio/v2/simulate/turn.
type SimulateTurnRequest struct {
	PackDir        string              `json:"pack_dir"`
	SessionID      string              `json:"session_id,omitempty"`
	Message        string              `json:"message"`
	BaseURL        string              `json:"base_url,omitempty"`
	PermissionKeys []string            `json:"permission_keys,omitempty"`
	ContextParams  map[string]string   `json:"context_params,omitempty"`
	DraftPatch     *SimulateDraftPatch `json:"draft_patch,omitempty"`
	FinishDraft    bool                `json:"finish_draft,omitempty"`
	ConfirmToken   string              `json:"confirm_token,omitempty"`
}

// TraceStep captures one transparent engine execution stage in a simulation turn.
type TraceStep struct {
	Stage   string `json:"stage"`
	Status  string `json:"status"` // "ok" | "warn" | "blocked" | "error"
	Summary string `json:"summary"`
	Detail  any    `json:"detail,omitempty"`
}

// SimulateTurnResponse is the response body for POST /studio/v2/simulate/turn.
type SimulateTurnResponse struct {
	SessionID       string                  `json:"session_id"`
	Reply           string                  `json:"reply"`
	A2UIForm        *engine.A2UIForm        `json:"a2ui_form,omitempty"`
	A2UIView        *engine.A2UIView        `json:"a2ui_view,omitempty"`
	Confirm         *engine.ConfirmMessage  `json:"confirm,omitempty"`
	ExecutionReport *engine.ExecutionReport `json:"execution_report,omitempty"`
	Trace           []TraceStep             `json:"trace"`
}
