package spannercg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

var _ ports.CodeGraph = (*Adapter)(nil)

const defaultExploreMaxBytes = 16 << 10 // 16 KiB keeps agent tool outputs crisp and cache-friendly

// Config configures the Google SpannerCG adapter.
type Config struct {
	// MCPEndpoint is the HTTP JSON-RPC endpoint of `spannercg serve --mcp` (backed by Spanner Omni or Cloud Spanner).
	MCPEndpoint string
	// GQLEndpoint is an optional direct ISO GQL HTTP endpoint for structured BlastRadius and AffectedTests queries.
	GQLEndpoint string
	// CLIBinary runs `@google-cloud/spannercg` directly (e.g. "spannercg") for local/Omni/Cloud explore, impact, and
	// affected queries without requiring an HTTP MCP gateway.
	CLIBinary string
	// WorkDir is the repository checkout directory passed to CLIBinary (optional).
	WorkDir string
	// SyncBinary is the path to the `spannercg` CLI binary used for incremental post-merge syncing (e.g. "spannercg").
	SyncBinary string
	// SpannerInstance and SpannerDatabase identify the target Cloud Spanner / Spanner Omni instance for sync.
	SpannerInstance string
	SpannerDatabase string
	Headers         map[string]string
	HTTP            *http.Client
	SyncRunner      SyncRunner
}

// Adapter implements ports.CodeGraph against Google SpannerCG.
type Adapter struct {
	mcp             *MCPClient
	gql             *GQLClient
	CLIBinary       string
	WorkDir         string
	SyncBinary      string
	SpannerInstance string
	SpannerDatabase string
	SyncRunner      SyncRunner
}

// New creates a SpannerCG adapter. At least one of MCPEndpoint, GQLEndpoint, or CLIBinary must be set.
func New(cfg Config) (*Adapter, error) {
	if strings.TrimSpace(cfg.MCPEndpoint) == "" && strings.TrimSpace(cfg.GQLEndpoint) == "" && strings.TrimSpace(cfg.CLIBinary) == "" {
		return nil, errors.New("spannercg: at least one of mcp_endpoint, gql_endpoint, or cli_binary is required")
	}
	syncBin := strings.TrimSpace(cfg.SyncBinary)
	if syncBin == "" {
		syncBin = strings.TrimSpace(cfg.CLIBinary)
	}
	a := &Adapter{
		CLIBinary:       strings.TrimSpace(cfg.CLIBinary),
		WorkDir:         strings.TrimSpace(cfg.WorkDir),
		SyncBinary:      syncBin,
		SpannerInstance: cfg.SpannerInstance,
		SpannerDatabase: cfg.SpannerDatabase,
		SyncRunner:      cfg.SyncRunner,
	}
	if strings.TrimSpace(cfg.MCPEndpoint) != "" {
		a.mcp = &MCPClient{Endpoint: strings.TrimSpace(cfg.MCPEndpoint), HTTP: cfg.HTTP, Headers: cfg.Headers}
	}
	if strings.TrimSpace(cfg.GQLEndpoint) != "" {
		a.gql = &GQLClient{Endpoint: strings.TrimSpace(cfg.GQLEndpoint), HTTP: cfg.HTTP, Headers: cfg.Headers}
	}
	return a, nil
}

// Explore queries SpannerCG via `spannercg_explore` (MCP) or `spannercg explore` (native CLI) for symbols,
// call chains, blast radius, and verbatim code snippets.
func (a *Adapter) Explore(ctx context.Context, req ports.CodeGraphExploreRequest) (ports.CodeGraphExploreResult, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" && len(req.Symbols) == 0 && len(req.Files) == 0 {
		return ports.CodeGraphExploreResult{}, errors.New("spannercg explore: query, symbols, or files is required")
	}
	if a.mcp == nil {
		if a.CLIBinary != "" {
			return a.exploreCLI(ctx, req)
		}
		return ports.CodeGraphExploreResult{}, errors.New("spannercg: MCP endpoint or CLI binary is not configured")
	}
	args := map[string]any{}
	if query != "" {
		args["query"] = query
	}
	if req.Repo != "" {
		args["repo"] = req.Repo.String()
	}
	if len(req.Symbols) > 0 {
		args["symbols"] = req.Symbols
	}
	if len(req.Files) > 0 {
		args["files"] = req.Files
	}
	text, err := a.mcp.CallTool(ctx, "spannercg_explore", args)
	if err != nil {
		return ports.CodeGraphExploreResult{}, err
	}
	return boundExploreResult(text, req.MaxBytes), nil
}

// BlastRadius returns compiler-verified multi-hop callers, cross-repo dependents, and affected tests.
// Uses direct ISO GQL when configured, then native SpannerCG CLI (`impact` + `affected`), else `spannercg_explore`.
func (a *Adapter) BlastRadius(ctx context.Context, req ports.CodeGraphBlastRequest) (ports.CodeGraphBlastResult, error) {
	if a.gql != nil {
		return a.gql.blastRadius(ctx, req)
	}
	if a.CLIBinary != "" && a.mcp == nil {
		return a.blastRadiusCLI(ctx, req)
	}
	if a.mcp == nil {
		return ports.CodeGraphBlastResult{}, errors.New("spannercg: no endpoint or CLI binary is configured")
	}
	prompt := fmt.Sprintf("List all upstream callers, cross-repo dependents, and affected test files for changes in %s",
		strings.Join(req.ChangedFiles, ", "))
	exp, err := a.Explore(ctx, ports.CodeGraphExploreRequest{
		Repo:    req.Repo,
		Query:   prompt,
		Symbols: req.ChangedSymbols,
		Files:   req.ChangedFiles,
	})
	if err != nil {
		return ports.CodeGraphBlastResult{}, err
	}
	return parseExploreBlast(exp.Summary), nil
}

// parseExploreBlast extracts optional JSON blast-radius fields when an MCP server returns structured JSON,
// otherwise marks the result as SpannerCG-sourced.
func parseExploreBlast(summary string) ports.CodeGraphBlastResult {
	res := ports.CodeGraphBlastResult{CompilerVerified: true, Source: "spannercg"}
	var structured struct {
		Callers             []ports.CodeGraphCaller       `json:"callers"`
		CrossRepoDependents []ports.CodeGraphCrossRepoDep `json:"cross_repo_dependents"`
		AffectedTests       []string                      `json:"affected_tests"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(summary)), &structured) == nil {
		res.Callers = structured.Callers
		res.CrossRepoDependents = structured.CrossRepoDependents
		res.AffectedTests = structured.AffectedTests
	}
	return res
}

// ListRepos returns the repositories indexed in the shared SpannerCG instance.
func (a *Adapter) ListRepos(ctx context.Context) ([]string, error) {
	if a.mcp == nil {
		return nil, errors.New("spannercg: MCP endpoint is not configured")
	}
	text, err := a.mcp.CallTool(ctx, "spannercg_list_repos", map[string]any{})
	if err != nil {
		return nil, err
	}
	var asJSON []string
	if json.Unmarshal([]byte(strings.TrimSpace(text)), &asJSON) == nil {
		return asJSON, nil
	}
	var out []string
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "-"))
		if line != "" {
			out = append(out, line)
		}
	}
	return out, nil
}

// Ping verifies SpannerCG connectivity via MCP initialize, GQL probe, or `spannercg version`.
func (a *Adapter) Ping(ctx context.Context) error {
	if a.mcp != nil {
		return a.mcp.Initialize(ctx)
	}
	if a.gql != nil {
		var rows []gqlTestRow
		return a.gql.queryRows(ctx, BuildAffectedTestsGQL("_ping", []string{"_ping"}, 1), &rows)
	}
	if a.CLIBinary != "" {
		_, err := a.runCLI(ctx, []string{"version"})
		return err
	}
	return errors.New("spannercg: no endpoint or CLI binary configured")
}
