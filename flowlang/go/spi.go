package flowlang

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

// Principal identifies the caller tenant/user propagated to Transport, CommitGate, and AuditSink.
type Principal struct {
	TenantID  string         `json:"tenant_id,omitempty"`
	UserID    string         `json:"user_id,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	Extra     map[string]any `json:"extra,omitempty"`
}

// SourceLoader resolves sandboxed relative import paths without direct OS filesystem coupling.
type SourceLoader interface {
	Load(importPath string) (filename string, src string, err error)
}

// MapSourceLoader is an in-memory sandboxed SourceLoader for tests, WASM, and embedded usage.
type MapSourceLoader struct {
	Files map[string]string
}

// Load validates importPath against path traversal and looks it up in Files.
func (m MapSourceLoader) Load(importPath string) (string, string, error) {
	clean, err := sanitizeImportPath(importPath)
	if err != nil {
		return "", "", err
	}
	if src, ok := m.Files[clean]; ok {
		return clean, src, nil
	}
	if src, ok := m.Files[importPath]; ok {
		return clean, src, nil
	}
	return "", "", fmt.Errorf("flowlang: import %q not found", importPath)
}

func sanitizeImportPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("flowlang: empty import path")
	}
	if strings.Contains(raw, "\\") || strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("flowlang: absolute or backslash import path forbidden: %q", raw)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", fmt.Errorf("flowlang: path traversal forbidden in import: %q", raw)
		}
	}
	cleaned := path.Clean(raw)
	if strings.HasPrefix(cleaned, "..") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("flowlang: invalid import path: %q", raw)
	}
	return cleaned, nil
}

// ModuleRoots defines logical directory roots for api/, fn/, and flow/ imports.
type ModuleRoots struct {
	API  string `json:"api,omitempty"`  // default "apis"
	Fn   string `json:"fn,omitempty"`   // default "fns"
	Flow string `json:"flow,omitempty"` // default "flows"
}

// VendorExportSpec defines one exported module entry from a third-party pack.yaml manifest.
type VendorExportSpec struct {
	From       string   `json:"from"`
	Symbols    []string `json:"symbols,omitempty"`
	Effect     string   `json:"effect,omitempty"` // "read" for flows
	Deprecated string   `json:"deprecated,omitempty"`
}

// VendorPackageConfig describes a vendored third-party pack's root directory and export table.
type VendorPackageConfig struct {
	VendorDir string                      `json:"vendor_dir"` // e.g. "vendor/@isv/china-tax"
	Exports   map[string]VendorExportSpec `json:"exports"`
}

// ModuleConfig configures logical roots, optional workspace aliases, vendored package exports,
// and zero-source capability stubs.
type ModuleConfig struct {
	Roots        ModuleRoots                      `json:"roots,omitempty"`
	Aliases      map[string]string                `json:"aliases,omitempty"`      // e.g. "@common/*": "fns/common/*"
	Packages     map[string]VendorPackageConfig   `json:"packages,omitempty"`     // keyed by "@org/pkg"
	Capabilities map[string]CapabilityPackageStub `json:"capabilities,omitempty"` // keyed by "@org/pkg"
}

// EndpointCatalog provides endpoint and named type metadata to the compiler and runtime.
type EndpointCatalog interface {
	LookupEndpoint(id string) (*EndpointSpec, bool)
	LookupType(name string) (*ObjectType, bool)
}

// TransportRequest represents a protocol-agnostic outbound request.
type TransportRequest struct {
	Principal Principal        `json:"principal"`
	Endpoint  *EndpointSpec    `json:"endpoint"`
	Params    map[string]Value `json:"params"`
	Page      int              `json:"page,omitempty"`
	PageSize  int              `json:"page_size,omitempty"`
	Cursor    string           `json:"cursor,omitempty"`
}

// TransportResponse carries decoded domain data and optional pagination metadata.
type TransportResponse struct {
	Data       Value  `json:"data"`
	Total      *int64 `json:"total,omitempty"`
	HasMore    bool   `json:"has_more,omitempty"`
	NextCursor string `json:"next_cursor,omitempty"`
}

// Transport executes an atomic endpoint call (HTTP / GraphQL / gRPC / MCP / Mock).
type Transport interface {
	Invoke(ctx context.Context, req TransportRequest) (*TransportResponse, error)
}

// CapabilityInvoker invokes an external read-only cross-pack capability flow by package and export key.
type CapabilityInvoker interface {
	InvokeCapability(ctx context.Context, pkg, exportKey string, inputs map[string]any) (any, error)
}

// CommitGateRequest describes a pending write submission requiring authorization.
type CommitGateRequest struct {
	Principal  Principal        `json:"principal"`
	FlowName   string           `json:"flow_name"`
	IRDigest   string           `json:"ir_digest"`
	EndpointID string           `json:"endpoint_id"`
	Payload    map[string]Value `json:"payload"`
	Meta       map[string]any   `json:"meta,omitempty"`
}

// CommitGate authorizes a top-level commit before any write Transport call is issued.
type CommitGate interface {
	AuthorizeCommit(ctx context.Context, req CommitGateRequest) error
}

// AuditEvent captures two-phase write_intent and write_result audit records.
type AuditEvent struct {
	Phase      string    `json:"phase"`
	Principal  Principal `json:"principal"`
	FlowName   string    `json:"flow_name"`
	IRDigest   string    `json:"ir_digest"`
	EndpointID string    `json:"endpoint_id"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
}

// AuditSink persists structured write audit records fail-closed.
type AuditSink interface {
	Record(ctx context.Context, event AuditEvent) error
}

// BuiltinFunc is a pure, deterministic host-extensible function with static signature and cost.
type BuiltinFunc struct {
	Name        string
	MinArgs     int
	MaxArgs     int // -1 for variadic
	ClearsTaint bool
	CheckTypes  func(argTypes []*Type) (*Type, error)
	Eval        func(ctx *EvalContext, args []Value) (Value, error)
	CostPerCall int64
	Manifest    *FuncManifest
}

// BuiltinRegistry looks up built-in or host-registered pure functions.
type BuiltinRegistry interface {
	Lookup(name string) (BuiltinFunc, bool)
}

// AnnotationTarget classifies where an @annotation may legally be applied.
type AnnotationTarget string

const (
	AnnTargetField    AnnotationTarget = "field"
	AnnTargetFlow     AnnotationTarget = "flow"
	AnnTargetEndpoint AnnotationTarget = "endpoint"
	AnnTargetType     AnnotationTarget = "type"
	AnnTargetFn       AnnotationTarget = "fn"
)

// AnnotationDef defines a whitelisted @annotation's targets, semantic-digest impact, and validator.
type AnnotationDef struct {
	Name             string
	Targets          []AnnotationTarget
	AffectsDigest    bool
	Sensitivity      Sensitivity // non-empty for @pii / @confidential
	SetsOpaque       bool
	Validate         func(ann AnnotationSpec, targetType *Type) error
}

// AnnotationRegistry looks up built-in or host-registered annotation definitions.
type AnnotationRegistry interface {
	Lookup(name string) (AnnotationDef, bool)
}

// MemoryTransport is an in-memory Transport for unit tests and offline conformance verification.
type MemoryTransport struct {
	mu       sync.Mutex
	Handlers map[string]func(ctx context.Context, req TransportRequest) (*TransportResponse, error)
	Calls    []TransportRequest
}

// Invoke dispatches req to the matching endpoint handler and records the call thread-safely.
func (m *MemoryTransport) Invoke(ctx context.Context, req TransportRequest) (*TransportResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.Calls = append(m.Calls, req)
	var fn func(context.Context, TransportRequest) (*TransportResponse, error)
	if m.Handlers != nil && req.Endpoint != nil {
		fn = m.Handlers[req.Endpoint.ID]
	}
	m.mu.Unlock()
	if fn == nil {
		id := ""
		if req.Endpoint != nil {
			id = req.Endpoint.ID
		}
		return nil, fmt.Errorf("flowlang: no mock handler registered for endpoint %q", id)
	}
	return fn(ctx, req)
}

// RecordedCalls returns a thread-safe snapshot of recorded invocations.
func (m *MemoryTransport) RecordedCalls() []TransportRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TransportRequest, len(m.Calls))
	copy(out, m.Calls)
	return out
}

// HTTPTransport is a minimal standard-library HTTP Transport for standalone usage and tests.
type HTTPTransport struct {
	BaseURL          string
	Client           *http.Client
	MaxResponseBytes int64
}

// Invoke sends a JSON HTTP request to BaseURL + Endpoint.Path and decodes the response via UseNumber().
func (h *HTTPTransport) Invoke(ctx context.Context, req TransportRequest) (*TransportResponse, error) {
	if req.Endpoint == nil {
		return nil, errors.New("flowlang: http transport missing endpoint")
	}
	method := strings.ToUpper(req.Endpoint.Method)
	if method == "" {
		method = http.MethodPost
	}
	payload := make(map[string]any, len(req.Params)+2)
	for k, v := range req.Params {
		if !v.IsNull() {
			payload[k] = v.ToWireAny()
		}
	}
	if req.Page > 0 {
		payload["page"] = req.Page
	}
	if req.PageSize > 0 {
		payload["page_size"] = req.PageSize
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	url := strings.TrimRight(h.BaseURL, "/") + req.Endpoint.Path
	httpReq, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	client := h.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	limit := h.MaxResponseBytes
	if limit <= 0 {
		limit = 2 * 1024 * 1024
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("flowlang: response body exceeds %d bytes", limit)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, HTTPStatusError(resp.StatusCode, "")
	}
	val, err := DecodeJSONValue(raw)
	if err != nil {
		return nil, err
	}
	return &TransportResponse{Data: val}, nil
}
