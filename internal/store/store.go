// Package store provides CGO-free SQLite persistence (via modernc.org/sqlite)
// for flakelab runs, replayable experiments, phase attempts, polluter verdicts,
// quarantine entries, and the retry_flips view.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a requested run or experiment does not exist.
var ErrNotFound = errors.New("store: record not found")

// Run represents a top-level flakelab diagnostic invocation.
type Run struct {
	ID           string
	CreatedAt    time.Time
	RepoDir      string
	Command      string
	HashSeed     string
	GitSHA       string
	Status       string
	MetadataJSON string
}

// Experiment represents a single ordered test-execution experiment that can be
// loaded later and replayed deterministically.
type Experiment struct {
	ID           string
	RunID        string
	VictimNodeID string
	Order        []string
	OrderHash    string
	Kind         string
	HashSeed     string
	Env          map[string]string
	Reproduced   bool
	Trials       int
	FailureKind  string
	ExitCode     int
	SawFinish    bool
	DurationMS   float64
	CreatedAt    time.Time
}

// Attempt records one test-phase execution attempt inside an experiment.
type Attempt struct {
	ID           int64
	ExperimentID string
	NodeID       string
	Phase        string
	AttemptNum   int
	Outcome      string
	DurationMS   float64
	ErrorSig     string
	CreatedAt    time.Time
}

// PolluterVerdict stores the final minimized polluter verdict for a victim test.
type PolluterVerdict struct {
	ID              int64
	RunID           string
	VictimNodeID    string
	PolluterNodeIDs []string
	OrderHash       string
	ReproRate       float64
	CILow           float64
	CIHigh          float64
	Trials          int
	Failures        int
	Verdict         string
	UsedDDMin       bool
	BudgetExhausted bool
	CreatedAt       time.Time
}

// QuarantineEntry tracks a quarantined flaky test.
type QuarantineEntry struct {
	NodeID          string
	Reason          string
	RunID           string
	PolluterNodeIDs []string
	QuarantinedAt   time.Time
	ExpiresAt       string
	Status          string
}

// RetryFlip is a row from the retry_flips view identifying tests where at
// least one attempt failed and another attempt passed within the same experiment.
type RetryFlip struct {
	RunID          string
	ExperimentID   string
	NodeID         string
	Phase          string
	AttemptCount   int
	FailedAttempts int
	PassedAttempts int
	ErrorSigs      string
	MaxAttemptNum  int
}

// ExperimentRecord bundles an Experiment with all of its recorded Attempts for replay.
type ExperimentRecord struct {
	Experiment Experiment
	Attempts   []Attempt
}

// Store wraps a SQLite database handle managed via modernc.org/sqlite.
type Store struct {
	db *sql.DB
}

type migration struct {
	version int
	name    string
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		name:    "initial_schema",
		sql: `
CREATE TABLE IF NOT EXISTS runs (
    id TEXT PRIMARY KEY,
    created_at TEXT NOT NULL,
    repo_dir TEXT NOT NULL,
    command TEXT NOT NULL,
    hash_seed TEXT NOT NULL DEFAULT '0',
    git_sha TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'running',
    metadata_json TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE IF NOT EXISTS experiments (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    victim_nodeid TEXT NOT NULL,
    order_json TEXT NOT NULL,
    order_hash TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT 'experiment',
    hash_seed TEXT NOT NULL DEFAULT '0',
    env_json TEXT NOT NULL DEFAULT '{}',
    reproduced INTEGER NOT NULL DEFAULT 0,
    trials INTEGER NOT NULL DEFAULT 0,
    failure_kind TEXT NOT NULL DEFAULT '',
    exit_code INTEGER NOT NULL DEFAULT 0,
    saw_finish INTEGER NOT NULL DEFAULT 0,
    duration_ms REAL NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_experiments_run_id ON experiments(run_id);
CREATE INDEX IF NOT EXISTS idx_experiments_order_hash ON experiments(order_hash);

CREATE TABLE IF NOT EXISTS attempts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    experiment_id TEXT NOT NULL REFERENCES experiments(id) ON DELETE CASCADE,
    nodeid TEXT NOT NULL,
    phase TEXT NOT NULL,
    attempt_num INTEGER NOT NULL,
    outcome TEXT NOT NULL,
    duration_ms REAL NOT NULL DEFAULT 0,
    error_sig TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_attempts_experiment_id ON attempts(experiment_id);
CREATE INDEX IF NOT EXISTS idx_attempts_nodeid_phase ON attempts(nodeid, phase);

CREATE TABLE IF NOT EXISTS polluters (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    victim_nodeid TEXT NOT NULL,
    polluter_nodeids_json TEXT NOT NULL,
    order_hash TEXT NOT NULL DEFAULT '',
    repro_rate REAL NOT NULL DEFAULT 0,
    ci_low REAL NOT NULL DEFAULT 0,
    ci_high REAL NOT NULL DEFAULT 0,
    trials INTEGER NOT NULL DEFAULT 0,
    failures INTEGER NOT NULL DEFAULT 0,
    verdict TEXT NOT NULL,
    used_ddmin INTEGER NOT NULL DEFAULT 0,
    budget_exhausted INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_polluters_run_id ON polluters(run_id);
CREATE INDEX IF NOT EXISTS idx_polluters_victim ON polluters(victim_nodeid);

CREATE TABLE IF NOT EXISTS quarantine (
    nodeid TEXT PRIMARY KEY,
    reason TEXT NOT NULL,
    run_id TEXT REFERENCES runs(id) ON DELETE SET NULL,
    polluter_nodeids_json TEXT NOT NULL DEFAULT '[]',
    quarantined_at TEXT NOT NULL,
    expires_at TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'active'
);

CREATE VIEW IF NOT EXISTS retry_flips AS
SELECT
    e.run_id AS run_id,
    a.experiment_id AS experiment_id,
    a.nodeid AS nodeid,
    a.phase AS phase,
    COUNT(*) AS attempt_count,
    SUM(CASE WHEN a.outcome = 'failed' THEN 1 ELSE 0 END) AS failed_attempts,
    SUM(CASE WHEN a.outcome = 'passed' THEN 1 ELSE 0 END) AS passed_attempts,
    COALESCE(GROUP_CONCAT(DISTINCT NULLIF(a.error_sig, '')), '') AS error_sigs,
    MAX(a.attempt_num) AS max_attempt_num
FROM attempts a
JOIN experiments e ON e.id = a.experiment_id
GROUP BY e.run_id, a.experiment_id, a.nodeid, a.phase
HAVING SUM(CASE WHEN a.outcome = 'failed' THEN 1 ELSE 0 END) > 0
   AND SUM(CASE WHEN a.outcome = 'passed' THEN 1 ELSE 0 END) > 0;
`,
	},
}

// Open opens (or creates) the SQLite database at path and applies pending migrations.
// Use ":memory:" for an ephemeral in-memory database.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("store: open %q: %w", path, err)
	}
	// SQLite handles concurrent writers best with a single pooled connection.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`PRAGMA foreign_keys = ON;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: enable foreign_keys: %w", err)
	}
	if path != ":memory:" {
		if _, err := db.Exec(`PRAGMA journal_mode = WAL;`); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("store: enable WAL: %w", err)
		}
	}

	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite connection.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    applied_at TEXT NOT NULL
);`)
	if err != nil {
		return fmt.Errorf("store: create schema_migrations: %w", err)
	}

	for _, m := range migrations {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, m.version).Scan(&count); err != nil {
			return fmt.Errorf("store: check migration %d: %w", m.version, err)
		}
		if count > 0 {
			continue
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("store: begin migration %d: %w", m.version, err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: apply migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
			m.version, m.name, formatTime(time.Now()),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: commit migration %d: %w", m.version, err)
		}
	}
	return nil
}

// SaveRun inserts or updates a run record.
func (s *Store) SaveRun(ctx context.Context, r Run) error {
	if r.ID == "" {
		return errors.New("store: run ID is required")
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	if r.HashSeed == "" {
		r.HashSeed = "0"
	}
	if r.Status == "" {
		r.Status = "running"
	}
	if r.MetadataJSON == "" {
		r.MetadataJSON = "{}"
	}

	_, err := s.db.ExecContext(ctx, `
INSERT INTO runs (id, created_at, repo_dir, command, hash_seed, git_sha, status, metadata_json)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
    repo_dir = excluded.repo_dir,
    command = excluded.command,
    hash_seed = excluded.hash_seed,
    git_sha = excluded.git_sha,
    status = excluded.status,
    metadata_json = excluded.metadata_json
`, r.ID, formatTime(r.CreatedAt), r.RepoDir, r.Command, r.HashSeed, r.GitSHA, r.Status, r.MetadataJSON)
	if err != nil {
		return fmt.Errorf("store: save run %q: %w", r.ID, err)
	}
	return nil
}

// GetRun retrieves a run by ID.
func (s *Store) GetRun(ctx context.Context, id string) (Run, error) {
	var r Run
	var createdAt string
	err := s.db.QueryRowContext(ctx, `
SELECT id, created_at, repo_dir, command, hash_seed, git_sha, status, metadata_json
FROM runs WHERE id = ?
`, id).Scan(&r.ID, &createdAt, &r.RepoDir, &r.Command, &r.HashSeed, &r.GitSHA, &r.Status, &r.MetadataJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNotFound
	}
	if err != nil {
		return Run{}, fmt.Errorf("store: get run %q: %w", id, err)
	}
	r.CreatedAt = parseTime(createdAt)
	return r, nil
}

// ListRuns returns recent runs ordered newest first.
func (s *Store) ListRuns(ctx context.Context, limit int) ([]Run, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, created_at, repo_dir, command, hash_seed, git_sha, status, metadata_json
FROM runs ORDER BY created_at DESC, id DESC LIMIT ?
`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list runs: %w", err)
	}
	defer rows.Close()

	var out []Run
	for rows.Next() {
		var r Run
		var createdAt string
		if err := rows.Scan(&r.ID, &createdAt, &r.RepoDir, &r.Command, &r.HashSeed, &r.GitSHA, &r.Status, &r.MetadataJSON); err != nil {
			return nil, fmt.Errorf("store: scan run: %w", err)
		}
		r.CreatedAt = parseTime(createdAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListExperiments returns recent experiments (optionally filtered by runID) ordered newest first.
func (s *Store) ListExperiments(ctx context.Context, runID string, limit int) ([]Experiment, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `
SELECT id, run_id, victim_nodeid, order_json, order_hash, kind, hash_seed, env_json,
       reproduced, trials, failure_kind, exit_code, saw_finish, duration_ms, created_at
FROM experiments`
	var args []any
	if runID != "" {
		query += ` WHERE run_id = ?`
		args = append(args, runID)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list experiments: %w", err)
	}
	defer rows.Close()

	var out []Experiment
	for rows.Next() {
		var (
			exp        Experiment
			orderJSON  string
			envJSON    string
			reproduced int
			sawFinish  int
			createdAt  string
		)
		if err := rows.Scan(
			&exp.ID, &exp.RunID, &exp.VictimNodeID, &orderJSON, &exp.OrderHash,
			&exp.Kind, &exp.HashSeed, &envJSON, &reproduced, &exp.Trials,
			&exp.FailureKind, &exp.ExitCode, &sawFinish, &exp.DurationMS, &createdAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan experiment: %w", err)
		}
		exp.Reproduced = reproduced != 0
		exp.SawFinish = sawFinish != 0
		exp.CreatedAt = parseTime(createdAt)
		_ = json.Unmarshal([]byte(orderJSON), &exp.Order)
		_ = json.Unmarshal([]byte(envJSON), &exp.Env)
		out = append(out, exp)
	}
	return out, rows.Err()
}

// ExpireQuarantine marks active quarantine entries whose expires_at timestamp is
// in the past (<= now) as "expired" and returns how many rows were updated.
func (s *Store) ExpireQuarantine(ctx context.Context, now time.Time) (int64, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE quarantine
SET status = 'expired'
WHERE status = 'active' AND expires_at != '' AND expires_at <= ?
`, formatTime(now))
	if err != nil {
		return 0, fmt.Errorf("store: expire quarantine: %w", err)
	}
	return res.RowsAffected()
}

// SaveExperiment inserts or updates an experiment record.
func (s *Store) SaveExperiment(ctx context.Context, exp Experiment) error {
	if exp.ID == "" {
		return errors.New("store: experiment ID is required")
	}
	if exp.RunID == "" {
		return errors.New("store: experiment RunID is required")
	}
	if exp.CreatedAt.IsZero() {
		exp.CreatedAt = time.Now().UTC()
	}
	if exp.HashSeed == "" {
		exp.HashSeed = "0"
	}
	if exp.Kind == "" {
		exp.Kind = "experiment"
	}
	if exp.Order == nil {
		exp.Order = []string{}
	}
	if exp.Env == nil {
		exp.Env = map[string]string{}
	}

	orderJSON, err := json.Marshal(exp.Order)
	if err != nil {
		return fmt.Errorf("store: marshal order: %w", err)
	}
	envJSON, err := json.Marshal(exp.Env)
	if err != nil {
		return fmt.Errorf("store: marshal env: %w", err)
	}

	_, err = s.db.ExecContext(ctx, `
INSERT INTO experiments (
    id, run_id, victim_nodeid, order_json, order_hash, kind, hash_seed, env_json,
    reproduced, trials, failure_kind, exit_code, saw_finish, duration_ms, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
    victim_nodeid = excluded.victim_nodeid,
    order_json = excluded.order_json,
    order_hash = excluded.order_hash,
    kind = excluded.kind,
    hash_seed = excluded.hash_seed,
    env_json = excluded.env_json,
    reproduced = excluded.reproduced,
    trials = excluded.trials,
    failure_kind = excluded.failure_kind,
    exit_code = excluded.exit_code,
    saw_finish = excluded.saw_finish,
    duration_ms = excluded.duration_ms
`,
		exp.ID, exp.RunID, exp.VictimNodeID, string(orderJSON), exp.OrderHash,
		exp.Kind, exp.HashSeed, string(envJSON),
		boolToInt(exp.Reproduced), exp.Trials, exp.FailureKind, exp.ExitCode,
		boolToInt(exp.SawFinish), exp.DurationMS, formatTime(exp.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("store: save experiment %q: %w", exp.ID, err)
	}
	return nil
}

// SaveAttempts bulk-inserts phase attempts for an experiment in a transaction.
func (s *Store) SaveAttempts(ctx context.Context, experimentID string, attempts []Attempt) error {
	if experimentID == "" {
		return errors.New("store: experimentID is required")
	}
	if len(attempts) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin save attempts: %w", err)
	}
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO attempts (
    experiment_id, nodeid, phase, attempt_num, outcome, duration_ms, error_sig, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
`)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("store: prepare insert attempt: %w", err)
	}
	defer stmt.Close()

	now := time.Now().UTC()
	for _, a := range attempts {
		created := a.CreatedAt
		if created.IsZero() {
			created = now
		}
		attemptNum := a.AttemptNum
		if attemptNum <= 0 {
			attemptNum = 1
		}
		if _, err := stmt.ExecContext(ctx,
			experimentID, a.NodeID, a.Phase, attemptNum, a.Outcome,
			a.DurationMS, a.ErrorSig, formatTime(created),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("store: insert attempt for %q: %w", a.NodeID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit attempts: %w", err)
	}
	return nil
}

// LoadExperiment loads an experiment and all its recorded attempts by ID for replay.
func (s *Store) LoadExperiment(ctx context.Context, id string) (ExperimentRecord, error) {
	var (
		rec        ExperimentRecord
		orderJSON  string
		envJSON    string
		reproduced int
		sawFinish  int
		createdAt  string
	)
	err := s.db.QueryRowContext(ctx, `
SELECT id, run_id, victim_nodeid, order_json, order_hash, kind, hash_seed, env_json,
       reproduced, trials, failure_kind, exit_code, saw_finish, duration_ms, created_at
FROM experiments WHERE id = ?
`, id).Scan(
		&rec.Experiment.ID, &rec.Experiment.RunID, &rec.Experiment.VictimNodeID,
		&orderJSON, &rec.Experiment.OrderHash, &rec.Experiment.Kind, &rec.Experiment.HashSeed,
		&envJSON, &reproduced, &rec.Experiment.Trials, &rec.Experiment.FailureKind,
		&rec.Experiment.ExitCode, &sawFinish, &rec.Experiment.DurationMS, &createdAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ExperimentRecord{}, ErrNotFound
	}
	if err != nil {
		return ExperimentRecord{}, fmt.Errorf("store: load experiment %q: %w", id, err)
	}
	rec.Experiment.Reproduced = reproduced != 0
	rec.Experiment.SawFinish = sawFinish != 0
	rec.Experiment.CreatedAt = parseTime(createdAt)
	if err := json.Unmarshal([]byte(orderJSON), &rec.Experiment.Order); err != nil {
		return ExperimentRecord{}, fmt.Errorf("store: unmarshal order for %q: %w", id, err)
	}
	if err := json.Unmarshal([]byte(envJSON), &rec.Experiment.Env); err != nil {
		return ExperimentRecord{}, fmt.Errorf("store: unmarshal env for %q: %w", id, err)
	}

	rows, err := s.db.QueryContext(ctx, `
SELECT id, experiment_id, nodeid, phase, attempt_num, outcome, duration_ms, error_sig, created_at
FROM attempts
WHERE experiment_id = ?
ORDER BY attempt_num ASC, id ASC
`, id)
	if err != nil {
		return ExperimentRecord{}, fmt.Errorf("store: load attempts for %q: %w", id, err)
	}
	defer rows.Close()

	for rows.Next() {
		var a Attempt
		var aCreated string
		if err := rows.Scan(&a.ID, &a.ExperimentID, &a.NodeID, &a.Phase, &a.AttemptNum, &a.Outcome, &a.DurationMS, &a.ErrorSig, &aCreated); err != nil {
			return ExperimentRecord{}, fmt.Errorf("store: scan attempt: %w", err)
		}
		a.CreatedAt = parseTime(aCreated)
		rec.Attempts = append(rec.Attempts, a)
	}
	if err := rows.Err(); err != nil {
		return ExperimentRecord{}, fmt.Errorf("store: iterate attempts: %w", err)
	}
	return rec, nil
}

// SavePolluterVerdict stores a polluter verdict and returns its assigned row ID.
func (s *Store) SavePolluterVerdict(ctx context.Context, p PolluterVerdict) (int64, error) {
	if p.RunID == "" {
		return 0, errors.New("store: polluter RunID is required")
	}
	if p.VictimNodeID == "" {
		return 0, errors.New("store: polluter VictimNodeID is required")
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now().UTC()
	}
	if p.PolluterNodeIDs == nil {
		p.PolluterNodeIDs = []string{}
	}
	pollutersJSON, err := json.Marshal(p.PolluterNodeIDs)
	if err != nil {
		return 0, fmt.Errorf("store: marshal polluter nodeids: %w", err)
	}

	res, err := s.db.ExecContext(ctx, `
INSERT INTO polluters (
    run_id, victim_nodeid, polluter_nodeids_json, order_hash, repro_rate,
    ci_low, ci_high, trials, failures, verdict, used_ddmin, budget_exhausted, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`,
		p.RunID, p.VictimNodeID, string(pollutersJSON), p.OrderHash, p.ReproRate,
		p.CILow, p.CIHigh, p.Trials, p.Failures, p.Verdict,
		boolToInt(p.UsedDDMin), boolToInt(p.BudgetExhausted), formatTime(p.CreatedAt),
	)
	if err != nil {
		return 0, fmt.Errorf("store: save polluter verdict: %w", err)
	}
	return res.LastInsertId()
}

// ListPolluters returns all polluter verdicts for a run (or all runs if runID is empty).
func (s *Store) ListPolluters(ctx context.Context, runID string) ([]PolluterVerdict, error) {
	query := `
SELECT id, run_id, victim_nodeid, polluter_nodeids_json, order_hash, repro_rate,
       ci_low, ci_high, trials, failures, verdict, used_ddmin, budget_exhausted, created_at
FROM polluters`
	var args []any
	if runID != "" {
		query += ` WHERE run_id = ?`
		args = append(args, runID)
	}
	query += ` ORDER BY id ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list polluters: %w", err)
	}
	defer rows.Close()

	var out []PolluterVerdict
	for rows.Next() {
		var (
			p               PolluterVerdict
			pollutersJSON   string
			usedDDMin       int
			budgetExhausted int
			createdAt       string
		)
		if err := rows.Scan(
			&p.ID, &p.RunID, &p.VictimNodeID, &pollutersJSON, &p.OrderHash, &p.ReproRate,
			&p.CILow, &p.CIHigh, &p.Trials, &p.Failures, &p.Verdict,
			&usedDDMin, &budgetExhausted, &createdAt,
		); err != nil {
			return nil, fmt.Errorf("store: scan polluter: %w", err)
		}
		p.UsedDDMin = usedDDMin != 0
		p.BudgetExhausted = budgetExhausted != 0
		p.CreatedAt = parseTime(createdAt)
		if err := json.Unmarshal([]byte(pollutersJSON), &p.PolluterNodeIDs); err != nil {
			return nil, fmt.Errorf("store: unmarshal polluter nodeids: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpsertQuarantine creates or updates a quarantine entry for a flaky test nodeid.
func (s *Store) UpsertQuarantine(ctx context.Context, q QuarantineEntry) error {
	if q.NodeID == "" {
		return errors.New("store: quarantine NodeID is required")
	}
	if q.QuarantinedAt.IsZero() {
		q.QuarantinedAt = time.Now().UTC()
	}
	if q.Status == "" {
		q.Status = "active"
	}
	if q.PolluterNodeIDs == nil {
		q.PolluterNodeIDs = []string{}
	}
	pollutersJSON, err := json.Marshal(q.PolluterNodeIDs)
	if err != nil {
		return fmt.Errorf("store: marshal quarantine polluters: %w", err)
	}
	var runID any
	if q.RunID != "" {
		runID = q.RunID
	}

	_, err = s.db.ExecContext(ctx, `
INSERT INTO quarantine (nodeid, reason, run_id, polluter_nodeids_json, quarantined_at, expires_at, status)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(nodeid) DO UPDATE SET
    reason = excluded.reason,
    run_id = excluded.run_id,
    polluter_nodeids_json = excluded.polluter_nodeids_json,
    quarantined_at = excluded.quarantined_at,
    expires_at = excluded.expires_at,
    status = excluded.status
`, q.NodeID, q.Reason, runID, string(pollutersJSON), formatTime(q.QuarantinedAt), q.ExpiresAt, q.Status)
	if err != nil {
		return fmt.Errorf("store: upsert quarantine %q: %w", q.NodeID, err)
	}
	return nil
}

// ListQuarantine returns all quarantine entries ordered by nodeid.
func (s *Store) ListQuarantine(ctx context.Context) ([]QuarantineEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT nodeid, reason, COALESCE(run_id, ''), polluter_nodeids_json, quarantined_at, expires_at, status
FROM quarantine ORDER BY nodeid ASC
`)
	if err != nil {
		return nil, fmt.Errorf("store: list quarantine: %w", err)
	}
	defer rows.Close()

	var out []QuarantineEntry
	for rows.Next() {
		var q QuarantineEntry
		var pollutersJSON, quarantinedAt string
		if err := rows.Scan(&q.NodeID, &q.Reason, &q.RunID, &pollutersJSON, &quarantinedAt, &q.ExpiresAt, &q.Status); err != nil {
			return nil, fmt.Errorf("store: scan quarantine: %w", err)
		}
		q.QuarantinedAt = parseTime(quarantinedAt)
		if err := json.Unmarshal([]byte(pollutersJSON), &q.PolluterNodeIDs); err != nil {
			return nil, fmt.Errorf("store: unmarshal quarantine polluters: %w", err)
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// ListRetryFlips queries the retry_flips view for tests that both failed and
// passed across attempts within the same experiment.
func (s *Store) ListRetryFlips(ctx context.Context, runID string) ([]RetryFlip, error) {
	query := `
SELECT run_id, experiment_id, nodeid, phase, attempt_count, failed_attempts, passed_attempts, error_sigs, max_attempt_num
FROM retry_flips`
	var args []any
	if runID != "" {
		query += ` WHERE run_id = ?`
		args = append(args, runID)
	}
	query += ` ORDER BY experiment_id ASC, nodeid ASC, phase ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list retry_flips: %w", err)
	}
	defer rows.Close()

	var out []RetryFlip
	for rows.Next() {
		var rf RetryFlip
		if err := rows.Scan(
			&rf.RunID, &rf.ExperimentID, &rf.NodeID, &rf.Phase,
			&rf.AttemptCount, &rf.FailedAttempts, &rf.PassedAttempts,
			&rf.ErrorSigs, &rf.MaxAttemptNum,
		); err != nil {
			return nil, fmt.Errorf("store: scan retry_flip: %w", err)
		}
		out = append(out, rf)
	}
	return out, rows.Err()
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
