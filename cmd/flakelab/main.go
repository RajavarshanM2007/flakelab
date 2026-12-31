// Command flakelab diagnoses flaky tests using controlled experiments,
// order-preserving delta debugging, and reproducible SQLite experiment logs.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/RajavarshanM2007/flakelab/internal/adapter"
	"github.com/RajavarshanM2007/flakelab/internal/adapter/pytest"
	"github.com/RajavarshanM2007/flakelab/internal/battery"
	"github.com/RajavarshanM2007/flakelab/internal/report"
	"github.com/RajavarshanM2007/flakelab/internal/sandbox"
	"github.com/RajavarshanM2007/flakelab/internal/store"
)

const (
	defaultDBPath          = "flakelab.db"
	defaultPythonBin       = "python3"
	defaultContainerPython = "python3"
)

type cliDeps struct {
	runnerFactory          func(pythonBin, pluginDir string) battery.TestRunner
	containerRunnerFactory func(pythonBin, containerPythonBin, pluginDir string) battery.TestRunner
	collector              func(ctx context.Context, pythonBin, pluginDir, workDir string) ([]string, error)
	dockerCollector        func(ctx context.Context, dk *sandbox.Docker, containerPythonBin, pluginDir, workDir string) ([]string, error)
}

func defaultDeps() cliDeps {
	return cliDeps{
		runnerFactory:          battery.NewPytestRunner,
		containerRunnerFactory: battery.NewPytestRunnerWithContainer,
		collector: func(ctx context.Context, pythonBin, pluginDir, workDir string) ([]string, error) {
			a := pytest.New(pythonBin, pluginDir)
			return a.Collect(ctx, adapter.CollectRequest{
				WorkDir:    workDir,
				Diagnostic: true,
			})
		},
		dockerCollector: func(ctx context.Context, dk *sandbox.Docker, containerPythonBin, pluginDir, workDir string) ([]string, error) {
			if containerPythonBin == "" {
				containerPythonBin = defaultContainerPython
			}
			a := pytest.New(containerPythonBin, pluginDir)
			if pluginDir != "" {
				a.ContainerPluginDir = sandbox.DefaultPluginMountPath
			}
			a.Runner = func(ctx context.Context, spec pytest.CommandSpec) pytest.CommandOutput {
				env := make([]string, 0, 2)
				for _, entry := range spec.Env {
					if strings.HasPrefix(entry, "PYTHONHASHSEED=") || strings.HasPrefix(entry, "PYTHONPATH=") {
						env = append(env, entry)
					}
				}
				res, err := dk.Exec(ctx, sandbox.ExecRequest{
					Command: spec.Name,
					Args:    spec.Args,
					WorkDir: spec.WorkDir,
					Env:     env,
				})
				if err != nil && res.Err == nil {
					res.Err = err
				}
				return pytest.CommandOutput{
					Stdout:   res.Stdout,
					Stderr:   res.Stderr,
					ExitCode: res.ExitCode,
					Err:      res.Err,
				}
			}
			return a.Collect(ctx, adapter.CollectRequest{
				WorkDir:    workDir,
				Diagnostic: true,
			})
		},
	}
}

func (d cliDeps) makeRunner(pythonBin, containerPythonBin, pluginDir string) battery.TestRunner {
	if d.containerRunnerFactory != nil {
		return d.containerRunnerFactory(pythonBin, containerPythonBin, pluginDir)
	}
	return d.runnerFactory(pythonBin, pluginDir)
}

func main() {
	os.Exit(runCLI(context.Background(), os.Args[1:], os.Stdout, os.Stderr, defaultDeps()))
}

func runCLI(ctx context.Context, args []string, stdout, stderr io.Writer, deps cliDeps) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}

	switch args[0] {
	case "run":
		return cmdRun(ctx, args[1:], stdout, stderr, deps)
	case "replay":
		return cmdReplay(ctx, args[1:], stdout, stderr, deps)
	case "history":
		return cmdHistory(ctx, args[1:], stdout, stderr)
	case "quarantine":
		return cmdQuarantine(ctx, args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "flakelab: unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `flakelab - diagnose flaky tests with reproducible evidence

Usage:
  flakelab run <victim-nodeid> [flags]
  flakelab replay <experiment-id> [flags]
  flakelab history [flags]
  flakelab quarantine [list|add|expire|release] [flags]

Run flags:
  --budget <n>         Max ddmin oracle evaluations (0 = unlimited)
  --sandbox <mode>     Sandbox backend: local or docker (default: local)
  --cpus <quota>       CPU quota for Stage 3 docker throttling (default: 0.25)
  --memory <limit>     Optional memory cap for docker (e.g. 512m)
  --image <name>       Docker image (required when --sandbox docker)
  --json               Output report as JSON
  --markdown           Output report as Markdown (PR comment format)
  --db <path>          SQLite database path (default: flakelab.db)
  --workdir <dir>      Target pytest repository directory (default: .)
  --prefix-file <path>      File listing ordered prefix nodeids (optional; auto-collects otherwise)
  --python <bin>            Host Python executable for local runs (default: python3)
  --container-python <bin>  Python executable inside Docker containers (default: python3)
  --plugin-dir <dir>        Path containing pytest_flakelab package (auto-detected)
  --trials <n>         Trials per stage (default: 6)
  --timeout <dur>      Per-run timeout (e.g. 60s)
  --hashseed <seed>    Pinned PYTHONHASHSEED (default: 0)
`)
}

func cmdRun(ctx context.Context, args []string, stdout, stderr io.Writer, deps cliDeps) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		budget     = fs.Int("budget", 0, "max ddmin oracle evaluations (0 = unlimited)")
		sbMode     = fs.String("sandbox", "local", "sandbox backend: local or docker")
		cpus       = fs.Float64("cpus", 0.25, "CPU quota for docker throttling")
		memory     = fs.String("memory", "", "optional memory cap for docker")
		image      = fs.String("image", "", "docker image for --sandbox docker")
		asJSON     = fs.Bool("json", false, "output JSON report")
		asMarkdown = fs.Bool("markdown", false, "output Markdown report")
		dbPath     = fs.String("db", defaultDBPath, "SQLite database path")
		workDir    = fs.String("workdir", ".", "target test repository directory")
		prefixFile      = fs.String("prefix-file", "", "optional file containing ordered prefix nodeids")
		pythonBin       = fs.String("python", defaultPythonBin, "host python executable for local runs")
		containerPython = fs.String("container-python", defaultContainerPython, "python executable inside docker containers")
		pluginDir       = fs.String("plugin-dir", "", "directory containing pytest_flakelab")
		trials          = fs.Int("trials", 6, "trials per control/isolation stage")
		timeoutStr      = fs.String("timeout", "60s", "per-trial timeout duration")
		hashSeed        = fs.String("hashseed", "0", "pinned PYTHONHASHSEED")
	)

	flagArgs, posArgs := reorderArgs(args, map[string]bool{
		"budget": true, "sandbox": true, "cpus": true, "memory": true, "image": true,
		"db": true, "workdir": true, "prefix-file": true, "python": true,
		"container-python": true, "plugin-dir": true, "trials": true, "timeout": true, "hashseed": true,
	})
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if len(posArgs) != 1 {
		fmt.Fprintln(stderr, "flakelab run: requires exactly one <victim-nodeid> argument")
		return 2
	}
	if *asJSON && *asMarkdown {
		fmt.Fprintln(stderr, "flakelab run: --json and --markdown are mutually exclusive")
		return 2
	}
	if *sbMode != "local" && *sbMode != "docker" {
		fmt.Fprintf(stderr, "flakelab run: unsupported --sandbox %q (must be local or docker)\n", *sbMode)
		return 2
	}
	if *sbMode == "docker" && *image == "" {
		fmt.Fprintln(stderr, "flakelab run: --image is required when --sandbox docker")
		return 2
	}

	timeout, err := time.ParseDuration(*timeoutStr)
	if err != nil {
		fmt.Fprintf(stderr, "flakelab run: invalid --timeout %q: %v\n", *timeoutStr, err)
		return 2
	}

	victim := posArgs[0]
	absWorkDir, err := filepath.Abs(*workDir)
	if err != nil {
		absWorkDir = *workDir
	}
	resolvedPluginDir := detectPluginDir(*pluginDir, absWorkDir)

	var dockerSB *sandbox.Docker
	var controlSB, cpuSB, netSB sandbox.Sandbox
	if *sbMode == "docker" {
		dockerSB = sandbox.NewDocker(sandbox.DockerConfig{
			Image:     *image,
			PluginDir: resolvedPluginDir,
		})
		controlSB = dockerSB
		cpuSB = dockerSB
		netSB = dockerSB
	} else {
		controlSB = sandbox.NewLocal()
	}

	var prefix []string
	if *prefixFile != "" {
		prefix, err = readNodeIDFile(*prefixFile)
		if err != nil {
			fmt.Fprintf(stderr, "flakelab run: read prefix file: %v\n", err)
			return 1
		}
	} else {
		var collected []string
		if dockerSB != nil && deps.dockerCollector != nil {
			collected, err = deps.dockerCollector(ctx, dockerSB, *containerPython, resolvedPluginDir, absWorkDir)
		} else {
			collected, err = deps.collector(ctx, *pythonBin, resolvedPluginDir, absWorkDir)
		}
		if err != nil {
			fmt.Fprintf(stderr, "flakelab run: collect tests: %v\n", err)
			return 1
		}
		prefix = sliceBefore(collected, victim)
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		fmt.Fprintf(stderr, "flakelab run: open db %q: %v\n", *dbPath, err)
		return 1
	}
	defer db.Close()

	b := &battery.Battery{
		Runner:         deps.makeRunner(*pythonBin, *containerPython, resolvedPluginDir),
		ControlSandbox: controlSB,
		CPUSandbox:     cpuSB,
		NetSandbox:     netSB,
		Store:          db,
	}

	res, err := b.Diagnose(ctx, victim, prefix, battery.Config{
		WorkDir:            absWorkDir,
		HashSeed:           *hashSeed,
		PythonBin:          *pythonBin,
		ContainerPythonBin: *containerPython,
		DockerImage:        *image,
		AloneTrials:        *trials,
		CPUTrials:          *trials,
		NetTrials:          *trials,
		CPUQuota:           *cpus,
		MemoryLimit:        *memory,
		Timeout:            timeout,
		DDMinBudget:        *budget,
		Diagnostic:         true,
	})
	if err != nil {
		fmt.Fprintf(stderr, "flakelab run: %v\n", err)
		return 1
	}

	format := report.FormatTerminal
	if *asJSON {
		format = report.FormatJSON
	} else if *asMarkdown {
		format = report.FormatMarkdown
	}
	rendered, err := report.Render(res, format)
	if err != nil {
		fmt.Fprintf(stderr, "flakelab run: render report: %v\n", err)
		return 1
	}
	fmt.Fprint(stdout, rendered)
	return 0
}

func cmdReplay(ctx context.Context, args []string, stdout, stderr io.Writer, deps cliDeps) int {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		dbPath          = fs.String("db", defaultDBPath, "SQLite database path")
		pythonBin       = fs.String("python", "", "host python executable override (defaults to recorded run value)")
		containerPython = fs.String("container-python", "", "container python executable override (defaults to recorded run value or python3)")
		pluginDir       = fs.String("plugin-dir", "", "directory containing pytest_flakelab")
		image           = fs.String("image", "", "docker image (if replaying a docker experiment)")
		workDir         = fs.String("workdir", "", "override saved workdir")
		asJSON          = fs.Bool("json", false, "output replay result as JSON")
		asMarkdown      = fs.Bool("markdown", false, "output replay result as Markdown")
	)
	flagArgs, posArgs := reorderArgs(args, map[string]bool{
		"db": true, "python": true, "container-python": true, "plugin-dir": true, "image": true, "workdir": true,
	})
	if err := fs.Parse(flagArgs); err != nil {
		return 2
	}
	if len(posArgs) != 1 {
		fmt.Fprintln(stderr, "flakelab replay: requires exactly one <experiment-id> argument")
		return 2
	}
	expID := posArgs[0]

	db, err := store.Open(*dbPath)
	if err != nil {
		fmt.Fprintf(stderr, "flakelab replay: open db %q: %v\n", *dbPath, err)
		return 1
	}
	defer db.Close()

	rec, err := db.LoadExperiment(ctx, expID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fmt.Fprintf(stderr, "flakelab replay: experiment %q not found\n", expID)
			return 1
		}
		fmt.Fprintf(stderr, "flakelab replay: load experiment: %v\n", err)
		return 1
	}

	var constraints sandbox.Constraints
	if raw := rec.Experiment.Env["flakelab_constraints"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &constraints); err != nil {
			fmt.Fprintf(stderr, "flakelab replay: decode constraints: %v\n", err)
			return 1
		}
	}
	var savedCfg battery.Config
	if raw := rec.Experiment.Env["flakelab_config"]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &savedCfg)
	}

	resolvedWorkDir := *workDir
	if resolvedWorkDir == "" {
		resolvedWorkDir = savedCfg.WorkDir
	}
	if resolvedWorkDir == "" {
		resolvedWorkDir = "."
	}
	if abs, err := filepath.Abs(resolvedWorkDir); err == nil {
		resolvedWorkDir = abs
	}
	resolvedPluginDir := detectPluginDir(*pluginDir, resolvedWorkDir)

	resolvedPython := *pythonBin
	if resolvedPython == "" {
		resolvedPython = savedCfg.PythonBin
	}
	if resolvedPython == "" {
		resolvedPython = rec.Experiment.Env["flakelab_python"]
	}
	if resolvedPython == "" {
		resolvedPython = defaultPythonBin
	}

	resolvedContainerPython := *containerPython
	if resolvedContainerPython == "" {
		resolvedContainerPython = savedCfg.ContainerPythonBin
	}
	if resolvedContainerPython == "" {
		resolvedContainerPython = rec.Experiment.Env["flakelab_container_python"]
	}
	if resolvedContainerPython == "" {
		resolvedContainerPython = defaultContainerPython
	}

	resolvedImage := *image
	if resolvedImage == "" {
		resolvedImage = savedCfg.DockerImage
	}
	if resolvedImage == "" {
		resolvedImage = rec.Experiment.Env["flakelab_docker_image"]
	}

	var sb sandbox.Sandbox = sandbox.NewLocal()
	sbName := rec.Experiment.Env["flakelab_sandbox"]
	if sbName == "docker" {
		if resolvedImage == "" {
			fmt.Fprintln(stderr, "flakelab replay: --image is required to replay a docker experiment")
			return 2
		}
		sb = sandbox.NewDocker(sandbox.DockerConfig{
			Image:     resolvedImage,
			PluginDir: resolvedPluginDir,
		})
	}

	runner := deps.makeRunner(resolvedPython, resolvedContainerPython, resolvedPluginDir)
	runRes, err := runner.Run(ctx, sb, constraints, adapter.RunRequest{
		WorkDir:    resolvedWorkDir,
		NodeIDs:    rec.Experiment.Order,
		HashSeed:   rec.Experiment.HashSeed,
		Diagnostic: true,
		Timeout:    constraints.Timeout,
	})
	if err != nil {
		fmt.Fprintf(stderr, "flakelab replay: execute: %v\n", err)
		return 1
	}

	reproduced := runRes.HasFailure(rec.Experiment.VictimNodeID) || runRes.Crashed || runRes.OOM
	matched := reproduced == rec.Experiment.Reproduced

	payload := map[string]any{
		"experiment_id":       expID,
		"victim_nodeid":       rec.Experiment.VictimNodeID,
		"order":               rec.Experiment.Order,
		"hash_seed":           rec.Experiment.HashSeed,
		"sandbox":             sb.Name(),
		"constraints":         constraints,
		"original_reproduced": rec.Experiment.Reproduced,
		"replay_reproduced":   reproduced,
		"matched":             matched,
		"exit_code":           runRes.ExitCode,
		"failure_kind":        runRes.FailureKind,
		"saw_finish":          runRes.SawFinish,
	}

	switch {
	case *asJSON:
		data, _ := json.MarshalIndent(payload, "", "  ")
		fmt.Fprintf(stdout, "%s\n", data)
	case *asMarkdown:
		fmt.Fprintf(stdout, "### flakelab replay: `%s`\n\n", expID)
		fmt.Fprintf(stdout, "- **Victim:** `%s`\n", rec.Experiment.VictimNodeID)
		fmt.Fprintf(stdout, "- **Sandbox:** `%s`\n", sb.Name())
		fmt.Fprintf(stdout, "- **Original reproduced:** `%t`\n", rec.Experiment.Reproduced)
		fmt.Fprintf(stdout, "- **Replay reproduced:** `%t` (matched: `%t`)\n", reproduced, matched)
		fmt.Fprintf(stdout, "- **Exit code:** `%d` (`%s`)\n", runRes.ExitCode, runRes.FailureKind)
	default:
		fmt.Fprintf(stdout, "flakelab replay: %s\n", expID)
		fmt.Fprintf(stdout, "  victim:     %s\n", rec.Experiment.VictimNodeID)
		fmt.Fprintf(stdout, "  sandbox:    %s (hashseed=%s, tests=%d)\n", sb.Name(), rec.Experiment.HashSeed, len(rec.Experiment.Order))
		fmt.Fprintf(stdout, "  original:   reproduced=%t (exit=%d, kind=%s)\n", rec.Experiment.Reproduced, rec.Experiment.ExitCode, rec.Experiment.FailureKind)
		fmt.Fprintf(stdout, "  replay:     reproduced=%t (exit=%d, kind=%s, matched=%t)\n", reproduced, runRes.ExitCode, runRes.FailureKind, matched)
	}
	return 0
}

func cmdHistory(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		dbPath = fs.String("db", defaultDBPath, "SQLite database path")
		limit  = fs.Int("limit", 20, "max rows per section")
		runID  = fs.String("run", "", "filter experiments and retry flips by run ID")
		asJSON = fs.Bool("json", false, "output as JSON")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	db, err := store.Open(*dbPath)
	if err != nil {
		fmt.Fprintf(stderr, "flakelab history: open db %q: %v\n", *dbPath, err)
		return 1
	}
	defer db.Close()

	runs, err := db.ListRuns(ctx, *limit)
	if err != nil {
		fmt.Fprintf(stderr, "flakelab history: list runs: %v\n", err)
		return 1
	}
	flips, err := db.ListRetryFlips(ctx, *runID)
	if err != nil {
		fmt.Fprintf(stderr, "flakelab history: list retry flips: %v\n", err)
		return 1
	}
	exps, err := db.ListExperiments(ctx, *runID, *limit)
	if err != nil {
		fmt.Fprintf(stderr, "flakelab history: list experiments: %v\n", err)
		return 1
	}

	if *asJSON {
		data, _ := json.MarshalIndent(map[string]any{
			"runs":        runs,
			"retry_flips": flips,
			"experiments": exps,
		}, "", "  ")
		fmt.Fprintf(stdout, "%s\n", data)
		return 0
	}

	fmt.Fprintf(stdout, "Runs (%d):\n", len(runs))
	for _, r := range runs {
		fmt.Fprintf(stdout, "  %s  status=%s  hashseed=%s  dir=%s\n", r.ID, r.Status, r.HashSeed, r.RepoDir)
	}
	fmt.Fprintf(stdout, "\nRetry flips (%d):\n", len(flips))
	for _, f := range flips {
		fmt.Fprintf(stdout, "  %s  %s [%s]  %d failed / %d passed  exp=%s\n",
			f.RunID, f.NodeID, f.Phase, f.FailedAttempts, f.PassedAttempts, f.ExperimentID)
	}
	fmt.Fprintf(stdout, "\nExperiments (%d):\n", len(exps))
	for _, e := range exps {
		fmt.Fprintf(stdout, "  %s  kind=%s  reproduced=%t  tests=%d  victim=%s\n",
			e.ID, e.Kind, e.Reproduced, len(e.Order), e.VictimNodeID)
	}
	return 0
}

func cmdQuarantine(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	sub := "list"
	subArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		subArgs = args[1:]
	}

	switch sub {
	case "list":
		fs := flag.NewFlagSet("quarantine list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dbPath := fs.String("db", defaultDBPath, "SQLite database path")
		asJSON := fs.Bool("json", false, "output as JSON")
		if err := fs.Parse(subArgs); err != nil {
			return 2
		}
		db, err := store.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(stderr, "flakelab quarantine: open db: %v\n", err)
			return 1
		}
		defer db.Close()
		entries, err := db.ListQuarantine(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "flakelab quarantine: list: %v\n", err)
			return 1
		}
		if *asJSON {
			data, _ := json.MarshalIndent(entries, "", "  ")
			fmt.Fprintf(stdout, "%s\n", data)
			return 0
		}
		fmt.Fprintf(stdout, "Quarantined tests (%d):\n", len(entries))
		for _, q := range entries {
			exp := "never"
			if q.ExpiresAt != "" {
				exp = q.ExpiresAt
			}
			fmt.Fprintf(stdout, "  %s  status=%s  expires=%s  reason=%s\n", q.NodeID, q.Status, exp, q.Reason)
		}
		return 0

	case "add":
		fs := flag.NewFlagSet("quarantine add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dbPath := fs.String("db", defaultDBPath, "SQLite database path")
		reason := fs.String("reason", "flaky", "quarantine reason")
		ttlStr := fs.String("ttl", "7d", "TTL before expiry (e.g. 24h, 7d)")
		polluters := fs.String("polluters", "", "comma-separated polluter nodeids")
		runID := fs.String("run", "", "associated run ID")
		flagArgs, posArgs := reorderArgs(subArgs, map[string]bool{
			"db": true, "reason": true, "ttl": true, "polluters": true, "run": true,
		})
		if err := fs.Parse(flagArgs); err != nil {
			return 2
		}
		if len(posArgs) != 1 {
			fmt.Fprintln(stderr, "flakelab quarantine add: requires exactly one <nodeid>")
			return 2
		}
		ttl, err := parseTTL(*ttlStr)
		if err != nil {
			fmt.Fprintf(stderr, "flakelab quarantine add: invalid --ttl %q: %v\n", *ttlStr, err)
			return 2
		}
		var polluterList []string
		for _, p := range strings.Split(*polluters, ",") {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				polluterList = append(polluterList, trimmed)
			}
		}
		now := time.Now().UTC()
		expiresAt := ""
		if ttl > 0 {
			expiresAt = now.Add(ttl).Format(time.RFC3339Nano)
		}
		db, err := store.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(stderr, "flakelab quarantine: open db: %v\n", err)
			return 1
		}
		defer db.Close()
		if err := db.UpsertQuarantine(ctx, store.QuarantineEntry{
			NodeID:          posArgs[0],
			Reason:          *reason,
			RunID:           *runID,
			PolluterNodeIDs: polluterList,
			QuarantinedAt:   now,
			ExpiresAt:       expiresAt,
			Status:          "active",
		}); err != nil {
			fmt.Fprintf(stderr, "flakelab quarantine add: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "quarantined %s (expires=%s)\n", posArgs[0], expiresAt)
		return 0

	case "expire":
		fs := flag.NewFlagSet("quarantine expire", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dbPath := fs.String("db", defaultDBPath, "SQLite database path")
		if err := fs.Parse(subArgs); err != nil {
			return 2
		}
		db, err := store.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(stderr, "flakelab quarantine: open db: %v\n", err)
			return 1
		}
		defer db.Close()
		count, err := db.ExpireQuarantine(ctx, time.Now().UTC())
		if err != nil {
			fmt.Fprintf(stderr, "flakelab quarantine expire: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "expired %d quarantine entr(ies)\n", count)
		return 0

	case "release":
		fs := flag.NewFlagSet("quarantine release", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dbPath := fs.String("db", defaultDBPath, "SQLite database path")
		reason := fs.String("reason", "released", "release reason")
		flagArgs, posArgs := reorderArgs(subArgs, map[string]bool{"db": true, "reason": true})
		if err := fs.Parse(flagArgs); err != nil {
			return 2
		}
		if len(posArgs) != 1 {
			fmt.Fprintln(stderr, "flakelab quarantine release: requires exactly one <nodeid>")
			return 2
		}
		db, err := store.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(stderr, "flakelab quarantine: open db: %v\n", err)
			return 1
		}
		defer db.Close()
		if err := db.UpsertQuarantine(ctx, store.QuarantineEntry{
			NodeID: posArgs[0],
			Reason: *reason,
			Status: "released",
		}); err != nil {
			fmt.Fprintf(stderr, "flakelab quarantine release: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "released %s\n", posArgs[0])
		return 0

	default:
		fmt.Fprintf(stderr, "flakelab quarantine: unknown subcommand %q (expected list, add, expire, release)\n", sub)
		return 2
	}
}

func parseTTL(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "0" {
		return 0, nil
	}
	if strings.HasSuffix(s, "d") {
		daysStr := strings.TrimSuffix(s, "d")
		days, err := strconv.ParseFloat(daysStr, 64)
		if err != nil || days < 0 {
			return 0, fmt.Errorf("invalid day duration %q", s)
		}
		return time.Duration(days * float64(24*time.Hour)), nil
	}
	return time.ParseDuration(s)
}

// reorderArgs moves flags before positional arguments so users can write either
// `flakelab run --budget 10 victim` or `flakelab run victim --budget 10`.
func reorderArgs(args []string, valueFlags map[string]bool) (flags, positionals []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			flags = append(flags, arg)
			name := strings.TrimLeft(arg, "-")
			if !strings.Contains(name, "=") && valueFlags[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positionals = append(positionals, arg)
	}
	return flags, positionals
}

func readNodeIDFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ids = append(ids, line)
	}
	return ids, nil
}

func sliceBefore(ids []string, target string) []string {
	for i, id := range ids {
		if id == target {
			return ids[:i]
		}
	}
	return ids
}

func detectPluginDir(explicit, workDir string) string {
	if explicit != "" {
		if abs, err := filepath.Abs(explicit); err == nil {
			return abs
		}
		return explicit
	}
	candidates := []string{
		filepath.Join(workDir, "plugin"),
		filepath.Join(filepath.Dir(workDir), "plugin"),
		"plugin",
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "plugin"))
	}
	for _, dir := range candidates {
		if st, err := os.Stat(filepath.Join(dir, "pytest_flakelab", "plugin.py")); err == nil && !st.IsDir() {
			if abs, err := filepath.Abs(dir); err == nil {
				return abs
			}
			return dir
		}
	}
	return ""
}
