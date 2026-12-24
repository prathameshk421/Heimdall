package spannercg_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/spannercg"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/change"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

// Exact real output captured live from `@google-cloud/spannercg impact Create` on heimdall-fixture-pay.
const realSpannerCGImpactOutput = `
Impact of changing "Create" — 5 affected symbols:

internal/payments/service.go
  method      Create:21

internal/api/payments.go
  function    createPayment:27

internal/payments/payments_test.go
  function    TestCreateStoresThePaymentWithTheInjectedClock:41
  function    TestCreateRejectsAnInvalidRequestWithoutStoring:56

internal/api/api.go
  function    Routes:18
`

func TestNativeCLIModeExploreImpactAffectedAndPing(t *testing.T) {
	t.Parallel()
	var seenArgs [][]string
	ad, err := spannercg.New(spannercg.Config{
		CLIBinary: "spannercg",
		WorkDir:   "/tmp/cg-fixture",
		SyncRunner: func(_ context.Context, binary string, args []string, dir string) ([]byte, error) {
			assert.Equal(t, "spannercg", binary)
			assert.Equal(t, "/tmp/cg-fixture", dir)
			seenArgs = append(seenArgs, args)
			switch args[0] {
			case "version":
				return []byte("spannercg 0.8.2"), nil
			case "explore":
				return []byte("**Exploration: Create**\nFound 13 symbols across 4 files."), nil
			case "impact":
				return []byte(realSpannerCGImpactOutput), nil
			case "affected":
				return []byte("internal/api/payments_test.go\n"), nil
			}
			return nil, nil
		},
	})
	require.NoError(t, err)
	require.NoError(t, ad.Ping(context.Background()))

	exp, err := ad.Explore(context.Background(), ports.CodeGraphExploreRequest{
		Query: "Create payment flow",
	})
	require.NoError(t, err)
	assert.Equal(t, "spannercg", exp.Source)
	assert.Contains(t, exp.Summary, "Found 13 symbols")

	blast, err := ad.BlastRadius(context.Background(), ports.CodeGraphBlastRequest{
		Repo:           change.Repo("org/pay"),
		ChangedFiles:   []string{"internal/payments/service.go"},
		ChangedSymbols: []string{"Create"},
	})
	require.NoError(t, err)
	assert.True(t, blast.CompilerVerified)
	// Self-definition Create:21 is skipped; 4 downstream callers remain.
	require.Len(t, blast.Callers, 4)
	assert.Equal(t, "createPayment", blast.Callers[0].Encloser)
	assert.Equal(t, 27, blast.Callers[0].Line)
	// Both the `affected` test file and the test file extracted from `impact` are present and sorted.
	assert.Equal(t, []string{"internal/api/payments_test.go", "internal/payments/payments_test.go"}, blast.AffectedTests)
	assert.NotEmpty(t, seenArgs)
}

func TestAdversarialMCPErrorsAndOversizedResponse(t *testing.T) {
	t.Parallel()
	t.Run("oversized response refused", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, strings.Repeat("a", 3<<20))
		}))
		defer srv.Close()
		ad, err := spannercg.New(spannercg.Config{MCPEndpoint: srv.URL, HTTP: srv.Client()})
		require.NoError(t, err)
		_, err = ad.Explore(context.Background(), ports.CodeGraphExploreRequest{Query: "big"})
		require.ErrorContains(t, err, "exceeds size limit")
	})

	t.Run("MCP isError surfaces cleanly", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"repo not indexed"}]}}`)
		}))
		defer srv.Close()
		ad, err := spannercg.New(spannercg.Config{MCPEndpoint: srv.URL, HTTP: srv.Client()})
		require.NoError(t, err)
		_, err = ad.Explore(context.Background(), ports.CodeGraphExploreRequest{Query: "x"})
		require.ErrorContains(t, err, "repo not indexed")
	})

	t.Run("blank explore query refused", func(t *testing.T) {
		t.Parallel()
		ad, err := spannercg.New(spannercg.Config{CLIBinary: "spannercg"})
		require.NoError(t, err)
		_, err = ad.Explore(context.Background(), ports.CodeGraphExploreRequest{})
		require.Error(t, err)
	})
}
