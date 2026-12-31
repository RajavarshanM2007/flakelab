"""Minimal pytest plugin for deterministic order-dependent flaky test diagnostics.

Features:
- Accepts an exact test execution order via ``--flakelab-order-file`` or
  ``--flakelab-nodeids``.
- Disables random-ordering, xdist, and rerun plugins during diagnostic runs.
- Verifies/pins ``PYTHONHASHSEED`` (must be set in the environment before Python
  starts for hash randomization to be pinned).
- Emits one JSONL event per test phase (``setup``, ``call``, ``teardown``) with
  ``nodeid``, ``phase``, ``outcome``, ``duration_ms``, ``error_sig``, and
  ``attempt``.
- Immediately flushes every event so failed attempts are preserved even if a
  retry later passes or the process crashes/OOMs.
- Emits a ``session_finish`` event on normal session completion so callers can
  detect crashes/OOMs when it is missing.
"""

from __future__ import annotations

import hashlib
import json
import os
import sys
from pathlib import Path
from typing import Dict, List, Optional, TextIO, Tuple

import pytest

_CONFLICTING_PLUGINS = (
    "xdist",
    "randomly",
    "random-order",
    "random_order",
    "pytest_random_order",
    "rerunfailures",
    "flaky",
    "pytest_flaky",
)

_PLUGIN_KEY = pytest.StashKey["_FlakelabPlugin"]()


def compute_error_sig(exc_type: str, last_line: str) -> str:
    """Return a short deterministic signature from exception type and last line."""
    clean_type = (exc_type or "Error").strip()
    clean_line = " ".join((last_line or "").strip().split())
    payload = f"{clean_type}:{clean_line}".encode("utf-8", errors="replace")
    digest = hashlib.sha256(payload).hexdigest()[:12]
    return f"{clean_type}:{digest}"


def _extract_error_sig_from_excinfo(excinfo: Optional[pytest.ExceptionInfo[BaseException]]) -> str:
    if excinfo is None:
        return ""
    exc_type = excinfo.typename or type(excinfo.value).__name__
    last_line = ""
    try:
        formatted = excinfo.exconly(tryshort=True)
        if formatted:
            last_line = formatted.splitlines()[-1]
    except Exception:
        last_line = str(excinfo.value)
    return compute_error_sig(exc_type, last_line)


def _extract_error_sig_from_report(report: pytest.TestReport) -> str:
    attached = getattr(report, "_flakelab_error_sig", "")
    if attached:
        return attached
    if not report.failed:
        return ""
    text = getattr(report, "longreprtext", "") or ""
    if not text and report.longrepr is not None:
        text = str(report.longrepr)
    lines = [line.strip() for line in text.splitlines() if line.strip()]
    if not lines:
        return compute_error_sig("Failure", "")
    last_line = lines[-1]
    # Pytest typically formats the final exception line as "E   TypeError: msg".
    cleaned = last_line.lstrip("E").strip() if last_line.startswith("E ") else last_line
    exc_type = cleaned.split(":", 1)[0].strip() if ":" in cleaned else "Failure"
    return compute_error_sig(exc_type, cleaned)


def _read_order_file(path: str) -> List[str]:
    content = Path(path).read_text(encoding="utf-8")
    order: List[str] = []
    for raw in content.splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        order.append(line)
    return order


def _disable_conflicting_plugins(config: pytest.Config) -> None:
    pm = config.pluginmanager
    for name in _CONFLICTING_PLUGINS:
        try:
            pm.set_blocked(name)
        except Exception:
            pass
        try:
            plugin = pm.get_plugin(name)
            if plugin is not None:
                pm.unregister(plugin)
        except Exception:
            pass

    # If options were already parsed, neutralize common plugin flags as well.
    option = getattr(config, "option", None)
    if option is None:
        return
    for attr, value in (
        ("numprocesses", 0),
        ("reruns", 0),
        ("random_order", False),
        ("randomly_dont_reset_seed", True),
    ):
        if hasattr(option, attr):
            try:
                setattr(option, attr, value)
            except Exception:
                pass


def pytest_addoption(parser: pytest.Parser) -> None:
    group = parser.getgroup("flakelab", "Deterministic flaky-test diagnostic runner")
    group.addoption(
        "--flakelab-order-file",
        action="store",
        default=None,
        help="Path to a newline-delimited file specifying the exact nodeid order.",
    )
    group.addoption(
        "--flakelab-nodeids",
        action="store",
        default=None,
        help="Comma-separated list of exact nodeids to run in order.",
    )
    group.addoption(
        "--flakelab-jsonl",
        action="store",
        default=None,
        help="Path to write JSONL phase events (use '-' for raw stdout).",
    )
    group.addoption(
        "--flakelab-hashseed",
        action="store",
        default=None,
        help="Expected PYTHONHASHSEED value pinned for this diagnostic run.",
    )
    group.addoption(
        "--flakelab-diagnostic",
        action="store_true",
        default=False,
        help="Disable random ordering, xdist, and rerun plugins.",
    )


def _diagnostic_requested_in_args(args: List[str]) -> bool:
    prefixes = (
        "--flakelab-diagnostic",
        "--flakelab-order-file",
        "--flakelab-nodeids",
    )
    return any(arg == p or arg.startswith(p + "=") for arg in args for p in prefixes)


def pytest_load_initial_conftests(
    early_config: pytest.Config, parser: pytest.Parser, args: List[str]
) -> None:
    if _diagnostic_requested_in_args(args):
        _disable_conflicting_plugins(early_config)


def pytest_configure(config: pytest.Config) -> None:
    order_file = config.getoption("--flakelab-order-file")
    nodeids_arg = config.getoption("--flakelab-nodeids")
    jsonl_path = config.getoption("--flakelab-jsonl")
    hashseed = config.getoption("--flakelab-hashseed")
    diagnostic = bool(config.getoption("--flakelab-diagnostic")) or bool(
        order_file or nodeids_arg
    )

    if diagnostic:
        _disable_conflicting_plugins(config)

    if hashseed is not None:
        hashseed_str = str(hashseed)
        current = os.environ.get("PYTHONHASHSEED")
        if current != hashseed_str:
            os.environ["PYTHONHASHSEED"] = hashseed_str
            # PYTHONHASHSEED is only read by CPython at interpreter startup.
            sys.stderr.write(
                f"flakelab: warning: PYTHONHASHSEED was {current!r} at startup; "
                f"requested {hashseed_str!r}. Set PYTHONHASHSEED in the process "
                f"environment before launching pytest to pin hash randomization.\n"
            )
            sys.stderr.flush()

    order: Optional[List[str]] = None
    if order_file:
        order = _read_order_file(order_file)
    elif nodeids_arg:
        order = [n.strip() for n in nodeids_arg.split(",") if n.strip()]

    plugin = _FlakelabPlugin(order=order, jsonl_path=jsonl_path)
    config.stash[_PLUGIN_KEY] = plugin
    config.pluginmanager.register(plugin, name="flakelab_runtime")


def pytest_unconfigure(config: pytest.Config) -> None:
    plugin = config.stash.get(_PLUGIN_KEY, None)
    if plugin is not None:
        plugin.close()
        try:
            config.pluginmanager.unregister(plugin)
        except Exception:
            pass


class _FlakelabPlugin:
    """Runtime plugin emitting flushed JSONL phase events and enforcing order."""

    def __init__(self, order: Optional[List[str]], jsonl_path: Optional[str]) -> None:
        self._order = order
        self._jsonl_path = jsonl_path
        self._fh: Optional[TextIO] = None
        self._owns_fh = False
        self._attempt_counts: Dict[Tuple[str, str], int] = {}
        self._collected_count = 0

        if jsonl_path == "-":
            self._fh = sys.__stdout__
            self._owns_fh = False
        elif jsonl_path:
            out_path = Path(jsonl_path)
            out_path.parent.mkdir(parents=True, exist_ok=True)
            self._fh = out_path.open("a", encoding="utf-8", buffering=1)
            self._owns_fh = True

    def _emit(self, payload: dict) -> None:
        if self._fh is None:
            return
        self._fh.write(json.dumps(payload, separators=(",", ":")) + "\n")
        self._fh.flush()

    def close(self) -> None:
        if self._owns_fh and self._fh is not None:
            try:
                self._fh.flush()
                self._fh.close()
            except Exception:
                pass
            self._fh = None

    def pytest_collection_modifyitems(
        self, session: pytest.Session, config: pytest.Config, items: List[pytest.Item]
    ) -> None:
        if self._order is None:
            self._collected_count = len(items)
            return

        by_nodeid: Dict[str, pytest.Item] = {item.nodeid: item for item in items}
        ordered: List[pytest.Item] = []
        missing: List[str] = []

        for nodeid in self._order:
            item = by_nodeid.get(nodeid)
            if item is None and "\\" in nodeid:
                file_part, sep, rest = nodeid.partition("::")
                normalized = file_part.replace("\\", "/") + sep + rest
                item = by_nodeid.get(normalized)
            if item is None:
                missing.append(nodeid)
                continue
            ordered.append(item)

        if missing:
            sys.stderr.write(
                f"flakelab: warning: {len(missing)} requested nodeid(s) not collected: "
                f"{', '.join(missing[:5])}\n"
            )
            sys.stderr.flush()

        items[:] = ordered
        self._collected_count = len(ordered)

    @pytest.hookimpl(hookwrapper=True)
    def pytest_runtest_makereport(self, item: pytest.Item, call: pytest.CallInfo):
        outcome = yield
        report = outcome.get_result()
        if call.excinfo is not None and report.failed:
            try:
                report._flakelab_error_sig = _extract_error_sig_from_excinfo(call.excinfo)
            except Exception:
                pass

    def pytest_runtest_logreport(self, report: pytest.TestReport) -> None:
        phase = report.when
        if phase not in ("setup", "call", "teardown"):
            return

        key = (report.nodeid, phase)
        attempt = self._attempt_counts.get(key, 0) + 1
        self._attempt_counts[key] = attempt

        event = {
            "nodeid": report.nodeid,
            "phase": phase,
            "outcome": report.outcome,
            "duration_ms": round(float(report.duration) * 1000.0, 3),
            "error_sig": _extract_error_sig_from_report(report),
            "attempt": attempt,
        }
        # Flush immediately so failed attempts are never lost if a retry passes
        # or the process is killed/OOMed before session finish.
        self._emit(event)

    def pytest_sessionfinish(self, session: pytest.Session, exitstatus: int) -> None:
        self._emit(
            {
                "phase": "session_finish",
                "outcome": "finished",
                "exit_status": int(exitstatus),
                "collected": self._collected_count,
                "hashseed": os.environ.get("PYTHONHASHSEED", ""),
            }
        )
        self.close()
