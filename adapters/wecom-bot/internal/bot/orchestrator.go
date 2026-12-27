package bot

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/callback"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/mcpclient"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/multimodal"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/wecomapi"
)

// Messenger sends outbound replies and interactive Template Cards to WeCom users.
type Messenger interface {
	SendTextMessage(ctx context.Context, toUser, content string) error
	SendTemplateCard(ctx context.Context, toUser string, card wecomapi.TemplateCard) error
}

// Config configures the WeCom Bot async event orchestrator.
type Config struct {
	DefaultTool       string // Hub MCP entry tool invoked for user intents (default: "hub.discover_domain")
	DefaultNamespace  string // Default pack namespace for R2 evidence uploads
	DefaultPolicyID   string // Default R2 asset policy ID for evidence photos
	UploadImageToR2   bool   // Preserve 3-day WeCom image MediaId as durable Hub R2 AssetRef
	CorpID            string
	AgentID           int64
	OAuthCallbackURL  string // If set, wraps H5 jump links with WeCom OAuth2 silent-login redirect
	Logger            *slog.Logger
}

// Orchestrator wires together callback events, front-end multimodal preprocessing,
// Remote MCP calls (L2_WECOM), WeCom Template Cards, and native approval forwarding.
type Orchestrator struct {
	cfg          Config
	preprocessor *multimodal.Preprocessor
	mcpClient    *mcpclient.Client
	tokens       mcpclient.TokenProvider
	messenger    Messenger
	signer       *wecomapi.HostedURLSigner
	approvals    *wecomapi.ApprovalBridge
	logger       *slog.Logger

	initMu      sync.Mutex
	initialized map[string]bool
}

// NewOrchestrator creates an end-to-end WeCom Bot event orchestrator.
func NewOrchestrator(
	cfg Config,
	preprocessor *multimodal.Preprocessor,
	mcpClient *mcpclient.Client,
	tokens mcpclient.TokenProvider,
	messenger Messenger,
	signer *wecomapi.HostedURLSigner,
	approvals *wecomapi.ApprovalBridge,
) *Orchestrator {
	if cfg.DefaultTool == "" {
		cfg.DefaultTool = "hub.discover_domain"
	}
	if cfg.DefaultNamespace == "" {
		cfg.DefaultNamespace = "default"
	}
	if cfg.DefaultPolicyID == "" {
		cfg.DefaultPolicyID = "wecom_evidence_r2"
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Orchestrator{
		cfg:          cfg,
		preprocessor: preprocessor,
		mcpClient:    mcpClient,
		tokens:       tokens,
		messenger:    messenger,
		signer:       signer,
		approvals:    approvals,
		logger:       logger,
		initialized:  make(map[string]bool),
	}
}

// HandleEvent processes one verified, deduplicated WeCom callback event inside the async worker pool.
func (o *Orchestrator) HandleEvent(ctx context.Context, ev callback.CallbackEvent) error {
	switch strings.ToLower(ev.MsgType) {
	case "event":
		return o.handleSystemEvent(ctx, ev)
	case "text":
		return o.handleIntent(ctx, ev, ev.Content, nil)
	case "voice":
		return o.handleVoice(ctx, ev)
	case "image":
		return o.handleImage(ctx, ev)
	default:
		o.logger.Info("ignoring unsupported wecom msg_type", "msg_type", ev.MsgType, "trace_id", ev.TraceID)
		return nil
	}
}

func (o *Orchestrator) handleVoice(ctx context.Context, ev callback.CallbackEvent) error {
	if o.preprocessor == nil {
		return fmt.Errorf("bot: multimodal preprocessor not configured for voice")
	}
	res, err := o.preprocessor.ProcessVoice(ctx, multimodal.VoiceRequest{
		MediaID: ev.MediaId,
		TraceID: ev.TraceID,
	})
	if err != nil {
		return fmt.Errorf("bot: voice ASR failed: %w", err)
	}
	return o.handleIntent(ctx, ev, res.Text, res)
}

func (o *Orchestrator) handleImage(ctx context.Context, ev callback.CallbackEvent) error {
	if o.preprocessor == nil {
		return fmt.Errorf("bot: multimodal preprocessor not configured for image")
	}

	var hubToken string
	if o.cfg.UploadImageToR2 && o.tokens != nil {
		tok, err := o.tokens.ExchangeForUser(ctx, ev.FromUserName, "", ev.TraceID)
		if err != nil {
			return fmt.Errorf("bot: exchange hub token for R2 upload: %w", err)
		}
		hubToken = tok.AccessToken
	}

	res, err := o.preprocessor.ProcessImage(ctx, multimodal.ImageRequest{
		MediaID:          ev.MediaId,
		TraceID:          ev.TraceID,
		UploadEvidenceR2: o.cfg.UploadImageToR2,
		HubToken:         hubToken,
		Namespace:        o.cfg.DefaultNamespace,
		PolicyID:         o.cfg.DefaultPolicyID,
	})
	if err != nil {
		return fmt.Errorf("bot: image multimodal preprocessing failed: %w", err)
	}
	return o.handleIntent(ctx, ev, res.Text, res)
}

func (o *Orchestrator) handleIntent(ctx context.Context, ev callback.CallbackEvent, intentText string, prep *multimodal.PreprocessResult) error {
	if err := o.ensureInitialized(ctx, ev.FromUserName, ev.TraceID); err != nil {
		return err
	}

	args := map[string]any{
		"query":   strings.TrimSpace(intentText),
		"channel": "wecom",
		"user_id": ev.FromUserName,
	}
	if prep != nil {
		args["input_kind"] = prep.Kind
		if len(prep.StructuredFields) > 0 {
			args["structured_fields"] = prep.StructuredFields
		}
		if len(prep.Barcodes) > 0 {
			args["barcodes"] = prep.Barcodes
		}
		if prep.EvidenceAsset != nil {
			// Pass durable AssetRef only (strictly zero raw Base64).
			args["evidence_asset"] = prep.EvidenceAsset
		}
	}

	toolRes, err := o.mcpClient.CallTool(ctx, ev.FromUserName, o.cfg.DefaultTool, args, ev.TraceID)
	if err != nil {
		return fmt.Errorf("bot: mcp call %s failed: %w", o.cfg.DefaultTool, err)
	}

	card := o.buildReplyCard(ev.FromUserName, ev.TraceID, toolRes, prep)
	if err := o.messenger.SendTemplateCard(ctx, ev.FromUserName, card); err != nil {
		return fmt.Errorf("bot: send template card: %w", err)
	}
	return nil
}

func (o *Orchestrator) handleSystemEvent(ctx context.Context, ev callback.CallbackEvent) error {
	if o.approvals == nil {
		return nil
	}
	switch strings.ToLower(ev.Event) {
	case "sys_approval_change":
		res, err := o.approvals.ForwardNativeApproval(ctx, ev.ApprovalInfo, ev.TraceID)
		if err != nil {
			return fmt.Errorf("bot: forward native approval: %w", err)
		}
		if res.Status == "ignored_pending" {
			return nil
		}
		notifyUser := ev.FromUserName
		if notifyUser == "" && ev.ApprovalInfo != nil {
			notifyUser = ev.ApprovalInfo.Applyer.UserId
		}
		if notifyUser != "" && o.messenger != nil {
			inboxURL := o.buildJumpURL(o.signer.SignInboxURL(notifyUser, "approvals"), "")
			card := wecomapi.TemplateCard{
				CardType:     "text_notice",
				MainTitle:    wecomapi.CardMainTitle{Title: "审批状态已同步至 Enterprise Hub", Desc: res.ChangeID},
				SubTitleText: fmt.Sprintf("审批结果：%s（审批人：%s）", res.Status, res.ApproverUserID),
				HorizontalContentList: []wecomapi.CardKVItem{
					{KeyName: "变更单号", Value: res.ChangeID},
					{KeyName: "状态", Value: res.Status},
				},
				JumpList:   []wecomapi.CardJumpItem{{Type: 1, URL: inboxURL, Title: "查看执行记录"}},
				CardAction: &wecomapi.CardAction{Type: 1, URL: inboxURL},
			}
			_ = o.messenger.SendTemplateCard(ctx, notifyUser, card)
		}
		return nil

	case "template_card_event":
		res, err := o.approvals.ForwardTemplateCardApproval(ctx, ev)
		if err != nil {
			return fmt.Errorf("bot: forward template card approval: %w", err)
		}
		if ev.FromUserName != "" && o.messenger != nil {
			_ = o.messenger.SendTextMessage(ctx, ev.FromUserName,
				fmt.Sprintf("变更单 %s 处理完成，当前状态：%s", res.ChangeID, res.Status))
		}
		return nil
	default:
		return nil
	}
}

func (o *Orchestrator) ensureInitialized(ctx context.Context, userID, traceID string) error {
	o.initMu.Lock()
	done := o.initialized[userID]
	o.initMu.Unlock()
	if done {
		return nil
	}
	if _, err := o.mcpClient.Initialize(ctx, userID, traceID); err != nil {
		return fmt.Errorf("bot: mcp initialize failed: %w", err)
	}
	o.initMu.Lock()
	o.initialized[userID] = true
	o.initMu.Unlock()
	return nil
}

func (o *Orchestrator) buildReplyCard(userID, traceID string, res *mcpclient.ToolCallResult, prep *multimodal.PreprocessResult) wecomapi.TemplateCard {
	title := "业务协同结果"
	desc := "Enterprise Hub · L2_WECOM"
	if res.TemplateCard != nil {
		if t, ok := res.TemplateCard["title"].(string); ok && t != "" {
			title = t
		}
		if s, ok := res.TemplateCard["subtitle"].(string); ok && s != "" {
			desc = s
		}
	}

	summary := res.TextSummary()
	if summary == "" {
		summary = "已生成结构化业务协同工作区，请点击下方入口核对并操作。"
	}

	kvs := []wecomapi.CardKVItem{
		{KeyName: "Trace ID", Value: traceID},
	}
	if res.WorkspaceID != "" {
		kvs = append(kvs, wecomapi.CardKVItem{KeyName: "工作区", Value: res.WorkspaceID})
	}
	if prep != nil && prep.EvidenceAsset != nil {
		kvs = append(kvs, wecomapi.CardKVItem{KeyName: "凭证资产", Value: prep.EvidenceAsset.AssetID})
	}
	if res.ErrorCode != "" {
		kvs = append(kvs, wecomapi.CardKVItem{KeyName: "状态码", Value: res.ErrorCode})
	}

	var jumps []wecomapi.CardJumpItem
	var primaryURL string

	if res.WorkspaceID != "" && o.signer != nil {
		signedWS := o.signer.SignWorkspaceURL(res.WorkspaceID, userID)
		wsLink := o.buildJumpURL(signedWS, res.WorkspaceID)
		jumps = append(jumps, wecomapi.CardJumpItem{Type: 1, URL: wsLink, Title: "打开协同工作区"})
		primaryURL = wsLink
	} else if res.HostedH5URL != "" {
		jumps = append(jumps, wecomapi.CardJumpItem{Type: 1, URL: res.HostedH5URL, Title: "打开工作区"})
		primaryURL = res.HostedH5URL
	}

	if o.signer != nil {
		signedInbox := o.signer.SignInboxURL(userID, "drafts")
		inboxLink := o.buildJumpURL(signedInbox, "")
		jumps = append(jumps, wecomapi.CardJumpItem{Type: 1, URL: inboxLink, Title: "待办与草稿收件箱"})
		if primaryURL == "" {
			primaryURL = inboxLink
		}
	}

	card := wecomapi.TemplateCard{
		CardType:              "text_notice",
		Source:                &wecomapi.CardSource{Desc: "FDE Enterprise Hub"},
		MainTitle:             wecomapi.CardMainTitle{Title: title, Desc: desc},
		SubTitleText:          summary,
		HorizontalContentList: kvs,
		JumpList:              jumps,
	}
	if primaryURL != "" {
		card.CardAction = &wecomapi.CardAction{Type: 1, URL: primaryURL}
	}
	return card
}

func (o *Orchestrator) buildJumpURL(signedH5URL, workspaceID string) string {
	if o.cfg.OAuthCallbackURL != "" && o.cfg.CorpID != "" {
		return wecomapi.WrapWeComOAuth2URL(o.cfg.CorpID, o.cfg.AgentID, o.cfg.OAuthCallbackURL, signedH5URL)
	}
	return signedH5URL
}
