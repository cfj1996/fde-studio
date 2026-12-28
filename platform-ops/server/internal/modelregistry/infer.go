package modelregistry

import "strings"

// MergeCapabilities applies non-zero fields from override on top of auto.
// Re-syncing from an upstream provider only updates auto, so manual Ops calibrations survive.
func MergeCapabilities(auto, override Capabilities) Capabilities {
	out := auto
	if override.SupportsThinking != nil {
		out.SupportsThinking = boolPtr(*override.SupportsThinking)
	}
	if len(override.ThinkingLevels) > 0 {
		out.ThinkingLevels = append([]string(nil), override.ThinkingLevels...)
	}
	if override.ThinkingParamMode != "" {
		out.ThinkingParamMode = override.ThinkingParamMode
	}
	if override.SupportsTools != nil {
		out.SupportsTools = boolPtr(*override.SupportsTools)
	}
	if override.SupportsVision != nil {
		out.SupportsVision = boolPtr(*override.SupportsVision)
	}
	if override.SupportsAudioInput != nil {
		out.SupportsAudioInput = boolPtr(*override.SupportsAudioInput)
	}
	if override.SupportsJSONSchema != nil {
		out.SupportsJSONSchema = boolPtr(*override.SupportsJSONSchema)
	}
	if override.SupportsStreaming != nil {
		out.SupportsStreaming = boolPtr(*override.SupportsStreaming)
	}
	if len(override.ImageSizes) > 0 {
		out.ImageSizes = append([]string(nil), override.ImageSizes...)
	}
	if len(override.VideoResolutions) > 0 {
		out.VideoResolutions = append([]string(nil), override.VideoResolutions...)
	}
	if len(override.VideoDurations) > 0 {
		out.VideoDurations = append([]int(nil), override.VideoDurations...)
	}
	if len(override.Voices) > 0 {
		out.Voices = append([]string(nil), override.Voices...)
	}
	return out
}

// InferGeminiModel infers normalized modality and capabilities from a Gemini /v1beta/models entry.
func InferGeminiModel(name, displayName, description string, methods []string, thinkingFlag bool) (string, Capabilities) {
	lowerID := strings.ToLower(name)
	lowerDesc := strings.ToLower(description)
	methodSet := make(map[string]struct{}, len(methods))
	for _, m := range methods {
		methodSet[strings.ToLower(strings.TrimSpace(m))] = struct{}{}
	}
	hasMethod := func(m string) bool {
		_, ok := methodSet[strings.ToLower(m)]
		return ok
	}

	caps := Capabilities{}

	// 1. Video generation (Veo / predictLongRunning)
	if hasMethod("predictLongRunning") || strings.Contains(lowerID, "veo") {
		caps.VideoResolutions = []string{"720p", "1080p"}
		caps.VideoDurations = []int{5, 8}
		return ModalityVideo, caps
	}

	// 2. Embedding models
	if hasMethod("embedContent") || hasMethod("batchEmbedContents") || strings.Contains(lowerID, "embedding") {
		return ModalityEmbedding, caps
	}

	// 3. Image generation (Imagen / image-generation / nano-banana)
	if hasMethod("predict") || strings.Contains(lowerID, "imagen") ||
		strings.Contains(lowerID, "image-generation") || strings.Contains(lowerID, "image-preview") ||
		strings.Contains(lowerID, "nano-banana") {
		caps.ImageSizes = []string{"1024x1024", "2K", "4K"}
		return ModalityImage, caps
	}

	// 4. Audio TTS / ASR
	if strings.Contains(lowerID, "tts") || strings.Contains(lowerDesc, "text-to-speech") {
		return ModalityAudioTTS, caps
	}
	if strings.Contains(lowerID, "transcri") || strings.Contains(lowerID, "asr") {
		return ModalityAudioASR, caps
	}

	// 5. Chat / multimodal reasoning
	caps.SupportsStreaming = boolPtr(true)
	caps.SupportsTools = boolPtr(hasMethod("generateContent"))
	caps.SupportsJSONSchema = boolPtr(hasMethod("generateContent"))
	if strings.Contains(lowerID, "gemini") {
		caps.SupportsVision = boolPtr(true)
		caps.SupportsAudioInput = boolPtr(true)
	}

	if thinkingFlag || strings.Contains(lowerID, "gemini-2.5") || strings.Contains(lowerID, "gemini-3") ||
		strings.Contains(lowerID, "thinking") {
		caps.SupportsThinking = boolPtr(true)
		caps.ThinkingLevels = []string{"none", "low", "medium", "high"}
		if strings.Contains(lowerID, "gemini-3") {
			caps.ThinkingParamMode = ThinkingModeLevel
		} else {
			caps.ThinkingParamMode = ThinkingModeBudget
		}
	}

	return ModalityChat, caps
}

// InferGenericModality infers modality and basic capabilities from a model ID (OpenAI-compat / Anthropic).
func InferGenericModality(modelID, modalityHint string) (string, Capabilities) {
	id := strings.ToLower(modelID)
	hint := strings.ToLower(modalityHint)
	caps := Capabilities{}

	switch {
	case strings.Contains(id, "embedding") || strings.Contains(id, "bge-") || strings.Contains(id, "text-embedding"):
		return ModalityEmbedding, caps
	case strings.Contains(id, "rerank"):
		return ModalityRerank, caps
	case strings.Contains(id, "veo") || strings.Contains(id, "sora") || strings.Contains(id, "kling") ||
		strings.Contains(id, "runway") || strings.Contains(id, "video"):
		caps.VideoResolutions = []string{"720p", "1080p"}
		return ModalityVideo, caps
	case strings.Contains(id, "dall-e") || strings.Contains(id, "gpt-image") || strings.Contains(id, "imagen") ||
		strings.Contains(id, "flux") || strings.Contains(id, "midjourney") || strings.Contains(id, "sdxl") ||
		strings.Contains(hint, "->image"):
		caps.ImageSizes = []string{"1024x1024", "1792x1024", "1024x1792"}
		return ModalityImage, caps
	case strings.Contains(id, "tts") || strings.Contains(id, "speech"):
		return ModalityAudioTTS, caps
	case strings.Contains(id, "whisper") || strings.Contains(id, "transcribe") || strings.Contains(id, "asr"):
		return ModalityAudioASR, caps
	}

	caps.SupportsStreaming = boolPtr(true)
	caps.SupportsTools = boolPtr(true)

	if strings.Contains(hint, "image") || strings.Contains(id, "vision") ||
		strings.Contains(id, "4o") || strings.Contains(id, "4.1") || strings.Contains(id, "claude") ||
		strings.Contains(id, "gemini") {
		caps.SupportsVision = boolPtr(true)
	}

	if strings.Contains(id, "o1") || strings.Contains(id, "o3") || strings.Contains(id, "o4") ||
		strings.Contains(id, "gpt-5") || strings.Contains(id, "deepseek-r1") ||
		strings.Contains(id, "deepseek-reasoner") || strings.Contains(id, "qwq") ||
		strings.Contains(id, "thinking") || strings.Contains(id, "claude-3-7") ||
		strings.Contains(id, "claude-4") || strings.Contains(id, "claude-opus-4") ||
		strings.Contains(id, "claude-sonnet-4") {
		caps.SupportsThinking = boolPtr(true)
		caps.ThinkingLevels = []string{"none", "low", "medium", "high"}
		caps.ThinkingParamMode = ThinkingModeEffort
	}

	return ModalityChat, caps
}
