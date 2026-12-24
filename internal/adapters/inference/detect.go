package inference

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const probeTimeout = 5 * time.Second

// EngineInfo describes a probed local or cluster inference server.
type EngineInfo struct {
	Backend               Backend
	BaseURL               string
	Models                []string
	ContextWindow         int
	TotalSlots            int
	FreeSlots             int
	GPUCacheUsage         float64 // vLLM [0, 1]
	PrefixCacheHitRate    float64 // vLLM [0, 1]
	RequestsRunning       int
	RequestsWaiting       int
	PrefixCachingDetected bool
	Healthy               bool
}

// Probe inspects baseURL to auto-detect whether vLLM, llama.cpp, Magnitude, or a generic OpenAI-compatible server
// is listening, and collects live KV-cache / slot metrics when available.
func Probe(ctx context.Context, hc *http.Client, baseURL, authKey string) (EngineInfo, error) {
	if hc == nil {
		hc = &http.Client{Timeout: probeTimeout}
	}
	root := RootURL(baseURL)
	info := EngineInfo{BaseURL: strings.TrimRight(baseURL, "/"), Backend: BackendOpenAI}

	if models, ok := probeModels(ctx, hc, root+"/inference/v1/models", authKey); ok {
		info.Backend = BackendMagnitude
		info.BaseURL = root + "/inference/v1"
		info.Models = models
		info.Healthy = true
		return info, nil
	}
	if models, ok := probeModels(ctx, hc, ModelsEndpoint(baseURL, BackendOpenAI), authKey); ok {
		info.Models = models
		info.Healthy = true
	}
	if probeLlamaSlots(ctx, hc, root, authKey, &info) {
		info.Backend = BackendLlamaCpp
		info.Healthy = true
		return info, nil
	}
	if probeVLLMMetrics(ctx, hc, root, authKey, &info) {
		info.Backend = BackendVLLM
		info.Healthy = true
		return info, nil
	}
	if !info.Healthy {
		return info, fmt.Errorf("no inference engine responded at %s", baseURL)
	}
	return info, nil
}

func probeModels(ctx context.Context, hc *http.Client, url, authKey string) ([]string, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false
	}
	if authKey != "" {
		req.Header.Set("Authorization", "Bearer "+authKey)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, false
	}
	out := make([]string, 0, len(payload.Data))
	for _, m := range payload.Data {
		if m.ID != "" {
			out = append(out, m.ID)
		}
	}
	return out, len(out) > 0
}

func probeLlamaSlots(ctx context.Context, hc *http.Client, root, authKey string, info *EngineInfo) bool {
	reqCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, root+"/slots", nil)
	if err != nil {
		return false
	}
	if authKey != "" {
		req.Header.Set("Authorization", "Bearer "+authKey)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var slots []struct {
		ID           int  `json:"id"`
		NCtx         int  `json:"n_ctx"`
		IsProcessing bool `json:"is_processing"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&slots); err != nil || len(slots) == 0 {
		return false
	}
	info.TotalSlots = len(slots)
	info.PrefixCachingDetected = true
	for _, s := range slots {
		if !s.IsProcessing {
			info.FreeSlots++
		}
		if s.NCtx > info.ContextWindow {
			info.ContextWindow = s.NCtx
		}
	}
	return true
}

func probeVLLMMetrics(ctx context.Context, hc *http.Client, root, authKey string, info *EngineInfo) bool {
	reqCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, root+"/metrics", nil)
	if err != nil {
		return false
	}
	if authKey != "" {
		req.Header.Set("Authorization", "Bearer "+authKey)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	return parseVLLMPrometheus(io.LimitReader(resp.Body, 2<<20), info)
}

// parseVLLMPrometheus extracts live vLLM KV-cache and queue metrics from Prometheus text format.
func parseVLLMPrometheus(r io.Reader, info *EngineInfo) bool {
	foundVLLM := false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "vllm:") {
			continue
		}
		foundVLLM = true
		applyVLLMMetricLine(line, info)
	}
	return foundVLLM
}

func applyVLLMMetricLine(line string, info *EngineInfo) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return
	}
	name, _, _ := strings.Cut(fields[0], "{")
	val, err := strconv.ParseFloat(fields[len(fields)-1], 64)
	if err != nil {
		return
	}
	switch name {
	case "vllm:gpu_cache_usage_perc", "vllm:kv_cache_usage_perc":
		info.GPUCacheUsage = val
	case "vllm:gpu_prefix_cache_hit_rate", "vllm:prefix_cache_hit_rate":
		info.PrefixCacheHitRate = val
		info.PrefixCachingDetected = true
	case "vllm:prefix_cache_hits_total", "vllm:prefix_cache_queries_total":
		info.PrefixCachingDetected = true
	case "vllm:num_requests_running":
		info.RequestsRunning = int(val)
	case "vllm:num_requests_waiting":
		info.RequestsWaiting = int(val)
	}
}
