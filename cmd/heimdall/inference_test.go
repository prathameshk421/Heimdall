package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInferenceDetectAndBenchCLI(t *testing.T) {
	t.Parallel()
	turn := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen-coder-32b"}]}`)
		case "/metrics":
			_, _ = io.WriteString(w, "vllm:gpu_cache_usage_perc 0.25\nvllm:gpu_prefix_cache_hit_rate 0.90\n")
		case "/v1/chat/completions":
			turn++
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"c1","type":"function","function":{"name":"read_code","arguments":"{\"path\":\"a.go\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1000,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":850}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var out, errBuf bytes.Buffer
	code := runInferenceDetect([]string{"-url", srv.URL + "/v1"}, &out, &errBuf, srv.Client())
	assert.Equal(t, 0, code)
	assert.Contains(t, out.String(), "Backend:        vllm")
	assert.Contains(t, out.String(), "qwen-coder-32b")
	assert.Contains(t, out.String(), "[[model_providers]]")

	out.Reset()
	errBuf.Reset()
	code = runInferenceBench([]string{"-url", srv.URL + "/v1", "-model", "qwen-coder-32b", "-backend", "auto"}, &out, &errBuf, srv.Client())
	assert.Equal(t, 0, code)
	assert.Contains(t, out.String(), "Backend:          vllm")
	assert.Contains(t, out.String(), "Tool Call Valid:  true")
	assert.Contains(t, out.String(), "Warm Cache Hit:   85.0%")
}
