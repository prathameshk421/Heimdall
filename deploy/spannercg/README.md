# Google SpannerCG Integration for Heimdall

Heimdall integrates [Google Cloud SpannerCG](https://github.com/cloudspannerecosystem/spannercg) to upgrade its code graph from single-repo name-matching heuristics to a **compiler-verified, multi-language, multi-repository code graph** backed by **Cloud Spanner Graph (ISO GQL)**.

## Why SpannerCG + Heimdall?
- **Review Briefs & Cross-Repo Blast Radius**: Compiler-verified callers, callees, and downstream repo dependents injected directly into the static prompt prefix (cached across all reviewer seats by vLLM/llama.cpp).
- **Agentic Exploration (`explore_code_graph`)**: Both Action-mode proof reviewers and Server-mode MCP reviewers can query `spannercg_explore` in a single tool call instead of burning 10–15 turns grepping files (up to ~50% fewer tokens and ~65% fewer tool calls).
- **Polyglot Affected Test Selection**: Reverse `CALLS`/`REFERENCES`/`IMPORTS` traversal in ISO GQL across Go, TypeScript, Python, Java, and Rust.
- **Hybrid Safety Net**: Heimdall still merges its deterministic `RemovedStrings` contract detector (env vars, CLI flags, routes, JSON keys) on top of SpannerCG, and falls back gracefully to the in-memory graph if SpannerCG is unreachable.

## Option A: 100% Local / Cluster Mode (Spanner Omni Developer Edition — No GCP Needed)
```bash
docker compose -f deploy/spannercg/docker-compose.yaml up -d
# Index your repository once (add --scip index.scip for compiler-verified edges):
npx -y @google-cloud/spannercg index --repo owner/repo --path .
```

## Option B: Production Enterprise Mode (Google Cloud Spanner)
```bash
npm install -g @google-cloud/spannercg
spannercg setup --project YOUR_GCP_PROJECT --instance heimdall-graph --database codegraph
spannercg index --repo owner/repo --scip index.scip
spannercg serve --mcp --port 8090
```

## Wire into Heimdall

**Server mode (`heimdall.toml`)**:
```toml
[code_graph]
provider = "spannercg"
mcp_endpoint = "http://127.0.0.1:8090/mcp"
sync_binary = "spannercg"
spanner_instance = "heimdall-graph"
spanner_database = "codegraph"
```

**Action mode (GitHub Actions / self-hosted runner env)**:
```bash
export HEIMDALL_SPANNERCG_ENDPOINT=http://127.0.0.1:8090/mcp
```
