package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
)

const (
	// DefaultPluginMountPath is the read-only path inside a Docker container
	// where DockerConfig.PluginDir is mounted.
	DefaultPluginMountPath = "/opt/flakelab/plugin"
	// DefaultTempMountPath is the path inside a Docker container used for
	// per-run order/JSONL temp files when mounted via WithExtraMounts.
	DefaultTempMountPath = "/tmp/flakelab"
)

// CommandRunner executes a prepared command (such as "docker run ...").
// Unit tests can replace this to inspect generated flags without a Docker daemon.
type CommandRunner func(ctx context.Context, name string, args []string, workDir string, env []string) ExecResult

// DockerConfig configures a Docker container Sandbox backend.
type DockerConfig struct {
	// DockerBin is the path or name of the Docker CLI (default "docker").
	DockerBin string
	// Image is the container image used to execute test commands.
	Image string
	// WorkDirMount is the host path mounted at ContainerWorkDir.
	// When empty, req.WorkDir is mounted instead.
	WorkDirMount string
	// ContainerWorkDir is the working directory inside the container (default "/workspace").
	ContainerWorkDir string
	// PluginDir is an optional host path mounted read-only at "/opt/flakelab/plugin".
	PluginDir string
	// ExtraMounts lists additional "-v" mount specifications (e.g. "/host:/container:ro").
	ExtraMounts []string
	// ExtraArgs lists additional flags passed to "docker run" before the image name.
	ExtraArgs []string
	// Runner executes the docker CLI. Defaults to Local.Exec.
	Runner CommandRunner
}

// Docker runs commands inside ephemeral Docker containers with configurable
// CPU quota (--cpus), optional memory cap (--memory), and loopback-only
// network isolation (--network none).
type Docker struct {
	cfg    DockerConfig
	runner CommandRunner
}

// NewDocker returns a Docker Sandbox using defaults for omitted fields.
func NewDocker(cfg DockerConfig) *Docker {
	if cfg.DockerBin == "" {
		cfg.DockerBin = "docker"
	}
	if cfg.ContainerWorkDir == "" {
		cfg.ContainerWorkDir = "/workspace"
	}
	runner := cfg.Runner
	if runner == nil {
		local := NewLocal()
		runner = func(ctx context.Context, name string, args []string, workDir string, env []string) ExecResult {
			res, err := local.Exec(ctx, ExecRequest{
				Command: name,
				Args:    args,
				WorkDir: workDir,
				Env:     env,
			})
			if err != nil && res.Err == nil {
				res.Err = err
			}
			return res
		}
	}
	return &Docker{cfg: cfg, runner: runner}
}

// Name returns "docker".
func (d *Docker) Name() string {
	return "docker"
}

// WithExtraMounts returns a shallow copy of d with additional "-v" mounts appended.
func (d *Docker) WithExtraMounts(mounts ...string) *Docker {
	copyCfg := d.cfg
	extra := make([]string, 0, len(d.cfg.ExtraMounts)+len(mounts))
	extra = append(extra, d.cfg.ExtraMounts...)
	extra = append(extra, mounts...)
	copyCfg.ExtraMounts = extra
	return &Docker{cfg: copyCfg, runner: d.runner}
}

// Capabilities reports that Docker enforces CPU quota, memory cap, and network isolation.
func (d *Docker) Capabilities() Capabilities {
	return Capabilities{
		CPUQuota:         true,
		MemoryLimit:      true,
		NetworkIsolation: true,
	}
}

// BuildArgs constructs the exact "docker run" argument slice for req.
func (d *Docker) BuildArgs(req ExecRequest) ([]string, error) {
	if d.cfg.Image == "" {
		return nil, errors.New("sandbox docker: image must not be empty")
	}
	if req.Command == "" {
		return nil, errors.New("sandbox docker: command must not be empty")
	}
	if req.Constraints.CPUs < 0 {
		return nil, errors.New("sandbox docker: CPUs must be >= 0")
	}

	args := []string{"run", "--rm", "--init"}

	if req.Constraints.CPUs > 0 {
		args = append(args, "--cpus="+strconv.FormatFloat(req.Constraints.CPUs, 'f', -1, 64))
	}
	if req.Constraints.Memory != "" {
		args = append(args, "--memory="+req.Constraints.Memory)
	}
	if req.Constraints.Network != NetworkDefault {
		args = append(args, "--network", string(req.Constraints.Network))
	}

	hostWorkDir := d.cfg.WorkDirMount
	if hostWorkDir == "" {
		hostWorkDir = req.WorkDir
	}
	if hostWorkDir != "" {
		args = append(args, "-v", hostWorkDir+":"+d.cfg.ContainerWorkDir, "-w", d.cfg.ContainerWorkDir)
	}
	if d.cfg.PluginDir != "" {
		args = append(args, "-v", d.cfg.PluginDir+":"+DefaultPluginMountPath+":ro")
	}
	for _, m := range d.cfg.ExtraMounts {
		if m != "" {
			args = append(args, "-v", m)
		}
	}
	for _, kv := range req.Env {
		if kv != "" {
			args = append(args, "-e", kv)
		}
	}
	args = append(args, d.cfg.ExtraArgs...)
	args = append(args, d.cfg.Image, req.Command)
	args = append(args, req.Args...)
	return args, nil
}

// Exec builds the docker run command line and executes it with optional timeout.
func (d *Docker) Exec(ctx context.Context, req ExecRequest) (ExecResult, error) {
	args, err := d.BuildArgs(req)
	if err != nil {
		return ExecResult{}, err
	}

	if req.Constraints.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Constraints.Timeout)
		defer cancel()
	}

	start := time.Now()
	res := d.runner(ctx, d.cfg.DockerBin, args, req.WorkDir, nil)
	if res.Duration == 0 {
		res.Duration = time.Since(start)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		if res.Err == nil {
			res.Err = fmt.Errorf("sandbox docker: timed out after %s", res.Duration)
		}
	}
	return res, nil
}
