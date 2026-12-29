// Package sandbox defines an execution isolation interface for running test
// commands under controlled resource and network constraints.
//
// Backends currently include Local (subprocess with process-group cleanup and
// timeout) and Docker (CPU quota, optional memory cap, and --network none).
// The interface is intentionally minimal so native Linux netns/cgroups backends
// can be plugged in without changing callers.
package sandbox

import (
	"context"
	"time"
)

// NetworkMode selects network isolation for a sandboxed execution.
type NetworkMode string

const (
	// NetworkDefault leaves network access at the backend's default.
	NetworkDefault NetworkMode = ""
	// NetworkNone restricts the execution to loopback-only networking.
	NetworkNone NetworkMode = "none"
)

// Constraints describes the resource and isolation settings applied to an execution.
type Constraints struct {
	// CPUs caps CPU quota (for example 0.25 for 25% of one core). 0 is unrestricted.
	CPUs float64 `json:"cpus,omitempty"`
	// Memory caps memory usage (Docker format such as "512m" or "1g"). Empty is unrestricted.
	Memory string `json:"memory,omitempty"`
	// Network selects network isolation mode (for example NetworkNone for loopback-only).
	Network NetworkMode `json:"network,omitempty"`
	// Timeout limits wall-clock execution duration. 0 means no extra deadline.
	Timeout time.Duration `json:"timeout,omitempty"`
}

// Capabilities reports which isolation constraints a Sandbox backend enforces.
type Capabilities struct {
	CPUQuota         bool
	MemoryLimit      bool
	NetworkIsolation bool
}

// ExecRequest specifies a single command invocation inside a Sandbox.
type ExecRequest struct {
	Command     string
	Args        []string
	WorkDir     string
	Env         []string
	Constraints Constraints
}

// ExecResult captures the outcome of a sandboxed command execution.
type ExecResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
	TimedOut bool
	Err      error
}

// Sandbox runs commands under optional CPU, memory, network, and timeout controls.
type Sandbox interface {
	// Name returns the backend identifier (e.g., "local", "docker", "linux-cgroup").
	Name() string
	// Capabilities reports which Constraints fields this backend enforces.
	Capabilities() Capabilities
	// Exec runs req inside the sandbox and returns its captured output and exit status.
	Exec(ctx context.Context, req ExecRequest) (ExecResult, error)
}
