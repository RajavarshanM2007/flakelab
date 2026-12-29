package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// Local runs commands as plain local subprocesses inside their own process
// group with timeout-based tree termination.
type Local struct{}

// NewLocal returns a local subprocess Sandbox.
func NewLocal() *Local {
	return &Local{}
}

// Name returns "local".
func (l *Local) Name() string {
	return "local"
}

// Capabilities reports that Local does not enforce CPU, memory, or network limits.
func (l *Local) Capabilities() Capabilities {
	return Capabilities{
		CPUQuota:         false,
		MemoryLimit:      false,
		NetworkIsolation: false,
	}
}

// Exec launches req.Command in a dedicated process group and terminates the
// process group if ctx expires or req.Constraints.Timeout elapses.
func (l *Local) Exec(ctx context.Context, req ExecRequest) (ExecResult, error) {
	if req.Command == "" {
		return ExecResult{}, errors.New("sandbox local: command must not be empty")
	}

	if req.Constraints.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Constraints.Timeout)
		defer cancel()
	}

	cmd := exec.CommandContext(ctx, req.Command, req.Args...)
	cmd.Dir = req.WorkDir
	if len(req.Env) > 0 {
		cmd.Env = req.Env
	}
	configureProcessGroup(cmd)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)

	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	if timedOut && err == nil {
		err = fmt.Errorf("sandbox local: timed out after %s", elapsed)
	}
	return ExecResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode,
		Duration: elapsed,
		TimedOut: timedOut,
		Err:      err,
	}, nil
}
