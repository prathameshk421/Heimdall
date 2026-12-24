package ports

import (
	"context"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/change"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/id"
)

// CodeGraph is the semantic code-graph port backed by Google SpannerCG (Cloud Spanner Graph or local Spanner Omni),
// with graceful fallback to Heimdall's in-memory codegraph when SpannerCG is not configured.
//
// Consumers: internal/app/reviewbrief, internal/app/action (proof reviewer), internal/transport/mcp,
// and polyglot test selection. Adapter: internal/adapters/spannercg.
type CodeGraph interface {
	// Explore runs a semantic graph exploration query (symbols, call chains, blast radius, exact snippets)
	// backed by spannercg_explore.
	Explore(ctx context.Context, req CodeGraphExploreRequest) (CodeGraphExploreResult, error)
	// BlastRadius computes compiler-verified multi-hop callers, cross-repo dependents, and affected test files
	// for a set of changed files and symbols.
	BlastRadius(ctx context.Context, req CodeGraphBlastRequest) (CodeGraphBlastResult, error)
	// ListRepos returns the repositories indexed in the shared code graph.
	ListRepos(ctx context.Context) ([]string, error)
	// Sync incrementally updates the graph for repo at sha (optionally ingesting a SCIP index for compiler-verified
	// edges).
	Sync(ctx context.Context, req CodeGraphSyncRequest) error
	// Ping checks that the code-graph backend is reachable and healthy.
	Ping(ctx context.Context) error
}

// CodeGraphExploreRequest asks the code graph for targeted context around a question, file, or symbol.
type CodeGraphExploreRequest struct {
	Repo     change.Repo
	Query    string
	Symbols  []string
	Files    []string
	MaxBytes int
}

// CodeGraphExploreResult is the bounded graph exploration output returned to an agent or brief compiler.
type CodeGraphExploreResult struct {
	Summary   string
	Repos     []string
	Source    string // "spannercg" or "local"
	Truncated bool
}

// CodeGraphBlastRequest asks for the blast radius of a pull request's changes.
type CodeGraphBlastRequest struct {
	Repo           change.Repo
	BaseSHA        id.SHA
	HeadSHA        id.SHA
	ChangedFiles   []string
	ChangedSymbols []string
	MaxHops        int
}

// CodeGraphCaller is one upstream caller or reference to a changed symbol.
type CodeGraphCaller struct {
	Symbol   string
	File     string
	Line     int
	Encloser string
	EdgeKind string // CALLS, REFERENCES, IMPORTS, EXTENDS, INSTANTIATES
	Hops     int
}

// CodeGraphCrossRepoDep is a downstream repository that depends on a changed symbol or file.
type CodeGraphCrossRepoDep struct {
	Repo     string
	Symbol   string
	File     string
	Line     int
	EdgeKind string
}

// CodeGraphBlastResult is the structured impact analysis returned by SpannerCG.
type CodeGraphBlastResult struct {
	Callers             []CodeGraphCaller
	CrossRepoDependents []CodeGraphCrossRepoDep
	AffectedTests       []string
	CompilerVerified    bool
	Source              string // "spannercg" or "local"
}

// CodeGraphSyncRequest triggers an incremental graph update after a merge or checkout.
type CodeGraphSyncRequest struct {
	Repo     change.Repo
	SHA      id.SHA
	Checkout string
	SCIPPath string // optional path to an index.scip file for compiler-verified edges
}
