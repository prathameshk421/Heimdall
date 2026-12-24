package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

const (
	exploreCodeGraphName  = "explore_code_graph"
	maxGraphExploreBytes  = 12 << 10
	maxBlastBriefCallers  = 12
	maxBlastBriefCrossRep = 10
	maxBlastBriefTests    = 15
)

// exploreCodeGraphTool exposes Google SpannerCG (`spannercg_explore`) to the Action-mode proof reviewer so it can
// trace callers, callees, cross-repo dependents, and symbol definitions in one call instead of burning grep turns.
type exploreCodeGraphTool struct {
	cg   ports.CodeGraph
	repo ports.CodeGraphExploreRequest
}

func (t exploreCodeGraphTool) Spec() ports.ModelTool {
	return ports.ModelTool{
		Name: exploreCodeGraphName,
		Description: "Query the semantic code graph (Google SpannerCG) for exact symbol definitions, multi-hop call chains, " +
			"cross-repo dependents, and blast radius. Prefer this over repeated search calls when tracing callers or impact.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"query": {"type": "string", "description": "Natural-language or symbol question (e.g. 'callers of ApplyRefund and tests covering it')"},
				"symbols": {"type": "array", "items": {"type": "string"}, "description": "Optional symbol names to focus on"},
				"files": {"type": "array", "items": {"type": "string"}, "description": "Optional repository-relative file paths"}
			},
			"required": ["query"],
			"additionalProperties": false
		}`),
	}
}

func (t exploreCodeGraphTool) Run(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		Query   string   `json:"query"`
		Symbols []string `json:"symbols"`
		Files   []string `json:"files"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", fmt.Errorf("invalid explore_code_graph arguments: %w", err)
	}
	if strings.TrimSpace(in.Query) == "" {
		return "", errors.New("explore_code_graph: query is required")
	}
	res, err := t.cg.Explore(ctx, ports.CodeGraphExploreRequest{
		Repo:     t.repo.Repo,
		Query:    in.Query,
		Symbols:  in.Symbols,
		Files:    in.Files,
		MaxBytes: maxGraphExploreBytes,
	})
	if err != nil {
		return "", fmt.Errorf("explore_code_graph: %w", err)
	}
	return res.Summary, nil
}

// formatBlastRadius queries SpannerCG for compiler-verified callers, cross-repo dependents, and affected tests,
// returning a compact section to place in the immutable initial prompt prefix. Errors are non-fatal (returns "").
func formatBlastRadius(ctx context.Context, cg ports.CodeGraph, in ProofIn) string {
	if cg == nil || len(in.Files) == 0 {
		return ""
	}
	files := make([]string, 0, min(len(in.Files), maxPromptFiles))
	for i, f := range in.Files {
		if i >= maxPromptFiles {
			break
		}
		files = append(files, f.Path)
	}
	blast, err := cg.BlastRadius(ctx, ports.CodeGraphBlastRequest{
		Repo:         in.Repo,
		BaseSHA:      in.Base,
		HeadSHA:      in.Head,
		ChangedFiles: files,
		MaxHops:      2,
	})
	if err != nil || (len(blast.Callers) == 0 && len(blast.CrossRepoDependents) == 0 && len(blast.AffectedTests) == 0) {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nCode graph blast radius (SpannerCG")
	if blast.CompilerVerified {
		b.WriteString(", compiler-verified")
	}
	b.WriteString("):")
	appendBlastCallers(&b, blast.Callers)
	appendBlastCrossRepo(&b, blast.CrossRepoDependents)
	appendBlastTests(&b, blast.AffectedTests)
	return b.String()
}

func appendBlastCallers(b *strings.Builder, callers []ports.CodeGraphCaller) {
	if len(callers) == 0 {
		return
	}
	b.WriteString("\nUpstream callers:")
	for i, c := range callers {
		if i >= maxBlastBriefCallers {
			fmt.Fprintf(b, "\n  - [%d more callers]", len(callers)-i)
			break
		}
		fmt.Fprintf(b, "\n  - %s (%s) called by %s at %s:%d", c.Symbol, c.EdgeKind, c.Encloser, c.File, c.Line)
	}
}

func appendBlastCrossRepo(b *strings.Builder, deps []ports.CodeGraphCrossRepoDep) {
	if len(deps) == 0 {
		return
	}
	b.WriteString("\nCross-repository dependents (HIGH RISK):")
	for i, d := range deps {
		if i >= maxBlastBriefCrossRep {
			fmt.Fprintf(b, "\n  - [%d more cross-repo dependents]", len(deps)-i)
			break
		}
		fmt.Fprintf(b, "\n  - %s: %s (%s:%d, %s)", d.Repo, d.Symbol, d.File, d.Line, d.EdgeKind)
	}
}

func appendBlastTests(b *strings.Builder, tests []string) {
	if len(tests) == 0 {
		return
	}
	b.WriteString("\nAffected tests:")
	for i, tf := range tests {
		if i >= maxBlastBriefTests {
			fmt.Fprintf(b, "\n  - [%d more affected tests]", len(tests)-i)
			break
		}
		fmt.Fprintf(b, "\n  - %s", tf)
	}
}
