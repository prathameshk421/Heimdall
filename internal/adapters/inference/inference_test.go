package inference_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/inference"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

type stepClock struct {
	mu  sync.Mutex
	now time.Time
	inc time.Duration
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.now
	c.now = c.now.Add(c.inc)
	return t
}

func TestBackendRoutingAndParse(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		raw      string
		want     inference.Backend
		wantErr  bool
		baseURL  string
		wantChat string
	}{
		{name: "empty defaults auto", raw: "", want: inference.BackendAuto, baseURL: "http://127.0.0.1:8000/v1", wantChat: "http://127.0.0.1:8000/v1/chat/completions"},
		{name: "vllm", raw: "vLLM", want: inference.BackendVLLM, baseURL: "http://vllm.cluster:8000/v1", wantChat: "http://vllm.cluster:8000/v1/chat/completions"},
		{name: "llamacpp", raw: "llamacpp", want: inference.BackendLlamaCpp, baseURL: "http://127.0.0.1:8080/v1", wantChat: "http://127.0.0.1:8080/v1/chat/completions"},
		{name: "magnitude bare host", raw: "magnitude", want: inference.BackendMagnitude, baseURL: "http://127.0.0.1:10100", wantChat: "http://127.0.0.1:10100/inference/v1/chat/completions"},
		{name: "magnitude with v1", raw: "magnitude", want: inference.BackendMagnitude, baseURL: "http://127.0.0.1:10100/inference/v1", wantChat: "http://127.0.0.1:10100/inference/v1/chat/completions"},
		{name: "invalid", raw: "ollama-typo", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := inference.ParseBackend(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantChat, inference.ChatEndpoint(tc.baseURL, got))
		})
	}
}

func TestSessionSlotPoolLRUPinning(t *testing.T) {
	t.Parallel()
	pool := inference.NewSessionSlotPool(2, 2)
	sA := pool.SlotFor("pr-1-seat-1")
	sB := pool.SlotFor("pr-1-seat-2")
	assert.Equal(t, 0, sA)
	assert.Equal(t, 1, sB)
	// Refresh sA so sB becomes LRU.
	assert.Equal(t, 0, pool.SlotFor("pr-1-seat-1"))
	// Third session evicts sB (slot 1), not sA.
	assert.Equal(t, 1, pool.SlotFor("pr-2-seat-1"))
	assert.Equal(t, 0, pool.SlotFor("pr-1-seat-1"))
	assert.Equal(t, -1, pool.SlotFor(""))
}

func TestClientVLLMStreamingToolCallsAndHeaders(t *testing.T) {
	t.Parallel()
	var gotHeaders http.Header
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"delta":{"reasoning_content":"checking cap "}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_","arguments":"{\"path\":"}}]}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"code","arguments":"\"a.go\"}"}}]},"finish_reason":"tool_calls"}]}`,
			`data: {"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":40,"prompt_tokens_details":{"cached_tokens":800}}}`,
			`data: [DONE]`,
			"",
		}, "\n"))
	}))
	defer srv.Close()

	clk := &stepClock{now: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC), inc: 100 * time.Millisecond}
	client := &inference.Client{
		BaseURL: srv.URL + "/v1",
		Backend: inference.BackendVLLM,
		HTTP:    srv.Client(),
		Clock:   clk,
	}
	resp, err := client.Complete(context.Background(), ports.ModelRequest{
		Model:          "Qwen/Qwen2.5-Coder-32B-Instruct",
		Messages:       []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "check a.go"}},
		Tools:          []ports.ModelTool{{Name: "read_code", Parameters: json.RawMessage(`{"type":"object"}`)}},
		ToolChoice:     ports.ModelToolChoiceRequired,
		SessionID:      "pr-42-seat-1",
		CachePrefixKey: "repo-sha-abc",
		ResponseSchema: json.RawMessage(`{"type":"object"}`),
	})
	require.NoError(t, err)
	assert.Equal(t, "pr-42-seat-1", gotHeaders.Get("X-Heimdall-Session"))
	assert.Equal(t, "repo-sha-abc", gotHeaders.Get("X-Heimdall-Prefix"))
	assert.Equal(t, "repo-sha-abc", gotBody["prompt_cache_key"])
	assert.Equal(t, true, gotBody["stream"])
	assert.NotNil(t, gotBody["response_format"])

	assert.Equal(t, ports.ModelFinishToolCalls, resp.Finish)
	assert.Equal(t, "checking cap ", resp.Reasoning.Text)
	assert.Equal(t, "reasoning_content", resp.Reasoning.Field)
	require.Len(t, resp.ToolCalls, 1)
	assert.Equal(t, ports.ModelToolCall{ID: "call_1", Name: "read_code", Arguments: `{"path":"a.go"}`}, resp.ToolCalls[0])
	assert.Equal(t, int64(1000), resp.Usage.InputTokens)
	assert.Equal(t, int64(800), resp.Usage.CachedInputTokens)
	assert.InDelta(t, 0.8, resp.Metrics.PromptCacheHitRate, 1e-6)
	assert.Equal(t, "vllm", resp.Metrics.Backend)
	assert.Greater(t, resp.Metrics.TTFT, time.Duration(0))
}

func TestClientLlamaCppSlotPinningAndTimings(t *testing.T) {
	t.Parallel()
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":500,"completion_tokens":20},
			"timings":{"cache_n":400,"prompt_n":100,"predicted_n":20,"predicted_per_second":84.5}
		}`)
	}))
	defer srv.Close()

	pool := inference.NewSessionSlotPool(4, 4)
	client := &inference.Client{
		BaseURL: srv.URL + "/v1",
		Backend: inference.BackendLlamaCpp,
		HTTP:    srv.Client(),
		Pool:    pool,
	}
	resp, err := client.Complete(context.Background(), ports.ModelRequest{
		Model:     "qwen2.5-coder-32b-q4_k_m.gguf",
		Messages:  []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "hi"}},
		SessionID: "sess-1",
	})
	require.NoError(t, err)
	assert.Equal(t, true, gotBody["cache_prompt"])
	assert.InDelta(t, 0, gotBody["id_slot"], 0)
	assert.Equal(t, int64(400), resp.Usage.CachedInputTokens)
	assert.InDelta(t, 0.8, resp.Metrics.PromptCacheHitRate, 1e-6)
	assert.InDelta(t, 84.5, resp.Metrics.DecodeTokensPerSec, 1e-6)
	assert.Equal(t, 0, resp.Metrics.SlotID)
}

func TestClientRepetitionLoopAbortsStream(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		phrase := "the refund cap check is missing! " // 33 bytes
		for range 20 {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"`+phrase+`"}}]}`+"\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n")
	}))
	defer srv.Close()

	client := &inference.Client{BaseURL: srv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: srv.Client()}
	_, err := client.Complete(context.Background(), ports.ModelRequest{
		Model:    "local-model",
		Messages: []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "go"}},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, inference.ErrRepetitionLoop)
}

func TestProbeDetectsBackends(t *testing.T) {
	t.Parallel()
	t.Run("vllm", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/models":
				_, _ = io.WriteString(w, `{"data":[{"id":"deepseek-v4-flash"}]}`)
			case "/metrics":
				_, _ = io.WriteString(w, "vllm:gpu_cache_usage_perc{model=\"x\"} 0.42\nvllm:gpu_prefix_cache_hit_rate 0.78\nvllm:num_requests_running 3\nvllm:num_requests_waiting 1\n")
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		info, err := inference.Probe(context.Background(), srv.Client(), srv.URL+"/v1", "")
		require.NoError(t, err)
		assert.Equal(t, inference.BackendVLLM, info.Backend)
		assert.Equal(t, []string{"deepseek-v4-flash"}, info.Models)
		assert.InDelta(t, 0.42, info.GPUCacheUsage, 1e-6)
		assert.InDelta(t, 0.78, info.PrefixCacheHitRate, 1e-6)
		assert.True(t, info.PrefixCachingDetected)
		assert.Equal(t, 3, info.RequestsRunning)
		assert.Equal(t, 1, info.RequestsWaiting)
	})

	t.Run("llamacpp", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/models":
				_, _ = io.WriteString(w, `{"data":[{"id":"qwen-coder.gguf"}]}`)
			case "/slots":
				_, _ = io.WriteString(w, `[{"id":0,"n_ctx":32768,"is_processing":false},{"id":1,"n_ctx":32768,"is_processing":true}]`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		info, err := inference.Probe(context.Background(), srv.Client(), srv.URL+"/v1", "")
		require.NoError(t, err)
		assert.Equal(t, inference.BackendLlamaCpp, info.Backend)
		assert.Equal(t, 2, info.TotalSlots)
		assert.Equal(t, 1, info.FreeSlots)
		assert.Equal(t, 32768, info.ContextWindow)
	})

	t.Run("magnitude", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/inference/v1/models" {
				_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-coder-480b-a35b"}]}`)
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()
		info, err := inference.Probe(context.Background(), srv.Client(), srv.URL, "")
		require.NoError(t, err)
		assert.Equal(t, inference.BackendMagnitude, info.Backend)
		assert.Equal(t, srv.URL+"/inference/v1", info.BaseURL)
		assert.Equal(t, []string{"qwen3-coder-480b-a35b"}, info.Models)
	})
}

func TestRunBenchmarkMeasuresWarmCacheAndToolValidity(t *testing.T) {
	t.Parallel()
	turn := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		turn++
		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"c1","type":"function","function":{"name":"read_code","arguments":"{\"path\":\"internal/refunds/service.go\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1000,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":0}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"c2","type":"function","function":{"name":"report_bug","arguments":"{\"file\":\"internal/refunds/service.go\",\"line\":55,\"summary\":\"missing error\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1200,"completion_tokens":45,"prompt_tokens_details":{"cached_tokens":960}}}`)
	}))
	defer srv.Close()

	clk := &stepClock{now: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC), inc: 50 * time.Millisecond}
	client := &inference.Client{BaseURL: srv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: srv.Client(), Clock: clk}
	rep, err := inference.RunBenchmark(context.Background(), client, "deepseek-v4", inference.BackendVLLM)
	require.NoError(t, err)
	assert.Equal(t, 2, rep.Turns)
	assert.True(t, rep.ToolCallValid)
	assert.InDelta(t, 0.8, rep.WarmCacheHitRate, 1e-6)
	assert.Empty(t, rep.Recommendations)
}

func TestPressureGuardShedsOnHighKVCacheOrBusySlots(t *testing.T) {
	t.Parallel()
	t.Run("vllm high kv cache sheds", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/models":
				_, _ = io.WriteString(w, `{"data":[{"id":"m"}]}`)
			case "/metrics":
				_, _ = io.WriteString(w, "vllm:gpu_cache_usage_perc 0.92\nvllm:num_requests_waiting 2\n")
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		guard := inference.NewPressureGuard(inference.PressureConfig{
			BaseURL: srv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: srv.Client(), MaxGPUCacheUsage: 0.85,
		})
		client := &inference.Client{BaseURL: srv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: srv.Client(), Pressure: guard}
		_, err := client.Complete(context.Background(), ports.ModelRequest{
			Model: "m", Messages: []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "hi"}},
		})
		var me *ports.ModelError
		require.ErrorAs(t, err, &me)
		assert.Equal(t, ports.ModelErrorRateLimited, me.Kind)
		assert.Greater(t, me.RetryAfter, time.Duration(0))
		assert.Equal(t, int64(1), client.Stats().PressureSheds)
	})

	t.Run("llamacpp zero free slots sheds", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/models":
				_, _ = io.WriteString(w, `{"data":[{"id":"m"}]}`)
			case "/slots":
				_, _ = io.WriteString(w, `[{"id":0,"n_ctx":8192,"is_processing":true},{"id":1,"n_ctx":8192,"is_processing":true}]`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		guard := inference.NewPressureGuard(inference.PressureConfig{
			BaseURL: srv.URL + "/v1", Backend: inference.BackendLlamaCpp, HTTP: srv.Client(),
		})
		err := guard.Check(context.Background())
		var me *ports.ModelError
		require.ErrorAs(t, err, &me)
		assert.Equal(t, ports.ModelErrorRateLimited, me.Kind)
	})
}
