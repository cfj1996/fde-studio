package brain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

const (
	DefaultGlobalWindowTurns = 16
	DefaultMaxToolRounds     = 6
	DefaultMaxMemories       = 20
	DefaultRunTimeout        = 2 * time.Minute
)

// AssistantConfig wires the dependencies of the cloud LLM Assistant engine.
type AssistantConfig struct {
	Store                store.Store
	MCP                  mcpclient.Client
	LLM                  LLMProvider
	Preprocessor         MultimodalPreprocessor
	Model                string
	MaxGlobalWindowTurns int
	MaxToolRounds        int
	MaxMemories          int
	RunTimeout           time.Duration
	Now                  func() time.Time
}

// AskRequest represents an incoming user turn from Web SSE, two-way IM long-connection channels,
// or Cloud Scheduled Automations.
type AskRequest struct {
	UserID             string
	HubToken           string // Per-user short-lived Hub JWT (never serialized)
	WorkspaceID        string // Empty => rolling global thread; non-empty => isolated (userID, workspaceID) sub-thread
	Domain             string // Target business domain for workspace-scoped tool loading or explicit discovery
	WorkspaceTitle     string
	Text               string
	Media              []MediaInput
	CrossWorkspaceRefs []store.WorkspaceSummaryRef // Optional lightweight refs to other drafts (never raw chat history)
	Channel            string                      // "web" | "wecom_ws" | "dingtalk_stream" | "feishu_ws" | "automation"
	HostLevel          mcpclient.HostLevel         // L3_WEB (default) or L2_IM
	Scopes             []string                    // Capped strictly at read/stage; approve is rejected
	OnDelta            func(evt store.StreamEvent) // Optional live callback shared by Web SSE & IM streaming cards
}

// Assistant orchestrates LLM generation, sliding-window global threads + UserMemory,
// isolated workspace sub-threads, Enterprise Hub MCP tool execution, and detached reconnectable streams.
type Assistant struct {
	cfg storeAndDeps
	hub *runHub
}

type storeAndDeps struct {
	store                store.Store
	mcp                  mcpclient.Client
	llm                  LLMProvider
	preprocessor         MultimodalPreprocessor
	model                string
	maxGlobalWindowTurns int
	maxToolRounds        int
	maxMemories          int
	runTimeout           time.Duration
	now                  func() time.Time
}

// NewAssistant constructs an Assistant engine with safe production defaults.
func NewAssistant(cfg AssistantConfig) (*Assistant, error) {
	if cfg.Store == nil {
		return nil, errors.New("brain: Store is required")
	}
	if cfg.MCP == nil {
		return nil, errors.New("brain: MCP client is required")
	}
	if cfg.LLM == nil {
		return nil, errors.New("brain: LLMProvider is required")
	}
	if cfg.MaxGlobalWindowTurns <= 0 {
		cfg.MaxGlobalWindowTurns = DefaultGlobalWindowTurns
	}
	if cfg.MaxToolRounds <= 0 {
		cfg.MaxToolRounds = DefaultMaxToolRounds
	}
	if cfg.MaxMemories <= 0 {
		cfg.MaxMemories = DefaultMaxMemories
	}
	if cfg.RunTimeout <= 0 {
		cfg.RunTimeout = DefaultRunTimeout
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	return &Assistant{
		cfg: storeAndDeps{
			store:                cfg.Store,
			mcp:                  cfg.MCP,
			llm:                  cfg.LLM,
			preprocessor:         cfg.Preprocessor,
			model:                strings.TrimSpace(cfg.Model),
			maxGlobalWindowTurns: cfg.MaxGlobalWindowTurns,
			maxToolRounds:        cfg.MaxToolRounds,
			maxMemories:          cfg.MaxMemories,
			runTimeout:           cfg.RunTimeout,
			now:                  cfg.Now,
		},
		hub: newRunHub(cfg.Store),
	}, nil
}

// StartRun validates the request, persists the user message into the appropriate global or workspace-isolated
// thread, and launches LLM + MCP execution in a detached background goroutine so disconnects never cancel work.
func (a *Assistant) StartRun(ctx context.Context, req AskRequest) (*RunHandle, error) {
	userID := strings.TrimSpace(req.UserID)
	if userID == "" {
		return nil, errors.New("brain: user_id is required")
	}
	safeScopes, err := mcpclient.ValidateScopes(req.Scopes)
	if err != nil {
		return nil, err
	}
	if mcpclient.ContainsInlineBase64Blob(req.Text) || mcpclient.ContainsInlineBase64Blob(req.CrossWorkspaceRefs) {
		return nil, mcpclient.ErrRawMediaBlobForbidden
	}

	// Preprocess any multimodal attachments (Voice ASR, Photo OCR/Barcode, Hub R2 upload -> AssetRef).
	userContent, assetRefs, err := a.preprocessRequestMedia(ctx, userID, req)
	if err != nil {
		return nil, err
	}
	if userContent == "" {
		return nil, errors.New("brain: empty user input")
	}

	// Route to rolling global thread or isolated (userID, workspaceID) sub-thread.
	wsID := strings.TrimSpace(req.WorkspaceID)
	var thread *store.Thread
	if wsID == "" {
		thread, err = a.cfg.store.GetOrCreateGlobalThread(ctx, userID)
	} else {
		thread, err = a.cfg.store.GetOrCreateWorkspaceThread(ctx, userID, wsID, strings.TrimSpace(req.Domain), strings.TrimSpace(req.WorkspaceTitle))
	}
	if err != nil {
		return nil, err
	}

	runID := newRunID()
	channel := strings.TrimSpace(req.Channel)
	if channel == "" {
		channel = "web"
	}
	hostLevel := req.HostLevel
	if hostLevel == "" {
		if channel == string(store.IMChannelWeComWS) || channel == string(store.IMChannelDingTalkStream) || channel == string(store.IMChannelFeishuWS) {
			hostLevel = mcpclient.HostLevelL2IM
		} else {
			hostLevel = mcpclient.HostLevelL3Web
		}
	}

	// Persist user message synchronously before returning the RunHandle.
	if _, err := a.cfg.store.AppendMessage(ctx, &store.Message{
		ThreadID:      thread.ID,
		RunID:         runID,
		Role:          store.RoleUser,
		Content:       userContent,
		AssetRefs:     assetRefs,
		WorkspaceRefs: req.CrossWorkspaceRefs,
		Channel:       channel,
	}); err != nil {
		return nil, err
	}

	rs := a.hub.register(runID, thread.ID)
	handle := &RunHandle{
		RunID:       runID,
		ThreadID:    thread.ID,
		ScopeKind:   thread.ScopeKind,
		WorkspaceID: thread.WorkspaceID,
		state:       rs,
		hub:         a.hub,
	}

	// Detach from request cancellation so browser refresh or mobile backgrounding NEVER cancels generation!
	// context.WithoutCancel preserves trace IDs / values while ignoring HTTP request cancellation.
	detachedBase := context.WithoutCancel(ctx)
	runReq := req
	runReq.UserID = userID
	runReq.WorkspaceID = thread.WorkspaceID
	if strings.TrimSpace(runReq.Domain) == "" {
		runReq.Domain = thread.Domain
	}
	runReq.Channel = channel
	runReq.HostLevel = hostLevel
	runReq.Scopes = safeScopes

	go a.executeDetachedRun(detachedBase, rs, thread, runReq)
	return handle, nil
}

// SubscribeRun reconnects to an active or finished run, replaying events with ID > lastEventID
// and streaming any subsequent live events until completion.
func (a *Assistant) SubscribeRun(ctx context.Context, runID string, lastEventID int64) (<-chan store.StreamEvent, error) {
	return a.hub.subscribe(ctx, runID, lastEventID)
}

func (a *Assistant) executeDetachedRun(baseCtx context.Context, rs *runState, thread *store.Thread, req AskRequest) {
	if strings.TrimSpace(req.HubToken) != "" {
		baseCtx = mcpclient.WithCallerHubToken(baseCtx, req.HubToken)
	}
	runCtx, cancel := context.WithTimeout(baseCtx, a.cfg.runTimeout)
	defer cancel()

	var recordedEvents []store.StreamEvent
	emit := func(evt store.StreamEvent) {
		evt.RunID = rs.runID
		evt.ThreadID = thread.ID
		if evt.CreatedAt.IsZero() {
			evt.CreatedAt = a.cfg.now().UTC()
		}
		persisted, err := a.cfg.store.AppendStreamEvent(runCtx, &evt)
		if err == nil && persisted != nil {
			evt = *persisted
		}
		recordedEvents = append(recordedEvents, evt)
		rs.publish(evt)
		if req.OnDelta != nil {
			req.OnDelta(evt)
		}
	}

	emit(store.StreamEvent{
		Type:        store.StreamEventStart,
		WorkspaceID: thread.WorkspaceID,
		Metadata: map[string]any{
			"scope_kind": string(thread.ScopeKind),
			"channel":    req.Channel,
		},
	})

	// 1. Build scoped LLM context (global sliding window + UserMemory OR workspace-isolated sub-thread + CrossWorkspaceRefs).
	messages, err := a.buildPromptMessages(runCtx, thread, req)
	if err != nil {
		emit(store.StreamEvent{Type: store.StreamEventError, Error: err.Error()})
		rs.finish(nil, err)
		return
	}

	// 2. Initialize Hub MCP session and load scoped tools (NEVER flat-dumping all enterprise domains).
	initRes, err := a.cfg.mcp.Initialize(runCtx, mcpclient.InitializeRequest{
		UserID:    req.UserID,
		HostLevel: req.HostLevel,
		Scopes:    req.Scopes,
	})
	if err != nil {
		emit(store.StreamEvent{Type: store.StreamEventError, Error: err.Error()})
		rs.finish(nil, err)
		return
	}
	sessionID := initRes.SessionID
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer closeCancel()
		_ = a.cfg.mcp.CloseSession(closeCtx, req.UserID, sessionID)
	}()

	toolMap, err := a.loadScopedTools(runCtx, thread, req, sessionID)
	if err != nil {
		emit(store.StreamEvent{Type: store.StreamEventError, Error: err.Error()})
		rs.finish(nil, err)
		return
	}

	// 3. Bounded LLM + MCP tool-calling loop.
	var (
		allToolCalls      []store.ToolCallRecord
		linkedWorkspaceID = thread.WorkspaceID
		finalAssistantMsg *store.Message
	)

	for round := 0; round < a.cfg.maxToolRounds; round++ {
		toolsSlice := make([]ToolSpec, 0, len(toolMap))
		for _, spec := range toolMap {
			toolsSlice = append(toolsSlice, spec)
		}

		resp, err := a.cfg.llm.StreamChat(runCtx, ChatRequest{
			Model:    a.cfg.model,
			Messages: messages,
			Tools:    toolsSlice,
		}, func(delta StreamDelta) {
			if delta.Content != "" {
				emit(store.StreamEvent{
					Type:        store.StreamEventDelta,
					Delta:       delta.Content,
					WorkspaceID: linkedWorkspaceID,
				})
			}
		})
		if err != nil {
			emit(store.StreamEvent{Type: store.StreamEventError, Error: err.Error()})
			rs.finish(nil, err)
			return
		}

		if len(resp.ToolCalls) == 0 {
			saved, err := a.cfg.store.AppendMessage(runCtx, &store.Message{
				ThreadID: thread.ID,
				RunID:    rs.runID,
				Role:     store.RoleAssistant,
				Content:  resp.Content,
				Channel:  req.Channel,
			})
			if err != nil {
				emit(store.StreamEvent{Type: store.StreamEventError, Error: err.Error()})
				rs.finish(nil, err)
				return
			}
			finalAssistantMsg = saved
			emit(store.StreamEvent{
				Type:        store.StreamEventDone,
				WorkspaceID: linkedWorkspaceID,
				Metadata: map[string]any{
					"message_id":    saved.ID,
					"finish_reason": resp.FinishReason,
				},
			})
			rs.finish(&RunResult{
				RunID:            rs.runID,
				ThreadID:         thread.ID,
				ScopeKind:        thread.ScopeKind,
				WorkspaceID:      linkedWorkspaceID,
				AssistantMessage: saved,
				ToolCalls:        allToolCalls,
				Events:           recordedEvents,
			}, nil)
			return
		}

		// Record assistant tool_call turn.
		allToolCalls = append(allToolCalls, resp.ToolCalls...)
		_, _ = a.cfg.store.AppendMessage(runCtx, &store.Message{
			ThreadID:  thread.ID,
			RunID:     rs.runID,
			Role:      store.RoleAssistant,
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
			Channel:   req.Channel,
		})
		messages = append(messages, ChatMessage{
			Role:      string(store.RoleAssistant),
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		// Execute each tool call strictly via Enterprise Hub /mcp (capped at read/stage).
		for _, tc := range resp.ToolCalls {
			tcCopy := tc
			emit(store.StreamEvent{
				Type:        store.StreamEventToolCall,
				ToolCall:    &tcCopy,
				WorkspaceID: linkedWorkspaceID,
			})

			toolRes, callErr := a.cfg.mcp.CallTool(runCtx, mcpclient.CallToolRequest{
				UserID:    req.UserID,
				SessionID: sessionID,
				Name:      tc.Name,
				Arguments: tc.Arguments,
				HostLevel: req.HostLevel,
				Scopes:    req.Scopes,
			})

			var toolOutput string
			if callErr != nil {
				toolOutput = fmt.Sprintf(`{"error":%q}`, callErr.Error())
			} else {
				toolOutput = flattenToolResultText(toolRes)
				// Dynamically register newly discovered domain tools after hub.discover_domain.
				if tc.Name == mcpclient.ToolDiscoverDomain && !toolRes.IsError {
					var disc mcpclient.DiscoverDomainResult
					if json.Unmarshal([]byte(toolOutput), &disc) == nil {
						for _, td := range disc.Tools {
							toolMap[td.Name] = mcpToolToSpec(td)
						}
					}
				}
				// Capture workspace linkage when Hub opens or mutates a collaborative workspace.
				if ws := extractWorkspaceID(toolRes, toolOutput); ws != "" && ws != linkedWorkspaceID {
					linkedWorkspaceID = ws
					emit(store.StreamEvent{
						Type:        store.StreamEventWorkspace,
						WorkspaceID: ws,
					})
				}
			}

			emit(store.StreamEvent{
				Type:        store.StreamEventToolResult,
				ToolCall:    &tcCopy,
				ToolResult:  toolOutput,
				WorkspaceID: linkedWorkspaceID,
			})
			wrappedOutput := WrapUntrustedToolOutput(tc.Name, toolOutput)
			_, _ = a.cfg.store.AppendMessage(runCtx, &store.Message{
				ThreadID:   thread.ID,
				RunID:      rs.runID,
				Role:       store.RoleTool,
				Content:    wrappedOutput,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Channel:    req.Channel,
			})
			messages = append(messages, ChatMessage{
				Role:       string(store.RoleTool),
				Content:    wrappedOutput,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
			})
		}
	}

	limitErr := fmt.Errorf("brain: exceeded max tool rounds (%d)", a.cfg.maxToolRounds)
	emit(store.StreamEvent{Type: store.StreamEventError, Error: limitErr.Error()})
	rs.finish(&RunResult{
		RunID:            rs.runID,
		ThreadID:         thread.ID,
		ScopeKind:        thread.ScopeKind,
		WorkspaceID:      linkedWorkspaceID,
		AssistantMessage: finalAssistantMsg,
		ToolCalls:        allToolCalls,
		Events:           recordedEvents,
	}, limitErr)
}
