package bizpack

import (
	"fmt"
	"sort"
)

// Issue describes a deterministic static or semantic validation violation in a Pack.
type Issue struct {
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

const (
	CodeInvalidID            = "invalid_id"
	CodeDuplicateID          = "duplicate_id"
	CodeRefUnknown           = "ref_unknown"
	CodeCycleDetected        = "cycle_detected"
	CodeEffectMissing        = "effect_missing"
	CodeInvalidMethod        = "invalid_method"
	CodeReadOnlyViolation    = "read_only_violation"
	CodeConfirmRequired      = "confirm_required"
	CodePermissionKeyMissing = "permission_key_missing"
	CodeUnsafePath           = "unsafe_path"
	CodeAmbiguousSelect      = "ambiguous_select"
	CodeDuplicateUISection   = "duplicate_ui_section"
	CodeDuplicateUIView      = "duplicate_ui_view"
	CodeInvalidWidget        = "invalid_widget"
	CodeComposeLimitExceeded = "compose_limit_exceeded"
	CodeInvalidCodec         = "invalid_codec"
	CodeExprInvalid          = "expr_invalid"              // Task 4
	CodeExprASTLimit         = "expr_ast_limit"            // Task 4
	CodeConflictOpen         = "conflict_open"             // Task 5
	CodeResolutionIncomplete = "resolution_incomplete"     // Task 5
	CodeEvidenceMissing      = "evidence_missing"          // Task 3 & Task 5
	CodeUnapprovedLocalEv    = "unapproved_local_evidence" // Task 5
	CodeInvalidAuthBinding     = "invalid_auth_binding"
	CodeQuerySecretWarning     = "query_secret_warning"
	CodeInvalidModuleConfig    = "invalid_module_config"
	CodeInvalidDependency      = "invalid_dependency"
	CodeLockMismatch           = "lock_mismatch"
	CodeInvalidExport          = "invalid_export"
	CodeFlowCompileError       = "flow_compile_error"
	CodeLegacyYAMLLayerWarning = "W_LEGACY_YAML_LAYER"
	CodeVendorUnsafeFile       = "E_VENDOR_UNSAFE_FILE"
	CodeVendorDigestMismatch   = "E_VENDOR_DIGEST_MISMATCH"
)

type issueCollector struct {
	issues []Issue
}

func (c *issueCollector) add(code, path, msg string) {
	c.issues = append(c.issues, Issue{
		Code:    code,
		Path:    path,
		Message: msg,
	})
}

func (c *issueCollector) addf(code, path, format string, args ...any) {
	c.add(code, path, fmt.Sprintf(format, args...))
}

func (c *issueCollector) sorted() []Issue {
	if len(c.issues) == 0 {
		return nil
	}
	sortIssues(c.issues)
	return c.issues
}

func sortIssues(issues []Issue) {
	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Path != issues[j].Path {
			return issues[i].Path < issues[j].Path
		}
		if issues[i].Code != issues[j].Code {
			return issues[i].Code < issues[j].Code
		}
		return issues[i].Message < issues[j].Message
	})
}
