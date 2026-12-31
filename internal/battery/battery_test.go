package battery

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/RajavarshanM2007/flakelab/internal/adapter"
	"github.com/RajavarshanM2007/flakelab/internal/sandbox"
	"github.com/RajavarshanM2007/flakelab/internal/store"
)

type fakeSandbox struct {
	name string
	caps sandbox.Capabilities
}

func (f fakeSandbox) Name() string                      { return f.name }
func (f fakeSandbox) Capabilities() sandbox.Capabilities { return f.caps }
func (f fakeSandbox) Exec(ctx context.Context, req sandbox.ExecRequest) (sandbox.ExecResult, error) {
	return sandbox.ExecResult{}, nil
}

type fakeRunner struct {
	fn    func(sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) adapter.RunResult
	calls []adapter.RunRequest
}

func (f *fakeRunner) Run(ctx context.Context, sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) (adapter.RunResult, error) {
	f.calls = append(f.calls, req)
	return f.fn(sb, c, req), nil
}

func resultFor(victim string, failed bool) adapter.RunResult {
	outcome := "passed"
	exitCode := 0
	kind := adapter.FailureNone
	errSig := ""
	if failed {
		outcome = "failed"
		exitCode = 1
		kind = adapter.FailureAssertion
		errSig = "AssertionError:deadbeef0001"
	}
	return adapter.RunResult{
		Events: []adapter.PhaseEvent{
			{NodeID: victim, Phase: "call", Outcome: outcome, DurationMS: 1.5, ErrorSig: errSig, Attempt: 1},
		},
		ExitCode:    exitCode,
		SawFinish:   true,
		FailureKind: kind,
	}
}

func contains(ids []string, target string) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}

func newTestBattery(runner TestRunner, db *store.Store) *Battery {
	return &Battery{
		Runner:         runner,
		ControlSandbox: fakeSandbox{name: "local"},
		CPUSandbox:     fakeSandbox{name: "docker", caps: sandbox.Capabilities{CPUQuota: true}},
		NetSandbox:     fakeSandbox{name: "docker", caps: sandbox.Capabilities{NetworkIsolation: true}},
		Store:          db,
	}
}

func TestBatteryOrderDependentFileThenTestDDMinAndReplayStore(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()

	victim := "tests/test_victim.py::test_target"
	polluter := "tests/test_p2.py::test_dirty"
	prefix := []string{
		"tests/test_p1.py::test_a",
		"tests/test_p1.py::test_b",
		"tests/test_p2.py::test_clean",
		polluter,
		"tests/test_p3.py::test_c",
		"tests/test_p4.py::test_d",
	}

	runner := &fakeRunner{
		fn: func(sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) adapter.RunResult {
			// Passes alone; fails iff polluter runs before victim.
			return resultFor(victim, contains(req.NodeIDs, polluter))
		},
	}

	b := newTestBattery(runner, db)
	res, err := b.Diagnose(ctx, victim, prefix, Config{
		RunID:       "run-od",
		WorkDir:     "/repo",
		HashSeed:    "13",
		AloneTrials: 6,
		Diagnostic:  true,
	})
	if err != nil {
		t.Fatalf("Diagnose error: %v", err)
	}
	if res.Verdict != VerdictOrderDependent {
		t.Fatalf("Verdict = %s, want %s (%+v)", res.Verdict, VerdictOrderDependent, res)
	}
	if !reflect.DeepEqual(res.GuiltyFiles, []string{"tests/test_p2.py"}) {
		t.Fatalf("GuiltyFiles = %v, want [tests/test_p2.py]", res.GuiltyFiles)
	}
	if !reflect.DeepEqual(res.Polluters, []string{polluter}) {
		t.Fatalf("Polluters = %v, want [%s]", res.Polluters, polluter)
	}
	if res.CILow <= 0 || res.CIHigh != 1 || res.ReproRate != 1 {
		t.Fatalf("unexpected confidence bounds: rate=%f [%f, %f]", res.ReproRate, res.CILow, res.CIHigh)
	}
	if len(res.ExperimentIDs) == 0 {
		t.Fatal("expected persisted experiment IDs")
	}

	// Verify any saved experiment can be loaded with config JSON and exact order for replay.
	rec, err := db.LoadExperiment(ctx, res.ExperimentIDs[0])
	if err != nil {
		t.Fatalf("LoadExperiment failed: %v", err)
	}
	if !reflect.DeepEqual(rec.Experiment.Order, []string{victim}) {
		t.Fatalf("unexpected alone experiment order: %v", rec.Experiment.Order)
	}
	var cfgRoundTrip Config
	if err := json.Unmarshal([]byte(rec.Experiment.Env["flakelab_config"]), &cfgRoundTrip); err != nil {
		t.Fatalf("invalid saved flakelab_config JSON: %v", err)
	}
	if cfgRoundTrip.HashSeed != "13" {
		t.Fatalf("saved HashSeed = %q, want 13", cfgRoundTrip.HashSeed)
	}

	verdicts, err := db.ListPolluters(ctx, "run-od")
	if err != nil || len(verdicts) != 1 || verdicts[0].Verdict != string(VerdictOrderDependent) {
		t.Fatalf("unexpected stored verdicts: (%+v, %v)", verdicts, err)
	}
}

func TestBatteryCPUSensitive(t *testing.T) {
	victim := "tests/test_timing.py::test_race"
	aloneCount := 0
	cpuCount := 0

	runner := &fakeRunner{
		fn: func(sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) adapter.RunResult {
			if c.CPUs > 0 {
				cpuCount++
				// Fails 5/6 (~83%) under --cpus=0.25.
				return resultFor(victim, cpuCount <= 5)
			}
			aloneCount++
			// Mixed alone: fails 1/6 (~17%).
			return resultFor(victim, aloneCount == 2)
		},
	}

	b := newTestBattery(runner, nil)
	res, err := b.Diagnose(context.Background(), victim, nil, Config{
		AloneTrials: 6,
		CPUTrials:   6,
		CPUQuota:    0.25,
	})
	if err != nil {
		t.Fatalf("Diagnose error: %v", err)
	}
	if res.Verdict != VerdictCPUSensitive {
		t.Fatalf("Verdict = %s, want %s (%+v)", res.Verdict, VerdictCPUSensitive, res)
	}
}

func TestBatteryNetworkDependent(t *testing.T) {
	victim := "tests/test_http.py::test_api"
	aloneCount := 0

	runner := &fakeRunner{
		fn: func(sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) adapter.RunResult {
			if c.Network == sandbox.NetworkNone {
				// Fails consistently without external network.
				return resultFor(victim, true)
			}
			aloneCount++
			// Mixed alone (1/6) so CPU stage runs first and doesn't spike, then net spikes.
			return resultFor(victim, c.CPUs == 0 && aloneCount == 1)
		},
	}

	b := newTestBattery(runner, nil)
	res, err := b.Diagnose(context.Background(), victim, nil, Config{
		AloneTrials: 6,
		CPUTrials:   6,
		NetTrials:   6,
	})
	if err != nil {
		t.Fatalf("Diagnose error: %v", err)
	}
	if res.Verdict != VerdictNetworkDependent {
		t.Fatalf("Verdict = %s, want %s (%+v)", res.Verdict, VerdictNetworkDependent, res)
	}
}

func TestBatteryBrittle(t *testing.T) {
	victim := "tests/test_state.py::test_needs_setup"
	prefix := []string{"tests/test_setup.py::test_init"}

	runner := &fakeRunner{
		fn: func(sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) adapter.RunResult {
			// Fails alone, passes when preceded by suite prefix.
			return resultFor(victim, len(req.NodeIDs) == 1)
		},
	}

	b := newTestBattery(runner, nil)
	res, err := b.Diagnose(context.Background(), victim, prefix, Config{AloneTrials: 4})
	if err != nil {
		t.Fatalf("Diagnose error: %v", err)
	}
	if res.Verdict != VerdictBrittle {
		t.Fatalf("Verdict = %s, want %s (%+v)", res.Verdict, VerdictBrittle, res)
	}
}

func TestBatteryBroken(t *testing.T) {
	victim := "tests/test_bug.py::test_crash"
	prefix := []string{"tests/test_setup.py::test_init"}

	runner := &fakeRunner{
		fn: func(sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) adapter.RunResult {
			return resultFor(victim, true)
		},
	}

	b := newTestBattery(runner, nil)
	res, err := b.Diagnose(context.Background(), victim, prefix, Config{AloneTrials: 4})
	if err != nil {
		t.Fatalf("Diagnose error: %v", err)
	}
	if res.Verdict != VerdictBroken {
		t.Fatalf("Verdict = %s, want %s (%+v)", res.Verdict, VerdictBroken, res)
	}
}

func TestBatteryUnexplained(t *testing.T) {
	victim := "tests/test_mystery.py::test_cosmic_ray"
	prefix := []string{"tests/test_a.py::test_1"}

	t.Run("passes everywhere", func(t *testing.T) {
		runner := &fakeRunner{
			fn: func(sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) adapter.RunResult {
				return resultFor(victim, false)
			},
		}
		b := newTestBattery(runner, nil)
		res, err := b.Diagnose(context.Background(), victim, prefix, Config{AloneTrials: 6, NetTrials: 6})
		if err != nil {
			t.Fatalf("Diagnose error: %v", err)
		}
		if res.Verdict != VerdictUnexplained {
			t.Fatalf("Verdict = %s, want %s (%+v)", res.Verdict, VerdictUnexplained, res)
		}
	})

	t.Run("mixed alone without cpu or net spike", func(t *testing.T) {
		n := 0
		runner := &fakeRunner{
			fn: func(sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) adapter.RunResult {
				n++
				// Constant ~33% failure rate across control, cpu, and net.
				return resultFor(victim, n%3 == 0)
			},
		}
		b := newTestBattery(runner, nil)
		res, err := b.Diagnose(context.Background(), victim, prefix, Config{AloneTrials: 6, CPUTrials: 6, NetTrials: 6})
		if err != nil {
			t.Fatalf("Diagnose error: %v", err)
		}
		if res.Verdict != VerdictUnexplained {
			t.Fatalf("Verdict = %s, want %s (%+v)", res.Verdict, VerdictUnexplained, res)
		}
	})
}

func TestBatteryFailsOnInfraErrorInsteadOfPassing(t *testing.T) {
	victim := "test_env_leak.py::test_victim_env_clean"
	runner := &fakeRunner{
		fn: func(sb sandbox.Sandbox, c sandbox.Constraints, req adapter.RunRequest) adapter.RunResult {
			return adapter.RunResult{
				ExitCode:    3,
				SawFinish:   true,
				FailureKind: adapter.FailureInfra,
				Stderr:      "INTERNALERROR> PluginValidationError: unknown hook",
			}
		},
	}
	b := newTestBattery(runner, nil)
	_, err := b.Diagnose(context.Background(), victim, nil, Config{AloneTrials: 2})
	if err == nil {
		t.Fatal("expected error on FailureInfra, got nil")
	}
}

func TestPytestRunnerUsesContainerPythonForDocker(t *testing.T) {
	var gotCmd string
	var gotArgs []string
	var gotEnv []string
	dk := sandbox.NewDocker(sandbox.DockerConfig{
		Image:     "flakelab-testbed",
		PluginDir: "/host/plugin",
		Runner: func(ctx context.Context, name string, args []string, workDir string, env []string) sandbox.ExecResult {
			gotCmd = name
			gotArgs = args
			gotEnv = env
			return sandbox.ExecResult{ExitCode: 0}
		},
	})
	_ = gotEnv

	r := NewPytestRunnerWithContainer("py", "python3", "/host/plugin")
	_, err := r.Run(context.Background(), dk, sandbox.Constraints{}, adapter.RunRequest{
		WorkDir:    "/host/repo",
		NodeIDs:    []string{"test_env_leak.py::test_victim_env_clean"},
		HashSeed:   "0",
		Diagnostic: true,
	})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if gotCmd != "docker" {
		t.Fatalf("expected docker binary, got %q", gotCmd)
	}
	foundPython3 := false
	foundTempMount := false
	foundContainerPP := false
	for i, a := range gotArgs {
		if a == "flakelab-testbed" && i+1 < len(gotArgs) && gotArgs[i+1] == "python3" {
			foundPython3 = true
		}
		if a == "-v" && i+1 < len(gotArgs) && len(gotArgs[i+1]) > len(":/tmp/flakelab") {
			if gotArgs[i+1][len(gotArgs[i+1])-len(":/tmp/flakelab"):] == ":/tmp/flakelab" {
				foundTempMount = true
			}
		}
		if a == "-e" && i+1 < len(gotArgs) && gotArgs[i+1] == "PYTHONPATH=/opt/flakelab/plugin" {
			foundContainerPP = true
		}
	}
	if !foundPython3 {
		t.Fatalf("expected python3 after image name in docker args: %v", gotArgs)
	}
	if !foundTempMount {
		t.Fatalf("expected temp dir mount :/tmp/flakelab in docker args: %v", gotArgs)
	}
	if !foundContainerPP {
		t.Fatalf("expected PYTHONPATH=/opt/flakelab/plugin in docker args: %v", gotArgs)
	}
}
