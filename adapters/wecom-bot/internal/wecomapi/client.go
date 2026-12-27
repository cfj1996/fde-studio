package wecomapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var (
	ErrWeComAPI        = errors.New("wecomapi: wecom API error")
	ErrMissingCode     = errors.New("wecomapi: oauth2 code is required")
	ErrOwnerMismatch   = errors.New("wecomapi: authenticated userid does not match workspace ownerId")
	ErrInvalidH5URL    = errors.New("wecomapi: invalid or expired signed hosted H5 URL")
	ErrBindingNotFound = errors.New("wecomapi: approval binding not found")
)

// ClientConfig configures the WeCom Self-Built App API client.
type ClientConfig struct {
	BaseURL    string // Default: https://qyapi.weixin.qq.com
	CorpID     string
	CorpSecret string
	AgentID    int64
	HTTPClient *http.Client
}

// Client interacts with WeCom Self-Built App REST APIs (access_token, message/send, auth/getuserinfo).
type Client struct {
	cfg        ClientConfig
	httpClient *http.Client
	nowFunc    func() time.Time

	tokenMu     sync.Mutex
	cachedToken string
	tokenExp    time.Time
}

// NewClient constructs a WeCom Self-Built App API client.
func NewClient(cfg ClientConfig) (*Client, error) {
	if strings.TrimSpace(cfg.CorpID) == "" || strings.TrimSpace(cfg.CorpSecret) == "" {
		return nil, errors.New("wecomapi: corp_id and corp_secret are required")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://qyapi.weixin.qq.com"
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &Client{
		cfg:        cfg,
		httpClient: hc,
		nowFunc:    time.Now,
	}, nil
}

// GetAccessToken returns a cached WeCom access_token or refreshes it via /cgi-bin/gettoken.
func (c *Client) GetAccessToken(ctx context.Context) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()

	if c.cachedToken != "" && c.nowFunc().Add(60*time.Second).Before(c.tokenExp) {
		return c.cachedToken, nil
	}

	endpoint := fmt.Sprintf("%s/cgi-bin/gettoken?corpid=%s&corpsecret=%s",
		c.cfg.BaseURL, url.QueryEscape(c.cfg.CorpID), url.QueryEscape(c.cfg.CorpSecret))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("wecomapi: gettoken request: %w", err)
	}
	defer resp.Body.Close()

	var out struct {
		ErrCode     int    `json:"errcode"`
		ErrMsg      string `json:"errmsg"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("wecomapi: decode gettoken: %w", err)
	}
	if out.ErrCode != 0 || out.AccessToken == "" {
		return "", fmt.Errorf("%w: gettoken errcode=%d errmsg=%s", ErrWeComAPI, out.ErrCode, out.ErrMsg)
	}

	ttl := time.Duration(out.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	c.cachedToken = out.AccessToken
	c.tokenExp = c.nowFunc().Add(ttl)
	return c.cachedToken, nil
}

// TemplateCard models WeCom's interactive self-built app template_card payload.
type TemplateCard struct {
	CardType              string              `json:"card_type"` // "text_notice" | "button_interaction"
	Source                *CardSource         `json:"source,omitempty"`
	MainTitle             CardMainTitle       `json:"main_title"`
	SubTitleText          string              `json:"sub_title_text,omitempty"`
	HorizontalContentList []CardKVItem        `json:"horizontal_content_list,omitempty"`
	JumpList              []CardJumpItem      `json:"jump_list,omitempty"`
	CardAction            *CardAction         `json:"card_action,omitempty"`
	TaskID                string              `json:"task_id,omitempty"`
	ButtonList            []CardButton        `json:"button_list,omitempty"`
}

type CardSource struct {
	IconURL   string `json:"icon_url,omitempty"`
	Desc      string `json:"desc"`
	DescColor int    `json:"desc_color,omitempty"`
}

type CardMainTitle struct {
	Title string `json:"title"`
	Desc  string `json:"desc,omitempty"`
}

type CardKVItem struct {
	KeyName string `json:"keyname"`
	Value   string `json:"value"`
}

type CardJumpItem struct {
	Type  int    `json:"type"` // 1 = URL
	URL   string `json:"url"`
	Title string `json:"title"`
}

type CardAction struct {
	Type int    `json:"type"` // 1 = URL
	URL  string `json:"url"`
}

type CardButton struct {
	Text  string `json:"text"`
	Style int    `json:"style,omitempty"` // 1=blue, 2=gray, 3=red
	Key   string `json:"key"`
}

// SendTextMessage sends a plain text app message to a WeCom userid.
func (c *Client) SendTextMessage(ctx context.Context, toUser, content string) error {
	payload := map[string]any{
		"touser":  toUser,
		"msgtype": "text",
		"agentid": c.cfg.AgentID,
		"text": map[string]string{
			"content": content,
		},
	}
	return c.postMessage(ctx, payload)
}

// SendTemplateCard sends an interactive Template Card (with Hosted H5 URLs / action buttons) to a WeCom user.
func (c *Client) SendTemplateCard(ctx context.Context, toUser string, card TemplateCard) error {
	if card.CardType == "" {
		if len(card.ButtonList) > 0 {
			card.CardType = "button_interaction"
		} else {
			card.CardType = "text_notice"
		}
	}
	payload := map[string]any{
		"touser":        toUser,
		"msgtype":       "template_card",
		"agentid":       c.cfg.AgentID,
		"template_card": card,
	}
	return c.postMessage(ctx, payload)
}

func (c *Client) postMessage(ctx context.Context, payload map[string]any) error {
	tok, err := c.GetAccessToken(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/cgi-bin/message/send?access_token=%s", c.cfg.BaseURL, url.QueryEscape(tok))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("wecomapi: message/send: %w", err)
	}
	defer resp.Body.Close()

	var out struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
		MsgID   string `json:"msgid"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return fmt.Errorf("wecomapi: decode message/send: %w", err)
	}
	if out.ErrCode != 0 {
		return fmt.Errorf("%w: message/send errcode=%d errmsg=%s", ErrWeComAPI, out.ErrCode, out.ErrMsg)
	}
	return nil
}

// UserIdentity holds the WeCom user identity resolved from OAuth2 code-to-userid silent login.
type UserIdentity struct {
	UserID     string `json:"userid"`
	UserTicket string `json:"user_ticket,omitempty"`
	OpenID     string `json:"openid,omitempty"`
}

// GetUserInfoByCode exchanges a WeCom OAuth2 silent-login code for a corp userid
// via /cgi-bin/auth/getuserinfo.
func (c *Client) GetUserInfoByCode(ctx context.Context, code string) (*UserIdentity, error) {
	if strings.TrimSpace(code) == "" {
		return nil, ErrMissingCode
	}
	tok, err := c.GetAccessToken(ctx)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/cgi-bin/auth/getuserinfo?access_token=%s&code=%s",
		c.cfg.BaseURL, url.QueryEscape(tok), url.QueryEscape(code))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("wecomapi: auth/getuserinfo: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}

	var out struct {
		ErrCode    int    `json:"errcode"`
		ErrMsg     string `json:"errmsg"`
		UserID     string `json:"userid"`
		UserIDAlt  string `json:"UserId"` // Older WeCom gateways return PascalCase UserId
		UserTicket string `json:"user_ticket"`
		OpenID     string `json:"openid"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("wecomapi: decode getuserinfo: %w", err)
	}
	if out.ErrCode != 0 {
		return nil, fmt.Errorf("%w: getuserinfo errcode=%d errmsg=%s", ErrWeComAPI, out.ErrCode, out.ErrMsg)
	}
	uid := out.UserID
	if uid == "" {
		uid = out.UserIDAlt
	}
	if uid == "" {
		return nil, fmt.Errorf("%w: non-corp user (empty userid, openid=%q)", ErrWeComAPI, out.OpenID)
	}
	return &UserIdentity{
		UserID:     uid,
		UserTicket: out.UserTicket,
		OpenID:     out.OpenID,
	}, nil
}
