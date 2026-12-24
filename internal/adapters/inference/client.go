package inference

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

var _ ports.ModelChat = (*Client)(nil)

const maxJSONResponseBytes = 4 << 20

// Secrets reads a named credential without storing it in memory across calls.
type Secrets interface {
	Get(name string) (string, error)
}

// Price is USD per million tokens. Zero values mean local/free inference.
type Price struct {
	Input       float64
	CachedInput float64
	Output      float64
}

// Client is a local/cluster-optimized ports.ModelChat adapter supporting vLLM, llama.cpp, Magnitude, and generic
// OpenAI-compatible endpoints.
type Client struct {
	BaseURL        string
	Backend        Backend
	Secrets        Secrets
	KeyName        string
	Headers        map[string]string
	HTTP           *http.Client
	Clock          ports.Clock
	Pool           *SessionSlotPool
	Pressure       *PressureGuard
	Prices         map[string]Price
	Stream         *bool // nil uses the backend profile default
	RequestTimeout time.Duration

	stats clientStats
}

// Stats returns cumulative inference telemetry (requests, cache hit rate, repetition aborts, pressure sheds).
func (c *Client) Stats() StatsSnapshot {
	return c.stats.snapshot()
}

// Complete implements ports.ModelChat with adaptive KV-cache backpressure, streaming SSE, backend-specific KV-cache
// optimizations, slot pinning, reasoning round-tripping, and tool_choice fallback.
func (c *Client) Complete(parent context.Context, req ports.ModelRequest) (ports.ModelResponse, error) {
	if strings.TrimSpace(req.Model) == "" || len(req.Messages) == 0 {
		return ports.ModelResponse{}, errors.New("inference request is incomplete")
	}
	if err := c.Pressure.Check(parent); err != nil {
		c.stats.pressureSheds.Add(1)
		return ports.ModelResponse{}, err
	}
	key, err := resolveKey(c.Secrets, c.KeyName)
	if err != nil {
		return ports.ModelResponse{}, errors.New("inference credential is unavailable")
	}
	release, err := c.Pool.Acquire(parent)
	if err != nil {
		return ports.ModelResponse{}, fmt.Errorf("acquire inference concurrency slot: %w", err)
	}
	defer release()
	c.stats.totalReqs.Add(1)

	prof := ProfileFor(c.effectiveBackend())
	choice := resolveToolChoice(req, prof)
	answer, err := c.send(parent, req, key, prof, choice)
	if choice == ports.ModelToolChoiceRequired && isRefusedToolChoice(err) {
		retryAns, retryErr := c.send(parent, req, key, prof, ports.ModelToolChoiceAuto)
		if retryErr != nil {
			if errors.Is(retryErr, ErrRepetitionLoop) {
				c.stats.repAborts.Add(1)
			}
			return retryAns, fmt.Errorf("inference fell back to tool_choice auto after required was refused (%s): %w", err.Error(), retryErr)
		}
		retryAns.Fallback = "tool_choice required refused: " + err.Error()
		c.recordStats(retryAns.Usage)
		return retryAns, nil
	}
	if errors.Is(err, ErrRepetitionLoop) {
		c.stats.repAborts.Add(1)
	}
	if err == nil {
		c.recordStats(answer.Usage)
	}
	return answer, err
}

func (c *Client) recordStats(u ports.ModelUsage) {
	c.stats.inputTokens.Add(u.InputTokens)
	c.stats.cachedTokens.Add(u.CachedInputTokens)
	c.stats.outputTokens.Add(u.OutputTokens)
}

func (c *Client) effectiveBackend() Backend {
	if c.Backend == "" || c.Backend == BackendAuto {
		return BackendOpenAI
	}
	return c.Backend
}

func (c *Client) useStream(prof Profile) bool {
	if c.Stream != nil {
		return *c.Stream
	}
	return prof.StreamByDefault
}

func (c *Client) timeout(prof Profile) time.Duration {
	if c.RequestTimeout > 0 {
		return c.RequestTimeout
	}
	return prof.DefaultRequestTimeout
}

func (c *Client) httpClient(timeout time.Duration) *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: timeout}
}

func (c *Client) send(parent context.Context, req ports.ModelRequest, key string, prof Profile, choice ports.ModelToolChoice) (ports.ModelResponse, error) {
	slotID := -1
	if prof.SupportsSlotPinning {
		slotID = c.Pool.SlotFor(req.SessionID)
	}
	streaming := c.useStream(prof)
	body, err := buildRequestBody(req, prof, choice, streaming, slotID)
	if err != nil {
		return ports.ModelResponse{}, err
	}
	var started time.Time
	if c.Clock != nil {
		started = c.Clock.Now()
	}
	timeout := c.timeout(prof)
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	endpoint := ChatEndpoint(c.BaseURL, prof.Backend)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ports.ModelResponse{}, fmt.Errorf("build inference request: %w", err)
	}
	c.setHeaders(httpReq, key, req, streaming)

	resp, err := c.httpClient(timeout).Do(httpReq)
	if err != nil {
		return ports.ModelResponse{}, fmt.Errorf("call inference endpoint: %w", errors.Join(ports.ErrUnavailable, err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxJSONResponseBytes))
		return ports.ModelResponse{}, statusToModelError(resp, raw, body)
	}
	return c.decodeResponse(resp, req, prof, choice, slotID, started)
}

func (c *Client) decodeResponse(resp *http.Response, req ports.ModelRequest, prof Profile, choice ports.ModelToolChoice, slotID int, started time.Time) (ports.ModelResponse, error) {
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	var (
		answer      ports.ModelResponse
		ttft        time.Duration
		reportedTPS float64
		err         error
	)
	if strings.Contains(ct, "text/event-stream") {
		answer, ttft, reportedTPS, err = parseSSEStream(resp.Body, c.Clock, started)
	} else {
		answer, reportedTPS, err = decodeJSONResponse(resp.Body)
	}
	if err != nil {
		return ports.ModelResponse{}, err
	}
	answer.ToolChoice = choice
	answer.CostUSD = computeCost(answer.Usage, c.Prices[req.Model])
	answer.Metrics = buildMetrics(answer.Usage, prof.Backend, slotID, started, c.Clock, ttft, reportedTPS)
	return answer, nil
}

func (c *Client) setHeaders(r *http.Request, key string, req ports.ModelRequest, streaming bool) {
	r.Header.Set("Content-Type", "application/json")
	if streaming {
		r.Header.Set("Accept", "text/event-stream")
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	if req.SessionID != "" {
		r.Header.Set("X-Heimdall-Session", req.SessionID)
	}
	if req.CachePrefixKey != "" {
		r.Header.Set("X-Heimdall-Prefix", req.CachePrefixKey)
	}
	for k, v := range c.Headers {
		r.Header.Set(k, v)
	}
}

func buildMetrics(usage ports.ModelUsage, backend Backend, slotID int, started time.Time, clk ports.Clock, ttft time.Duration, reportedTPS float64) ports.ModelMetrics {
	m := ports.ModelMetrics{
		TTFT:    ttft,
		Backend: string(backend),
		SlotID:  slotID,
	}
	if clk != nil && !started.IsZero() {
		if dur := clk.Now().Sub(started); dur > 0 {
			m.TotalDuration = dur
		}
	}
	if usage.InputTokens > 0 && usage.CachedInputTokens > 0 {
		rate := float64(usage.CachedInputTokens) / float64(usage.InputTokens)
		if rate > 1 {
			rate = 1
		}
		m.PromptCacheHitRate = rate
	}
	switch {
	case reportedTPS > 0:
		m.DecodeTokensPerSec = reportedTPS
	case usage.OutputTokens > 0 && m.TotalDuration > ttft:
		decodeSecs := (m.TotalDuration - ttft).Seconds()
		if decodeSecs > 0 {
			m.DecodeTokensPerSec = float64(usage.OutputTokens) / decodeSecs
		}
	}
	return m
}

type wireRequest struct {
	Model          string          `json:"model"`
	Messages       []wireMessage   `json:"messages"`
	Tools          []wireTool      `json:"tools,omitempty"`
	ToolChoice     string          `json:"tool_choice,omitempty"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	Stream         bool            `json:"stream,omitempty"`
	StreamOptions  *wireStreamOpts `json:"stream_options,omitempty"`
	CachePrompt    *bool           `json:"cache_prompt,omitempty"`
	IDSlot         *int            `json:"id_slot,omitempty"`
	PromptCacheKey string          `json:"prompt_cache_key,omitempty"`
	ResponseFormat *wireRespFormat `json:"response_format,omitempty"`
}

type wireStreamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type wireRespFormat struct {
	Type       string          `json:"type"`
	JSONSchema *wireJSONSchema `json:"json_schema,omitempty"`
}

type wireJSONSchema struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

type wireMessage struct {
	Role             string          `json:"role"`
	Content          string          `json:"content"`
	ReasoningContent *string         `json:"reasoning_content,omitempty"`
	Reasoning        *string         `json:"reasoning,omitempty"`
	ReasoningDetails json.RawMessage `json:"reasoning_details,omitempty"`
	ToolCalls        []wireToolCall  `json:"tool_calls,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
}

type wireToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireToolFunc `json:"function"`
}

type wireToolFunc struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Arguments   string          `json:"arguments,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type wireTool struct {
	Type     string       `json:"type"`
	Function wireToolFunc `json:"function"`
}

func buildRequestBody(req ports.ModelRequest, prof Profile, choice ports.ModelToolChoice, streaming bool, slotID int) ([]byte, error) {
	body := wireRequest{
		Model:      req.Model,
		Messages:   make([]wireMessage, 0, len(req.Messages)),
		Tools:      make([]wireTool, 0, len(req.Tools)),
		ToolChoice: string(choice),
		MaxTokens:  req.MaxOutputTokens,
		Stream:     streaming,
	}
	applyBackendOptions(&body, req, prof, streaming, slotID)
	for _, m := range req.Messages {
		body.Messages = append(body.Messages, toWireMessage(m))
	}
	for _, t := range req.Tools {
		body.Tools = append(body.Tools, wireTool{
			Type:     "function",
			Function: wireToolFunc{Name: t.Name, Description: t.Description, Parameters: t.Parameters},
		})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		return nil, fmt.Errorf("encode inference request: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func applyBackendOptions(body *wireRequest, req ports.ModelRequest, prof Profile, streaming bool, slotID int) {
	if streaming && prof.SupportsStreamUsage {
		body.StreamOptions = &wireStreamOpts{IncludeUsage: true}
	}
	if prof.SupportsCachePromptFlag {
		t := true
		body.CachePrompt = &t
	}
	if prof.SupportsSlotPinning && slotID >= 0 {
		s := slotID
		body.IDSlot = &s
	}
	if prof.SupportsPromptCacheKey {
		if req.CachePrefixKey != "" {
			body.PromptCacheKey = req.CachePrefixKey
		} else if req.SessionID != "" {
			body.PromptCacheKey = req.SessionID
		}
	}
	if prof.SupportsGuidedJSON && len(bytes.TrimSpace(req.ResponseSchema)) > 0 {
		body.ResponseFormat = &wireRespFormat{
			Type:       "json_schema",
			JSONSchema: &wireJSONSchema{Name: "heimdall_output", Strict: true, Schema: req.ResponseSchema},
		}
	}
}

func toWireMessage(m ports.ModelMessage) wireMessage {
	msg := wireMessage{Role: string(m.Role), Content: m.Content, ToolCallID: m.ToolCallID}
	if m.Role == ports.ModelRoleAssistant {
		text := m.Reasoning.Text
		switch m.Reasoning.Field {
		case "reasoning_content":
			msg.ReasoningContent = &text
		case "reasoning":
			msg.Reasoning = &text
		}
		if len(m.Reasoning.Details) > 0 {
			msg.ReasoningDetails = m.Reasoning.Details
		}
	}
	for _, tc := range m.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, wireToolCall{
			ID:       tc.ID,
			Type:     "function",
			Function: wireToolFunc{Name: tc.Name, Arguments: tc.Arguments},
		})
	}
	return msg
}

type jsonAnswerBody struct {
	Choices []struct {
		Message struct {
			Content          string          `json:"content"`
			ReasoningContent *string         `json:"reasoning_content"`
			Reasoning        *string         `json:"reasoning"`
			ReasoningDetails json.RawMessage `json:"reasoning_details"`
			ToolCalls        []struct {
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage   wireUsage    `json:"usage"`
	Timings *wireTimings `json:"timings"`
}

func decodeJSONResponse(r io.Reader) (ports.ModelResponse, float64, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxJSONResponseBytes+1))
	if err != nil {
		return ports.ModelResponse{}, 0, fmt.Errorf("read inference response: %w", err)
	}
	if len(raw) > maxJSONResponseBytes {
		return ports.ModelResponse{}, 0, errors.New("inference response is too large")
	}
	var body jsonAnswerBody
	if err := json.Unmarshal(raw, &body); err != nil {
		return ports.ModelResponse{}, 0, errors.New("inference returned an invalid JSON response")
	}
	if len(body.Choices) == 0 {
		return ports.ModelResponse{}, 0, errors.New("inference returned no choices")
	}
	ch := body.Choices[0]
	usage, reportedTPS := mergeUsageTimings(body.Usage, body.Timings)
	ans := ports.ModelResponse{
		Content:   strings.TrimSpace(ch.Message.Content),
		Reasoning: extractReasoning(ch.Message.ReasoningContent, ch.Message.Reasoning, ch.Message.ReasoningDetails),
		Finish:    mapFinish(ch.FinishReason),
		Usage:     usage,
	}
	for _, tc := range ch.Message.ToolCalls {
		ans.ToolCalls = append(ans.ToolCalls, ports.ModelToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments})
	}
	return ans, reportedTPS, nil
}

func mergeUsageTimings(u wireUsage, t *wireTimings) (ports.ModelUsage, float64) {
	usage := ports.ModelUsage{
		InputTokens:       u.PromptTokens,
		CachedInputTokens: u.PromptTokensDetails.CachedTokens,
		OutputTokens:      u.CompletionTokens,
	}
	if t == nil {
		return usage, 0
	}
	if t.CacheN > 0 && usage.CachedInputTokens == 0 {
		usage.CachedInputTokens = t.CacheN
	}
	if usage.InputTokens == 0 && (t.PromptN > 0 || t.CacheN > 0) {
		usage.InputTokens = t.PromptN + t.CacheN
	}
	if usage.OutputTokens == 0 && t.PredictedN > 0 {
		usage.OutputTokens = t.PredictedN
	}
	return usage, t.PredictedPerSecond
}

func extractReasoning(rc, r *string, details json.RawMessage) ports.ModelReasoning {
	var out ports.ModelReasoning
	switch {
	case rc != nil:
		out.Text, out.Field = *rc, "reasoning_content"
	case r != nil:
		out.Text, out.Field = *r, "reasoning"
	}
	if trimmed := bytes.TrimSpace(details); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		var compact bytes.Buffer
		if json.Compact(&compact, trimmed) == nil {
			out.Details = compact.Bytes()
		}
	}
	return out
}

func resolveKey(secrets Secrets, keyName string) (string, error) {
	if keyName == "" {
		return "", nil
	}
	if secrets == nil {
		return "", errors.New("no secrets store")
	}
	return secrets.Get(keyName)
}

func resolveToolChoice(req ports.ModelRequest, prof Profile) ports.ModelToolChoice {
	if len(req.Tools) == 0 || req.ToolChoice == "" {
		return ""
	}
	if req.ToolChoice == ports.ModelToolChoiceRequired && !prof.SupportsRequiredToolCall {
		return ports.ModelToolChoiceAuto
	}
	return req.ToolChoice
}

func isRefusedToolChoice(err error) bool {
	var me *ports.ModelError
	if !errors.As(err, &me) || me.Kind != ports.ModelErrorInvalid {
		return false
	}
	return me.Status == http.StatusBadRequest || me.Status == http.StatusUnprocessableEntity
}

func mapFinish(reason string) ports.ModelFinish {
	switch f := ports.ModelFinish(reason); f {
	case ports.ModelFinishStop, ports.ModelFinishToolCalls, ports.ModelFinishLength, ports.ModelFinishContentFilter, ports.ModelFinishOther:
		return f
	default:
		return ports.ModelFinishOther
	}
}

func computeCost(usage ports.ModelUsage, price Price) float64 {
	fresh := usage.InputTokens - usage.CachedInputTokens
	if fresh < 0 {
		fresh = 0
	}
	return (float64(fresh)*price.Input + float64(usage.CachedInputTokens)*price.CachedInput + float64(usage.OutputTokens)*price.Output) / 1e6
}

func statusToModelError(resp *http.Response, raw, request []byte) error {
	msg, code := parseErrorEnvelope(raw)
	sum := sha256.Sum256(request)
	return &ports.ModelError{
		Kind:         classifyErrorKind(resp.StatusCode, code, msg),
		Status:       resp.StatusCode,
		ContentType:  resp.Header.Get("Content-Type"),
		RequestBytes: len(request),
		RequestHash:  hex.EncodeToString(sum[:]),
		Message:      msg,
	}
}

func parseErrorEnvelope(raw []byte) (msg, code string) {
	var env struct {
		Error struct {
			Message string `json:"message"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &env) == nil {
		msg = strings.TrimSpace(env.Error.Message)
		switch c := env.Error.Code.(type) {
		case string:
			code = c
		case float64:
			code = strconv.FormatFloat(c, 'f', -1, 64)
		}
	}
	if msg == "" {
		msg = strings.TrimSpace(string(raw))
		if len(msg) > 512 {
			msg = msg[:512] + "..."
		}
	}
	return msg, code
}

func classifyErrorKind(status int, code, msg string) ports.ModelErrorKind {
	lowCode, lowMsg := strings.ToLower(code), strings.ToLower(msg)
	switch {
	case status == http.StatusTooManyRequests:
		return ports.ModelErrorRateLimited
	case status >= 500:
		return ports.ModelErrorServer
	case strings.Contains(lowCode, "context_length") || strings.Contains(lowMsg, "context length") || strings.Contains(lowMsg, "maximum context"):
		return ports.ModelErrorContextTooLong
	case strings.Contains(lowCode, "content_filter") || strings.Contains(lowMsg, "content policy"):
		return ports.ModelErrorRefused
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusPaymentRequired:
		return ports.ModelErrorAuth
	default:
		return ports.ModelErrorInvalid
	}
}
