package spannercg

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

const defaultSyncTimeout = 5 * time.Minute

// SyncRunner executes `spannercg sync` incrementally. In tests, a fake runner can be injected.
type SyncRunner func(ctx context.Context, binary string, args []string, dir string) ([]byte, error)

func execSyncRunner(ctx context.Context, binary string, args []string, dir string) ([]byte, error) {
	// #nosec G204 -- binary is configured by the operator in heimdall.toml and args are passed without a shell.
	cmd := exec.CommandContext(ctx, binary, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	return cmd.CombinedOutput()
}

// buildSyncArgs constructs argument vector for `spannercg sync` without any shell interpolation.
func buildSyncArgs(req ports.CodeGraphSyncRequest, instance, database string) []string {
	args := []string{"sync"}
	if req.Repo != "" {
		args = append(args, "--repo", req.Repo.String())
	}
	if req.SHA != "" {
		args = append(args, "--sha", string(req.SHA))
	}
	if strings.TrimSpace(req.SCIPPath) != "" {
		args = append(args, "--scip", strings.TrimSpace(req.SCIPPath))
	}
	if strings.TrimSpace(instance) != "" {
		args = append(args, "--instance", strings.TrimSpace(instance))
	}
	if strings.TrimSpace(database) != "" {
		args = append(args, "--database", strings.TrimSpace(database))
	}
	return args
}

// Sync runs incremental SpannerCG indexing for a repository commit.
func (a *Adapter) Sync(parent context.Context, req ports.CodeGraphSyncRequest) error {
	binary := strings.TrimSpace(a.SyncBinary)
	if binary == "" {
		return errors.New("spannercg sync binary is not configured")
	}
	runner := a.SyncRunner
	if runner == nil {
		runner = execSyncRunner
	}
	ctx, cancel := context.WithTimeout(parent, defaultSyncTimeout)
	defer cancel()
	args := buildSyncArgs(req, a.SpannerInstance, a.SpannerDatabase)
	out, err := runner(ctx, binary, args, req.Checkout)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 512 {
			msg = msg[:512] + "..."
		}
		return fmt.Errorf("spannercg sync %s@%s: %w: %s", req.Repo, req.SHA, err, msg)
	}
	return nil
}
