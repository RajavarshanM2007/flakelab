"""Fast dummy tests so bisection operates over ~40+ tests."""

import pytest


@pytest.mark.parametrize("n", range(36))
def test_dummy_pass(n: int) -> None:
    assert n * 0 == 0
