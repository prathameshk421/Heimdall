# Google SpannerCG Integration for Heimdall

Heimdall integrates [Google Cloud SpannerCG](https://github.com/cloudspannerecosystem/spannercg) (`@google-cloud/spannercg`) to upgrade its code graph from single-repo heuristics to a **compiler-verified, multi-language, multi-repository code graph** backed by **Cloud Spanner Graph (ISO GQL)** or local **Spanner Omni**.

## Capabilities Wired into Heimdall
- **Three Native Transports (`internal/adapters/spannercg/`)**:
  1. **Native CLI Mode** (`cli_binary = "spannercg"` / `HEIMDALL_SPANNERCG_MCP_CMD=spannercg`): Runs `spannercg explore`, `spannercg impact`, `spannercg affected`, and `spannercg sync --scip` directly inside the repo checkout with zero HTTP gateway required.
  2. **JSON-RPC 2.0 MCP Mode** (`mcp_endpoint`): Calls `spannercg_explore` and `spannercg_list_repos`.
  3. **Direct ISO GQL Mode** (`gql_endpoint`): Executes parameterized `GRAPH CodeGraph MATCH ...` queries for multi-hop callers, cross-repo dependents, and polyglot affected tests (`Go`, `TS/JS`, `Python`, `Java`, `Rust`).
- **Static-Prefix Blast Radius + `explore_code_graph` Tool**: Injected into the immutable initial prompt prefix (cached across all reviewer seats by vLLM/llama.cpp) and exposed as a 1-call tool to Action-mode proof reviewers.
- **Hybrid Safety Net**: Runs in parallel with Heimdall's deterministic `RemovedStrings` contract detector (env vars, flags, routes, JSON keys) and degrades gracefully to the built-in local graph if unreachable (probed at boot on `/healthz`).

## Option A: Local / Cluster Mode (Spanner Omni Developer Edition — Zero GCP Project)
```bash
# Official Spanner Omni single-server image (listens on gRPC localhost:15000):
docker compose -f deploy/spannercg/docker-compose.yaml up -d

# Connect and index your repo (add --scip index.scip for compiler-verified edges):
npx -y @google-cloud/spannercg setup --backend omni --endpoint localhost:15000
npx -y @google-cloud/spannercg index --store-source .
```

## Option B: Enterprise Org Mode (Google Cloud Spanner)
```bash
npm install -g @google-cloud/spannercg
spannercg setup --backend cloud --project YOUR_GCP_PROJECT --instance heimdall-graph --provision
spannercg index --store-source --scip index.scip .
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
allow_private_http = true
```

**Action mode (GitHub Actions / self-hosted runner env)**:
```bash
# Either point at a running MCP endpoint:
export HEIMDALL_SPANNERCG_ENDPOINT=http://127.0.0.1:8090/mcp
# Or run @google-cloud/spannercg CLI directly against the checkout:
export HEIMDALL_SPANNERCG_MCP_CMD=spannercg
```
