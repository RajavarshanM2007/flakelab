"""Planted CPU-starvation timing flake sensitive to Docker --cpus throttling."""

import threading
import time


def _cpu_work(iterations: int, done: threading.Event) -> None:
    total = 0
    for i in range(iterations):
        total += (i * i) % 97
    if total >= 0:
        done.set()


def test_cpu_starvation_timing() -> None:
    done = threading.Event()
    worker = threading.Thread(target=_cpu_work, args=(450_000, done), daemon=True)
    worker.start()
    time.sleep(0.08)
    assert done.is_set(), "background CPU-bound worker missed tight timing deadline"
