package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// TokenRequest asks a TokenExchanger for a short-lived Enterprise Hub MCP bearer token
// capped strictly to read/stage scopes.
type TokenRequest struct {
	UserID    string
	Scopes    []string
	HostLevel HostLevel
	Audience  string
}

// TokenResult is the exchanged bearer token and granted scopes returned by TokenExchanger.
type TokenResult struct {
	AccessToken string
	Scopes      []string
	ExpiresAt   time.Time
}

// TokenExchanger exchanges a user session into a short-lived Hub MCP token.
// Outbound tokens are strictly capped at read/stage (approve is forbidden).
type TokenExchanger interface {
	Exchange(ctx context.Context, req TokenRequest) (*TokenResult, error)
}

// StaticTokenExchanger is a simple TokenExchanger for local dev and unit tests.
type StaticTokenExchanger struct {
	Token  string
	Scopes []string
}

// Exchange validates scopes and returns the configured static token.
func (s *StaticTokenExchanger) Exchange(_ context.Context, req TokenRequest) (*TokenResult, error) {
	reqScopes, err := ValidateScopes(req.Scopes)
	if err != nil {
		return nil, err
	}
	granted := s.Scopes
	if len(granted) == 0 {
		granted = reqScopes
	}
	granted, err = ValidateScopes(granted)
	if err != nil {
		return nil, err
	}
	return &TokenResult{
		AccessToken: s.Token,
		Scopes:      granted,
		ExpiresAt:   time.Now().UTC().Add(5 * time.Minute),
	}, nil
}

// Wire types matching Enterprise Hub hub/internal/mcp/server.go 100%.

type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("%s (code %d): %s", ErrRPCError.Error(), e.Code, e.Message)
}

func (e *RPCError) Unwrap() error {
	return ErrRPCError
}

type ToolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

type ContentItem struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	URI      string `json:"uri,omitempty"`
	Name     string `json:"name,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
}

type ToolCallResult struct {
	Content []ContentItem  `json:"content"`
	IsError bool           `json:"isError,omitempty"`
	Meta    map[string]any `json:"_meta,omitempty"`
}

// SemanticError mirrors hub/internal/mcp/guardrails.go agent-readable error responses.
type SemanticError struct {
	Code       string         `json:"code"`
	Reason     string         `json:"reason,omitempty"`
	Message    string         `json:"message"`
	Retryable  bool           `json:"retryable"`
	ActionHint string         `json:"action_hint,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

func (e *SemanticError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("%s (%s): %s", e.Code, e.Reason, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Request & response DTOs for MCPClient.

type InitializeRequest struct {
	UserID          string
	SessionID       string
	HostLevel       HostLevel
	Scopes          []string
	ProtocolVersion string
	ClientName      string
	ClientVersion   string
}

type InitializeResult struct {
	SessionID           string         `json:"session_id"`
	ProtocolVersion     string         `json:"protocolVersion"`
	NegotiatedHostLevel string         `json:"negotiatedHostLevel"`
	ServerInfo          map[string]any `json:"serverInfo,omitempty"`
	Capabilities        map[string]any `json:"capabilities,omitempty"`
}

type ListToolsRequest struct {
	UserID    string
	SessionID string
	HostLevel HostLevel
	Scopes    []string
}

type DiscoverDomainRequest struct {
	UserID    string
	SessionID string
	Domain    string
	HostLevel HostLevel
	Scopes    []string
}

type DiscoverDomainResult struct {
	Domain      string           `json:"domain"`
	Tools       []ToolDefinition `json:"tools"`
	Count       int              `json:"count"`
	DeniedCount int              `json:"denied_count"`
}

type CallToolRequest struct {
	UserID    string
	SessionID string
	Name      string
	Arguments map[string]any
	Meta      map[string]any
	HostLevel HostLevel
	Scopes    []string
}

// Client is the interface used by brain and automation to talk to Enterprise Hub /mcp.
type Client interface {
	Initialize(ctx context.Context, req InitializeRequest) (*InitializeResult, error)
	ListTools(ctx context.Context, req ListToolsRequest) ([]ToolDefinition, error)
	DiscoverDomain(ctx context.Context, req DiscoverDomainRequest) (*DiscoverDomainResult, error)
	CallTool(ctx context.Context, req CallToolRequest) (*ToolCallResult, error)
	CloseSession(ctx context.Context, userID, sessionID string) error
}

// HTTPClientConfig configures the Streamable HTTP Remote MCP client targeting Enterprise Hub.
type HTTPClientConfig struct {
	HubBaseURL     string
	TokenExchanger TokenExchanger
	HTTPClient     *http.Client
	Audience       string
	ClientName     string
	ClientVersion  string
}

// HTTPClient implements standard Streamable HTTP Remote MCP over POST/DELETE /mcp.
type HTTPClient struct {
	mcpURL        string
	exchanger     TokenExchanger
	httpClient    *http.Client
	audience      string
	clientName    string
	clientVersion string
	nextID        atomic.Int64
}

// NewHTTPClient creates an Enterprise Hub Streamable HTTP MCP client.
func NewHTTPClient(cfg HTTPClientConfig) (*HTTPClient, error) {
	base := strings.TrimSpace(cfg.HubBaseURL)
	if base == "" {
		return nil, ErrMissingHubURL
	}
	if cfg.TokenExchanger == nil {
		return nil, ErrMissingTokenExchanger
	}
	base = strings.TrimRight(base, "/")
	mcpURL := base
	if !strings.HasSuffix(mcpURL, "/mcp") {
		mcpURL += "/mcp"
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	name := strings.TrimSpace(cfg.ClientName)
	if name == "" {
		name = "fde-agent-web"
	}
	ver := strings.TrimSpace(cfg.ClientVersion)
	if ver == "" {
		ver = "1.0.0"
	}
	return &HTTPClient{
		mcpURL:        mcpURL,
		exchanger:     cfg.TokenExchanger,
		httpClient:    hc,
		audience:      strings.TrimSpace(cfg.Audience),
		clientName:    name,
		clientVersion: ver,
	}, nil
}

// Initialize negotiates MCP protocol version, capabilities, host level, and Mcp-Session-Id with Enterprise Hub.
func (c *HTTPClient) Initialize(ctx context.Context, req InitializeRequest) (*InitializeResult, error) {
	hostLevel := normalizeClientHostLevel(req.HostLevel)
	proto := strings.TrimSpace(req.ProtocolVersion)
	if proto == "" {
		proto = DefaultProtocolVersion
	}
	clientName := strings.TrimSpace(req.ClientName)
	if clientName == "" {
		clientName = c.clientName
	}
	clientVer := strings.TrimSpace(req.ClientVersion)
	if clientVer == "" {
		clientVer = c.clientVersion
	}

	caps := map[string]any{
		"host_level": string(hostLevel),
	}
	if hostLevel == HostLevelL3Web {
		caps["extensions"] = map[string]any{
			MCPAppsExtensionKey: map[string]any{
				"mimeTypes": []string{MCPAppsMIMEType},
			},
		}
	}

	params := map[string]any{
		"protocolVersion": proto,
		"capabilities":    caps,
		"clientInfo": map[string]any{
			"name":       clientName,
			"version":    clientVer,
			"host_level": string(hostLevel),
		},
	}

	rawRes, sessionID, err := c.doRPC(ctx, rpcCallOpts{
		userID:    req.UserID,
		sessionID: req.SessionID,
		hostLevel: hostLevel,
		scopes:    req.Scopes,
		method:    "initialize",
		params:    params,
	})
	if err != nil {
		return nil, err
	}

	var initRes InitializeResult
	if err := json.Unmarshal(rawRes, &initRes); err != nil {
		return nil, fmt.Errorf("mcpclient: decode initialize result: %w", err)
	}
	initRes.SessionID = sessionID

	// Send best-effort notifications/initialized per MCP Streamable HTTP lifecycle.
	_ = c.sendNotification(ctx, rpcCallOpts{
		userID:    req.UserID,
		sessionID: sessionID,
		hostLevel: hostLevel,
		scopes:    req.Scopes,
		method:    "notifications/initialized",
	})

	return &initRes, nil
}

// ListTools performs Stage 1 hierarchical tool discovery via MCP tools/list.
func (c *HTTPClient) ListTools(ctx context.Context, req ListToolsRequest) ([]ToolDefinition, error) {
	rawRes, _, err := c.doRPC(ctx, rpcCallOpts{
		userID:    req.UserID,
		sessionID: req.SessionID,
		hostLevel: normalizeClientHostLevel(req.HostLevel),
		scopes:    req.Scopes,
		method:    "tools/list",
		params:    map[string]any{},
	})
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Tools []ToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(rawRes, &parsed); err != nil {
		return nil, fmt.Errorf("mcpclient: decode tools/list result: %w", err)
	}
	return parsed.Tools, nil
}

// DiscoverDomain performs Stage 2 domain discovery via hub.discover_domain.
func (c *HTTPClient) DiscoverDomain(ctx context.Context, req DiscoverDomainRequest) (*DiscoverDomainResult, error) {
	res, err := c.CallTool(ctx, CallToolRequest{
		UserID:    req.UserID,
		SessionID: req.SessionID,
		Name:      ToolDiscoverDomain,
		Arguments: map[string]any{"domain": strings.TrimSpace(req.Domain)},
		HostLevel: req.HostLevel,
		Scopes:    req.Scopes,
	})
	if err != nil {
		return nil, err
	}
	if res.IsError {
		return nil, parseToolError(res)
	}
	for _, item := range res.Content {
		if item.Type == "text" && strings.TrimSpace(item.Text) != "" {
			var parsed DiscoverDomainResult
			if err := json.Unmarshal([]byte(item.Text), &parsed); err != nil {
				return nil, fmt.Errorf("mcpclient: decode discover_domain payload: %w", err)
			}
			return &parsed, nil
		}
	}
	return &DiscoverDomainResult{Domain: strings.TrimSpace(req.Domain)}, nil
}

// CallTool invokes an Enterprise Hub MCP tool after enforcing the read/stage scope cap
// and the recursive client-side Base64 media blob guard.
func (c *HTTPClient) CallTool(ctx context.Context, req CallToolRequest) (*ToolCallResult, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("mcpclient: tool name is required")
	}
	if ContainsInlineBase64Blob(req.Arguments) || ContainsInlineBase64Blob(req.Meta) {
		return nil, ErrRawMediaBlobForbidden
	}

	args := req.Arguments
	if args == nil {
		args = map[string]any{}
	}
	hostLevel := normalizeClientHostLevel(req.HostLevel)
	params := map[string]any{
		"name":      strings.TrimSpace(req.Name),
		"arguments": args,
	}
	if len(req.Meta) > 0 {
		params["_meta"] = req.Meta
	}

	rawRes, _, err := c.doRPC(ctx, rpcCallOpts{
		userID:    req.UserID,
		sessionID: req.SessionID,
		hostLevel: hostLevel,
		scopes:    req.Scopes,
		method:    "tools/call",
		params:    params,
	})
	if err != nil {
		return nil, err
	}

	var toolRes ToolCallResult
	if err := json.Unmarshal(rawRes, &toolRes); err != nil {
		return nil, fmt.Errorf("mcpclient: decode tools/call result: %w", err)
	}
	return &toolRes, nil
}

// CloseSession sends DELETE /mcp to cleanly terminate an Enterprise Hub MCP session.
func (c *HTTPClient) CloseSession(ctx context.Context, userID, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	token, err := c.obtainSafeToken(ctx, userID, DefaultScopes(), HostLevelL3Web)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.mcpURL, nil)
	if err != nil {
		return err
	}
	c.applyHeaders(ctx, httpReq, token, sessionID, HostLevelL3Web)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("mcpclient: DELETE /mcp returned HTTP %d", resp.StatusCode)
	}
	return nil
}

type rpcCallOpts struct {
	userID    string
	sessionID string
	hostLevel HostLevel
	scopes    []string
	method    string
	params    any
}

func (c *HTTPClient) obtainSafeToken(ctx context.Context, userID string, scopes []string, hostLevel HostLevel) (string, error) {
	safeScopes, err := ValidateScopes(scopes)
	if err != nil {
		return "", err
	}
	tokRes, err := c.exchanger.Exchange(ctx, TokenRequest{
		UserID:    strings.TrimSpace(userID),
		Scopes:    safeScopes,
		HostLevel: hostLevel,
		Audience:  c.audience,
	})
	if err != nil {
		return "", err
	}
	if tokRes == nil || strings.TrimSpace(tokRes.AccessToken) == "" {
		return "", fmt.Errorf("mcpclient: TokenExchanger returned empty access token")
	}
	if len(tokRes.Scopes) > 0 {
		if _, err := ValidateScopes(tokRes.Scopes); err != nil {
			return "", err
		}
	}
	if err := ValidateTokenJWTScopes(tokRes.AccessToken); err != nil {
		return "", err
	}
	return strings.TrimSpace(tokRes.AccessToken), nil
}

func (c *HTTPClient) doRPC(ctx context.Context, opts rpcCallOpts) (json.RawMessage, string, error) {
	token, err := c.obtainSafeToken(ctx, opts.userID, opts.scopes, opts.hostLevel)
	if err != nil {
		return nil, "", err
	}

	var rawParams json.RawMessage
	if opts.params != nil {
		b, err := json.Marshal(opts.params)
		if err != nil {
			return nil, "", fmt.Errorf("mcpclient: marshal params: %w", err)
		}
		rawParams = b
	}

	rpcReq := RPCRequest{
		JSONRPC: "2.0",
		ID:      c.nextID.Add(1),
		Method:  opts.method,
		Params:  rawParams,
	}
	bodyBytes, err := json.Marshal(rpcReq)
	if err != nil {
		return nil, "", fmt.Errorf("mcpclient: marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.mcpURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, "", fmt.Errorf("mcpclient: build request: %w", err)
	}
	c.applyHeaders(ctx, httpReq, token, opts.sessionID, opts.hostLevel)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, "", fmt.Errorf("mcpclient: http call %s: %w", opts.method, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, "", fmt.Errorf("mcpclient: read response: %w", err)
	}

	sessionID := strings.TrimSpace(resp.Header.Get(HeaderMCPSessionID))
	if sessionID == "" {
		sessionID = strings.TrimSpace(opts.sessionID)
	}

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		var se SemanticError
		if json.Unmarshal(respBytes, &se) == nil && se.Code != "" {
			return nil, sessionID, &se
		}
		return nil, sessionID, fmt.Errorf("mcpclient: hub rejected request with HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, sessionID, fmt.Errorf("mcpclient: hub returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var rpcResp RPCResponse
	if err := json.Unmarshal(respBytes, &rpcResp); err != nil {
		return nil, sessionID, fmt.Errorf("mcpclient: decode JSON-RPC response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, sessionID, rpcResp.Error
	}
	return rpcResp.Result, sessionID, nil
}

func (c *HTTPClient) sendNotification(ctx context.Context, opts rpcCallOpts) error {
	token, err := c.obtainSafeToken(ctx, opts.userID, opts.scopes, opts.hostLevel)
	if err != nil {
		return err
	}
	rpcReq := RPCRequest{
		JSONRPC: "2.0",
		Method:  opts.method,
	}
	bodyBytes, err := json.Marshal(rpcReq)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.mcpURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	c.applyHeaders(ctx, httpReq, token, opts.sessionID, opts.hostLevel)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (c *HTTPClient) applyHeaders(ctx context.Context, req *http.Request, token, sessionID string, hostLevel HostLevel) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	traceID, traceparent := EnsureTraceHeaders(ctx)
	req.Header.Set(HeaderHubTraceID, traceID)
	req.Header.Set(HeaderTraceparent, traceparent)

	if strings.TrimSpace(sessionID) != "" {
		req.Header.Set(HeaderMCPSessionID, strings.TrimSpace(sessionID))
	}

	req.Header.Set(HeaderHostLevel, string(hostLevel))
	switch hostLevel {
	case HostLevelL3Web:
		req.Header.Set(HeaderFDEHostLevel, "L3_MCP_APPS")
		req.Header.Set(HeaderMCPCapabilities, MCPAppsExtensionKey)
	case HostLevelL2IM:
		req.Header.Set(HeaderFDEHostLevel, "L2_WECOM")
	case HostLevelL1Basic:
		req.Header.Set(HeaderFDEHostLevel, "L1_BASIC")
	default:
		req.Header.Set(HeaderFDEHostLevel, "L0_TEXT")
	}
}

func normalizeClientHostLevel(h HostLevel) HostLevel {
	switch HostLevel(strings.ToUpper(strings.TrimSpace(string(h)))) {
	case HostLevelL3Web:
		return HostLevelL3Web
	case HostLevelL2IM:
		return HostLevelL2IM
	case HostLevelL1Basic:
		return HostLevelL1Basic
	case HostLevelL0Text:
		return HostLevelL0Text
	default:
		return HostLevelL3Web
	}
}

func parseToolError(res *ToolCallResult) error {
	for _, item := range res.Content {
		if item.Type == "text" && strings.TrimSpace(item.Text) != "" {
			var se SemanticError
			if json.Unmarshal([]byte(item.Text), &se) == nil && se.Code != "" {
				return &se
			}
			return fmt.Errorf("mcpclient: tool error: %s", item.Text)
		}
	}
	return fmt.Errorf("mcpclient: tool call failed")
}
