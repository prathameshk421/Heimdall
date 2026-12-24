# Local & Cluster Inference for Heimdall

Heimdall supports self-hosted local and cluster inference out of the box with engine-specific KV-cache, prefix caching, and slot-pinning optimizations:

| Engine | Best For | Key Optimizations Wired in Heimdall |
|---|---|---|
| **vLLM** | Multi-GPU clusters / Kubernetes (`H100`, `A100`, `L40S`) | Automatic Prefix Caching (`--enable-prefix-caching`), FP8 KV cache (`--kv-cache-dtype fp8`), chunked prefill, sticky session routing via `X-Heimdall-Session` + `prompt_cache_key`, Prometheus `/metrics` KV-cache introspection. |
| **llama.cpp** (`llama-server`) | Single GPU, hybrid CPU+GPU, Apple Silicon / Linux boxes | `cache_prompt: true`, per-session **`id_slot` pinning** (LRU pool so concurrent PR reviews never evict each other's KV cache), Flash Attention (`-fa`), quantized KV cache (`-ctk q8_0 -ctv q8_0`), `--jinja` tool calling. |
| **Magnitude** (`magnitude serve`) | Workstations / single nodes running huge MoE models across GPU + RAM + NVMe SSD | Auto-routes to `/inference/v1/chat/completions` (`:10100`), hardware-tuned kernels, SSD-streaming TTFT timeout budget, prefix-stable epoch compaction. |

## Quick Start

1. Start one of the engines below (`vllm/docker-compose.yaml`, `vllm/k8s.yaml`, `llamacpp/docker-compose.yaml`, or `magnitude serve`).
2. Auto-detect your endpoint and print the `heimdall.toml` block:
   ```bash
   heimdall inference detect
   ```
3. Benchmark Cold vs. Warm TTFT, prefix cache hit rate, decode speed, and tool-call schema validity:
   ```bash
   heimdall inference bench -url http://127.0.0.1:8000/v1 -model Qwen/Qwen2.5-Coder-32B-Instruct
   ```
4. For **Action Mode** on a self-hosted runner pointing at your cluster:
   ```bash
   export HEIMDALL_MODEL_BACKEND=vllm
   export HEIMDALL_MODEL_BASE_URL=http://10.0.0.5:8000/v1
   export HEIMDALL_MODEL=Qwen/Qwen2.5-Coder-32B-Instruct
   export HEIMDALL_MODEL_LOCAL_FREE=true
   export HEIMDALL_MODEL_ALLOW_PRIVATE_HTTP=true
   ```
