// Package pytest implements adapter.Adapter for pytest using the
// pytest_flakelab plugin to enforce exact test order, pin PYTHONHASHSEED,
// disable conflicting plugins, and stream per-phase JSONL events.
package pytest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/RajavarshanM2007/flakelab/internal/adapter"
)

const (
	// DefaultHashSeed pins Python hash randomization when unspecified.
	DefaultHashSeed = "0"

	// ExitCodeOOM is the conventional exit status when killed by SIGKILL (128+9).
	ExitCodeOOM = 137

	maxJSONLLineBytes = 4 * 1024 * 1024
)

var disabledDiagnosticPlugins = []string{
	"xdist",
	"randomly",
	"random-order",
	"random_order",
	"pytest_random_order",
	"rerunfailures",
	"flaky",
}

// CommandSpec describes a subprocess invocation executed by CommandRunner.
type CommandSpec struct {
	Name    string
	Args    []string
	WorkDir string
	Env     []string
	// TempDir is the host temp directory holding order.txt and events.jsonl
	// for Run invocations. Custom runners (such as Docker) can bind-mount it.
	TempDir string
}

// CommandOutput captures the result of running a CommandSpec.
type CommandOutput struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Err      error
}

// CommandRunner executes a command and returns its captured output and exit code.
// Tests can supply a custom implementation to avoid spawning real pytest.
type CommandRunner func(ctx context.Context, spec CommandSpec) CommandOutput

// Adapter implements adapter.Adapter for pytest.
type Adapter struct {
	// PythonBin is the Python executable used to invoke "-m pytest" (default "python").
	PythonBin string
	// PluginDir is the directory containing the pytest_flakelab package.
	// When set, it is prepended to PYTHONPATH.
	PluginDir string
	// ContainerPluginDir, when set, overrides PluginDir for PYTHONPATH inside
	// a container (and avoids prepending host PYTHONPATH entries).
	ContainerPluginDir string
	// ContainerTempDir, when set, is the POSIX directory inside a container
	// where the per-run TempDir is mounted for order.txt and events.jsonl.
	ContainerTempDir string
	// Runner executes subprocesses. Defaults to exec.CommandContext.
	Runner CommandRunner
}

// New returns a pytest Adapter using defaults for omitted fields.
func New(pythonBin, pluginDir string) *Adapter {
	if pythonBin == "" {
		pythonBin = "python"
	}
	return &Adapter{
		PythonBin: pythonBin,
		PluginDir: pluginDir,
		Runner:    defaultCommandRunner,
	}
}

func (a *Adapter) pythonBin() string {
	if a.PythonBin == "" {
		return "python"
	}
	return a.PythonBin
}

func (a *Adapter) runner() CommandRunner {
	if a.Runner == nil {
		return defaultCommandRunner
	}
	return a.Runner
}

func defaultCommandRunner(ctx context.Context, spec CommandSpec) CommandOutput {
	cmd := exec.CommandContext(ctx, spec.Name, spec.Args...)
	cmd.Dir = spec.WorkDir
	cmd.Env = spec.Env

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return CommandOutput{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode,
		Err:      err,
	}
}

// ExtractFiles returns the unique test file paths referenced by nodeIDs in
// first-seen order so pytest only imports the files needed for a run.
func ExtractFiles(nodeIDs []string) []string {
	seen := make(map[string]struct{}, len(nodeIDs))
	files := make([]string, 0, len(nodeIDs))
	for _, id := range nodeIDs {
		file := id
		if idx := strings.Index(id, "::"); idx >= 0 {
			file = id[:idx]
		}
		file = strings.TrimSpace(file)
		if file == "" {
			continue
		}
		if _, ok := seen[file]; ok {
			continue
		}
		seen[file] = struct{}{}
		files = append(files, file)
	}
	return files
}

// Collect discovers pytest nodeids in req.WorkDir.
func (a *Adapter) Collect(ctx context.Context, req adapter.CollectRequest) ([]string, error) {
	// Clear addopts so repo configs like "addopts = -q" do not stack with "-q"
	// into "-qq" (which prints per-file counts instead of individual nodeids).
	args := []string{"-m", "pytest", "--collect-only", "-q", "-o", "addopts="}
	if req.Diagnostic {
		args = append(args, disablePluginArgs()...)
	}
	args = append(args, req.ExtraArgs...)
	args = append(args, req.Paths...)

	env := a.buildEnv(req.Env, DefaultHashSeed)
	out := a.runner()(ctx, CommandSpec{
		Name:    a.pythonBin(),
		Args:    args,
		WorkDir: req.WorkDir,
		Env:     env,
	})
	// Exit code 5 means "no tests collected", which is a valid empty result.
	if out.ExitCode != 0 && out.ExitCode != 5 {
		detail := strings.TrimSpace(out.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(out.Stdout)
		}
		if out.Err != nil {
			return nil, fmt.Errorf("pytest collect failed (exit %d): %w: %s", out.ExitCode, out.Err, detail)
		}
		return nil, fmt.Errorf("pytest collect failed (exit %d): %s", out.ExitCode, detail)
	}
	return parseCollectedNodeIDs(out.Stdout), nil
}

// Run executes the exact ordered test subset with the pytest_flakelab plugin,
// parses its JSONL phase-event stream, and classifies crashes/OOMs separately
// from assertion failures.
func (a *Adapter) Run(ctx context.Context, req adapter.RunRequest) (adapter.RunResult, error) {
	if len(req.NodeIDs) == 0 {
		return adapter.RunResult{SawFinish: true, FailureKind: adapter.FailureNone}, nil
	}

	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}

	tmpDir, err := os.MkdirTemp("", "flakelab-pytest-*")
	if err != nil {
		return adapter.RunResult{}, fmt.Errorf("pytest run: create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	nodeIDs := req.NodeIDs
	if a.ContainerTempDir != "" {
		nodeIDs = normalizeNodeIDsForPOSIX(req.NodeIDs)
	}

	hostOrderFile := filepath.Join(tmpDir, "order.txt")
	hostJSONLFile := filepath.Join(tmpDir, "events.jsonl")

	cmdOrderFile := hostOrderFile
	cmdJSONLFile := hostJSONLFile
	if a.ContainerTempDir != "" {
		cmdOrderFile = path.Join(a.ContainerTempDir, "order.txt")
		cmdJSONLFile = path.Join(a.ContainerTempDir, "events.jsonl")
	}

	orderContent := strings.Join(nodeIDs, "\n") + "\n"
	if err := os.WriteFile(hostOrderFile, []byte(orderContent), 0o644); err != nil {
		return adapter.RunResult{}, fmt.Errorf("pytest run: write order file: %w", err)
	}

	hashSeed := req.HashSeed
	if hashSeed == "" {
		hashSeed = DefaultHashSeed
	}

	args := []string{
		"-m", "pytest",
		"-p", "pytest_flakelab.plugin",
	}
	if req.Diagnostic {
		args = append(args, disablePluginArgs()...)
		args = append(args, "--flakelab-diagnostic")
	}
	args = append(args,
		"--flakelab-order-file="+cmdOrderFile,
		"--flakelab-jsonl="+cmdJSONLFile,
		"--flakelab-hashseed="+hashSeed,
	)
	args = append(args, req.ExtraArgs...)
	// Pass only the files containing the requested nodeids to avoid unnecessary
	// import-time pollution from unrelated test modules.
	args = append(args, ExtractFiles(nodeIDs)...)

	env := a.buildEnv(req.Env, hashSeed)

	start := time.Now()
	out := a.runner()(ctx, CommandSpec{
		Name:    a.pythonBin(),
		Args:    args,
		WorkDir: req.WorkDir,
		Env:     env,
		TempDir: tmpDir,
	})
	elapsed := time.Since(start)

	var (
		events    []adapter.PhaseEvent
		sawFinish bool
		truncated bool
	)
	if f, openErr := os.Open(hostJSONLFile); openErr == nil {
		parsed, err := ParseJSONL(f)
		_ = f.Close()
		if err != nil {
			return adapter.RunResult{}, fmt.Errorf("pytest run: parse jsonl: %w", err)
		}
		events = parsed.Events
		sawFinish = parsed.SawFinish
		truncated = parsed.Truncated
	} else if !errors.Is(openErr, os.ErrNotExist) {
		return adapter.RunResult{}, fmt.Errorf("pytest run: open jsonl: %w", openErr)
	}

	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	kind, crashed, oom := ClassifyResult(out.ExitCode, sawFinish, events, timedOut)

	res := adapter.RunResult{
		Events:      events,
		ExitCode:    out.ExitCode,
		SawFinish:   sawFinish,
		Truncated:   truncated,
		FailureKind: kind,
		Crashed:     crashed,
		OOM:         oom,
		Duration:    elapsed,
		Stdout:      out.Stdout,
		Stderr:      out.Stderr,
	}
	if out.Err != nil {
		res.Error = out.Err.Error()
	}
	return res, nil
}

// ParsedJSONL holds the events and session metadata extracted from a JSONL stream.
type ParsedJSONL struct {
	Events     []adapter.PhaseEvent
	SawFinish  bool
	ExitStatus *int
	Truncated  bool
}

type rawEvent struct {
	NodeID     string  `json:"nodeid"`
	Phase      string  `json:"phase"`
	Outcome    string  `json:"outcome"`
	DurationMS float64 `json:"duration_ms"`
	ErrorSig   string  `json:"error_sig"`
	Attempt    int     `json:"attempt"`
	ExitStatus *int    `json:"exit_status"`
}

// ParseJSONL reads phase events and session completion markers from a JSONL
// stream. A truncated/corrupt line (for instance from SIGKILL/OOM mid-write)
// is skipped and flagged via Truncated so earlier events remain preserved.
func ParseJSONL(r io.Reader) (ParsedJSONL, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxJSONLLineBytes)

	var out ParsedJSONL
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var raw rawEvent
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			out.Truncated = true
			continue
		}
		switch raw.Phase {
		case "session_finish":
			out.SawFinish = true
			if raw.ExitStatus != nil {
				status := *raw.ExitStatus
				out.ExitStatus = &status
			}
		case "setup", "call", "teardown":
			out.Events = append(out.Events, adapter.PhaseEvent{
				NodeID:     raw.NodeID,
				Phase:      raw.Phase,
				Outcome:    raw.Outcome,
				DurationMS: raw.DurationMS,
				ErrorSig:   raw.ErrorSig,
				Attempt:    raw.Attempt,
			})
		}
	}
	if err := scanner.Err(); err != nil {
		return out, err
	}
	return out, nil
}

// ClassifyResult distinguishes OOM kills (exit code 137), crashes/missing
// finish events, timeouts, assertion failures, and infrastructure errors.
func ClassifyResult(exitCode int, sawFinish bool, events []adapter.PhaseEvent, timedOut bool) (kind adapter.FailureKind, crashed bool, oom bool) {
	if timedOut {
		return adapter.FailureTimeout, true, false
	}
	if exitCode == ExitCodeOOM {
		return adapter.FailureOOM, true, true
	}
	if !sawFinish {
		return adapter.FailureCrash, true, false
	}
	for _, ev := range events {
		if ev.Outcome == "failed" {
			return adapter.FailureAssertion, false, false
		}
	}
	if exitCode > 128 {
		return adapter.FailureCrash, true, false
	}
	if exitCode != 0 {
		return adapter.FailureInfra, false, false
	}
	return adapter.FailureNone, false, false
}

func disablePluginArgs() []string {
	args := make([]string, 0, len(disabledDiagnosticPlugins)*2)
	for _, name := range disabledDiagnosticPlugins {
		args = append(args, "-p", "no:"+name)
	}
	return args
}

func parseCollectedNodeIDs(stdout string) []string {
	var ids []string
	for _, raw := range strings.Split(stdout, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "=") || strings.HasPrefix(line, "no tests ran") || strings.HasPrefix(line, "warnings summary") {
			break
		}
		if strings.Contains(line, "::") {
			ids = append(ids, line)
		}
	}
	return ids
}

func normalizeNodeIDsForPOSIX(nodeIDs []string) []string {
	out := make([]string, len(nodeIDs))
	for i, id := range nodeIDs {
		if idx := strings.Index(id, "::"); idx >= 0 {
			out[i] = strings.ReplaceAll(id[:idx], "\\", "/") + id[idx:]
		} else {
			out[i] = strings.ReplaceAll(id, "\\", "/")
		}
	}
	return out
}

func (a *Adapter) buildEnv(base []string, hashSeed string) []string {
	if a.ContainerPluginDir != "" {
		env := append([]string(nil), base...)
		env = setEnv(env, "PYTHONHASHSEED", hashSeed)
		env = setEnv(env, "PYTHONPATH", a.ContainerPluginDir)
		return env
	}
	return buildEnv(base, hashSeed, a.PluginDir)
}

func buildEnv(base []string, hashSeed, pluginDir string) []string {
	var env []string
	if len(base) > 0 {
		env = append(env, base...)
	} else {
		env = append(env, os.Environ()...)
	}
	env = setEnv(env, "PYTHONHASHSEED", hashSeed)
	if pluginDir != "" {
		existing := getEnv(env, "PYTHONPATH")
		newVal := pluginDir
		if existing != "" {
			newVal = pluginDir + string(os.PathListSeparator) + existing
		}
		env = setEnv(env, "PYTHONPATH", newVal)
	}
	return env
}

func getEnv(env []string, key string) string {
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func setEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if k, _, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, key) {
			if !replaced {
				out = append(out, key+"="+value)
				replaced = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, key+"="+value)
	}
	return out
}
