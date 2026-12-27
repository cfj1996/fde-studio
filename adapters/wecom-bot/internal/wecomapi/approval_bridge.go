package wecomapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/callback"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/mcpclient"
)

// ApprovalDecision is the normalized human approval action forwarded to Enterprise Hub.
type ApprovalDecision string

const (
	DecisionPending  ApprovalDecision = "pending"
	DecisionApprove  ApprovalDecision = "approve"
	DecisionReject   ApprovalDecision = "reject"
	DecisionCanceled ApprovalDecision = "canceled"
)

// ApprovalBinding correlates a WeCom native approval (SpNo) or Template Card TaskId
// with an Enterprise Hub ChangePlan (ChangeID + single-use ApprovalToken).
type ApprovalBinding struct {
	ExternalKey   string    `json:"external_key"` // WeCom SpNo or TaskId
	ChangeID      string    `json:"change_id"`
	ApprovalToken string    `json:"approval_token"`
	WorkspaceID   string    `json:"workspace_id,omitempty"`
	OwnerID       string    `json:"owner_id,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// ApprovalBindingStore stores correlations between WeCom approvals and Hub ChangePlans.
type ApprovalBindingStore interface {
	Put(binding ApprovalBinding)
	Get(externalKey string) (ApprovalBinding, bool)
	Delete(externalKey string)
}

// MemoryBindingStore is a thread-safe in-memory ApprovalBindingStore.
type MemoryBindingStore struct {
	mu    sync.RWMutex
	items map[string]ApprovalBinding
}

func NewMemoryBindingStore() *MemoryBindingStore {
	return &MemoryBindingStore{items: make(map[string]ApprovalBinding)}
}

func (s *MemoryBindingStore) Put(b ApprovalBinding) {
	s.mu.Lock()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().UTC()
	}
	s.items[b.ExternalKey] = b
	s.mu.Unlock()
}

func (s *MemoryBindingStore) Get(externalKey string) (ApprovalBinding, bool) {
	s.mu.RLock()
	b, ok := s.items[externalKey]
	s.mu.RUnlock()
	return b, ok
}

func (s *MemoryBindingStore) Delete(externalKey string) {
	s.mu.Lock()
	delete(s.items, externalKey)
	s.mu.Unlock()
}

// ApprovalForwardPayload is sent from the WeCom adapter bridge to Enterprise Hub's
// dedicated human approval confirmation flow (never via the MCP read/stage agent token).
type ApprovalForwardPayload struct {
	ChangeID       string           `json:"change_id"`
	ApprovalToken  string           `json:"approval_token"`
	ApproverUserID string           `json:"approver_userid"`
	Decision       ApprovalDecision `json:"decision"`
	ExternalRef    string           `json:"external_ref"` // WeCom SpNo or TaskId
	Comment        string           `json:"comment,omitempty"`
	Source         string           `json:"source"` // "wecom_native_approval" | "wecom_template_card"
}

// ApprovalForwardResult captures Enterprise Hub's approval confirmation response.
type ApprovalForwardResult struct {
	ChangeID       string `json:"change_id"`
	Status         string `json:"status"` // executed, rejected, manual_review, ignored_pending
	ApproverUserID string `json:"approver_userid,omitempty"`
	Message        string `json:"message,omitempty"`
}

// ApprovalBridge forwards verified WeCom native approval callbacks (sys_approval_change)
// and Template Card approval button clicks to Enterprise Hub's approval confirmation API.
type ApprovalBridge struct {
	hubBaseURL    string
	bridgeSecret  []byte
	store         ApprovalBindingStore
	httpClient    *http.Client
	nowFunc       func() time.Time
}

// NewApprovalBridge creates a WeCom-to-Hub approval callback forwarder.
func NewApprovalBridge(hubBaseURL, bridgeSecret string, store ApprovalBindingStore, client *http.Client) (*ApprovalBridge, error) {
	if strings.TrimSpace(hubBaseURL) == "" {
		return nil, errors.New("wecomapi: hub base URL is required")
	}
	if strings.TrimSpace(bridgeSecret) == "" {
		return nil, errors.New("wecomapi: approval bridge HMAC secret is required")
	}
	if store == nil {
		store = NewMemoryBindingStore()
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &ApprovalBridge{
		hubBaseURL:   strings.TrimRight(hubBaseURL, "/"),
		bridgeSecret: []byte(bridgeSecret),
		store:        store,
		httpClient:   client,
		nowFunc:      time.Now,
	}, nil
}

// Bind registers a mapping from a WeCom SpNo or TaskId to a Hub ChangePlan.
func (b *ApprovalBridge) Bind(binding ApprovalBinding) {
	b.store.Put(binding)
}

// ForwardNativeApproval translates a WeCom sys_approval_change callback into a Hub confirmation/rejection call.
func (b *ApprovalBridge) ForwardNativeApproval(ctx context.Context, info *callback.ApprovalInfo, traceID string) (*ApprovalForwardResult, error) {
	if info == nil || strings.TrimSpace(info.SpNo) == "" {
		return nil, errors.New("wecomapi: empty approval info")
	}

	decision := mapWeComSpStatus(info.SpStatus)
	if decision == DecisionPending {
		return &ApprovalForwardResult{
			Status:  "ignored_pending",
			Message: "approval still pending in WeCom",
		}, nil
	}

	binding, ok := b.store.Get(info.SpNo)
	if !ok {
		return nil, fmt.Errorf("%w: sp_no=%s", ErrBindingNotFound, info.SpNo)
	}

	approverID, speech := extractLatestApprover(info)
	if approverID == "" {
		approverID = info.Applyer.UserId
	}

	payload := ApprovalForwardPayload{
		ChangeID:       binding.ChangeID,
		ApprovalToken:  binding.ApprovalToken,
		ApproverUserID: approverID,
		Decision:       decision,
		ExternalRef:    info.SpNo,
		Comment:        speech,
		Source:         "wecom_native_approval",
	}

	res, err := b.sendToHub(ctx, payload, traceID)
	if err != nil {
		return nil, err
	}
	// Single-use token consumed once finalized in Hub.
	b.store.Delete(info.SpNo)
	return res, nil
}

// ForwardTemplateCardApproval handles interactive WeCom template_card_event approve/reject button clicks.
// Expected EventKey format: "approve:<change_id>" or "reject:<change_id>".
func (b *ApprovalBridge) ForwardTemplateCardApproval(ctx context.Context, ev callback.CallbackEvent) (*ApprovalForwardResult, error) {
	parts := strings.SplitN(strings.TrimSpace(ev.EventKey), ":", 2)
	if len(parts) != 2 {
		return nil, fmt.Errorf("wecomapi: unsupported template card event_key %q", ev.EventKey)
	}

	var decision ApprovalDecision
	switch strings.ToLower(parts[0]) {
	case "approve":
		decision = DecisionApprove
	case "reject":
		decision = DecisionReject
	default:
		return nil, fmt.Errorf("wecomapi: unsupported template card action %q", parts[0])
	}

	lookupKey := ev.TaskId
	if lookupKey == "" {
		lookupKey = parts[1]
	}
	binding, ok := b.store.Get(lookupKey)
	if !ok {
		// Fall back to lookup by change_id directly.
		binding, ok = b.store.Get(parts[1])
		if !ok {
			return nil, fmt.Errorf("%w: task_id=%s change_id=%s", ErrBindingNotFound, ev.TaskId, parts[1])
		}
	}

	payload := ApprovalForwardPayload{
		ChangeID:       binding.ChangeID,
		ApprovalToken:  binding.ApprovalToken,
		ApproverUserID: ev.FromUserName,
		Decision:       decision,
		ExternalRef:    lookupKey,
		Source:         "wecom_template_card",
	}

	res, err := b.sendToHub(ctx, payload, ev.TraceID)
	if err != nil {
		return nil, err
	}
	b.store.Delete(binding.ExternalKey)
	return res, nil
}

func (b *ApprovalBridge) sendToHub(ctx context.Context, payload ApprovalForwardPayload, traceID string) (*ApprovalForwardResult, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	actionPath := "confirm"
	if payload.Decision == DecisionReject || payload.Decision == DecisionCanceled {
		actionPath = "reject"
	}
	endpoint := fmt.Sprintf("%s/api/v1/approvals/%s/%s",
		b.hubBaseURL, url.PathEscape(payload.ChangeID), actionPath)

	ts := strconv.FormatInt(b.nowFunc().Unix(), 10)
	sig := ComputeBridgeSignature(b.bridgeSecret, ts, bodyBytes)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WeCom-Bridge-Timestamp", ts)
	req.Header.Set("X-WeCom-Bridge-Sig", sig)
	if traceID != "" {
		req.Header.Set("X-Hub-Trace-Id", traceID)
		req.Header.Set("traceparent", mcpclient.BuildTraceparent(traceID))
	}

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("wecomapi: forward approval to hub: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("wecomapi: hub approval %s returned http %d: %s",
			actionPath, resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	var out ApprovalForwardResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("wecomapi: decode hub approval response: %w", err)
	}
	if out.ChangeID == "" {
		out.ChangeID = payload.ChangeID
	}
	if out.ApproverUserID == "" {
		out.ApproverUserID = payload.ApproverUserID
	}
	return &out, nil
}

// ComputeBridgeSignature generates an HMAC-SHA256 signature over "<timestamp>.<body>".
func ComputeBridgeSignature(secret []byte, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func mapWeComSpStatus(spStatus int) ApprovalDecision {
	switch spStatus {
	case 2:
		return DecisionApprove
	case 3:
		return DecisionReject
	case 4:
		return DecisionCanceled
	default:
		return DecisionPending
	}
}

func extractLatestApprover(info *callback.ApprovalInfo) (userID, speech string) {
	var latestTime int64 = -1
	for _, step := range info.SpRecords {
		for _, detail := range step.Details {
			if detail.Approver.UserId != "" && detail.SpTime >= latestTime {
				latestTime = detail.SpTime
				userID = detail.Approver.UserId
				speech = detail.Speech
			}
		}
	}
	return userID, speech
}
