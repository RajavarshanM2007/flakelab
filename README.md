# flakelab

**flakelab** runs controlled, single-variable experiments and order-preserving delta debugging over flaky pytest tests to produce reproducible evidence with confidence bounds and one-command SQLite replays.

---

<!-- Replace this placeholder with a recorded 30-second terminal GIF showing `flakelab run`, minimal polluter output, and `flakelab replay`. -->
> **[Demo GIF placeholder — 30-second terminal walkthrough coming soon]**
>
> `flakelab run test_env_leak.py::test_victim_env_clean --workdir testbed --budget 30` -> `order-dependent` -> `flakelab replay <id>`

---

## Install

Requires Go `1.26+` (no CGO needed; uses `modernc.org/sqlite`) and Python `3.9+` with `pytest` for target suites.

```sh
git clone https://github.com/RajavarshanM2007/flakelab.git
cd flakelab
go build -o flakelab ./cmd/flakelab
```

Or install directly:

```sh
go install github.com/RajavarshanM2007/flakelab/cmd/flakelab@latest
```

Optional Docker image for the included testbed (enables `--cpus` throttling and `--network none` isolation):

```sh
docker build -f testbed/Dockerfile -t flakelab-testbed .
```

## Quickstart

### 1. Diagnose a flaky test (`flakelab run`)

```sh
# Local execution (Stages 1 & 2: alone + order-dependent ddmin)
./flakelab run test_env_leak.py::test_victim_env_clean \
  --workdir testbed \
  --budget 30

# Docker isolation (all 4 stages: alone, order, CPU throttling, network-none)
./flakelab run test_cpu_flake.py::test_cpu_starvation_timing \
  --workdir testbed \
  --sandbox docker \
  --image flakelab-testbed \
  --cpus 0.25 \
  --markdown
```

Key flags:
- `--budget <n>` — max uncached `ddmin` oracle evaluations (`0` = unlimited)
- `--sandbox local|docker` — execution backend (`local` default; `docker` enables `--cpus`, `--memory`, `--network none`)
- `--cpus <quota>` — CPU quota for Stage 3 throttling (default `0.25`)
- `--json` / `--markdown` — machine-readable or PR-comment output
- `--prefix-file <path>` — override auto-collected preceding test order
- `--hashseed <seed>` — pin `PYTHONHASHSEED` (default `0`)
- `--db <path>` — SQLite database path (default `flakelab.db`)

### 2. Replay any saved experiment verbatim (`flakelab replay`)

Every verdict prints a `flakelab replay <experiment-id>` command backed by the exact ordered test list, `PYTHONHASHSEED`, sandbox backend, and constraints saved in SQLite:

```sh
./flakelab replay run-1735500000-order_test_ddmin-0009
```

### 3. Inspect runs, retry flips, and experiments (`flakelab history`)

```sh
./flakelab history --db flakelab.db --limit 20
```

`history` surfaces:
- recent diagnostic runs,
- `retry_flips` (tests where an earlier attempt failed and a later retry passed, captured from the SQLite `retry_flips` view),
- individual experiments ready for `flakelab replay <id>`.

### 4. Manage quarantined tests with TTL (`flakelab quarantine`)

```sh
# Quarantine a victim test for 7 days
./flakelab quarantine add test_env_leak.py::test_victim_env_clean \
  --reason "env var leak" \
  --polluters test_env_leak.py::test_polluter_sets_env \
  --ttl 7d

# List quarantined tests
./flakelab quarantine list

# Mark expired entries after TTL elapses
./flakelab quarantine expire

# Manually release a fixed test
./flakelab quarantine release test_env_leak.py::test_victim_env_clean --reason "fixed in #123"
```

## Desktop App (Dark Developer Workbench)

`flakelab` includes a native desktop workbench (`desktop/`) built with **Wails v3 + React + TypeScript + Tailwind CSS**. It wraps the existing Go backend (`internal/battery`, `internal/store`, `internal/sandbox`, `internal/adapter/pytest`) through a thin `FlakelabService` bridge (`desktop/service.go`) with zero modifications to the core backend logic.

### Key Features
- **New Run Launcher & Advanced Options:** Configure `victim nodeid`, `workdir`, `local` / `docker` sandbox toggle, `python`, `budget`, and `trials`, plus collapsible Advanced Options (`--container-python`, `--image`, `--plugin-dir`, `--prefix-file`, `hashseed`).
- **Verdict & Evidence Panel:** Distinct banners for `order-dependent` (with a `Polluter → Victim` execution trace for both single polluters and `ddmin` pairs), `broken`, `brittle`, `cpu-sensitive`, `network-dependent`, `unexplained`, and `infra` errors (exit code + trimmed stderr/stdout snippet).
- **95% Wilson CI Confidence Bars:** Side-by-side stage comparisons (`alone` vs. `order`, `cpu`, `net`) showing `x/y failed`, Wilson confidence bounds, and `[local]` / `[docker]` tags.
- **One-Click Replay Verification:** Copyable `flakelab replay <id>` pill, one-click **Replay** button, and side-by-side **Original vs. Replay** comparison (`reproduced`, `exit`, `kind`, `sandbox`, `hashseed`, and `matched=true/false`).
- **SQLite-Backed History View:** Searchable, filterable table of persisted runs (`Victim`, `Verdict`, `Sandbox`, `Alone`, `Order`, `95% CI`) with **Load** and **Replay** actions.
- **Logs & Artifacts + Live Log Drawer:** Inspect persisted JSONL phase events (`attempts` table) and raw stdout/stderr per experiment, alongside a collapsible bottom terminal drawer streaming real-time progress and Docker/local output.

### Build & Run Desktop App

```sh
# 1. Run desktop service tests
go -C desktop test ./...

# 2. Build the React + TypeScript + Tailwind frontend
npm --prefix desktop/frontend install
npm --prefix desktop/frontend run build

# 3. Compile the Wails v3 desktop binary
go -C desktop build -o flakelab-desktop.exe .
```

### Screenshots

<!-- Drop screenshots into docs/screenshots/ using these filenames -->
| New Run & Live Logs | History View | Verdict & Replay Verification |
| --- | --- | --- |
| ![New Run Workbench](docs/screenshots/workbench-new-run.png) | ![History View](docs/screenshots/workbench-history.png) | ![Verdict and Replay](docs/screenshots/workbench-verdict.png) |

## Verdicts

flakelab frames every result as **reproducible evidence with confidence bounds** (95% Wilson score interval) rather than claiming deterministic proof.

| Verdict | Meaning | Primary stage evidence |
| --- | --- | --- |
| `order-dependent` | Passes alone, fails after its original prefix; minimized by file-first then test-level `ddmin` (bisecting single polluters first, falling back to full ddmin for interacting pairs). | `alone` -> `order` |
| `cpu-sensitive` | Mixed alone; failure rate increases significantly under CPU starvation (e.g., Docker `--cpus=0.25`) relative to the unthrottled control. | `alone` -> `cpu` |
| `network-dependent` | Failure rate increases significantly under loopback-only isolation (`--network none`) relative to the control; localhost-only tests pass and are not flagged. | `alone` -> `net` |
| `brittle` | Fails every run alone, but passes when preceded by the suite prefix (depends on prior setup/state). | `alone` -> `control_prefix` |
| `broken` | Fails consistently both alone and after the suite prefix. | `alone` -> `control_prefix` |
| `unexplained` | Did not reproduce under isolation checks, or stayed mixed without a significant jump under CPU throttling or `--network none`. | all executed stages |

## Honest Comparison

| Capability | `flakelab` | `detect-test-pollution` | `whyflaky` |
| --- | --- | --- | --- |
| Single-polluter order-dependent bisection | Yes (bisect-first, file-then-test) | Yes (core strength, mature pytest CLI) | Focuses more on LLM/root-cause hints than controlled bisection |
| Two-polluter pair detection | Yes (falls back to Zeller `ddmin`) | Primarily targets single polluters | Limited / indirect |
| Noisy oracle stop-rule math | Yes (asymmetric `(1-p)^k < α` + Wilson CI) | Deterministic assumption by default | Varies |
| Controlled CPU & network isolation stages | Yes (via Docker `--cpus` & `--network none`) | No (order-dependent focus only) | No built-in resource/network ablation |
| Preserves retry-masked failures | Yes (`attempts` table + `retry_flips` view) | Not its focus | Not its focus |
| Replayable experiment log | Yes (CGO-free SQLite + `flakelab replay <id>`) | Minimal CLI output | Report-oriented |
| Maturity & ecosystem adoption | Early-stage / new | Proven, lightweight, pure Python | Experimental / AI-assisted |

If you only need a zero-setup pytest tool to find a single deterministic polluter today, `detect-test-pollution` is simpler and more battle-tested. `flakelab` is aimed at teams that want **noisy-oracle statistics, multi-polluter `ddmin`, resource/network ablation, and replayable SQLite experiment history** in one CLI.

## CI Integration (Fork-Safe)

See [action/action.yml](action/action.yml) for a composite GitHub Action that builds `flakelab`, caches the SQLite DB across runs, runs diagnosis with env-var-escaped inputs, and uploads `flakelab-report.md` / `flakelab-report.json` artifacts.

**Security model for fork PRs:**
- **Never** run untrusted PR test suites under `pull_request_target`.
- Run `flakelab` in an unprivileged `pull_request` workflow that uploads the report artifact.
- Post PR comments from a separate `workflow_run` workflow that downloads the artifact, redacts/sanitizes untrusted output (strips tokens and escapes `@` mentions), and posts via `actions/github-script`.

## Current Limitations & Roadmap

### Current limitations
- **Pytest only:** Only the `pytest` adapter and `plugin/pytest_flakelab` plugin are implemented today.
- **CPU & network isolation require Docker:** The `local` sandbox provides process-group cleanup and timeouts only; `--cpus` and `--network none` require `--sandbox docker` with a prebuilt image.
- **Docker temp-file sharing:** When invoking `pytest` inside Docker via the host CLI, host temp dirs used for `--flakelab-order-file` / `--flakelab-jsonl` need bind mounts if running across host/container boundaries.
- **Not a formal proof:** Probabilistic flakes can still slip through if their reproduction rate is well below the assumed minimum `repro_rate` (default `50%`). Adjust `--trials` or stop-rule parameters for rare flakes.

### Roadmap
- Native Linux `netns` and cgroups v2 sandbox backend (removing Docker overhead in Linux CI).
- Additional test-runner adapters (`go test`, Jest/Vitest, JUnit).
- Automated host-to-container temp-dir bind mounting in the Docker runner bridge.
- First-class `flakelab diff` / flake-trend reporting across historical SQLite DBs.
