package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	MCPProtocolVersion = "2026-07-28"
)

// UnauthorizedError surfaces RFC 9728 401 WWW-Authenticate challenges from Enterprise Hub.
type UnauthorizedError struct {
	WWWAuthenticate string
	Body            string
}

func (e *UnauthorizedError) Error() string {
	return fmt.Sprintf("mcpclient: unauthorized (www-authenticate=%q)", e.WWWAuthenticate)
}

// RPCError represents a JSON-RPC 2.0 error returned by Hub /mcp.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("mcpclient: rpc error %d: %s", e.Code, e.Message)
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// InitializeResult captures the Hub MCP server's negotiated capabilities.
type InitializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	ServerInfo      map[string]any `json:"serverInfo,omitempty"`
	Capabilities    map[string]any `json:"capabilities,omitempty"`
	ClientTier      string         `json:"clientTier,omitempty"`
	SessionID       string         `json:"-"`
}

// ToolDefinition describes a discoverable MCP tool returned by tools/list.
type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

// ContentBlock is a standard MCP tool content item.
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// ToolCallResult captures both standard MCP content and L2_WECOM structured response fields.
type ToolCallResult struct {
	Content           []ContentBlock `json:"content,omitempty"`
	StructuredContent map[string]any `json:"structuredContent,omitempty"`
	IsError           bool           `json:"isError,omitempty"`

	// Convenience fields extracted from StructuredContent for WeCom L2 rendering.
	ErrorCode    string         `json:"error_code,omitempty"` // RETRYABLE, NON_RETRYABLE_BUSINESS, USER_ACTION_REQUIRED, UPSTREAM_DOWN
	WorkspaceID  string         `json:"workspace_id,omitempty"`
	HostedH5URL  string         `json:"hosted_h5_url,omitempty"`
	TemplateCard map[string]any `json:"template_card,omitempty"`
}

// TextSummary returns concatenated text blocks from the tool result.
func (r *ToolCallResult) TextSummary() string {
	parts := make([]string, 0, len(r.Content))
	for _, c := range r.Content {
		if strings.TrimSpace(c.Text) != "" {
			parts = append(parts, strings.TrimSpace(c.Text))
		}
	}
	return strings.Join(parts, "\n")
}

// ClientConfig configures the Streamable HTTP JSON-RPC 2.0 Remote MCP client.
type ClientConfig struct {
	HubMCPEndpoint string // e.g. https://hub.corp.internal/mcp
	ClientName     string
	ClientVersion  string
	ClientTier     string // Defaults to L2_WECOM
	Tokens         TokenProvider
	HTTPClient     *http.Client
}

// Client calls Enterprise Hub /mcp over Streamable HTTP JSON-RPC 2.0 with L2_WECOM negotiation
// and X-Hub-Trace-Id + traceparent propagation.
type Client struct {
	cfg        ClientConfig
	httpClient *http.Client
	nextID     atomic.Int64

	sessionMu sync.RWMutex
	sessions  map[string]string // per-user Mcp-Session-Id
}

// NewClient constructs a Streamable HTTP Remote MCP client.
func NewClient(cfg ClientConfig) (*Client, error) {
	if strings.TrimSpace(cfg.HubMCPEndpoint) == "" {
		return nil, errors.New("mcpclient: hub_mcp_endpoint is required")
	}
	if cfg.Tokens == nil {
		return nil, errors.New("mcpclient: token provider is required")
	}
	if cfg.ClientName == "" {
		cfg.ClientName = "wecom-bot-adapter"
	}
	if cfg.ClientVersion == "" {
		cfg.ClientVersion = "1.0.0"
	}
	if cfg.ClientTier == "" {
		cfg.ClientTier = DefaultClientTier
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		cfg:        cfg,
		httpClient: hc,
		sessions:   make(map[string]string),
	}, nil
}

// Initialize performs MCP initialize capability negotiation declaring L2_WECOM tier.
func (c *Client) Initialize(ctx context.Context, userID, traceID string) (*InitializeResult, error) {
	params := map[string]any{
		"protocolVersion": MCPProtocolVersion,
		"clientInfo": map[string]any{
			"name":    c.cfg.ClientName,
			"version": c.cfg.ClientVersion,
		},
		"capabilities": map[string]any{
			"experimental": map[string]any{
				"fde.clientTier":     c.cfg.ClientTier,
				"fde.wecomCards":     true,
				"fde.hostedH5Bridge": true,
			},
		},
	}

	raw, sessionID, err := c.callRPC(ctx, userID, "", "initialize", params, traceID)
	if err != nil {
		return nil, err
	}

	var res InitializeResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("mcpclient: decode initialize result: %w", err)
	}
	res.SessionID = sessionID
	if res.ClientTier == "" {
		res.ClientTier = c.cfg.ClientTier
	}
	if sessionID != "" {
		c.sessionMu.Lock()
		c.sessions[userID] = sessionID
		c.sessionMu.Unlock()
	}
	return &res, nil
}

// ListTools fetches the user's permission-filtered top-level tools (hierarchical discovery).
func (c *Client) ListTools(ctx context.Context, userID, traceID string) ([]ToolDefinition, error) {
	raw, _, err := c.callRPC(ctx, userID, "", "tools/list", map[string]any{}, traceID)
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("mcpclient: decode tools/list: %w", err)
	}
	return out.Tools, nil
}

// DiscoverDomain invokes Hub's hierarchical discovery entry tool (hub.discover_domain).
func (c *Client) DiscoverDomain(ctx context.Context, userID, domain, traceID string) (*ToolCallResult, error) {
	return c.CallTool(ctx, userID, "hub.discover_domain", map[string]any{
		"domain": domain,
	}, traceID)
}

// CallTool invokes an MCP tool on Enterprise Hub after verifying arguments contain zero Base64 blobs.
func (c *Client) CallTool(ctx context.Context, userID, toolName string, arguments map[string]any, traceID string) (*ToolCallResult, error) {
	if strings.TrimSpace(toolName) == "" {
		return nil, errors.New("mcpclient: tool name is required")
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	if containsBase64Any(arguments) {
		return nil, ErrBase64Forbidden
	}

	params := map[string]any{
		"name":      toolName,
		"arguments": arguments,
	}

	raw, _, err := c.callRPC(ctx, userID, "", "tools/call", params, traceID)
	if err != nil {
		return nil, err
	}

	var res ToolCallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("mcpclient: decode tools/call result: %w", err)
	}
	enrichToolCallResult(&res)
	return &res, nil
}

func (c *Client) callRPC(ctx context.Context, userID, subjectToken, method string, params any, traceID string) (json.RawMessage, string, error) {
	// Allow one automatic retry if a cached Hub JWT returns 401 (expired/rotated).
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := c.cfg.Tokens.ExchangeForUser(ctx, userID, subjectToken, traceID)
		if err != nil {
			return nil, "", err
		}

		raw, sessionID, unauthErr, err := c.doRPCOnce(ctx, userID, tok.AccessToken, method, params, traceID)
		if unauthErr != nil {
			c.cfg.Tokens.Invalidate(userID)
			if attempt == 0 {
				continue
			}
			return nil, "", unauthErr
		}
		return raw, sessionID, err
	}
	return nil, "", errors.New("mcpclient: exhausted retries")
}

func (c *Client) doRPCOnce(ctx context.Context, userID, bearerToken, method string, params any, traceID string) (json.RawMessage, string, *UnauthorizedError, error) {
	reqPayload := rpcRequest{
		JSONRPC: "2.0",
		ID:      c.nextID.Add(1),
		Method:  method,
		Params:  params,
	}
	bodyBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, "", nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.HubMCPEndpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, "", nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	httpReq.Header.Set("Authorization", "Bearer "+bearerToken)
	httpReq.Header.Set("X-FDE-Client-Tier", c.cfg.ClientTier)
	if traceID != "" {
		httpReq.Header.Set("X-Hub-Trace-Id", traceID)
		httpReq.Header.Set("traceparent", BuildTraceparent(traceID))
	}

	c.sessionMu.RLock()
	if sid := c.sessions[userID]; sid != "" {
		httpReq.Header.Set("Mcp-Session-Id", sid)
	}
	c.sessionMu.RUnlock()

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, "", nil, fmt.Errorf("mcpclient: http call %s: %w", method, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, "", &UnauthorizedError{
			WWWAuthenticate: resp.Header.Get("WWW-Authenticate"),
			Body:            strings.TrimSpace(string(body)),
		}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, "", nil, fmt.Errorf("mcpclient: http %d on %s: %s", resp.StatusCode, method, strings.TrimSpace(string(body)))
	}

	sessionID := resp.Header.Get("Mcp-Session-Id")
	ct := strings.ToLower(resp.Header.Get("Content-Type"))

	var rpcResp rpcResponse
	if strings.Contains(ct, "text/event-stream") {
		rpcResp, err = parseSSEResponse(resp.Body, reqPayload.ID)
		if err != nil {
			return nil, sessionID, nil, err
		}
	} else {
		if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
			return nil, sessionID, nil, fmt.Errorf("mcpclient: decode json-rpc response: %w", err)
		}
	}

	if rpcResp.Error != nil {
		return nil, sessionID, nil, rpcResp.Error
	}
	return rpcResp.Result, sessionID, nil, nil
}

// parseSSEResponse extracts the matching JSON-RPC 2.0 response frame from a Streamable HTTP SSE stream.
func parseSSEResponse(r io.Reader, expectedID int64) (rpcResponse, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	var last rpcResponse
	var found bool
	var dataBuf strings.Builder

	flush := func() bool {
		if dataBuf.Len() == 0 {
			return false
		}
		raw := strings.TrimSpace(dataBuf.String())
		dataBuf.Reset()
		if raw == "" || raw == "[DONE]" {
			return false
		}
		var candidate rpcResponse
		if err := json.Unmarshal([]byte(raw), &candidate); err == nil && (candidate.Result != nil || candidate.Error != nil) {
			last = candidate
			found = true
			if candidate.ID == expectedID {
				return true
			}
		}
		return false
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if flush() {
				return last, nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := scanner.Err(); err != nil {
		return rpcResponse{}, fmt.Errorf("mcpclient: read sse stream: %w", err)
	}
	flush()
	if !found {
		return rpcResponse{}, errors.New("mcpclient: no json-rpc response in sse stream")
	}
	return last, nil
}

func enrichToolCallResult(res *ToolCallResult) {
	if res == nil || res.StructuredContent == nil {
		return
	}
	if v, ok := res.StructuredContent["error_code"].(string); ok {
		res.ErrorCode = v
	}
	if v, ok := res.StructuredContent["workspace_id"].(string); ok {
		res.WorkspaceID = v
	}
	if v, ok := res.StructuredContent["hosted_h5_url"].(string); ok {
		res.HostedH5URL = v
	}
	if v, ok := res.StructuredContent["template_card"].(map[string]any); ok {
		res.TemplateCard = v
	}
}

func containsBase64Any(v any) bool {
	if v == nil {
		return false
	}
	raw, err := json.Marshal(v)
	if err != nil {
		// Fail closed if payload cannot be inspected as JSON.
		return true
	}
	var normalized any
	if err := json.Unmarshal(raw, &normalized); err != nil {
		return true
	}
	return containsBase64Normalized(normalized)
}

func containsBase64Normalized(v any) bool {
	switch val := v.(type) {
	case string:
		lower := strings.ToLower(val)
		return strings.Contains(lower, "data:") && strings.Contains(lower, ";base64,")
	case map[string]any:
		for _, item := range val {
			if containsBase64Normalized(item) {
				return true
			}
		}
	case []any:
		for _, item := range val {
			if containsBase64Normalized(item) {
				return true
			}
		}
	}
	return false
}
