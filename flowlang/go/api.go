package flowlang

import "fmt"

// CheckOptions configures static checking and compilation of a FlowFile.
type CheckOptions struct {
	Catalog      EndpointCatalog
	SourceLoader SourceLoader
	ModuleConfig *ModuleConfig
	Policy       *CheckPolicy
	Builtins     BuiltinRegistry
	Annotations  AnnotationRegistry
}

// StaticEnv maps top-level variable names to static types for standalone expression checking.
type StaticEnv map[string]*Type

// ExprCheckOptions configures standalone expression checking and compilation.
type ExprCheckOptions struct {
	Policy   *CheckPolicy
	Builtins BuiltinRegistry
}

// CompiledFlow is an immutable, concurrency-safe compiled flow with precomputed DAG stages,
// ExecutionPlan, and canonical RFC 8785 JCS Closure Digest.
type CompiledFlow struct {
	file         *FlowFile
	catalog      EndpointCatalog
	policy       CheckPolicy
	stages       [][]FetchDecl
	inputType    *ObjectType
	outputType   *Type
	fnParamTypes map[string][]ParamTypeSpec
	callTargets  map[*CallExpr]string
	subflows     map[string]*CompiledFlow
	capabilities map[string]*compiledCapability
	plan         *ExecutionPlan
	irJSON       []byte
	digest       string
}

// Plan returns the statically reconstructed ExecutionPlan.
func (c *CompiledFlow) Plan() *ExecutionPlan {
	if c == nil {
		return nil
	}
	return c.plan
}

// MarshalJCS returns the canonical RFC 8785 JCS JSON representation of the FlowIR closure.
func (c *CompiledFlow) MarshalJCS() ([]byte, error) {
	if c == nil || len(c.irJSON) == 0 {
		return nil, fmt.Errorf("flowlang: compiled flow has no JCS IR")
	}
	cp := make([]byte, len(c.irJSON))
	copy(cp, c.irJSON)
	return cp, nil
}

// Digest returns the deterministic sha256:<hex> RFC 8785 JCS Closure Digest.
func (c *CompiledFlow) Digest() string {
	if c == nil {
		return ""
	}
	return c.digest
}

// CompiledExpr is an immutable, concurrency-safe standalone pure expression.
type CompiledExpr struct {
	src    string
	expr   Expr
	env    StaticEnv
	outTyp *Type
	policy CheckPolicy
}

// OutputType returns the statically inferred output type of the standalone expression.
func (c *CompiledExpr) OutputType() *Type {
	if c == nil {
		return nil
	}
	return c.outTyp
}

// Expr returns the root AST expression for static host inspection (e.g. codec/mapping literal validation).
func (c *CompiledExpr) Expr() Expr {
	if c == nil {
		return nil
	}
	return c.expr
}

// NodeCount returns the total AST node count of the compiled expression.
func (c *CompiledExpr) NodeCount() int {
	if c == nil {
		return 0
	}
	n, _ := measureExpr(c.expr)
	return n
}

// CompileFlow parses, resolves imports, runs static checks, builds ExecutionPlan, and computes JCS IR.
func CompileFlow(filename, src string, opts CheckOptions) (*CompiledFlow, []Diagnostic) {
	ff, diags := ParseFlow(filename, src)
	if HasErrors(diags) {
		return nil, diags
	}
	checked, cDiags := CheckFlow(ff, opts)
	diags = append(diags, cDiags...)
	if HasErrors(diags) || checked == nil {
		return nil, diags
	}
	plan, err := BuildExecutionPlan(checked)
	if err != nil {
		diags = append(diags, newErrorDiag(CodePolicyInvalid, ff.Flow.Span, err.Error(), ""))
		return nil, diags
	}
	irBytes, digest, err := buildCanonicalClosureIR(checked, plan)
	if err != nil {
		diags = append(diags, newErrorDiag(CodePolicyInvalid, ff.Flow.Span, err.Error(), ""))
		return nil, diags
	}
	plan.IRDigest = digest
	return &CompiledFlow{
		file:         checked.file,
		catalog:      checked.catalog,
		policy:       checked.policy,
		stages:       checked.stages,
		inputType:    checked.inputType,
		outputType:   checked.outputType,
		fnParamTypes: checked.fnParamTypes,
		callTargets:  checked.callTargets,
		subflows:     checked.compiledSubflows(),
		capabilities: checked.compiledCapabilities(),
		plan:         plan,
		irJSON:       irBytes,
		digest:       digest,
	}, diags
}

// CompileExpr parses and statically type-checks a standalone pure expression.
func CompileExpr(filename, src string, env StaticEnv, expected *Type, opts ExprCheckOptions) (*CompiledExpr, []Diagnostic) {
	expr, diags := ParseExpr(filename, src)
	if HasErrors(diags) {
		return nil, diags
	}
	checked, cDiags := CheckExpr(expr, env, expected, opts)
	diags = append(diags, cDiags...)
	if HasErrors(diags) || checked == nil {
		return nil, diags
	}
	return &CompiledExpr{
		src:    src,
		expr:   checked.expr,
		env:    checked.env,
		outTyp: checked.outType,
		policy: checked.policy,
	}, diags
}
