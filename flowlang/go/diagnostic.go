package flowlang

import "fmt"

// Severity classifies a static or parse diagnostic.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Standardized language-neutral diagnostic error and warning codes.
const (
	CodeSyntaxUnexpected      = "E_SYNTAX_UNEXPECTED"
	CodeImportInvalid         = "E_IMPORT_INVALID"
	CodeCycleImport           = "E_CYCLE_IMPORT"
	CodeModuleNotExported     = "E_MODULE_NOT_EXPORTED"
	CodeSymbolNotExported     = "E_SYMBOL_NOT_EXPORTED"
	CodeSubflowWriteForbidden  = "E_SUBFLOW_WRITE_FORBIDDEN"
	CodeCapabilityInPureModule = "E_CAPABILITY_IN_PURE_MODULE"
	CodeSymbolUndefined       = "E_SYMBOL_UNDEFINED"
	CodeSymbolDuplicate       = "E_SYMBOL_DUPLICATE"
	CodeSymbolShadowing       = "E_SYMBOL_SHADOWING"
	CodeCycleDAG              = "E_CYCLE_DAG"
	CodeCycleFn               = "E_CYCLE_FN"
	CodeTypeMismatch          = "E_TYPE_MISMATCH"
	CodeNullableAssign        = "E_NULLABLE_ASSIGN"
	CodeNullableDeref         = "E_NULLABLE_DEREF"
	CodeAnnUnknown            = "E_ANN_UNKNOWN"
	CodeAnnType               = "E_ANN_TYPE"
	CodeSecEffect             = "E_SEC_EFFECT"
	CodeSecEnvLeak            = "E_SEC_ENV_LEAK"
	CodeSecTaintExposed       = "E_SEC_TAINT_EXPOSED"
	CodeBudgetUnbounded       = "E_BUDGET_UNBOUNDED"
	CodeBudgetExceeded        = "E_BUDGET_EXCEEDED"
	CodeDocRequired           = "E_DOC_REQUIRED"
	CodePolicyInvalid         = "E_POLICY_INVALID"

	CodeWarnDeprecated = "W_DEPRECATED"
	CodeWarnDynamicAny = "W_DYNAMIC_ANY"
	CodeWarnTaint      = "W_SEC_TAINT_EXPOSED"
	CodeWarnUnused     = "W_UNUSED"
)

// Diagnostic describes a parse, semantic, type, or security issue with exact span.
type Diagnostic struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Help     string   `json:"help,omitempty"`
	Span     Span     `json:"span"`
}

func (d Diagnostic) String() string {
	loc := fmt.Sprintf("%s:%d:%d", d.Span.File, d.Span.Line, d.Span.Col)
	if d.Help != "" {
		return fmt.Sprintf("%s[%s] %s: %s (help: %s)", d.Severity, d.Code, loc, d.Message, d.Help)
	}
	return fmt.Sprintf("%s[%s] %s: %s", d.Severity, d.Code, loc, d.Message)
}

func newErrorDiag(code string, span Span, msg, help string) Diagnostic {
	return Diagnostic{
		Code:     code,
		Severity: SeverityError,
		Message:  msg,
		Help:     help,
		Span:     span,
	}
}

func newWarnDiag(code string, span Span, msg, help string) Diagnostic {
	return Diagnostic{
		Code:     code,
		Severity: SeverityWarning,
		Message:  msg,
		Help:     help,
		Span:     span,
	}
}

// HasErrors reports whether any diagnostic in diags has SeverityError.
func HasErrors(diags []Diagnostic) bool {
	for _, d := range diags {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}
