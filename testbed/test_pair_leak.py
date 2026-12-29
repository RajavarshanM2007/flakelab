"""Planted two-test polluter pair (victim fails only when BOTH run before it)."""

_STATE = {"armed": False, "poisoned": False}


def test_pair_arm() -> None:
    _STATE["armed"] = True
    assert _STATE["armed"] is True


def test_pair_trigger() -> None:
    if _STATE["armed"]:
        _STATE["poisoned"] = True
    assert True


def test_victim_pair_clean() -> None:
    assert not _STATE["poisoned"], (
        "state poisoned by the test_pair_arm -> test_pair_trigger sequence"
    )
