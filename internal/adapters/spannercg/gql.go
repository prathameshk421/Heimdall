package spannercg

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

const defaultGQLTimeout = 20 * time.Second

// GQLQuery is a parameterized ISO GQL query targeting Cloud Spanner Graph / Spanner Omni.
type GQLQuery struct {
	GraphName string         `json:"graph"`
	Query     string         `json:"query"`
	Params    map[string]any `json:"params"`
}

// BuildBlastRadiusGQL constructs a parameterized ISO GQL query that finds multi-hop callers and cross-repo
// dependents of changed symbols in Cloud Spanner Graph (CodeGraph schema).
func BuildBlastRadiusGQL(repo string, symbols []string, maxHops int) GQLQuery {
	if maxHops <= 0 || maxHops > 4 {
		maxHops = 2
	}
	query := fmt.Sprintf(`GRAPH CodeGraph
MATCH (caller:Symbol)-[e:CALLS|REFERENCES|EXTENDS|INSTANTIATES]->{1,%d}(target:Symbol)
WHERE target.repo = @repo AND target.name IN UNNEST(@symbols)
RETURN
  target.name AS target_symbol,
  caller.repo AS caller_repo,
  caller.file_path AS caller_file,
  caller.start_line AS caller_line,
  caller.name AS caller_name,
  LABELS(e)[0] AS edge_kind
LIMIT 100`, maxHops)
	return GQLQuery{
		GraphName: "CodeGraph",
		Query:     query,
		Params: map[string]any{
			"repo":    repo,
			"symbols": symbols,
		},
	}
}

// BuildAffectedTestsGQL constructs a parameterized ISO GQL query that discovers test files across any language
// (Go *_test.go, TS/JS *.test.*/*.spec.*, Python test_*.py/*_test.py, Java *Test.java, Rust tests/*) reachable via
// reverse CALLS/REFERENCES/IMPORTS edges from changed files or symbols.
func BuildAffectedTestsGQL(repo string, files []string, maxHops int) GQLQuery {
	if maxHops <= 0 || maxHops > 4 {
		maxHops = 3
	}
	query := fmt.Sprintf(`GRAPH CodeGraph
MATCH (test_sym:Symbol)-[:CALLS|REFERENCES|IMPORTS]->{1,%d}(target:Symbol)
WHERE target.repo = @repo
  AND target.file_path IN UNNEST(@files)
  AND test_sym.repo = @repo
  AND (
    ENDS_WITH(test_sym.file_path, '_test.go')
    OR REGEXP_CONTAINS(test_sym.file_path, r'(\.test\.|\.spec\.|_test\.py$|Test\.java$|/tests?/)')
  )
RETURN DISTINCT test_sym.file_path AS test_file
ORDER BY test_file
LIMIT 100`, maxHops)
	return GQLQuery{
		GraphName: "CodeGraph",
		Query:     query,
		Params: map[string]any{
			"repo":  repo,
			"files": files,
		},
	}
}

// GQLClient executes parameterized ISO GQL queries against a SpannerCG / Spanner Omni HTTP query gateway.
type GQLClient struct {
	Endpoint string
	HTTP     *http.Client
	Headers  map[string]string
}

type gqlBlastRow struct {
	TargetSymbol string `json:"target_symbol"`
	CallerRepo   string `json:"caller_repo"`
	CallerFile   string `json:"caller_file"`
	CallerLine   int    `json:"caller_line"`
	CallerName   string `json:"caller_name"`
	EdgeKind     string `json:"edge_kind"`
}

type gqlTestRow struct {
	TestFile string `json:"test_file"`
}

func (c *GQLClient) queryRows(parent context.Context, q GQLQuery, dest any) error {
	ctx, cancel := context.WithTimeout(parent, defaultGQLTimeout)
	defer cancel()
	body, err := json.Marshal(q)
	if err != nil {
		return fmt.Errorf("encode GQL query: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build GQL request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: defaultGQLTimeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("execute SpannerCG GQL query: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPResponseBody))
	if err != nil {
		return fmt.Errorf("read GQL response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("SpannerCG GQL HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var env struct {
		Rows json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("decode GQL envelope: %w", err)
	}
	if len(env.Rows) == 0 {
		return nil
	}
	return json.Unmarshal(env.Rows, dest)
}

func (c *GQLClient) blastRadius(ctx context.Context, req ports.CodeGraphBlastRequest) (ports.CodeGraphBlastResult, error) {
	res := ports.CodeGraphBlastResult{CompilerVerified: true, Source: "spannercg"}
	repo := req.Repo.String()
	if len(req.ChangedSymbols) > 0 {
		var rows []gqlBlastRow
		if err := c.queryRows(ctx, BuildBlastRadiusGQL(repo, req.ChangedSymbols, req.MaxHops), &rows); err != nil {
			return res, err
		}
		for _, row := range rows {
			if row.CallerRepo != "" && row.CallerRepo != repo {
				res.CrossRepoDependents = append(res.CrossRepoDependents, ports.CodeGraphCrossRepoDep{
					Repo: row.CallerRepo, Symbol: row.CallerName, File: row.CallerFile, Line: row.CallerLine, EdgeKind: row.EdgeKind,
				})
				continue
			}
			res.Callers = append(res.Callers, ports.CodeGraphCaller{
				Symbol: row.TargetSymbol, File: row.CallerFile, Line: row.CallerLine, Encloser: row.CallerName, EdgeKind: row.EdgeKind, Hops: 1,
			})
		}
	}
	if len(req.ChangedFiles) > 0 {
		var testRows []gqlTestRow
		if err := c.queryRows(ctx, BuildAffectedTestsGQL(repo, req.ChangedFiles, req.MaxHops), &testRows); err != nil {
			return res, err
		}
		for _, r := range testRows {
			if r.TestFile != "" && !slices.Contains(res.AffectedTests, r.TestFile) {
				res.AffectedTests = append(res.AffectedTests, r.TestFile)
			}
		}
		slices.Sort(res.AffectedTests)
	}
	return res, nil
}
