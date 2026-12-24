package inference

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

const (
	maxStreamLineBytes = 1 << 20 // 1 MiB per SSE line
	maxStreamBytes     = 8 << 20 // 8 MiB total response bound
	// repetitionWindow and repetitionLimit detect a local quantized model stuck repeating the same phrase.
	repetitionWindow = 32
	repetitionLimit  = 12
)

// ErrRepetitionLoop is returned when a streaming completion enters a degenerate repeating token loop.
var ErrRepetitionLoop = errors.New("inference stream aborted: model entered a repetition loop")

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content          string            `json:"content"`
			ReasoningContent *string           `json:"reasoning_content"`
			Reasoning        *string           `json:"reasoning"`
			ReasoningDetails json.RawMessage   `json:"reasoning_details"`
			ToolCalls        []streamToolDelta `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage   *wireUsage   `json:"usage"`
	Timings *wireTimings `json:"timings"`
}

type streamToolDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type wireUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

// wireTimings captures llama.cpp's native timings object (cache_n, predicted_per_second, prompt_n, predicted_n).
type wireTimings struct {
	CacheN             int64   `json:"cache_n"`
	PromptN            int64   `json:"prompt_n"`
	PredictedN         int64   `json:"predicted_n"`
	PredictedPerSecond float64 `json:"predicted_per_second"`
}

type streamAccum struct {
	content       strings.Builder
	reasoning     strings.Builder
	reasoningFld  string
	reasoningDet  json.RawMessage
	toolCalls     map[int]*ports.ModelToolCall
	maxToolIdx    int
	finish        string
	usage         ports.ModelUsage
	reportedTPS   float64
	firstTokenAt  time.Time
	hasFirstToken bool
	clk           ports.Clock
	guard         repGuard
}

func newStreamAccum(clk ports.Clock) *streamAccum {
	return &streamAccum{toolCalls: map[int]*ports.ModelToolCall{}, maxToolIdx: -1, clk: clk}
}

// parseSSEStream consumes an OpenAI-compatible text/event-stream body and builds a ModelResponse.
func parseSSEStream(r io.Reader, clk ports.Clock, started time.Time) (ports.ModelResponse, time.Duration, float64, error) {
	acc := newStreamAccum(clk)
	scanner := bufio.NewScanner(io.LimitReader(r, maxStreamBytes))
	scanner.Buffer(make([]byte, 0, 64<<10), maxStreamLineBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		payload, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		payload = strings.TrimSpace(payload)
		if payload == "[DONE]" {
			break
		}
		if err := acc.applyChunk([]byte(payload)); err != nil {
			return ports.ModelResponse{}, 0, 0, err
		}
	}
	if err := scanner.Err(); err != nil {
		return ports.ModelResponse{}, 0, 0, fmt.Errorf("read inference stream: %w", err)
	}
	var ttft time.Duration
	if acc.hasFirstToken && !started.IsZero() && acc.firstTokenAt.After(started) {
		ttft = acc.firstTokenAt.Sub(started)
	}
	return acc.build(), ttft, acc.reportedTPS, nil
}

func (a *streamAccum) markFirstToken() {
	if !a.hasFirstToken && a.clk != nil {
		a.firstTokenAt = a.clk.Now()
		a.hasFirstToken = true
	}
}

func (a *streamAccum) applyChunk(raw []byte) error {
	var chunk streamChunk
	if err := json.Unmarshal(raw, &chunk); err != nil {
		return fmt.Errorf("decode stream chunk: %w", err)
	}
	a.applyUsage(chunk.Usage, chunk.Timings)
	if len(chunk.Choices) == 0 {
		return nil
	}
	ch := chunk.Choices[0]
	if ch.FinishReason != "" {
		a.finish = ch.FinishReason
	}
	if err := a.applyDeltaContent(ch.Delta.Content, ch.Delta.ReasoningContent, ch.Delta.Reasoning, ch.Delta.ReasoningDetails); err != nil {
		return err
	}
	a.applyToolDeltas(ch.Delta.ToolCalls)
	return nil
}

func (a *streamAccum) applyDeltaContent(content string, rc, r *string, details json.RawMessage) error {
	if content != "" {
		a.markFirstToken()
		a.content.WriteString(content)
		if a.guard.feed(content) {
			return ErrRepetitionLoop
		}
	}
	if rc != nil {
		a.markFirstToken()
		a.reasoningFld = "reasoning_content"
		a.reasoning.WriteString(*rc)
	} else if r != nil {
		a.markFirstToken()
		if a.reasoningFld == "" {
			a.reasoningFld = "reasoning"
		}
		a.reasoning.WriteString(*r)
	}
	if trimmed := bytes.TrimSpace(details); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		var compact bytes.Buffer
		if json.Compact(&compact, trimmed) == nil {
			a.reasoningDet = compact.Bytes()
		}
	}
	return nil
}

func (a *streamAccum) applyToolDeltas(deltas []streamToolDelta) {
	for _, td := range deltas {
		a.markFirstToken()
		tc, ok := a.toolCalls[td.Index]
		if !ok {
			tc = &ports.ModelToolCall{}
			a.toolCalls[td.Index] = tc
			if td.Index > a.maxToolIdx {
				a.maxToolIdx = td.Index
			}
		}
		if td.ID != "" {
			tc.ID = td.ID
		}
		if td.Function.Name != "" {
			tc.Name += td.Function.Name
		}
		if td.Function.Arguments != "" {
			tc.Arguments += td.Function.Arguments
		}
	}
}

func (a *streamAccum) applyUsage(u *wireUsage, t *wireTimings) {
	if u != nil {
		a.usage.InputTokens = u.PromptTokens
		a.usage.CachedInputTokens = u.PromptTokensDetails.CachedTokens
		a.usage.OutputTokens = u.CompletionTokens
	}
	if t != nil {
		if t.CacheN > 0 && a.usage.CachedInputTokens == 0 {
			a.usage.CachedInputTokens = t.CacheN
		}
		if a.usage.InputTokens == 0 && (t.PromptN > 0 || t.CacheN > 0) {
			a.usage.InputTokens = t.PromptN + t.CacheN
		}
		if a.usage.OutputTokens == 0 && t.PredictedN > 0 {
			a.usage.OutputTokens = t.PredictedN
		}
		if t.PredictedPerSecond > 0 {
			a.reportedTPS = t.PredictedPerSecond
		}
	}
}

func (a *streamAccum) build() ports.ModelResponse {
	resp := ports.ModelResponse{
		Content: strings.TrimSpace(a.content.String()),
		Finish:  mapFinish(a.finish),
		Usage:   a.usage,
	}
	if a.reasoningFld != "" || len(a.reasoningDet) > 0 {
		resp.Reasoning = ports.ModelReasoning{
			Text:    a.reasoning.String(),
			Field:   a.reasoningFld,
			Details: a.reasoningDet,
		}
	}
	for i := 0; i <= a.maxToolIdx; i++ {
		if tc, ok := a.toolCalls[i]; ok {
			resp.ToolCalls = append(resp.ToolCalls, *tc)
		}
	}
	return resp
}

// repGuard tracks a rolling tail of streamed content and fires if any 16..64-byte phrase repeats repetitionLimit
// consecutive times at the end of the stream.
type repGuard struct {
	tail string
}

const (
	repMinPeriod = 16
	repMaxPeriod = 64
	repMaxTail   = repMaxPeriod * (repetitionLimit + 1)
)

func (g *repGuard) feed(chunk string) bool {
	g.tail += chunk
	if len(g.tail) > repMaxTail {
		g.tail = g.tail[len(g.tail)-repMaxTail:]
	}
	n := len(g.tail)
	if n < repMinPeriod*repetitionLimit {
		return false
	}
	for period := repMinPeriod; period <= repMaxPeriod && period*repetitionLimit <= n; period++ {
		if repeatsSuffix(g.tail, period, repetitionLimit) {
			return true
		}
	}
	return false
}

func repeatsSuffix(s string, period, count int) bool {
	n := len(s)
	unit := s[n-period:]
	for k := 2; k <= count; k++ {
		if s[n-k*period:n-(k-1)*period] != unit {
			return false
		}
	}
	return true
}
