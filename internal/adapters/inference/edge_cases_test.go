package inference_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/inference"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

func TestStreamEOFWithoutDoneAndMalformedChunk(t *testing.T) {
	t.Parallel()
	t.Run("EOF without DONE preserves content", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial ok\"},\"finish_reason\":\"stop\"}]}\n")
		}))
		defer srv.Close()
		c := &inference.Client{BaseURL: srv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: srv.Client()}
		resp, err := c.Complete(context.Background(), ports.ModelRequest{
			Model: "m", Messages: []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "hi"}},
		})
		require.NoError(t, err)
		assert.Equal(t, "partial ok", resp.Content)
		assert.Equal(t, ports.ModelFinishStop, resp.Finish)
	})

	t.Run("malformed chunk returns error", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {not-json}\n")
		}))
		defer srv.Close()
		c := &inference.Client{BaseURL: srv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: srv.Client()}
		_, err := c.Complete(context.Background(), ports.ModelRequest{
			Model: "m", Messages: []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "hi"}},
		})
		require.Error(t, err)
	})
}

func TestToolChoiceRequiredFallbackAndErrorClassification(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls.Add(1)
		if body["tool_choice"] == "required" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"tool_choice required is not supported","code":"invalid_request"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"fell back"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":10}}`)
	}))
	defer srv.Close()

	c := &inference.Client{BaseURL: srv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: srv.Client()}
	resp, err := c.Complete(context.Background(), ports.ModelRequest{
		Model:      "m",
		Messages:   []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "hi"}},
		Tools:      []ports.ModelTool{{Name: "read_code", Parameters: json.RawMessage(`{"type":"object"}`)}},
		ToolChoice: ports.ModelToolChoiceRequired,
	})
	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load())
	assert.Equal(t, ports.ModelToolChoiceAuto, resp.ToolChoice)
	assert.Contains(t, resp.Fallback, "tool_choice required refused")
	assert.Equal(t, int64(1), c.Stats().TotalRequests)

	// HTTP error classification matrix.
	errCases := []struct {
		name   string
		status int
		body   string
		want   ports.ModelErrorKind
	}{
		{name: "429 rate limit", status: 429, body: `{"error":{"message":"slow down"}}`, want: ports.ModelErrorRateLimited},
		{name: "503 server", status: 503, body: `overloaded`, want: ports.ModelErrorServer},
		{name: "401 auth", status: 401, body: `{"error":{"message":"bad key"}}`, want: ports.ModelErrorAuth},
		{name: "context length", status: 400, body: `{"error":{"message":"This model's maximum context length is 32768 tokens"}}`, want: ports.ModelErrorContextTooLong},
		{name: "content policy", status: 400, body: `{"error":{"code":"content_filter","message":"blocked"}}`, want: ports.ModelErrorRefused},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			esrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer esrv.Close()
			ec := &inference.Client{BaseURL: esrv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: esrv.Client()}
			_, eerr := ec.Complete(context.Background(), ports.ModelRequest{
				Model: "m", Messages: []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "hi"}},
			})
			var me *ports.ModelError
			require.ErrorAs(t, eerr, &me)
			assert.Equal(t, tc.want, me.Kind)
		})
	}
}

func TestPressureGuardTTLCachingAndFailOpen(t *testing.T) {
	t.Parallel()
	var probes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"m"}]}`)
		case "/metrics":
			probes.Add(1)
			_, _ = io.WriteString(w, "vllm:gpu_cache_usage_perc 0.40\nvllm:num_requests_waiting 1\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	clk := &stepClock{now: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC), inc: 1 * time.Second}
	guard := inference.NewPressureGuard(inference.PressureConfig{
		BaseURL: srv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: srv.Client(), Clock: clk, TTL: 5 * time.Second,
	})
	for range 3 {
		require.NoError(t, guard.Check(context.Background()))
	}
	assert.Equal(t, int32(1), probes.Load(), "TTL cache should avoid re-probing within 5s")

	// Fail open when endpoint is down.
	srv.Close()
	failGuard := inference.NewPressureGuard(inference.PressureConfig{
		BaseURL: srv.URL + "/v1", Backend: inference.BackendVLLM, HTTP: srv.Client(),
	})
	require.NoError(t, failGuard.Check(context.Background()))
}

func TestPoolSemaphoreContextCancelAndConcurrentRace(t *testing.T) {
	t.Parallel()
	pool := inference.NewSessionSlotPool(2, 1)
	rel, err := pool.Acquire(context.Background())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = pool.Acquire(ctx)
	require.ErrorIs(t, err, context.Canceled)
	rel()

	// Concurrent stress test under -race: 16 goroutines sharing 2 KV slots & concurrency cap 4.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":200,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":150}}}`)
	}))
	defer srv.Close()

	client := &inference.Client{
		BaseURL: srv.URL + "/v1",
		Backend: inference.BackendLlamaCpp,
		HTTP:    srv.Client(),
		Pool:    inference.NewSessionSlotPool(2, 4),
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			resp, cerr := client.Complete(context.Background(), ports.ModelRequest{
				Model:     "m",
				Messages:  []ports.ModelMessage{{Role: ports.ModelRoleUser, Content: "go"}},
				SessionID: fmt.Sprintf("sess-%d", idx%4),
			})
			assert.NoError(t, cerr)
			assert.Equal(t, "ok", resp.Content)
		}(i)
	}
	wg.Wait()
	st := client.Stats()
	assert.Equal(t, int64(16), st.TotalRequests)
	assert.InDelta(t, 0.75, st.AvgCacheHitRate, 1e-6)
}
