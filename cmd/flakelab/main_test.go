package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RajavarshanM2007/flakelab/internal/adapter"
	"github.com/RajavarshanM2007/flakelab/internal/battery"
	"github.com/RajavarshanM2007/flakelab/internal/sandbox"
	"github.com/RajavarshanM2007/flakelab/internal/store"
)

type cliFakeRunner struct {
	polluter string
}

func (r cliFakeRunner) Run(ctx context.Context, sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) (adapter.RunResult, error) {
	victim := req.NodeIDs[len(req.NodeIDs)-1]
	failed := false
	for _, id := range req.NodeIDs[:len(req.NodeIDs)-1] {
		if id == r.polluter {
			failed = true
			break
		}
	}
	outcome := "passed"
	exitCode := 0
	kind := adapter.FailureNone
	if failed {
		outcome = "failed"
		exitCode = 1
		kind = adapter.FailureAssertion
	}
	return adapter.RunResult{
		Events:      []adapter.PhaseEvent{{NodeID: victim, Phase: "call", Outcome: outcome, DurationMS: 1.0, Attempt: 1}},
		ExitCode:    exitCode,
		SawFinish:   true,
		FailureKind: kind,
	}, nil
}

func TestCLIRunReplayHistoryAndQuarantine(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "flakelab.db")
	victim := "test_env_leak.py::test_victim_env_clean"
	polluter := "test_env_leak.py::test_polluter_sets_env"

	deps := cliDeps{
		runnerFactory: func(pythonBin, pluginDir string) battery.TestRunner {
			return cliFakeRunner{polluter: polluter}
		},
		collector: func(ctx context.Context, pythonBin, pluginDir, workDir string) ([]string, error) {
			return []string{"test_dummy.py::test_0", polluter, victim}, nil
		},
	}

	// 1. flakelab run --json
	var stdout, stderr bytes.Buffer
	code := runCLI(ctx, []string{"run", victim, "--db", dbPath, "--budget", "20", "--json"}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("run exited %d, stderr=%s", code, stderr.String())
	}
	var parsed map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid run JSON: %v\n%s", err, stdout.String())
	}
	if parsed["verdict"] != "order-dependent" {
		t.Fatalf("verdict = %v, want order-dependent", parsed["verdict"])
	}
	replayID, _ := parsed["replay_id"].(string)
	if replayID == "" {
		t.Fatalf("missing replay_id in JSON output: %v", parsed)
	}

	// 2. flakelab replay <experiment-id>
	stdout.Reset()
	stderr.Reset()
	code = runCLI(ctx, []string{"replay", replayID, "--db", dbPath}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("replay exited %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "matched=true") {
		t.Fatalf("expected matched=true in replay output:\n%s", stdout.String())
	}

	// 3. flakelab history
	stdout.Reset()
	stderr.Reset()
	code = runCLI(ctx, []string{"history", "--db", dbPath}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("history exited %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), replayID) {
		t.Fatalf("expected replay experiment ID in history:\n%s", stdout.String())
	}

	// 4. flakelab quarantine add / list / expire
	stdout.Reset()
	stderr.Reset()
	code = runCLI(ctx, []string{"quarantine", "add", victim, "--db", dbPath, "--ttl", "1ms", "--reason", "env-leak", "--polluters", polluter}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("quarantine add exited %d, stderr=%s", code, stderr.String())
	}
	time.Sleep(10 * time.Millisecond)

	stdout.Reset()
	stderr.Reset()
	code = runCLI(ctx, []string{"quarantine", "expire", "--db", dbPath}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("quarantine expire exited %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "expired 1") {
		t.Fatalf("expected 'expired 1', got: %s", stdout.String())
	}

	// Verify DB reflects expired status.
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	entries, err := db.ListQuarantine(ctx)
	if err != nil || len(entries) != 1 || entries[0].Status != "expired" {
		t.Fatalf("unexpected quarantine entries: (%+v, %v)", entries, err)
	}
}

func TestCLIPersistsPythonAndResolvesRelativePluginDirAndDecouplesDocker(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "flakelab.db")
	victim := "test_env_leak.py::test_victim_env_clean"
	polluter := "test_env_leak.py::test_polluter_sets_env"

	var recordedPython []string
	var recordedContainerPython []string
	var recordedPluginDir []string
	hostCollectCalled := 0
	dockerCollectCalled := 0
	var dockerCollectPython string

	deps := cliDeps{
		containerRunnerFactory: func(pythonBin, containerPythonBin, pluginDir string) battery.TestRunner {
			recordedPython = append(recordedPython, pythonBin)
			recordedContainerPython = append(recordedContainerPython, containerPythonBin)
			recordedPluginDir = append(recordedPluginDir, pluginDir)
			return cliFakeRunner{polluter: polluter}
		},
		collector: func(ctx context.Context, pythonBin, pluginDir, workDir string) ([]string, error) {
			hostCollectCalled++
			return []string{polluter, victim}, nil
		},
		dockerCollector: func(ctx context.Context, dk *sandbox.Docker, containerPythonBin, pluginDir, workDir string) ([]string, error) {
			dockerCollectCalled++
			dockerCollectPython = containerPythonBin
			return []string{polluter, victim}, nil
		},
	}

	// 1. Local run with --python py and relative --plugin-dir plugin --workdir testbed.
	var stdout, stderr bytes.Buffer
	code := runCLI(ctx, []string{"run", victim, "--workdir", "testbed", "--plugin-dir", "plugin", "--python", "py", "--db", dbPath, "--json"}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("local run exited %d, stderr=%s", code, stderr.String())
	}
	if hostCollectCalled != 1 || dockerCollectCalled != 0 {
		t.Fatalf("expected host collect only, got host=%d docker=%d", hostCollectCalled, dockerCollectCalled)
	}
	if !filepath.IsAbs(recordedPluginDir[0]) {
		t.Fatalf("pluginDir was not converted to absolute path: %q", recordedPluginDir[0])
	}
	var parsed map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid run JSON: %v", err)
	}
	localReplayID, _ := parsed["replay_id"].(string)

	// 2. Local replay WITHOUT --python must reuse "py".
	stdout.Reset()
	stderr.Reset()
	code = runCLI(ctx, []string{"replay", localReplayID, "--db", dbPath}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("local replay exited %d, stderr=%s", code, stderr.String())
	}
	if got := recordedPython[len(recordedPython)-1]; got != "py" {
		t.Fatalf("replay python = %q, want py", got)
	}

	// 3. Docker run with --python py must collect inside docker using "python3".
	stdout.Reset()
	stderr.Reset()
	code = runCLI(ctx, []string{"run", victim, "--workdir", "testbed", "--plugin-dir", "plugin", "--sandbox", "docker", "--image", "flakelab-testbed", "--python", "py", "--db", dbPath, "--json"}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("docker run exited %d, stderr=%s", code, stderr.String())
	}
	if dockerCollectCalled != 1 || dockerCollectPython != "python3" {
		t.Fatalf("expected docker collect with python3, got calls=%d python=%q", dockerCollectCalled, dockerCollectPython)
	}
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid docker run JSON: %v", err)
	}
	dockerReplayID, _ := parsed["replay_id"].(string)

	// 4. Docker replay WITHOUT --image or --container-python must reuse saved values.
	stdout.Reset()
	stderr.Reset()
	code = runCLI(ctx, []string{"replay", dockerReplayID, "--db", dbPath}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("docker replay exited %d, stderr=%s", code, stderr.String())
	}
	if got := recordedContainerPython[len(recordedContainerPython)-1]; got != "python3" {
		t.Fatalf("docker replay container python = %q, want python3", got)
	}
}
