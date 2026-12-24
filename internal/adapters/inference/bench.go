package inference

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

// BenchReport summarizes a 3-turn synthetic coding-agent benchmark against a local/cluster inference endpoint.
type BenchReport struct {
	Backend          string
	Model            string
	ColdTTFT         time.Duration
	WarmTTFT         time.Duration
	TTFTCacheSpeedup float64
	DecodeTokPerSec  float64
	WarmCacheHitRate float64
	ToolCallValid    bool
	Turns            int
	Recommendations  []string
}

// RunBenchmark executes a deterministic 3-turn coding-agent loop (cold prefill -> warm prefix -> warm tool call)
// to verify prefix caching, decode throughput, and tool-call schema fidelity on a local/cluster endpoint.
func RunBenchmark(ctx context.Context, model ports.ModelChat, modelID string, backend Backend) (BenchReport, error) {
	rep := BenchReport{Backend: string(backend), Model: modelID}
	session := "heimdall-bench-session"
	prefixKey := "heimdall-bench-prefix"
	sysPrompt := benchSystemPrompt()
	tools := benchTools()

	msgs := []ports.ModelMessage{
		{Role: ports.ModelRoleSystem, Content: sysPrompt},
		{Role: ports.ModelRoleUser, Content: "Inspect internal/refunds/service.go and identify any integer overflow or missing cap check. Call read_code first."},
	}
	t1, err := model.Complete(ctx, ports.ModelRequest{
		Model: modelID, Messages: msgs, Tools: tools, MaxOutputTokens: 256,
		ToolChoice: ports.ModelToolChoiceAuto, SessionID: session, CachePrefixKey: prefixKey,
	})
	if err != nil {
		return rep, fmt.Errorf("benchmark turn 1 (cold prefill): %w", err)
	}
	rep.ColdTTFT = t1.Metrics.TTFT
	rep.Turns = 1

	msgs = append(msgs, ports.ModelMessage{Role: ports.ModelRoleAssistant, Content: t1.Content, ToolCalls: t1.ToolCalls, Reasoning: t1.Reasoning})
	if len(t1.ToolCalls) > 0 {
		msgs = append(msgs, ports.ModelMessage{
			Role:       ports.ModelRoleTool,
			ToolCallID: t1.ToolCalls[0].ID,
			Content:    "54: func ApplyRefund(amount, limit int64) error {\n55: \tif amount > limit { return nil }\n56: \treturn charge(amount)\n57: }",
		})
	} else {
		msgs = append(msgs, ports.ModelMessage{
			Role:    ports.ModelRoleUser,
			Content: "Here is internal/refunds/service.go:\n54: func ApplyRefund(amount, limit int64) error {\n55: \tif amount > limit { return nil }\n56: \treturn charge(amount)\n57: }\nNow call report_bug with file, line, and summary.",
		})
	}
	t2, err := model.Complete(ctx, ports.ModelRequest{
		Model: modelID, Messages: msgs, Tools: tools, MaxOutputTokens: 256,
		ToolChoice: ports.ModelToolChoiceRequired, SessionID: session, CachePrefixKey: prefixKey,
	})
	if err != nil {
		return rep, fmt.Errorf("benchmark turn 2 (warm prefix): %w", err)
	}
	rep.WarmTTFT = t2.Metrics.TTFT
	rep.WarmCacheHitRate = t2.Metrics.PromptCacheHitRate
	rep.DecodeTokPerSec = t2.Metrics.DecodeTokensPerSec
	rep.Turns = 2
	rep.ToolCallValid = validBenchToolCall(t1.ToolCalls) || validBenchToolCall(t2.ToolCalls)
	if rep.ColdTTFT > 0 && rep.WarmTTFT > 0 {
		rep.TTFTCacheSpeedup = float64(rep.ColdTTFT) / float64(rep.WarmTTFT)
	}
	rep.Recommendations = benchRecommendations(backend, rep)
	return rep, nil
}

func validBenchToolCall(calls []ports.ModelToolCall) bool {
	for _, c := range calls {
		if c.Name != "read_code" && c.Name != "report_bug" {
			continue
		}
		var obj map[string]any
		if json.Unmarshal([]byte(c.Arguments), &obj) == nil && len(obj) > 0 {
			return true
		}
	}
	return false
}

func benchRecommendations(b Backend, r BenchReport) []string {
	var recs []string
	if r.WarmCacheHitRate < 0.5 {
		switch b {
		case BackendVLLM:
			recs = append(recs, "Enable Automatic Prefix Caching in vLLM: --enable-prefix-caching --enable-chunked-prefill")
		case BackendLlamaCpp:
			recs = append(recs, "Enable KV slot caching in llama-server: -fa -ctk q8_0 -ctv q8_0 -np 4")
		case BackendMagnitude:
			recs = append(recs, "Ensure model is preloaded with `magnitude models load` and PrefixStable mode is enabled in Heimdall")
		case BackendAuto, BackendOpenAI:
			recs = append(recs, "Low prompt cache hit rate detected; verify prefix caching is enabled on your endpoint")
		}
	}
	if !r.ToolCallValid {
		switch b {
		case BackendVLLM:
			recs = append(recs, "Tool calls did not parse cleanly; enable --enable-auto-tool-choice --tool-call-parser <model-parser>")
		case BackendLlamaCpp:
			recs = append(recs, "Tool calls did not parse cleanly; start llama-server with --jinja for native tool-calling templates")
		case BackendMagnitude, BackendAuto, BackendOpenAI:
			recs = append(recs, "Tool calls did not parse cleanly; use a tool-calling fine-tuned coding model (e.g. Qwen2.5-Coder, DeepSeek-V3/V4)")
		}
	}
	return recs
}

func benchSystemPrompt() string {
	// Realistic ~2 KB static system prompt so prefix caching behavior is measurable on Turn 2.
	var sb strings.Builder
	sb.WriteString("You are Heimdall's automated code review prover. Always respond using the provided tools.\n")
	sb.WriteString("Rules: inspect changed files with read_code, then call report_bug with exact file path and line number.\n")
	for i := range 20 {
		fmt.Fprintf(&sb, "Policy invariant %02d: verify bounds, authorization, idempotency, and error handling before approving.\n", i+1)
	}
	return sb.String()
}

func benchTools() []ports.ModelTool {
	return []ports.ModelTool{
		{
			Name:        "read_code",
			Description: "Read lines from a repository file.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"start_line":{"type":"integer"},"end_line":{"type":"integer"}},"required":["path"]}`),
		},
		{
			Name:        "report_bug",
			Description: "Report a proven bug with file path, line number, and summary.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"file":{"type":"string"},"line":{"type":"integer"},"summary":{"type":"string"}},"required":["file","line","summary"]}`),
		},
	}
}
