package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/inference"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/platform/clock"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/platform/config"
)

func runInference(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeInferenceUsage(stdout)
		return 0
	}
	switch args[0] {
	case "help", "-h", "--help":
		writeInferenceUsage(stdout)
		return 0
	case "detect":
		return runInferenceDetect(args[1:], stdout, stderr, nil)
	case "bench":
		return runInferenceBench(args[1:], stdout, stderr, nil)
	default:
		writeDiagnostic(stderr, fmt.Sprintf("heimdall inference: unknown subcommand %q\n", args[0]))
		writeInferenceUsage(stderr)
		return exitNotBuilt
	}
}

func writeInferenceUsage(w io.Writer) {
	_, _ = io.WriteString(w, `heimdall inference: detect and benchmark local or cluster LLM inference engines (vLLM, llama.cpp, Magnitude).

Usage:
  heimdall inference detect [-url URL] [-key-env VAR]
      Probe an endpoint (or default local ports 10100, 8000, 8080) and report detected engine,
      loaded models, KV-cache / slot status, and a ready-to-use heimdall.toml snippet.

  heimdall inference bench -url URL -model MODEL [-backend auto|vllm|llamacpp|magnitude] [-key-env VAR]
      Run a 2-turn synthetic coding-agent loop to measure Cold vs. Warm TTFT, prefix cache hit rate,
      decode tokens/sec, and tool-call schema validity.
`)
}

func runInferenceDetect(args []string, stdout, stderr io.Writer, hc *http.Client) int {
	fs := flag.NewFlagSet("inference detect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	endpoint := fs.String("url", "", "inference endpoint URL (empty probes local Magnitude :10100, vLLM :8000, llama.cpp :8080)")
	keyEnv := fs.String("key-env", "", "optional environment variable holding the bearer token")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	key := ""
	if *keyEnv != "" {
		key = config.Getenv(*keyEnv)
	}
	targets := []string{*endpoint}
	if strings.TrimSpace(*endpoint) == "" {
		targets = []string{"http://127.0.0.1:10100", "http://127.0.0.1:8000/v1", "http://127.0.0.1:8080/v1"}
	}
	found := 0
	for _, u := range targets {
		info, err := inference.Probe(context.Background(), hc, u, key)
		if err != nil {
			if strings.TrimSpace(*endpoint) != "" {
				writeDiagnostic(stderr, fmt.Sprintf("heimdall inference detect: %v\n", err))
				return 1
			}
			continue
		}
		found++
		printEngineInfo(stdout, info)
	}
	if found == 0 {
		writeDiagnostic(stderr, "heimdall inference detect: no local inference engine found on ports 10100 (Magnitude), 8000 (vLLM), or 8080 (llama.cpp)\n")
		return 1
	}
	return 0
}

func printEngineInfo(w io.Writer, info inference.EngineInfo) {
	_, _ = io.WriteString(w, "HEIMDALL · INFERENCE DETECT\n────────────────────────────────────────────────────\n")
	_, _ = fmt.Fprintf(w, "Backend:        %s\n", info.Backend)
	_, _ = fmt.Fprintf(w, "Base URL:       %s\n", info.BaseURL)
	_, _ = fmt.Fprintf(w, "Models:         %s\n", strings.Join(info.Models, ", "))
	if info.ContextWindow > 0 {
		_, _ = fmt.Fprintf(w, "Context Window: %d tokens\n", info.ContextWindow)
	}
	if info.TotalSlots > 0 {
		_, _ = fmt.Fprintf(w, "KV Slots:       %d free / %d total\n", info.FreeSlots, info.TotalSlots)
	}
	if info.Backend == inference.BackendVLLM {
		_, _ = fmt.Fprintf(w, "GPU KV Cache:   %.1f%% used, prefix cache hit %.1f%% (running=%d, waiting=%d)\n",
			info.GPUCacheUsage*100, info.PrefixCacheHitRate*100, info.RequestsRunning, info.RequestsWaiting)
	}
	_, _ = fmt.Fprintf(w, "\n# Add to heimdall.toml:\n[[model_providers]]\nname = \"%s\"\nbase_url = \"%s\"\nbackend = \"%s\"\nallow_private_http = true\n\n",
		info.Backend, info.BaseURL, info.Backend)
}

func runInferenceBench(args []string, stdout, stderr io.Writer, hc *http.Client) int {
	fs := flag.NewFlagSet("inference bench", flag.ContinueOnError)
	fs.SetOutput(stderr)
	endpoint := fs.String("url", "", "inference endpoint URL (required)")
	modelID := fs.String("model", "", "model id served by the endpoint (required)")
	backendRaw := fs.String("backend", "auto", "backend profile: auto, vllm, llamacpp, magnitude, openai")
	keyEnv := fs.String("key-env", "", "optional environment variable holding the bearer token")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*endpoint) == "" || strings.TrimSpace(*modelID) == "" {
		writeDiagnostic(stderr, "heimdall inference bench: -url and -model are required\n")
		return 2
	}
	backend, err := inference.ParseBackend(*backendRaw)
	if err != nil {
		writeDiagnostic(stderr, fmt.Sprintf("heimdall inference bench: %v\n", err))
		return 2
	}
	key := ""
	if *keyEnv != "" {
		key = config.Getenv(*keyEnv)
	}
	if backend == inference.BackendAuto {
		if info, perr := inference.Probe(context.Background(), hc, *endpoint, key); perr == nil {
			backend = info.Backend
		}
	}
	var secrets inference.Secrets
	keyName := ""
	if key != "" {
		secrets = heldKey{key: key}
		keyName = "cli"
	}
	client := &inference.Client{
		BaseURL: *endpoint,
		Backend: backend,
		Secrets: secrets,
		KeyName: keyName,
		HTTP:    hc,
		Clock:   clock.System{},
		Pool:    inference.NewSessionSlotPool(4, 4),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	rep, err := inference.RunBenchmark(ctx, client, *modelID, backend)
	if err != nil {
		writeDiagnostic(stderr, fmt.Sprintf("heimdall inference bench: %v\n", err))
		return 1
	}
	printBenchReport(stdout, rep)
	return 0
}

func printBenchReport(w io.Writer, rep inference.BenchReport) {
	_, _ = io.WriteString(w, "HEIMDALL · INFERENCE BENCH\n────────────────────────────────────────────────────\n")
	_, _ = fmt.Fprintf(w, "Backend:          %s\n", rep.Backend)
	_, _ = fmt.Fprintf(w, "Model:            %s\n", rep.Model)
	_, _ = fmt.Fprintf(w, "Cold TTFT:        %s\n", rep.ColdTTFT.Round(time.Millisecond))
	_, _ = fmt.Fprintf(w, "Warm TTFT:        %s (%.2fx speedup)\n", rep.WarmTTFT.Round(time.Millisecond), rep.TTFTCacheSpeedup)
	_, _ = fmt.Fprintf(w, "Warm Cache Hit:   %.1f%%\n", rep.WarmCacheHitRate*100)
	_, _ = fmt.Fprintf(w, "Decode Speed:     %.1f tok/s\n", rep.DecodeTokPerSec)
	_, _ = fmt.Fprintf(w, "Tool Call Valid:  %t\n", rep.ToolCallValid)
	if len(rep.Recommendations) > 0 {
		_, _ = io.WriteString(w, "\nRecommendations:\n")
		for _, rec := range rep.Recommendations {
			_, _ = fmt.Fprintf(w, "  - %s\n", rec)
		}
	}
}
