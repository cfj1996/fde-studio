package bizruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/flowlang"
)

const defaultFlowMaxResponseBytes int64 = 2 * 1024 * 1024

// FlowLangExecConfig configures Hub execution of compiled FlowLang .flow DAGs.
type FlowLangExecConfig struct {
	BaseURL           string
	ConnectorURLs     map[string]string
	Headers           map[string]string
	RoundTripper      http.RoundTripper
	HTTPClient        *http.Client
	Transport         flowlang.Transport
	CommitGate        flowlang.CommitGate
	AuditSink         flowlang.AuditSink
	AuditStore        AuditStore
	Capabilities      map[string]flowlang.CapabilityPackageStub
	CapabilityInvoker flowlang.CapabilityInvoker
	CheckPolicy       *flowlang.CheckPolicy
	Principal         flowlang.Principal
	Meta              map[string]any
	Limits            *flowlang.RuntimeLimits
	MaxResponseBytes  int64
	Now               func() time.Time
}

// FlowLangExecutor compiles and executes FlowLang .flow files embedded in a verified bizpack.Pack.
type FlowLangExecutor struct {
	pack         *bizpack.Pack
	runtime      *flowlang.Runtime
	loader       flowlang.SourceLoader
	moduleConfig *flowlang.ModuleConfig
	builtins     flowlang.BuiltinRegistry
	checkPolicy  *flowlang.CheckPolicy
	principal    flowlang.Principal
	meta         map[string]any
	mu           sync.RWMutex
	compiled     map[string]*flowlang.CompiledFlow
	flowByDecl   map[string]string
}

// NewFlowLangExecutor constructs a FlowLangExecutor wired to pack and Hub SPI bridges.
func NewFlowLangExecutor(pack *bizpack.Pack, cfg FlowLangExecConfig) (*FlowLangExecutor, error) {
	if pack == nil {
		return nil, fmt.Errorf("%w: verified bizpack is required", ErrInvalidInput)
	}
	transport := cfg.Transport
	if transport == nil {
		transport = newConnectorTransport(cfg)
	}
	auditSink := cfg.AuditSink
	if auditSink == nil && cfg.AuditStore != nil {
		auditSink = NewFlowLangAuditSink(cfg.AuditStore, pack.Manifest.ID, pack.Manifest.Version)
	}
	builtins := bizpack.NewFlowLangBuiltins(pack)
	rt, err := flowlang.NewRuntime(flowlang.RuntimeConfig{
		Transport: transport, Capabilities: cfg.CapabilityInvoker, CommitGate: cfg.CommitGate,
		AuditSink: auditSink, Builtins: builtins, Limits: cfg.Limits, Now: cfg.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("bizruntime: initialize flowlang runtime: %w", err)
	}
	modCfg := bizpack.BuildFlowLangModuleConfig(pack)
	if len(cfg.Capabilities) > 0 {
		if modCfg.Capabilities == nil {
			modCfg.Capabilities = make(map[string]flowlang.CapabilityPackageStub, len(cfg.Capabilities))
		}
		maps.Copy(modCfg.Capabilities, cfg.Capabilities)
	}
	metaCopy := make(map[string]any, len(cfg.Meta))
	maps.Copy(metaCopy, cfg.Meta)
	return &FlowLangExecutor{
		pack:         pack,
		runtime:      rt,
		loader:       bizpack.BuildFlowLangSourceLoader(pack),
		moduleConfig: modCfg,
		builtins:     builtins,
		checkPolicy:  cfg.CheckPolicy,
		principal:    cfg.Principal,
		meta:         metaCopy,
		compiled:     make(map[string]*flowlang.CompiledFlow),
		flowByDecl:   indexFlowDeclarations(pack.FlowFiles),
	}, nil
}

// CompileFlow resolves flowName in pack.FlowFiles and compiles it with cached reuse.
func (e *FlowLangExecutor) CompileFlow(flowName string) (*flowlang.CompiledFlow, error) {
	relPath, src, err := e.resolveFlowSource(flowName)
	if err != nil {
		return nil, err
	}
	e.mu.RLock()
	if cached, ok := e.compiled[relPath]; ok {
		e.mu.RUnlock()
		return cached, nil
	}
	e.mu.RUnlock()

	compiled, diags := flowlang.CompileFlow(relPath, src, flowlang.CheckOptions{
		SourceLoader: e.loader,
		ModuleConfig: e.moduleConfig,
		Builtins:     e.builtins,
		Policy:       e.checkPolicy,
	})
	if flowlang.HasErrors(diags) || compiled == nil {
		return nil, fmt.Errorf("bizruntime: compile flow %q failed: %s", flowName, formatFlowDiagnostics(diags))
	}
	e.mu.Lock()
	e.compiled[relPath] = compiled
	e.mu.Unlock()
	return compiled, nil
}

// ExecuteFlow compiles flowName and executes the full DAG (including authorized commit if present).
func (e *FlowLangExecutor) ExecuteFlow(
	ctx context.Context, flowName string, inputs map[string]any, envVars map[string]string,
) (*flowlang.RunResult, error) {
	compiled, err := e.CompileFlow(flowName)
	if err != nil {
		return nil, err
	}
	return e.runtime.Run(withFlowEnvVars(ctx, envVars), compiled, flowlang.RunRequest{
		Principal: e.principal, Inputs: inputs, Meta: e.meta,
	})
}

// DryRunFlow compiles flowName and executes read-only fetches, rules, and commit preview (zero writes).
func (e *FlowLangExecutor) DryRunFlow(
	ctx context.Context, flowName string, inputs map[string]any, envVars map[string]string,
) (*flowlang.DryRunResult, error) {
	compiled, err := e.CompileFlow(flowName)
	if err != nil {
		return nil, err
	}
	return e.runtime.DryRun(withFlowEnvVars(ctx, envVars), compiled, flowlang.RunRequest{
		Principal: e.principal, Inputs: inputs, Meta: e.meta,
	})
}

func (e *FlowLangExecutor) resolveFlowSource(flowName string) (string, string, error) {
	key := strings.TrimSpace(flowName)
	if key == "" {
		return "", "", fmt.Errorf("%w: flow name is required", ErrInvalidInput)
	}
	flowRoot := bizpack.DefaultFlowLangFlowRoot
	if e.moduleConfig != nil && strings.TrimSpace(e.moduleConfig.Roots.Flow) != "" {
		flowRoot = strings.Trim(strings.TrimSpace(e.moduleConfig.Roots.Flow), "/")
	}
	for _, cand := range []string{key, flowRoot + "/" + key, flowRoot + "/" + key + ".flow", key + ".flow"} {
		if src, ok := e.pack.FlowFiles[cand]; ok {
			return cand, src, nil
		}
	}
	if relPath, ok := e.flowByDecl[key]; ok {
		if src, exists := e.pack.FlowFiles[relPath]; exists {
			return relPath, src, nil
		}
	}
	return "", "", fmt.Errorf("%w: flow %q not found in pack", ErrNotFound, flowName)
}

func indexFlowDeclarations(flowFiles map[string]string) map[string]string {
	out := make(map[string]string, len(flowFiles))
	keys := make([]string, 0, len(flowFiles))
	for k := range flowFiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, rel := range keys {
		if ff, diags := flowlang.ParseFlow(rel, flowFiles[rel]); !flowlang.HasErrors(diags) && ff != nil && ff.Flow != nil && ff.Flow.Name != "" {
			if _, exists := out[ff.Flow.Name]; !exists {
				out[ff.Flow.Name] = rel
			}
		}
		if base := strings.TrimSuffix(path.Base(rel), ".flow"); base != "" {
			if _, exists := out[base]; !exists {
				out[base] = rel
			}
		}
	}
	return out
}

func formatFlowDiagnostics(diags []flowlang.Diagnostic) string {
	parts := make([]string, 0, len(diags))
	for _, d := range diags {
		if d.Severity == flowlang.SeverityError {
			parts = append(parts, d.String())
		}
	}
	if len(parts) == 0 && len(diags) > 0 {
		parts = append(parts, diags[0].String())
	}
	return strings.Join(parts, "; ")
}

type flowEnvVarsCtxKey struct{}

func withFlowEnvVars(ctx context.Context, envVars map[string]string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(envVars) == 0 {
		return ctx
	}
	cp := make(map[string]string, len(envVars))
	maps.Copy(cp, envVars)
	return context.WithValue(ctx, flowEnvVarsCtxKey{}, cp)
}

func flowEnvVarsFromContext(ctx context.Context) map[string]string {
	if ctx == nil {
		return nil
	}
	m, _ := ctx.Value(flowEnvVarsCtxKey{}).(map[string]string)
	return m
}

// ConnectorTransport bridges Hub's http.RoundTripper and connector URLs into flowlang.Transport.
type ConnectorTransport struct {
	baseURL          string
	connectorURLs    map[string]string
	headers          map[string]string
	client           *http.Client
	maxResponseBytes int64
}

func newConnectorTransport(cfg FlowLangExecConfig) *ConnectorTransport {
	client := cfg.HTTPClient
	if client == nil {
		rt := cfg.RoundTripper
		if rt == nil {
			rt = http.DefaultTransport
		}
		client = &http.Client{Transport: rt, Timeout: 30 * time.Second}
	}
	limit := cfg.MaxResponseBytes
	if limit <= 0 {
		limit = defaultFlowMaxResponseBytes
	}
	connURLs := make(map[string]string, len(cfg.ConnectorURLs))
	maps.Copy(connURLs, cfg.ConnectorURLs)
	hdrs := make(map[string]string, len(cfg.Headers))
	maps.Copy(hdrs, cfg.Headers)
	return &ConnectorTransport{
		baseURL: strings.TrimSpace(cfg.BaseURL), connectorURLs: connURLs,
		headers: hdrs, client: client, maxResponseBytes: limit,
	}
}

// Invoke dispatches a FlowLang endpoint request over HTTP with connector URL resolution and pagination support.
func (t *ConnectorTransport) Invoke(ctx context.Context, req flowlang.TransportRequest) (*flowlang.TransportResponse, error) {
	if req.Endpoint == nil {
		return nil, errors.New("bizruntime: flowlang transport missing endpoint")
	}
	envVars := flowEnvVarsFromContext(ctx)
	baseURL := t.resolveConnectorBaseURL(req.Endpoint.Connector, envVars)
	if baseURL == "" {
		return nil, fmt.Errorf("bizruntime: no base URL configured for connector %q", req.Endpoint.Connector)
	}
	method := strings.ToUpper(strings.TrimSpace(req.Endpoint.Method))
	if method == "" {
		method = http.MethodPost
	}
	resolvedPath, remainingParams := interpolateEndpointPath(req.Endpoint.Path, req.Params)
	fullURL, bodyReader, err := buildFlowHTTPRequestPayload(baseURL, resolvedPath, method, req, remainingParams)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if bodyReader != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range t.headers {
		httpReq.Header.Set(k, v)
	}
	for k, v := range envVars {
		if hdrName, ok := strings.CutPrefix(k, "header."); ok && strings.TrimSpace(hdrName) != "" {
			httpReq.Header.Set(hdrName, v)
		}
	}
	resp, err := t.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, t.maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > t.maxResponseBytes {
		return nil, fmt.Errorf("bizruntime: flowlang response exceeds %d bytes", t.maxResponseBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, flowlang.HTTPStatusError(resp.StatusCode, "")
	}
	val, err := flowlang.DecodeJSONValue(raw)
	if err != nil {
		return nil, err
	}
	return decodeFlowTransportResponse(val, req.Endpoint.Pagination), nil
}

func (t *ConnectorTransport) resolveConnectorBaseURL(connector string, envVars map[string]string) string {
	candidates := []string{envVars["base_url"], t.baseURL}
	if connector != "" {
		candidates = append([]string{
			envVars["connector."+connector+".base_url"],
			envVars[connector+"_base_url"],
			t.connectorURLs[connector],
		}, candidates...)
	}
	for _, u := range candidates {
		if trimmed := strings.TrimSpace(u); trimmed != "" {
			return strings.TrimRight(trimmed, "/")
		}
	}
	return ""
}

func interpolateEndpointPath(rawPath string, params map[string]flowlang.Value) (string, map[string]any) {
	remaining := make(map[string]any, len(params))
	resolved := rawPath
	for k, v := range params {
		if v.IsNull() {
			continue
		}
		if ph := "{" + k + "}"; strings.Contains(resolved, ph) {
			resolved = strings.ReplaceAll(resolved, ph, url.PathEscape(fmt.Sprint(v.ToWireAny())))
			continue
		}
		remaining[k] = v.ToWireAny()
	}
	return resolved, remaining
}

func buildFlowHTTPRequestPayload(
	baseURL, resolvedPath, method string, req flowlang.TransportRequest, params map[string]any,
) (string, io.Reader, error) {
	u, err := url.Parse(baseURL + resolvedPath)
	if err != nil {
		return "", nil, err
	}
	useQueryOnly := method == http.MethodGet || method == http.MethodHead || method == http.MethodDelete
	pageParam, sizeParam, pageInQuery := "page", "page_size", useQueryOnly
	if req.Endpoint != nil && req.Endpoint.Pagination != nil {
		if req.Endpoint.Pagination.PageParam != "" {
			pageParam = req.Endpoint.Pagination.PageParam
		}
		if req.Endpoint.Pagination.SizeParam != "" {
			sizeParam = req.Endpoint.Pagination.SizeParam
		}
		if req.Endpoint.Pagination.In == "query" {
			pageInQuery = true
		}
	}
	q := u.Query()
	if useQueryOnly {
		for k, v := range params {
			q.Set(k, fmt.Sprint(v))
		}
	}
	if pageInQuery {
		if req.Page > 0 {
			q.Set(pageParam, strconv.Itoa(req.Page))
		}
		if req.PageSize > 0 {
			q.Set(sizeParam, strconv.Itoa(req.PageSize))
		}
		if req.Cursor != "" {
			q.Set("cursor", req.Cursor)
		}
	}
	u.RawQuery = q.Encode()
	if useQueryOnly {
		return u.String(), nil, nil
	}
	if !pageInQuery {
		if req.Page > 0 {
			params[pageParam] = req.Page
		}
		if req.PageSize > 0 {
			params[sizeParam] = req.PageSize
		}
		if req.Cursor != "" {
			params["cursor"] = req.Cursor
		}
	}
	bodyBytes, err := json.Marshal(params)
	if err != nil {
		return "", nil, err
	}
	return u.String(), bytes.NewReader(bodyBytes), nil
}

func decodeFlowTransportResponse(val flowlang.Value, pag *flowlang.PaginationSpec) *flowlang.TransportResponse {
	if pag != nil && val.Kind == flowlang.ValMap {
		if itemsVal, ok := val.Map["items"]; ok && itemsVal.Kind == flowlang.ValList {
			out := &flowlang.TransportResponse{Data: itemsVal}
			if v, ok := val.Map["total"]; ok && v.Kind == flowlang.ValInt {
				total := v.Int
				out.Total = &total
			}
			if v, ok := val.Map["has_more"]; ok && v.Kind == flowlang.ValBool {
				out.HasMore = v.Bool
			}
			if v, ok := val.Map["next_cursor"]; ok && v.Kind == flowlang.ValString {
				out.NextCursor = v.Str
			}
			return out
		}
	}
	return &flowlang.TransportResponse{Data: val}
}

// FlowLangAuditSink bridges flowlang.AuditSink into Hub's immutable AuditStore.
type FlowLangAuditSink struct {
	store       AuditStore
	packID      string
	packVersion string
}

// NewFlowLangAuditSink wraps store as a fail-closed flowlang.AuditSink.
func NewFlowLangAuditSink(store AuditStore, packID, packVersion string) *FlowLangAuditSink {
	return &FlowLangAuditSink{store: store, packID: packID, packVersion: packVersion}
}

// Record persists ev into AuditStore, returning any persistence error so commits fail closed.
func (s *FlowLangAuditSink) Record(ctx context.Context, ev flowlang.AuditEvent) error {
	if s == nil || s.store == nil {
		return errors.New("bizruntime: audit store is nil")
	}
	kind := engine.AuditWriteResult
	if ev.Phase == "write_intent" {
		kind = engine.AuditWriteIntent
	}
	ts := ev.Timestamp.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	return s.store.AppendAudit(ctx, BizAuditRecord{
		AuditID: NewAuditID(), Kind: kind, CreatedAt: ts,
		TenantID: ev.Principal.TenantID, FDEUserID: ev.Principal.UserID, SessionID: ev.Principal.SessionID,
		PackID: s.packID, PackVersion: s.packVersion, PackDigest: ev.IRDigest,
		OpID: ev.FlowName, StepID: ev.EndpointID, Status: ev.Status, ErrorMessage: ev.Error,
	})
}
