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

	"github.com/cfj1996/fde-studio/hub/internal/pack"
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
// with independent downstream auth, circuit breaker, concurrency bulkhead, and CAP v1 payload normalization (T039).
type MCPProxyExecutor struct {
	Endpoints        map[string]ManagedMCPEndpoint
	HTTPClient       *http.Client
	FailureThreshold int
	Cooldown         time.Duration

	mu       sync.Mutex
	failures map[string]int
	openedAt map[string]time.Time
	sem      chan struct{}
}

func NewMCPProxyExecutor(endpoints map[string]ManagedMCPEndpoint, maxConcurrent int) *MCPProxyExecutor {
	if maxConcurrent <= 0 {
		maxConcurrent = 16
	}
	return &MCPProxyExecutor{
		Endpoints:        endpoints,
		HTTPClient:       &http.Client{Timeout: 5 * time.Second},
		FailureThreshold: 3,
		Cooldown:         15 * time.Second,
		failures:         make(map[string]int),
		openedAt:         make(map[string]time.Time),
		sem:              make(chan struct{}, maxConcurrent),
	}
}

func (e *MCPProxyExecutor) checkCircuit(connectorID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if opened, ok := e.openedAt[connectorID]; ok {
		if time.Since(opened) < e.Cooldown {
			return fmt.Errorf("%w: connector %q circuit open", ErrMCPProxyCircuitOpen, connectorID)
		}
		delete(e.openedAt, connectorID)
		e.failures[connectorID] = 0
	}
	return nil
}

func (e *MCPProxyExecutor) recordFailure(connectorID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failures[connectorID]++
	if e.failures[connectorID] >= e.FailureThreshold {
		e.openedAt[connectorID] = time.Now()
	}
}

func (e *MCPProxyExecutor) recordSuccess(connectorID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failures[connectorID] = 0
	delete(e.openedAt, connectorID)
}

func (e *MCPProxyExecutor) callRemote(ctx context.Context, req InvokeRequest, phase string) (map[string]any, error) {
	if err := e.checkCircuit(req.ConnectorID); err != nil {
		return nil, err
	}
	ep, ok := e.Endpoints[req.ConnectorID]
	if !ok || strings.TrimSpace(ep.EndpointURL) == "" {
		return nil, fmt.Errorf("managed_mcp endpoint not configured for connector %q", req.ConnectorID)
	}

	// Bulkhead isolation: bound concurrent managed_mcp calls so slow/crashing extensions cannot starve Hub.
	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	default:
		return nil, fmt.Errorf("%w: connector %q bulkhead saturated", ErrMCPProxyBulkheadFull, req.ConnectorID)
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
		e.recordFailure(req.ConnectorID)
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	// No-Token-Passthrough: strictly inject downstream service credential, NEVER caller bearer token.
	if strings.TrimSpace(ep.ServiceAuthHeader) != "" {
		httpReq.Header.Set("Authorization", ep.ServiceAuthHeader)
	}

	client := e.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		e.recordFailure(req.ConnectorID)
		return nil, fmt.Errorf("managed_mcp call failed: %w", err)
	}
	defer resp.Body.Close()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		e.recordFailure(req.ConnectorID)
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		e.recordFailure(req.ConnectorID)
		return nil, fmt.Errorf("managed_mcp upstream HTTP %d", resp.StatusCode)
	}
	var rpcResp struct {
		Result map[string]any `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bodyBytes, &rpcResp); err != nil || (rpcResp.Result == nil && rpcResp.Error == nil) {
		e.recordFailure(req.ConnectorID)
		return nil, fmt.Errorf("%w: malformed JSON-RPC response from %q", ErrMCPProxyInvalidPayload, req.ConnectorID)
	}
	if rpcResp.Error != nil {
		e.recordFailure(req.ConnectorID)
		return nil, fmt.Errorf("managed_mcp error: %s", rpcResp.Error.Message)
	}
	e.recordSuccess(req.ConnectorID)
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
