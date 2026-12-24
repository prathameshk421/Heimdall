package config

import (
	"fmt"
	"strings"
)

// CodeGraphConfig is [code_graph]: selects between Heimdall's built-in in-memory codegraph ("local", default)
// and Google Cloud SpannerCG ("spannercg", backed by Cloud Spanner Enterprise or local Spanner Omni).
type CodeGraphConfig struct {
	Provider        string
	MCPEndpoint     string
	GQLEndpoint     string
	CLIBinary       string
	WorkDir         string
	SyncBinary      string
	SpannerInstance string
	SpannerDatabase string
}

type fileCodeGraph struct {
	Provider         *string `toml:"provider"`
	MCPEndpoint      *string `toml:"mcp_endpoint"`
	GQLEndpoint      *string `toml:"gql_endpoint"`
	CLIBinary        *string `toml:"cli_binary"`
	WorkDir          *string `toml:"work_dir"`
	SyncBinary       *string `toml:"sync_binary"`
	SpannerInstance  *string `toml:"spanner_instance"`
	SpannerDatabase  *string `toml:"spanner_database"`
	AllowPrivateHTTP bool    `toml:"allow_private_http"`
}

func addCodeGraph(cfg *Config, raw *fileCodeGraph) []error {
	if raw == nil {
		return nil
	}
	provider := strings.ToLower(trimOpt(raw.Provider))
	if provider == "" {
		provider = "local"
	}
	if provider != "local" && provider != "spannercg" {
		return []error{fmt.Errorf("code_graph.provider %q must be local or spannercg", provider)}
	}
	var errs []error
	mcpURL, err := checkOptionalEndpoint("code_graph.mcp_endpoint", raw.MCPEndpoint, raw.AllowPrivateHTTP)
	if err != nil {
		errs = append(errs, err)
	}
	gqlURL, err := checkOptionalEndpoint("code_graph.gql_endpoint", raw.GQLEndpoint, raw.AllowPrivateHTTP)
	if err != nil {
		errs = append(errs, err)
	}
	cliBin := trimOpt(raw.CLIBinary)
	if provider == "spannercg" && mcpURL == "" && gqlURL == "" && cliBin == "" {
		errs = append(errs, fmt.Errorf("code_graph: spannercg requires mcp_endpoint, gql_endpoint, or cli_binary"))
	}
	if len(errs) == 0 {
		cfg.CodeGraph = CodeGraphConfig{
			Provider:        provider,
			MCPEndpoint:     mcpURL,
			GQLEndpoint:     gqlURL,
			CLIBinary:       cliBin,
			WorkDir:         trimOpt(raw.WorkDir),
			SyncBinary:      trimOpt(raw.SyncBinary),
			SpannerInstance: trimOpt(raw.SpannerInstance),
			SpannerDatabase: trimOpt(raw.SpannerDatabase),
		}
	}
	return errs
}

func trimOpt(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

func checkOptionalEndpoint(field string, raw *string, allowPrivate bool) (string, error) {
	val := trimOpt(raw)
	if val == "" {
		return "", nil
	}
	if err := checkModelProviderURL(field, &val, allowPrivate); err != nil {
		return "", err
	}
	return val, nil
}
