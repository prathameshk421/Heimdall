package action

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/change"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

type fakeCodeGraph struct {
	exploreOut string
	blastOut   ports.CodeGraphBlastResult
	lastQuery  ports.CodeGraphExploreRequest
}

func (f *fakeCodeGraph) Explore(_ context.Context, req ports.CodeGraphExploreRequest) (ports.CodeGraphExploreResult, error) {
	f.lastQuery = req
	return ports.CodeGraphExploreResult{Summary: f.exploreOut, Source: "spannercg"}, nil
}

func (f *fakeCodeGraph) BlastRadius(_ context.Context, _ ports.CodeGraphBlastRequest) (ports.CodeGraphBlastResult, error) {
	return f.blastOut, nil
}

func (f *fakeCodeGraph) ListRepos(context.Context) ([]string, error)            { return nil, nil }
func (f *fakeCodeGraph) Sync(context.Context, ports.CodeGraphSyncRequest) error { return nil }
func (f *fakeCodeGraph) Ping(context.Context) error                             { return nil }

func TestSpannerCGExploreToolAndBlastRadiusBrief(t *testing.T) {
	t.Parallel()
	cg := &fakeCodeGraph{
		exploreOut: "ApplyRefund -> HandleRefund (internal/api/refunds.go:42)",
		blastOut: ports.CodeGraphBlastResult{
			CompilerVerified: true,
			Source:           "spannercg",
			Callers: []ports.CodeGraphCaller{
				{Symbol: "ApplyRefund", File: "internal/api/refunds.go", Line: 42, Encloser: "HandleRefund", EdgeKind: "CALLS"},
			},
			CrossRepoDependents: []ports.CodeGraphCrossRepoDep{
				{Repo: "org/billing-api", Symbol: "SyncRefunds", File: "worker.go", Line: 19, EdgeKind: "CALLS"},
			},
			AffectedTests: []string{"internal/refunds/service_test.go", "web/refund.test.ts"},
		},
	}
	tool := exploreCodeGraphTool{cg: cg, repo: ports.CodeGraphExploreRequest{Repo: change.Repo("org/pay")}}
	out, err := tool.Run(context.Background(), json.RawMessage(`{"query":"callers of ApplyRefund","symbols":["ApplyRefund"]}`))
	require.NoError(t, err)
	assert.Contains(t, out, "internal/api/refunds.go:42")
	assert.Equal(t, change.Repo("org/pay"), cg.lastQuery.Repo)
	assert.Equal(t, []string{"ApplyRefund"}, cg.lastQuery.Symbols)

	brief := formatBlastRadius(context.Background(), cg, ProofIn{
		Repo:  change.Repo("org/pay"),
		Files: []ports.ChangedFile{{Path: "internal/refunds/service.go"}},
	})
	assert.Contains(t, brief, "SpannerCG, compiler-verified")
	assert.Contains(t, brief, "org/billing-api: SyncRefunds")
	assert.Contains(t, brief, "web/refund.test.ts")
}
