<p align="center">
  <a href="https://heimdall-sage.vercel.app">
    <img src="docs/assets/hero.png" alt="Heimdall: self-hosted inference, zero-trust sandboxing, and Google SpannerCG for proof-gated PR review." width="100%">
  </a>
</p>

<h3 align="center">Self-hosted AI inference, zero-trust execution sandboxing, and Google SpannerCG code graphs for proof-gated pull request review.</h3>

<p align="center">
  Run on your own GPU cluster or workstation (<b>vLLM</b>, <b>llama.cpp</b>, <b>Magnitude</b>) with zero code leaving your boundary.<br>
  Every AI finding must earn a failing test inside an isolated sandbox before it can block a merge.
</p>

<p align="center">
  <a href="https://github.com/prathameshk421/Heimdall/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/prathameshk421/Heimdall/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/License-MIT-blue.svg"></a>
  <a href="go.mod"><img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white"></a>
  <a href="docs/INFERENCE_AND_GRAPH_ARCH.md"><img alt="Inference" src="https://img.shields.io/badge/Inference-vLLM%20%7C%20llama.cpp%20%7C%20Magnitude-111827"></a>
  <a href="deploy/spannercg/README.md"><img alt="Code Graph" src="https://img.shields.io/badge/Code%20Graph-Google%20SpannerCG-4285F4"></a>
  <a href="https://heimdall-sage.vercel.app"><img alt="Website" src="https://img.shields.io/badge/website-heimdall--sage.vercel.app-5b5fc7"></a>
</p>

<p align="center">
  <a href="#inference-engineering"><b>Local & Cluster Inference</b></a> ·
  <a href="#google-spannercg-code-graph"><b>Google SpannerCG</b></a> ·
  <a href="#zero-trust-security-sandboxing"><b>Security Sandbox</b></a> ·
  <a href="#quickstart"><b>Quickstart</b></a> ·
  <a href="#verified-results"><b>Results</b></a> ·
  <a href="docs/README.md"><b>Docs</b></a>
</p>

---

## Why Heimdall

Coding agents generate pull requests faster than teams can review them, while cloud review bots drown developers in unproven comments (on 30 merged PRs of `pingdotgg/t3code`, **70% of Bugbot comments were dismissed**). Enterprises also cannot ship proprietary source code to third-party SaaS reviewers or run untrusted PR code on privileged CI runners.

**Heimdall** is a single-binary Go infrastructure harness that solves all three:

1. **Pure Local & Cluster Inference Engineering** — First-class **vLLM**, **llama.cpp**, and **Magnitude** adapters with KV-cache prefix stability, sticky replica routing, per-session slot pinning, adaptive KV-cache backpressure, SSE streaming, and repetition-loop guards.
2. **Google SpannerCG Semantic Code Graph** — Compiler-verified multi-language, multi-repository call graphs via **Cloud Spanner Enterprise** or local **Spanner Omni** (zero GCP account required), fused with Heimdall's deterministic contract-string detector.
3. **Zero-Trust Execution Sandboxing & Deterministic Gate** — Every suspected bug is turned into an executable repro test that runs inside a no-egress sandbox (`70/70` escape probes blocked). Only findings proven by a test that fails twice on the PR and passes on the fix can block a merge — decided by plain Go rules and a human approval on the exact commit.

---

## Architecture

```mermaid
flowchart LR
  subgraph Trusted["Heimdall Control Plane (Go, Hexagonal Architecture)"]
    LOOP["Prefix-Stable Agent Loop<br/>Sorted Tools · Epoch Compaction"]
    INF["Inference Adapter<br/>vLLM · llama.cpp · Magnitude<br/>Slot Pool · KV Backpressure · SSE"]
    CG["Google SpannerCG Adapter<br/>MCP · ISO GQL · Native CLI · SCIP Sync<br/>+ Hybrid RemovedStrings Fallback"]
    GATE["Deterministic Merge Gate<br/>Plain Go Rules · Human Head Approval"]
  end

  subgraph Sandbox["Zero-Trust Execution Sandbox (Untrusted PR Code)"]
    SBX["uidsandbox / Rootless Podman<br/>PrivateNetwork=yes · env -i<br/>Read-only Rootfs · Locked /dev/shm"]
  end

  subgraph Enterprise["Enterprise Surfaces"]
    GH["GitHub Actions / App"]
    CHAT["Discord · Telegram · Mattermost · Teams"]
    JIRA["Jira · PostgreSQL · DSSE Rule Cards"]
  end

  GH --> LOOP
  CG -->|Blast Radius + explore_code_graph| LOOP
  LOOP -->|X-Heimdall-Prefix / id_slot| INF
  LOOP -->|Repro Test Overlay| SBX
  SBX -->|Fail x2 on Head, Pass on Fix| GATE
  GATE --> GH
  GATE --> CHAT
  JIRA --> GATE
```

Strict hexagonal boundaries (`domain` → `ports` → `app` → `adapters` → `transport`) are enforced on every commit by [`cmd/archcheck`](cmd/archcheck) (125 packages, zero layer leaks). Deep dive: [`docs/INFERENCE_AND_GRAPH_ARCH.md`](docs/INFERENCE_AND_GRAPH_ARCH.md).

---

## Inference Engineering

Multi-turn coding agents resend the full prompt prefix on every tool step. Naive OpenAI wrappers bust KV caches on every turn and saturate GPUs. Heimdall treats local and cluster inference as a first-class systems problem:

| Engine | Target Hardware | Optimizations Built Into Heimdall |
|---|---|---|
| **vLLM** | Multi-GPU clusters / Kubernetes (`H100`, `A100`, `L40S`) | Automatic Prefix Caching (`--enable-prefix-caching`), FP8 KV cache (`--kv-cache-dtype fp8`), chunked prefill, sticky replica routing via `X-Heimdall-Prefix` & `X-Heimdall-Session` headers ([`deploy/inference/vllm/k8s.yaml`](deploy/inference/vllm/k8s.yaml)), guided JSON schemas, live Prometheus `/metrics` KV-cache scraping. |
| **llama.cpp** (`llama-server`) | Single GPU, CPU+GPU, Linux/Mac workstations | `cache_prompt: true`, `SessionSlotPool` LRU **`id_slot` pinning** per agent session, `--kv-unified` cross-slot prefix sharing, Flash Attention (`-fa on`), quantized Q8_0 KV cache, native `timings` telemetry ([`deploy/inference/llamacpp/docker-compose.yaml`](deploy/inference/llamacpp/docker-compose.yaml)). |
| **Magnitude** (`magnitude serve`) | Single nodes streaming huge MoE models across GPU + RAM + NVMe SSD | Auto-routes to `/inference/v1/chat/completions` (`:10100`), hardware-tuned kernel awareness, SSD-streaming TTFT timeout budgets ([`deploy/inference/magnitude/README.md`](deploy/inference/magnitude/README.md)). |

**Core runtime guarantees (`internal/adapters/inference/`, `internal/app/agentloop/`):**
- **Cross-seat & cross-turn prefix caching**: Deterministic tool-schema sorting + immutable static prefix (`System + Tools + SpannerCG Blast Radius + PR Diff`) + epoch-based compaction to a 60% low-water mark (`PrefixStable: true`) so turns between compactions are 100% append-only.
- **Adaptive KV-cache backpressure (`PressureGuard`)**: Polls vLLM `/metrics` (`gpu_cache_usage_perc >= 0.85`, waiting queue `>= 16`) or llama.cpp `/slots` (`0` free slots) with TTL caching and sheds load with typed `ModelErrorRateLimited` + `RetryAfter` so the loop backs off with jitter instead of OOMing the node.
- **SSE streaming + repetition-loop abort**: Measures exact TTFT and decode tok/s; aborts immediately (`ErrRepetitionLoop`) if a quantized model enters a repeating token loop.
- **Zero-dollar token-capped mode**: `ModelPrice{LocalFree: true}` runs self-hosted clusters at `$0` while strictly enforcing `InputTokenCap`, `OutputTokenCap`, `MaxTurns`, and `Deadline`.
- **Built-in CLI diagnostics**: `heimdall inference detect` auto-discovers your engine and prints the `heimdall.toml` snippet; `heimdall inference bench` measures Cold vs. Warm TTFT, cache hit %, decode tok/s, and tool-call schema validity.

---

## Google SpannerCG Code Graph

Heimdall integrates [Google Cloud SpannerCG](https://github.com/cloudspannerecosystem/spannercg) (`internal/ports/codegraph.go`, `internal/adapters/spannercg/`) across Action mode and Server mode:

- **Three native transports**: JSON-RPC 2.0 MCP (`spannercg_explore`, `spannercg_list_repos`), parameterized **ISO GQL** (`BuildBlastRadiusGQL`, `BuildAffectedTestsGQL` for Go, TypeScript, Python, Java, Rust), and direct **`@google-cloud/spannercg` CLI** execution (`explore`, `impact`, `affected`, `sync --scip`) with zero shell interpolation.
- **Static-prefix blast radius**: Before turn 1, Heimdall injects compiler-verified upstream callers, **cross-repository dependents**, and affected tests into the immutable prompt prefix — cached across all parallel reviewer seats by vLLM/llama.cpp.
- **1-call agent navigation (`explore_code_graph`)**: Proof reviewers query the graph directly instead of burning 10–15 grep/read turns, cutting tokens and latency dramatically.
- **Hybrid safety net**: Runs in parallel with Heimdall's deterministic `RemovedStrings` detector (catching deleted env vars, CLI flags, HTTP routes, and JSON keys that symbol graphs miss) and degrades cleanly to the in-memory graph on outage (probed at boot via `/healthz`).
- **Zero-GCP local/cluster or Enterprise cloud**: Run locally with **Spanner Omni Developer Edition** ([`deploy/spannercg/docker-compose.yaml`](deploy/spannercg/docker-compose.yaml), port `15000`) or point the same config at **Google Cloud Spanner Enterprise**.

---

## Zero-Trust Security Sandboxing

Untrusted PR code never touches your inference cluster, Spanner graph, or credentials:

- **70/70 escape probes blocked** (34 network egress + 36 execution probes) on GitHub-hosted Ubuntu runners ([spike report](docs/product/design/ACTION_MODE_SPIKE.md)).
- **Complete execution isolation**: `uidsandbox` (Action mode) and `rootlessrunner` (Server mode rootless Podman/Docker over Unix socket) enforce `PrivateNetwork=yes`, `env -i`, read-only rootfs, locked `/dev/shm`, dropped capabilities, and CPU/memory/PID cgroups.
- **Prompt-injection & secret hygiene**: External review bot comments are isolated inside `<untrusted_claim>` delimiters; `maskJSONSecrets` strips raw, URL-encoded, JSON-escaped, and base64 secret variants from every proof artifact and transcript; policy is always read from the merge base (`TECH_SPEC` invariant 5).
- **Deterministic merge gate**: Plain Go rules decide the merge. Models supply evidence (E1 failing test, E2 deterministic tool SARIF, E3 signed team memory); model reasoning alone (E4) can never block a merge.

---

## Quickstart

### 1. Build Heimdall (Linux, macOS, Windows)
```bash
git clone https://github.com/prathameshk421/Heimdall.git && cd Heimdall
CGO_ENABLED=0 go build -o heimdall ./cmd/heimdall
```

### 2. Plug-and-Play Local / Cluster Inference + SpannerCG
```bash
# Start vLLM (GPU) or llama.cpp (--kv-unified + Q8 KV cache) + Spanner Omni:
docker compose -f deploy/inference/vllm/docker-compose.yaml up -d
docker compose -f deploy/spannercg/docker-compose.yaml up -d

# Auto-detect your engine & benchmark Cold vs. Warm KV cache + tool calls:
./heimdall inference detect
./heimdall inference bench -url http://127.0.0.1:8000/v1 -model Qwen/Qwen2.5-Coder-32B-Instruct
```

### 3. GitHub Action Mode (Zero Server Required)
```bash
# Preview the setup plan (read-only):
./heimdall action init -repo OWNER/REPO -dir PATH/TO/CHECKOUT

# Apply secrets, pinned workflows, and shadow-mode heimdall.yaml:
./heimdall action init -repo OWNER/REPO -dir PATH/TO/CHECKOUT -apply -model-key-stdin < KEY_FILE
```
To run Action mode on a self-hosted GPU runner with local inference and SpannerCG, set `HEIMDALL_MODEL_BACKEND=vllm|llamacpp|magnitude`, `HEIMDALL_MODEL_LOCAL_FREE=true`, and `HEIMDALL_SPANNERCG_ENDPOINT` (or `HEIMDALL_SPANNERCG_MCP_CMD=spannercg`). Full guide: [`deploy/action/README.md`](deploy/action/README.md).

### 4. Enterprise Team Mode (Self-Hosted Server)
Full server loop with PostgreSQL (hash-chained events + River job queue), Jira red-first acceptance tests, Discord / Telegram / Mattermost / Teams chat commands (via [Switch](https://github.com/sandbox-quantum/switch)), GitHub-verified chat account linking (`/heimdall link`), and DSSE-signed Rule Cards:
- Config template: [`deploy/heimdall.example.toml`](deploy/heimdall.example.toml)
- Setup & operations: [`docs/SETUP.md`](docs/SETUP.md) · [`docs/RUNBOOK.md`](docs/RUNBOOK.md) · [`docs/COMPANY_SETUP.md`](docs/COMPANY_SETUP.md)

### Agent Setup Skill
```bash
./heimdall skill install
```
Installs [`skills/heimdall-setup/SKILL.md`](skills/heimdall-setup/SKILL.md) for Claude Code or other coding agents.

---

## Verified Results

Every claim below is backed by recorded runs (honest `not verified` boundaries in [`docs/PROGRESS.md`](docs/PROGRESS.md)):

| Metric / Verification | Observed Result | Source |
|---|---|---|
| Live `llama.cpp` KV prefix caching (`heimdall-vm`, Qwen2.5-Coder-3B Q4_K_M) | **Cold TTFT `53.2s` → Warm TTFT `4.98s` (`10.69x` speedup), `92.0%` cache hit** via `id_slot` pinning | [PROGRESS.md](docs/PROGRESS.md) |
| Live Google SpannerCG (`heimdall-fixture-pay`) | **16 files, 90 symbols, 147 edges indexed in `390ms`**; exact multi-hop `explore` / `impact` / `callers` | [PROGRESS.md](docs/PROGRESS.md) |
| Sandbox escape probes (`uidsandbox`) | **70 / 70 blocked** (34 network egress, 36 execution) | [ACTION_MODE_SPIKE.md](docs/product/design/ACTION_MODE_SPIKE.md) |
| False blocks on clean changes (Proof Bench) | **0** across all live runs (28 validated Go/TS/Rust cases) | [BENCH.md](docs/sota/BENCH.md) |
| Prompt injection planted in a PR | **0** bypassed the gate | [BENCH.md](docs/sota/BENCH.md) |
| Live enterprise chat E2E (Telegram + GitHub + Discord) | D194 GitHub-verified account linking, `heimdall status` & `heimdall help` live on Telegram & Discord | [PROGRESS.md](docs/PROGRESS.md) |
| Automated quality & security gates (`make fast`) | **5,200+ tests**, `golangci-lint` (0 issues), `archcheck` (125 packages), `actionlint`, `zizmor`, `govulncheck`, `gitleaks` | [Makefile](Makefile) |

---

## Repository Layout

| Path | What It Owns |
|---|---|
| [`cmd/heimdall`](cmd/heimdall) | CLI: `inference detect\|bench`, `action init\|trigger\|proof\|gate\|digest`, `admin`, `connect`, `doctor`, `cards`, `skill` |
| [`cmd/heimdall-server`](cmd/heimdall-server), [`cmd/heimdall-runner`](cmd/heimdall-runner) | Team-mode event-sourced server and rootless sandbox runner |
| [`cmd/heimdall-bench`](cmd/heimdall-bench) | Proof Bench harness |
| [`internal/adapters/inference`](internal/adapters/inference) | vLLM / llama.cpp / Magnitude client, SSE streamer, repetition guard, `SessionSlotPool`, `PressureGuard`, `Probe`, `RunBenchmark` |
| [`internal/adapters/spannercg`](internal/adapters/spannercg) | Google SpannerCG MCP client, ISO GQL query builders, native CLI runner, SCIP incremental sync |
| [`internal/adapters/uidsandbox`](internal/adapters/uidsandbox), [`internal/adapters/rootlessrunner`](internal/adapters/rootlessrunner) | Zero-egress OS & rootless container execution sandboxes |
| [`internal/domain`](internal/domain) | Pure state machines, gate rules, evidence tiers, policy & profile validators (zero I/O) |
| [`internal/app`](internal/app), [`internal/ports`](internal/ports), [`internal/transport`](internal/transport) | Prefix-stable `agentloop`, Action proof use cases, `reviewbrief`, MCP server, OIDC board auth |
| [`deploy/inference`](deploy/inference), [`deploy/spannercg`](deploy/spannercg), [`deploy/action`](deploy/action) | Plug-and-play Docker Compose, sticky-session K8s Ingress, Spanner Omni, and pinned GitHub Actions workflows |
| [`docs/`](docs/README.md) | Architecture specs, operator runbooks, benchmarks, and progress ledger |

---

## Contributing & Security

- Contributing guide, code standards, and PR checklist: [`CONTRIBUTING.md`](CONTRIBUTING.md)
- Security policy & responsible disclosure: [`SECURITY.md`](SECURITY.md)
- Code of Conduct: [`CODE_OF_CONDUCT.md`](CODE_OF_CONDUCT.md)
- License: [MIT](LICENSE)

<p align="center">
  <img src="docs/assets/logo.png" alt="" width="46"><br>
  <b>Own your inference. Sandbox untrusted code. Ship only proven reviews.</b>
</p>
