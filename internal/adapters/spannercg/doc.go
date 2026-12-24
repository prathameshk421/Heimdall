// Package spannercg implements ports.CodeGraph on top of Google Cloud's SpannerCG
// (https://github.com/cloudspannerecosystem/spannercg), supporting both:
//
//   - Spanner Omni Developer Edition (local/cluster Docker container, zero GCP project required), and
//   - Google Cloud Spanner Enterprise (shared org-wide multi-repo code graph).
//
// Design:
//   - MCP Client (mcp_client.go): speaks JSON-RPC 2.0 MCP over HTTP to `spannercg serve --mcp`, calling
//     `spannercg_explore` and `spannercg_list_repos` with bounded responses so agents get exact call chains,
//     blast radius, and source snippets in a single call instead of burning turns on grep/read loops.
//   - ISO GQL Queries (gql.go): builds and executes standard Cloud Spanner Graph ISO GQL queries for
//     deterministic multi-hop callers, cross-repo dependents, and polyglot affected test selection. When no direct
//     GQL endpoint is configured, BlastRadius falls back cleanly to structured `spannercg_explore` queries.
//   - Incremental Sync (sync.go): invokes `spannercg sync` (with optional `--scip` for compiler-verified edges)
//     after merges or in CI without shell interpolation.
package spannercg
