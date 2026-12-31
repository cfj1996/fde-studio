package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/modelregistry"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/pricing"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

type sceneCandidate struct {
	account        store.ProviderAccount
	model          store.ModelCatalogEntry
	overrideParams map[string]any
}

// resolveThinkingLevel resolves the effective thinking level respecting scene defaults and override rules.
func resolveThinkingLevel(sc store.Scene, payload map[string]any, bindingOverride map[string]any) string {
	level := ""
	if v, ok := sc.DefaultParams["thinking_level"].(string); ok {
		level = strings.ToLower(strings.TrimSpace(v))
	}
	if v, ok := bindingOverride["thinking_level"].(string); ok && strings.TrimSpace(v) != "" {
		level = strings.ToLower(strings.TrimSpace(v))
	}
	if sc.AllowThinkingOverride {
		reqLevel := ""
		if v, ok := payload["thinking_level"].(string); ok && strings.TrimSpace(v) != "" {
			reqLevel = strings.ToLower(strings.TrimSpace(v))
		} else if v, ok := payload["reasoning_effort"].(string); ok && strings.TrimSpace(v) != "" {
			reqLevel = strings.ToLower(strings.TrimSpace(v))
		}
		if reqLevel != "" && isAllowedLevel(sc.AllowedThinkingLevels, reqLevel) {
			level = reqLevel
		}
	}
	return level
}

func isAllowedLevel(allowed []string, target string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if strings.EqualFold(strings.TrimSpace(a), target) {
			return true
		}
	}
	return false
}

// applyThinkingParams maps normalized thinking level to upstream vendor-specific parameters.
func applyThinkingParams(up map[string]any, protocol, remoteModelID, level string) {
	delete(up, "thinking_level")
	if level == "" {
		return
	}
	lowerModel := strings.ToLower(remoteModelID)

	switch protocol {
	case modelregistry.ProtocolGeminiNative:
		if strings.Contains(lowerModel, "gemini-3") {
			if level == "none" {
				up["reasoning_effort"] = "minimal"
			} else {
				up["reasoning_effort"] = level
			}
			return
		}
		// Gemini 2.5 budget mapping for OpenAI-compatible Gemini endpoint.
		budget := 0
		switch level {
		case "none":
			budget = 0
		case "low":
			budget = 1024
		case "medium":
			budget = 4096
		case "high":
			budget = 16384
		}
		up["extra_body"] = map[string]any{
			"google": map[string]any{
				"thinking_config": map[string]any{
					"thinking_budget": budget,
				},
			},
		}
	case modelregistry.ProtocolAnthropicNative:
		if level == "none" {
			up["thinking"] = map[string]any{"type": "disabled"}
		} else {
			budget := 2048
			switch level {
			case "medium":
				budget = 8192
			case "high":
				budget = 16384
			}
			up["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
		}
	default:
		// OpenAI-compatible (OpenAI, DeepSeek, Qwen, OpenRouter, vLLM).
		if level == "none" {
			delete(up, "reasoning_effort")
		} else {
			up["reasoning_effort"] = level
		}
	}
}

func (g *Gateway) handleSceneChatCompletions(w http.ResponseWriter, r *http.Request, ten store.Tenant, payload map[string]any, sceneCode string) {
	rs, ok := g.store.(store.CatalogRegistryStore)
	if !ok {
		writeOpenAIError(w, http.StatusNotImplemented, "server_error", "SCENE_ROUTING_UNAVAILABLE", "scene catalog store is not configured")
		return
	}

	ctx := r.Context()
	sc, err := rs.GetScene(ctx, sceneCode)
	if err != nil || !sc.Enabled {
		writeOpenAIError(w, http.StatusNotFound, "routing_error", "SCENE_NOT_FOUND", "scene not found or disabled: "+sceneCode)
		return
	}

	candidates, err := g.resolveSceneCandidates(ctx, rs, ten, sc)
	if err != nil || len(candidates) == 0 {
		writeOpenAIError(w, http.StatusServiceUnavailable, "routing_error", "NO_AVAILABLE_MODEL", "no enabled model available for scene: "+sceneCode)
		return
	}

	timeoutMs := sc.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = defaultTimeoutMs
	}

	var (
		lastStatus = http.StatusBadGateway
		lastErrMsg = "all scene candidate models failed"
	)

	for idx, cand := range candidates {
		hasNext := idx < len(candidates)-1
		failoverUsed := idx > 0

		apiKey := ""
		if cand.account.EncryptedAPIKey != "" {
			dec, decErr := g.cipher.Decrypt(cand.account.EncryptedAPIKey, cand.account.KeyVersion)
			if decErr != nil {
				lastStatus = http.StatusBadGateway
				lastErrMsg = "provider account key decryption failed"
				if hasNext {
					continue
				}
				break
			}
			apiKey = dec
		}

		upstreamPayload := make(map[string]any, len(payload)+2)
		for k, v := range payload {
			upstreamPayload[k] = v
		}
		targetModel := strings.TrimPrefix(cand.model.RemoteModelID, "models/")
		upstreamPayload["model"] = targetModel

		thinkingLevel := resolveThinkingLevel(sc, payload, cand.overrideParams)
		applyThinkingParams(upstreamPayload, cand.account.Protocol, cand.model.RemoteModelID, thinkingLevel)

		reqBytes, err := json.Marshal(upstreamPayload)
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "server_error", "ENCODE_ERROR", "failed to encode upstream request")
			return
		}

		attemptCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
		upstreamURL := buildSceneChatURL(cand.account.BaseURL, cand.account.Protocol)
		upReq, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, upstreamURL, bytes.NewReader(reqBytes))
		if err != nil {
			cancel()
			lastStatus = http.StatusBadGateway
			lastErrMsg = "invalid upstream URL"
			if hasNext {
				continue
			}
			break
		}
		upReq.Header.Set("Content-Type", "application/json")
		for k, v := range cand.account.ExtraHeaders {
			if strings.TrimSpace(v) != "" {
				upReq.Header.Set(k, v)
			}
		}
		if apiKey != "" {
			if cand.account.Protocol == modelregistry.ProtocolAnthropicNative {
				upReq.Header.Set("x-api-key", apiKey)
			} else {
				upReq.Header.Set("Authorization", "Bearer "+apiKey)
			}
		}

		start := time.Now()
		resp, callErr := g.httpClient.Do(upReq)
		latencyMs := time.Since(start).Milliseconds()

		if callErr != nil {
			cancel()
			lastStatus = http.StatusBadGateway
			lastErrMsg = "upstream network error"
			if hasNext {
				continue
			}
			break
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			cancel()
			lastStatus = http.StatusTooManyRequests
			lastErrMsg = "upstream rate limited (429)"
			if sc.FailoverOn429 && hasNext {
				continue
			}
			break
		}

		if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			cancel()
			lastStatus = resp.StatusCode
			lastErrMsg = fmt.Sprintf("upstream server error (%d)", resp.StatusCode)
			if sc.FailoverOn5xx && hasNext {
				continue
			}
			break
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			cancel()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(errBody)
			return
		}

		w.Header().Set("X-Request-ID", g.requestIDFrom(r))
		w.Header().Set("X-Gateway-Scene", sc.Code)
		w.Header().Set("X-Gateway-Provider", cand.account.ID)
		if thinkingLevel != "" {
			w.Header().Set("X-Gateway-Thinking-Level", thinkingLevel)
		}
		w.Header().Set("X-Gateway-Failover", strconv.FormatBool(failoverUsed))

		contentType := resp.Header.Get("Content-Type")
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
		costUSD := g.computeSceneCostUSD(ctx, rs, cand.model.ID, usage)
		recID, _ := crypto.GeneratePrefixedToken("usg_", 8)
		_ = g.store.AppendUsageRecord(ctx, store.UsageRecord{
			ID:               recID,
			TenantID:         ten.ID,
			ProviderID:       cand.account.ID,
			Vendor:           cand.account.Vendor,
			Model:            cand.model.RemoteModelID,
			Tier:             sc.Code,
			PromptTokens:     usage.PromptTokens,
			CompletionTokens: usage.CompletionTokens,
			TotalTokens:      totalTokens,
			CostUSD:          costUSD,
			LatencyMs:        latencyMs,
			StatusCode:       resp.StatusCode,
			FailoverUsed:     failoverUsed,
			CreatedAt:        g.now().UTC(),
		})
		g.meterAndDebitBilling(ctx, r, ten, sc.Code, usage, costUSD, 0, 0)
		return
	}

	writeOpenAIError(w, lastStatus, "upstream_error", "UPSTREAM_FAILED", lastErrMsg)
}

func (g *Gateway) resolveSceneCandidates(ctx context.Context, rs store.CatalogRegistryStore, ten store.Tenant, sc store.Scene) ([]sceneCandidate, error) {
	bindings := append([]store.SceneBinding(nil), sc.Bindings...)
	sort.Slice(bindings, func(i, j int) bool {
		if bindings[i].Priority != bindings[j].Priority {
			return bindings[i].Priority < bindings[j].Priority
		}
		return bindings[i].ID < bindings[j].ID
	})

	out := make([]sceneCandidate, 0, len(bindings))
	for _, b := range bindings {
		if !b.Enabled {
			continue
		}
		mdl, err := rs.GetModelCatalogEntry(ctx, b.ModelCatalogID)
		if err != nil || !mdl.Enabled {
			continue
		}
		acc, err := rs.GetProviderAccount(ctx, mdl.ProviderAccountID)
		if err != nil || !acc.Enabled {
			continue
		}
		// Enforce strict tenant BYO-Key isolation.
		if acc.TenantOwnerID != "" && acc.TenantOwnerID != ten.ID {
			continue
		}
		if ten.KeyMode != store.KeyModeBYOKey && acc.TenantOwnerID != "" {
			continue
		}
		out = append(out, sceneCandidate{
			account:        acc,
			model:          mdl,
			overrideParams: b.OverrideParams,
		})
	}
	return out, nil
}

func (g *Gateway) computeSceneCostUSD(ctx context.Context, rs store.CatalogRegistryStore, modelCatalogID string, u tokenUsage) float64 {
	versions, err := rs.ListPricingVersions(ctx, modelCatalogID)
	if err != nil || len(versions) == 0 {
		return 0
	}
	pvs := make([]pricing.PricingVersion, 0, len(versions))
	for _, v := range versions {
		pvs = append(pvs, pricing.PricingVersion{
			ID:               v.ID,
			ModelCatalogID:   v.ModelCatalogID,
			Version:          v.Version,
			Currency:         v.Currency,
			BillingUnit:      v.BillingUnit,
			InputPer1M:       v.InputPer1M,
			OutputPer1M:      v.OutputPer1M,
			CachedInputPer1M: v.CachedInputPer1M,
			CacheWritePer1M:  v.CacheWritePer1M,
			ReasoningPer1M:   v.ReasoningPer1M,
			UnitPrice:        v.UnitPrice,
			EffectiveFrom:    v.EffectiveFrom,
			EffectiveTo:      v.EffectiveTo,
		})
	}
	active, ok := pricing.ResolveActiveVersion(pvs, g.now().UTC())
	if !ok {
		return 0
	}
	rates, _ := rs.ListFxRates(ctx)
	rateToCNY := 1.0
	usdToCNY := 7.20
	for _, r := range rates {
		if r.Currency == active.Currency && r.RateToCNY > 0 {
			rateToCNY = r.RateToCNY
		}
		if r.Currency == "USD" && r.RateToCNY > 0 {
			usdToCNY = r.RateToCNY
		}
	}
	bd := pricing.Calculate(active, pricing.NormalizedUsage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
	}, rateToCNY)
	if usdToCNY <= 0 {
		return 0
	}
	return bd.CostCNY / usdToCNY
}

func buildSceneChatURL(baseURL, protocol string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if protocol == modelregistry.ProtocolGeminiNative {
		if strings.HasSuffix(u, "/openai/chat/completions") || strings.HasSuffix(u, "/chat/completions") {
			return u
		}
		if strings.HasSuffix(u, "/openai") {
			return u + "/chat/completions"
		}
		if strings.HasSuffix(u, "/v1beta") {
			return u + "/openai/chat/completions"
		}
		return u + "/v1beta/openai/chat/completions"
	}
	return buildCompletionsURL(u)
}
