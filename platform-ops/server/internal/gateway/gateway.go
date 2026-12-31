package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/billing"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

const (
	maxRequestBodyBytes  = 8 << 20 // 8 MiB
	maxResponseBodyBytes = 16 << 20
	defaultTimeoutMs     = 30000
)

// Gateway implements the Unified Multi-Model OpenAI-compatible LLM Gateway (/v1/chat/completions).
type Gateway struct {
	store      store.Store
	tenants    *tenant.Service
	billing    *billing.Service
	cipher     *crypto.EnvelopeCipher
	httpClient *http.Client
	now        func() time.Time
}

// New creates a new Gateway instance.
func New(st store.Store, tenantSvc *tenant.Service, cipher *crypto.EnvelopeCipher, client *http.Client) *Gateway {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return &Gateway{
		store:      st,
		tenants:    tenantSvc,
		cipher:     cipher,
		httpClient: client,
		now:        func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides the clock used for metering timestamps and budget windows.
func (g *Gateway) SetClock(fn func() time.Time) {
	if fn != nil {
		g.now = fn
	}
}

// HandleChatCompletions serves OpenAI-compatible POST /v1/chat/completions requests.
func (g *Gateway) HandleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "METHOD_NOT_ALLOWED", "only POST is supported")
		return
	}

	tenantID := strings.TrimSpace(r.Header.Get("X-Tenant-ID"))
	rawKey := extractBearerToken(r.Header.Get("Authorization"))
	if tenantID == "" || rawKey == "" {
		writeOpenAIError(w, http.StatusUnauthorized, "authentication_error", "MISSING_CREDENTIALS", "X-Tenant-ID and Authorization Bearer token are required")
		return
	}

	ctx := r.Context()
	if _, err := g.tenants.AuthenticateGatewayKey(ctx, tenantID, rawKey); err != nil {
		writeOpenAIError(w, http.StatusUnauthorized, "authentication_error", "INVALID_GATEWAY_KEY", "invalid tenant gateway credentials")
		return
	}

	now := g.now().UTC()
	ten, err := g.tenants.AuthorizeTenantForLLM(ctx, tenantID, now)
	if err != nil {
		switch {
		case errors.Is(err, tenant.ErrTenantSuspended):
			writeOpenAIError(w, http.StatusForbidden, "permission_error", "TENANT_SUSPENDED", "tenant is suspended")
		case errors.Is(err, tenant.ErrTenantExpired):
			writeOpenAIError(w, http.StatusForbidden, "permission_error", "TENANT_EXPIRED", "tenant subscription has expired")
		case errors.Is(err, tenant.ErrDailyBudgetExceeded), errors.Is(err, tenant.ErrMonthlyBudgetExceeded):
			writeOpenAIError(w, http.StatusPaymentRequired, "budget_exceeded", "BUDGET_EXCEEDED", err.Error())
		default:
			writeOpenAIError(w, http.StatusInternalServerError, "server_error", "AUTHORIZATION_ERROR", "failed to authorize tenant")
		}
		return
	}

	if !g.precheckBilling(w, r, ten) {
		return
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes+1))
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "READ_ERROR", "failed to read request body")
		return
	}
	if len(bodyBytes) > maxRequestBodyBytes {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "BODY_TOO_LARGE", "request body exceeds maximum size")
		return
	}

	var payload map[string]any
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "INVALID_JSON", "request body must be valid JSON")
		return
	}

	requestedModel, _ := payload["model"].(string)
	requestedModel = strings.TrimSpace(requestedModel)
	if requestedModel == "" {
		requestedModel = "tier:" + store.TierStrong
	}

	if strings.HasPrefix(requestedModel, "scene:") {
		g.handleSceneChatCompletions(w, r, ten, payload, strings.TrimPrefix(requestedModel, "scene:"))
		return
	}

	candidates, policy, resolvedTier, err := g.resolveCandidates(ctx, ten, requestedModel)
	if err != nil {
		writeOpenAIError(w, http.StatusServiceUnavailable, "routing_error", "NO_AVAILABLE_PROVIDER", err.Error())
		return
	}
	if len(candidates) == 0 {
		writeOpenAIError(w, http.StatusServiceUnavailable, "routing_error", "NO_AVAILABLE_PROVIDER", "no enabled upstream LLM provider available for requested tier/model")
		return
	}

	timeoutMs := policy.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = defaultTimeoutMs
	}

	var (
		lastStatus = http.StatusBadGateway
		lastErrMsg = "all upstream providers failed"
	)

	for idx, prov := range candidates {
		hasNext := idx < len(candidates)-1
		failoverUsed := idx > 0

		apiKey := ""
		if prov.EncryptedAPIKey != "" {
			decrypted, decErr := g.cipher.Decrypt(prov.EncryptedAPIKey, prov.KeyVersion)
			if decErr != nil {
				_ = g.store.RecordProviderHealth(ctx, store.ProviderHealthEvent{
					ProviderID:   prov.ID,
					Success:      false,
					StatusCode:   http.StatusInternalServerError,
					FailoverOut:  hasNext,
					ErrorMessage: "envelope decrypt failed",
					At:           g.now().UTC(),
				})
				lastStatus = http.StatusBadGateway
				lastErrMsg = "provider key decryption failed"
				if hasNext {
					continue
				}
				break
			}
			apiKey = decrypted
		}

		// Build upstream body with rewritten target model (never persist/log raw prompt payload).
		upstreamPayload := make(map[string]any, len(payload))
		for k, v := range payload {
			upstreamPayload[k] = v
		}
		upstreamPayload["model"] = prov.Model
		reqBytes, err := json.Marshal(upstreamPayload)
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "server_error", "ENCODE_ERROR", "failed to encode upstream request")
			return
		}

		attemptCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
		upstreamURL := buildCompletionsURL(prov.BaseURL)
		upReq, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, upstreamURL, bytes.NewReader(reqBytes))
		if err != nil {
			cancel()
			_ = g.store.RecordProviderHealth(ctx, store.ProviderHealthEvent{
				ProviderID:   prov.ID,
				Success:      false,
				StatusCode:   http.StatusBadGateway,
				FailoverOut:  hasNext,
				ErrorMessage: "invalid upstream url",
				At:           g.now().UTC(),
			})
			lastStatus = http.StatusBadGateway
			lastErrMsg = "invalid upstream provider URL"
			if hasNext {
				continue
			}
			break
		}

		// Inject ONLY decrypted provider API key; tenant gateway key & X-Tenant-ID are strictly stripped.
		upReq.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			upReq.Header.Set("Authorization", "Bearer "+apiKey)
		}

		start := time.Now()
		resp, callErr := g.httpClient.Do(upReq)
		latencyMs := time.Since(start).Milliseconds()

		if callErr != nil {
			cancel()
			_ = g.store.RecordProviderHealth(ctx, store.ProviderHealthEvent{
				ProviderID:   prov.ID,
				Success:      false,
				StatusCode:   http.StatusBadGateway,
				LatencyMs:    latencyMs,
				FailoverOut:  hasNext,
				ErrorMessage: "upstream network error",
				At:           g.now().UTC(),
			})
			lastStatus = http.StatusBadGateway
			lastErrMsg = "upstream provider network error"
			if hasNext {
				continue
			}
			break
		}

		// Evaluate failover rules for HTTP 429 and 5xx.
		if resp.StatusCode == http.StatusTooManyRequests {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			cancel()
			shouldFailover := policy.FailoverOn429 && hasNext
			_ = g.store.RecordProviderHealth(ctx, store.ProviderHealthEvent{
				ProviderID:   prov.ID,
				Success:      false,
				StatusCode:   http.StatusTooManyRequests,
				LatencyMs:    latencyMs,
				FailoverOut:  shouldFailover,
				ErrorMessage: "upstream rate limit (429)",
				At:           g.now().UTC(),
			})
			lastStatus = http.StatusTooManyRequests
			lastErrMsg = "upstream provider rate limited (429)"
			if shouldFailover {
				continue
			}
			break
		}

		if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			cancel()
			shouldFailover := policy.FailoverOn5xx && hasNext
			_ = g.store.RecordProviderHealth(ctx, store.ProviderHealthEvent{
				ProviderID:   prov.ID,
				Success:      false,
				StatusCode:   resp.StatusCode,
				LatencyMs:    latencyMs,
				FailoverOut:  shouldFailover,
				ErrorMessage: fmt.Sprintf("upstream server error (%d)", resp.StatusCode),
				At:           g.now().UTC(),
			})
			lastStatus = resp.StatusCode
			lastErrMsg = fmt.Sprintf("upstream provider error (%d)", resp.StatusCode)
			if shouldFailover {
				continue
			}
			break
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			cancel()
			_ = g.store.RecordProviderHealth(ctx, store.ProviderHealthEvent{
				ProviderID:   prov.ID,
				Success:      false,
				StatusCode:   resp.StatusCode,
				LatencyMs:    latencyMs,
				FailoverOut:  false,
				ErrorMessage: fmt.Sprintf("upstream client error (%d)", resp.StatusCode),
				At:           g.now().UTC(),
			})
			if ct := resp.Header.Get("Content-Type"); ct != "" {
				w.Header().Set("Content-Type", ct)
			} else {
				w.Header().Set("Content-Type", "application/json")
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(errBody)
			return
		}

		// 2xx Success: handle SSE stream or standard JSON response.
		contentType := resp.Header.Get("Content-Type")
		w.Header().Set("X-Request-ID", g.requestIDFrom(r))
		w.Header().Set("X-Gateway-Provider", prov.ID)
		w.Header().Set("X-Gateway-Tier", resolvedTier)
		w.Header().Set("X-Gateway-Failover", strconv.FormatBool(failoverUsed))

		var usage tokenUsage
		if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(resp.StatusCode)
			usage = streamAndMeterSSE(w, resp.Body)
		} else {
			respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
			if readErr != nil {
				_ = resp.Body.Close()
				cancel()
				writeOpenAIError(w, http.StatusBadGateway, "upstream_error", "UPSTREAM_READ_ERROR", "failed reading upstream response")
				return
			}
			usage = extractJSONUsage(respBytes)
			if contentType != "" {
				w.Header().Set("Content-Type", contentType)
			} else {
				w.Header().Set("Content-Type", "application/json")
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(respBytes)
		}
		_ = resp.Body.Close()
		cancel()

		totalTokens := usage.TotalTokens
		if totalTokens == 0 {
			totalTokens = usage.PromptTokens + usage.CompletionTokens
		}
		costUSD := (float64(usage.PromptTokens)/1000.0)*prov.InputCostPer1K +
			(float64(usage.CompletionTokens)/1000.0)*prov.OutputCostPer1K

		recID, _ := crypto.GeneratePrefixedToken("usg_", 8)
		_ = g.store.AppendUsageRecord(ctx, store.UsageRecord{
			ID:               recID,
			TenantID:         ten.ID,
			ProviderID:       prov.ID,
			Vendor:           prov.Vendor,
			Model:            prov.Model,
			Tier:             resolvedTier,
			PromptTokens:     usage.PromptTokens,
			CompletionTokens: usage.CompletionTokens,
			TotalTokens:      totalTokens,
			CostUSD:          costUSD,
			LatencyMs:        latencyMs,
			StatusCode:       resp.StatusCode,
			FailoverUsed:     failoverUsed,
			CreatedAt:        g.now().UTC(),
		})
		g.meterAndDebitBilling(ctx, r, ten, "default", usage, costUSD, 0, 0)
		_ = g.store.RecordProviderHealth(ctx, store.ProviderHealthEvent{
			ProviderID: prov.ID,
			Success:    true,
			StatusCode: resp.StatusCode,
			LatencyMs:  latencyMs,
			At:         g.now().UTC(),
		})
		return
	}

	writeOpenAIError(w, lastStatus, "upstream_error", "UPSTREAM_FAILED", lastErrMsg)
}

func (g *Gateway) resolveCandidates(ctx context.Context, ten store.Tenant, requestedModel string) ([]store.LLMProvider, store.RoutingPolicy, string, error) {
	allProviders, err := g.store.ListProviders(ctx)
	if err != nil {
		return nil, store.RoutingPolicy{}, "", err
	}

	isTierReq := strings.HasPrefix(requestedModel, "tier:")
	tier := ""
	if isTierReq {
		tier = strings.TrimPrefix(requestedModel, "tier:")
	}

	// Filter eligible providers enforcing strict tenant BYO-Key isolation.
	var byoMatches []store.LLMProvider
	platformByID := make(map[string]store.LLMProvider)
	var platformMatches []store.LLMProvider

	for _, p := range allProviders {
		if !p.Enabled {
			continue
		}
		// Never allow a tenant to access another tenant's BYO-Key provider.
		if p.TenantOwnerID != "" && p.TenantOwnerID != ten.ID {
			continue
		}
		// Platform-managed tenants must never use BYO-Key providers.
		if ten.KeyMode != store.KeyModeBYOKey && p.TenantOwnerID != "" {
			continue
		}

		matched := false
		if isTierReq {
			matched = p.Tier == tier
		} else {
			matched = p.Model == requestedModel
		}
		if !matched {
			continue
		}
		if tier == "" {
			tier = p.Tier
		}

		if p.TenantOwnerID == ten.ID {
			byoMatches = append(byoMatches, p)
		} else {
			platformByID[p.ID] = p
			platformMatches = append(platformMatches, p)
		}
	}

	if tier == "" {
		tier = store.TierStrong
	}
	policy, err := g.store.GetRoutingPolicyByTier(ctx, tier)
	if err != nil {
		policy = store.RoutingPolicy{
			Tier:          tier,
			TimeoutMs:     defaultTimeoutMs,
			FailoverOn429: true,
			FailoverOn5xx: true,
		}
	}

	sort.Slice(byoMatches, func(i, j int) bool {
		if byoMatches[i].Priority != byoMatches[j].Priority {
			return byoMatches[i].Priority < byoMatches[j].Priority
		}
		return byoMatches[i].ID < byoMatches[j].ID
	})
	sort.Slice(platformMatches, func(i, j int) bool {
		if platformMatches[i].Priority != platformMatches[j].Priority {
			return platformMatches[i].Priority < platformMatches[j].Priority
		}
		return platformMatches[i].ID < platformMatches[j].ID
	})

	ordered := make([]store.LLMProvider, 0, len(byoMatches)+len(platformMatches))
	seen := make(map[string]struct{})

	// Enterprise BYO-Key providers take precedence when tenant.KeyMode == "byo_key".
	if ten.KeyMode == store.KeyModeBYOKey {
		for _, p := range byoMatches {
			ordered = append(ordered, p)
			seen[p.ID] = struct{}{}
		}
	}

	// Follow explicit RoutingPolicy.ProviderOrder for platform pool providers.
	for _, pid := range policy.ProviderOrder {
		if p, ok := platformByID[pid]; ok {
			if _, dup := seen[p.ID]; !dup {
				ordered = append(ordered, p)
				seen[p.ID] = struct{}{}
			}
		}
	}
	// Append any remaining enabled platform providers in this tier/model by priority.
	for _, p := range platformMatches {
		if _, dup := seen[p.ID]; !dup {
			ordered = append(ordered, p)
			seen[p.ID] = struct{}{}
		}
	}

	return ordered, policy, tier, nil
}

type tokenUsage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

func extractJSONUsage(body []byte) tokenUsage {
	var parsed struct {
		Usage tokenUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return tokenUsage{}
	}
	return parsed.Usage
}

func streamAndMeterSSE(w http.ResponseWriter, body io.Reader) tokenUsage {
	flusher, canFlush := w.(http.Flusher)
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var usage tokenUsage
	for scanner.Scan() {
		line := scanner.Text()
		_, _ = io.WriteString(w, line+"\n")
		if canFlush {
			flusher.Flush()
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			if data != "" && data != "[DONE]" {
				var chunk struct {
					Usage *tokenUsage `json:"usage"`
				}
				if err := json.Unmarshal([]byte(data), &chunk); err == nil && chunk.Usage != nil {
					usage = *chunk.Usage
				}
			}
		}
	}
	return usage
}

func buildCompletionsURL(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	return u + "/chat/completions"
}

func extractBearerToken(authHeader string) string {
	authHeader = strings.TrimSpace(authHeader)
	if len(authHeader) < 7 || !strings.EqualFold(authHeader[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(authHeader[7:])
}

func writeOpenAIError(w http.ResponseWriter, status int, errType, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"type":    errType,
			"code":    code,
			"message": msg,
		},
	})
}
