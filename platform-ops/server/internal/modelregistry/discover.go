package modelregistry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxDiscoverBodyBytes = 16 << 20

// ModelDiscoverer fetches and normalizes available models from an upstream provider API.
type ModelDiscoverer interface {
	Protocol() string
	DiscoverModels(ctx context.Context, acc ProviderAccount, apiKey string) ([]DiscoveredModel, error)
}

// Registry maps protocol names to their ModelDiscoverer implementations.
type Registry struct {
	discoverers map[string]ModelDiscoverer
}

// NewDefaultRegistry creates a Registry supporting Gemini Native, OpenAI-compatible, OpenRouter, and Anthropic.
func NewDefaultRegistry(client *http.Client) *Registry {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	r := &Registry{discoverers: make(map[string]ModelDiscoverer)}
	r.Register(&GeminiDiscoverer{client: client})
	r.Register(&OpenAICompatDiscoverer{client: client})
	r.Register(&OpenRouterDiscoverer{client: client})
	r.Register(&AnthropicDiscoverer{client: client})
	return r
}

func (r *Registry) Register(d ModelDiscoverer) {
	if d != nil {
		r.discoverers[d.Protocol()] = d
	}
}

func (r *Registry) Discover(ctx context.Context, acc ProviderAccount, apiKey string) ([]DiscoveredModel, error) {
	d, ok := r.discoverers[acc.Protocol]
	if !ok {
		return nil, fmt.Errorf("modelregistry: unsupported protocol %q", acc.Protocol)
	}
	return d.DiscoverModels(ctx, acc, apiKey)
}

func doJSONGet(ctx context.Context, client *http.Client, url string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("modelregistry: build request: %w", err)
	}
	for k, v := range headers {
		if strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("modelregistry: remote request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDiscoverBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("modelregistry: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return nil, fmt.Errorf("modelregistry: upstream returned HTTP %d: %s", resp.StatusCode, msg)
	}
	return body, nil
}

// GeminiDiscoverer calls GET {base_url}/v1beta/models using x-goog-api-key.
type GeminiDiscoverer struct {
	client *http.Client
}

func (d *GeminiDiscoverer) Protocol() string { return ProtocolGeminiNative }

func (d *GeminiDiscoverer) DiscoverModels(ctx context.Context, acc ProviderAccount, apiKey string) ([]DiscoveredModel, error) {
	base := strings.TrimRight(strings.TrimSpace(acc.BaseURL), "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	if !strings.HasSuffix(base, "/v1beta") && !strings.HasSuffix(base, "/v1") {
		base += "/v1beta"
	}
	url := base + "/models?pageSize=200"

	headers := map[string]string{
		"Accept": "application/json",
	}
	for k, v := range acc.ExtraHeaders {
		headers[k] = v
	}
	if strings.TrimSpace(apiKey) != "" {
		headers["x-goog-api-key"] = strings.TrimSpace(apiKey)
	}

	body, err := doJSONGet(ctx, d.client, url, headers)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			Description                string   `json:"description"`
			InputTokenLimit            int      `json:"inputTokenLimit"`
			OutputTokenLimit           int      `json:"outputTokenLimit"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
			Thinking                   bool     `json:"thinking"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("modelregistry: decode gemini models: %w", err)
	}

	out := make([]DiscoveredModel, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		if strings.TrimSpace(m.Name) == "" {
			continue
		}
		modality, caps := InferGeminiModel(m.Name, m.DisplayName, m.Description, m.SupportedGenerationMethods, m.Thinking)
		display := strings.TrimSpace(m.DisplayName)
		if display == "" {
			display = strings.TrimPrefix(m.Name, "models/")
		}
		out = append(out, DiscoveredModel{
			RemoteModelID:    m.Name,
			DisplayName:      display,
			Modality:         modality,
			ContextWindow:    m.InputTokenLimit,
			MaxOutputTokens:  m.OutputTokenLimit,
			AutoCapabilities: caps,
			RawMetadata: map[string]any{
				"supported_generation_methods": m.SupportedGenerationMethods,
				"description":                  m.Description,
				"thinking":                     m.Thinking,
			},
		})
	}
	return out, nil
}

// OpenAICompatDiscoverer calls GET {base_url}/models using Bearer auth.
type OpenAICompatDiscoverer struct {
	client *http.Client
}

func (d *OpenAICompatDiscoverer) Protocol() string { return ProtocolOpenAICompat }

func (d *OpenAICompatDiscoverer) DiscoverModels(ctx context.Context, acc ProviderAccount, apiKey string) ([]DiscoveredModel, error) {
	base := strings.TrimRight(strings.TrimSpace(acc.BaseURL), "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	url := base + "/models"

	headers := map[string]string{"Accept": "application/json"}
	for k, v := range acc.ExtraHeaders {
		headers[k] = v
	}
	if strings.TrimSpace(apiKey) != "" {
		headers["Authorization"] = "Bearer " + strings.TrimSpace(apiKey)
	}

	body, err := doJSONGet(ctx, d.client, url, headers)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
			Created int64  `json:"created"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("modelregistry: decode openai models: %w", err)
	}

	out := make([]DiscoveredModel, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		modality, caps := InferGenericModality(m.ID, "")
		out = append(out, DiscoveredModel{
			RemoteModelID:    m.ID,
			DisplayName:      m.ID,
			Modality:         modality,
			AutoCapabilities: caps,
			RawMetadata: map[string]any{
				"owned_by": m.OwnedBy,
				"created":  m.Created,
			},
		})
	}
	return out, nil
}

// OpenRouterDiscoverer calls GET {base_url}/api/v1/models and extracts modality and pricing hints.
type OpenRouterDiscoverer struct {
	client *http.Client
}

func (d *OpenRouterDiscoverer) Protocol() string { return ProtocolOpenRouter }

func (d *OpenRouterDiscoverer) DiscoverModels(ctx context.Context, acc ProviderAccount, apiKey string) ([]DiscoveredModel, error) {
	base := strings.TrimRight(strings.TrimSpace(acc.BaseURL), "/")
	if base == "" {
		base = "https://openrouter.ai"
	}
	url := base + "/api/v1/models"
	if strings.HasSuffix(base, "/api/v1") {
		url = base + "/models"
	}

	headers := map[string]string{"Accept": "application/json"}
	for k, v := range acc.ExtraHeaders {
		headers[k] = v
	}
	if strings.TrimSpace(apiKey) != "" {
		headers["Authorization"] = "Bearer " + strings.TrimSpace(apiKey)
	}

	body, err := doJSONGet(ctx, d.client, url, headers)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Data []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			ContextLength int    `json:"context_length"`
			Architecture  struct {
				Modality string `json:"modality"`
			} `json:"architecture"`
			Pricing struct {
				Prompt     string `json:"prompt"`
				Completion string `json:"completion"`
			} `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("modelregistry: decode openrouter models: %w", err)
	}

	out := make([]DiscoveredModel, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		modality, caps := InferGenericModality(m.ID, m.Architecture.Modality)
		display := strings.TrimSpace(m.Name)
		if display == "" {
			display = m.ID
		}
		var hint *PricingHint
		if inPerTok, err1 := strconv.ParseFloat(m.Pricing.Prompt, 64); err1 == nil {
			outPerTok, _ := strconv.ParseFloat(m.Pricing.Completion, 64)
			if inPerTok >= 0 && outPerTok >= 0 {
				hint = &PricingHint{
					Currency:      "USD",
					BillingUnit:   "token",
					InputPer1M:    inPerTok * 1_000_000,
					OutputPer1M:   outPerTok * 1_000_000,
					SourceRawHint: "openrouter",
				}
			}
		}
		out = append(out, DiscoveredModel{
			RemoteModelID:    m.ID,
			DisplayName:      display,
			Modality:         modality,
			ContextWindow:    m.ContextLength,
			AutoCapabilities: caps,
			PricingHint:      hint,
			RawMetadata: map[string]any{
				"architecture_modality": m.Architecture.Modality,
			},
		})
	}
	return out, nil
}

// AnthropicDiscoverer calls GET {base_url}/v1/models with x-api-key and anthropic-version.
type AnthropicDiscoverer struct {
	client *http.Client
}

func (d *AnthropicDiscoverer) Protocol() string { return ProtocolAnthropicNative }

func (d *AnthropicDiscoverer) DiscoverModels(ctx context.Context, acc ProviderAccount, apiKey string) ([]DiscoveredModel, error) {
	base := strings.TrimRight(strings.TrimSpace(acc.BaseURL), "/")
	if base == "" {
		base = "https://api.anthropic.com"
	}
	url := base + "/v1/models"
	if strings.HasSuffix(base, "/v1") {
		url = base + "/models"
	}

	headers := map[string]string{
		"Accept":            "application/json",
		"anthropic-version": "2023-06-01",
	}
	for k, v := range acc.ExtraHeaders {
		headers[k] = v
	}
	if strings.TrimSpace(apiKey) != "" {
		headers["x-api-key"] = strings.TrimSpace(apiKey)
	}

	body, err := doJSONGet(ctx, d.client, url, headers)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
			CreatedAt   string `json:"created_at"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("modelregistry: decode anthropic models: %w", err)
	}

	out := make([]DiscoveredModel, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		modality, caps := InferGenericModality(m.ID, "text+image->text")
		display := strings.TrimSpace(m.DisplayName)
		if display == "" {
			display = m.ID
		}
		out = append(out, DiscoveredModel{
			RemoteModelID:    m.ID,
			DisplayName:      display,
			Modality:         modality,
			AutoCapabilities: caps,
			RawMetadata: map[string]any{
				"created_at": m.CreatedAt,
			},
		})
	}
	return out, nil
}
