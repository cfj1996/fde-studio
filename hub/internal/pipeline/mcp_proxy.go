package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/security"
)

var (
	ErrMCPProxyCircuitOpen    = errors.New("MCP_PROXY_CIRCUIT_OPEN")
	ErrMCPProxyBulkheadFull   = errors.New("MCP_PROXY_BULKHEAD_FULL")
	ErrMCPProxyInvalidPayload = errors.New("MCP_PROXY_INVALID_PAYLOAD")
)

// ManagedMCPEndpoint configures a downstream managed code-MCP server (No-Token-Passthrough).
type ManagedMCPEndpoint struct {
	EndpointURL       string
	ServiceAuthHeader string // Independent downstream service credential injected by Hub
	Timeout           time.Duration
}

// MCPProxyExecutor delegates `managed_mcp` capabilities to an isolated Streamable HTTP / Sidecar MCP server
// with independent downstream auth, (tenant_id, env, connector_id)-isolated circuit breaker and concurrency bulkhead,
// SSRF protection, and CAP v1 payload normalization (T039 / Spec 007).
type MCPProxyExecutor struct {
	Endpoints        map[string]ManagedMCPEndpoint
	HTTPClient       *http.Client
	FailureThreshold int
	Cooldown         time.Duration
	MaxConcurrent    int

	mu       sync.Mutex
	failures map[string]int
	openedAt map[string]time.Time
	sems     map[string]chan struct{}
}

func NewMCPProxyExecutor(endpoints map[string]ManagedMCPEndpoint, maxConcurrent int) *MCPProxyExecutor {
	if maxConcurrent <= 0 {
		maxConcurrent = 16
	}
	return &MCPProxyExecutor{
		Endpoints:        endpoints,
		HTTPClient:       security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{Timeout: 5 * time.Second}),
		FailureThreshold: 3,
		Cooldown:         15 * time.Second,
		MaxConcurrent:    maxConcurrent,
		failures:         make(map[string]int),
		openedAt:         make(map[string]time.Time),
		sems:             make(map[string]chan struct{}),
	}
}

func mcpPartitionKey(req InvokeRequest) string {
	tid, env := auth.EffectiveTenantEnv(req.Principal)
	return fmt.Sprintf("%s::%s::%s", tid, env, strings.TrimSpace(req.ConnectorID))
}

func (e *MCPProxyExecutor) bulkheadFor(partKey string) chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sems == nil {
		e.sems = make(map[string]chan struct{})
	}
	sem, ok := e.sems[partKey]
	if !ok {
		capSize := e.MaxConcurrent
		if capSize <= 0 {
			capSize = 16
		}
		sem = make(chan struct{}, capSize)
		e.sems[partKey] = sem
	}
	return sem
}

func (e *MCPProxyExecutor) checkCircuit(partKey string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if opened, ok := e.openedAt[partKey]; ok {
		if time.Since(opened) < e.Cooldown {
			return fmt.Errorf("%w: partition %q circuit open", ErrMCPProxyCircuitOpen, partKey)
		}
		delete(e.openedAt, partKey)
		e.failures[partKey] = 0
	}
	return nil
}

func (e *MCPProxyExecutor) recordFailure(partKey string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failures[partKey]++
	if e.failures[partKey] >= e.FailureThreshold {
		e.openedAt[partKey] = time.Now()
	}
}

func (e *MCPProxyExecutor) recordSuccess(partKey string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failures[partKey] = 0
	delete(e.openedAt, partKey)
}

func (e *MCPProxyExecutor) callRemote(ctx context.Context, req InvokeRequest, phase string) (map[string]any, error) {
	partKey := mcpPartitionKey(req)
	if err := e.checkCircuit(partKey); err != nil {
		return nil, err
	}
	ep, ok := e.Endpoints[partKey]
	if !ok {
		ep, ok = e.Endpoints[req.ConnectorID]
	}
	if !ok || strings.TrimSpace(ep.EndpointURL) == "" {
		return nil, fmt.Errorf("managed_mcp endpoint not configured for connector %q", req.ConnectorID)
	}

	// Bulkhead isolation scoped strictly to (tenant_id, env, connector_id) so one tenant cannot starve another.
	sem := e.bulkheadFor(partKey)
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	default:
		return nil, fmt.Errorf("%w: partition %q bulkhead saturated", ErrMCPProxyBulkheadFull, partKey)
	}

	callCtx := ctx
	if ep.Timeout > 0 {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, ep.Timeout)
		defer cancel()
	}

	rpcBody := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      fmt.Sprintf("%s.%s", req.CapabilityID, phase),
			"arguments": req.Input,
		},
	}
	rawBody, _ := json.Marshal(rpcBody)
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, ep.EndpointURL, bytes.NewReader(rawBody))
	if err != nil {
		e.recordFailure(partKey)
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	// No-Token-Passthrough: strictly inject downstream service credential, NEVER caller bearer token.
	if strings.TrimSpace(ep.ServiceAuthHeader) != "" {
		httpReq.Header.Set("Authorization", ep.ServiceAuthHeader)
	}

	client := e.HTTPClient
	if client == nil {
		client = security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{Timeout: 5 * time.Second})
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		e.recordFailure(partKey)
		return nil, fmt.Errorf("managed_mcp call failed: %w", err)
	}
	defer resp.Body.Close()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		e.recordFailure(partKey)
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e.recordFailure(partKey)
		return nil, fmt.Errorf("managed_mcp upstream HTTP %d", resp.StatusCode)
	}
	var rpcResp struct {
		Result map[string]any `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bodyBytes, &rpcResp); err != nil || (rpcResp.Result == nil && rpcResp.Error == nil) {
		e.recordFailure(partKey)
		return nil, fmt.Errorf("%w: malformed JSON-RPC response from %q", ErrMCPProxyInvalidPayload, req.ConnectorID)
	}
	if rpcResp.Error != nil {
		e.recordFailure(partKey)
		return nil, fmt.Errorf("managed_mcp error: %s", rpcResp.Error.Message)
	}
	e.recordSuccess(partKey)
	return rpcResp.Result, nil
}

func (e *MCPProxyExecutor) InvokeQuery(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	data, err := e.callRemote(ctx, req, "query")
	if err != nil {
		return nil, err
	}
	return &InvokeResult{Status: "ok", Data: data, EngineUsed: "managed_mcp"}, nil
}

func (e *MCPProxyExecutor) InvokePrepare(ctx context.Context, req InvokeRequest) (*PrepareResult, error) {
	res, err := e.callRemote(ctx, req, "stage")
	if err != nil {
		return nil, err
	}
	before, _ := res["before"].(map[string]any)
	proposed, _ := res["proposed"].(map[string]any)
	target, _ := res["target"].(map[string]any)
	snapHash, _ := res["snapshot_hash"].(string)
	if snapHash == "" {
		b, _ := json.Marshal(before)
		sum := sha256.Sum256(b)
		snapHash = "sha256:" + hex.EncodeToString(sum[:])
	}
	return &PrepareResult{
		Target:       target,
		Before:       before,
		Proposed:     proposed,
		SnapshotHash: snapHash,
		Review: pack.ApprovalReviewSpec{
			Version: 1,
			Mode:    "confirm",
		},
	}, nil
}

func (e *MCPProxyExecutor) InvokeWrite(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	data, err := e.callRemote(ctx, req, "apply")
	if err != nil {
		return nil, err
	}
	return &InvokeResult{Status: "applied", Data: data, EngineUsed: "managed_mcp"}, nil
}

func (e *MCPProxyExecutor) InvokeReadback(ctx context.Context, req InvokeRequest) (*InvokeResult, error) {
	data, err := e.callRemote(ctx, req, "readback")
	if err != nil {
		return nil, err
	}
	return &InvokeResult{Status: "ok", Data: data, EngineUsed: "managed_mcp"}, nil
}
