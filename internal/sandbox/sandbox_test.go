package sandbox

import (
	"context"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDockerBuildArgsFlagsAndMounts(t *testing.T) {
	d := NewDocker(DockerConfig{
		Image:            "python:3.12-slim",
		ContainerWorkDir: "/workspace",
		PluginDir:        "/opt/host/plugin",
		ExtraMounts:      []string{"/tmp/flakelab:/tmp/flakelab"},
	})

	args, err := d.BuildArgs(ExecRequest{
		Command: "python3",
		Args:    []string{"-m", "pytest", "tests/test_a.py"},
		WorkDir: "/repo",
		Env:     []string{"PYTHONHASHSEED=42"},
		Constraints: Constraints{
			CPUs:    0.25,
			Memory:  "512m",
			Network: NetworkNone,
		},
	})
	if err != nil {
		t.Fatalf("BuildArgs error: %v", err)
	}

	wantSubseq := []string{
		"run", "--rm", "--init",
		"--cpus=0.25",
		"--memory=512m",
		"--network", "none",
		"-v", "/repo:/workspace",
		"-w", "/workspace",
		"-v", "/opt/host/plugin:/opt/flakelab/plugin:ro",
		"-v", "/tmp/flakelab:/tmp/flakelab",
		"-e", "PYTHONHASHSEED=42",
		"python:3.12-slim",
		"python3", "-m", "pytest", "tests/test_a.py",
	}
	if !reflect.DeepEqual(args, wantSubseq) {
		t.Fatalf("BuildArgs =\n%v\nwant\n%v", args, wantSubseq)
	}
}

func TestDockerWithExtraMountsDoesNotMutateOriginal(t *testing.T) {
	base := NewDocker(DockerConfig{
		Image:       "flakelab-testbed",
		ExtraMounts: []string{"/a:/a"},
	})
	derived := base.WithExtraMounts("/b:/b")
	baseArgs, err := base.BuildArgs(ExecRequest{Command: "python3"})
	if err != nil {
		t.Fatalf("base BuildArgs: %v", err)
	}
	derivedArgs, err := derived.BuildArgs(ExecRequest{Command: "python3"})
	if err != nil {
		t.Fatalf("derived BuildArgs: %v", err)
	}
	if strings.Contains(strings.Join(baseArgs, " "), "/b:/b") {
		t.Fatalf("base args were mutated: %v", baseArgs)
	}
	if !strings.Contains(strings.Join(derivedArgs, " "), "/b:/b") {
		t.Fatalf("derived args missing extra mount: %v", derivedArgs)
	}
}

func TestDockerBuildArgsValidation(t *testing.T) {
	d := NewDocker(DockerConfig{})
	if _, err := d.BuildArgs(ExecRequest{Command: "pytest"}); err == nil {
		t.Fatal("expected error when Image is empty")
	}

	d = NewDocker(DockerConfig{Image: "python:3.12"})
	if _, err := d.BuildArgs(ExecRequest{}); err == nil {
		t.Fatal("expected error when Command is empty")
	}
	if _, err := d.BuildArgs(ExecRequest{Command: "pytest", Constraints: Constraints{CPUs: -1}}); err == nil {
		t.Fatal("expected error for negative CPUs")
	}
}

func TestDockerExecPassesTimeoutAndPropagatesFlag(t *testing.T) {
	var gotName string
	var gotArgs []string
	d := NewDocker(DockerConfig{
		DockerBin: "docker-test",
		Image:     "flakelab:test",
		Runner: func(ctx context.Context, name string, args []string, workDir string, env []string) ExecResult {
			gotName = name
			gotArgs = args
			<-ctx.Done()
			return ExecResult{ExitCode: -1, Err: ctx.Err()}
		},
	})

	res, err := d.Exec(context.Background(), ExecRequest{
		Command: "pytest",
		Constraints: Constraints{
			CPUs:    0.5,
			Network: NetworkNone,
			Timeout: 40 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatalf("Exec error: %v", err)
	}
	if gotName != "docker-test" {
		t.Fatalf("binary = %q, want docker-test", gotName)
	}
	joined := strings.Join(gotArgs, " ")
	if !strings.Contains(joined, "--cpus=0.5") || !strings.Contains(joined, "--network none") {
		t.Fatalf("missing constraint flags in %q", joined)
	}
	if !res.TimedOut {
		t.Fatalf("expected TimedOut=true, got %+v", res)
	}
}

func TestLocalExecSuccessAndTimeout(t *testing.T) {
	l := NewLocal()
	if l.Name() != "local" {
		t.Fatalf("Name() = %q, want local", l.Name())
	}

	// Quick success command.
	var okCmd string
	var okArgs []string
	var sleepCmd string
	var sleepArgs []string
	if runtime.GOOS == "windows" {
		okCmd, okArgs = "cmd", []string{"/c", "echo", "hello"}
		sleepCmd, sleepArgs = "powershell", []string{"-NoProfile", "-Command", "Start-Sleep -Seconds 5"}
	} else {
		okCmd, okArgs = "sh", []string{"-c", "echo hello"}
		sleepCmd, sleepArgs = "sh", []string{"-c", "sleep 5"}
	}

	res, err := l.Exec(context.Background(), ExecRequest{Command: okCmd, Args: okArgs})
	if err != nil {
		t.Fatalf("Local.Exec success error: %v", err)
	}
	if res.ExitCode != 0 || res.TimedOut || !strings.Contains(res.Stdout, "hello") {
		t.Fatalf("unexpected success result: %+v", res)
	}

	// Timeout enforcement.
	res, err = l.Exec(context.Background(), ExecRequest{
		Command:     sleepCmd,
		Args:        sleepArgs,
		Constraints: Constraints{Timeout: 150 * time.Millisecond},
	})
	if err != nil {
		t.Fatalf("Local.Exec timeout error: %v", err)
	}
	if !res.TimedOut {
		t.Fatalf("expected TimedOut=true, got %+v", res)
	}
}
