package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RajavarshanM2007/flakelab/internal/battery"
)

func sampleResult() battery.Result {
	return battery.Result{
		RunID:         "run-42",
		VictimNodeID:  "test_env_leak.py::test_victim_env_clean",
		Verdict:       battery.VerdictOrderDependent,
		Reason:        "passes alone (6/6) but fails after 1 polluter(s)",
		GuiltyFiles:   []string{"test_env_leak.py"},
		Polluters:     []string{"test_env_leak.py::test_polluter_sets_env"},
		OrderHash:     "abc123",
		ReproRate:     1.0,
		CILow:         0.61,
		CIHigh:        1.0,
		Trials:        6,
		Failures:      6,
		ExperimentIDs: []string{"run-42-alone-0001", "run-42-order_test_ddmin-0009"},
		Stages: []battery.StageStats{
			{Stage: "alone", Sandbox: "local", Trials: 6, Failures: 0, ReproRate: 0, CILow: 0, CIHigh: 0.39},
			{Stage: "order", Sandbox: "local", Trials: 6, Failures: 6, ReproRate: 1.0, CILow: 0.61, CIHigh: 1.0},
		},
	}
}

func TestTerminalFormatIncludesEvidenceAndReplay(t *testing.T) {
	out := Terminal(sampleResult())
	lower := strings.ToLower(out)
	if strings.Contains(lower, "deterministically proven") {
		t.Fatalf("terminal output must not claim deterministic proof:\n%s", out)
	}
	for _, want := range []string{
		"order-dependent",
		"reproducible evidence with confidence bounds",
		"95% CI [61%, 100%]",
		"test_env_leak.py::test_polluter_sets_env",
		"flakelab replay run-42-order_test_ddmin-0009",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in terminal output:\n%s", want, out)
		}
	}
}

func TestMarkdownFormatForPRComments(t *testing.T) {
	out := Markdown(sampleResult())
	lower := strings.ToLower(out)
	if strings.Contains(lower, "deterministically proven") {
		t.Fatalf("markdown output must not claim deterministic proof:\n%s", out)
	}
	for _, want := range []string{
		"### flakelab diagnosis: `order-dependent`",
		"reproducible evidence with confidence bounds",
		"| Stage | Sandbox | Failures | Rate | 95% Wilson CI |",
		"`test_env_leak.py::test_polluter_sets_env`",
		"flakelab replay run-42-order_test_ddmin-0009",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in markdown output:\n%s", want, out)
		}
	}
}

func TestJSONFormatValidAndContainsReplayCommand(t *testing.T) {
	out, err := JSON(sampleResult())
	if err != nil {
		t.Fatalf("JSON error: %v", err)
	}
	if strings.Contains(strings.ToLower(out), "deterministically proven") {
		t.Fatalf("json output must not claim deterministic proof:\n%s", out)
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if got := parsed["replay_command"]; got != "flakelab replay run-42-order_test_ddmin-0009" {
		t.Fatalf("replay_command = %v, want flakelab replay run-42-order_test_ddmin-0009", got)
	}
	ev, _ := parsed["evidence"].(string)
	if !strings.Contains(ev, "reproducible evidence with confidence bounds") {
		t.Fatalf("unexpected evidence string: %q", ev)
	}
}

func TestRenderUnknownFormatErrors(t *testing.T) {
	if _, err := Render(sampleResult(), "yaml"); err == nil {
		t.Fatal("expected error for unknown format")
	}
}
