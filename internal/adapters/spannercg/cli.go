package spannercg

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

const defaultCLITimeout = 30 * time.Second

func (a *Adapter) runCLI(parent context.Context, args []string) (string, error) {
	runner := a.SyncRunner
	if runner == nil {
		runner = execSyncRunner
	}
	ctx, cancel := context.WithTimeout(parent, defaultCLITimeout)
	defer cancel()
	out, err := runner(ctx, a.CLIBinary, args, a.WorkDir)
	text := strings.TrimSpace(string(out))
	if err != nil {
		if len(text) > 512 {
			text = text[:512] + "..."
		}
		return "", fmt.Errorf("spannercg %s: %w: %s", strings.Join(args, " "), err, text)
	}
	return text, nil
}

func (a *Adapter) exploreCLI(ctx context.Context, req ports.CodeGraphExploreRequest) (ports.CodeGraphExploreResult, error) {
	query := strings.TrimSpace(req.Query)
	if query == "" && len(req.Symbols) > 0 {
		query = strings.Join(req.Symbols, " ")
	}
	if query == "" && len(req.Files) > 0 {
		query = strings.Join(req.Files, " ")
	}
	text, err := a.runCLI(ctx, []string{"explore", "--no-color", query})
	if err != nil {
		return ports.CodeGraphExploreResult{}, err
	}
	return boundExploreResult(text, req.MaxBytes), nil
}

func (a *Adapter) blastRadiusCLI(ctx context.Context, req ports.CodeGraphBlastRequest) (ports.CodeGraphBlastResult, error) {
	res := ports.CodeGraphBlastResult{CompilerVerified: true, Source: "spannercg"}
	for _, sym := range req.ChangedSymbols {
		sym = strings.TrimSpace(sym)
		if sym == "" {
			continue
		}
		out, err := a.runCLI(ctx, []string{"impact", "--no-color", sym})
		if err != nil {
			continue
		}
		res.Callers = append(res.Callers, parseImpactOutput(sym, out)...)
	}
	if len(req.ChangedFiles) > 0 {
		args := append([]string{"affected", "--no-color"}, req.ChangedFiles...)
		if out, err := a.runCLI(ctx, args); err == nil {
			for _, tf := range parseAffectedOutput(out) {
				if !slices.Contains(res.AffectedTests, tf) {
					res.AffectedTests = append(res.AffectedTests, tf)
				}
			}
		}
	}
	// Also extract test files referenced directly in impact callers (SpannerCG includes test functions in `impact`).
	for _, c := range res.Callers {
		if looksLikeTestFile(c.File) && !slices.Contains(res.AffectedTests, c.File) {
			res.AffectedTests = append(res.AffectedTests, c.File)
		}
	}
	slices.Sort(res.AffectedTests)
	return res, nil
}

// parseImpactOutput parses the real output of `spannercg impact <symbol>`, which groups affected symbols by file:
//
//	internal/api/payments.go
//	  function    createPayment:27
func parseImpactOutput(targetSymbol, out string) []ports.CodeGraphCaller {
	var callers []ports.CodeGraphCaller
	currentFile := ""
	for line := range strings.Lines(out) {
		raw := strings.TrimRight(line, "\r\n")
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "Impact of changing") || strings.HasPrefix(trimmed, "ℹ") {
			continue
		}
		if !strings.HasPrefix(raw, " ") && !strings.HasPrefix(raw, "\t") {
			currentFile = trimmed
			continue
		}
		if currentFile == "" {
			continue
		}
		if c, ok := parseImpactSymbolLine(targetSymbol, currentFile, trimmed); ok {
			callers = append(callers, c)
		}
	}
	return callers
}

func parseImpactSymbolLine(targetSymbol, file, trimmed string) (ports.CodeGraphCaller, bool) {
	fields := strings.Fields(trimmed)
	if len(fields) < 2 {
		return ports.CodeGraphCaller{}, false
	}
	nameAndLine := fields[len(fields)-1]
	name, lineStr, hasLine := strings.Cut(nameAndLine, ":")
	lineNum := 0
	if hasLine {
		if n, err := strconv.Atoi(lineStr); err == nil {
			lineNum = n
		}
	}
	if name == targetSymbol && lineNum > 0 {
		// Skip the target symbol's own definition line in the impact list.
		return ports.CodeGraphCaller{}, false
	}
	return ports.CodeGraphCaller{
		Symbol:   targetSymbol,
		File:     file,
		Line:     lineNum,
		Encloser: name,
		EdgeKind: "IMPACTS",
		Hops:     1,
	}, true
}

func parseAffectedOutput(out string) []string {
	var tests []string
	for line := range strings.Lines(out) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "ℹ") || strings.HasPrefix(trimmed, "Affected") {
			continue
		}
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))
		if looksLikeTestFile(trimmed) && !slices.Contains(tests, trimmed) {
			tests = append(tests, trimmed)
		}
	}
	return tests
}

func looksLikeTestFile(p string) bool {
	low := strings.ToLower(p)
	for _, pat := range []string{"_test.go", ".test.", ".spec.", "_test.py", "test.java", "/tests/", "/test/"} {
		if strings.Contains(low, pat) {
			return true
		}
	}
	return false
}

func boundExploreResult(text string, maxBytes int) ports.CodeGraphExploreResult {
	limit := maxBytes
	if limit <= 0 {
		limit = defaultExploreMaxBytes
	}
	truncated := false
	if len(text) > limit {
		text = text[:limit] + "\n...[truncated by Heimdall max_bytes]"
		truncated = true
	}
	return ports.CodeGraphExploreResult{
		Summary:   text,
		Source:    "spannercg",
		Truncated: truncated,
	}
}
