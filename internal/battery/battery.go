// Package battery implements flakelab's controlled 4-stage experiment pipeline
// (alone -> order -> cpu -> net), changing one variable at a time against a
// baseline control and persisting every experiment to SQLite for replay.
package battery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RajavarshanM2007/flakelab/internal/adapter"
	"github.com/RajavarshanM2007/flakelab/internal/adapter/pytest"
	"github.com/RajavarshanM2007/flakelab/internal/ddmin"
	"github.com/RajavarshanM2007/flakelab/internal/sandbox"
	"github.com/RajavarshanM2007/flakelab/internal/stats"
	"github.com/RajavarshanM2007/flakelab/internal/store"
)

// Verdict classifies the root cause determined by the battery pipeline.
type Verdict string

const (
	VerdictOrderDependent   Verdict = "order-dependent"
	VerdictCPUSensitive     Verdict = "cpu-sensitive"
	VerdictNetworkDependent Verdict = "network-dependent"
	VerdictBrittle          Verdict = "brittle"
	VerdictBroken           Verdict = "broken"
	VerdictUnexplained      Verdict = "unexplained"
)

const (
	defaultAloneTrials   = 6
	defaultCPUTrials     = 6
	defaultNetTrials     = 6
	defaultCPUQuota      = 0.25
	defaultMinEffectSize = 0.25
)

// Config controls the 4-stage experiment pipeline.
type Config struct {
	RunID              string        `json:"run_id"`
	WorkDir            string        `json:"work_dir"`
	HashSeed           string        `json:"hash_seed"`
	PythonBin          string        `json:"python_bin,omitempty"`
	ContainerPythonBin string        `json:"container_python_bin,omitempty"`
	DockerImage        string        `json:"docker_image,omitempty"`
	AloneTrials        int           `json:"alone_trials"`
	CPUTrials          int           `json:"cpu_trials"`
	NetTrials          int           `json:"net_trials"`
	CPUQuota           float64       `json:"cpu_quota"`
	MemoryLimit        string        `json:"memory_limit,omitempty"`
	Timeout            time.Duration `json:"timeout,omitempty"`
	DDMinBudget        int           `json:"ddmin_budget,omitempty"`
	MinEffectSize      float64       `json:"min_effect_size"`
	ReproRate          float64       `json:"repro_rate"`
	MaxMissProb        float64       `json:"max_miss_prob"`
	Diagnostic         bool          `json:"diagnostic"`
}

func (c Config) withDefaults() Config {
	if c.HashSeed == "" {
		c.HashSeed = pytest.DefaultHashSeed
	}
	if c.AloneTrials <= 0 {
		c.AloneTrials = defaultAloneTrials
	}
	if c.CPUTrials <= 0 {
		c.CPUTrials = defaultCPUTrials
	}
	if c.NetTrials <= 0 {
		c.NetTrials = defaultNetTrials
	}
	if c.CPUQuota <= 0 {
		c.CPUQuota = defaultCPUQuota
	}
	if c.MinEffectSize <= 0 {
		c.MinEffectSize = defaultMinEffectSize
	}
	if c.ReproRate <= 0 {
		c.ReproRate = stats.DefaultReproRate
	}
	if c.MaxMissProb <= 0 {
		c.MaxMissProb = stats.DefaultMaxMissProb
	}
	return c
}

// TestRunner executes an ordered test run inside a Sandbox under Constraints.
type TestRunner interface {
	Run(ctx context.Context, sb sandbox.Sandbox, constraints sandbox.Constraints, req adapter.RunRequest) (adapter.RunResult, error)
}

// NewPytestRunner returns a TestRunner backed by the pytest adapter and executing
// pytest through the provided Sandbox backend.
func NewPytestRunner(pythonBin, pluginDir string) TestRunner {
	return pytestRunner{pythonBin: pythonBin, containerPythonBin: "python3", pluginDir: pluginDir}
}

// NewPytestRunnerWithContainer returns a TestRunner that uses pythonBin for
// local execution and containerPythonBin (default "python3") inside Docker.
func NewPytestRunnerWithContainer(pythonBin, containerPythonBin, pluginDir string) TestRunner {
	if containerPythonBin == "" {
		containerPythonBin = "python3"
	}
	return pytestRunner{
		pythonBin:          pythonBin,
		containerPythonBin: containerPythonBin,
		pluginDir:          pluginDir,
	}
}

type pytestRunner struct {
	pythonBin          string
	containerPythonBin string
	pluginDir          string
}

func (r pytestRunner) Run(ctx context.Context, sb sandbox.Sandbox, constraints sandbox.Constraints, req adapter.RunRequest) (adapter.RunResult, error) {
	if sb == nil {
		sb = sandbox.NewLocal()
	}
	pyBin := r.pythonBin
	if sb.Name() == "docker" {
		if r.containerPythonBin != "" {
			pyBin = r.containerPythonBin
		} else {
			pyBin = "python3"
		}
	}
	a := pytest.New(pyBin, r.pluginDir)
	if sb.Name() == "docker" {
		if r.pluginDir != "" {
			a.ContainerPluginDir = sandbox.DefaultPluginMountPath
		}
		a.ContainerTempDir = sandbox.DefaultTempMountPath
	}
	a.Runner = func(ctx context.Context, spec pytest.CommandSpec) pytest.CommandOutput {
		env := spec.Env
		execSB := sb
		// Avoid forwarding full host environment into containers and mount the
		// per-run temp directory so order.txt and events.jsonl are shared.
		if sb.Name() == "docker" {
			env = filterContainerEnv(env)
			if dk, ok := sb.(*sandbox.Docker); ok && spec.TempDir != "" {
				execSB = dk.WithExtraMounts(spec.TempDir + ":" + sandbox.DefaultTempMountPath)
			}
		}
		res, err := execSB.Exec(ctx, sandbox.ExecRequest{
			Command:     spec.Name,
			Args:        spec.Args,
			WorkDir:     spec.WorkDir,
			Env:         env,
			Constraints: constraints,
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
	return a.Run(ctx, req)
}

func filterContainerEnv(env []string) []string {
	var out []string
	for _, entry := range env {
		if strings.HasPrefix(entry, "PYTHONHASHSEED=") || strings.HasPrefix(entry, "PYTHONPATH=") {
			out = append(out, entry)
		}
	}
	return out
}

// StageStats summarizes failure observations for a single experimental stage.
type StageStats struct {
	Stage       string              `json:"stage"`
	Trials      int                 `json:"trials"`
	Failures    int                 `json:"failures"`
	ReproRate   float64             `json:"repro_rate"`
	CILow       float64             `json:"ci_low"`
	CIHigh      float64             `json:"ci_high"`
	Constraints sandbox.Constraints `json:"constraints"`
	Sandbox     string              `json:"sandbox"`
}

func newStageStats(stage, sbName string, c sandbox.Constraints, failures, trials int) StageStats {
	rate := 0.0
	if trials > 0 {
		rate = float64(failures) / float64(trials)
	}
	low, high := stats.WilsonInterval(failures, trials, stats.Z95)
	return StageStats{
		Stage:       stage,
		Trials:      trials,
		Failures:    failures,
		ReproRate:   rate,
		CILow:       low,
		CIHigh:      high,
		Constraints: c,
		Sandbox:     sbName,
	}
}

// Result reports the final verdict, minimized polluter set, confidence bounds,
// and per-stage measurements produced by Battery.Diagnose.
type Result struct {
	RunID           string      `json:"run_id"`
	VictimNodeID    string      `json:"victim_nodeid"`
	Verdict         Verdict     `json:"verdict"`
	Reason          string      `json:"reason"`
	Polluters       []string    `json:"polluters,omitempty"`
	GuiltyFiles     []string    `json:"guilty_files,omitempty"`
	OrderHash       string      `json:"order_hash,omitempty"`
	ReproRate       float64     `json:"repro_rate"`
	CILow           float64     `json:"ci_low"`
	CIHigh          float64     `json:"ci_high"`
	Trials          int         `json:"trials"`
	Failures        int         `json:"failures"`
	UsedDDMin       bool        `json:"used_ddmin"`
	BudgetExhausted bool        `json:"budget_exhausted"`
	Stages          []StageStats `json:"stages"`
	ExperimentIDs   []string    `json:"experiment_ids,omitempty"`
}

// Battery executes the controlled 4-stage experiment pipeline.
type Battery struct {
	Runner         TestRunner
	ControlSandbox sandbox.Sandbox
	CPUSandbox     sandbox.Sandbox
	NetSandbox     sandbox.Sandbox
	Store          *store.Store
}

// Diagnose runs the controlled 4-stage pipeline for victim given its original
// preceding test prefix.
func (b *Battery) Diagnose(ctx context.Context, victim string, prefix []string, cfg Config) (Result, error) {
	if victim == "" {
		return Result{}, errors.New("battery: victim nodeid must not be empty")
	}
	if b.Runner == nil {
		return Result{}, errors.New("battery: Runner must not be nil")
	}
	cfg = cfg.withDefaults()
	if cfg.RunID == "" {
		cfg.RunID = fmt.Sprintf("run-%d", time.Now().UTC().UnixNano())
	}
	controlSB := b.ControlSandbox
	if controlSB == nil {
		controlSB = sandbox.NewLocal()
	}

	stopRule, err := stats.NewStopRule(stats.Config{
		ReproRate:   cfg.ReproRate,
		MaxMissProb: cfg.MaxMissProb,
	})
	if err != nil {
		return Result{}, fmt.Errorf("battery: invalid stop rule: %w", err)
	}

	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return Result{}, fmt.Errorf("battery: marshal config: %w", err)
	}

	if b.Store != nil {
		if err := b.Store.SaveRun(ctx, store.Run{
			ID:           cfg.RunID,
			RepoDir:      cfg.WorkDir,
			Command:      "flakelab battery",
			HashSeed:     cfg.HashSeed,
			Status:       "running",
			MetadataJSON: string(cfgJSON),
		}); err != nil {
			return Result{}, fmt.Errorf("battery: save run: %w", err)
		}
	}

	res := Result{
		RunID:        cfg.RunID,
		VictimNodeID: victim,
	}

	expSeq := 0
	execAndSave := func(stage string, sb sandbox.Sandbox, constraints sandbox.Constraints, order []string) (adapter.RunResult, bool, error) {
		expSeq++
		expID := fmt.Sprintf("%s-%s-%04d", cfg.RunID, stage, expSeq)
		orderCopy := append([]string(nil), order...)
		orderHash := ddmin.HashSubset(orderCopy)

		runRes, runErr := b.Runner.Run(ctx, sb, constraints, adapter.RunRequest{
			WorkDir:    cfg.WorkDir,
			NodeIDs:    orderCopy,
			HashSeed:   cfg.HashSeed,
			Diagnostic: cfg.Diagnostic,
			Timeout:    constraints.Timeout,
		})
		if runErr != nil {
			return adapter.RunResult{}, false, runErr
		}
		failed := runRes.HasFailure(victim) || runRes.Crashed || runRes.OOM

		if b.Store != nil {
			constraintsJSON, _ := json.Marshal(constraints)
			envMeta := map[string]string{
				"PYTHONHASHSEED":      cfg.HashSeed,
				"flakelab_stage":      stage,
				"flakelab_sandbox":    sb.Name(),
				"flakelab_config":     string(cfgJSON),
				"flakelab_constraints": string(constraintsJSON),
			}
			if cfg.PythonBin != "" {
				envMeta["flakelab_python"] = cfg.PythonBin
			}
			if cfg.ContainerPythonBin != "" {
				envMeta["flakelab_container_python"] = cfg.ContainerPythonBin
			}
			if cfg.DockerImage != "" {
				envMeta["flakelab_docker_image"] = cfg.DockerImage
			}
			exp := store.Experiment{
				ID:           expID,
				RunID:        cfg.RunID,
				VictimNodeID: victim,
				Order:        orderCopy,
				OrderHash:    orderHash,
				Kind:         stage,
				HashSeed:     cfg.HashSeed,
				Env:          envMeta,
				Reproduced:   failed,
				Trials:       1,
				FailureKind:  string(runRes.FailureKind),
				ExitCode:     runRes.ExitCode,
				SawFinish:    runRes.SawFinish,
				DurationMS:   float64(runRes.Duration) / float64(time.Millisecond),
			}
			if err := b.Store.SaveExperiment(ctx, exp); err != nil {
				return adapter.RunResult{}, false, fmt.Errorf("battery: save experiment %s: %w", expID, err)
			}
			attempts := make([]store.Attempt, 0, len(runRes.Events))
			for _, ev := range runRes.Events {
				attempts = append(attempts, store.Attempt{
					ExperimentID: expID,
					NodeID:       ev.NodeID,
					Phase:        ev.Phase,
					AttemptNum:   ev.Attempt,
					Outcome:      ev.Outcome,
					DurationMS:   ev.DurationMS,
					ErrorSig:     ev.ErrorSig,
				})
			}
			if err := b.Store.SaveAttempts(ctx, expID, attempts); err != nil {
				return adapter.RunResult{}, false, fmt.Errorf("battery: save attempts for %s: %w", expID, err)
			}
		}
		res.ExperimentIDs = append(res.ExperimentIDs, expID)
		if runRes.FailureKind == adapter.FailureInfra && !runRes.HasFailure(victim) {
			detail := strings.TrimSpace(runRes.Stderr)
			if detail == "" {
				detail = strings.TrimSpace(runRes.Stdout)
			}
			if len(detail) > 600 {
				detail = detail[:600] + "..."
			}
			return runRes, false, fmt.Errorf("pytest infrastructure error during stage %s (exit %d, exp %s): %s", stage, runRes.ExitCode, expID, detail)
		}
		return runRes, failed, nil
	}

	finalize := func(verdict Verdict, reason string, statsFailures, statsTrials int) (Result, error) {
		res.Verdict = verdict
		res.Reason = reason
		res.Failures = statsFailures
		res.Trials = statsTrials
		if statsTrials > 0 {
			res.ReproRate = float64(statsFailures) / float64(statsTrials)
		}
		res.CILow, res.CIHigh = stats.WilsonInterval(statsFailures, statsTrials, stats.Z95)

		if b.Store != nil {
			if _, err := b.Store.SavePolluterVerdict(ctx, store.PolluterVerdict{
				RunID:           cfg.RunID,
				VictimNodeID:    victim,
				PolluterNodeIDs: res.Polluters,
				OrderHash:       res.OrderHash,
				ReproRate:       res.ReproRate,
				CILow:           res.CILow,
				CIHigh:          res.CIHigh,
				Trials:          res.Trials,
				Failures:        res.Failures,
				Verdict:         string(res.Verdict),
				UsedDDMin:       res.UsedDDMin,
				BudgetExhausted: res.BudgetExhausted,
			}); err != nil {
				return Result{}, fmt.Errorf("battery: save verdict: %w", err)
			}
			_ = b.Store.SaveRun(ctx, store.Run{
				ID:           cfg.RunID,
				RepoDir:      cfg.WorkDir,
				Command:      "flakelab battery",
				HashSeed:     cfg.HashSeed,
				Status:       "completed",
				MetadataJSON: string(cfgJSON),
			})
		}
		return res, nil
	}

	baseConstraints := sandbox.Constraints{
		Memory:  cfg.MemoryLimit,
		Timeout: cfg.Timeout,
	}

	// Stage 1: Alone (baseline control).
	aloneOrder := []string{victim}
	aloneFailures := 0
	for i := 0; i < cfg.AloneTrials; i++ {
		_, failed, err := execAndSave("alone", controlSB, baseConstraints, aloneOrder)
		if err != nil {
			return Result{}, err
		}
		if failed {
			aloneFailures++
		}
	}
	aloneStage := newStageStats("alone", controlSB.Name(), baseConstraints, aloneFailures, cfg.AloneTrials)
	res.Stages = append(res.Stages, aloneStage)

	// Always fails alone -> distinguish brittle (passes in suite) vs broken (always fails).
	if aloneFailures == cfg.AloneTrials {
		if len(prefix) > 0 {
			suiteOrder := append(append([]string(nil), prefix...), victim)
			_, failed, err := execAndSave("control_prefix", controlSB, baseConstraints, suiteOrder)
			if err != nil {
				return Result{}, err
			}
			suiteFailures := 0
			if failed {
				suiteFailures = 1
			}
			res.Stages = append(res.Stages, newStageStats("control_prefix", controlSB.Name(), baseConstraints, suiteFailures, 1))
			if !failed {
				return finalize(VerdictBrittle, "always fails alone but passes after suite prefix", aloneFailures, cfg.AloneTrials)
			}
		}
		return finalize(VerdictBroken, "always fails alone and in suite", aloneFailures, cfg.AloneTrials)
	}

	// Stage 2: Order (when victim passed every alone trial).
	if aloneFailures == 0 && len(prefix) > 0 {
		type obs struct {
			failed   bool
			failures int
			trials   int
		}
		observations := make(map[string]obs)
		var evalErr error

		evalOrderWithStopRule := func(stage string, order []string) (bool, int) {
			key := ddmin.HashSubset(order)
			if prev, ok := observations[key]; ok {
				return prev.failed, prev.trials
			}
			failures, trials := 0, 0
			outcome := stopRule.Run(func() bool {
				if evalErr != nil {
					return false
				}
				_, f, err := execAndSave(stage, controlSB, baseConstraints, order)
				if err != nil {
					evalErr = err
					return false
				}
				trials++
				if f {
					failures++
				}
				return f
			})
			o := obs{failed: outcome.Failed, failures: failures, trials: trials}
			observations[key] = o
			return o.failed, o.trials
		}

		fullPrefixOrder := append(append([]string(nil), prefix...), victim)
		prefixFailed, prefixTrials := evalOrderWithStopRule("order_prefix", fullPrefixOrder)
		if evalErr != nil {
			return Result{}, evalErr
		}
		prefixObs := observations[ddmin.HashSubset(fullPrefixOrder)]
		res.Stages = append(res.Stages, newStageStats("order", controlSB.Name(), baseConstraints, prefixObs.failures, prefixTrials))

		if prefixFailed {
			remainingBudget := cfg.DDMinBudget
			hasBudget := cfg.DDMinBudget > 0
			usedDDMin := false
			budgetExhausted := false

			// Step 2a: Bisect files first when the prefix spans multiple files.
			prefixFiles := pytest.ExtractFiles(prefix)
			guiltyFiles := prefixFiles
			if len(prefixFiles) > 1 {
				fileMinimizer := ddmin.NewMinimizer()
				fileOracle := func(fileSubset []string) (bool, int) {
					subOrder := append(filterTestsByFiles(prefix, fileSubset), victim)
					return evalOrderWithStopRule("order_file_ddmin", subOrder)
				}
				fileRes, err := fileMinimizer.Minimize(prefixFiles, fileOracle, ddmin.Config{Budget: remainingBudget})
				if evalErr != nil {
					return Result{}, evalErr
				}
				if err != nil {
					return Result{}, fmt.Errorf("battery: file ddmin: %w", err)
				}
				if fileRes.UsedDDMin {
					usedDDMin = true
				}
				if fileRes.BudgetExhausted {
					budgetExhausted = true
				}
				if hasBudget {
					remainingBudget -= fileRes.Evaluations
					if remainingBudget < 0 {
						remainingBudget = 0
					}
				}
				if len(fileRes.Polluters) > 0 {
					guiltyFiles = fileRes.Polluters
				}
			}
			res.GuiltyFiles = guiltyFiles

			// Step 2b: Minimize tests within the guilty file(s).
			candidateTests := filterTestsByFiles(prefix, guiltyFiles)
			polluters := candidateTests
			if len(candidateTests) > 0 && (!hasBudget || remainingBudget > 0) {
				testMinimizer := ddmin.NewMinimizer()
				testOracle := func(testSubset []string) (bool, int) {
					subOrder := append(append([]string(nil), testSubset...), victim)
					return evalOrderWithStopRule("order_test_ddmin", subOrder)
				}
				testRes, err := testMinimizer.Minimize(candidateTests, testOracle, ddmin.Config{Budget: remainingBudget})
				if evalErr != nil {
					return Result{}, evalErr
				}
				if err != nil {
					return Result{}, fmt.Errorf("battery: test ddmin: %w", err)
				}
				if testRes.UsedDDMin {
					usedDDMin = true
				}
				if testRes.BudgetExhausted {
					budgetExhausted = true
				}
				if len(testRes.Polluters) > 0 {
					polluters = testRes.Polluters
				}
			}

			winOrder := append(append([]string(nil), polluters...), victim)
			winKey := ddmin.HashSubset(winOrder)
			winObs := observations[winKey]
			if winObs.trials == 0 {
				winObs = prefixObs
			}

			res.Polluters = polluters
			res.OrderHash = winKey
			res.UsedDDMin = usedDDMin
			res.BudgetExhausted = budgetExhausted

			reason := fmt.Sprintf("passes alone (%d/%d) but fails after %d polluter(s)", cfg.AloneTrials, cfg.AloneTrials, len(polluters))
			return finalize(VerdictOrderDependent, reason, winObs.failures, winObs.trials)
		}
	}

	// Stage 3: CPU starvation (when victim was mixed alone).
	if aloneFailures > 0 && aloneFailures < cfg.AloneTrials && b.CPUSandbox != nil {
		cpuConstraints := sandbox.Constraints{
			CPUs:    cfg.CPUQuota,
			Memory:  cfg.MemoryLimit,
			Timeout: cfg.Timeout,
		}
		cpuFailures := 0
		for i := 0; i < cfg.CPUTrials; i++ {
			_, failed, err := execAndSave("cpu", b.CPUSandbox, cpuConstraints, aloneOrder)
			if err != nil {
				return Result{}, err
			}
			if failed {
				cpuFailures++
			}
		}
		cpuStage := newStageStats("cpu", b.CPUSandbox.Name(), cpuConstraints, cpuFailures, cfg.CPUTrials)
		res.Stages = append(res.Stages, cpuStage)

		if cpuFailures > 0 && (cpuStage.ReproRate-aloneStage.ReproRate) >= cfg.MinEffectSize {
			reason := fmt.Sprintf("failure rate increased from %.0f%% (control) to %.0f%% under --cpus=%.2f",
				aloneStage.ReproRate*100, cpuStage.ReproRate*100, cfg.CPUQuota)
			return finalize(VerdictCPUSensitive, reason, cpuFailures, cfg.CPUTrials)
		}
	}

	// Stage 4: Network isolation (--network none / loopback-only).
	if b.NetSandbox != nil {
		netConstraints := sandbox.Constraints{
			Memory:  cfg.MemoryLimit,
			Network: sandbox.NetworkNone,
			Timeout: cfg.Timeout,
		}
		netFailures := 0
		for i := 0; i < cfg.NetTrials; i++ {
			_, failed, err := execAndSave("net", b.NetSandbox, netConstraints, aloneOrder)
			if err != nil {
				return Result{}, err
			}
			if failed {
				netFailures++
			}
		}
		netStage := newStageStats("net", b.NetSandbox.Name(), netConstraints, netFailures, cfg.NetTrials)
		res.Stages = append(res.Stages, netStage)

		if netFailures > 0 && (netStage.ReproRate-aloneStage.ReproRate) >= cfg.MinEffectSize {
			reason := fmt.Sprintf("failure rate increased from %.0f%% (control) to %.0f%% under --network none",
				aloneStage.ReproRate*100, netStage.ReproRate*100)
			return finalize(VerdictNetworkDependent, reason, netFailures, cfg.NetTrials)
		}
	}

	if aloneFailures == 0 {
		return finalize(VerdictUnexplained, "passed alone and did not reproduce under order or isolation checks", aloneFailures, cfg.AloneTrials)
	}
	return finalize(VerdictUnexplained, "flaky alone without significant sensitivity to CPU throttling or network isolation", aloneFailures, cfg.AloneTrials)
}

func filterTestsByFiles(tests []string, files []string) []string {
	allowed := make(map[string]struct{}, len(files))
	for _, f := range files {
		allowed[f] = struct{}{}
	}
	var out []string
	for _, id := range tests {
		file := id
		if idx := strings.Index(id, "::"); idx >= 0 {
			file = id[:idx]
		}
		if _, ok := allowed[file]; ok {
			out = append(out, id)
		}
	}
	return out
}
