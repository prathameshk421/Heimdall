package inference

import (
	"fmt"
	"strings"
	"time"
)

// Backend identifies a local, cluster, or cloud OpenAI-compatible inference engine.
type Backend string

// Supported inference backends.
const (
	BackendAuto      Backend = "auto"
	BackendVLLM      Backend = "vllm"
	BackendLlamaCpp  Backend = "llamacpp"
	BackendMagnitude Backend = "magnitude"
	BackendOpenAI    Backend = "openai"
)

// ParseBackend validates and normalizes a backend name. Empty string maps to BackendAuto.
func ParseBackend(raw string) (Backend, error) {
	switch b := Backend(strings.ToLower(strings.TrimSpace(raw))); b {
	case "", BackendAuto:
		return BackendAuto, nil
	case BackendVLLM, BackendLlamaCpp, BackendMagnitude, BackendOpenAI:
		return b, nil
	default:
		return "", fmt.Errorf("unknown inference backend %q (want auto, vllm, llamacpp, magnitude, or openai)", raw)
	}
}

// Profile holds engine-specific wire capabilities and default timeout budgets.
type Profile struct {
	Backend                  Backend
	StreamByDefault          bool
	SupportsStreamUsage      bool
	SupportsPromptCacheKey   bool
	SupportsCachePromptFlag  bool
	SupportsSlotPinning      bool
	SupportsGuidedJSON       bool
	SupportsRequiredToolCall bool
	DefaultTTFTTimeout       time.Duration
	DefaultRequestTimeout    time.Duration
}

// ProfileFor returns the default tuning profile for a backend.
func ProfileFor(b Backend) Profile {
	switch b {
	case BackendVLLM:
		return Profile{
			Backend:                  BackendVLLM,
			StreamByDefault:          true,
			SupportsStreamUsage:      true,
			SupportsPromptCacheKey:   true,
			SupportsGuidedJSON:       true,
			SupportsRequiredToolCall: true,
			DefaultTTFTTimeout:       2 * time.Minute,
			DefaultRequestTimeout:    5 * time.Minute,
		}
	case BackendLlamaCpp:
		return Profile{
			Backend:                  BackendLlamaCpp,
			StreamByDefault:          true,
			SupportsStreamUsage:      true,
			SupportsCachePromptFlag:  true,
			SupportsSlotPinning:      true,
			SupportsGuidedJSON:       true,
			SupportsRequiredToolCall: false,
			DefaultTTFTTimeout:       3 * time.Minute,
			DefaultRequestTimeout:    6 * time.Minute,
		}
	case BackendMagnitude:
		return Profile{
			Backend:                  BackendMagnitude,
			StreamByDefault:          true,
			SupportsStreamUsage:      true,
			SupportsRequiredToolCall: false,
			// Magnitude streams large MoE layers from RAM/NVMe SSD on cold starts.
			DefaultTTFTTimeout:    5 * time.Minute,
			DefaultRequestTimeout: 10 * time.Minute,
		}
	case BackendAuto, BackendOpenAI:
		return Profile{
			Backend:                  BackendOpenAI,
			StreamByDefault:          true,
			SupportsStreamUsage:      true,
			SupportsRequiredToolCall: true,
			DefaultTTFTTimeout:       2 * time.Minute,
			DefaultRequestTimeout:    4 * time.Minute,
		}
	}
	return Profile{
		Backend:               BackendOpenAI,
		StreamByDefault:       true,
		DefaultTTFTTimeout:    2 * time.Minute,
		DefaultRequestTimeout: 4 * time.Minute,
	}
}

// ChatEndpoint resolves the chat completions URL for a backend given BaseURL.
// Magnitude listens on /inference/v1/chat/completions when given its bare host URL (e.g. http://127.0.0.1:10100).
func ChatEndpoint(baseURL string, b Backend) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		if b == BackendMagnitude {
			return "http://127.0.0.1:10100/inference/v1/chat/completions"
		}
		return "http://127.0.0.1:8000/v1/chat/completions"
	}
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	if b == BackendMagnitude && !strings.HasSuffix(base, "/v1") && !strings.Contains(base, "/inference/v1") {
		return base + "/inference/v1/chat/completions"
	}
	return base + "/chat/completions"
}

// ModelsEndpoint resolves the models listing URL for a backend given BaseURL.
func ModelsEndpoint(baseURL string, b Backend) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == BackendMagnitude && !strings.HasSuffix(base, "/v1") && !strings.Contains(base, "/inference/v1") {
		return base + "/inference/v1/models"
	}
	if strings.HasSuffix(base, "/v1") || strings.Contains(base, "/inference/v1") {
		return base + "/models"
	}
	return base + "/v1/models"
}

// RootURL strips /v1 or /inference/v1 from a base URL to reach engine root endpoints like /health, /slots, /metrics.
func RootURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	for _, suffix := range []string{"/inference/v1/chat/completions", "/v1/chat/completions", "/chat/completions", "/inference/v1", "/v1"} {
		if trimmed, ok := strings.CutSuffix(base, suffix); ok {
			return strings.TrimRight(trimmed, "/")
		}
	}
	return base
}
