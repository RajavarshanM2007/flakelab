//go:build !windows

package sandbox

import (
	"os/exec"
	"syscall"
)

// configureProcessGroup isolates the child process in its own process group so
// cancellation kills the entire subprocess tree rather than only the leader.
func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
