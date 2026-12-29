// Package adapter defines the test-runner interface and normalized event
// structures used by flakelab to collect and execute ordered test subsets.
package adapter

import (
	"context"
	"time"
)

// FailureKind classifies the outcome of a test runner invocation.
type FailureKind string

const (
	// FailureNone indicates no test phase failed and the session finished cleanly.
	FailureNone FailureKind = ""
	// FailureAssertion indicates at least one test phase reported outcome "failed"
	// (including failed attempts that later passed on retry).
	FailureAssertion FailureKind = "assertion"
	// FailureOOM indicates the runner exited with code 137 (SIGKILL / OOM killer).
	FailureOOM FailureKind = "oom"
	// FailureCrash indicates a crash, signal termination, or missing finish event.
	FailureCrash FailureKind = "crash"
	// FailureTimeout indicates the runner exceeded its context deadline.
	FailureTimeout FailureKind = "timeout"
	// FailureInfra indicates a non-zero exit code without a failed test phase
	// (for example, collection or usage error).
	FailureInfra FailureKind = "infra"
)

// PhaseEvent represents a single pytest test phase event emitted as JSONL.
type PhaseEvent struct {
	NodeID     string  `json:"nodeid"`
	Phase      string  `json:"phase"`
	Outcome    string  `json:"outcome"`
	DurationMS float64 `json:"duration_ms"`
	ErrorSig   string  `json:"error_sig"`
	Attempt    int     `json:"attempt,omitempty"`
}

// CollectRequest configures test discovery for a repository directory.
type CollectRequest struct {
	WorkDir   string
	Paths     []string
	Env       []string
	ExtraArgs []string
	// Diagnostic disables random-order, xdist, and rerun plugins during discovery.
	Diagnostic bool
}

// RunRequest configures an ordered test subset execution.
type RunRequest struct {
	WorkDir string
	// NodeIDs specifies the exact execution order of tests to run.
	NodeIDs []string
	// HashSeed pins PYTHONHASHSEED (defaults to "0" if empty).
	HashSeed  string
	Env       []string
	ExtraArgs []string
	// Diagnostic disables random ordering, xdist, and rerun plugins.
	Diagnostic bool
	Timeout    time.Duration
}

// RunResult captures the normalized outcome and raw phase events of a run.
type RunResult struct {
	Events      []PhaseEvent
	ExitCode    int
	SawFinish   bool
	Truncated   bool
	FailureKind FailureKind
	Crashed     bool
	OOM         bool
	Duration    time.Duration
	Stdout      string
	Stderr      string
	Error       string
}

// AnyPhaseFailed reports whether any setup, call, or teardown phase failed
// (including failed attempts masked by a subsequent passing retry).
func (r RunResult) AnyPhaseFailed() bool {
	for _, ev := range r.Events {
		if ev.Outcome == "failed" {
			return true
		}
	}
	return false
}

// HasFailure reports whether any phase event for nodeID failed.
func (r RunResult) HasFailure(nodeID string) bool {
	for _, ev := range r.Events {
		if ev.NodeID == nodeID && ev.Outcome == "failed" {
			return true
		}
	}
	return false
}

// FailedNodeIDs returns unique nodeids that had at least one failed phase,
// preserving first-seen order.
func (r RunResult) FailedNodeIDs() []string {
	seen := make(map[string]struct{})
	var failed []string
	for _, ev := range r.Events {
		if ev.Outcome != "failed" {
			continue
		}
		if _, ok := seen[ev.NodeID]; ok {
			continue
		}
		seen[ev.NodeID] = struct{}{}
		failed = append(failed, ev.NodeID)
	}
	return failed
}

// Adapter abstracts test collection and ordered execution for a test framework.
type Adapter interface {
	Collect(ctx context.Context, req CollectRequest) ([]string, error)
	Run(ctx context.Context, req RunRequest) (RunResult, error)
}
