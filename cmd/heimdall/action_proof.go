package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/github"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/gitlog"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/inference"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/openrouter"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/policyyaml"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/spannercg"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/adapters/uidsandbox"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/app/action"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/app/agentloop"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/change"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/id"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/policy"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/domain/proof"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/platform/clock"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/platform/config"
	"github.com/prathameshk421/flip_the_switch_hackathon/internal/ports"
)

// proofRegistries are the standard package registries the fetch phase may reach over HTTPS 443 through the allowlisted
// fetch proxy (Go, npm/yarn/pnpm, PyPI, crates.io). Execution phase always runs with PrivateNetwork=yes (no egress).
func proofRegistries() []string {
	return []string{
		"proxy.golang.org",
		"sum.golang.org",
		"registry.npmjs.org",
		"registry.yarnpkg.com",
		"pypi.org",
		"files.pythonhosted.org",
		"crates.io",
		"static.crates.io",
		"index.crates.io",
	}
}

// sandboxLimits are the limits of one sandbox job. They leave the runner room for the loop.
func sandboxLimits() uidsandbox.Limits {
	return uidsandbox.Limits{CPUPercent: 200, MemoryMax: 4 << 30, TasksMax: 1024}
}

// actionPolicyFile is the policy at the merge base, which the gate also reads (TECH_SPEC invariant 5).
const actionPolicyFile = "heimdall.yaml"

// minMaskSecretLen is the minimum secret length eligible for masking so short strings cannot corrupt output.
const minMaskSecretLen = 8

// heldKey is the model key in this process's memory, for the chat client. It is never written to a file, a log or
// the environment of a sandbox job: every job starts from env -i with a fixed set of variables.
type heldKey struct{ key string }

func (h heldKey) Get(string) (string, error) {
	if h.key == "" {
		return "", errors.New("the model key is not set")
	}
	return h.key, nil
}

// proofStep is one proof run's inputs, read from GitHub with the read-only token.
type proofStep struct {
	env    config.ActionEnv
	getenv func(string) string
	repo   change.Repo
	api    *github.ActionAPI
	gh     *github.Adapter
	ev     proofEvent
	pr     ports.PR
	files  []ports.ChangedFile
	pol    policy.Policy
	key    action.ArtifactKey
	stdout io.Writer
	stderr io.Writer
	// summary is the job summary of a run that wrote an artifact, and transcript the bounded record of its turns
	// (nil when no model ran).
	summary    *action.StepSummaryIn
	transcript []byte
	// monthKnown and monthSpentUSD are the month's spend before this run, read from the state ref (ACTION_MODE 7).
	monthKnown    bool
	monthSpentUSD float64
}

// runActionProof is the unprivileged step. It runs PR code only through uidsandbox, holds the model key in this
// process alone, and writes the bounded proof artifact. Every end writes an artifact that names its reason, except a
// run whose head is already old: the gate ignores a result for an old head, so this run writes none.
func runActionProof(ctx context.Context, args []string, stdout, stderr io.Writer, deps actionDeps) int {
	out, ok := outFlag("proof", args, proofFile, stderr)
	if !ok {
		return exitActionUsage
	}
	env, err := config.LoadAction(deps.getenv, config.ActionProof)
	if err != nil {
		return actionFail(stderr, "proof", err)
	}
	raw, err := readEvent(env.EventPath)
	if err != nil {
		return actionFail(stderr, "proof", err)
	}
	ev, err := parseProofEvent(raw, env.Repo)
	if err != nil {
		return actionFail(stderr, "proof", err)
	}
	api, repo, err := actionGitHub(env, deps)
	if err != nil {
		return actionFail(stderr, "proof", err)
	}
	s := &proofStep{env: env, getenv: deps.getenv, repo: repo, api: api, gh: api.Adapter(), ev: ev, stdout: stdout, stderr: stderr}
	artifact, runErr := s.run(ctx, deps)
	if artifact != nil {
		if err := os.WriteFile(out, maskJSONSecrets(artifact, s.secrets()...), 0o600); err != nil {
			return actionFail(stderr, "proof", errors.Join(runErr, fmt.Errorf("write %s: %w", out, err)))
		}
		if err := s.writeTranscript(filepath.Join(filepath.Dir(out), proofTranscriptFile)); err != nil {
			return actionFail(stderr, "proof", errors.Join(runErr, err))
		}
		s.writeSummary()
	}
	if runErr != nil {
		return actionFail(stderr, "proof", runErr)
	}
	return exitActionOK
}

// run reads the inputs and runs the proof. It returns the artifact to write, or nil when none must be written.
func (s *proofStep) run(ctx context.Context, deps actionDeps) ([]byte, error) {
	pr, err := s.gh.PR(ctx, s.repo, s.ev.Number)
	if err != nil {
		return nil, fmt.Errorf("read the pull request: %w", err)
	}
	if pr.HeadSHA != s.ev.Head {
		writeDiagnostic(s.stdout, fmt.Sprintf("heimdall action proof: #%d moved to %s; this run is for an old head and records nothing\n",
			s.ev.Number, pr.HeadSHA))
		return nil, nil
	}
	s.pr = pr
	hash, rawPolicy, err := s.readPolicy(ctx)
	if err != nil {
		// Without the policy hash no artifact can name its input. The gate's sweep closes the missing result as
		// unknown: no result.
		return nil, err
	}
	s.key = action.ArtifactKey{Head: pr.HeadSHA, Base: pr.BaseSHA, PolicyHash: hash, WorkflowRun: s.env.RunID}
	if rawPolicy != nil {
		if s.pol, err = policyyaml.Decode(rawPolicy); err == nil {
			err = s.pol.Validate()
		}
		if err != nil {
			return s.unknown(proof.ReasonInputMissing, fmt.Errorf("the policy at the merge base: %w", err))
		}
	}
	if s.files, err = s.gh.Files(ctx, s.repo, s.ev.Number); err != nil {
		return s.unknown(proof.ReasonInputMissing, fmt.Errorf("read the changed files: %w", err))
	}
	if !s.env.HasModelKey() {
		if s.ev.NoKeyByRule {
			return s.unknown(proof.ReasonForkNoKey, nil)
		}
		return s.unknown(proof.ReasonInputMissing,
			errors.New("HEIMDALL_MODEL_KEY is not set on a same-repository pull request: set it on the proof step"))
	}
	// The monthly spend is read before the first call, so a month at its cap costs nothing (ACTION_MODE 7).
	s.monthKnown, s.monthSpentUSD = s.monthSpend(ctx)
	return s.prove(ctx, deps)
}

// monthSpend reads the month's spend from the state ref before the first model call. The reader holds no MAC key, and
// a read that failed leaves the month unknown: the run then makes no monthly stop, and the provider's own spend limit
// is the hard stop. The gate adds the run's cost to the month when it records the result.
func (s *proofStep) monthSpend(ctx context.Context) (bool, float64) {
	reader, err := gitlog.NewMonthReader(gitlog.MonthConfig{Repo: s.repo, Git: s.api})
	if err != nil {
		writeDiagnostic(s.stderr, fmt.Sprintf("heimdall action proof: the monthly spend was not read: %v\n", err))
		return false, 0
	}
	micros, known, err := reader.ReadMonthlySpend(ctx, monthNow())
	if err != nil || !known {
		writeDiagnostic(s.stderr, fmt.Sprintf("heimdall action proof: the monthly spend was not read: %v\n", err))
		return false, 0
	}
	return true, float64(micros) / microsPerUSD
}

// monthNow is the budget file's month, in UTC. The gate and the proof step read the same month from the same clock.
func monthNow() string { return clock.System{}.Now().UTC().Format(gitlog.MonthLayout) }

// readPolicy reads the policy at the merge base and its hash. No file is the empty policy, as the gate reads it.
func (s *proofStep) readPolicy(ctx context.Context) (string, []byte, error) {
	raw, err := s.gh.ReadFile(ctx, s.repo, s.pr.BaseSHA, actionPolicyFile)
	if errors.Is(err, ports.ErrNotFound) {
		return hashOfPolicy(nil), nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("read %s at the merge base: %w", actionPolicyFile, err)
	}
	return hashOfPolicy(raw), raw, nil
}

// hashOfPolicy is the sha256 of the policy file, the hash the gate compares with the artifact's.
func hashOfPolicy(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// unknown writes the artifact of a run that stopped before the proof, with its reason. cause, when set, is the
// failure the step also reports.
func (s *proofStep) unknown(reason proof.Reason, cause error) ([]byte, error) {
	raw, err := unknownProofArtifact(s.key, s.env.Model, reason)
	if err != nil {
		return nil, errors.Join(cause, err)
	}
	writeDiagnostic(s.stdout, fmt.Sprintf("heimdall action proof: #%d: unknown (%s)\n", s.ev.Number, reason))
	s.summary = &action.StepSummaryIn{Number: s.ev.Number, Outcome: proof.Outcome{Kind: proof.KindUnknown, Reason: reason},
		Action: s.pol.Action}
	return raw, cause
}

// prove sets the sandbox up, wires the agent loop with its retry rule, and runs the proof use case.
func (s *proofStep) prove(ctx context.Context, deps actionDeps) ([]byte, error) {
	sbx, cleanup, err := deps.sandbox(ctx, uidsandbox.Config{RunnerHome: s.env.Home, RunnerTemp: s.env.RunnerTemp,
		Registries: proofRegistries(), Ports: []int{443}, ToolPath: s.env.SandboxPath, Limits: sandboxLimits(),
		Logger: actionLogger(s.stderr)})
	if errors.Is(err, uidsandbox.ErrCannotIsolate) {
		writeDiagnostic(s.stderr, fmt.Sprintf("heimdall action proof: %v\n", err))
		return s.unknown(proof.ReasonCannotIsolate, nil)
	}
	if err != nil {
		return s.unknown(proof.ReasonSandbox, err)
	}
	defer func() {
		if cerr := cleanup(context.WithoutCancel(ctx)); cerr != nil {
			writeDiagnostic(s.stderr, fmt.Sprintf("heimdall action proof: sandbox cleanup: %v\n", cerr))
		}
	}()
	loop, err := s.agentLoop(deps)
	if err != nil {
		return nil, err
	}
	p, err := action.NewProof(action.ProofConfig{Loop: loop,
		Sandbox: &sandboxBridge{sbx: sbx, checkout: s.env.Workspace, head: s.key.Head, base: s.key.Base},
		Code:    s.gh, Clock: clock.System{}, ModelName: s.env.Model, CodeGraph: s.codeGraph(deps)})
	if err != nil {
		return nil, fmt.Errorf("proof: %w", err)
	}
	changeID, err := id.PRChangeID(s.repo.String(), s.ev.Number)
	if err != nil {
		return nil, fmt.Errorf("proof: %w", err)
	}
	res, runErr := p.Run(ctx, action.ProofIn{ChangeID: changeID, Repo: s.repo, Number: s.ev.Number, Head: s.key.Head,
		Base: s.key.Base, PolicyHash: s.key.PolicyHash, WorkflowRun: s.key.WorkflowRun, Action: s.pol.Action,
		Policy: s.pol, Files: s.files, Checkout: s.env.Workspace, Claims: s.claims(ctx),
		MonthKnown: s.monthKnown, MonthSpentUSD: s.monthSpentUSD})
	if res.Artifact == nil {
		return s.unknown(proof.ReasonNoResult, fmt.Errorf("proof: %w", runErr))
	}
	o := res.Outcome
	line := fmt.Sprintf("heimdall action proof: #%d: %s", s.ev.Number, o.Kind)
	if o.Reason != "" {
		line += " (" + string(o.Reason) + ")"
	}
	if o.Note != "" {
		line += " (" + string(o.Note) + ")"
	}
	stop := ""
	if res.Stop != "" {
		stop = ", loop stop " + string(res.Stop)
	}
	writeDiagnostic(s.stdout, fmt.Sprintf("%s; %d candidates, %d proven, %d blocking; $%.4f, %d turns%s\n", line,
		o.Counts.In, o.Counts.Proven, o.Counts.Blocking, res.Spend.USD, res.Turns, stop))
	s.summary = &action.StepSummaryIn{Number: s.ev.Number, Outcome: o, Stop: res.Stop, Turns: res.Turns,
		CostUSD: res.Spend.USD, Action: s.pol.Action}
	s.transcript = res.Transcript
	if runErr != nil {
		return res.Artifact, fmt.Errorf("proof: %w", runErr)
	}
	return res.Artifact, nil
}

// Action mode SpannerCG wiring: supports either an HTTP MCP endpoint (HEIMDALL_SPANNERCG_ENDPOINT) or direct
// `@google-cloud/spannercg` CLI execution inside the PR checkout (HEIMDALL_SPANNERCG_MCP_CMD, e.g. "spannercg").
func (s *proofStep) codeGraph(deps actionDeps) ports.CodeGraph {
	if s.env.SpannerCGEndpoint == "" && s.env.SpannerCGMCPCmd == "" {
		return nil
	}
	ad, err := spannercg.New(spannercg.Config{
		MCPEndpoint: s.env.SpannerCGEndpoint,
		CLIBinary:   s.env.SpannerCGMCPCmd,
		WorkDir:     s.env.Workspace,
		HTTP:        deps.http,
	})
	if err != nil {
		writeDiagnostic(s.stderr, fmt.Sprintf("heimdall action proof: spannercg disabled: %v\n", err))
		return nil
	}
	return ad
}

// secrets returns the configured secrets that must never appear in artifacts, transcripts or step summaries.
func (s *proofStep) secrets() []string {
	candidates := []string{s.env.ModelKey, s.env.Token}
	if s.getenv != nil {
		candidates = append(candidates, s.getenv("GITHUB_TOKEN"))
	}
	out := make([]string, 0, len(candidates))
	for _, v := range candidates {
		if len(v) >= minMaskSecretLen && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// writeTranscript writes the bounded transcript next to the artifact, with configured secrets masked should any text
// echo them. A run with no model call has no transcript and writes none.
func (s *proofStep) writeTranscript(path string) error {
	if s.transcript == nil {
		return nil
	}
	if err := os.WriteFile(path, maskJSONSecrets(s.transcript, s.secrets()...), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// collectSecretVariants returns raw, URL-encoded, JSON-escaped and base64-encoded forms for every secret at least
// minMaskSecretLen bytes long, deduplicated and ordered longest-first so escaped forms match before shorter substrings.
func collectSecretVariants(secrets ...string) [][]byte {
	seen := make(map[string]struct{}, len(secrets)*9)
	var list []string
	add := func(v string) {
		if len(v) < minMaskSecretLen {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		list = append(list, v)
	}
	for _, secret := range secrets {
		if len(secret) < minMaskSecretLen {
			continue
		}
		add(secret)
		add(url.QueryEscape(secret))
		add(url.PathEscape(secret))
		add(jsonEscapeString(secret, true))
		add(jsonEscapeString(secret, false))
		raw := []byte(secret)
		add(base64.StdEncoding.EncodeToString(raw))
		add(base64.RawStdEncoding.EncodeToString(raw))
		add(base64.URLEncoding.EncodeToString(raw))
		add(base64.RawURLEncoding.EncodeToString(raw))
	}
	slices.SortFunc(list, func(a, b string) int {
		if len(a) != len(b) {
			return cmp.Compare(len(b), len(a))
		}
		return cmp.Compare(a, b)
	})
	out := make([][]byte, len(list))
	for i, v := range list {
		out[i] = []byte(v)
	}
	return out
}

// jsonEscapeString returns the JSON-encoded interior of s without the surrounding quotes.
func jsonEscapeString(s string, escapeHTML bool) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(escapeHTML)
	if err := enc.Encode(s); err != nil {
		return ""
	}
	raw := bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return ""
	}
	return string(raw[1 : len(raw)-1])
}

func applySecretVariants(raw []byte, variants [][]byte) []byte {
	out := raw
	for _, v := range variants {
		if bytes.Contains(out, v) {
			out = bytes.ReplaceAll(out, v, bytes.Repeat([]byte("*"), len(v)))
		}
	}
	return out
}

// maskSecrets replaces every copy of each secret (raw, URL-encoded, JSON-escaped and base64-encoded, for secrets of at
// least minMaskSecretLen bytes) in raw with as many asterisks, keeping the byte length unchanged.
func maskSecrets(raw []byte, secrets ...string) []byte {
	variants := collectSecretVariants(secrets...)
	if len(variants) == 0 || len(raw) == 0 {
		return raw
	}
	return applySecretVariants(raw, variants)
}

// maskJSONSecrets scrubs every secret variant from JSON string values in raw while preserving valid JSON structure and
// keeping the output within len(raw). If raw is not valid JSON, it falls back to byte-level masking.
func maskJSONSecrets(raw []byte, secrets ...string) []byte {
	variants := collectSecretVariants(secrets...)
	if len(variants) == 0 || len(raw) == 0 {
		return raw
	}
	if !json.Valid(raw) {
		return applySecretVariants(raw, variants)
	}
	var out bytes.Buffer
	out.Grow(len(raw))
	for i := 0; i < len(raw); {
		if raw[i] != '"' {
			out.WriteByte(raw[i])
			i++
			continue
		}
		end := scanJSONString(raw, i)
		if end < 0 {
			return applySecretVariants(raw, variants)
		}
		tok := raw[i:end]
		if isJSONObjectKey(raw, end) {
			out.Write(tok)
		} else {
			out.Write(maskJSONStringToken(tok, variants))
		}
		i = end
	}
	return out.Bytes()
}

func isJSONObjectKey(raw []byte, afterToken int) bool {
	j := afterToken
	for j < len(raw) && isJSONSpace(raw[j]) {
		j++
	}
	return j < len(raw) && raw[j] == ':'
}

func maskJSONStringToken(tok []byte, variants [][]byte) []byte {
	var val string
	if err := json.Unmarshal(tok, &val); err != nil {
		return applySecretVariants(tok, variants)
	}
	masked := string(applySecretVariants([]byte(val), variants))
	if masked == val {
		return tok
	}
	return marshalJSONStringNoEscapeHTML(masked)
}

func marshalJSONStringNoEscapeHTML(s string) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// scanJSONString returns the index immediately after the closing quote of the JSON string starting at raw[start],
// or -1 if the string is unterminated.
func scanJSONString(raw []byte, start int) int {
	if start >= len(raw) || raw[start] != '"' {
		return -1
	}
	escaped := false
	for i := start + 1; i < len(raw); i++ {
		if escaped {
			escaped = false
			continue
		}
		switch raw[i] {
		case '\\':
			escaped = true
		case '"':
			return i + 1
		}
	}
	return -1
}

func isJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

// writeSummary appends the job summary to GITHUB_STEP_SUMMARY. The summary is for people: a failed write is reported on
// stderr and does not change the step's result, which is the artifact.
func (s *proofStep) writeSummary() {
	if s.summary == nil || s.env.StepSummary == "" {
		return
	}
	body := maskSecrets([]byte(action.ProofStepSummary(*s.summary)), s.secrets()...)
	f, err := os.OpenFile(s.env.StepSummary, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(body)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		writeDiagnostic(s.stderr, fmt.Sprintf("heimdall action proof: job summary not written: %v\n", err))
	}
}

// agentLoop is the one agent loop of the product on the configured endpoint, with the retry rule of AM12c: a rate
// limit or a server error is sent again, up to 3 attempts, waiting on the real clock with crypto/rand jitter.
func (s *proofStep) agentLoop(deps actionDeps) (*agentloop.Runner, error) {
	price := ports.ModelPrice{
		InputPerM:       s.env.Price.InputPerM,
		CachedInputPerM: s.env.Price.CachedInputPerM,
		OutputPerM:      s.env.Price.OutputPerM,
		LocalFree:       s.env.ModelLocalFree,
	}
	chat, err := s.modelChat(deps, price)
	if err != nil {
		return nil, err
	}
	runner, err := agentloop.NewRunner(chat, clock.System{}, price)
	if err != nil {
		return nil, fmt.Errorf("agent loop: %w", err)
	}
	runner, err = runner.WithRetry(deps.wait, cryptoJitter{})
	if err != nil {
		return nil, fmt.Errorf("agent loop: %w", err)
	}
	return runner, nil
}

func (s *proofStep) modelChat(deps actionDeps, price ports.ModelPrice) (ports.ModelChat, error) {
	if s.env.ModelBackend != "" || s.env.ModelLocalFree {
		backend, err := inference.ParseBackend(s.env.ModelBackend)
		if err != nil {
			return nil, fmt.Errorf("agent loop: %w", err)
		}
		var sec inference.Secrets
		keyName := ""
		if s.env.ModelKey != "" {
			sec = heldKey{key: s.env.ModelKey}
			keyName = "model"
		}
		return &inference.Client{
			BaseURL: s.env.ModelBaseURL,
			Backend: backend,
			Secrets: sec,
			KeyName: keyName,
			HTTP:    deps.http,
			Clock:   clock.System{},
			Pool:    inference.NewSessionSlotPool(4, 4),
			Prices: map[string]inference.Price{
				s.env.Model: {Input: price.InputPerM, CachedInput: price.CachedInputPerM, Output: price.OutputPerM},
			},
		}, nil
	}
	return openrouter.ChatClient{BaseURL: s.env.ModelBaseURL, Secrets: heldKey{key: s.env.ModelKey}, KeyName: "model",
		HTTP: deps.http, Prices: map[string]openrouter.Price{s.env.Model: {Input: price.InputPerM,
			CachedInput: price.CachedInputPerM, Output: price.OutputPerM}}}, nil
}

// claims are the third-party comments the proof tries to prove. They are claims, never evidence, so a failed read is
// reported and the run goes on without them.
func (s *proofStep) claims(ctx context.Context) []action.Claim {
	ing, err := action.NewIngester(s.api)
	if err != nil {
		writeDiagnostic(s.stderr, fmt.Sprintf("heimdall action proof: third-party comments: %v\n", err))
		return nil
	}
	got, err := ing.Ingest(ctx, action.IngestIn{Repo: s.repo, Number: s.ev.Number, Head: s.key.Head,
		Sources: s.pol.Action.Effective().Sources})
	if err != nil {
		writeDiagnostic(s.stderr, fmt.Sprintf("heimdall action proof: third-party comments not read: %v\n", err))
		return nil
	}
	out := make([]action.Claim, 0, len(got.Candidates))
	for _, c := range got.Candidates {
		out = append(out, action.Claim{Source: c.Source, CommentID: c.CommentID, Location: c.Location, Claim: c.Claim,
			Severity: c.Severity})
	}
	return out
}
