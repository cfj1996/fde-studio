package control

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	SceneStudioEdgeVerify    = "studio_edge_verify"
	SceneStudioMapPlan       = "studio_map_plan"
	SceneStudioVisionExtract = "studio_vision_extract"

	maxLLMProxyBodyBytes = 4 << 20 // 4 MiB
)

// StudioLLMSceneOption describes a business-facing semantic LLM scene exposed to FDE Studio.
// Upstream vendor names, concrete model IDs, and tenant gateway keys are NEVER exposed to clients.
type StudioLLMSceneOption struct {
	Scene                 string   `json:"scene"`
	Label                 string   `json:"label"`
	Description           string   `json:"description"`
	DefaultThinkingLevel  string   `json:"default_thinking_level"`
	AllowedThinkingLevels []string `json:"allowed_thinking_levels"`
}

// StudioLLMChatMessage is an OpenAI-compatible chat message accepted by /control/v1/llm/chat.
type StudioLLMChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// StudioLLMChatRequest is the strict business-facing LLM proxy contract for FDE Studio.
type StudioLLMChatRequest struct {
	Scene          string                 `json:"scene"`
	ThinkingLevel  string                 `json:"thinking_level,omitempty"`
	Messages       []StudioLLMChatMessage `json:"messages"`
	Temperature    *float64               `json:"temperature,omitempty"`
	MaxTokens      *int                   `json:"max_tokens,omitempty"`
	ResponseFormat map[string]any         `json:"response_format,omitempty"`
}

var allowedStudioLLMScenes = map[string]StudioLLMSceneOption{
	SceneStudioEdgeVerify: {
		Scene:                 SceneStudioEdgeVerify,
		Label:                 "代码调用边复核",
		Description:           "复核静态 AST 抽取中低置信度的疑似跨文件调用边与回读候选",
		DefaultThinkingLevel:  "low",
		AllowedThinkingLevels: []string{"none", "low", "medium"},
	},
	SceneStudioMapPlan: {
		Scene:                 SceneStudioMapPlan,
		Label:                 "能力地图语义规划",
		Description:           "结合源码图谱、API 契约文档与自然语言意图生成业务域、能力聚合与流转连线",
		DefaultThinkingLevel:  "medium",
		AllowedThinkingLevels: []string{"low", "medium", "high"},
	},
	SceneStudioVisionExtract: {
		Scene:                 SceneStudioVisionExtract,
		Label:                 "原型与架构图解析",
		Description:           "解析上传的业务流程图、原型稿或页面截图为结构化实体与表单线索",
		DefaultThinkingLevel:  "low",
		AllowedThinkingLevels: []string{"none", "low", "medium"},
	},
}

func isAllowedThinkingLevel(allowed []string, target string) bool {
	for _, lv := range allowed {
		if lv == target {
			return true
		}
	}
	return false
}

// handleListStudioLLMScenes serves GET /control/v1/llm/scenes (zero secrets, no upstream vendor exposure).
func (a *API) handleListStudioLLMScenes(w http.ResponseWriter, _ *http.Request, _ *AdminPrincipal) {
	configured := strings.TrimSpace(a.cfg.LLMGatewayURL) != "" && strings.TrimSpace(a.cfg.LLMGatewayKey) != ""
	scenes := []StudioLLMSceneOption{
		allowedStudioLLMScenes[SceneStudioMapPlan],
		allowedStudioLLMScenes[SceneStudioEdgeVerify],
		allowedStudioLLMScenes[SceneStudioVisionExtract],
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"configured": configured,
		"scenes":     scenes,
		"tiers": []map[string]string{
			{"level": "low", "label": "快速（低思考）"},
			{"level": "medium", "label": "均衡（标准思考）"},
			{"level": "high", "label": "深度分析（高思考）"},
		},
	})
}

// handleStudioLLMChat serves POST /control/v1/llm/chat by authenticating the developer via Hub
// and forwarding to platform-ops /v1/chat/completions using the company's server-held gateway key.
func (a *API) handleStudioLLMChat(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	gwURL := strings.TrimRight(strings.TrimSpace(a.cfg.LLMGatewayURL), "/")
	gwKey := strings.TrimSpace(a.cfg.LLMGatewayKey)
	if gwURL == "" || gwKey == "" {
		writeErrorJSON(w, http.StatusServiceUnavailable, "LLM_GATEWAY_NOT_CONFIGURED",
			"company LLM gateway is not configured on this Enterprise Hub")
		return
	}

	var req StudioLLMChatRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxLLMProxyBodyBytes)).Decode(&req); err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_JSON", "invalid LLM chat request JSON")
		return
	}

	sceneCode := strings.TrimSpace(req.Scene)
	sceneOpt, ok := allowedStudioLLMScenes[sceneCode]
	if !ok {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_SCENE",
			"unsupported studio LLM scene; expected studio_map_plan, studio_edge_verify, or studio_vision_extract")
		return
	}

	level := strings.ToLower(strings.TrimSpace(req.ThinkingLevel))
	if level == "" {
		level = sceneOpt.DefaultThinkingLevel
	}
	if !isAllowedThinkingLevel(sceneOpt.AllowedThinkingLevels, level) {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_THINKING_LEVEL",
			"thinking_level is not permitted for scene "+sceneCode)
		return
	}

	if len(req.Messages) == 0 {
		writeErrorJSON(w, http.StatusBadRequest, "MISSING_MESSAGES", "messages must not be empty")
		return
	}

	upstreamPayload := map[string]any{
		"model":          "scene:" + sceneCode,
		"thinking_level": level,
		"messages":       req.Messages,
	}
	if req.Temperature != nil {
		upstreamPayload["temperature"] = *req.Temperature
	}
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		upstreamPayload["max_tokens"] = *req.MaxTokens
	}
	if len(req.ResponseFormat) > 0 {
		upstreamPayload["response_format"] = req.ResponseFormat
	}

	bodyBytes, err := json.Marshal(upstreamPayload)
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "ENCODE_ERROR", "failed to encode upstream LLM request")
		return
	}

	endpoint := gwURL + "/v1/chat/completions"
	if strings.HasSuffix(gwURL, "/v1") {
		endpoint = gwURL + "/chat/completions"
	}

	upReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "UPSTREAM_REQUEST_ERROR", err.Error())
		return
	}
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set("X-Tenant-ID", normalizeTenantID(admin.TenantID))
	upReq.Header.Set("Authorization", "Bearer "+gwKey)
	if uid := strings.TrimSpace(admin.UserID); uid != "" {
		upReq.Header.Set("X-FDE-User-ID", uid)
		actorName := strings.TrimSpace(admin.DisplayName)
		if actorName == "" {
			actorName = uid
		}
		upReq.Header.Set("X-FDE-Actor-Name", actorName)
	}
	if packID := strings.TrimSpace(r.Header.Get("X-Pack-ID")); packID != "" {
		upReq.Header.Set("X-Pack-ID", packID)
	}
	clientApp := strings.TrimSpace(r.Header.Get("X-Client-App"))
	if clientApp == "" {
		clientApp = "studio"
	}
	upReq.Header.Set("X-Client-App", clientApp)
	if reqID := strings.TrimSpace(r.Header.Get("X-Request-ID")); reqID != "" {
		upReq.Header.Set("X-Request-ID", reqID)
	}

	client := a.cfg.LLMHTTPClient
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}

	resp, err := client.Do(upReq)
	if err != nil {
		writeErrorJSON(w, http.StatusBadGateway, "UPSTREAM_UNREACHABLE", "failed to reach company LLM gateway")
		return
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		writeErrorJSON(w, http.StatusBadGateway, "UPSTREAM_READ_ERROR", "failed to read company LLM gateway response")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBytes)
}
