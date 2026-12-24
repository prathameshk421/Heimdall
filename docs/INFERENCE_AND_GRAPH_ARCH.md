# Heimdall: Enterprise Local Inference, Security Sandboxing & Google SpannerCG Architecture

Heimdall is an autonomous pull-request proof harness designed to run **100% self-hosted on enterprise GPU clusters or local workstations** with zero code leaving the boundary:

1. **Inference Engineering** (`internal/adapters/inference/`, `internal/app/agentloop/`): KV-cache-aware multi-turn execution tuned for **vLLM**, **llama.cpp**, and **Magnitude**.
2. **Zero-Trust Execution Sandboxing** (`internal/adapters/uidsandbox/`, `internal/adapters/rootlessrunner/`): Untrusted PR code executes in an isolated sandbox with `PrivateNetwork=yes`, `env -i`, and locked `/dev/shm` — it can **never** reach your private vLLM cluster, Cloud Spanner instance, or model credentials.
3. **Google SpannerCG Code Graph** (`internal/ports/codegraph.go`, `internal/adapters/spannercg/`): Compiler-verified multi-language, multi-repository call graphs via **Cloud Spanner Graph (ISO GQL)** or local **Spanner Omni**, fused with Heimdall's deterministic `RemovedStrings` contract detector.

---

## 1. Hexagonal Layering (Enforced by `cmd/archcheck`)

| Layer | Packages | Responsibility |
|---|---|---|
| **Domain** | `internal/domain/...` | Pure state machines, gate rules, proof verification, policy validation. Zero I/O, zero clocks. |
| **Ports** | `internal/ports/model.go`, `agentloop.go`, `codegraph.go` | Pure interfaces (`ModelChat`, `AgentLoop`, `CodeGraph`, `Sandbox`). |
| **App** | `internal/app/agentloop/`, `internal/app/action/`, `internal/app/reviewbrief/` | Prefix-stable agent loop, deterministic tool sorting, proof orchestration, SpannerCG blast-radius brief & `explore_code_graph` tool. |
| **Adapters** | `internal/adapters/inference/`, `internal/adapters/spannercg/`, `uidsandbox/`, `rootlessrunner/` | vLLM/llama.cpp/Magnitude streaming & backpressure, SpannerCG MCP + ISO GQL + SCIP sync, OS/container sandboxes. |
| **CLI & Server** | `cmd/heimdall/`, `cmd/heimdall-server/` | `heimdall inference detect | bench`, Action mode (`HEIMDALL_MODEL_BACKEND`, `HEIMDALL_SPANNERCG_ENDPOINT`), Server mode (`[[model_providers]]`, `[code_graph]`, boot self-check). |

---

## 2. Inference Engineering Deep Dive

### Cross-Seat & Cross-Turn Prefix Caching
Agentic code review loops resend the conversation prefix on every turn. Heimdall maximizes KV prefix cache hits across all three engines:
- **Deterministic tool ordering**: `agentloop.New` sorts `Tools` by name so tool JSON bytes never drift between turns or parallel reviewer seats.
- **Immutable static prefix**: `[System Prompt + Sorted Tool Schemas + SpannerCG Blast Radius + PR Diff]` sits at the front of `messages`. All parallel reviewer seats on a PR share the exact same prefix bytes.
- **Epoch-based compaction (`PrefixStable: true`)**: Rather than mutating old tool outputs on every turn (which invalidates KV caches from that token onward), compaction runs once at the context high-water mark down to a 60% low-water mark so turns between epochs remain 100% append-only.
- **Cluster sticky routing**: Every call sends `X-Heimdall-Prefix` (`repo@headSHA`), `X-Heimdall-Session` (`changeID`), and `prompt_cache_key`. `deploy/inference/vllm/k8s.yaml` hashes NGINX upstreams on those headers so every turn and seat for a PR lands on the same vLLM pod.

### Per-Engine Optimizations
- **vLLM**: `--enable-prefix-caching`, `--enable-chunked-prefill`, `--kv-cache-dtype fp8`, `--enable-auto-tool-choice`, guided JSON (`response_format`), Prometheus `/metrics` scraping (`gpu_cache_usage_perc`, `prefix_cache_hit_rate`, queue depth).
- **llama.cpp (`llama-server`)**: `cache_prompt: true`, `SessionSlotPool` LRU **`id_slot` pinning** per `SessionID`, `-fa on -ctk q8_0 -ctv q8_0 -np 4 --jinja --metrics`, native `timings` telemetry.
- **Magnitude**: Routes to `/inference/v1/chat/completions`, extended TTFT timeouts for GPU+RAM+NVMe SSD MoE layer streaming.

### Reliability & Backpressure
- **Adaptive KV-Cache Pressure Guard (`PressureGuard`)**: Polls vLLM `/metrics` or llama.cpp `/slots` (cached with TTL) and sheds load with typed `ModelErrorRateLimited` + `RetryAfter` when `gpu_cache_usage_perc >= 0.85`, waiting queue >= 16, or 0 free llama.cpp slots — letting `agentloop` back off with jitter instead of OOMing the GPU.
- **Repetition Loop Guard (`ErrRepetitionLoop`)**: Aborts streaming immediately if a quantized model repeats any 16–64 byte phrase 12 consecutive times.
- **Zero-Dollar Token-Capped Runs**: `ModelPrice{LocalFree: true}` enables `$0` self-hosted runs while preserving strict `InputTokenCap`, `OutputTokenCap`, `MaxTurns`, and `Deadline` bounds.

---

## 3. Security Sandboxing & Trust Boundary

```
┌──────────────────────────────┐        ┌────────────────────────────────────────┐
│   Heimdall Process (Trusted) │        │  Execution Sandbox (Untrusted PR Code) │
│  • Holds ModelKey (in RAM)   │  IPC   │  • uidsandbox / rootlessrunner         │
│  • Calls vLLM / llama.cpp    │◄──────►│  • PrivateNetwork=yes (ZERO egress)    │
│  • Calls SpannerCG / Spanner │  only  │  • env -i (ZERO secrets/endpoints)     │
│  • Masks secrets in outputs  │        │  • Read-only rootfs, locked /dev/shm   │
└──────────────────────────────┘        └────────────────────────────────────────┘
```

- Untrusted PR tests run inside `uidsandbox` (or `rootlessrunner`) with **no network access during execution** and **no access to inference or SpannerCG endpoints**.
- Third-party review comments and repository contents are wrapped in `<untrusted_claim>` / untrusted delimiters, and `maskJSONSecrets` strips raw/URL/JSON/base64 secret variants from all artifacts and transcripts.

---

## 4. Google SpannerCG Hybrid Code Graph

- **MCP + ISO GQL**: `spannercg_explore` powers `explore_code_graph` for 1-call semantic navigation; parameterized ISO GQL (`BuildBlastRadiusGQL`, `BuildAffectedTestsGQL`) computes compiler-verified multi-hop callers, cross-repo dependents, and polyglot affected tests (`Go`, `TS/JS`, `Python`, `Java`, `Rust`).
- **Hybrid Safety Net**: Merges SpannerCG's compiler-verified symbol graph with Heimdall's `RemovedStrings` detector (env vars, flags, routes, JSON keys) and degrades gracefully to the in-memory graph if SpannerCG is unreachable (reported via `/healthz` boot self-check).
- **Zero-GCP Local / Cluster Mode**: `deploy/spannercg/docker-compose.yaml` runs **Spanner Omni Developer Edition** + `spannercg` MCP sidecar; production orgs point the same config at **Google Cloud Spanner Enterprise**.
