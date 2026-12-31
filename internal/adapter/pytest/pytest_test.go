package pytest

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/RajavarshanM2007/flakelab/internal/adapter"
)

func TestExtractFilesDeduplicatesAndPreservesOrder(t *testing.T) {
	nodeIDs := []string{
		"tests/test_b.py::test_two",
		"tests/test_a.py::TestSuite::test_one[x::y]",
		"tests/test_b.py::test_three",
		"tests/test_c.py",
	}
	got := ExtractFiles(nodeIDs)
	want := []string{"tests/test_b.py", "tests/test_a.py", "tests/test_c.py"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractFiles = %v, want %v", got, want)
	}
}

func TestParseJSONLPhaseEventsAndFinish(t *testing.T) {
	stream := strings.Join([]string{
		`{"nodeid":"tests/test_a.py::test_one","phase":"setup","outcome":"passed","duration_ms":1.2,"error_sig":"","attempt":1}`,
		`{"nodeid":"tests/test_a.py::test_one","phase":"call","outcome":"failed","duration_ms":4.5,"error_sig":"AssertionError:deadbeef0123","attempt":1}`,
		`{"nodeid":"tests/test_a.py::test_one","phase":"teardown","outcome":"passed","duration_ms":0.4,"error_sig":"","attempt":1}`,
		`{"nodeid":"tests/test_a.py::test_one","phase":"call","outcome":"passed","duration_ms":3.1,"error_sig":"","attempt":2}`,
		`{"phase":"session_finish","outcome":"finished","exit_status":0,"collected":1,"hashseed":"42"}`,
	}, "\n")

	parsed, err := ParseJSONL(strings.NewReader(stream))
	if err != nil {
		t.Fatalf("ParseJSONL error: %v", err)
	}
	if !parsed.SawFinish {
		t.Fatal("expected SawFinish=true")
	}
	if parsed.Truncated {
		t.Fatal("expected Truncated=false")
	}
	if parsed.ExitStatus == nil || *parsed.ExitStatus != 0 {
		t.Fatalf("unexpected ExitStatus: %v", parsed.ExitStatus)
	}
	if len(parsed.Events) != 4 {
		t.Fatalf("len(Events) = %d, want 4 (failed attempt must be preserved alongside retry pass)", len(parsed.Events))
	}
	if parsed.Events[1].Outcome != "failed" || parsed.Events[1].ErrorSig != "AssertionError:deadbeef0123" || parsed.Events[1].Attempt != 1 {
		t.Fatalf("unexpected failed attempt event: %+v", parsed.Events[1])
	}
	if parsed.Events[3].Outcome != "passed" || parsed.Events[3].Attempt != 2 {
		t.Fatalf("unexpected retry pass event: %+v", parsed.Events[3])
	}
}

func TestParseJSONLTruncatedCrashStream(t *testing.T) {
	stream := strings.Join([]string{
		`{"nodeid":"tests/test_a.py::test_one","phase":"setup","outcome":"passed","duration_ms":1.0,"error_sig":"","attempt":1}`,
		`{"nodeid":"tests/test_a.py::test_one","phase":"call","outcome":"passed","duration_ms":2.0,"error_sig":"","attempt":1}`,
		`{"nodeid":"tests/test_a.py::test_two","phase":"ca`,
	}, "\n")

	parsed, err := ParseJSONL(strings.NewReader(stream))
	if err != nil {
		t.Fatalf("ParseJSONL error: %v", err)
	}
	if parsed.SawFinish {
		t.Fatal("expected SawFinish=false on truncated stream")
	}
	if !parsed.Truncated {
		t.Fatal("expected Truncated=true on corrupt trailing line")
	}
	if len(parsed.Events) != 2 {
		t.Fatalf("expected 2 preserved events before truncation, got %d", len(parsed.Events))
	}
}

func TestClassifyResultDistinguishesOOMCrashAndAssertion(t *testing.T) {
	failedEvent := []adapter.PhaseEvent{{NodeID: "a::b", Phase: "call", Outcome: "failed"}}
	passedEvent := []adapter.PhaseEvent{{NodeID: "a::b", Phase: "call", Outcome: "passed"}}

	cases := []struct {
		name      string
		exitCode  int
		sawFinish bool
		events    []adapter.PhaseEvent
		timedOut  bool
		wantKind  adapter.FailureKind
		wantCrash bool
		wantOOM   bool
	}{
		{"clean pass", 0, true, passedEvent, false, adapter.FailureNone, false, false},
		{"assertion failure", 1, true, failedEvent, false, adapter.FailureAssertion, false, false},
		{"retry masked failure", 0, true, append(failedEvent, passedEvent...), false, adapter.FailureAssertion, false, false},
		{"oom exit 137 with finish", 137, true, passedEvent, false, adapter.FailureOOM, true, true},
		{"oom exit 137 without finish", 137, false, passedEvent, false, adapter.FailureOOM, true, true},
		{"missing finish exit 0", 0, false, passedEvent, false, adapter.FailureCrash, true, false},
		{"missing finish exit 1", 1, false, failedEvent, false, adapter.FailureCrash, true, false},
		{"sigsegv 139", 139, true, passedEvent, false, adapter.FailureCrash, true, false},
		{"infra exit 2", 2, true, nil, false, adapter.FailureInfra, false, false},
		{"timeout", -1, false, nil, true, adapter.FailureTimeout, true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, crashed, oom := ClassifyResult(tc.exitCode, tc.sawFinish, tc.events, tc.timedOut)
			if kind != tc.wantKind || crashed != tc.wantCrash || oom != tc.wantOOM {
				t.Fatalf("got (%s, crashed=%v, oom=%v), want (%s, crashed=%v, oom=%v)",
					kind, crashed, oom, tc.wantKind, tc.wantCrash, tc.wantOOM)
			}
		})
	}
}

func TestRunConstructsDiagnosticInvocationAndParsesResult(t *testing.T) {
	var gotSpec CommandSpec
	var gotOrder string

	a := New("python3", "/opt/flakelab/plugin")
	a.Runner = func(ctx context.Context, spec CommandSpec) CommandOutput {
		gotSpec = spec
		var jsonlPath string
		for _, arg := range spec.Args {
			if strings.HasPrefix(arg, "--flakelab-order-file=") {
				data, err := os.ReadFile(strings.TrimPrefix(arg, "--flakelab-order-file="))
				if err != nil {
					t.Fatalf("read order file: %v", err)
				}
				gotOrder = string(data)
			}
			if strings.HasPrefix(arg, "--flakelab-jsonl=") {
				jsonlPath = strings.TrimPrefix(arg, "--flakelab-jsonl=")
			}
		}
		lines := strings.Join([]string{
			`{"nodeid":"tests/test_polluter.py::test_dirty","phase":"call","outcome":"passed","duration_ms":1.0,"error_sig":"","attempt":1}`,
			`{"nodeid":"tests/test_victim.py::test_target","phase":"call","outcome":"failed","duration_ms":2.5,"error_sig":"AssertionError:123456abcdef","attempt":1}`,
			`{"phase":"session_finish","outcome":"finished","exit_status":1,"collected":2,"hashseed":"7"}`,
		}, "\n") + "\n"
		if err := os.WriteFile(jsonlPath, []byte(lines), 0o600); err != nil {
			t.Fatalf("write fake jsonl: %v", err)
		}
		return CommandOutput{ExitCode: 1}
	}

	res, err := a.Run(context.Background(), adapter.RunRequest{
		WorkDir:    "/repo",
		NodeIDs:    []string{"tests/test_polluter.py::test_dirty", "tests/test_victim.py::test_target"},
		HashSeed:   "7",
		Diagnostic: true,
	})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if res.FailureKind != adapter.FailureAssertion || res.Crashed || res.OOM || !res.SawFinish {
		t.Fatalf("unexpected classification: %+v", res)
	}
	if !res.HasFailure("tests/test_victim.py::test_target") {
		t.Fatalf("expected victim failure, got %+v", res.Events)
	}
	if gotOrder != "tests/test_polluter.py::test_dirty\ntests/test_victim.py::test_target\n" {
		t.Fatalf("unexpected order file content: %q", gotOrder)
	}
	if gotEnv := getEnv(gotSpec.Env, "PYTHONHASHSEED"); gotEnv != "7" {
		t.Fatalf("PYTHONHASHSEED = %q, want 7", gotEnv)
	}
	if gotPP := getEnv(gotSpec.Env, "PYTHONPATH"); !strings.Contains(gotPP, "/opt/flakelab/plugin") {
		t.Fatalf("PYTHONPATH = %q, expected plugin dir", gotPP)
	}

	// Only the two needed test files should be passed as positional args.
	n := len(gotSpec.Args)
	if n < 2 || gotSpec.Args[n-2] != "tests/test_polluter.py" || gotSpec.Args[n-1] != "tests/test_victim.py" {
		t.Fatalf("expected trailing file args, got %v", gotSpec.Args)
	}
	joinedArgs := strings.Join(gotSpec.Args, " ")
	for _, flag := range []string{"-p pytest_flakelab.plugin", "-p no:xdist", "-p no:randomly", "-p no:rerunfailures", "--flakelab-diagnostic"} {
		if !strings.Contains(joinedArgs, flag) {
			t.Fatalf("missing expected arg %q in %q", flag, joinedArgs)
		}
	}
}

func TestRunDetectsOOMExit137WithoutFinish(t *testing.T) {
	a := New("python3", "")
	a.Runner = func(ctx context.Context, spec CommandSpec) CommandOutput {
		for _, arg := range spec.Args {
			if strings.HasPrefix(arg, "--flakelab-jsonl=") {
				jsonlPath := strings.TrimPrefix(arg, "--flakelab-jsonl=")
				_ = os.WriteFile(jsonlPath, []byte(`{"nodeid":"tests/t.py::test_mem","phase":"setup","outcome":"passed","duration_ms":0.5,"error_sig":"","attempt":1}`+"\n"), 0o600)
			}
		}
		return CommandOutput{ExitCode: 137}
	}

	res, err := a.Run(context.Background(), adapter.RunRequest{
		NodeIDs:    []string{"tests/t.py::test_mem"},
		Diagnostic: true,
	})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if !res.OOM || !res.Crashed || res.SawFinish || res.FailureKind != adapter.FailureOOM {
		t.Fatalf("expected OOM crash, got %+v", res)
	}
	if len(res.Events) != 1 {
		t.Fatalf("expected partial event preserved before OOM, got %d", len(res.Events))
	}
}

func TestCollectParsesNodeIDs(t *testing.T) {
	var gotArgs []string
	a := New("python3", "")
	a.Runner = func(ctx context.Context, spec CommandSpec) CommandOutput {
		gotArgs = spec.Args
		return CommandOutput{
			ExitCode: 0,
			Stdout:   "tests/test_a.py::test_1\ntests/test_b.py::test_2\n\n2 tests collected in 0.03s\n",
		}
	}
	ids, err := a.Collect(context.Background(), adapter.CollectRequest{WorkDir: "/repo", Diagnostic: true})
	if err != nil {
		t.Fatalf("Collect error: %v", err)
	}
	want := []string{"tests/test_a.py::test_1", "tests/test_b.py::test_2"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("Collect = %v, want %v", ids, want)
	}
	joined := strings.Join(gotArgs, " ")
	if !strings.Contains(joined, "-o addopts=") {
		t.Fatalf("expected '-o addopts=' in collect args to prevent -qq from repo pytest.ini, got: %v", gotArgs)
	}
}

func TestRunUsesContainerPathsWhenConfigured(t *testing.T) {
	var gotSpec CommandSpec
	var gotOrder string
	a := New("python3", `C:\host\plugin`)
	a.ContainerPluginDir = "/opt/flakelab/plugin"
	a.ContainerTempDir = "/tmp/flakelab"
	a.Runner = func(ctx context.Context, spec CommandSpec) CommandOutput {
		gotSpec = spec
		orderBytes, err := os.ReadFile(spec.TempDir + "/order.txt")
		if err != nil {
			t.Fatalf("read order.txt: %v", err)
		}
		gotOrder = string(orderBytes)
		if err := os.WriteFile(spec.TempDir+"/events.jsonl", []byte(`{"phase":"session_finish","outcome":"finished","exit_status":0}`+"\n"), 0o644); err != nil {
			t.Fatalf("write jsonl: %v", err)
		}
		return CommandOutput{ExitCode: 0}
	}

	res, err := a.Run(context.Background(), adapter.RunRequest{
		WorkDir:    `C:\host\repo`,
		NodeIDs:    []string{`sub\test_env.py::test_polluter`, `sub\test_env.py::test_victim`},
		HashSeed:   "0",
		Diagnostic: true,
	})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if !res.SawFinish || res.FailureKind != adapter.FailureNone {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got := getEnv(gotSpec.Env, "PYTHONPATH"); got != "/opt/flakelab/plugin" {
		t.Fatalf("PYTHONPATH = %q, want /opt/flakelab/plugin", got)
	}
	if gotOrder != "sub/test_env.py::test_polluter\nsub/test_env.py::test_victim\n" {
		t.Fatalf("unexpected order.txt content: %q", gotOrder)
	}
	joined := strings.Join(gotSpec.Args, " ")
	for _, want := range []string{
		"--flakelab-order-file=/tmp/flakelab/order.txt",
		"--flakelab-jsonl=/tmp/flakelab/events.jsonl",
		"sub/test_env.py",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %q", want, joined)
		}
	}
	if gotSpec.TempDir == "" {
		t.Fatal("expected CommandSpec.TempDir to be populated")
	}
}

func TestNormalizeNodeIDsForPOSIX(t *testing.T) {
	got := normalizeNodeIDsForPOSIX([]string{`a\b\test_x.py::test_y[1\\2]`})
	want := []string{`a/b/test_x.py::test_y[1\\2]`}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeNodeIDsForPOSIX = %v, want %v", got, want)
	}
}
