package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/RajavarshanM2007/flakelab/internal/adapter"
	"github.com/RajavarshanM2007/flakelab/internal/adapter/pytest"
	"github.com/RajavarshanM2007/flakelab/internal/battery"
	"github.com/RajavarshanM2007/flakelab/internal/report"
	"github.com/RajavarshanM2007/flakelab/internal/sandbox"
	"github.com/RajavarshanM2007/flakelab/internal/stats"
	"github.com/RajavarshanM2007/flakelab/internal/store"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	EventProgress = "flakelab:progress"
	EventLog      = "flakelab:log"
)

// Settings holds default configuration for the desktop workbench.
type Settings struct {
	DBPath             string  `json:"db_path"`
	WorkDir            string  `json:"work_dir"`
	Sandbox            string  `json:"sandbox"`
	PythonBin          string  `json:"python_bin"`
	ContainerPythonBin string  `json:"container_python_bin"`
	DockerImage        string  `json:"docker_image"`
	PluginDir          string  `json:"plugin_dir"`
	Budget             int     `json:"budget"`
	Trials             int     `json:"trials"`
	CPUQuota           float64 `json:"cpu_quota"`
	Timeout            string  `json:"timeout"`
	HashSeed           string  `json:"hashseed"`
}

// RunRequest configures a diagnostic run triggered from the UI.
type RunRequest struct {
	VictimNodeID       string  `json:"victim_nodeid"`
	WorkDir            string  `json:"work_dir"`
	Sandbox            string  `json:"sandbox"`
	PythonBin          string  `json:"python_bin"`
	ContainerPythonBin string  `json:"container_python_bin"`
	DockerImage        string  `json:"docker_image"`
	PluginDir          string  `json:"plugin_dir"`
	PrefixFile         string  `json:"prefix_file"`
	Budget             int     `json:"budget"`
	Trials             int     `json:"trials"`
	CPUQuota           float64 `json:"cpu_quota"`
	MemoryLimit        string  `json:"memory_limit"`
	Timeout            string  `json:"timeout"`
	HashSeed           string  `json:"hashseed"`
	DBPath             string  `json:"db_path"`
}

// ProgressEvent is emitted to the frontend via Wails events during Run/Replay.
type ProgressEvent struct {
	RunID           string `json:"run_id"`
	Stage           string `json:"stage"`
	Detail          string `json:"detail"`
	CompletedTrials int    `json:"completed_trials"`
	TotalTrials     int    `json:"total_trials"`
	Status          string `json:"status"`
}

// LogEvent streams real-time stdout/stderr and status lines to the bottom drawer.
type LogEvent struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Stage     string `json:"stage"`
	Message   string `json:"message"`
}

// ExperimentDetail bundles a persisted store.Experiment with its Attempts and captured logs.
type ExperimentDetail struct {
	ID          string          `json:"id"`
	RunID       string          `json:"run_id"`
	Kind        string          `json:"kind"`
	Sandbox     string          `json:"sandbox"`
	Order       []string        `json:"order"`
	OrderHash   string          `json:"order_hash"`
	HashSeed    string          `json:"hash_seed"`
	Reproduced  bool            `json:"reproduced"`
	FailureKind string          `json:"failure_kind"`
	ExitCode    int             `json:"exit_code"`
	SawFinish   bool            `json:"saw_finish"`
	DurationMS  float64         `json:"duration_ms"`
	CreatedAt   string          `json:"created_at"`
	Attempts    []store.Attempt `json:"attempts"`
	Stdout      string          `json:"stdout,omitempty"`
	Stderr      string          `json:"stderr,omitempty"`
}

// RunDetails represents the full diagnostic state for a completed, failed, or historical run.
type RunDetails struct {
	RunID              string               `json:"run_id"`
	Status             string               `json:"status"`
	InfraError         string               `json:"infra_error,omitempty"`
	InfraExitCode      int                  `json:"infra_exit_code,omitempty"`
	VictimNodeID       string               `json:"victim_nodeid"`
	WorkDir            string               `json:"work_dir"`
	Sandbox            string               `json:"sandbox"`
	HashSeed           string               `json:"hash_seed"`
	PythonBin          string               `json:"python_bin"`
	ContainerPythonBin string               `json:"container_python_bin"`
	DockerImage        string               `json:"docker_image,omitempty"`
	ReplayID           string               `json:"replay_id"`
	ReplayCommand      string               `json:"replay_command"`
	Evidence           string               `json:"evidence"`
	Result             battery.Result       `json:"result"`
	Experiments        []ExperimentDetail   `json:"experiments"`
	CreatedAt          string               `json:"created_at"`
}

// StageSummary summarizes a stage for the History table.
type StageSummary struct {
	Trials   int     `json:"trials"`
	Failures int     `json:"failures"`
	CILow    float64 `json:"ci_low"`
	CIHigh   float64 `json:"ci_high"`
	Sandbox  string  `json:"sandbox"`
}

// RunSummary is a row in the History table.
type RunSummary struct {
	RunID         string       `json:"run_id"`
	CreatedAt     string       `json:"created_at"`
	VictimNodeID  string       `json:"victim_nodeid"`
	Verdict       string       `json:"verdict"`
	Status        string       `json:"status"`
	Sandbox       string       `json:"sandbox"`
	HashSeed      string       `json:"hash_seed"`
	Alone         StageSummary `json:"alone"`
	Order         StageSummary `json:"order"`
	CILow         float64      `json:"ci_low"`
	CIHigh        float64      `json:"ci_high"`
	Polluters     []string     `json:"polluters"`
	ReplayID      string       `json:"replay_id"`
	WorkDir       string       `json:"work_dir"`
}

// ReplayResult captures side-by-side Original vs. Replay verification.
type ReplayResult struct {
	ExperimentID        string               `json:"experiment_id"`
	VictimNodeID        string               `json:"victim_nodeid"`
	Order               []string             `json:"order"`
	HashSeed            string               `json:"hash_seed"`
	Sandbox             string               `json:"sandbox"`
	PythonBin           string               `json:"python_bin"`
	ContainerPythonBin  string               `json:"container_python_bin"`
	DockerImage         string               `json:"docker_image,omitempty"`
	OriginalReproduced  bool                 `json:"original_reproduced"`
	OriginalExitCode    int                  `json:"original_exit_code"`
	OriginalFailureKind string               `json:"original_failure_kind"`
	ReplayReproduced    bool                 `json:"replay_reproduced"`
	ReplayExitCode      int                  `json:"replay_exit_code"`
	ReplayFailureKind   string               `json:"replay_failure_kind"`
	Matched             bool                 `json:"matched"`
	SawFinish           bool                 `json:"saw_finish"`
	DurationMS          float64              `json:"duration_ms"`
	Stdout              string               `json:"stdout,omitempty"`
	Stderr              string               `json:"stderr,omitempty"`
	Events              []adapter.PhaseEvent `json:"events"`
}

type capturedOutput struct {
	stdout string
	stderr string
}

// FlakelabService is the thin Wails v3 service wrapper around flakelab's Go packages.
type FlakelabService struct {
	app      *application.App
	mu       sync.Mutex
	settings Settings
	logs     map[string][]capturedOutput
}

// NewFlakelabService initializes defaults relative to the repository root.
func NewFlakelabService() *FlakelabService {
	repoRoot := findRepoRoot()
	workDir := repoRoot
	if st, err := os.Stat(filepath.Join(repoRoot, "testbed")); err == nil && st.IsDir() {
		workDir = filepath.Join(repoRoot, "testbed")
	}
	pyBin := "python3"
	if runtime.GOOS == "windows" {
		pyBin = "py"
	}
	return &FlakelabService{
		logs: make(map[string][]capturedOutput),
		settings: Settings{
			DBPath:             filepath.Join(repoRoot, "flakelab.db"),
			WorkDir:            workDir,
			Sandbox:            "local",
			PythonBin:          pyBin,
			ContainerPythonBin: "python3",
			DockerImage:        "flakelab-testbed:latest",
			PluginDir:          detectPluginDir("", workDir),
			Budget:             30,
			Trials:             6,
			CPUQuota:           0.25,
			Timeout:            "60s",
			HashSeed:           "0",
		},
	}
}

func (s *FlakelabService) setApp(app *application.App) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app = app
}

func (s *FlakelabService) emit(name string, payload any) {
	s.mu.Lock()
	app := s.app
	s.mu.Unlock()
	if app != nil && app.Event != nil {
		app.Event.Emit(name, payload)
	}
}

func (s *FlakelabService) emitLog(level, stage, message string) {
	for _, line := range strings.Split(strings.TrimRight(message, "\r\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		s.emit(EventLog, LogEvent{
			Timestamp: time.Now().Format("15:04:05.000"),
			Level:     level,
			Stage:     stage,
			Message:   line,
		})
	}
}

// GetSettings returns the current default settings.
func (s *FlakelabService) GetSettings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// UpdateSettings updates and returns the active defaults.
func (s *FlakelabService) UpdateSettings(next Settings) Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(next.DBPath) != "" {
		s.settings.DBPath = next.DBPath
	}
	if strings.TrimSpace(next.WorkDir) != "" {
		s.settings.WorkDir = next.WorkDir
	}
	if next.Sandbox == "local" || next.Sandbox == "docker" {
		s.settings.Sandbox = next.Sandbox
	}
	if strings.TrimSpace(next.PythonBin) != "" {
		s.settings.PythonBin = next.PythonBin
	}
	if strings.TrimSpace(next.ContainerPythonBin) != "" {
		s.settings.ContainerPythonBin = next.ContainerPythonBin
	}
	if strings.TrimSpace(next.DockerImage) != "" {
		s.settings.DockerImage = next.DockerImage
	}
	s.settings.PluginDir = next.PluginDir
	if next.Budget >= 0 {
		s.settings.Budget = next.Budget
	}
	if next.Trials > 0 {
		s.settings.Trials = next.Trials
	}
	if next.CPUQuota > 0 {
		s.settings.CPUQuota = next.CPUQuota
	}
	if strings.TrimSpace(next.Timeout) != "" {
		s.settings.Timeout = next.Timeout
	}
	if strings.TrimSpace(next.HashSeed) != "" {
		s.settings.HashSeed = next.HashSeed
	}
	return s.settings
}

// Run executes the 4-stage flakelab diagnostic battery and streams live progress & logs.
func (s *FlakelabService) Run(req RunRequest) (RunDetails, error) {
	defaults := s.GetSettings()

	victim := strings.TrimSpace(req.VictimNodeID)
	if victim == "" {
		return RunDetails{}, errors.New("victim nodeid is required")
	}

	sbMode := strings.TrimSpace(req.Sandbox)
	if sbMode == "" {
		sbMode = defaults.Sandbox
	}
	if sbMode != "local" && sbMode != "docker" {
		return RunDetails{}, fmt.Errorf("unsupported sandbox %q (must be local or docker)", sbMode)
	}

	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" {
		workDir = defaults.WorkDir
	}
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		absWorkDir = workDir
	}

	pythonBin := strings.TrimSpace(req.PythonBin)
	if pythonBin == "" {
		pythonBin = defaults.PythonBin
	}
	containerPython := strings.TrimSpace(req.ContainerPythonBin)
	if containerPython == "" {
		containerPython = defaults.ContainerPythonBin
	}
	image := strings.TrimSpace(req.DockerImage)
	if image == "" {
		image = defaults.DockerImage
	}
	if sbMode == "docker" && image == "" {
		return RunDetails{}, errors.New("docker image is required when sandbox is docker")
	}

	pluginDir := strings.TrimSpace(req.PluginDir)
	if pluginDir == "" {
		pluginDir = defaults.PluginDir
	}
	resolvedPluginDir := detectPluginDir(pluginDir, absWorkDir)

	dbPath := strings.TrimSpace(req.DBPath)
	if dbPath == "" {
		dbPath = defaults.DBPath
	}

	trials := req.Trials
	if trials <= 0 {
		trials = defaults.Trials
	}
	cpuQuota := req.CPUQuota
	if cpuQuota <= 0 {
		cpuQuota = defaults.CPUQuota
	}
	timeoutStr := strings.TrimSpace(req.Timeout)
	if timeoutStr == "" {
		timeoutStr = defaults.Timeout
	}
	timeout, err := time.ParseDuration(timeoutStr)
	if err != nil {
		return RunDetails{}, fmt.Errorf("invalid timeout %q: %w", timeoutStr, err)
	}
	hashSeed := strings.TrimSpace(req.HashSeed)
	if hashSeed == "" {
		hashSeed = defaults.HashSeed
	}
	budget := req.Budget
	if budget < 0 {
		budget = defaults.Budget
	}

	runID := fmt.Sprintf("run-%d", time.Now().UTC().UnixNano())
	ctx := context.Background()

	var dockerSB *sandbox.Docker
	var controlSB, cpuSB, netSB sandbox.Sandbox
	if sbMode == "docker" {
		dockerSB = sandbox.NewDocker(sandbox.DockerConfig{
			Image:     image,
			PluginDir: resolvedPluginDir,
		})
		controlSB = dockerSB
		cpuSB = dockerSB
		netSB = dockerSB
	} else {
		controlSB = sandbox.NewLocal()
	}

	s.emit(EventProgress, ProgressEvent{
		RunID:  runID,
		Stage:  "collecting",
		Detail: fmt.Sprintf("Collecting tests in %s (%s)", absWorkDir, sbMode),
		Status: "running",
	})
	s.emitLog("info", "collect", fmt.Sprintf("Starting diagnostic %s for %s (%s)", runID, victim, sbMode))

	var prefix []string
	if pf := strings.TrimSpace(req.PrefixFile); pf != "" {
		prefixPath := pf
		if !filepath.IsAbs(prefixPath) {
			if _, statErr := os.Stat(prefixPath); statErr != nil {
				candidate := filepath.Join(filepath.Dir(absWorkDir), pf)
				if _, cErr := os.Stat(candidate); cErr == nil {
					prefixPath = candidate
				}
			}
		}
		prefix, err = readNodeIDFile(prefixPath)
		if err != nil {
			s.emitLog("error", "collect", err.Error())
			return RunDetails{}, fmt.Errorf("read prefix file: %w", err)
		}
		s.emitLog("info", "collect", fmt.Sprintf("Loaded %d prefix test(s) from %s", len(prefix), prefixPath))
	} else {
		var collected []string
		if dockerSB != nil {
			collected, err = collectInDocker(ctx, dockerSB, containerPython, resolvedPluginDir, absWorkDir)
		} else {
			a := pytest.New(pythonBin, resolvedPluginDir)
			collected, err = a.Collect(ctx, adapter.CollectRequest{
				WorkDir:    absWorkDir,
				Diagnostic: true,
			})
		}
		if err != nil {
			s.emitLog("error", "collect", err.Error())
			return RunDetails{}, fmt.Errorf("collect tests: %w", err)
		}
		prefix = sliceBefore(collected, victim)
		s.emitLog("info", "collect", fmt.Sprintf("Collected %d total tests (%d in prefix before victim)", len(collected), len(prefix)))
	}

	db, err := store.Open(dbPath)
	if err != nil {
		return RunDetails{}, fmt.Errorf("open db %q: %w", dbPath, err)
	}
	defer db.Close()

	baseRunner := battery.NewPytestRunnerWithContainer(pythonBin, containerPython, resolvedPluginDir)
	streamRunner := &streamingRunner{
		inner:   baseRunner,
		service: s,
		runID:   runID,
		trials:  trials,
	}

	b := &battery.Battery{
		Runner:         streamRunner,
		ControlSandbox: controlSB,
		CPUSandbox:     cpuSB,
		NetSandbox:     netSB,
		Store:          db,
	}

	res, diagErr := b.Diagnose(ctx, victim, prefix, battery.Config{
		RunID:              runID,
		WorkDir:            absWorkDir,
		HashSeed:           hashSeed,
		PythonBin:          pythonBin,
		ContainerPythonBin: containerPython,
		DockerImage:        image,
		AloneTrials:        trials,
		CPUTrials:          trials,
		NetTrials:          trials,
		CPUQuota:           cpuQuota,
		MemoryLimit:        strings.TrimSpace(req.MemoryLimit),
		Timeout:            timeout,
		DDMinBudget:        budget,
		Diagnostic:         true,
	})

	details, loadErr := s.buildRunDetails(ctx, db, runID)
	if diagErr != nil {
		s.emit(EventProgress, ProgressEvent{
			RunID:  runID,
			Stage:  "error",
			Detail: diagErr.Error(),
			Status: "error",
		})
		s.emitLog("error", "infra", diagErr.Error())
		if loadErr == nil {
			details.Status = "error"
			details.InfraError = diagErr.Error()
			if len(details.Experiments) > 0 {
				details.InfraExitCode = details.Experiments[len(details.Experiments)-1].ExitCode
			}
			return details, nil
		}
		return RunDetails{}, diagErr
	}
	if loadErr != nil {
		// Fall back to direct result if DB read fails.
		details = RunDetails{
			RunID:              runID,
			Status:             "completed",
			VictimNodeID:       victim,
			WorkDir:            absWorkDir,
			Sandbox:            sbMode,
			HashSeed:           hashSeed,
			PythonBin:          pythonBin,
			ContainerPythonBin: containerPython,
			DockerImage:        image,
			ReplayID:           report.ReplayID(res),
			ReplayCommand:      "flakelab replay " + report.ReplayID(res),
			Evidence:           report.EvidenceLabel(res),
			Result:             res,
		}
	}

	s.emit(EventProgress, ProgressEvent{
		RunID:  runID,
		Stage:  "verdict",
		Detail: fmt.Sprintf("Verdict: %s (%s)", res.Verdict, res.Reason),
		Status: "completed",
	})
	s.emitLog("info", "verdict", fmt.Sprintf("Verdict: %s — %s", res.Verdict, res.Reason))
	return details, nil
}

// Replay re-executes a saved experiment using its persisted python/docker/hashseed settings.
func (s *FlakelabService) Replay(experimentID string) (ReplayResult, error) {
	expID := strings.TrimSpace(experimentID)
	if expID == "" {
		return ReplayResult{}, errors.New("experiment ID is required")
	}

	defaults := s.GetSettings()
	db, err := store.Open(defaults.DBPath)
	if err != nil {
		return ReplayResult{}, fmt.Errorf("open db %q: %w", defaults.DBPath, err)
	}
	defer db.Close()

	ctx := context.Background()
	rec, err := db.LoadExperiment(ctx, expID)
	if err != nil {
		return ReplayResult{}, fmt.Errorf("load experiment %q: %w", expID, err)
	}

	var constraints sandbox.Constraints
	if raw := rec.Experiment.Env["flakelab_constraints"]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &constraints)
	}
	var savedCfg battery.Config
	if raw := rec.Experiment.Env["flakelab_config"]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &savedCfg)
	}

	resolvedWorkDir := savedCfg.WorkDir
	if resolvedWorkDir == "" {
		resolvedWorkDir = defaults.WorkDir
	}
	if abs, absErr := filepath.Abs(resolvedWorkDir); absErr == nil {
		resolvedWorkDir = abs
	}
	resolvedPluginDir := detectPluginDir(defaults.PluginDir, resolvedWorkDir)

	resolvedPython := savedCfg.PythonBin
	if resolvedPython == "" {
		resolvedPython = rec.Experiment.Env["flakelab_python"]
	}
	if resolvedPython == "" {
		resolvedPython = defaults.PythonBin
	}

	resolvedContainerPython := savedCfg.ContainerPythonBin
	if resolvedContainerPython == "" {
		resolvedContainerPython = rec.Experiment.Env["flakelab_container_python"]
	}
	if resolvedContainerPython == "" {
		resolvedContainerPython = defaults.ContainerPythonBin
	}

	resolvedImage := savedCfg.DockerImage
	if resolvedImage == "" {
		resolvedImage = rec.Experiment.Env["flakelab_docker_image"]
	}
	if resolvedImage == "" {
		resolvedImage = defaults.DockerImage
	}

	sbName := rec.Experiment.Env["flakelab_sandbox"]
	if sbName == "" {
		sbName = "local"
	}
	var sb sandbox.Sandbox = sandbox.NewLocal()
	if sbName == "docker" {
		if resolvedImage == "" {
			return ReplayResult{}, errors.New("docker image is missing from experiment record and settings")
		}
		sb = sandbox.NewDocker(sandbox.DockerConfig{
			Image:     resolvedImage,
			PluginDir: resolvedPluginDir,
		})
	}

	s.emitLog("info", "replay", fmt.Sprintf("Replaying %s (%s, hashseed=%s, tests=%d)", expID, sb.Name(), rec.Experiment.HashSeed, len(rec.Experiment.Order)))

	runner := battery.NewPytestRunnerWithContainer(resolvedPython, resolvedContainerPython, resolvedPluginDir)
	runRes, err := runner.Run(ctx, sb, constraints, adapter.RunRequest{
		WorkDir:    resolvedWorkDir,
		NodeIDs:    rec.Experiment.Order,
		HashSeed:   rec.Experiment.HashSeed,
		Diagnostic: true,
		Timeout:    constraints.Timeout,
	})
	if err != nil {
		s.emitLog("error", "replay", err.Error())
		return ReplayResult{}, fmt.Errorf("replay execute: %w", err)
	}

	if runRes.Stdout != "" {
		s.emitLog("stdout", "replay", runRes.Stdout)
	}
	if runRes.Stderr != "" {
		s.emitLog("stderr", "replay", runRes.Stderr)
	}

	reproduced := runRes.HasFailure(rec.Experiment.VictimNodeID) || runRes.Crashed || runRes.OOM
	matched := reproduced == rec.Experiment.Reproduced
	s.emitLog("info", "replay", fmt.Sprintf("Replay finished: reproduced=%t exit=%d kind=%s matched=%t", reproduced, runRes.ExitCode, runRes.FailureKind, matched))

	return ReplayResult{
		ExperimentID:        expID,
		VictimNodeID:        rec.Experiment.VictimNodeID,
		Order:               rec.Experiment.Order,
		HashSeed:            rec.Experiment.HashSeed,
		Sandbox:             sb.Name(),
		PythonBin:           resolvedPython,
		ContainerPythonBin:  resolvedContainerPython,
		DockerImage:         resolvedImage,
		OriginalReproduced:  rec.Experiment.Reproduced,
		OriginalExitCode:    rec.Experiment.ExitCode,
		OriginalFailureKind: rec.Experiment.FailureKind,
		ReplayReproduced:    reproduced,
		ReplayExitCode:      runRes.ExitCode,
		ReplayFailureKind:   string(runRes.FailureKind),
		Matched:             matched,
		SawFinish:           runRes.SawFinish,
		DurationMS:          float64(runRes.Duration) / float64(time.Millisecond),
		Stdout:              runRes.Stdout,
		Stderr:              runRes.Stderr,
		Events:              runRes.Events,
	}, nil
}

// ListRuns returns all diagnostic runs stored in SQLite for the History view.
func (s *FlakelabService) ListRuns() ([]RunSummary, error) {
	defaults := s.GetSettings()
	db, err := store.Open(defaults.DBPath)
	if err != nil {
		return nil, fmt.Errorf("open db %q: %w", defaults.DBPath, err)
	}
	defer db.Close()

	ctx := context.Background()
	runs, err := db.ListRuns(ctx, 100)
	if err != nil {
		return nil, err
	}
	verdicts, err := db.ListPolluters(ctx, "")
	if err != nil {
		return nil, err
	}
	exps, err := db.ListExperiments(ctx, "", 1000)
	if err != nil {
		return nil, err
	}

	verdictByRun := make(map[string]store.PolluterVerdict, len(verdicts))
	for _, v := range verdicts {
		verdictByRun[v.RunID] = v
	}

	expsByRun := make(map[string][]store.Experiment)
	for _, e := range exps {
		expsByRun[e.RunID] = append(expsByRun[e.RunID], e)
	}

	out := make([]RunSummary, 0, len(runs))
	for _, r := range runs {
		runExps := expsByRun[r.ID]
		v := verdictByRun[r.ID]

		victim := v.VictimNodeID
		if victim == "" && len(runExps) > 0 {
			victim = runExps[0].VictimNodeID
		}

		var aloneFail, aloneTotal int
		var orderFail, orderTotal int
		var sbName string
		var replayID string

		for _, e := range runExps {
			if sbName == "" {
				sbName = e.Env["flakelab_sandbox"]
			}
			if replayID == "" {
				replayID = e.ID // exps are newest-first
			}
			switch e.Kind {
			case "alone":
				aloneTotal++
				if e.Reproduced {
					aloneFail++
				}
			case "order_prefix":
				orderTotal++
				if e.Reproduced {
					orderFail++
				}
			}
		}
		if sbName == "" {
			sbName = "local"
		}

		aloneLow, aloneHigh := stats.WilsonInterval(aloneFail, aloneTotal, stats.Z95)
		orderLow, orderHigh := stats.WilsonInterval(orderFail, orderTotal, stats.Z95)

		verdictLabel := v.Verdict
		if verdictLabel == "" {
			if r.Status == "running" {
				verdictLabel = "running"
			} else if len(runExps) > 0 && runExps[0].FailureKind == string(adapter.FailureInfra) {
				verdictLabel = "infra-error"
			} else {
				verdictLabel = "incomplete"
			}
		}

		out = append(out, RunSummary{
			RunID:        r.ID,
			CreatedAt:    r.CreatedAt.UTC().Format(time.RFC3339),
			VictimNodeID: victim,
			Verdict:      verdictLabel,
			Status:       r.Status,
			Sandbox:      sbName,
			HashSeed:     r.HashSeed,
			Alone: StageSummary{
				Trials:   aloneTotal,
				Failures: aloneFail,
				CILow:    aloneLow,
				CIHigh:   aloneHigh,
				Sandbox:  sbName,
			},
			Order: StageSummary{
				Trials:   orderTotal,
				Failures: orderFail,
				CILow:    orderLow,
				CIHigh:   orderHigh,
				Sandbox:  sbName,
			},
			CILow:     v.CILow,
			CIHigh:    v.CIHigh,
			Polluters: v.PolluterNodeIDs,
			ReplayID:  replayID,
			WorkDir:   r.RepoDir,
		})
	}
	return out, nil
}

// GetRunDetails loads a full historical run, its stages, verdict, experiments, and attempts from SQLite.
func (s *FlakelabService) GetRunDetails(runID string) (RunDetails, error) {
	defaults := s.GetSettings()
	db, err := store.Open(defaults.DBPath)
	if err != nil {
		return RunDetails{}, fmt.Errorf("open db %q: %w", defaults.DBPath, err)
	}
	defer db.Close()
	return s.buildRunDetails(context.Background(), db, runID)
}

func (s *FlakelabService) buildRunDetails(ctx context.Context, db *store.Store, runID string) (RunDetails, error) {
	run, err := db.GetRun(ctx, runID)
	if err != nil {
		return RunDetails{}, err
	}
	var cfg battery.Config
	if run.MetadataJSON != "" {
		_ = json.Unmarshal([]byte(run.MetadataJSON), &cfg)
	}

	verdicts, err := db.ListPolluters(ctx, runID)
	if err != nil {
		return RunDetails{}, err
	}
	expsNewestFirst, err := db.ListExperiments(ctx, runID, 500)
	if err != nil {
		return RunDetails{}, err
	}

	// Reverse to chronological order.
	exps := make([]store.Experiment, len(expsNewestFirst))
	for i := range expsNewestFirst {
		exps[i] = expsNewestFirst[len(expsNewestFirst)-1-i]
	}

	s.mu.Lock()
	captured := append([]capturedOutput(nil), s.logs[runID]...)
	s.mu.Unlock()

	expDetails := make([]ExperimentDetail, 0, len(exps))
	expIDs := make([]string, 0, len(exps))
	var sbName string
	var victim string

	stageCounts := make(map[string]struct {
		trials   int
		failures int
		sb       string
		cons     sandbox.Constraints
	})

	for i, e := range exps {
		expIDs = append(expIDs, e.ID)
		if victim == "" {
			victim = e.VictimNodeID
		}
		if sbName == "" {
			sbName = e.Env["flakelab_sandbox"]
		}
		rec, loadErr := db.LoadExperiment(ctx, e.ID)
		var attempts []store.Attempt
		if loadErr == nil {
			attempts = rec.Attempts
		}
		var stdout, stderr string
		if i < len(captured) {
			stdout = captured[i].stdout
			stderr = captured[i].stderr
		}
		expDetails = append(expDetails, ExperimentDetail{
			ID:          e.ID,
			RunID:       e.RunID,
			Kind:        e.Kind,
			Sandbox:     e.Env["flakelab_sandbox"],
			Order:       e.Order,
			OrderHash:   e.OrderHash,
			HashSeed:    e.HashSeed,
			Reproduced:  e.Reproduced,
			FailureKind: e.FailureKind,
			ExitCode:    e.ExitCode,
			SawFinish:   e.SawFinish,
			DurationMS:  e.DurationMS,
			CreatedAt:   e.CreatedAt.UTC().Format(time.RFC3339),
			Attempts:    attempts,
			Stdout:      stdout,
			Stderr:      stderr,
		})

		stageName := e.Kind
		if stageName == "order_prefix" {
			stageName = "order"
		}
		if stageName == "alone" || stageName == "order" || stageName == "control_prefix" || stageName == "cpu" || stageName == "net" {
			sc := stageCounts[stageName]
			sc.trials++
			if e.Reproduced {
				sc.failures++
			}
			sc.sb = e.Env["flakelab_sandbox"]
			if raw := e.Env["flakelab_constraints"]; raw != "" {
				_ = json.Unmarshal([]byte(raw), &sc.cons)
			}
			stageCounts[stageName] = sc
		}
	}

	var stages []battery.StageStats
	for _, stName := range []string{"alone", "control_prefix", "order", "cpu", "net"} {
		if sc, ok := stageCounts[stName]; ok && sc.trials > 0 {
			rate := float64(sc.failures) / float64(sc.trials)
			low, high := stats.WilsonInterval(sc.failures, sc.trials, stats.Z95)
			stages = append(stages, battery.StageStats{
				Stage:       stName,
				Trials:      sc.trials,
				Failures:    sc.failures,
				ReproRate:   rate,
				CILow:       low,
				CIHigh:      high,
				Constraints: sc.cons,
				Sandbox:     sc.sb,
			})
		}
	}

	var res battery.Result
	res.RunID = runID
	res.VictimNodeID = victim
	res.Stages = stages
	res.ExperimentIDs = expIDs

	if len(verdicts) > 0 {
		v := verdicts[len(verdicts)-1]
		res.VictimNodeID = v.VictimNodeID
		res.Verdict = battery.Verdict(v.Verdict)
		res.Polluters = v.PolluterNodeIDs
		res.OrderHash = v.OrderHash
		res.ReproRate = v.ReproRate
		res.CILow = v.CILow
		res.CIHigh = v.CIHigh
		res.Trials = v.Trials
		res.Failures = v.Failures
		res.UsedDDMin = v.UsedDDMin
		res.BudgetExhausted = v.BudgetExhausted
		res.GuiltyFiles = pytest.ExtractFiles(v.PolluterNodeIDs)
		res.Reason = describeVerdict(res)
	}

	replayID := report.ReplayID(res)
	replayCmd := ""
	if replayID != "" {
		replayCmd = "flakelab replay " + replayID
	}

	if sbName == "" {
		sbName = "local"
	}
	pyBin := cfg.PythonBin
	if pyBin == "" && len(exps) > 0 {
		pyBin = exps[0].Env["flakelab_python"]
	}
	containerPy := cfg.ContainerPythonBin
	if containerPy == "" && len(exps) > 0 {
		containerPy = exps[0].Env["flakelab_container_python"]
	}
	if containerPy == "" {
		containerPy = "python3"
	}
	dockerImg := cfg.DockerImage
	if dockerImg == "" && len(exps) > 0 {
		dockerImg = exps[0].Env["flakelab_docker_image"]
	}

	return RunDetails{
		RunID:              runID,
		Status:             run.Status,
		VictimNodeID:       res.VictimNodeID,
		WorkDir:            run.RepoDir,
		Sandbox:            sbName,
		HashSeed:           run.HashSeed,
		PythonBin:          pyBin,
		ContainerPythonBin: containerPy,
		DockerImage:        dockerImg,
		ReplayID:           replayID,
		ReplayCommand:      replayCmd,
		Evidence:           report.EvidenceLabel(res),
		Result:             res,
		Experiments:        expDetails,
		CreatedAt:          run.CreatedAt.UTC().Format(time.RFC3339),
	}, nil
}

func describeVerdict(res battery.Result) string {
	switch res.Verdict {
	case battery.VerdictOrderDependent:
		return fmt.Sprintf("passes alone but fails after %d polluter(s)", len(res.Polluters))
	case battery.VerdictCPUSensitive:
		return fmt.Sprintf("failure rate spiked under CPU throttling (%.0f%%)", res.ReproRate*100)
	case battery.VerdictNetworkDependent:
		return fmt.Sprintf("failure rate spiked under --network none (%.0f%%)", res.ReproRate*100)
	case battery.VerdictBrittle:
		return "always fails alone but passes after suite prefix"
	case battery.VerdictBroken:
		return "always fails alone and in suite"
	default:
		return "did not reproduce under controlled order or isolation checks"
	}
}

type streamingRunner struct {
	inner   battery.TestRunner
	service *FlakelabService
	runID   string
	trials  int

	mu          sync.Mutex
	aloneCount  int
	orderCount  int
	cpuCount    int
	netCount    int
}

func (r *streamingRunner) Run(ctx context.Context, sb sandbox.Sandbox, constraints sandbox.Constraints, req adapter.RunRequest) (adapter.RunResult, error) {
	stage := "order"
	var completed, total int

	r.mu.Lock()
	switch {
	case constraints.CPUs > 0:
		r.cpuCount++
		stage = "cpu"
		completed = r.cpuCount
		total = r.trials
	case constraints.Network == sandbox.NetworkNone:
		r.netCount++
		stage = "net"
		completed = r.netCount
		total = r.trials
	case len(req.NodeIDs) == 1:
		r.aloneCount++
		stage = "alone"
		completed = r.aloneCount
		total = r.trials
	default:
		r.orderCount++
		if r.orderCount == 1 {
			stage = "order"
		} else {
			stage = "ddmin"
		}
		completed = r.orderCount
	}
	r.mu.Unlock()

	r.service.emit(EventProgress, ProgressEvent{
		RunID:           r.runID,
		Stage:           stage,
		Detail:          fmt.Sprintf("Running %s (%d test(s), %s)", stage, len(req.NodeIDs), sb.Name()),
		CompletedTrials: completed,
		TotalTrials:     total,
		Status:          "running",
	})
	r.service.emitLog("info", stage, fmt.Sprintf("[%s] executing %d test(s) (hashseed=%s)", sb.Name(), len(req.NodeIDs), req.HashSeed))

	res, err := r.inner.Run(ctx, sb, constraints, req)

	r.service.mu.Lock()
	r.service.logs[r.runID] = append(r.service.logs[r.runID], capturedOutput{
		stdout: res.Stdout,
		stderr: res.Stderr,
	})
	r.service.mu.Unlock()

	if res.Stdout != "" {
		r.service.emitLog("stdout", stage, res.Stdout)
	}
	if res.Stderr != "" {
		r.service.emitLog("stderr", stage, res.Stderr)
	}
	if err != nil {
		r.service.emitLog("error", stage, err.Error())
	} else {
		r.service.emitLog("info", stage, fmt.Sprintf("Completed %s: exit=%d kind=%q saw_finish=%t", stage, res.ExitCode, res.FailureKind, res.SawFinish))
	}
	return res, err
}

func collectInDocker(ctx context.Context, dk *sandbox.Docker, containerPythonBin, pluginDir, workDir string) ([]string, error) {
	if containerPythonBin == "" {
		containerPythonBin = "python3"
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
}

func findRepoRoot() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "."
	}
	for _, candidate := range []string{cwd, filepath.Dir(cwd)} {
		if _, err := os.Stat(filepath.Join(candidate, "internal", "battery", "battery.go")); err == nil {
			return candidate
		}
	}
	return cwd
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
		filepath.Join("..", "plugin"),
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates,
			filepath.Join(filepath.Dir(exe), "plugin"),
			filepath.Join(filepath.Dir(exe), "..", "plugin"),
		)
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
