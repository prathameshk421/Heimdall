# Heimdall Docs

Start with the section that fits what you're doing. Product site: **https://heimdall-sage.vercel.app**.

## Architecture & Core Infrastructure

| Doc | What's in it |
|---|---|
| [INFERENCE_AND_GRAPH_ARCH.md](INFERENCE_AND_GRAPH_ARCH.md) | **Start here for infra & inference.** Hexagonal design, KV-cache prefix stability, sticky vLLM routing, llama.cpp slot pinning, adaptive KV backpressure, zero-trust sandbox boundary, and Google SpannerCG hybrid code graph |
| [../deploy/inference/README.md](../deploy/inference/README.md) | Plug-and-play cluster & local inference (`vLLM` Docker/K8s, `llama.cpp` `--kv-unified`, `Magnitude`) + `heimdall inference detect | bench` |
| [../deploy/spannercg/README.md](../deploy/spannercg/README.md) | Google SpannerCG integration (local **Spanner Omni** Docker or **Cloud Spanner Enterprise**) |
| [TECH_SPEC.md](TECH_SPEC.md) | Full technical specification: event store, evidence tiers, merge gate, sandbox, chat commands |
| [HARNESS_DESIGN.md](HARNESS_DESIGN.md) | Reconciler, row model, task inputs, and tool contracts |

## Deploy & Operate

| Doc | What's in it |
|---|---|
| [../deploy/action/README.md](../deploy/action/README.md) | GitHub Action mode setup, self-hosted local inference & SpannerCG env vars, shadow vs. enforce |
| [SETUP.md](SETUP.md) | Team mode local development and self-hosted server setup |
| [CLI.md](CLI.md) | Every `heimdall` CLI command, chat command, and Make target |
| [RUNBOOK.md](RUNBOOK.md) | VM operations, tunnels, logs, hot deploy, recovery, known limits |
| [COMPANY_SETUP.md](COMPANY_SETUP.md) | Phase-by-phase enterprise rollout checklist |
| [MATTERMOST_ACCESS.md](MATTERMOST_ACCESS.md) | Exposing Mattermost via Cloudflare Tunnel or Tailscale |
| [TEAMS_SETUP.md](TEAMS_SETUP.md) | Microsoft Teams admin guide |
| [../deploy/agents/README.md](../deploy/agents/README.md) | Installing OpenCode agents and the Switch controller |
| [../deploy/cards/README.md](../deploy/cards/README.md) | Signed personal & team rule cards (DSSE + age) |
| [../deploy/RELEASES.md](../deploy/RELEASES.md) | Signed releases and deploy verification |

## Build & Verify

| Doc | What's in it |
|---|---|
| [../CONTRIBUTING.md](../CONTRIBUTING.md) | Setup, checks, architecture rules, PR checklist |
| [../SECURITY.md](../SECURITY.md) | Vulnerability reporting |
| [../AGENTS.md](../AGENTS.md) | Rules for coding agents (also symlinked as `CLAUDE.md`) |
| [CODING_STANDARDS.md](CODING_STANDARDS.md) | Go code standards, purity and dependency rules |
| [TEST_STRATEGY.md](TEST_STRATEGY.md) | Unit, race, component, contract, and live verification layers |
| [PROGRESS.md](PROGRESS.md) | Current status, live benchmark/chat evidence, and honest `not verified` items |
| [sota/BENCH.md](sota/BENCH.md) | Proof Bench cases and live accuracy/cost measurements |
| [product/design/ACTION_MODE_SPIKE.md](product/design/ACTION_MODE_SPIKE.md) | Sandbox hardening report (70/70 escape probes blocked) |
| [harness/](harness) | Guard hooks, lint config, and templates |

## Deep Design References

| Doc | What's in it |
|---|---|
| [AGENT_INTERACTION_ARCH.md](AGENT_INTERACTION_ARCH.md) | Facts/views architecture, seats, standing rooms, Switch integration |
| [REVIEW_ARCH.md](REVIEW_ARCH.md) | Multi-language review pipeline, SARIF checks, lenses, budgets |
| [TEST_AGENT_ARCH.md](TEST_AGENT_ARCH.md) | Red-first acceptance tests, mutation & UI test verification |
| [CONTEXT_CAPTURE_PLAN.md](CONTEXT_CAPTURE_PLAN.md), [KNOWLEDGE_TOPOLOGY.md](KNOWLEDGE_TOPOLOGY.md), [REVIEW_MOAT.md](REVIEW_MOAT.md) | Context capture, knowledge graph topology, and review memory |
| [BUILD_PLAN.md](BUILD_PLAN.md), [IMPLEMENTATION_PLAN.md](IMPLEMENTATION_PLAN.md), [MVP_SCENARIOS.md](MVP_SCENARIOS.md), [TRACKER.md](TRACKER.md) | Module ownership map, task acceptance criteria, and scenario board |

## Archive & History

Early drafts, hackathon demos, and decision logs kept for reference: [archive/hackathon/](archive/hackathon/), [BRAINSTORM_BACKLOG.md](BRAINSTORM_BACKLOG.md), [blog/BLOG_POST.md](blog/BLOG_POST.md).
