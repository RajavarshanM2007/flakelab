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
