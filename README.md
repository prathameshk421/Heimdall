<p align="center">
  <a href="https://heimdall-sage.vercel.app">
    <img src="docs/assets/hero.png" alt="Heimdall: proof before review. A proven finding blocks the merge. Unproven ones are counted." width="100%">
  </a>
</p>

<h3 align="center">CI/CD that just works. On a 1 GiB VM — or your own GPU cluster.</h3>

<p align="center">
  AI agents write and improve your tests, review every pull request, and catch real bugs before they merge.<br>
  A finding blocks only when a test proves it in a sealed sandbox. A person approves the exact commit.
</p>

<p align="center">
  <a href="https://github.com/prathameshk421/Heimdall/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/prathameshk421/Heimdall/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/License-MIT-blue.svg"></a>
  <a href="go.mod"><img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white"></a>
  <a href="#platforms"><img alt="Linux, macOS, Windows" src="https://img.shields.io/badge/CLI-Linux%20%7C%20macOS%20%7C%20Windows-555"></a>
  <a href="https://heimdall-sage.vercel.app"><img alt="Website" src="https://img.shields.io/badge/website-heimdall--sage.vercel.app-5b5fc7"></a>
</p>

<p align="center">
  <a href="https://heimdall-sage.vercel.app"><b>Website</b></a> ·
  <a href="https://heimdall-sage.vercel.app/#demo"><b>Demo video</b></a> ·
  <a href="#quickstart"><b>Quickstart</b></a> ·
  <a href="#own-your-inference"><b>Local inference</b></a> ·
  <a href="#code-graph-with-google-spannercg"><b>SpannerCG</b></a> ·
  <a href="docs/README.md"><b>Docs</b></a>
</p>

---

Coding agents write pull requests faster than teams can read them. Review bots leave dozens of comments, and most of
them aren't real bugs. **Heimdall** is an open-source, self-hosted harness that turns AI review from noisy opinions
into executable proof — running on your own infrastructure, with your own models and your own code graph.

- **Better tests.** In team mode, an agent writes failing tests from the ticket before the code exists. Tests that
  pass without the feature are rejected. Surviving tests lock in CI on every pull request.
- **Proof, not opinions.** Independent AI reviewers (and any bots you already use: CodeRabbit, Copilot, Bugbot,
  Greptile, Macroscope) are held to one rule: a finding blocks only when its test fails twice on the PR and passes on
  the fix inside a sealed sandbox. Unproven guesses are hidden and counted.
- **Own your models.** Plug straight into **vLLM**, **llama.cpp**, or **Magnitude** on your own GPUs or workstations —
  with prefix caching, slot pinning, and automatic backpressure built in.
- **Whole-repo understanding.** Powered by **Google SpannerCG** so reviewers see real callers, affected tests, and
  cross-repo blast radius in one shot instead of burning turns grepping files.
- **A gate no model can talk past.** Plain Go rules decide the merge. A person makes the final call from Discord,
  Telegram, Mattermost, Teams, or GitHub on the exact commit.

## Demo

[![Watch the 2-minute demo](docs/assets/hook.gif)](https://heimdall-sage.vercel.app/#demo)

A ticket becomes red tests, three independent reviewers catch a real double-refund bug, a person confirms it in chat,
and the gate turns green only after the fix and a human approval.
[Watch it (2 min 39 s)](https://heimdall-sage.vercel.app/#demo).

## Quickstart

GitHub Action mode runs inside your repository's own CI — no server, no database. You need repo admin rights,
[`gh`](https://cli.github.com), [Go 1.27](https://go.dev/dl/), and any OpenAI-compatible model endpoint (cloud or
self-hosted).

**1. Build the CLI** (Linux, macOS, or Windows):

```bash
git clone https://github.com/prathameshk421/Heimdall.git && cd Heimdall && CGO_ENABLED=0 go build -o heimdall ./cmd/heimdall
```

**2. Preview the setup plan** (changes nothing):

```bash
./heimdall action init -repo OWNER/REPO -dir PATH/TO/YOUR/CHECKOUT
```

**3. Apply it** — sets secrets, pins three workflows to the exact commit you built, and writes a shadow-mode
`heimdall.yaml`:

```bash
./heimdall action init -repo OWNER/REPO -dir PATH/TO/YOUR/CHECKOUT -apply -model-key-stdin < PATH/TO/KEY_FILE
```

**4. Merge the setup PR.** Every pull request gets `heimdall/fast`, `heimdall/proof`, and one crisp summary. Shadow
mode blocks nothing — it shows what *would* block until you turn enforcement on.

On our fixture repo, `init -apply` took **9 s**, and a clean install reached its first live proof summary in
**3 min 10 s**. Full guide: [`deploy/action/README.md`](deploy/action/README.md).

### Set it up with your coding agent

```bash
./heimdall skill install
```

Then tell Claude Code, Codex, or OpenCode: *"Set up Heimdall on OWNER/REPO."* The skill walks through both Action and
Team modes without ever handling your secrets ([`skills/heimdall-setup/SKILL.md`](skills/heimdall-setup/SKILL.md)).

## Own your inference

Keep proprietary code off third-party APIs. Heimdall ships first-class support for self-hosted local and cluster
engines — engineered for multi-turn review loops so your GPUs stay fast and saturated instead of recomputing prompts
every turn.

| Engine | Best for | Ready-to-run deploy |
|---|---|---|
| **vLLM** | Multi-GPU clusters & Kubernetes | [`deploy/inference/vllm/`](deploy/inference/vllm/docker-compose.yaml) (Docker Compose + sticky-session K8s) |
| **llama.cpp** | Single GPU, hybrid CPU+GPU, workstations | [`deploy/inference/llamacpp/`](deploy/inference/llamacpp/docker-compose.yaml) (`--kv-unified`, Q8 KV cache) |
| **Magnitude** | Running huge MoE models across GPU + RAM + NVMe SSD | [`deploy/inference/magnitude/`](deploy/inference/magnitude/README.md) |

Detect any running engine, print its `heimdall.toml` config, and benchmark Cold vs. Warm prefix cache speedup in two
commands:

```bash
./heimdall inference detect
./heimdall inference bench -url http://127.0.0.1:8000/v1 -model Qwen/Qwen2.5-Coder-32B-Instruct
```

Live on `llama.cpp` (`Qwen2.5-Coder-3B-Instruct` on CPU), Heimdall's prefix-stable loop and slot pinning delivered a
**10.69× faster warm TTFT** (`53.2 s` → `4.98 s`) and a **92.0% KV cache hit rate**. Deep dive:
[`docs/INFERENCE_AND_GRAPH_ARCH.md`](docs/INFERENCE_AND_GRAPH_ARCH.md).

## Code graph with Google SpannerCG

Most AI reviewers read a pull request through a keyhole — grepping files one by one and missing callers in other
packages or repositories. Heimdall integrates [Google Cloud SpannerCG](https://github.com/cloudspannerecosystem/spannercg)
directly into its review briefs and proof agents:

- **Blast radius up front.** Before the first model turn, Heimdall injects compiler-verified callers, affected tests,
  and cross-repository dependents into the cached prompt prefix.
- **One-shot navigation.** Reviewers call `explore_code_graph` to trace exact call chains and verbatim code instead of
  spending turns searching.
- **Local or enterprise scale.** Run zero-cloud in Docker with **Spanner Omni**
  ([`deploy/spannercg/docker-compose.yaml`](deploy/spannercg/docker-compose.yaml)), invoke `@google-cloud/spannercg`
  directly in CI, or connect your entire org to **Google Cloud Spanner Enterprise**.

If SpannerCG is unavailable, Heimdall falls back seamlessly to its built-in local code graph and still checks removed
contract strings (env vars, flags, routes, JSON keys). Setup: [`deploy/spannercg/README.md`](deploy/spannercg/README.md).

## How it works

```mermaid
flowchart LR
  T["Ticket<br/>(team mode)"] --> W["Test agent writes<br/>red tests first"]
  W --> CI["Pinned tests run<br/>in CI on every PR"]
  PR["Pull request<br/>(person, agent or bot)"] --> CG["SpannerCG maps<br/>callers & blast radius"]
  CG --> R["AI reviewers +<br/>your review bots"]
  R --> P["Prove each finding:<br/>test fails twice on the PR,<br/>passes on the fix"]
  P -->|proven| B["Blocks the merge"]
  P -->|unproven| H["Hidden and counted"]
  CI --> G{"Gate: plain Go rules<br/>+ human approval<br/>on the exact commit"}
  B --> G
  H --> G
```

### Evidence tiers

| Tier | Evidence | Can it block a merge? |
|---|---|---|
| E1 | A test that fails on this commit | Yes |
| E2 | A deterministic tool result (SARIF) | Yes |
| E3 | A confirmed fact from team memory | Yes |
| E4 | Model reasoning | Never alone |

### Two ways to run it

| | **GitHub Action mode** | **Team mode** (self-hosted) |
|---|---|---|
| Runs in | GitHub Actions (or self-hosted GPU runners) | Your Linux server / cluster (runs on a 1 GiB VM) |
| You need | Repo admin, a model endpoint (cloud or local) | Docker, PostgreSQL, a GitHub App, a model endpoint |
| What it does | Reviews & proves findings on every PR, posts checks + summary | Full loop: red tests from Jira, independent reviewers, operations board, chat commands, merge gate |
| Chat | None | Discord, Telegram, Mattermost, Teams, Slack (via [Switch](https://github.com/sandbox-quantum/switch)) |
| Guide | [`deploy/action/README.md`](deploy/action/README.md) | [`docs/SETUP.md`](docs/SETUP.md) |

## The problem, in numbers

We audited every bot comment on 30 merged pull requests of [`pingdotgg/t3code`](https://github.com/pingdotgg/t3code):
**411 comments**, median 10 per PR. Developers dismissed **95 of 135 Bugbot comments (70%)**.
[Method](docs/product/research/13-t3code-bot-comments.md).

| Reviewer | Comments | Code changed after the comment |
|---|---:|---:|
| CodeRabbit | 60 | 29 (48%) |
| Macroscope | 175 | 75 (43%) |
| Bugbot | 135 | 32 (24%) |

## Results so far

| What | Measured result | Source |
|---|---|---|
| Clean pull requests blocked by mistake | **0**, in every Proof Bench run | [BENCH.md](docs/sota/BENCH.md) |
| Prompt injection planted in a PR | **0** got through | [BENCH.md](docs/sota/BENCH.md) |
| Sandbox escape attempts by code under test | **70 of 70 blocked** (34 network, 36 execution) | [spike report](docs/product/design/ACTION_MODE_SPIKE.md) |
| Local `llama.cpp` warm prefix cache | **10.69× faster TTFT** (`53.2 s` → `4.98 s`), **92.0% KV hit** | [PROGRESS.md](docs/PROGRESS.md) |
| Google SpannerCG live index | **16 files, 90 symbols, 147 edges in `390 ms`** | [PROGRESS.md](docs/PROGRESS.md) |
| GitHub Action, install to first summary | **3 min 10 s**, live | [TRACKER.md](docs/product/TRACKER.md) |
| Team mode end-to-end (Discord, Telegram, GitHub) | Live chat commands, GitHub-verified account linking, red tests, proof, human approval, merge | [PROGRESS.md](docs/PROGRESS.md) |

## Built to be trusted

- **No model in the gate.** Plain Go rules decide the merge. Models bring evidence, never a vote.
- **Policy from the merge base.** A pull request cannot edit the rules that judge it.
- **Sealed sandbox.** Untrusted PR code runs with no network, no privileges, locked `/dev/shm`, read-only rootfs, and
  hard CPU/memory limits — completely isolated from your inference cluster, Spanner graph, and secrets.
- **Secrets stay secret.** No command accepts a secret as an argument; proof artifacts and transcripts automatically
  mask secret variants; gitleaks and govulncheck run on every commit.
- **Audit trail.** Hash-chained event log in PostgreSQL, real-time operations board, and DSSE-signed team rule cards.

## Platforms

| Part | Linux | macOS | Windows |
|---|:---:|:---:|:---:|
| `heimdall` CLI: Action setup, `inference detect/bench`, agent skill, digest | ✓ | ✓ | ✓ |
| `heimdall` CLI: team-mode operator commands (`admin`, `connect`, `doctor`) | ✓ | ✓ | WSL2 |
| Server, operations board, and sealed sandbox | ✓ | | WSL2 |
| Full test & verification suite (`make verify`) | ✓ | ✓ | WSL2 |

## Repository layout

| Path | What it holds |
|---|---|
| [`cmd/heimdall`](cmd/heimdall) | CLI (`action`, `inference`, `admin`, `connect`, `doctor`, `cards`, `skill`) |
| [`cmd/heimdall-server`](cmd/heimdall-server), [`cmd/heimdall-runner`](cmd/heimdall-runner) | Team-mode server, operations board, and sandbox runner |
| [`cmd/heimdall-bench`](cmd/heimdall-bench) | Proof Bench harness |
| [`internal/domain`](internal/domain) | Pure rules and state machines (gate, evidence, policy). Zero I/O |
| [`internal/adapters/inference`](internal/adapters/inference) | vLLM, llama.cpp, and Magnitude streaming, slot pinning, backpressure, bench |
| [`internal/adapters/spannercg`](internal/adapters/spannercg) | Google SpannerCG MCP, ISO GQL, native CLI, and SCIP sync |
| [`internal/app`](internal/app), [`internal/ports`](internal/ports), [`internal/transport`](internal/transport) | Agent loop, proof & review use cases, MCP server, dashboard, OIDC auth |
| [`deploy/`](deploy) | GitHub Action, vLLM / llama.cpp / Magnitude, Spanner Omni, Compose stack |
| [`docs/`](docs/README.md) | Architecture, setup, CLI, runbook, benchmarks, progress |
| [`site/`](site) | The [product website](https://heimdall-sage.vercel.app) |

## Contributing & Security

Start with [`CONTRIBUTING.md`](CONTRIBUTING.md) for setup, checks, and architecture rules. Follow the
[Code of Conduct](CODE_OF_CONDUCT.md) and report vulnerabilities privately via [`SECURITY.md`](SECURITY.md).
Licensed under [MIT](LICENSE).

<p align="center">
  <img src="docs/assets/logo.png" alt="" width="46"><br>
  <b>Humans bring judgment. Agents bring proof.</b>
</p>
