package store

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMigrationsIdempotentOnFileDB(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "flakelab.db")

	s1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("first Open failed: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}

	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("second Open (idempotent migrate) failed: %v", err)
	}
	defer s2.Close()
}

func TestSaveAndLoadExperimentForReplay(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	run := Run{
		ID:       "run-001",
		RepoDir:  "/repo",
		Command:  "pytest",
		HashSeed: "42",
		GitSHA:   "abc1234",
		Status:   "running",
	}
	if err := s.SaveRun(ctx, run); err != nil {
		t.Fatalf("SaveRun failed: %v", err)
	}

	gotRun, err := s.GetRun(ctx, "run-001")
	if err != nil {
		t.Fatalf("GetRun failed: %v", err)
	}
	if gotRun.HashSeed != "42" || gotRun.GitSHA != "abc1234" {
		t.Fatalf("unexpected run: %+v", gotRun)
	}

	exp := Experiment{
		ID:           "exp-001",
		RunID:        "run-001",
		VictimNodeID: "tests/test_victim.py::test_target",
		Order:        []string{"tests/test_p1.py::test_a", "tests/test_p2.py::test_b", "tests/test_victim.py::test_target"},
		OrderHash:    "hash123",
		Kind:         "ddmin",
		HashSeed:     "42",
		Env:          map[string]string{"TZ": "UTC", "PYTHONHASHSEED": "42"},
		Reproduced:   true,
		Trials:       3,
		FailureKind:  "assertion",
		ExitCode:     1,
		SawFinish:    true,
		DurationMS:   123.4,
		CreatedAt:    time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC),
	}
	if err := s.SaveExperiment(ctx, exp); err != nil {
		t.Fatalf("SaveExperiment failed: %v", err)
	}

	attempts := []Attempt{
		{NodeID: "tests/test_p1.py::test_a", Phase: "call", AttemptNum: 1, Outcome: "passed", DurationMS: 1.1},
		{NodeID: "tests/test_victim.py::test_target", Phase: "call", AttemptNum: 1, Outcome: "failed", DurationMS: 2.2, ErrorSig: "AssertionError:111111aaaaaa"},
		{NodeID: "tests/test_victim.py::test_target", Phase: "call", AttemptNum: 2, Outcome: "passed", DurationMS: 1.9},
	}
	if err := s.SaveAttempts(ctx, "exp-001", attempts); err != nil {
		t.Fatalf("SaveAttempts failed: %v", err)
	}

	rec, err := s.LoadExperiment(ctx, "exp-001")
	if err != nil {
		t.Fatalf("LoadExperiment failed: %v", err)
	}
	if !reflect.DeepEqual(rec.Experiment.Order, exp.Order) {
		t.Fatalf("Order = %v, want %v", rec.Experiment.Order, exp.Order)
	}
	if !reflect.DeepEqual(rec.Experiment.Env, exp.Env) {
		t.Fatalf("Env = %v, want %v", rec.Experiment.Env, exp.Env)
	}
	if !rec.Experiment.Reproduced || !rec.Experiment.SawFinish || rec.Experiment.FailureKind != "assertion" {
		t.Fatalf("unexpected experiment metadata: %+v", rec.Experiment)
	}
	if len(rec.Attempts) != 3 {
		t.Fatalf("len(Attempts) = %d, want 3", len(rec.Attempts))
	}
	if rec.Attempts[1].Outcome != "failed" || rec.Attempts[1].ErrorSig != "AssertionError:111111aaaaaa" {
		t.Fatalf("failed attempt not preserved: %+v", rec.Attempts[1])
	}
	if rec.Attempts[2].Outcome != "passed" || rec.Attempts[2].AttemptNum != 2 {
		t.Fatalf("retry pass attempt mismatch: %+v", rec.Attempts[2])
	}
}

func TestRetryFlipsView(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	if err := s.SaveRun(ctx, Run{ID: "run-flip", RepoDir: "/repo", Command: "pytest"}); err != nil {
		t.Fatalf("SaveRun failed: %v", err)
	}
	if err := s.SaveExperiment(ctx, Experiment{
		ID:           "exp-flip",
		RunID:        "run-flip",
		VictimNodeID: "tests/t.py::test_flaky",
		Order:        []string{"tests/t.py::test_flaky", "tests/t.py::test_clean", "tests/t.py::test_always_fail"},
		OrderHash:    "h1",
	}); err != nil {
		t.Fatalf("SaveExperiment failed: %v", err)
	}

	err = s.SaveAttempts(ctx, "exp-flip", []Attempt{
		// Flaky: failed then passed -> MUST appear in retry_flips.
		{NodeID: "tests/t.py::test_flaky", Phase: "call", AttemptNum: 1, Outcome: "failed", ErrorSig: "AssertionError:abc123"},
		{NodeID: "tests/t.py::test_flaky", Phase: "call", AttemptNum: 2, Outcome: "passed"},
		// Clean: always passed -> must NOT appear.
		{NodeID: "tests/t.py::test_clean", Phase: "call", AttemptNum: 1, Outcome: "passed"},
		// Deterministic failure: always failed -> must NOT appear.
		{NodeID: "tests/t.py::test_always_fail", Phase: "call", AttemptNum: 1, Outcome: "failed", ErrorSig: "ValueError:def456"},
		{NodeID: "tests/t.py::test_always_fail", Phase: "call", AttemptNum: 2, Outcome: "failed", ErrorSig: "ValueError:def456"},
	})
	if err != nil {
		t.Fatalf("SaveAttempts failed: %v", err)
	}

	flips, err := s.ListRetryFlips(ctx, "run-flip")
	if err != nil {
		t.Fatalf("ListRetryFlips failed: %v", err)
	}
	if len(flips) != 1 {
		t.Fatalf("len(flips) = %d, want 1 (%+v)", len(flips), flips)
	}
	f := flips[0]
	if f.NodeID != "tests/t.py::test_flaky" || f.Phase != "call" ||
		f.AttemptCount != 2 || f.FailedAttempts != 1 || f.PassedAttempts != 1 ||
		f.ErrorSigs != "AssertionError:abc123" || f.MaxAttemptNum != 2 {
		t.Fatalf("unexpected RetryFlip row: %+v", f)
	}
}

func TestPolluterVerdictsAndQuarantineCRUD(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	if err := s.SaveRun(ctx, Run{ID: "run-p", RepoDir: "/repo", Command: "pytest"}); err != nil {
		t.Fatalf("SaveRun failed: %v", err)
	}

	id, err := s.SavePolluterVerdict(ctx, PolluterVerdict{
		RunID:           "run-p",
		VictimNodeID:    "tests/t.py::test_victim",
		PolluterNodeIDs: []string{"tests/t.py::test_p1", "tests/t.py::test_p2"},
		OrderHash:       "pairhash",
		ReproRate:       0.75,
		CILow:           0.40,
		CIHigh:          0.93,
		Trials:          8,
		Failures:        6,
		Verdict:         "confirmed",
		UsedDDMin:       true,
	})
	if err != nil || id <= 0 {
		t.Fatalf("SavePolluterVerdict = (%d, %v), want positive ID", id, err)
	}

	polluters, err := s.ListPolluters(ctx, "run-p")
	if err != nil {
		t.Fatalf("ListPolluters failed: %v", err)
	}
	if len(polluters) != 1 || !reflect.DeepEqual(polluters[0].PolluterNodeIDs, []string{"tests/t.py::test_p1", "tests/t.py::test_p2"}) || !polluters[0].UsedDDMin {
		t.Fatalf("unexpected polluters: %+v", polluters)
	}

	if err := s.UpsertQuarantine(ctx, QuarantineEntry{
		NodeID:          "tests/t.py::test_victim",
		Reason:          "order-dependent",
		RunID:           "run-p",
		PolluterNodeIDs: []string{"tests/t.py::test_p1", "tests/t.py::test_p2"},
		Status:          "active",
	}); err != nil {
		t.Fatalf("UpsertQuarantine failed: %v", err)
	}

	// Update existing quarantine entry to released.
	if err := s.UpsertQuarantine(ctx, QuarantineEntry{
		NodeID: "tests/t.py::test_victim",
		Reason: "fixed",
		RunID:  "run-p",
		Status: "released",
	}); err != nil {
		t.Fatalf("second UpsertQuarantine failed: %v", err)
	}

	entries, err := s.ListQuarantine(ctx)
	if err != nil {
		t.Fatalf("ListQuarantine failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Status != "released" || entries[0].Reason != "fixed" {
		t.Fatalf("unexpected quarantine entries: %+v", entries)
	}
}

func TestNotFoundErrors(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	if _, err := s.GetRun(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRun(missing) err = %v, want ErrNotFound", err)
	}
	if _, err := s.LoadExperiment(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LoadExperiment(missing) err = %v, want ErrNotFound", err)
	}
}
