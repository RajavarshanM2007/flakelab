"""Planted purely random failure that no controlled experiment should explain."""

import random


def test_purely_random_failure() -> None:
    assert random.random() >= 0.5, "unexplained random coin-flip failure"
