// Package inference implements ports.ModelChat for local and cluster LLM inference engines (vLLM, llama.cpp,
// Magnitude) as well as generic OpenAI-compatible endpoints.
//
// Inference engineering design:
//   - Backend profiles (backend.go): tailors endpoints, timeouts, KV-cache flags, and structured decoding per engine.
//     vLLM gets sticky session headers (X-Heimdall-Session), prompt_cache_key, stream usage options, and Prometheus
//     /metrics inspection. llama.cpp gets cache_prompt=true and per-session id_slot pinning via SessionSlotPool so
//     concurrent agent runs never evict each other's KV cache. Magnitude routes to /inference/v1/chat/completions with
//     generous TTFT timeouts tuned for GPU+RAM+NVMe SSD layer streaming.
//   - Streaming & stall detection (stream.go): consumes SSE chunks incrementally so TTFT and decode tokens/sec are
//     measured accurately, enforces a repetition-loop guard against degenerate quantized outputs, and falls back
//     seamlessly to non-streaming JSON when an endpoint replies with application/json.
//   - Concurrency & slot management (pool.go): bounds in-flight requests per provider and pins llama.cpp slots by
//     SessionID with LRU eviction.
//   - Auto-discovery & benchmarking (detect.go, bench.go): probes an endpoint to identify vLLM, llama.cpp, Magnitude,
//     or generic OpenAI-compatible servers, scrapes live KV cache / slot health, and runs a 3-turn synthetic agentic
//     benchmark measuring cold vs. warm TTFT, prefix cache hit rate, decode speed, and tool-call validity.
package inference
