package spannercg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultMCPTimeout  = 30 * time.Second
	maxMCPResponseBody = 2 << 20 // 2 MiB safety cap
)

// MCPClient speaks JSON-RPC 2.0 MCP over HTTP to a running `spannercg serve --mcp` server.
type MCPClient struct {
	Endpoint string
	HTTP     *http.Client
	Headers  map[string]string
	seq      atomic.Int64
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// Initialize sends the MCP initialize handshake to verify the SpannerCG server is alive.
func (c *MCPClient) Initialize(ctx context.Context) error {
	params := map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "heimdall", "version": "1.0"},
	}
	_, err := c.call(ctx, "initialize", params)
	return err
}

// CallTool invokes a named SpannerCG MCP tool (e.g. "spannercg_explore", "spannercg_list_repos") and returns its
// concatenated text output.
func (c *MCPClient) CallTool(ctx context.Context, name string, args map[string]any) (string, error) {
	raw, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return "", fmt.Errorf("spannercg tool %s: %w", name, err)
	}
	var res toolCallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", fmt.Errorf("decode spannercg tool %s result: %w", name, err)
	}
	var parts []string
	for _, block := range res.Content {
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	text := strings.Join(parts, "\n")
	if res.IsError {
		return "", fmt.Errorf("spannercg tool %s failed: %s", name, text)
	}
	return text, nil
}

func (c *MCPClient) call(parent context.Context, method string, params any) (json.RawMessage, error) {
	if strings.TrimSpace(c.Endpoint) == "" {
		return nil, errors.New("spannercg MCP endpoint is empty")
	}
	ctx, cancel := context.WithTimeout(parent, defaultMCPTimeout)
	defer cancel()

	body, err := json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      c.seq.Add(1),
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, fmt.Errorf("encode MCP request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build MCP request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: defaultMCPTimeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call spannercg MCP: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	return decodeMCPResponse(resp)
}

func decodeMCPResponse(resp *http.Response) (json.RawMessage, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPResponseBody+1))
	if err != nil {
		return nil, fmt.Errorf("read spannercg MCP response: %w", err)
	}
	if len(raw) > maxMCPResponseBody {
		return nil, errors.New("spannercg MCP response exceeds size limit")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("spannercg MCP HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var env rpcResponse
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("decode spannercg MCP envelope: %w", err)
	}
	if env.Error != nil {
		return nil, fmt.Errorf("spannercg MCP error %d: %s", env.Error.Code, env.Error.Message)
	}
	return env.Result, nil
}
