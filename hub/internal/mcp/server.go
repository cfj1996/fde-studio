package mcp

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
)

const (
	// Built-in hierarchical discovery & active workspace MCP tool names.
	ToolDiscoverDomain       = "hub.discover_domain"
	ToolWorkspaceApplyAction = "hub.workspace.apply_action"
	ToolWorkspaceStage       = "hub.workspace.stage"
	ToolWorkspaceUndo        = "hub.workspace.undo"
	ToolWorkspaceGet         = "hub.workspace.get"

	// MCP Apps (SEP-1865) constants (spec §1.4 & §6.4).
	MCPAppsExtensionKey = "io.modelcontextprotocol/ui"
	MCPAppsMIMEType     = "text/html;profile=mcp-app"
	MCPAppsURIPrefix    = "ui://fde-hub/a2ui/"

	// Streamable HTTP session header.
	HeaderMCPSessionID    = "Mcp-Session-Id"
	HeaderMCPCapabilities = "X-MCP-Capabilities"
	HeaderHostLevel       = "X-Host-Level"
	HeaderFDEHostLevel    = "X-FDE-Host-Level"

	// Default protocol version advertised in initialize response.
	DefaultProtocolVersion = "2026-07-28"
)

// HostCapabilityLevel represents the L0–L3 progressive degradation tier negotiated per host/session (spec §5.2).
type HostCapabilityLevel string

const (
	HostLevelL3MCPApps HostCapabilityLevel = "L3_MCP_APPS"
	HostLevelL2WeCom   HostCapabilityLevel = "L2_WECOM"
	HostLevelL1Basic   HostCapabilityLevel = "L1_BASIC"
	HostLevelL0Text    HostCapabilityLevel = "L0_TEXT"
)

var (
	// ErrPackNotFound is returned by PackRegistry when a pack ID or pinned version does not exist.
	ErrPackNotFound = errors.New("mcp: pack not found")
)

// PackRegistry provides active, version-pinned, and semver-resolved pack lookup across MCP, Control Plane, Approval, and Notify.
type PackRegistry interface {
	ListActivePacks(ctx context.Context) ([]*pack.Pack, error)
	GetActivePack(ctx context.Context, packID string) (*pack.Pack, error)
	GetPack(ctx context.Context, packID, packVersion string) (*pack.Pack, error)
	ResolvePackVersion(ctx context.Context, packID, semverRange string) (*pack.Pack, error)
	FindCapability(ctx context.Context, capabilityID string) (*pack.Pack, pack.Capability, bool, error)
}

// InMemoryPackRegistry is a thread-safe multi-version PackRegistry supporting Version Pinning and rollback.
// It satisfies both mcp.PackRegistry and approval.PackProvider.
type InMemoryPackRegistry struct {
	mu       sync.RWMutex
	versions map[string]map[string]*pack.Pack // packID -> version -> *pack.Pack
	active   map[string]string                // packID -> activeVersion
	order    map[string][]string              // packID -> chronological versions installed
}

// NewInMemoryPackRegistry creates an InMemoryPackRegistry optionally preloaded with packs.
func NewInMemoryPackRegistry(packs ...*pack.Pack) *InMemoryPackRegistry {
	r := &InMemoryPackRegistry{
		versions: make(map[string]map[string]*pack.Pack),
		active:   make(map[string]string),
		order:    make(map[string][]string),
	}
	for _, p := range packs {
		_ = r.Install(p)
	}
	return r
}

// Install adds a pack version and promotes it to the active version while keeping prior versions pinned.
func (r *InMemoryPackRegistry) Install(p *pack.Pack) error {
	if p == nil || strings.TrimSpace(p.Manifest.ID) == "" {
		return errors.New("mcp: pack manifest.id is required")
	}
	ver := strings.TrimSpace(p.Manifest.Version)
	if ver == "" {
		ver = "0.0.0"
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.versions[p.Manifest.ID] == nil {
		r.versions[p.Manifest.ID] = make(map[string]*pack.Pack)
	}
	if _, existed := r.versions[p.Manifest.ID][ver]; !existed {
		r.order[p.Manifest.ID] = append(r.order[p.Manifest.ID], ver)
	}
	r.versions[p.Manifest.ID][ver] = p
	r.active[p.Manifest.ID] = ver
	return nil
}

// SetActiveVersion switches the active version of packID (e.g. rollback) while retaining all versions for pinned reads.
func (r *InMemoryPackRegistry) SetActiveVersion(packID, version string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	vers, ok := r.versions[packID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrPackNotFound, packID)
	}
	if _, ok := vers[version]; !ok {
		return fmt.Errorf("%w: %q version %q", ErrPackNotFound, packID, version)
	}
	r.active[packID] = version
	return nil
}

// ListVersions returns all installed versions and the currently active version for packID.
func (r *InMemoryPackRegistry) ListVersions(packID string) ([]string, string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	vers := append([]string(nil), r.order[packID]...)
	return vers, r.active[packID]
}

// ListActivePacks returns all active packs sorted deterministically by pack ID.
func (r *InMemoryPackRegistry) ListActivePacks(_ context.Context) ([]*pack.Pack, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]string, 0, len(r.active))
	for id := range r.active {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*pack.Pack, 0, len(ids))
	for _, id := range ids {
		if p, ok := r.versions[id][r.active[id]]; ok && p != nil {
			out = append(out, p)
		}
	}
	return out, nil
}

// GetActivePack returns the currently active version of packID.
func (r *InMemoryPackRegistry) GetActivePack(_ context.Context, packID string) (*pack.Pack, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ver, ok := r.active[packID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrPackNotFound, packID)
	}
	p, ok := r.versions[packID][ver]
	if !ok || p == nil {
		return nil, fmt.Errorf("%w: %q version %q", ErrPackNotFound, packID, ver)
	}
	return p, nil
}

// GetPack resolves a pinned (packID, packVersion) pair; if packVersion is empty, returns the active version.
func (r *InMemoryPackRegistry) GetPack(ctx context.Context, packID, packVersion string) (*pack.Pack, error) {
	if strings.TrimSpace(packVersion) == "" {
		return r.GetActivePack(ctx, packID)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	vers, ok := r.versions[packID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrPackNotFound, packID)
	}
	p, ok := vers[packVersion]
	if !ok || p == nil {
		return nil, fmt.Errorf("%w: %q version %q", ErrPackNotFound, packID, packVersion)
	}
	return p, nil
}

// ResolvePackVersion resolves the highest installed semver version of packID matching semverRange.
func (r *InMemoryPackRegistry) ResolvePackVersion(_ context.Context, packID, semverRange string) (*pack.Pack, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	versMap, ok := r.versions[strings.TrimSpace(packID)]
	if !ok || len(versMap) == 0 {
		return nil, fmt.Errorf("%w: %q", ErrPackNotFound, packID)
	}
	versions := make([]string, 0, len(versMap))
	for v := range versMap {
		versions = append(versions, v)
	}
	constraint := strings.TrimSpace(semverRange)
	if constraint == "" {
		constraint = "*"
	}
	bestVer, err := pack.SelectLatestMatchingVersion(versions, constraint)
	if err != nil {
		return nil, fmt.Errorf("%w: %q range %q: %v", ErrPackNotFound, packID, constraint, err)
	}
	p, ok := versMap[bestVer]
	if !ok || p == nil {
		return nil, fmt.Errorf("%w: %q version %q", ErrPackNotFound, packID, bestVer)
	}
	return p, nil
}

// FindCapability searches active packs deterministically for capabilityID.
func (r *InMemoryPackRegistry) FindCapability(ctx context.Context, capabilityID string) (*pack.Pack, pack.Capability, bool, error) {
	activePacks, err := r.ListActivePacks(ctx)
	if err != nil {
		return nil, pack.Capability{}, false, err
	}
	for _, p := range activePacks {
		if cap, ok := p.Capabilities[capabilityID]; ok {
			if cap.ID == "" {
				cap.ID = capabilityID
			}
			return p, cap, true, nil
		}
	}
	return nil, pack.Capability{}, false, nil
}

// JSON-RPC 2.0 wire types for Streamable HTTP Remote MCP.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type RPCResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *RPCError `json:"error,omitempty"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// MCP Tool & Resource schema definitions.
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

type ResourceDescriptor struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MIMEType    string `json:"mimeType"`
}

type ResourceContent struct {
	URI      string `json:"uri"`
	MIMEType string `json:"mimeType"`
	Text     string `json:"text"`
}

// Deps configures the Streamable HTTP Remote MCP Server.
type Deps struct {
	Registry          PackRegistry
	Verifier          *auth.Verifier
	Permissions       *auth.PermissionClient
	CEL               *celengine.Engine
	Executor          *pipeline.Executor
	WorkspaceBus      *workspace.StateBus
	ApprovalEngine    *approval.Engine
	KnowledgeStore    control.KnowledgeStore
	ConnectorResolver pipeline.ConnectorResolver
	HandoffEngine     *HandoffEngine
	Sanitizer         *security.Sanitizer
	HostedH5BaseURL   string
	WSBaseURL         string
	SigningSecret     string
	Budget            PayloadBudgetConfig
	LoopMaxRepeats    int
	LoopWindow        time.Duration
	Now               func() time.Time
}

type sessionState struct {
	HostLevel         HostCapabilityLevel
	ConversationID    string
	ActiveWorkspaceID string
	OwnerID           string
	UpdatedAt         time.Time
}

// Server is the Enterprise Hub Streamable HTTP Remote MCP Server (zero LLM loop).
type Server struct {
	deps      Deps
	loopGuard *LoopGuard
	handoff   *HandoffEngine
	budget    PayloadBudgetConfig
	now       func() time.Time
	sanitizer *security.Sanitizer

	mu       sync.RWMutex
	sessions map[string]*sessionState
}

// NewServer constructs a Remote MCP Server with protocol guardrails, L0–L3 negotiation, and MCP Apps ui:// support.
func NewServer(deps Deps) *Server {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Registry == nil {
		deps.Registry = NewInMemoryPackRegistry()
	}
	if deps.Sanitizer == nil {
		deps.Sanitizer = security.NewSanitizer()
	}
	if deps.HostedH5BaseURL == "" {
		deps.HostedH5BaseURL = "/h5"
	}
	if deps.WSBaseURL == "" {
		deps.WSBaseURL = "/ws"
	}
	if deps.SigningSecret == "" {
		deps.SigningSecret = "fde-hub-ephemeral-signing-key"
	}
	deps.HostedH5BaseURL = strings.TrimRight(deps.HostedH5BaseURL, "/")
	deps.WSBaseURL = strings.TrimRight(deps.WSBaseURL, "/")

	handoff := deps.HandoffEngine
	if handoff == nil {
		handoff, _ = NewHandoffEngine(deps.Registry, deps.Permissions, deps.ConnectorResolver)
	}

	return &Server{
		deps:      deps,
		loopGuard: NewLoopGuard(deps.LoopMaxRepeats, deps.LoopWindow, deps.Now),
		handoff:   handoff,
		budget:    deps.Budget.withDefaults(),
		now:       deps.Now,
		sanitizer: deps.Sanitizer,
		sessions:  make(map[string]*sessionState),
	}
}

// HandoffEngine returns the Server's entity-driven HandoffEngine.
func (s *Server) HandoffEngine() *HandoffEngine {
	return s.handoff
}

// ResolveAuthorizedRuleCitation resolves a guardrail source_doc_ref if and only if principal is authorized.
func (s *Server) ResolveAuthorizedRuleCitation(ctx context.Context, p *pack.Pack, sourceDocRef string, principal *auth.Principal) map[string]any {
	return s.resolveAuthorizedRuleCitation(ctx, p, sourceDocRef, principal)
}

// Handler returns the HTTP handler serving /.well-known/oauth-protected-resource and /mcp.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	if s.deps.Verifier != nil {
		mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.deps.Verifier.ProtectedResourceMetadataHandler())
	} else {
		mux.HandleFunc("GET /.well-known/oauth-protected-resource", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "oauth verifier not configured", http.StatusServiceUnavailable)
		})
	}
	mux.HandleFunc("POST /mcp", s.handleMCP)
	mux.HandleFunc("DELETE /mcp", s.handleMCPDelete)
	return mux
}

func (s *Server) handleMCPDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateRequest(w, r); !ok {
		return
	}
	sid := strings.TrimSpace(r.Header.Get(HeaderMCPSessionID))
	if sid != "" {
		s.mu.Lock()
		delete(s.sessions, sid)
		s.mu.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.authenticateRequest(w, r)
	if !ok {
		return
	}

	ctx := r.Context()
	if tid, tp := r.Header.Get(pipeline.HeaderHubTraceID), r.Header.Get(pipeline.HeaderTraceparent); tid != "" || tp != "" {
		ctx = pipeline.WithTraceContext(ctx, tid, tp)
	}

	var req RPCRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		writeRPC(w, RPCResponse{
			JSONRPC: "2.0",
			Error:   &RPCError{Code: -32700, Message: "parse error: invalid JSON-RPC payload"},
		})
		return
	}

	sessionID := strings.TrimSpace(r.Header.Get(HeaderMCPSessionID))
	if sessionID == "" {
		if req.Method == "initialize" {
			sessionID = generateID("mcp")
		} else {
			sessionID = "stateless:" + principal.Sub
		}
	}
	w.Header().Set(HeaderMCPSessionID, sessionID)

	var resp RPCResponse
	switch req.Method {
	case "initialize":
		resp = s.handleInitialize(r, sessionID, principal, req)
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return
	case "ping":
		resp = RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		resp = s.handleToolsList(ctx, sessionID, principal, req)
	case "tools/call":
		resp = s.handleToolsCall(ctx, r, sessionID, principal, req)
	case "resources/list":
		resp = s.handleResourcesList(ctx, principal, req)
	case "resources/read":
		resp = s.handleResourcesRead(ctx, principal, req)
	default:
		resp = RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32601, Message: fmt.Sprintf("method not found: %q", req.Method)},
		}
	}
	writeRPC(w, resp)
}

func (s *Server) authenticateRequest(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	if s.deps.Verifier == nil {
		http.Error(w, "auth verifier not configured", http.StatusInternalServerError)
		return nil, false
	}
	bearer, err := auth.ExtractBearer(r)
	if err != nil {
		s.deps.Verifier.Challenge401(w)
		return nil, false
	}
	principal, err := s.deps.Verifier.VerifyMCPToken(r.Context(), bearer)
	if err != nil {
		if errors.Is(err, auth.ErrApproveScopeForbiddenOnMCP) || errors.Is(err, auth.ErrKillSwitchBlocked) {
			se := ClassifyErrorSanitized(err, s.sanitizer)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(se)
			return nil, false
		}
		s.deps.Verifier.Challenge401(w)
		return nil, false
	}
	return principal, true
}

func (s *Server) handleInitialize(r *http.Request, sessionID string, principal *auth.Principal, req RPCRequest) RPCResponse {
	var params struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ClientInfo      map[string]any `json:"clientInfo"`
	}
	_ = json.Unmarshal(req.Params, &params)

	level := parseCapabilitiesLevel(params.Capabilities, params.ClientInfo)
	if level == "" {
		level = parseHeaderHostLevel(r)
	}
	if level == "" {
		level = HostLevelL0Text
	}

	s.mu.Lock()
	st := s.getOrCreateSessionLocked(sessionID, principal.Sub)
	st.HostLevel = level
	st.UpdatedAt = s.now().UTC()
	s.mu.Unlock()

	proto := params.ProtocolVersion
	if proto == "" {
		proto = DefaultProtocolVersion
	}

	result := map[string]any{
		"protocolVersion": proto,
		"serverInfo": map[string]any{
			"name":    "fde-enterprise-hub",
			"version": "1.0.0",
		},
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": true},
			"resources": map[string]any{"subscribe": true, "listChanged": true},
			"extensions": map[string]any{
				MCPAppsExtensionKey: map[string]any{
					"mimeTypes": []string{MCPAppsMIMEType},
				},
			},
		},
		"negotiatedHostLevel": string(level),
	}
	return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
}

// handleToolsList implements Stage 1 of two-stage hierarchical discovery (spec §6.1).
// It NEVER dumps all installed pack tools flat; it exposes ONLY hub.discover_domain plus
// active workspace tools when the current session has an active open workspace.
func (s *Server) handleToolsList(ctx context.Context, sessionID string, principal *auth.Principal, req RPCRequest) RPCResponse {
	domains := s.listInstalledDomains(ctx)
	domainDesc := "Discover authorized business capabilities for a specific enterprise domain (lazy per-domain permission filtering)."
	if len(domains) > 0 {
		domainDesc += " Available domains: " + strings.Join(domains, ", ") + "."
	}

	domainProp := map[string]any{
		"type":        "string",
		"description": "Target business domain name to discover authorized tools for.",
	}
	if len(domains) > 0 {
		domainProp["enum"] = domains
	}

	tools := []ToolDefinition{
		{
			Name:        ToolDiscoverDomain,
			Description: domainDesc,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"domain": domainProp,
				},
				"required": []string{"domain"},
			},
		},
	}

	if s.deps.KnowledgeStore != nil {
		tools = append(tools, s.knowledgeSearchToolDef())
	}

	// Append active workspace tools ONLY when this session has an active non-archived workspace.
	if ws := s.findActiveSessionWorkspace(ctx, sessionID, principal.Sub); ws != nil {
		actionDesc := fmt.Sprintf("Apply a domain-level stable-ID atomic action to active workspace %q (v%d).", ws.ID, ws.Version)
		actionEnum := s.workspaceAllowedActionIDs(ctx, ws)
		actionIDProp := map[string]any{"type": "string", "description": "Declared atomic action ID"}
		if len(actionEnum) > 0 {
			actionIDProp["enum"] = actionEnum
		}
		tools = append(tools,
			ToolDefinition{
				Name:        ToolWorkspaceApplyAction,
				Description: actionDesc,
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workspace_id": map[string]any{"type": "string", "default": ws.ID},
						"action_id":    actionIDProp,
						"base_version": map[string]any{"type": "integer"},
						"params":       map[string]any{"type": "object"},
					},
					"required": []string{"action_id", "base_version"},
				},
			},
			ToolDefinition{
				Name:        ToolWorkspaceStage,
				Description: fmt.Sprintf("Run deterministic CEL hard guardrails and stage active workspace %q into a human approval ChangePlan.", ws.ID),
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workspace_id":        map[string]any{"type": "string", "default": ws.ID},
						"capability_id":       map[string]any{"type": "string", "default": ws.CapabilityID},
						"business_object_key": map[string]any{"type": "string"},
					},
				},
			},
			ToolDefinition{
				Name:        ToolWorkspaceUndo,
				Description: fmt.Sprintf("Undo the last mutation on active workspace %q.", ws.ID),
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workspace_id": map[string]any{"type": "string", "default": ws.ID},
					},
				},
			},
			ToolDefinition{
				Name:        ToolWorkspaceGet,
				Description: fmt.Sprintf("Inspect the current state of workspace %q.", ws.ID),
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"workspace_id": map[string]any{"type": "string", "default": ws.ID},
					},
				},
			},
		)
	}

	return RPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  map[string]any{"tools": tools},
	}
}

func (s *Server) handleToolsCall(ctx context.Context, r *http.Request, sessionID string, principal *auth.Principal, req RPCRequest) RPCResponse {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
		Meta      map[string]any `json:"_meta"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32602, Message: "invalid params: tool name is required"},
		}
	}
	if params.Arguments == nil {
		params.Arguments = make(map[string]any)
	}

	hostLevel := s.resolveHostLevel(r, sessionID, params.Meta)

	// Built-in Stage 2 domain discovery & governed Rule KB search (read-only).
	if params.Name == ToolDiscoverDomain {
		res := s.execDiscoverDomain(ctx, params.Arguments, principal)
		return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	}
	if params.Name == ToolKnowledgeSearchRules {
		res := s.handleKnowledgeSearch(ctx, params.Arguments, principal)
		return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	}

	// Session Loop Guard protects against repeated identical tool invocations within 60s.
	if err := s.loopGuard.CheckAndRecord(sessionID, params.Name, params.Arguments); err != nil {
		return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: s.errorToolResult(err)}
	}

	switch params.Name {
	case ToolWorkspaceApplyAction:
		res := s.execWorkspaceApplyAction(ctx, sessionID, params.Arguments, principal, hostLevel)
		return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	case ToolWorkspaceStage:
		res := s.execWorkspaceStage(ctx, sessionID, params.Arguments, principal, hostLevel)
		return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	case ToolWorkspaceUndo:
		res := s.execWorkspaceUndo(ctx, sessionID, params.Arguments, principal, hostLevel)
		return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	case ToolWorkspaceGet:
		res := s.execWorkspaceGet(ctx, sessionID, params.Arguments, principal, hostLevel)
		return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	default:
		res := s.execCapabilityTool(ctx, sessionID, params.Name, params.Arguments, principal, hostLevel)
		return RPCResponse{JSONRPC: "2.0", ID: req.ID, Result: res}
	}
}

// execDiscoverDomain implements Stage 2 hierarchical discovery with lazy per-connector federated
// permission filtering and Fail-Closed semantics (spec §3.5 & §6.1).
func (s *Server) execDiscoverDomain(ctx context.Context, args map[string]any, principal *auth.Principal) ToolCallResult {
	domain := strings.TrimSpace(stringArg(args, "domain"))
	activePacks, err := s.deps.Registry.ListActivePacks(ctx)
	if err != nil {
		return s.errorToolResult(err)
	}

	var matchedCaps []struct {
		pack *pack.Pack
		cap  pack.Capability
	}
	for _, p := range activePacks {
		capIDs := make([]string, 0, len(p.Capabilities))
		for id := range p.Capabilities {
			capIDs = append(capIDs, id)
		}
		sort.Strings(capIDs)
		for _, id := range capIDs {
			c := p.Capabilities[id]
			if c.ID == "" {
				c.ID = id
			}
			capDomain := capabilityDomain(p, c)
			if domain != "" && !strings.EqualFold(capDomain, domain) {
				continue
			}
			matchedCaps = append(matchedCaps, struct {
				pack *pack.Pack
				cap  pack.Capability
			}{pack: p, cap: c})
		}
	}

	tools := make([]ToolDefinition, 0, len(matchedCaps))
	var providerErr error
	deniedCount := 0
	for _, item := range matchedCaps {
		// Kill-switch check (disabled hides capability).
		if s.deps.Verifier != nil {
			if err := s.deps.Verifier.CheckKillSwitch(ctx, item.pack.Manifest.ID, item.cap.ID, false); err != nil {
				continue
			}
		}
		// Federated permission key check (lazy per-connector cache; Fail-Closed on provider error/timeout!).
		if s.deps.Permissions != nil && len(item.cap.RequiredPermissions.Keys) > 0 {
			if _, err := s.deps.Permissions.CheckCapabilityAccess(ctx, item.pack, item.cap.ID, principal, false, false); err != nil {
				if errors.Is(err, auth.ErrPermissionProviderFailed) {
					providerErr = err
				} else {
					deniedCount++
				}
				continue
			}
		}
		schema := item.cap.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		desc := item.cap.Description
		if desc == "" {
			desc = item.cap.Name
		}
		tools = append(tools, ToolDefinition{
			Name:        item.cap.ID,
			Description: desc,
			InputSchema: schema,
			Annotations: map[string]any{
				"pack_id":      item.pack.Manifest.ID,
				"pack_version": item.pack.Manifest.Version,
				"namespace":    item.pack.Manifest.Namespace,
				"surface_id":   item.cap.SurfaceID,
			},
		})
	}

	// Fail-Closed: if the domain's permission provider failed and no tools could be authorized, return UPSTREAM_DOWN error.
	if len(tools) == 0 && providerErr != nil {
		return s.errorToolResult(providerErr)
	}

	payload := map[string]any{
		"domain":       domain,
		"tools":        tools,
		"count":        len(tools),
		"denied_count": deniedCount,
	}
	return jsonToolResult(payload, nil, nil)
}

func (s *Server) execCapabilityTool(ctx context.Context, sessionID, capID string, args map[string]any, principal *auth.Principal, hostLevel HostCapabilityLevel) ToolCallResult {
	p, capSpec, found, err := s.deps.Registry.FindCapability(ctx, capID)
	if err != nil {
		return s.errorToolResult(err)
	}
	if !found {
		return s.errorToolResult(&SemanticError{
			Code:       SemanticCodeNonRetryableBusiness,
			Reason:     ReasonUnknownTool,
			Message:    fmt.Sprintf("unknown capability %q", capID),
			Retryable:  false,
			ActionHint: "Call hub.discover_domain first to discover available tools.",
		})
	}

	// Check pack/capability kill-switch (read path).
	if s.deps.Verifier != nil {
		if err := s.deps.Verifier.CheckKillSwitch(ctx, p.Manifest.ID, capSpec.ID, false); err != nil {
			return s.errorToolResult(err)
		}
	}

	// Enforce federated Permission-Key access (lazy per-connector cache; Fail-Closed on provider failure).
	principalForExec := clonePrincipal(principal)
	if s.deps.Permissions != nil && len(capSpec.RequiredPermissions.Keys) > 0 {
		pset, err := s.deps.Permissions.CheckCapabilityAccess(ctx, p, capSpec.ID, principal, false, false)
		if err != nil {
			return s.errorToolResult(err)
		}
		if pset != nil && len(pset.DataScopes) > 0 {
			principalForExec.DataScopes = pset.DataScopes
		}
	}

	// Run bounded 6-operator query pipeline if configured.
	rawOutput := make(map[string]any)
	if capSpec.QueryPipeline != nil && len(capSpec.QueryPipeline.Steps) > 0 {
		if s.deps.Executor == nil {
			return s.errorToolResult(errors.New("mcp: pipeline executor not configured"))
		}
		execRes, err := s.deps.Executor.Run(ctx, p, *capSpec.QueryPipeline, args, principalForExec)
		if err != nil {
			return s.errorToolResult(err)
		}
		if execRes != nil && execRes.Output != nil {
			rawOutput = execRes.Output
		}
	} else {
		for k, v := range args {
			rawOutput[k] = v
		}
	}

	// Apply cel-go DLP masking by host.trust_tier BEFORE returning any payload to the LLM.
	dlpOutput, err := s.applyDLP(rawOutput, capSpec.DLPRules, principalForExec, hostLevel, args)
	if err != nil {
		return s.errorToolResult(err)
	}

	// Determine whether we should open a collaborative Workspace:
	// 1. Capability binds an A2UI Surface (capSpec.SurfaceID != ""), OR
	// 2. Payload exceeds the 16KB / 50-row LLM Payload Budget (full dataset offloaded to Workspace).
	exceedsBudget, _, _ := NeedsTruncation(dlpOutput, s.budget)
	var ws *workspace.Workspace
	if s.deps.WorkspaceBus != nil && (capSpec.SurfaceID != "" || exceedsBudget) {
		convID := s.sessionConversationID(sessionID, principal.Sub)
		var surfaceVersion, title string
		if surf, ok := p.Surfaces[capSpec.SurfaceID]; ok {
			surfaceVersion = surf.Version
			title = surf.Title
		}
		if title == "" {
			title = capSpec.Name
		}
		if title == "" {
			title = capSpec.ID
		}
		var ttl time.Duration
		if capSpec.WorkspaceTTLSeconds > 0 {
			ttl = time.Duration(capSpec.WorkspaceTTLSeconds) * time.Second
		}
		ws, err = s.deps.WorkspaceBus.Open(ctx, workspace.OpenRequest{
			Namespace:      p.Manifest.Namespace,
			PackID:         p.Manifest.ID,
			PackVersion:    p.Manifest.Version,
			SurfaceID:      capSpec.SurfaceID,
			SurfaceVersion: surfaceVersion,
			CapabilityID:   capSpec.ID,
			Title:          title,
			ConversationID: convID,
			OwnerID:        principal.Sub,
			SiteID:         principal.SiteID,
			BaseSnapshot:   dlpOutput,
			DataModel:      dlpOutput,
			TTL:            ttl,
		})
		if err != nil {
			return s.errorToolResult(err)
		}
		s.recordActiveWorkspace(sessionID, principal.Sub, convID, ws.ID)
	}

	wsID := ""
	if ws != nil {
		wsID = ws.ID
	}

	// Record user capability usage frequency and compute Fail-Closed suggested_next_nodes[].
	if s.handoff != nil && principalForExec != nil {
		s.handoff.RecordUsage(principalForExec.Sub, capSpec.ID)
	}
	var nextNodes []SuggestedNextNode
	if s.handoff != nil {
		nextNodes, _ = s.handoff.ComputeNextNodes(ctx, p, capSpec, dlpOutput, principalForExec)
	}

	// Enforce Payload Budget (<=16KB and <=50 list rows).
	budgetRes := EnforcePayloadBudget(dlpOutput, wsID, s.budget)
	if budgetRes.Truncated {
		if len(nextNodes) > 0 {
			budgetRes.Payload["suggested_next_nodes"] = nextNodes
		}
		return s.formatNegotiatedResult(budgetRes.Payload, ws, capSpec, hostLevel, true)
	}

	envelope := map[string]any{
		"capability_id": capSpec.ID,
		"data":          budgetRes.Payload,
	}
	if ws != nil {
		envelope["workspace_id"] = ws.ID
		envelope["workspace_version"] = ws.Version
	}
	if capSpec.DeepLinkURL != "" {
		envelope["deep_link_url"] = capSpec.DeepLinkURL
	}
	if len(nextNodes) > 0 {
		envelope["suggested_next_nodes"] = nextNodes
	}
	return s.formatNegotiatedResult(envelope, ws, capSpec, hostLevel, false)
}

func (s *Server) execWorkspaceApplyAction(ctx context.Context, sessionID string, args map[string]any, principal *auth.Principal, hostLevel HostCapabilityLevel) ToolCallResult {
	if s.deps.WorkspaceBus == nil {
		return s.errorToolResult(errors.New("mcp: workspace state bus not configured"))
	}
	wsID := s.resolveWorkspaceID(sessionID, principal.Sub, args)
	if wsID == "" {
		return s.errorToolResult(&SemanticError{
			Code:      SemanticCodeNonRetryableBusiness,
			Reason:    ReasonInvalidArguments,
			Message:   "workspace_id is required (no active workspace in session)",
			Retryable: false,
		})
	}
	actionID := strings.TrimSpace(stringArg(args, "action_id"))
	if actionID == "" {
		return s.errorToolResult(&SemanticError{
			Code:      SemanticCodeNonRetryableBusiness,
			Reason:    ReasonInvalidArguments,
			Message:   "action_id is required",
			Retryable: false,
		})
	}
	baseVersion := int64Arg(args, "base_version")
	paramsMap, _ := args["params"].(map[string]any)

	ws, err := s.deps.WorkspaceBus.Get(ctx, wsID, principal.Sub, "")
	if err != nil {
		return s.errorToolResult(err)
	}

	// Check pack/capability write kill-switch.
	if s.deps.Verifier != nil {
		if err := s.deps.Verifier.CheckKillSwitch(ctx, ws.PackID, ws.CapabilityID, true); err != nil {
			return s.errorToolResult(err)
		}
	}

	var actionSpec *pack.AtomicActionSpec
	var capSpec pack.Capability
	if p, perr := s.deps.Registry.GetPack(ctx, ws.PackID, ws.PackVersion); perr == nil && p != nil {
		if c, ok := p.Capabilities[ws.CapabilityID]; ok {
			capSpec = c
			for i := range c.AtomicActions {
				if c.AtomicActions[i].ID == actionID {
					sp := c.AtomicActions[i]
					actionSpec = &sp
					break
				}
			}
		}
	}

	updated, err := s.deps.WorkspaceBus.ApplyAction(ctx, ws.ID, principal.Sub, ws.Namespace, workspace.AtomicAction{
		ActionID:    actionID,
		BaseVersion: baseVersion,
		ActorKind:   "agent",
		Params:      paramsMap,
		ActionSpec:  actionSpec,
	})
	if err != nil {
		return s.errorToolResult(err)
	}

	dlpData, err := s.applyDLP(updated.DataModel, capSpec.DLPRules, principal, hostLevel, args)
	if err != nil {
		return s.errorToolResult(err)
	}
	budgetRes := EnforcePayloadBudget(dlpData, updated.ID, s.budget)
	if budgetRes.Truncated {
		return s.formatNegotiatedResult(budgetRes.Payload, updated, capSpec, hostLevel, true)
	}
	envelope := map[string]any{
		"workspace_id":      updated.ID,
		"workspace_version": updated.Version,
		"status":            updated.Status,
		"data":              budgetRes.Payload,
	}
	return s.formatNegotiatedResult(envelope, updated, capSpec, hostLevel, false)
}

func (s *Server) execWorkspaceStage(ctx context.Context, sessionID string, args map[string]any, principal *auth.Principal, hostLevel HostCapabilityLevel) ToolCallResult {
	if s.deps.ApprovalEngine == nil || s.deps.WorkspaceBus == nil {
		return s.errorToolResult(errors.New("mcp: approval engine or workspace bus not configured"))
	}
	wsID := s.resolveWorkspaceID(sessionID, principal.Sub, args)
	if wsID == "" {
		return s.errorToolResult(&SemanticError{
			Code:      SemanticCodeNonRetryableBusiness,
			Reason:    ReasonInvalidArguments,
			Message:   "workspace_id is required",
			Retryable: false,
		})
	}
	ws, err := s.deps.WorkspaceBus.Get(ctx, wsID, principal.Sub, "")
	if err != nil {
		return s.errorToolResult(err)
	}
	capID := strings.TrimSpace(stringArg(args, "capability_id"))
	if capID == "" {
		capID = ws.CapabilityID
	}

	// Enforce write kill-switch before staging.
	if s.deps.Verifier != nil {
		if err := s.deps.Verifier.CheckKillSwitch(ctx, ws.PackID, capID, true); err != nil {
			return s.errorToolResult(err)
		}
	}

	p, err := s.deps.Registry.GetPack(ctx, ws.PackID, ws.PackVersion)
	if err != nil {
		return s.errorToolResult(err)
	}

	// Enforce federated permission check before staging.
	if s.deps.Permissions != nil {
		if capSpec, ok := p.Capabilities[capID]; ok && len(capSpec.RequiredPermissions.Keys) > 0 {
			if _, err := s.deps.Permissions.CheckCapabilityAccess(ctx, p, capID, principal, false, false); err != nil {
				return s.errorToolResult(err)
			}
		}
	}

	plan, err := s.deps.ApprovalEngine.StageFromWorkspace(ctx, approval.StageRequest{
		Pack:              p,
		WorkspaceID:       ws.ID,
		CapabilityID:      capID,
		Actor:             principal,
		BusinessObjectKey: stringArg(args, "business_object_key"),
		TraceID:           pipeline.TraceIDFromContext(ctx),
	})
	if err != nil {
		// Enrich guardrail blocks with permission-checked rule_citation from GuardrailRule.SourceDocRef.
		var guardErr *approval.GuardrailBlockedError
		if errors.As(err, &guardErr) {
			se := ClassifyErrorSanitized(err, s.sanitizer)
			if capSpec, ok := p.Capabilities[capID]; ok {
				for _, gr := range capSpec.Guardrails {
					if gr.ID == guardErr.RuleID && strings.TrimSpace(gr.SourceDocRef) != "" {
						if se.Details == nil {
							se.Details = make(map[string]any)
						}
						se.Details["source_doc_ref"] = gr.SourceDocRef
						if citation := s.resolveAuthorizedRuleCitation(ctx, p, gr.SourceDocRef, principal); citation != nil {
							se.Details["rule_citation"] = citation
						}
						break
					}
				}
			}
			b, _ := json.Marshal(se)
			return ToolCallResult{
				IsError: true,
				Content: []ContentItem{{Type: "text", Text: string(b)}},
			}
		}
		return s.errorToolResult(err)
	}

	capSpec := p.Capabilities[capID]
	diffOut, err := s.applyDLP(plan.Diff, capSpec.DLPRules, principal, hostLevel, args)
	if err != nil {
		return s.errorToolResult(err)
	}
	envelope := map[string]any{
		"change_id":      plan.ChangeID,
		"workspace_id":   plan.WorkspaceID,
		"status":         plan.Status,
		"approver_route": plan.ApproverRoute,
		"approval_url":   plan.ApprovalURL,
		"diff":           diffOut,
		"action_hint":    "Human confirmation is required out-of-band via approval_url; MCP cannot self-approve writes.",
	}
	if s.handoff != nil {
		if nextNodes, _ := s.handoff.ComputeNextNodes(ctx, p, capSpec, ws.DataModel, principal); len(nextNodes) > 0 {
			envelope["suggested_next_nodes"] = nextNodes
		}
	}
	return s.formatNegotiatedResult(envelope, ws, capSpec, hostLevel, false)
}

func (s *Server) execWorkspaceUndo(ctx context.Context, sessionID string, args map[string]any, principal *auth.Principal, hostLevel HostCapabilityLevel) ToolCallResult {
	if s.deps.WorkspaceBus == nil {
		return s.errorToolResult(errors.New("mcp: workspace state bus not configured"))
	}
	wsID := s.resolveWorkspaceID(sessionID, principal.Sub, args)
	ws, err := s.deps.WorkspaceBus.Undo(ctx, wsID, principal.Sub)
	if err != nil {
		return s.errorToolResult(err)
	}
	envelope := map[string]any{
		"workspace_id":      ws.ID,
		"workspace_version": ws.Version,
		"status":            ws.Status,
	}
	return s.formatNegotiatedResult(envelope, ws, pack.Capability{ID: ws.CapabilityID}, hostLevel, false)
}

func (s *Server) execWorkspaceGet(ctx context.Context, sessionID string, args map[string]any, principal *auth.Principal, hostLevel HostCapabilityLevel) ToolCallResult {
	if s.deps.WorkspaceBus == nil {
		return s.errorToolResult(errors.New("mcp: workspace state bus not configured"))
	}
	wsID := s.resolveWorkspaceID(sessionID, principal.Sub, args)
	ws, err := s.deps.WorkspaceBus.Get(ctx, wsID, principal.Sub, "")
	if err != nil {
		return s.errorToolResult(err)
	}
	var capSpec pack.Capability
	if p, perr := s.deps.Registry.GetPack(ctx, ws.PackID, ws.PackVersion); perr == nil && p != nil {
		capSpec = p.Capabilities[ws.CapabilityID]
	}
	dlpData, err := s.applyDLP(ws.DataModel, capSpec.DLPRules, principal, hostLevel, args)
	if err != nil {
		return s.errorToolResult(err)
	}
	budgetRes := EnforcePayloadBudget(dlpData, ws.ID, s.budget)
	if budgetRes.Truncated {
		return s.formatNegotiatedResult(budgetRes.Payload, ws, capSpec, hostLevel, true)
	}
	envelope := map[string]any{
		"workspace_id":      ws.ID,
		"workspace_version": ws.Version,
		"status":            ws.Status,
		"data":              budgetRes.Payload,
	}
	return s.formatNegotiatedResult(envelope, ws, capSpec, hostLevel, false)
}

// handleResourcesList lists MCP Apps ui://fde-hub/a2ui/<workspaceId> resources owned by principal
// plus any authorized governed Rule KB fde-kb://<doc_id> resources.
func (s *Server) handleResourcesList(ctx context.Context, principal *auth.Principal, req RPCRequest) RPCResponse {
	resources := make([]ResourceDescriptor, 0)
	if s.deps.WorkspaceBus != nil {
		summaries, err := s.deps.WorkspaceBus.ListByOwner(ctx, principal.Sub)
		if err != nil {
			return RPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &RPCError{Code: -32603, Message: s.sanitizer.SanitizeError(err)},
			}
		}
		for _, ws := range summaries {
			if ws.Status == workspace.StatusArchived {
				continue
			}
			name := ws.Title
			if name == "" {
				name = ws.SurfaceID
			}
			if name == "" {
				name = ws.ID
			}
			resources = append(resources, ResourceDescriptor{
				URI:         MCPAppsURIPrefix + ws.ID,
				Name:        name,
				Description: fmt.Sprintf("A2UI Workspace %s (pack %s@%s, v%d)", ws.ID, ws.PackID, ws.PackVersion, ws.Version),
				MIMEType:    MCPAppsMIMEType,
			})
		}
	}
	if kbResources := s.listAuthorizedKnowledgeResources(ctx, principal); len(kbResources) > 0 {
		resources = append(resources, kbResources...)
	}
	return RPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  map[string]any{"resources": resources},
	}
}

// handleResourcesRead renders an MCP Apps (ui://fde-hub/a2ui/<workspaceId>) HTML resource or a
// permission-governed Rule KB (fde-kb://<doc_id>) Markdown resource.
func (s *Server) handleResourcesRead(ctx context.Context, principal *auth.Principal, req RPCRequest) RPCResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32602, Message: "invalid resource read params"},
		}
	}
	if strings.HasPrefix(params.URI, KnowledgeResourceURIPrefix) {
		return s.handleKnowledgeResourceRead(ctx, principal, req, params.URI)
	}
	if !strings.HasPrefix(params.URI, MCPAppsURIPrefix) {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32602, Message: "invalid resource uri; expected ui://fde-hub/a2ui/<workspaceId> or fde-kb://<doc_id>"},
		}
	}
	wsID := strings.TrimPrefix(params.URI, MCPAppsURIPrefix)
	if wsID == "" || s.deps.WorkspaceBus == nil {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32602, Message: "workspace not found"},
		}
	}

	ws, err := s.deps.WorkspaceBus.Get(ctx, wsID, principal.Sub, "")
	if err != nil {
		code := -32603
		if errors.Is(err, workspace.ErrForbiddenOwner) || errors.Is(err, workspace.ErrNamespaceViolation) {
			code = -32003
		}
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: code, Message: s.sanitizer.SanitizeError(err)},
		}
	}

	var surf pack.A2UISurface
	var dlpRules []pack.DLPRule
	if p, perr := s.deps.Registry.GetPack(ctx, ws.PackID, ws.PackVersion); perr == nil && p != nil {
		if sf, ok := p.Surfaces[ws.SurfaceID]; ok {
			surf = sf
		}
		if c, ok := p.Capabilities[ws.CapabilityID]; ok {
			dlpRules = c.DLPRules
		}
	}

	dataModel, err := s.applyDLP(ws.DataModel, dlpRules, principal, HostLevelL3MCPApps, nil)
	if err != nil {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: -32603, Message: s.sanitizer.SanitizeError(err)},
		}
	}

	htmlDoc := s.renderMCPAppHTML(ws, surf, dataModel)
	return RPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]any{
			"contents": []ResourceContent{
				{
					URI:      params.URI,
					MIMEType: MCPAppsMIMEType,
					Text:     htmlDoc,
				},
			},
		},
	}
}

func (s *Server) renderMCPAppHTML(ws *workspace.Workspace, surf pack.A2UISurface, dataModel map[string]any) string {
	wsURL := fmt.Sprintf("%s/workspaces/%s", s.deps.WSBaseURL, url.PathEscape(ws.ID))
	bootstrap := map[string]any{
		"workspace_id":    ws.ID,
		"namespace":       ws.Namespace,
		"pack_id":         ws.PackID,
		"pack_version":    ws.PackVersion,
		"surface_id":      ws.SurfaceID,
		"surface_version": ws.SurfaceVersion,
		"version":         ws.Version,
		"ws_url":          wsURL,
		"surface":         surf,
		"data_model":      dataModel,
	}
	rawJSON, _ := json.Marshal(bootstrap)
	// Prevent </script> breakout inside inline script tag.
	safeJSON := strings.ReplaceAll(string(rawJSON), "</", `<\/`)

	title := surf.Title
	if title == "" {
		title = ws.Title
	}
	if title == "" {
		title = "FDE Workspace " + ws.ID
	}

	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta http-equiv="Content-Security-Policy" content="default-src 'self' 'unsafe-inline'; connect-src %s;" />
<title>%s</title>
</head>
<body>
<div id="fde-a2ui-root" data-workspace-id="%s" data-surface-id="%s"></div>
<script id="fde-a2ui-bootstrap" type="application/json">%s</script>
</body>
</html>`,
		html.EscapeString(s.deps.WSBaseURL),
		html.EscapeString(title),
		html.EscapeString(ws.ID),
		html.EscapeString(ws.SurfaceID),
		safeJSON,
	)
}

// formatNegotiatedResult adapts the tool response according to L0–L3 host capability negotiation (spec §5.2).
func (s *Server) formatNegotiatedResult(payload map[string]any, ws *workspace.Workspace, capSpec pack.Capability, level HostCapabilityLevel, truncated bool) ToolCallResult {
	var extraContent []ContentItem
	var meta map[string]any

	if ws != nil {
		title := ws.Title
		if title == "" {
			title = capSpec.Name
		}
		if title == "" {
			title = ws.ID
		}

		switch level {
		case HostLevelL3MCPApps:
			uri := MCPAppsURIPrefix + ws.ID
			meta = map[string]any{
				"ui": map[string]any{
					"resourceUri": uri,
					"mimeType":    MCPAppsMIMEType,
					"workspaceId": ws.ID,
				},
			}
			extraContent = append(extraContent, ContentItem{
				Type:     "resource_link",
				URI:      uri,
				Name:     title,
				MIMEType: MCPAppsMIMEType,
			})
		case HostLevelL2WeCom:
			h5URL := s.signWorkspaceURL(ws.ID, false)
			payload["hosted_h5_url"] = h5URL
			payload["wecom_card"] = map[string]any{
				"card_type": "text_notice",
				"main_title": map[string]any{
					"title": title,
					"desc":  fmt.Sprintf("Workspace %s (v%d)", ws.ID, ws.Version),
				},
				"sub_title_text": fmt.Sprintf("Namespace: %s | Pack: %s@%s", ws.Namespace, ws.PackID, ws.PackVersion),
				"card_action": map[string]any{
					"type": 1,
					"url":  h5URL,
				},
			}
		default: // L0_TEXT / L1_BASIC
			ottURL := s.signWorkspaceURL(ws.ID, true)
			payload["one_time_url"] = ottURL
			if !truncated {
				payload["text_summary"] = fmt.Sprintf("%s (workspace=%s, v%d). Open browser workspace: %s", title, ws.ID, ws.Version, ottURL)
			}
		}
	}

	return jsonToolResult(payload, extraContent, meta)
}

func (s *Server) signWorkspaceURL(wsID string, oneTime bool) string {
	exp := s.now().UTC().Add(15 * time.Minute).Unix()
	mac := hmac.New(sha256.New, []byte(s.deps.SigningSecret))
	if oneTime {
		nonce := generateID("ott")
		_, _ = fmt.Fprintf(mac, "ott:%s:%s:%d", wsID, nonce, exp)
		sig := hex.EncodeToString(mac.Sum(nil))
		return fmt.Sprintf("%s/workspaces/%s?ott=%s&exp=%d&sig=%s", s.deps.HostedH5BaseURL, url.PathEscape(wsID), url.QueryEscape(nonce), exp, sig)
	}
	_, _ = fmt.Fprintf(mac, "h5:%s:%d", wsID, exp)
	sig := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("%s/workspaces/%s?exp=%d&sig=%s", s.deps.HostedH5BaseURL, url.PathEscape(wsID), exp, sig)
}

func (s *Server) applyDLP(payload map[string]any, rules []pack.DLPRule, principal *auth.Principal, level HostCapabilityLevel, input map[string]any) (map[string]any, error) {
	if payload == nil {
		return map[string]any{}, nil
	}
	if s.deps.CEL == nil || len(rules) == 0 {
		return payload, nil
	}
	trustTier := "EXTERNAL"
	clientID := ""
	sub := ""
	siteID := ""
	if principal != nil {
		if principal.TrustTier != "" {
			trustTier = principal.TrustTier
		}
		clientID = principal.ClientID
		sub = principal.Sub
		siteID = principal.SiteID
	}
	evalCtx := celengine.EvalContext{
		Input: input,
		Draft: payload,
		User: map[string]any{
			"sub":     sub,
			"site_id": siteID,
		},
		Host: map[string]any{
			"trust_tier": trustTier,
			"client_id":  clientID,
			"level":      string(level),
		},
	}
	return s.deps.CEL.ApplyDLP(payload, rules, evalCtx)
}

func (s *Server) errorToolResult(err error) ToolCallResult {
	se := ClassifyErrorSanitized(err, s.sanitizer)
	b, _ := json.Marshal(se)
	return ToolCallResult{
		IsError: true,
		Content: []ContentItem{{Type: "text", Text: string(b)}},
	}
}

func jsonToolResult(payload map[string]any, extra []ContentItem, meta map[string]any) ToolCallResult {
	b, _ := json.Marshal(payload)
	items := make([]ContentItem, 0, 1+len(extra))
	items = append(items, ContentItem{Type: "text", Text: string(b)})
	items = append(items, extra...)
	return ToolCallResult{
		Content: items,
		Meta:    meta,
	}
}

func writeRPC(w http.ResponseWriter, resp RPCResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) getOrCreateSessionLocked(sessionID, ownerID string) *sessionState {
	st, ok := s.sessions[sessionID]
	if !ok {
		st = &sessionState{
			HostLevel:      HostLevelL0Text,
			ConversationID: "conv:" + sessionID,
			OwnerID:        ownerID,
			UpdatedAt:      s.now().UTC(),
		}
		s.sessions[sessionID] = st
	}
	return st
}

func (s *Server) sessionConversationID(sessionID, ownerID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.getOrCreateSessionLocked(sessionID, ownerID)
	return st.ConversationID
}

func (s *Server) recordActiveWorkspace(sessionID, ownerID, convID, wsID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.getOrCreateSessionLocked(sessionID, ownerID)
	st.ConversationID = convID
	st.ActiveWorkspaceID = wsID
	st.UpdatedAt = s.now().UTC()
}

func (s *Server) findActiveSessionWorkspace(ctx context.Context, sessionID, ownerID string) *workspace.Workspace {
	if s.deps.WorkspaceBus == nil {
		return nil
	}
	s.mu.RLock()
	st := s.sessions[sessionID]
	var activeID, convID string
	if st != nil && st.OwnerID == ownerID {
		activeID = st.ActiveWorkspaceID
		convID = st.ConversationID
	}
	s.mu.RUnlock()

	if activeID != "" {
		if ws, err := s.deps.WorkspaceBus.Get(ctx, activeID, ownerID, ""); err == nil && ws.Status != workspace.StatusArchived {
			return ws
		}
	}
	if convID != "" {
		if list, err := s.deps.WorkspaceBus.ListByConversation(ctx, convID, ownerID); err == nil {
			for _, item := range list {
				if item.IsActive && item.Status != workspace.StatusArchived {
					if ws, err := s.deps.WorkspaceBus.Get(ctx, item.ID, ownerID, ""); err == nil {
						return ws
					}
				}
			}
		}
	}
	return nil
}

func (s *Server) resolveWorkspaceID(sessionID, ownerID string, args map[string]any) string {
	if id := strings.TrimSpace(stringArg(args, "workspace_id")); id != "" {
		return id
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if st := s.sessions[sessionID]; st != nil && st.OwnerID == ownerID {
		return st.ActiveWorkspaceID
	}
	return ""
}

func (s *Server) workspaceAllowedActionIDs(ctx context.Context, ws *workspace.Workspace) []string {
	if ws == nil || s.deps.Registry == nil {
		return nil
	}
	p, err := s.deps.Registry.GetPack(ctx, ws.PackID, ws.PackVersion)
	if err != nil || p == nil {
		return nil
	}
	capSpec, ok := p.Capabilities[ws.CapabilityID]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(capSpec.AtomicActions))
	for _, a := range capSpec.AtomicActions {
		if a.ID != "" {
			out = append(out, a.ID)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) listInstalledDomains(ctx context.Context) []string {
	packs, err := s.deps.Registry.ListActivePacks(ctx)
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	for _, p := range packs {
		for id, c := range p.Capabilities {
			if c.ID == "" {
				c.ID = id
			}
			d := capabilityDomain(p, c)
			if d != "" {
				seen[d] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

func (s *Server) resolveHostLevel(r *http.Request, sessionID string, meta map[string]any) HostCapabilityLevel {
	if lvl := parseMetaHostLevel(meta); lvl != "" {
		return lvl
	}
	if lvl := parseHeaderHostLevel(r); lvl != "" {
		return lvl
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if st := s.sessions[sessionID]; st != nil && st.HostLevel != "" {
		return st.HostLevel
	}
	return HostLevelL0Text
}

func parseCapabilitiesLevel(caps, clientInfo map[string]any) HostCapabilityLevel {
	if hasMCPAppsExtension(caps) {
		return HostLevelL3MCPApps
	}
	if v, ok := caps["host_level"].(string); ok {
		if lvl := normalizeHostLevel(v); lvl != "" {
			return lvl
		}
	}
	if v, ok := clientInfo["host_level"].(string); ok {
		if lvl := normalizeHostLevel(v); lvl != "" {
			return lvl
		}
	}
	return ""
}

func hasMCPAppsExtension(caps map[string]any) bool {
	if len(caps) == 0 {
		return false
	}
	if _, ok := caps[MCPAppsExtensionKey]; ok {
		return true
	}
	for _, nestKey := range []string{"extensions", "experimental"} {
		if sub, ok := caps[nestKey].(map[string]any); ok {
			if _, ok := sub[MCPAppsExtensionKey]; ok {
				return true
			}
		}
	}
	return false
}

func parseHeaderHostLevel(r *http.Request) HostCapabilityLevel {
	if r == nil {
		return ""
	}
	if strings.Contains(r.Header.Get(HeaderMCPCapabilities), MCPAppsExtensionKey) {
		return HostLevelL3MCPApps
	}
	for _, h := range []string{HeaderHostLevel, HeaderFDEHostLevel} {
		if lvl := normalizeHostLevel(r.Header.Get(h)); lvl != "" {
			return lvl
		}
	}
	return ""
}

func parseMetaHostLevel(meta map[string]any) HostCapabilityLevel {
	if len(meta) == 0 {
		return ""
	}
	if caps, ok := meta["capabilities"].(map[string]any); ok && hasMCPAppsExtension(caps) {
		return HostLevelL3MCPApps
	}
	if v, ok := meta["host_level"].(string); ok {
		return normalizeHostLevel(v)
	}
	return ""
}

func normalizeHostLevel(raw string) HostCapabilityLevel {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch s {
	case "":
		return ""
	case "L3", "L3_MCP_APPS", strings.ToUpper(MCPAppsExtensionKey):
		return HostLevelL3MCPApps
	case "L2", "L2_WECOM", "WECOM", "DINGTALK":
		return HostLevelL2WeCom
	case "L1", "L1_BASIC":
		return HostLevelL1Basic
	case "L0", "L0_TEXT":
		return HostLevelL0Text
	default:
		return ""
	}
}

func capabilityDomain(p *pack.Pack, c pack.Capability) string {
	if strings.TrimSpace(c.Domain) != "" {
		return strings.TrimSpace(c.Domain)
	}
	if p != nil && strings.TrimSpace(p.Manifest.Namespace) != "" {
		return strings.TrimSpace(p.Manifest.Namespace)
	}
	if idx := strings.IndexByte(c.ID, '.'); idx > 0 {
		return c.ID[:idx]
	}
	return ""
}

func clonePrincipal(p *auth.Principal) *auth.Principal {
	if p == nil {
		return nil
	}
	cp := *p
	cp.AllowedSites = append([]string(nil), p.AllowedSites...)
	cp.Scopes = append([]string(nil), p.Scopes...)
	if p.DataScopes != nil {
		cp.DataScopes = make(map[string][]string, len(p.DataScopes))
		for k, v := range p.DataScopes {
			cp.DataScopes[k] = append([]string(nil), v...)
		}
	}
	return &cp
}

func stringArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	if v, ok := args[key].(string); ok {
		return v
	}
	return ""
}

func int64Arg(args map[string]any, key string) int64 {
	if args == nil {
		return 0
	}
	switch v := args[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	default:
		return 0
	}
}

func generateID(prefix string) string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return prefix + "_" + hex.EncodeToString(buf[:])
}
