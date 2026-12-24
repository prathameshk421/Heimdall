package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCodeGraphAndInferenceProviderTOML(t *testing.T) {
	t.Parallel()
	tomlBody := goodProject + `
[[model_providers]]
name = "vllm"
base_url = "https://vllm.example.test/v1"
backend = "vllm"
max_concurrent = 8

[[model_providers]]
name = "llamacpp"
base_url = "http://127.0.0.1:8080/v1"
backend = "llamacpp"
slots = 4
max_concurrent = 4

[code_graph]
provider = "spannercg"
cli_binary = "spannercg"
work_dir = "/srv/repo"
spanner_instance = "heimdall-graph"
spanner_database = "codegraph"
`
	cfg, err := Load(writeTOML(t, tomlBody))
	require.NoError(t, err)
	vllm, ok := cfg.ModelProvider("vllm")
	require.True(t, ok)
	assert.Equal(t, "vllm", vllm.Backend)
	assert.Equal(t, 8, vllm.MaxConcurrent)

	llama, ok := cfg.ModelProvider("llamacpp")
	require.True(t, ok)
	assert.Equal(t, "llamacpp", llama.Backend)
	assert.Equal(t, 4, llama.Slots)

	assert.Equal(t, "spannercg", cfg.CodeGraph.Provider)
	assert.Equal(t, "spannercg", cfg.CodeGraph.CLIBinary)
	assert.Equal(t, "/srv/repo", cfg.CodeGraph.WorkDir)
	assert.Equal(t, "heimdall-graph", cfg.CodeGraph.SpannerInstance)

	// Invalid provider and missing endpoints are refused.
	_, err = Load(writeTOML(t, goodProject+"\n[code_graph]\nprovider = \"spannercg\"\n"))
	require.ErrorContains(t, err, "requires mcp_endpoint, gql_endpoint, or cli_binary")

	_, err = Load(writeTOML(t, goodProject+"\n[code_graph]\nprovider = \"bogus\"\n"))
	require.ErrorContains(t, err, "must be local or spannercg")
}
