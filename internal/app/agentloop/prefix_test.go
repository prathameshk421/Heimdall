package agentloop_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/app/agentloop"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type recordingModel struct {
	reqs  []ports.ModelRequest
	resps []ports.ModelResponse
}

func (m *recordingModel) Complete(_ context.Context, req ports.ModelRequest) (ports.ModelResponse, error) {
	m.reqs = append(m.reqs, req)
	idx := len(m.reqs) - 1
	if idx < len(m.resps) {
		return m.resps[idx], nil
	}
	return ports.ModelResponse{Finish: ports.ModelFinishStop, Usage: ports.ModelUsage{InputTokens: 10, OutputTokens: 5}}, nil
}

type simpleTool struct {
	spec ports.ModelTool
	out  string
}

func (t simpleTool) Spec() ports.ModelTool                                { return t.spec }
func (t simpleTool) Run(context.Context, json.RawMessage) (string, error) { return t.out, nil }

type acceptSub struct{ spec ports.ModelTool }

func (s acceptSub) Spec() ports.ModelTool { return s.spec }
func (s acceptSub) Submit(context.Context, json.RawMessage) (agentloop.Verdict, error) {
	return agentloop.Verdict{Accepted: true}, nil
}

func TestPrefixStableCompactionAndDeterministicTools(t *testing.T) {
	t.Parallel()
	bigOut := strings.Repeat("x", 3000)
	model := &recordingModel{
		resps: []ports.ModelResponse{
			{Finish: ports.ModelFinishToolCalls, ToolCalls: []ports.ModelToolCall{{ID: "1", Name: "z_read", Arguments: `{"path":"a.go"}`}}, Usage: ports.ModelUsage{InputTokens: 100, OutputTokens: 10}},
			{Finish: ports.ModelFinishToolCalls, ToolCalls: []ports.ModelToolCall{{ID: "2", Name: "z_read", Arguments: `{"path":"b.go"}`}}, Usage: ports.ModelUsage{InputTokens: 200, OutputTokens: 10}},
			{Finish: ports.ModelFinishToolCalls, ToolCalls: []ports.ModelToolCall{{ID: "3", Name: "z_read", Arguments: `{"path":"c.go"}`}}, Usage: ports.ModelUsage{InputTokens: 300, OutputTokens: 10}},
			{Finish: ports.ModelFinishToolCalls, ToolCalls: []ports.ModelToolCall{{ID: "4", Name: "z_read", Arguments: `{"path":"d.go"}`}}, Usage: ports.ModelUsage{InputTokens: 400, OutputTokens: 10}},
			{Finish: ports.ModelFinishToolCalls, ToolCalls: []ports.ModelToolCall{{ID: "5", Name: "a_finish", Arguments: `{}`}}, Usage: ports.ModelUsage{InputTokens: 250, OutputTokens: 10}, Metrics: ports.ModelMetrics{Backend: "vllm", PromptCacheHitRate: 0.85}},
		},
	}
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	loop, err := agentloop.New(model, fixedClock{now: now}, agentloop.Config{
		Model:           "local-coder",
		MaxOutputTokens: 256,
		BudgetUSD:       1,
		InputTokenCap:   100_000,
		OutputTokenCap:  10_000,
		Price:           ports.ModelPrice{LocalFree: true},
		Deadline:        now.Add(time.Minute),
		MaxTurns:        6,
		ContextBytes:    10_000,
		KeepResults:     1,
		SessionID:       "pr-10-seat-1",
		CachePrefixKey:  "repo-head-sha",
		PrefixStable:    true,
	}, []agentloop.Tool{
		simpleTool{spec: ports.ModelTool{Name: "z_read", Parameters: json.RawMessage(`{"type":"object"}`)}, out: bigOut},
	}, []agentloop.Submitter{
		acceptSub{spec: ports.ModelTool{Name: "a_finish", Parameters: json.RawMessage(`{"type":"object"}`)}},
	})
	require.NoError(t, err)

	res, err := loop.Run(context.Background(), []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "review"}})
	require.NoError(t, err)
	assert.Equal(t, agentloop.StopSubmitted, res.Reason)
	assert.InDelta(t, float64(0), res.CostUSD, 1e-9)

	// Deterministic tool order: a_finish before z_read despite registration order.
	require.NotEmpty(t, model.reqs)
	require.Len(t, model.reqs[0].Tools, 2)
	assert.Equal(t, "a_finish", model.reqs[0].Tools[0].Name)
	assert.Equal(t, "z_read", model.reqs[0].Tools[1].Name)
	assert.Equal(t, "pr-10-seat-1", model.reqs[0].SessionID)
	assert.Equal(t, "repo-head-sha", model.reqs[0].CachePrefixKey)

	// Final turn preserves backend metrics.
	lastTurn := res.Turn[len(res.Turn)-1]
	assert.Equal(t, "vllm", lastTurn.Metrics.Backend)
	assert.InDelta(t, 0.85, lastTurn.Metrics.PromptCacheHitRate, 1e-6)
}
