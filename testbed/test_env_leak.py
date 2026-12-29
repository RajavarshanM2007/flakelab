"""Planted single-polluter leak via process environment variable."""

import os


def test_polluter_sets_env() -> None:
    os.environ["FLAKELAB_LEAKED_MODE"] = "dirty"
    assert os.environ["FLAKELAB_LEAKED_MODE"] == "dirty"


def test_victim_env_clean() -> None:
    assert os.environ.get("FLAKELAB_LEAKED_MODE") is None, (
        "environment leaked from an earlier test"
    )
