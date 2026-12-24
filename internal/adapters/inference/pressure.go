package inference

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

const (
	defaultPressureTTL        = 5 * time.Second
	defaultMaxGPUCacheUsage   = 0.85
	defaultMaxWaitingRequests = 16
	defaultPressureRetryAfter = 3 * time.Second
)

// PressureConfig configures adaptive KV-cache backpressure for local and cluster inference engines.
// When vLLM's gpu_cache_usage_perc or waiting queue exceeds thresholds, or llama.cpp has zero free KV slots,
// Check returns a typed ports.ModelError (ModelErrorRateLimited) with RetryAfter so the agent loop backs off
// with jitter instead of overloading or OOMing the inference node.
type PressureConfig struct {
	BaseURL            string
	Backend            Backend
	AuthKey            string
	HTTP               *http.Client
	Clock              ports.Clock
	TTL                time.Duration
	MaxGPUCacheUsage   float64 // default 0.85 (85% KV cache)
	MaxWaitingRequests int     // default 16
	RetryAfter         time.Duration
}

// PressureGuard caches recent engine telemetry and sheds load when the inference server is saturated.
type PressureGuard struct {
	cfg PressureConfig

	mu          sync.Mutex
	lastChecked time.Time
	lastInfo    EngineInfo
	hasInfo     bool
}

// NewPressureGuard creates an adaptive KV-cache backpressure guard.
func NewPressureGuard(cfg PressureConfig) *PressureGuard {
	if cfg.TTL <= 0 {
		cfg.TTL = defaultPressureTTL
	}
	if cfg.MaxGPUCacheUsage <= 0 {
		cfg.MaxGPUCacheUsage = defaultMaxGPUCacheUsage
	}
	if cfg.MaxWaitingRequests <= 0 {
		cfg.MaxWaitingRequests = defaultMaxWaitingRequests
	}
	if cfg.RetryAfter <= 0 {
		cfg.RetryAfter = defaultPressureRetryAfter
	}
	return &PressureGuard{cfg: cfg}
}

// Check inspects cached (or freshly probed) KV-cache/slot pressure and returns a typed rate-limit error if the
// inference engine is saturated. Probe failures fail open so transient metric glitches never halt inference.
func (g *PressureGuard) Check(ctx context.Context) error {
	if g == nil {
		return nil
	}
	info, ok := g.snapshot(ctx)
	if !ok {
		return nil
	}
	switch info.Backend {
	case BackendVLLM:
		if info.GPUCacheUsage >= g.cfg.MaxGPUCacheUsage {
			return &ports.ModelError{
				Kind:       ports.ModelErrorRateLimited,
				Status:     http.StatusTooManyRequests,
				RetryAfter: g.cfg.RetryAfter,
				Message:    "vLLM GPU KV-cache pressure above threshold; shedding load",
			}
		}
		if info.RequestsWaiting >= g.cfg.MaxWaitingRequests {
			return &ports.ModelError{
				Kind:       ports.ModelErrorRateLimited,
				Status:     http.StatusTooManyRequests,
				RetryAfter: g.cfg.RetryAfter,
				Message:    "vLLM waiting queue above threshold; shedding load",
			}
		}
	case BackendLlamaCpp:
		if info.TotalSlots > 0 && info.FreeSlots == 0 {
			return &ports.ModelError{
				Kind:       ports.ModelErrorRateLimited,
				Status:     http.StatusTooManyRequests,
				RetryAfter: g.cfg.RetryAfter,
				Message:    "llama.cpp all KV slots busy; shedding load",
			}
		}
	case BackendAuto, BackendMagnitude, BackendOpenAI:
		return nil
	}
	return nil
}

func (g *PressureGuard) snapshot(ctx context.Context) (EngineInfo, bool) {
	g.mu.Lock()
	if g.hasInfo && g.cfg.Clock != nil && g.cfg.Clock.Now().Sub(g.lastChecked) < g.cfg.TTL {
		info := g.lastInfo
		g.mu.Unlock()
		return info, true
	}
	g.mu.Unlock()

	info, err := Probe(ctx, g.cfg.HTTP, g.cfg.BaseURL, g.cfg.AuthKey)
	if err != nil {
		return EngineInfo{}, false
	}
	g.mu.Lock()
	g.lastInfo = info
	g.hasInfo = true
	if g.cfg.Clock != nil {
		g.lastChecked = g.cfg.Clock.Now()
	}
	g.mu.Unlock()
	return info, true
}

// StatsSnapshot is a point-in-time telemetry snapshot of an inference Client for /admin/ops and observability.
type StatsSnapshot struct {
	TotalRequests     int64
	RepetitionAborts  int64
	PressureSheds     int64
	TotalInputTokens  int64
	TotalCachedTokens int64
	TotalOutputTokens int64
	AvgCacheHitRate   float64
}

type clientStats struct {
	totalReqs     atomic.Int64
	repAborts     atomic.Int64
	pressureSheds atomic.Int64
	inputTokens   atomic.Int64
	cachedTokens  atomic.Int64
	outputTokens  atomic.Int64
}

func (s *clientStats) snapshot() StatsSnapshot {
	in := s.inputTokens.Load()
	cached := s.cachedTokens.Load()
	rate := 0.0
	if in > 0 {
		rate = float64(cached) / float64(in)
		if rate > 1 {
			rate = 1
		}
	}
	return StatsSnapshot{
		TotalRequests:     s.totalReqs.Load(),
		RepetitionAborts:  s.repAborts.Load(),
		PressureSheds:     s.pressureSheds.Load(),
		TotalInputTokens:  in,
		TotalCachedTokens: cached,
		TotalOutputTokens: s.outputTokens.Load(),
		AvgCacheHitRate:   rate,
	}
}
