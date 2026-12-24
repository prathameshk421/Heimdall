package spannercg_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/spannercg"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/change"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/id"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

func TestAdapterExploreListReposAndPing(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     int64  `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05"}}`)
		case "tools/call":
			switch req.Params.Name {
			case "spannercg_explore":
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"Call chain: api.Refund -> service.ApplyRefund (billing-api/handler.go:42)"}]}}`)
			case "spannercg_list_repos":
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"[\"org/pay\",\"org/billing-api\"]"}]}}`)
			}
		}
	}))
	defer srv.Close()

	ad, err := spannercg.New(spannercg.Config{MCPEndpoint: srv.URL, HTTP: srv.Client()})
	require.NoError(t, err)
	require.NoError(t, ad.Ping(context.Background()))

	exp, err := ad.Explore(context.Background(), ports.CodeGraphExploreRequest{
		Repo:    change.Repo("org/pay"),
		Query:   "who calls ApplyRefund?",
		Symbols: []string{"ApplyRefund"},
	})
	require.NoError(t, err)
	assert.Equal(t, "spannercg", exp.Source)
	assert.Contains(t, exp.Summary, "billing-api/handler.go:42")
	assert.False(t, exp.Truncated)

	// Truncation boundary.
	trunc, err := ad.Explore(context.Background(), ports.CodeGraphExploreRequest{
		Query:    "who calls ApplyRefund?",
		MaxBytes: 12,
	})
	require.NoError(t, err)
	assert.True(t, trunc.Truncated)
	assert.Contains(t, trunc.Summary, "truncated")

	repos, err := ad.ListRepos(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"org/pay", "org/billing-api"}, repos)
}

func TestAdapterGQLBlastRadiusAndCrossRepoDependents(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q spannercg.GQLQuery
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(q.Query, "test_file") {
			_, _ = io.WriteString(w, `{"rows":[{"test_file":"internal/refunds/service_test.go"},{"test_file":"web/checkout.test.ts"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"rows":[
			{"target_symbol":"ApplyRefund","caller_repo":"org/pay","caller_file":"internal/api/refunds.go","caller_line":88,"caller_name":"HandleRefund","edge_kind":"CALLS"},
			{"target_symbol":"ApplyRefund","caller_repo":"org/billing-api","caller_file":"cmd/worker/main.go","caller_line":51,"caller_name":"SyncRefunds","edge_kind":"CALLS"}
		]}`)
	}))
	defer srv.Close()

	ad, err := spannercg.New(spannercg.Config{GQLEndpoint: srv.URL, HTTP: srv.Client()})
	require.NoError(t, err)
	res, err := ad.BlastRadius(context.Background(), ports.CodeGraphBlastRequest{
		Repo:           change.Repo("org/pay"),
		ChangedFiles:   []string{"internal/refunds/service.go"},
		ChangedSymbols: []string{"ApplyRefund"},
		MaxHops:        2,
	})
	require.NoError(t, err)
	assert.True(t, res.CompilerVerified)
	assert.Equal(t, "spannercg", res.Source)
	require.Len(t, res.Callers, 1)
	assert.Equal(t, "internal/api/refunds.go", res.Callers[0].File)
	require.Len(t, res.CrossRepoDependents, 1)
	assert.Equal(t, "org/billing-api", res.CrossRepoDependents[0].Repo)
	assert.Equal(t, []string{"internal/refunds/service_test.go", "web/checkout.test.ts"}, res.AffectedTests)
}

func TestAdapterSyncBuildsSafeArgv(t *testing.T) {
	t.Parallel()
	var gotBin string
	var gotArgs []string
	var gotDir string
	ad, err := spannercg.New(spannercg.Config{
		MCPEndpoint:     "http://127.0.0.1:8090/mcp",
		SyncBinary:      "spannercg",
		SpannerInstance: "heimdall-graph",
		SpannerDatabase: "codegraph",
		SyncRunner: func(_ context.Context, binary string, args []string, dir string) ([]byte, error) {
			gotBin, gotArgs, gotDir = binary, args, dir
			return []byte("synced 42 symbols"), nil
		},
	})
	require.NoError(t, err)
	err = ad.Sync(context.Background(), ports.CodeGraphSyncRequest{
		Repo:     change.Repo("org/pay"),
		SHA:      id.SHA("abcdef1234567890abcdef1234567890abcdef12"),
		Checkout: "/tmp/repo",
		SCIPPath: "/tmp/repo/index.scip",
	})
	require.NoError(t, err)
	assert.Equal(t, "spannercg", gotBin)
	assert.Equal(t, "/tmp/repo", gotDir)
	assert.Equal(t, []string{
		"sync",
		"--repo", "org/pay",
		"--sha", "abcdef1234567890abcdef1234567890abcdef12",
		"--scip", "/tmp/repo/index.scip",
		"--instance", "heimdall-graph",
		"--database", "codegraph",
	}, gotArgs)
}
