package bizsession

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultHubTimeout     = 20 * time.Second
	maxHubResponseBytes   = 4 << 20
	bizRuntimeAPIBasePath = "/api/v2/bizruntime"
)

// HubClientConfig configures the BFF HTTP client targeting Hub /api/v2/bizruntime/*.
type HubClientConfig struct {
	BaseURL      string
	HTTPClient   *http.Client
	DefaultToken string
}

// HubClient proxies authenticated employee runtime operations to Enterprise Hub.
type HubClient struct {
	baseURL      string
	httpClient   *http.Client
	defaultToken string
}

var _ RuntimeClient = (*HubClient)(nil)

// NewHubClient validates BaseURL and constructs a redirect-hardened Hub runtime HTTP client.
func NewHubClient(cfg HubClientConfig) (*HubClient, error) {
	raw := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	u, err := url.Parse(raw)
	if raw == "" || err != nil || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("%w: invalid hub base URL", ErrBadRequest)
	}
	if s := strings.ToLower(u.Scheme); s != "http" && s != "https" {
		return nil, fmt.Errorf("%w: hub base URL must use http or https", ErrBadRequest)
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{
			Timeout:       defaultHubTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return &HubClient{baseURL: raw, httpClient: hc, defaultToken: strings.TrimSpace(cfg.DefaultToken)}, nil
}

func (c *HubClient) GetOAuthStatus(ctx context.Context, token, packID string) (*OAuthStatus, error) {
	var out OAuthStatus
	err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("%s/oauth/%s/status", bizRuntimeAPIBasePath, url.PathEscape(packID)), token, nil, &out)
	return &out, err
}

func (c *HubClient) StartOAuth(ctx context.Context, token, packID, redirectURI string) (*OAuthStartResult, error) {
	var out OAuthStartResult
	body := map[string]string{"redirect_uri": strings.TrimSpace(redirectURI)}
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("%s/oauth/%s/start", bizRuntimeAPIBasePath, url.PathEscape(packID)), token, body, &out)
	return &out, err
}

func (c *HubClient) ExchangeOAuth(ctx context.Context, token, packID string, req OAuthExchangeRequest) (*OAuthStatus, error) {
	var out OAuthStatus
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("%s/oauth/%s/exchange", bizRuntimeAPIBasePath, url.PathEscape(packID)), token, req, &out)
	return &out, err
}

func (c *HubClient) DisconnectOAuth(ctx context.Context, token, packID string) error {
	return c.doJSON(ctx, http.MethodPost, fmt.Sprintf("%s/oauth/%s/disconnect", bizRuntimeAPIBasePath, url.PathEscape(packID)), token, nil, nil)
}

func (c *HubClient) GetCapabilities(ctx context.Context, token, packID string) (*CapabilitiesView, error) {
	var out CapabilitiesView
	if err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("%s/packs/%s/capabilities", bizRuntimeAPIBasePath, url.PathEscape(packID)), token, nil, &out); err != nil {
		return nil, err
	}
	normalizeOperations(out.Operations)
	return &out, nil
}

func (c *HubClient) RunReadOperation(ctx context.Context, token, packID, opID string, input map[string]any, envParams map[string]string) (*ReadResultView, error) {
	payload := map[string]any{"op_id": opID, "input": input, "env_params": envParams}
	var wire wireReadResultView
	if err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("%s/packs/%s/read", bizRuntimeAPIBasePath, url.PathEscape(packID)), token, payload, &wire); err != nil {
		return nil, err
	}
	return wire.toView(), nil
}

func (c *HubClient) OpenDraft(ctx context.Context, token, packID string, req OpenDraftRequest) (*DraftView, error) {
	var out DraftView
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("%s/packs/%s/drafts", bizRuntimeAPIBasePath, url.PathEscape(packID)), token, req, &out)
	return &out, err
}

func (c *HubClient) PatchDraft(ctx context.Context, token, packID, draftID string, req PatchDraftRequest) (*DraftView, error) {
	var out DraftView
	path := fmt.Sprintf("%s/packs/%s/drafts/%s", bizRuntimeAPIBasePath, url.PathEscape(packID), url.PathEscape(draftID))
	err := c.doJSON(ctx, http.MethodPatch, path, token, req, &out)
	return &out, err
}

func (c *HubClient) RequestConfirmation(ctx context.Context, token, packID, draftID string) (*ConfirmView, error) {
	var out ConfirmView
	path := fmt.Sprintf("%s/packs/%s/drafts/%s/confirm-request", bizRuntimeAPIBasePath, url.PathEscape(packID), url.PathEscape(draftID))
	err := c.doJSON(ctx, http.MethodPost, path, token, nil, &out)
	return &out, err
}

func (c *HubClient) ConfirmAndExecute(ctx context.Context, token, packID, draftID, confirmToken string) (*ExecuteView, error) {
	var out ExecuteView
	path := fmt.Sprintf("%s/packs/%s/drafts/%s/execute", bizRuntimeAPIBasePath, url.PathEscape(packID), url.PathEscape(draftID))
	if err := c.doJSON(ctx, http.MethodPost, path, token, map[string]string{"confirm_token": confirmToken}, &out); err != nil {
		return nil, err
	}
	if out.Report != nil && !out.Report.ReadbackVerified {
		out.Report.ReadbackVerified = computeReadbackVerified(out.Report.Steps)
	}
	return &out, nil
}

func (c *HubClient) doJSON(ctx context.Context, method, path, token string, reqBody, dst any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("%w: marshal hub request: %v", ErrBadRequest, err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("%w: build hub request: %v", ErrUpstream, err)
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	bearer := strings.TrimSpace(token)
	if bearer == "" {
		bearer = c.defaultToken
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxHubResponseBytes))
	if err != nil {
		return fmt.Errorf("%w: read hub response: %v", ErrUpstream, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mapHubError(resp.StatusCode, respBytes)
	}
	if dst == nil || len(bytes.TrimSpace(respBytes)) == 0 {
		return nil
	}
	if err := json.Unmarshal(respBytes, dst); err != nil {
		return fmt.Errorf("%w: decode hub response: %v", ErrUpstream, err)
	}
	return nil
}

func mapHubError(status int, body []byte) error {
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &env)
	code, msg := strings.TrimSpace(env.Error.Code), strings.TrimSpace(env.Error.Message)
	if msg == "" {
		msg = fmt.Sprintf("hub returned HTTP %d", status)
	}
	switch {
	case code == "oauth_reconnect_required":
		return &APIError{Status: http.StatusUnauthorized, Code: "oauth_reconnect_required", Message: msg, Err: ErrOAuthReconnectRequired}
	case status == http.StatusUnauthorized:
		return &APIError{Status: http.StatusUnauthorized, Code: "unauthorized", Message: msg, Err: ErrUnauthorized}
	case code == "draft_revision_conflict":
		return &APIError{Status: http.StatusConflict, Code: "draft_revision_conflict", Message: msg, Err: ErrDraftRevisionConflict}
	case code == "confirm_token_replayed":
		return &APIError{Status: http.StatusConflict, Code: "confirm_token_replayed", Message: msg, Err: ErrConfirmTokenReplayed}
	case status == http.StatusForbidden:
		return &APIError{Status: http.StatusForbidden, Code: "forbidden", Message: msg, Err: ErrForbidden}
	case status == http.StatusNotFound:
		return &APIError{Status: http.StatusNotFound, Code: "not_found", Message: msg, Err: ErrNotFound}
	case status == http.StatusBadRequest:
		return &APIError{Status: http.StatusBadRequest, Code: "bad_request", Message: msg, Err: ErrBadRequest}
	default:
		if code == "" {
			code = "upstream_error"
		}
		return &APIError{Status: status, Code: code, Message: msg, Err: ErrUpstream}
	}
}

func normalizeOperations(ops []OperationSummary) {
	for i := range ops {
		op := &ops[i]
		if op.Description == "" && op.WhenToUse != "" {
			op.Description = op.WhenToUse
		}
		if op.Effect == "" {
			if op.IsWrite {
				op.Effect = op.Role
				if op.Effect == "" {
					op.Effect = "write"
				}
			} else {
				op.Effect = "read"
			}
		}
		if !op.IsWrite && (op.Effect == "read" || op.Role == "read" || op.Role == "get" || op.Role == "list" || op.Role == "query") {
			op.ReadOnly = true
		}
	}
}

func computeReadbackVerified(steps []StepOutcome) bool {
	verified := 0
	for _, st := range steps {
		if st.Status == "succeeded" {
			if !st.ReadbackVerified {
				return false
			}
			verified++
		}
	}
	return verified > 0
}

type wireCandidate struct {
	ID      string            `json:"id"`
	Label   string            `json:"label"`
	Fields  map[string]string `json:"fields"`
	Key     string            `json:"key"`
	Display string            `json:"display"`
	Columns map[string]any    `json:"columns"`
}

type wireReadResultView struct {
	PackID     string          `json:"pack_id"`
	Version    string          `json:"version"`
	OpID       string          `json:"op_id"`
	Status     string          `json:"status"`
	Data       any             `json:"data,omitempty"`
	Steps      map[string]any  `json:"steps,omitempty"`
	Vars       map[string]any  `json:"vars,omitempty"`
	AskField   string          `json:"ask_field,omitempty"`
	AskHint    string          `json:"ask_hint,omitempty"`
	Candidates []wireCandidate `json:"candidates,omitempty"`
	A2UIView   map[string]any  `json:"a2ui_view,omitempty"`
}

func (w wireReadResultView) toView() *ReadResultView {
	cands := make([]DisambiguateCandidate, 0, len(w.Candidates))
	for _, wc := range w.Candidates {
		id := firstNonBlank(wc.ID, wc.Key)
		label := firstNonBlank(wc.Label, wc.Display, id)
		fields := make(map[string]string, len(wc.Fields)+len(wc.Columns))
		for k, v := range wc.Columns {
			fields[k] = fmt.Sprint(v)
		}
		for k, v := range wc.Fields {
			fields[k] = v
		}
		cands = append(cands, DisambiguateCandidate{ID: id, Label: label, Fields: fields})
	}
	return &ReadResultView{
		PackID: w.PackID, Version: w.Version, OpID: w.OpID, Status: w.Status,
		Data: w.Data, Steps: w.Steps, Vars: w.Vars, AskField: w.AskField, AskHint: w.AskHint,
		Candidates: cands, A2UIView: w.A2UIView,
	}
}

func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
