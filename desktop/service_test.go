package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/RajavarshanM2007/flakelab/internal/adapter"
	"github.com/RajavarshanM2007/flakelab/internal/battery"
	"github.com/RajavarshanM2007/flakelab/internal/sandbox"
	"github.com/RajavarshanM2007/flakelab/internal/store"
)

func TestFlakelabServiceListRunsAndGetRunDetails(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	svc := NewFlakelabService()
	svc.UpdateSettings(Settings{DBPath: dbPath})

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	if err := db.SaveRun(ctx, store.Run{
		ID:       "run-1",
		RepoDir:  "/repo/testbed",
		Command:  "flakelab battery",
		HashSeed: "0",
		Status:   "completed",
	}); err != nil {
		t.Fatalf("SaveRun: %v", err)
	}
	if err := db.SaveExperiment(ctx, store.Experiment{
		ID:           "run-1-order_prefix-0002",
		RunID:        "run-1",
		VictimNodeID: "test_env_leak.py::test_victim_env_clean",
		Order:        []string{"test_env_leak.py::test_polluter_sets_env", "test_env_leak.py::test_victim_env_clean"},
		OrderHash:    "abc",
		Kind:         "order_prefix",
		HashSeed:     "0",
		Env:          map[string]string{"flakelab_sandbox": "local"},
		Reproduced:   true,
		FailureKind:  string(adapter.FailureAssertion),
		ExitCode:     1,
		SawFinish:    true,
	}); err != nil {
		t.Fatalf("SaveExperiment: %v", err)
	}
	if _, err := db.SavePolluterVerdict(ctx, store.PolluterVerdict{
		RunID:           "run-1",
		VictimNodeID:    "test_env_leak.py::test_victim_env_clean",
		PolluterNodeIDs: []string{"test_env_leak.py::test_polluter_sets_env"},
		OrderHash:       "abc",
		ReproRate:       1.0,
		CILow:           0.21,
		CIHigh:          1.0,
		Trials:          1,
		Failures:        1,
		Verdict:         string(battery.VerdictOrderDependent),
	}); err != nil {
		t.Fatalf("SavePolluterVerdict: %v", err)
	}

	runs, err := svc.ListRuns()
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 || runs[0].Verdict != "order-dependent" || runs[0].ReplayID != "run-1-order_prefix-0002" {
		t.Fatalf("unexpected runs: %+v", runs)
	}

	details, err := svc.GetRunDetails("run-1")
	if err != nil {
		t.Fatalf("GetRunDetails: %v", err)
	}
	if details.Result.Verdict != battery.VerdictOrderDependent || len(details.Experiments) != 1 {
		t.Fatalf("unexpected details: %+v", details)
	}
	if sandbox.NetworkNone != "none" {
		t.Fatal("unexpected NetworkNone")
	}
}
